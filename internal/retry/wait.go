// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

// Package retry provides shared timing and cancellation for retry loops.
package retry

import (
	"errors"
	"time"
)

var errStopped = errors.New("retry stopped after another command failed")

// CheckStop reports a stop signal before starting another attempt.
func CheckStop(stop <-chan struct{}) error {
	select {
	case <-stop:
		return errStopped
	default:
		return nil
	}
}

// Wait delays the next attempt unless a stop is signaled.
func Wait(delay time.Duration, stop <-chan struct{}) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-stop:
		return errStopped
	}
}
