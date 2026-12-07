// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/hpinc/tcli/pkg/common"
	"github.com/hpinc/tcli/pkg/utils"
)

// compileValidator checks that jq produces exactly one boolean for a result.
// Like -format, the expression may use $params.
func compileValidator(expression string, params common.Values) (func(any) (bool, error), error) {
	run, err := utils.CompileJQ(expression, params)
	if err != nil {
		return nil, fmt.Errorf("validate: invalid jq expression: %w", err)
	}
	return func(input any) (bool, error) {
		// Two results are enough to tell "exactly one" from "multiple".
		var results []any
		for iter := run(input); len(results) < 2; {
			v, ok := iter.Next()
			if !ok {
				break
			}
			if err, ok := v.(error); ok {
				return false, fmt.Errorf("validate: evaluation failed: %w", err)
			}
			results = append(results, v)
		}
		switch len(results) {
		case 0:
			return false, notOneBoolean("no results")
		case 2:
			return false, notOneBoolean("multiple results")
		}
		valid, ok := results[0].(bool)
		if !ok {
			return false, notOneBoolean(fmt.Sprintf("%T", results[0]))
		}
		return valid, nil
	}, nil
}

func notOneBoolean(got string) error {
	return fmt.Errorf("validate: expression must produce exactly one boolean, got %s", got)
}

// decodeResult exposes JSON values directly and other bytes as a string.
func decodeResult(body []byte) any {
	var decoded any
	if json.Unmarshal(body, &decoded) != nil {
		return string(body)
	}
	return decoded
}

// compileResponseValidator adapts an HTTP status and body to the generic
// validator: object fields sit at the top level, any other body is in .body,
// and .status_code holds the HTTP status.
func compileResponseValidator(expression string, params common.Values) (func(int, []byte) (bool, error), error) {
	validate, err := compileValidator(expression, params)
	if err != nil {
		return nil, err
	}
	return func(status int, body []byte) (bool, error) {
		decoded := decodeResult(body)
		input, ok := decoded.(map[string]any)
		if !ok {
			input = map[string]any{"body": decoded}
		}
		input["status_code"] = status
		return validate(input)
	}, nil
}
