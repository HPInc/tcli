// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"os"

	"github.com/hpinc/tcli/internal/retry"
	"github.com/hpinc/tcli/pkg/utils"
)

func (c *CmdBase) runResult(runAttempt func() ([]byte, error)) error {
	if c.global.Validate == "" {
		body, err := runAttempt()
		if err != nil {
			return err
		}
		return writeResult(body, c.p)
	}
	validate, err := compileValidator(c.global.Validate, c.p.Values)
	if err != nil {
		return err
	}
	strategy, err := retry.Compile(c.global.RetryStrategy)
	if err != nil {
		return err
	}
	schedule := strategy.Start(c.global.RetryCount)
	for {
		if n := schedule.Attempt(); n > 0 {
			if err := retry.CheckStop(c.stop); err != nil {
				return err
			}
			log.Debugf("Command retry %d/%d", n, c.global.RetryCount)
		}
		body, err := runAttempt()
		if err != nil {
			return err
		}
		valid, err := validate(decodeResult(body))
		if err != nil {
			return rejectResult(body, err)
		}
		if valid {
			return writeResult(body, c.p)
		}
		wait, again, err := schedule.Next(nil)
		if err != nil {
			return rejectResult(body, err)
		}
		if !again {
			return rejectResult(body, fmt.Errorf("%w after %d attempt(s)", utils.ErrValidationFailed, schedule.Attempt()+1))
		}
		if err := retry.Wait(wait, c.stop); err != nil {
			return err
		}
	}
}

// rejectResult keeps a rejected result available for diagnosis on stderr.
func rejectResult(body []byte, err error) error {
	if len(body) > 0 {
		_, _ = fmt.Fprintln(os.Stderr, string(body))
	}
	return err
}

// writeResult prints an accepted result to stdout, applying -format if set.
func writeResult(body []byte, p *ParseResult) error {
	if p.Global.Format != "" {
		if err := utils.WriteFormat(body, p.Values, p.Global.Format, p.Global.Trace); err != nil {
			return fmt.Errorf("format: %w", err)
		}
		return nil
	}
	text := string(body)
	if _, err := fmt.Fprintln(os.Stdout, text); err != nil {
		return err
	}
	if p.Global.Trace {
		_, _ = fmt.Fprintln(os.Stderr, text)
	}
	return nil
}
