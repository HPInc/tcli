// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package utils

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"strings"

	"github.com/hpinc/tcli/pkg/common"

	"github.com/itchyny/gojq"
)

const (
	varParams = "$params"
)

// DoFormat writes formatted output and exits on error.
func DoFormat(data []byte, v common.Values, expression string, trace bool) {
	if err := WriteFormat(data, v, expression, trace); err != nil {
		log.Fatalln(err)
	}
}

// WriteFormat writes jq results to stdout and copies them to stderr when tracing.
func WriteFormat(data []byte, v common.Values, expression string, trace bool) error {
	query, err := gojq.Parse(expression)
	if err != nil {
		return err
	}
	var options []gojq.CompilerOption
	var variables []any
	if strings.Contains(expression, varParams) {
		options = append(options, gojq.WithVariables([]string{varParams}))
		variables = append(variables, mapJsonParams(v))
	}
	code, err := gojq.Compile(query, options...)
	if err != nil {
		return err
	}
	var input any
	if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	return printFormat(code.Run(input, variables...), trace)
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

func mapJsonParams(i common.Values) map[string]any {
	r := make(map[string]any)
	for k, v := range i {
		js, _ := common.TryUnmarshalJson(v)
		if js != nil {
			r[k] = js
		} else {
			r[k] = v
		}
	}
	return r
}
