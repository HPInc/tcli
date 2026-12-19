// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

// wraps retry logic in overrides to http.Client
package utils

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/hpinc/tcli/internal/retry"
	"github.com/hpinc/tcli/pkg/config"
)

const (
	RetryAfter               = "Retry-After"
	DefaultRetryAfterSeconds = time.Second * 3
	DefaultRetryCount        = 3
)

type Do func(req *http.Request) (*http.Response, error)

type Client struct {
	HttpClient *http.Client
	Do         Do
	MaxRetry   int64
	StatusCode int
	// Validate, when set, judges each response by status and body;
	// false retries the request. See RetriableDo.
	Validate func(status int, body []byte) (bool, error)
	// Stop, when closed, cancels any further retries.
	Stop <-chan struct{}
	// Strategy sets the wait before each retry; nil uses the default.
	Strategy *retry.Strategy
}

// no friction wrapper
func NewClient() *Client {
	return &Client{
		HttpClient: http.DefaultClient,
		Do:         http.DefaultClient.Do,
	}
}

// retry enabled client
func RetriableClient(retries int64) *Client {
	c := NewClient()
	c.Do = c.RetriableDo
	c.MaxRetry = retries
	c.StatusCode = 0
	return c
}

// retry enabled client with specific status code to wait for
// e.g. wait for 200 OK
func RetriableClientWithStatus(retries int64, status int) *Client {
	c := RetriableClient(retries)
	c.StatusCode = status
	return c
}

// get with retry
func (c *Client) Get(url string) (*http.Response, error) {
	return c.doRequest(url, "GET", nil)
}

// post with retry
func (c *Client) Post(url string, body io.Reader) (*http.Response, error) {
	return c.doRequest(url, "POST", body)
}

// handle requests
func (c *Client) doRequest(url, method string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	AddUserAgentHeader(req)
	config.GetLogger().HttpRequest(req)
	return c.Do(req)
}

// ErrValidationFailed indicates that the final response did not satisfy validation.
var ErrValidationFailed = errors.New("response validation failed")

// RetriableDo sends req, retrying transport errors, 5xx, 429 (waiting at
// least Retry-After), an unexpected StatusCode and, when Validate is set,
// responses it rejects. All of these share the MaxRetry budget, and Strategy
// sets the wait before each retry. Status rules apply first; Validate sees a
// response once no status rule wants a retry, or once retrying has stopped.
// Retries stop early when Stop is closed or Strategy produces null.
func (c *Client) RetriableDo(req *http.Request) (*http.Response, error) {
	logger := config.GetLogger()
	logger.HttpRequest(req)
	schedule := c.Strategy.Start(c.MaxRetry)
	for {
		if n := schedule.Attempt(); n > 0 {
			if err := retry.CheckStop(c.Stop); err != nil {
				return nil, err
			}
			if err := rewindBody(req); err != nil {
				return nil, err
			}
			logger.Debugf("HTTP retry %d/%d", n, c.MaxRetry)
		}
		// #nosec G704 -- request target is intentionally provided by CLI input.
		resp, err := c.HttpClient.Do(req)
		retryAfter, retryable := c.retryReason(logger, resp, err)
		wait, again := time.Duration(0), false
		if retryable {
			var nextErr error
			if wait, again, nextErr = schedule.Next(retryAfter); nextErr != nil {
				closeBody(resp)
				return nil, nextErr
			}
		}
		if !again {
			if err != nil || c.Validate == nil {
				return resp, err
			}
			valid, err := c.validate(resp)
			if err != nil || valid {
				return resp, err
			}
			if retryable {
				return resp, c.validationFailed(schedule)
			}
			if wait, again, err = schedule.Next(nil); err != nil {
				closeBody(resp)
				return nil, err
			}
			if !again {
				return resp, c.validationFailed(schedule)
			}
			logger.Debugf("validation failed, retriable.\n")
		}
		closeBody(resp)
		if err := retry.Wait(wait, c.Stop); err != nil {
			return nil, err
		}
	}
}

func (c *Client) validationFailed(schedule *retry.Schedule) error {
	return fmt.Errorf("%w after %d attempt(s)", ErrValidationFailed, schedule.Attempt()+1)
}

func closeBody(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
}

// rewindBody prepares req's body to be sent again.
func rewindBody(req *http.Request) error {
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return err
		}
		req.Body = body
		return nil
	}
	if req.Body != nil && req.Body != http.NoBody {
		return errors.New("cannot retry request with a non-replayable body")
	}
	return nil
}

// validate runs Validate on resp's body, leaving the body readable for the caller.
func (c *Client) validate(resp *http.Response) (bool, error) {
	var body []byte
	if resp.Body != nil {
		var err error
		body, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		if err != nil {
			return false, fmt.Errorf("validate: read response: %w", err)
		}
	}
	return c.Validate(resp.StatusCode, body)
}

// retryReason reports whether a status rule asks for a retry, and the delay
// the server asked for, if any.
func (c *Client) retryReason(logger *config.Log,
	resp *http.Response, err error) (*time.Duration, bool) {
	statusCode := 0
	if resp != nil {
		statusCode = resp.StatusCode
	}
	switch {
	case err != nil:
		logger.Errorf("error = %v, retriable.\n", err)
	case statusCode == 0 || statusCode >= 500:
		logger.Debugf("status = %d, retriable.\n", statusCode)
	case statusCode == http.StatusTooManyRequests:
		wait := getRetryAfterHeaderValue(resp)
		logger.Debugf("status = %d, retry_after = %v, retriable.\n", statusCode, wait)
		return &wait, true
	case c.StatusCode > 0 && statusCode != c.StatusCode:
		// allow for an override to wait for a specific code
		logger.Debugf("status = %d, retrying till %d.\n", statusCode, c.StatusCode)
	default:
		return nil, false
	}
	return nil, true
}

// get the retry-after header value in seconds
// default to DefaultRetryAfterSeconds if not present or invalid
func getRetryAfterHeaderValue(resp *http.Response) time.Duration {
	retryAfter := DefaultRetryAfterSeconds
	if resp == nil {
		return retryAfter
	}
	var err error
	var i int
	if val, ok := resp.Header[RetryAfter]; ok {
		if i, err = strconv.Atoi(val[0]); err != nil {
			config.GetLogger().Errorf(
				"Error: invalid retry-after value: %v\n", val)
		}
		retryAfter = time.Second * time.Duration(i)
	}
	return retryAfter
}
