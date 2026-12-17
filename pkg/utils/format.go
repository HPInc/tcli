// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package utils

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/hpinc/tcli/pkg/common"

	"github.com/itchyny/gojq"
)

const (
	varParams = "$params"
)

// CompileJQ compiles a jq expression, binding $params to v when the
// expression uses it, and returns a function that runs it on one input.
func CompileJQ(expression string, v common.Values) (func(any) gojq.Iter, error) {
	query, err := gojq.Parse(expression)
	if err != nil {
		return nil, err
	}
	var options []gojq.CompilerOption
	var variables []any
	if strings.Contains(expression, varParams) {
		options = append(options, gojq.WithVariables([]string{varParams}))
		variables = append(variables, mapJsonParams(v))
	}
	code, err := gojq.Compile(query, options...)
	if err != nil {
		return nil, err
	}
	return func(input any) gojq.Iter {
		return code.Run(input, variables...)
	}, nil
}

// WriteFormat writes jq results to stdout and copies them to stderr when tracing.
func WriteFormat(data []byte, v common.Values, expression string, trace bool) error {
	run, err := CompileJQ(expression, v)
	if err != nil {
		return err
	}
	input, err := decodeJSON(data)
	if err != nil {
		return err
	}
	return printFormat(run(input), trace)
}

// decodeJSON preserves integer precision for gojq, including inside arrays and objects.
func decodeJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("invalid JSON: multiple values")
		}
		return nil, err
	}
	return value, nil
}

func printFormat(iter gojq.Iter, trace bool) error {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	for {
		v, ok := iter.Next()
		if !ok {
			return nil
		}
		if err, ok := v.(error); ok {
			if halt, ok := err.(*gojq.HaltError); ok && halt.Value() == nil {
				return nil
			}
			return err
		}
		buffer.Reset()
		if err := encoder.Encode(v); err != nil {
			return err
		}
		if _, err := os.Stdout.Write(buffer.Bytes()); err != nil {
			return err
		}
		if trace {
			_, _ = os.Stderr.Write(buffer.Bytes())
		}
	}
}

// mapJsonParams exposes parameters to jq as plain values: JSON text is
// decoded the same way as the input document, anything else is a string.
func mapJsonParams(i common.Values) map[string]any {
	r := make(map[string]any, len(i))
	for k, v := range i {
		if v == nil {
			continue
		}
		if decoded, err := decodeJSON([]byte(*v)); err == nil {
			r[k] = decoded
		} else {
			r[k] = *v
		}
	}
	return r
}
