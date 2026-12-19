// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package retry

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// waits runs a schedule until it stops, returning each wait.
func waits(t *testing.T, expression string, maxRetries int64, retryAfter *time.Duration) []time.Duration {
	t.Helper()
	strategy, err := Compile(expression)
	if err != nil {
		t.Fatal(err)
	}
	schedule := strategy.Start(maxRetries)
	var got []time.Duration
	for {
		wait, ok, err := schedule.Next(retryAfter)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return got
		}
		got = append(got, wait)
	}
}

func durations(values ...float64) []time.Duration {
	out := make([]time.Duration, len(values))
	for i, v := range values {
		out[i] = time.Duration(v * float64(time.Second))
	}
	return out
}

func equal(a, b []time.Duration) bool {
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

func TestStrategyWaits(t *testing.T) {
	fiveSeconds := 5 * time.Second
	for _, tc := range []struct {
		name, expression string
		maxRetries       int64
		retryAfter       *time.Duration
		want             []time.Duration
	}{
		{"default is linear", "", 4, nil, durations(1, 2, 3, 4)},
		{"explicit default", ".attempt", 3, nil, durations(1, 2, 3)},
		{"constant", "5", 3, nil, durations(5, 5, 5)},
		{"fraction", "0.5", 2, nil, durations(0.5, 0.5)},
		{"previous", "if .previous == 0 then 1 else .previous * 2 end", 4, nil, durations(1, 2, 4, 8)},
		{"exponential capped", "[pow(2; .attempt), 5] | min", 4, nil, durations(2, 4, 5, 5)},
		{"null stops early", "if .attempt > 2 then null else 1 end", 10, nil, durations(1, 1)},
		{"max_retries is visible", "if .attempt == .max_retries then 9 else 1 end", 3, nil, durations(1, 1, 9)},
		{"no retries", "5", 0, nil, nil},
		{"retry_after is a floor", "1", 2, &fiveSeconds, durations(5, 5)},
		{"longer strategy wins over retry_after", "7", 1, &fiveSeconds, durations(7)},
		{"retry_after is visible", ".retry_after * 2", 1, &fiveSeconds, durations(10)},
		{"retry_after null without header", "if .retry_after == null then 3 else 0 end", 1, nil, durations(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := waits(t, tc.expression, tc.maxRetries, tc.retryAfter); !equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStrategyElapsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		strategy, err := Compile("if .elapsed >= 10 then null else 4 end")
		if err != nil {
			t.Fatal(err)
		}
		schedule := strategy.Start(100)
		var got []time.Duration
		for {
			wait, ok, err := schedule.Next(nil)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				break
			}
			got = append(got, wait)
			time.Sleep(wait)
		}
		// Retries start at 0s, 4s and 8s; at 12s the deadline has passed.
		if want := durations(4, 4, 4); !equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestStrategyErrors(t *testing.T) {
	for _, tc := range []struct{ name, expression, want string }{
		{"string", `"5"`, "got string"},
		{"boolean", "true", "got bool"},
		{"negative", "-1", ">= 0"},
		{"no result", "empty", "no results"},
		{"multiple results", "1, 2", "multiple results"},
		{"evaluation error", `error("bad")`, "evaluation failed"},
		{"too long", "1e300", "too long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			strategy, err := Compile(tc.expression)
			if err != nil {
				t.Fatal(err)
			}
			_, ok, err := strategy.Start(3).Next(nil)
			if ok || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ok=%v err=%v, want error containing %q", ok, err, tc.want)
			}
		})
	}
	if _, err := Compile(".attempt +"); err == nil || !strings.Contains(err.Error(), "retry_strategy") {
		t.Fatalf("invalid jq accepted: %v", err)
	}
	if _, err := Compile("${{ steps.a.outputs.x }}"); err == nil {
		t.Fatal("${{ }} accepted")
	}
}

func TestScheduleAttemptCountsGrantedRetries(t *testing.T) {
	schedule := (*Strategy)(nil).Start(2)
	for want := int64(1); want <= 2; want++ {
		if _, ok, _ := schedule.Next(nil); !ok || schedule.Attempt() != want {
			t.Fatalf("attempt=%d ok=%v, want %d", schedule.Attempt(), ok, want)
		}
	}
	if _, ok, _ := schedule.Next(nil); ok || schedule.Attempt() != 2 {
		t.Fatalf("retry past limit: attempt=%d ok=%v", schedule.Attempt(), ok)
	}
	if !errors.Is(notOneResult("x"), errNotOneResult) {
		t.Fatal("notOneResult does not wrap errNotOneResult")
	}
}
