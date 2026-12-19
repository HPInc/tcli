// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package retry

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/itchyny/gojq"
)

// Strategy decides how long to wait before each retry, or that retrying
// should stop. The zero value and nil use DefaultExpression.
type Strategy struct {
	code *gojq.Code
}

// DefaultExpression waits one second more before each retry: 1s, 2s, 3s...
const DefaultExpression = ".attempt"

// Compile parses a jq retry strategy. An empty expression is the default.
//
// The expression runs once before each retry. Its input is:
//
//	attempt      the retry about to happen, 1 for the first retry
//	max_retries  the retry limit (-retry_count)
//	previous     seconds waited before the previous retry, 0 before the first
//	elapsed      seconds since the first attempt started
//	retry_after  seconds a 429 response asked for, or null
//
// It must produce exactly one result: a number of seconds to wait (>= 0,
// fractions allowed), or null to stop retrying.
func Compile(expression string) (*Strategy, error) {
	if expression == "" {
		return &Strategy{}, nil
	}
	query, err := gojq.Parse(expression)
	if err != nil {
		return nil, fmt.Errorf("retry_strategy: invalid jq expression: %w", err)
	}
	code, err := gojq.Compile(query)
	if err != nil {
		return nil, fmt.Errorf("retry_strategy: invalid jq expression: %w", err)
	}
	return &Strategy{code: code}, nil
}

// Start begins a retry schedule for one request, allowing at most maxRetries
// retries. The elapsed clock starts now.
func (s *Strategy) Start(maxRetries int64) *Schedule {
	if s == nil {
		s = &Strategy{}
	}
	return &Schedule{strategy: s, maxRetries: maxRetries, start: time.Now()}
}

// Schedule tracks the retries of one request. It is not safe for
// concurrent use; each request gets its own.
type Schedule struct {
	strategy   *Strategy
	maxRetries int64
	start      time.Time
	attempt    int64
	previous   time.Duration
}

// Attempt is the number of retries granted so far.
func (s *Schedule) Attempt() int64 {
	return s.attempt
}

// Next reports whether another retry may happen and how long to wait before
// it. retryAfter, when not nil, is the delay a server asked for; the wait is
// never shorter than it. Next returns false once the retry limit is reached
// or the strategy produces null.
func (s *Schedule) Next(retryAfter *time.Duration) (time.Duration, bool, error) {
	if s.attempt >= s.maxRetries {
		return 0, false, nil
	}
	attempt := s.attempt + 1
	delay, ok, err := s.strategy.delay(map[string]any{
		"attempt":     attempt,
		"max_retries": s.maxRetries,
		"previous":    s.previous.Seconds(),
		"elapsed":     time.Since(s.start).Seconds(),
		"retry_after": seconds(retryAfter),
	})
	if err != nil || !ok {
		return 0, false, err
	}
	if retryAfter != nil && *retryAfter > delay {
		delay = *retryAfter
	}
	s.attempt = attempt
	s.previous = delay
	return delay, true, nil
}

func seconds(d *time.Duration) any {
	if d == nil {
		return nil
	}
	return d.Seconds()
}

// delay runs the strategy on input.
func (s *Strategy) delay(input map[string]any) (time.Duration, bool, error) {
	if s.code == nil {
		return time.Duration(input["attempt"].(int64)) * time.Second, true, nil
	}
	iter := s.code.Run(normalize(input))
	v, ok := iter.Next()
	if !ok {
		return 0, false, notOneResult("no results")
	}
	if err, isErr := v.(error); isErr {
		return 0, false, fmt.Errorf("retry_strategy: evaluation failed: %w", err)
	}
	if _, more := iter.Next(); more {
		return 0, false, notOneResult("multiple results")
	}
	var secs float64
	switch n := v.(type) {
	case nil:
		return 0, false, nil
	case int:
		secs = float64(n)
	case float64:
		secs = n
	default:
		// gojq also yields *big.Int for very large integers.
		return 0, false, notOneResult(fmt.Sprintf("%T", v))
	}
	if math.IsNaN(secs) || secs < 0 {
		return 0, false, fmt.Errorf("retry_strategy: wait must be >= 0 seconds, got %v", secs)
	}
	if secs > maxWaitSeconds {
		return 0, false, fmt.Errorf("retry_strategy: wait of %v seconds is too long", secs)
	}
	return time.Duration(secs * float64(time.Second)), true, nil
}

// maxWaitSeconds keeps a wait inside time.Duration's range.
const maxWaitSeconds = float64(math.MaxInt64 / int64(time.Second))

// normalize converts the input to types gojq accepts.
func normalize(input map[string]any) map[string]any {
	out := make(map[string]any, len(input))
	for k, v := range input {
		if n, ok := v.(int64); ok {
			v = int(n)
		}
		out[k] = v
	}
	return out
}

var errNotOneResult = errors.New("retry_strategy: expression must produce exactly one number or null")

func notOneResult(got string) error {
	return fmt.Errorf("%w, got %s", errNotOneResult, got)
}
