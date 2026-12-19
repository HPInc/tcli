// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hpinc/tcli/pkg/common"
	"github.com/hpinc/tcli/pkg/config"
	"github.com/hpinc/tcli/pkg/utils"
)

func TestValidateResponse(t *testing.T) {
	tests := []struct {
		name, expr, body string
		status           int
		valid            bool
		wantErr          bool
	}{
		{"object", ".status_code == 200 and .id == 1", `{"id":1}`, 200, true, false},
		{"status overrides body", ".status_code == 404", `{"status_code":200}`, 404, true, false},
		{"empty body", ".status_code == 404 and .body == \"\"", "", 404, true, false},
		{"text body", ".body == \"not found\"", "not found", 404, true, false},
		{"array body", ".body == [1,2]", `[1,2]`, 200, true, false},
		{"false", ".id == 2", `{"id":1}`, 200, false, false},
		{"nonboolean", ".id", `{"id":1}`, 200, false, true},
		{"no result", "empty", `{}`, 200, false, true},
		{"multiple results", "true, false", `{}`, 200, false, true},
		{"evaluation error", "error(\"bad\")", `{}`, 200, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			validate, err := compileResponseValidator(tc.expr, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := validate(tc.status, []byte(tc.body))
			if got != tc.valid || (err != nil) != tc.wantErr {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
	if _, err := compileResponseValidator(".", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := compileResponseValidator(".foo ==", nil); err == nil {
		t.Fatal("invalid jq accepted")
	}
}

func TestValidateHTTPRetries(t *testing.T) {
	config.SetDocType("none")
	for _, tc := range []struct {
		name                         string
		successAt, retries, attempts int
		wantErr                      bool
	}{
		{"third succeeds", 3, 2, 3, false},
		{"exhausted", 0, 2, 3, true},
		{"no retries", 0, 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls != tc.successAt {
					w.WriteHeader(404)
					fmt.Fprint(w, `{"message":"not found"}`)
					return
				}
				fmt.Fprint(w, `{"id":1}`)
			}))
			defer server.Close()
			validator, err := compileResponseValidator(".status_code == 200 and .id == 1", nil)
			if err != nil {
				t.Fatal(err)
			}
			client := utils.RetriableClient(int64(tc.retries))
			client.Validate = validator
			client.Strategy = noWait(t)
			resp, err := client.Get(server.URL)
			if errors.Is(err, utils.ErrValidationFailed) != tc.wantErr || (err != nil && !tc.wantErr) {
				t.Fatalf("error=%v", err)
			}
			if calls != tc.attempts {
				t.Fatalf("calls=%d want %d", calls, tc.attempts)
			}
			if resp == nil {
				t.Fatal("missing final response")
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if tc.wantErr && !strings.Contains(string(body), "not found") || !tc.wantErr && string(body) != `{"id":1}` {
				t.Fatalf("body=%s", body)
			}
		})
	}
}

func TestValidateRequestBodyReplayAndRateLimit(t *testing.T) {
	config.SetDocType("none")
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != `{"id":1}` {
			t.Errorf("attempt %d body=%q error=%v", calls, data, err)
		}
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			fmt.Fprint(w, `{}`)
			return
		}
		fmt.Fprint(w, `{"id":1}`)
	}))
	defer server.Close()
	validator, err := compileResponseValidator(".status_code == 200 and .id == 1", nil)
	if err != nil {
		t.Fatal(err)
	}
	client := utils.RetriableClient(1)
	client.Validate = validator
	client.Strategy = noWait(t)
	resp, err := client.Post(server.URL, strings.NewReader(`{"id":1}`))
	if err != nil || calls != 2 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
	resp.Body.Close()
}

type validationTestTransport func(*http.Request) (*http.Response, error)

func (transport validationTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestRateLimitTakesPrecedenceOverValidation(t *testing.T) {
	config.SetDocType("none")
	for _, tc := range []struct {
		name       string
		expression string
		lastStatus int
		wantErr    error
	}{
		{"predicate would accept the first 429", "true", http.StatusOK, nil},
		{"predicate would error on the first 429", ".id | tonumber == 1", http.StatusOK, nil},
		{"predicate rejects the final 429", ".status_code == 200", http.StatusTooManyRequests, utils.ErrValidationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				validate, err := compileResponseValidator(tc.expression, nil)
				if err != nil {
					t.Fatal(err)
				}
				var requests []time.Time
				client := utils.RetriableClient(1)
				client.Validate = validate
				client.HttpClient = &http.Client{
					Transport: validationTestTransport(func(*http.Request) (*http.Response, error) {
						requests = append(requests, time.Now())
						if len(requests) == 1 {
							return &http.Response{
								StatusCode: http.StatusTooManyRequests,
								Header:     http.Header{utils.RetryAfter: {"5"}},
								Body:       http.NoBody,
							}, nil
						}
						return &http.Response{
							StatusCode: tc.lastStatus,
							Body:       io.NopCloser(strings.NewReader("{\"id\":1}")),
						}, nil
					}),
				}
				resp, err := client.Get("http://example.test")
				if resp != nil {
					defer resp.Body.Close()
				}
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("request error = %v, want %v", err, tc.wantErr)
				}
				if resp == nil || resp.StatusCode != tc.lastStatus {
					t.Fatalf("response = %v, want status %d", resp, tc.lastStatus)
				}
				if len(requests) != 2 {
					t.Fatalf("requests = %d, want 2", len(requests))
				}
				if got := requests[1].Sub(requests[0]); got != 5*time.Second {
					t.Errorf("delay between requests = %v, want 5s", got)
				}
			})
		})
	}
}

func TestValidateStopPreventsRetry(t *testing.T) {
	config.SetDocType("none")
	stop := make(chan struct{})
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		close(stop)
		w.WriteHeader(404)
	}))
	defer server.Close()
	validator, _ := compileResponseValidator("false", nil)
	client := utils.RetriableClient(2)
	client.Validate = validator
	client.Stop = stop
	resp, err := client.Get(server.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}

func TestValidateErrorDoesNotRetry(t *testing.T) {
	config.SetDocType("none")
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; fmt.Fprint(w, `{"id":1}`) }))
	defer server.Close()
	validator, _ := compileResponseValidator(".id", nil)
	client := utils.RetriableClient(3)
	client.Validate = validator
	resp, err := client.Get(server.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}

func TestValidateMayAcceptNonDefaultStatus(t *testing.T) {
	config.SetDocType("none")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }))
	defer server.Close()
	validator, _ := compileResponseValidator(".status_code == 404", nil)
	client := utils.RetriableClient(0)
	client.Validate = validator
	resp, err := client.Get(server.URL)
	if err != nil || resp.StatusCode != 404 {
		t.Fatalf("response=%v error=%v", resp, err)
	}
	resp.Body.Close()
}

func TestValidateGenericResults(t *testing.T) {
	for _, tc := range []struct {
		data, expr string
		want       bool
	}{
		{`{"id":1}`, `.id == 1`, true},
		{`[1,2]`, `. == [1,2]`, true},
		{`42`, `. == 42`, true},
		{`"text"`, `. == "text"`, true},
		{`plain text`, `. == "plain text"`, true},
		{``, `. == ""`, true},
	} {
		validator, err := compileValidator(tc.expr, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := validator(decodeResult([]byte(tc.data)))
		if err != nil || got != tc.want {
			t.Fatalf("data=%q got=%v error=%v", tc.data, got, err)
		}
	}
}

func TestResultExtensionValidationRetries(t *testing.T) {
	tests := []struct {
		name, expr                string
		retries, successAt, calls int
		fail                      bool
	}{
		{"retry succeeds", `.id == 2`, 1, 2, 2, false},
		{"retry exhausted", `.id == 2`, 1, 0, 2, true},
		{"zero retries", `.id == 2`, 0, 0, 1, true},
		{"invalid jq before execution", `.id ==`, 2, 0, 0, true},
		{"nonboolean fails immediately", `.id`, 2, 0, 1, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &ParseResult{Global: &GlobalResult{Validate: tc.expr, RetryCount: int64(tc.retries), RetryStrategy: "0"}}
			calls := 0
			var base CmdBase
			base.InitResult(p, func() ([]byte, error) {
				calls++
				if calls == tc.successAt {
					return []byte(`{"id":2}`), nil
				}
				return []byte(`{"id":1}`), nil
			})
			err := base.runFunc()
			if (err != nil) != tc.fail || calls != tc.calls {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if tc.name == "retry exhausted" && !errors.Is(err, utils.ErrValidationFailed) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}
}

func TestResultExtensionStopPreventsRetry(t *testing.T) {
	stop := make(chan struct{})
	calls := 0
	p := &ParseResult{Global: &GlobalResult{Validate: "false", RetryCount: 2}}
	var base CmdBase
	base.InitResult(p, func() ([]byte, error) { calls++; close(stop); return []byte(`{}`), nil })
	base.stop = stop
	err := base.runFunc()
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestResultExtensionFormatsOnlyFinalAttempt(t *testing.T) {
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	defer func() { os.Stdout = original; reader.Close() }()
	calls := 0
	p := &ParseResult{Global: &GlobalResult{Validate: ".id == 2", RetryCount: 1, RetryStrategy: "0", Format: "{petId:.id}"}}
	var base CmdBase
	base.InitResult(p, func() ([]byte, error) {
		calls++
		return []byte(fmt.Sprintf(`{"id":%d}`, calls)), nil
	})
	err = base.runFunc()
	writer.Close()
	data, readErr := io.ReadAll(reader)
	if err != nil || readErr != nil {
		t.Fatalf("run=%v read=%v", err, readErr)
	}
	if calls != 2 || strings.TrimSpace(string(data)) != `{"petId":2}` {
		t.Fatalf("calls=%d output=%q", calls, data)
	}
}

func TestResultExtensionReturnsFormatError(t *testing.T) {
	for _, tc := range []struct{ name, expression, wantError string }{
		{"evaluation", `error("cannot format result")`, "cannot format result"},
		{"encoding", "infinite", "unsupported value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &ParseResult{Global: &GlobalResult{Validate: "true", Format: tc.expression}}
			var base CmdBase
			base.InitResult(p, func() ([]byte, error) { return []byte(`{"id":1}`), nil })
			if err := base.runFunc(); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("run error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestServerErrorRetriedBeforeValidation(t *testing.T) {
	config.SetDocType("none")
	synctest.Test(t, func(t *testing.T) {
		statuses := []int{http.StatusServiceUnavailable, http.StatusOK}
		var seen []int
		validator, err := compileResponseValidator("true", nil)
		if err != nil {
			t.Fatal(err)
		}
		client := utils.RetriableClient(1)
		client.Validate = func(status int, body []byte) (bool, error) {
			seen = append(seen, status)
			return validator(status, body)
		}
		client.HttpClient = &http.Client{
			Transport: validationTestTransport(func(*http.Request) (*http.Response, error) {
				status := statuses[0]
				statuses = statuses[1:]
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"id":1}`))}, nil
			}),
		}
		resp, err := client.Get("http://example.test")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("response=%v error=%v", resp, err)
		}
		defer resp.Body.Close()
		if body, _ := io.ReadAll(resp.Body); string(body) != `{"id":1}` {
			t.Fatalf("body=%q not restored after validation", body)
		}
		if len(seen) != 1 || seen[0] != http.StatusOK {
			t.Fatalf("validated statuses = %v, want only the final 200", seen)
		}
	})
}

func TestStopPreventsRetryWithoutValidation(t *testing.T) {
	config.SetDocType("none")
	stop := make(chan struct{})
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		close(stop)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := utils.RetriableClient(2)
	client.Stop = stop
	resp, err := client.Get(server.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || calls != 1 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}

func TestValidateUsesParams(t *testing.T) {
	petID := "7"
	validate, err := compileResponseValidator(".id == $params.petId", common.Values{"petId": &petID})
	if err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]bool{`{"id":7}`: true, `{"id":8}`: false} {
		if got, err := validate(200, []byte(body)); err != nil || got != want {
			t.Fatalf("body=%s got=%v error=%v", body, got, err)
		}
	}
}
