// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/itchyny/gojq"
)

// compileValidator checks that jq produces exactly one boolean for a result.
func compileValidator(expression string) (func(any) (bool, error), error) {
	query, err := gojq.Parse(expression)
	if err != nil {
		return nil, fmt.Errorf("validate: invalid jq expression: %w", err)
	}
	code, err := gojq.Compile(query)
	if err != nil {
		return nil, fmt.Errorf("validate: invalid jq expression: %w", err)
	}
	return func(input any) (bool, error) {
		iter := code.Run(input)
		result, ok := iter.Next()
		if !ok {
			return false, fmt.Errorf("validate: expression must produce exactly one boolean, got no results")
		}
		if err, ok := result.(error); ok {
			return false, fmt.Errorf("validate: evaluation failed: %w", err)
		}
		valid, ok := result.(bool)
		if !ok {
			return false, fmt.Errorf("validate: expression must produce exactly one boolean, got %T", result)
		}
		if next, ok := iter.Next(); ok {
			if err, ok := next.(error); ok {
				return false, fmt.Errorf("validate: evaluation failed: %w", err)
			}
			return false, fmt.Errorf("validate: expression must produce exactly one boolean, got multiple results")
		}
		return valid, nil
	}, nil
}

// decodeResult exposes JSON values directly and other bytes as a string.
func decodeResult(body []byte) any {
	var decoded any
	if json.Unmarshal(body, &decoded) != nil {
		return string(body)
	}
	return decoded
}

// compileResponseValidator adapts an HTTP response to the generic validator,
// restoring its body for the final output path.
func compileResponseValidator(expression string) (func(*http.Response) (bool, error), error) {
	validate, err := compileValidator(expression)
	if err != nil {
		return nil, err
	}
	return func(resp *http.Response) (bool, error) {
		var body []byte
		if resp.Body != nil {
			var readErr error
			body, readErr = io.ReadAll(resp.Body)
			closeErr := resp.Body.Close()
			resp.Body = io.NopCloser(bytes.NewReader(body))
			if readErr != nil {
				return false, fmt.Errorf("validate: read response: %w", readErr)
			}
			if closeErr != nil {
				return false, fmt.Errorf("validate: close response: %w", closeErr)
			}
		}
		decoded := decodeResult(body)
		input, ok := decoded.(map[string]any)
		if !ok {
			input = map[string]any{"body": decoded}
		}
		input["status_code"] = resp.StatusCode
		return validate(input)
	}, nil
}
