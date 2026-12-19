// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hpinc/tcli/internal/retry"
	"github.com/hpinc/tcli/pkg/config"
	"github.com/hpinc/tcli/pkg/utils"
)

// noWait is a strategy that retries immediately, to keep tests fast.
func noWait(t *testing.T) *retry.Strategy {
	t.Helper()
	strategy, err := retry.Compile("0")
	if err != nil {
		t.Fatal(err)
	}
	return strategy
}

// gaps returns the time between consecutive requests.
func gaps(times []time.Time) []time.Duration {
	var out []time.Duration
	for i := 1; i < len(times); i++ {
		out = append(out, times[i].Sub(times[i-1]))
	}
	return out
}

func sameDurations(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// httpRetries sends one request through a client that always gets status,
// returning the gaps between attempts and the final error.
func httpRetries(t *testing.T, retries int64, expression, validate string, status int) ([]time.Duration, error) {
	t.Helper()
	strategy, err := retry.Compile(expression)
	if err != nil {
		t.Fatal(err)
	}
	var requests []time.Time
	client := utils.RetriableClient(retries)
	client.Strategy = strategy
	if validate != "" {
		if client.Validate, err = compileResponseValidator(validate, nil); err != nil {
			t.Fatal(err)
		}
	}
	client.HttpClient = &http.Client{
		Transport: validationTestTransport(func(*http.Request) (*http.Response, error) {
			requests = append(requests, time.Now())
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}),
	}
	resp, err := client.Get("http://example.test")
	if resp != nil {
		resp.Body.Close()
	}
	return gaps(requests), err
}

func TestHTTPRetryStrategy(t *testing.T) {
	config.SetDocType("none")
	s := time.Second
	for _, tc := range []struct {
		name, expression, validate string
		status                     int
		retries                    int64
		want                       []time.Duration
		wantErr                    error
	}{
		{"default waits one second more each retry", "", "false", 200, 3, []time.Duration{s, 2 * s, 3 * s}, utils.ErrValidationFailed},
		{"constant on validation failure", "5", "false", 200, 3, []time.Duration{5 * s, 5 * s, 5 * s}, utils.ErrValidationFailed},
		{"constant on server error", "2", "", 503, 2, []time.Duration{2 * s, 2 * s}, nil},
		{"null stops validation retries early", "if .attempt > 2 then null else 1 end", "false", 200, 10, []time.Duration{s, s}, utils.ErrValidationFailed},
		{"deadline", "if .elapsed >= 10 then null else 4 end", "false", 200, 100, []time.Duration{4 * s, 4 * s, 4 * s}, utils.ErrValidationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got, err := httpRetries(t, tc.retries, tc.expression, tc.validate, tc.status)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				if !sameDurations(got, tc.want) {
					t.Fatalf("gaps = %v, want %v", got, tc.want)
				}
			})
		})
	}
}

func TestHTTPRetryStrategyErrorStopsRequest(t *testing.T) {
	config.SetDocType("none")
	for _, validate := range []string{"", "false"} {
		got, err := httpRetries(t, 3, `"soon"`, validate, 503)
		if err == nil || !strings.Contains(err.Error(), "retry_strategy") || len(got) != 0 {
			t.Fatalf("validate=%q gaps=%v error=%v", validate, got, err)
		}
	}
}

func TestResultRetryStrategy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls []time.Time
		p := &ParseResult{Global: &GlobalResult{Validate: "false", RetryCount: 3, RetryStrategy: "5"}}
		var base CmdBase
		base.InitResult(p, func() ([]byte, error) {
			calls = append(calls, time.Now())
			return []byte(`{}`), nil
		})
		err := base.runFunc()
		if !errors.Is(err, utils.ErrValidationFailed) {
			t.Fatalf("error = %v", err)
		}
		if got, want := gaps(calls), []time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second}; !sameDurations(got, want) {
			t.Fatalf("gaps = %v, want %v", got, want)
		}
	})
}

func TestResultRetryStrategyInvalid(t *testing.T) {
	calls := 0
	p := &ParseResult{Global: &GlobalResult{Validate: "false", RetryCount: 3, RetryStrategy: ".attempt +"}}
	var base CmdBase
	base.InitResult(p, func() ([]byte, error) { calls++; return []byte(`{}`), nil })
	if err := base.runFunc(); err == nil || calls != 0 {
		t.Fatalf("calls=%d err=%v, want a compile error before running", calls, err)
	}
}
