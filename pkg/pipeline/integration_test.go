// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

package pipeline_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hpinc/tcli/internal/petstoretest"
	"github.com/hpinc/tcli/pkg/pipeline"
)

// Integration tests exercise the full stack: pipeline YAML -> Executor ->
// SubprocessRunner -> tcli binary -> local test-server HTTP -> assertions
// on the pipeline's runtime state.
//
// Gated on TCLI_INTEGRATION so the default `go test` stays fast. CI should
// set the env var to run them.

func integrationEnabled(t *testing.T) {
	t.Helper()
	if os.Getenv("TCLI_INTEGRATION") == "" {
		t.Skip("set TCLI_INTEGRATION=1 to run integration tests")
	}
}

// buildOnce compiles the tcli binary once per test package invocation.
// The subprocess runner needs an actual executable go run would be
// simpler but re-compiles on every step, which is far too slow.
var (
	buildOnce sync.Once
	buildBin  string
	buildErr  error
)

func tcliBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "tcli-integration-*")
		if err != nil {
			buildErr = err
			return
		}
		buildBin = filepath.Join(dir, "tcli")
		cwd, _ := os.Getwd()
		repoRoot := filepath.Join(cwd, "..", "..")
		cmd := exec.Command("go", "build", "-o", buildBin, "./cmd")
		cmd.Dir = repoRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build tcli: %w: %s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return buildBin
}

// runPipelineAgainst spins up the fake petstore, points the given YAML
// template at it, then runs it via SubprocessRunner and returns final state.
// yamlTemplate must contain one %s where the server host:port goes.
func runPipelineAgainst(t *testing.T, yamlTemplate string) *pipeline.State {
	t.Helper()
	state, err := tryPipelineAgainst(t, yamlTemplate)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return state
}

// tryPipelineAgainst is runPipelineAgainst for a test that expects the run
// to fail: it returns the error and the state of the steps that ran.
func tryPipelineAgainst(t *testing.T, yamlTemplate string) (*pipeline.State, error) {
	t.Helper()

	binary := tcliBinary(t)
	server := petstoretest.NewServer()
	t.Cleanup(server.Close)

	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	// Point the subprocess at the source-tree tools/ so it finds petstore.json.
	cwd, _ := os.Getwd()
	repoRoot := filepath.Join(cwd, "..", "..")
	t.Setenv("TCLI_CONFIG_ROOT", filepath.Join(repoRoot, "tools"))

	yaml := fmt.Sprintf(yamlTemplate, u.Host)
	file := filepath.Join(t.TempDir(), "pipeline.yaml")
	if err := os.WriteFile(file, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}

	p, err := pipeline.Load(file)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	runner := &pipeline.SubprocessRunner{Binary: binary}
	return pipeline.NewExecutor(runner).Run(context.Background(), p)
}

func assertSucceeded(t *testing.T, state *pipeline.State, names ...string) {
	t.Helper()
	for _, name := range names {
		r := state.Get(name)
		if r == nil {
			t.Errorf("step %q: no result recorded", name)
			continue
		}
		if r.Status != pipeline.StatusSucceeded {
			t.Errorf("step %q: status=%s, err=%v", name, r.Status, r.Err)
		}
	}
}

const crudYAML = `
name: integration-crud
defaults:
  server: %s
  scheme: http
variables:
  petCount: 3
  status_notfound: 404
steps:
  - name: seed
    command: utils echo
    format: 'range(1;${{ variables.petCount }}+1) | {body: {id:., name:.|tostring, photourls:[.|tostring]}}'
  - name: create
    command: petstore pet addPet
    inputFrom: seed
    format: '{petId:.id}'
  - name: read
    command: petstore pet getPetById
    inputFrom: create
    format: '{petId:.id, api_key:.id}'
  - name: delete
    command: petstore pet deletePet
    inputFrom: read
    format: '{petId:.message}'
  - name: verify_gone
    command: petstore pet getPetById
    inputFrom: delete
    statusCode: ${{ variables.status_notfound }}
`

func TestIntegration_PetstoreCrud(t *testing.T) {
	integrationEnabled(t)
	state := runPipelineAgainst(t, crudYAML)
	assertSucceeded(t, state, "seed", "create", "read", "delete", "verify_gone")
	if got := len(state.Get("create").Records); got != 3 {
		t.Errorf("create produced %d records, want 3", got)
	}
}

const dagYAML = `
name: integration-dag
defaults:
  server: %s
  scheme: http
variables:
  petId: 4242
  status_notfound: 404
steps:
  - name: create_one
    command: petstore pet addPet
    body:
      id: ${{ variables.petId }}
      name: fido
      photoUrls: ["http://img.example/fido.png"]
    outputs:
      newId: .id
  - name: read_by_id
    command: petstore pet getPetById
    params:
      petId: ${{ steps.create_one.outputs.newId }}
  - name: search_by_status
    command: petstore pet findPetsByStatus
    params:
      status: available
    dependsOn: [create_one]
  - name: delete_one
    command: petstore pet deletePet
    params:
      petId: ${{ steps.create_one.outputs.newId }}
    dependsOn: [read_by_id, search_by_status]
  - name: verify_gone
    command: petstore pet getPetById
    params:
      petId: ${{ steps.create_one.outputs.newId }}
    dependsOn: [delete_one]
    statusCode: ${{ variables.status_notfound }}
`

func TestIntegration_PetstoreDag(t *testing.T) {
	integrationEnabled(t)
	state := runPipelineAgainst(t, dagYAML)
	assertSucceeded(t, state,
		"create_one", "read_by_id", "search_by_status", "delete_one", "verify_gone")

	// Scalar-reference resolution: created id (from response) should be 4242
	// and delete_one used that value to remove the correct pet proven by
	// verify_gone returning 404.
	newId := state.Get("create_one").Outputs["newId"]
	if newId != float64(4242) {
		t.Errorf("create_one.outputs.newId = %v, want 4242", newId)
	}
}

func TestIntegration_ValidateAndFormat(t *testing.T) {
	integrationEnabled(t)
	state := runPipelineAgainst(t, `
name: validation
defaults:
  server: %s
  scheme: http
  retryCount: 0
  validate: 'false'
steps:
  - name: create
    command: petstore pet addPet
    body: {id: 1, name: fido}
    validate: '.status_code == 200 and .id == 1'
    format: '{petId:.id}'
  - name: read
    command: petstore pet getPetById
    inputFrom: create
    validate: '.status_code == 200 and .id == 1'
    format: '{petId:.id}'
`)
	assertSucceeded(t, state, "create", "read")
	if got := state.Get("read").Records; len(got) != 1 || fmt.Sprint(got[0]["petId"]) != "1" {
		t.Fatalf("unexpected output: %v", got)
	}
}

// TestIntegration_RetryStrategy checks that retryStrategy reaches the step's
// tcli process: with the default strategy, 50 retries would take over 20
// minutes, but this one waits 0.5s twice and then stops.
func TestIntegration_RetryStrategy(t *testing.T) {
	integrationEnabled(t)
	start := time.Now()
	state, err := tryPipelineAgainst(t, `
name: strategy
defaults:
  server: %s
  scheme: http
  retryCount: 50
  retryStrategy: 'if .attempt > 2 then null else 0.5 end'
steps:
  - name: missing
    command: petstore pet getPetById
    params: {petId: 999}
    validate: '.status_code == 200'
`)
	if err == nil {
		t.Fatal("expected the run to fail")
	}
	if r := state.Get("missing"); r == nil || r.Status != pipeline.StatusFailed {
		t.Fatalf("result = %+v", r)
	}
	if elapsed := time.Since(start); elapsed < time.Second || elapsed > 10*time.Second {
		t.Fatalf("took %v, want two 0.5s waits", elapsed)
	}
}

// TestIntegration_ExampleWaitForIndex runs the example pipeline against a
// server whose search index lags by a second, so wait_for_index must retry.
func TestIntegration_ExampleWaitForIndex(t *testing.T) {
	integrationEnabled(t)
	binary := tcliBinary(t)
	const delay = time.Second
	server := petstoretest.NewServerWithIndexDelay(delay)
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()
	repoRoot := filepath.Join(cwd, "..", "..")
	t.Setenv("TCLI_CONFIG_ROOT", filepath.Join(repoRoot, "tools"))
	t.Setenv("PETSTORE_SERVER", u.Host)

	p, err := pipeline.Load(filepath.Join(repoRoot, "examples", "pipeline", "petstore_wait_for_index.yaml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	start := time.Now()
	state, err := pipeline.NewExecutor(&pipeline.SubprocessRunner{Binary: binary}).Run(context.Background(), p)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertSucceeded(t, state, "create", "wait_for_index", "cleanup")
	if got := state.Get("wait_for_index").Records; len(got) != 1 || fmt.Sprint(got[0]["petId"]) != "5150" {
		t.Fatalf("wait_for_index output = %v", got)
	}
	if elapsed := time.Since(start); elapsed < delay {
		t.Fatalf("took %v; wait_for_index should have waited for the index", elapsed)
	}
}

func TestIntegration_VerboseRetries(t *testing.T) {
	integrationEnabled(t)
	for _, tc := range []struct {
		name              string
		verbose, validate bool
	}{
		{"validated verbose", true, true}, {"validated quiet", false, true}, {"standard verbose", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					if tc.validate {
						w.WriteHeader(404)
					} else {
						w.WriteHeader(500)
					}
					fmt.Fprint(w, `{}`)
					return
				}
				fmt.Fprint(w, `{"id":1}`)
			}))
			defer server.Close()
			u, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("TCLI_CONFIG_ROOT", filepath.Join(cwd, "..", "..", "tools"))
			args := []string{"petstore", "pet", "getPetById", "-petId", "1", "-server", u.Host, "-scheme", "http", "-retry_count", "1", "-retry_strategy", "0", "-format", "{petId:.id}"}
			if tc.validate {
				args = append(args, "-validate", ".status_code == 200 and .id == 1")
			}
			if tc.verbose {
				args = append(args, "-v")
			}
			cmd := exec.Command(tcliBinary(t), args...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("run: %v, stderr: %s", err, stderr.String())
			}
			if calls != 2 {
				t.Fatalf("calls=%d", calls)
			}
			if got := strings.Contains(stderr.String(), "HTTP retry 1/1"); got != tc.verbose {
				t.Fatalf("verbose=%v stderr=%q", tc.verbose, stderr.String())
			}
			if strings.Contains(stdout.String(), "retry") || !strings.Contains(stdout.String(), `"petId":1`) {
				t.Fatalf("stdout=%q", stdout.String())
			}
		})
	}
}

func TestIntegration_EchoValidationAndFormat(t *testing.T) {
	integrationEnabled(t)
	binary := tcliBinary(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TCLI_CONFIG_ROOT", filepath.Join(cwd, "..", "..", "tools"))
	for _, tc := range []struct {
		name, expression, wantError string
	}{
		{"accepted", ".id == 1", ""},
		{"rejected", ".id == 2", "response validation failed"},
		{"evaluation error", ".id", "expression must produce exactly one boolean"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(binary, "utils", "echo", "-data", `{"id":1}`, "-validate", tc.expression, "-retry_count", "0", "-format", `{petId: .id}`)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()
			if tc.wantError != "" {
				if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.wantError) ||
					!strings.Contains(stderr.String(), `{"id":1}`) {
					t.Fatalf("err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
				}
				return
			}
			if err != nil || strings.TrimSpace(stdout.String()) != `{"petId":1}` {
				t.Fatalf("err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
			}
		})
	}
}

func TestIntegration_HTTPValidationRejectsPlainText(t *testing.T) {
	integrationEnabled(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "pet not found", http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TCLI_CONFIG_ROOT", filepath.Join(cwd, "..", "..", "tools"))
	cmd := exec.Command(tcliBinary(t), "petstore", "pet", "getPetById", "-petId", "1",
		"-server", server.Listener.Addr().String(), "-scheme", "http", "-retry_count", "0",
		"-validate", ".status_code == 200", "-format", `{petId:.id}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "response validation failed") ||
		!strings.Contains(stderr.String(), "pet not found") {
		t.Fatalf("err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
}

func TestIntegration_ValidationRejectsLegacyExtension(t *testing.T) {
	integrationEnabled(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TCLI_CONFIG_ROOT", filepath.Join(cwd, "..", "..", "tools"))
	cmd := exec.Command(tcliBinary(t), "tcp", "wait_for_server", "-validate", "true", "-retry_count", "0")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "does not support result validation") {
		t.Fatalf("err=%v output=%s", err, out)
	}
}
