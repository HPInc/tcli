// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/hpinc/tcli/internal/retry"
	"github.com/hpinc/tcli/pkg/utils"
)

func (c *CmdBase) runResult(runAttempt func() ([]byte, error)) error {
	var validate func(any) (bool, error)
	if c.global.Validate != "" {
		var err error
		validate, err = compileValidator(c.global.Validate)
		if err != nil {
			return err
		}
	}
	for attempt := int64(0); ; attempt++ {
		if attempt > 0 {
			if err := retry.CheckStop(c.stop); err != nil {
				return err
			}
			log.Debugf("Command retry %d/%d", attempt, c.global.RetryCount)
		}
		body, err := runAttempt()
		if err != nil {
			return err
		}
		if validate == nil {
			return writeResult(body, c.p, nil)
		}
		valid, err := validate(decodeResult(body))
		if valid || err != nil {
			return writeResult(body, c.p, err)
		}
		if attempt >= c.global.RetryCount {
			err := fmt.Errorf("%w after %d attempt(s)", utils.ErrValidationFailed, attempt+1)
			return writeResult(body, c.p, err)
		}
		if err := retry.Wait(time.Duration(attempt)*time.Second, c.stop); err != nil {
			return err
		}
	}
}

// writeResult keeps rejected results available for diagnosis on stderr.
func writeResult(body []byte, p *ParseResult, resultErr error) error {
	if resultErr != nil {
		if len(body) > 0 {
			_, _ = fmt.Fprintln(os.Stderr, string(body))
		}
		return resultErr
	}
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
