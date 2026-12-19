// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// SubprocessRunner executes each step by invoking the tcli binary as a
// subprocess. This deliberately reuses the CLI code path same
// argument-parsing, same module/command dispatch, same stdout format so
// scenario behavior is identical to what the equivalent bash pipe would do
// today. In-process execution is deferred to a later iteration.
//
// The pipeline's `parallelism` field is translated best-effort: for any
// value other than unset/1 we pass `-parallel` (tcli's boolean flag). Exact
// worker-count control requires an eventual `-parallelism <n>` addition
// to pkg/cmd.
type SubprocessRunner struct {
	// Binary is the path to the tcli executable. When empty, os.Executable()
	// is used, which is correct when the current process itself is tcli.
	Binary string

	// Stderr, if set, is where the child's stderr is copied. Defaults to
	// os.Stderr so tcli's logs surface during a pipeline run.
	Stderr io.Writer
}

var secretParams = map[string]struct{}{
	"-jwt": {},
}

// Run invokes tcli for one step, streams input records on stdin, captures
// stdout, and parses the JSON stream back into records.
func (r *SubprocessRunner) Run(ctx context.Context, s *Step, input []Record) ([]Record, error) {
	binary := r.Binary
	if binary == "" {
		self, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("locate tcli binary: %w", err)
		}
		binary = self
	}

	args, err := BuildArgs(s)
	if err != nil {
		return nil, err
	}

	// #nosec G204 -- shelling out to tcli is the runner's purpose; binary is
	// resolved via os.Executable() (or an explicitly-set field), and args are
	// derived from a Step that has already passed pipeline schema validation.
	cmd := exec.CommandContext(ctx, binary, args...)
	stderr := r.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	cmd.Stderr = stderr

	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	if len(input) > 0 {
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, fmt.Errorf("stdin pipe: %w", err)
		}
		go func() {
			defer func() { _ = stdin.Close() }()
			enc := json.NewEncoder(stdin)
			for _, rec := range input {
				_ = enc.Encode(rec)
			}
		}()
	}

	if err := cmd.Run(); err != nil {
		errorArgs := redactSecretArgs(args, secretParams)
		return nil, fmt.Errorf("tcli %s: %w", strings.Join(errorArgs, " "), err)
	}
	return parseRecords(stdout.Bytes())
}

func redactSecretArgs(args []string, secretParams map[string]struct{}) []string {
	redacted := slices.Clone(args)
	for i := 0; i+1 < len(redacted); i++ {
		if _, ok := secretParams[redacted[i]]; ok {
			redacted[i+1] = "******"
			i++
		}
	}
	return redacted
}

// BuildArgs turns a resolved Step into the CLI argument vector tcli expects.
// Exposed so callers writing custom runners can reuse the mapping.
func BuildArgs(s *Step) ([]string, error) {
	tokens := strings.Fields(s.Command)
	if n := len(tokens); n < 2 || n > 3 {
		return nil, fmt.Errorf("step %q: command must be \"<module> [<submodule>] <operation>\"", s.Name)
	}
	args := append([]string{}, tokens...)

	if s.Format != "" {
		args = append(args, "-format", s.Format)
	}
	if s.Validate != "" {
		args = append(args, "-validate", s.Validate)
	}
	if s.StatusCode != "" {
		args = append(args, "-status_code", s.StatusCode)
	}
	if s.Count > 0 {
		args = append(args, "-count", strconv.Itoa(s.Count))
	}
	if s.RetryCount != nil {
		args = append(args, "-retry_count", strconv.Itoa(*s.RetryCount))
	}
	if s.RetryStrategy != "" {
		args = append(args, "-retry_strategy", s.RetryStrategy)
	}
	if s.IgnoreErrors != nil && *s.IgnoreErrors {
		args = append(args, "-ignore_errors")
	}
	if s.Verbose != nil && *s.Verbose {
		args = append(args, "-v")
	}
	// parallelism 0 (auto) or >1 both map to tcli's boolean -parallel;
	// exact worker count is not currently propagatable.
	if s.Parallelism != nil && (*s.Parallelism == 0 || *s.Parallelism > 1) {
		args = append(args, "-parallel")
	}
	if s.BasePath != nil && *s.BasePath != "" {
		args = append(args, "-base_path", *s.BasePath)
	}
	if s.Scheme != nil && *s.Scheme != "" {
		args = append(args, "-scheme", *s.Scheme)
	}
	if s.Server != nil && *s.Server != "" {
		args = append(args, "-server", *s.Server)
	}
	if s.Jwt != nil && *s.Jwt != "" {
		args = append(args, "-jwt", *s.Jwt)
	}
	if s.Body != nil {
		body, err := encodeValue(s.Body)
		if err != nil {
			return nil, fmt.Errorf("step %q: body: %w", s.Name, err)
		}
		args = append(args, "-body", body)
	}
	// sorted so the command line is stable across runs
	for _, k := range slices.Sorted(maps.Keys(s.Params)) {
		v, err := encodeValue(s.Params[k])
		if err != nil {
			return nil, fmt.Errorf("step %q: param %q: %w", s.Name, k, err)
		}
		args = append(args, "-"+k, v)
	}
	return args, nil
}

// encodeValue turns a step value into a flag value: strings pass through,
// everything else is JSON-encoded so objects and lists arrive as JSON
// rather than Go syntax.
func encodeValue(v any) (string, error) {
	if s, ok := v.(string); ok {
		return s, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// parseRecords reads a stream of JSON values from tcli's stdout. Values
// come from writeResult (fmt.Println or -format), one per line. Objects become records
// directly; arrays are flattened so a list endpoint like findPetsByStatus
// yields one record per element (matching how a downstream jq expression
// would iterate them). Scalar top-level values are ignored - no established
// convention for turning a bare number/string into a record.
//
// Output that cannot be decoded and does not start with '{' or '[' (a bare
// id, an HTML page, a multipart body) is a text response: it becomes one
// record {"text": <output, outer whitespace trimmed>}, so a step's outputs
// can read it. Output that starts with '{' or '[' and fails to decode is
// malformed JSON and stays an error.
func parseRecords(data []byte) ([]Record, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var out []Record
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			if err == io.EOF {
				return out, nil
			}
			if trimmed[0] != '{' && trimmed[0] != '[' {
				return []Record{{"text": string(trimmed)}}, nil
			}
			return nil, fmt.Errorf("decode tcli output: %w", err)
		}
		switch x := v.(type) {
		case map[string]any:
			out = append(out, x)
		case []any:
			for _, elem := range x {
				if m, ok := elem.(map[string]any); ok {
					out = append(out, m)
				}
			}
		}
	}
}
