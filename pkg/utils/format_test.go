package utils

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/hpinc/tcli/pkg/common"
)

func TestWriteFormat_Trace(t *testing.T) {
	jsonData := []byte(`{"id":1, "name":"test"}`)
	values := make(common.Values)

	t.Run("WithoutTrace", func(t *testing.T) {
		oldStdout := os.Stdout
		oldStderr := os.Stderr

		rOut, wOut, _ := os.Pipe()
		rErr, wErr, _ := os.Pipe()

		os.Stdout = wOut
		os.Stderr = wErr

		// Execute without trace
		formatErr := WriteFormat(jsonData, values, ".", false)

		wOut.Close()
		wErr.Close()

		os.Stdout = oldStdout
		os.Stderr = oldStderr
		if formatErr != nil {
			t.Fatal(formatErr)
		}

		var bufOut bytes.Buffer
		io.Copy(&bufOut, rOut)
		outStr := bufOut.String()

		var bufErr bytes.Buffer
		io.Copy(&bufErr, rErr)
		errStr := bufErr.String()

		if !strings.Contains(outStr, `"id":1`) {
			t.Errorf("Expected stdout to contain JSON, got: %s", outStr)
		}
		if len(errStr) > 0 {
			t.Errorf("Expected empty stderr without trace, got: %s", errStr)
		}
	})

	t.Run("WithTrace", func(t *testing.T) {
		oldStdout := os.Stdout
		oldStderr := os.Stderr

		rOut, wOut, _ := os.Pipe()
		rErr, wErr, _ := os.Pipe()

		os.Stdout = wOut
		os.Stderr = wErr

		// Execute with trace
		formatErr := WriteFormat(jsonData, values, ".", true)

		wOut.Close()
		wErr.Close()

		os.Stdout = oldStdout
		os.Stderr = oldStderr
		if formatErr != nil {
			t.Fatal(formatErr)
		}

		var bufOut bytes.Buffer
		io.Copy(&bufOut, rOut)
		outStr := bufOut.String()

		var bufErr bytes.Buffer
		io.Copy(&bufErr, rErr)
		errStr := bufErr.String()

		if !strings.Contains(outStr, `"id":1`) {
			t.Errorf("Expected stdout to contain JSON, got: %s", outStr)
		}
		if !strings.Contains(errStr, `"id":1`) {
			t.Errorf("Expected stderr to contain JSON with trace, got: %s", errStr)
		}
	})
}

func TestCompileJQParamsArePlainValues(t *testing.T) {
	petID, name, tags := "7", "doggie", `["a","b"]`
	values := common.Values{"petId": &petID, "name": &name, "tags": &tags, "unset": nil}
	for _, expr := range []string{
		`$params.petId == 7`,
		`$params.petId + 1 == 8`,
		`$params.name == "doggie"`,
		`$params.tags == ["a","b"]`,
		`$params | has("unset") | not`,
	} {
		run, err := CompileJQ(expr, values)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := run(nil).Next(); got != true {
			t.Errorf("%s = %#v, want true", expr, got)
		}
	}
}

func TestWriteFormatPreservesLargeIntegers(t *testing.T) {
	param := `{"id":123456789012345678901234567890}`
	tests := []struct {
		name, input, expression, want string
	}{
		{"nested identity", `{"values":[9007199254740993,-123456789012345678901234567890,1.25]}`, `.`, `{"values":[9007199254740993,-123456789012345678901234567890,1.25]}`},
		{"arithmetic", `{"id":123456789012345678901234567890}`, `.id + 1`, `123456789012345678901234567891`},
		{"parameter arithmetic", `null`, `$params.value.id + 1`, `123456789012345678901234567891`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			old := os.Stdout
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			os.Stdout = w
			defer func() { os.Stdout = old; r.Close() }()
			err = WriteFormat([]byte(tc.input), common.Values{"value": &param}, tc.expression, false)
			w.Close()
			if err != nil {
				t.Fatal(err)
			}
			output, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			if got := string(output); got != tc.want+"\n" {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDecodeJSONRejectsMultipleValues(t *testing.T) {
	if _, err := decodeJSON([]byte(`1 2`)); err == nil {
		t.Fatal("expected an error for multiple JSON values")
	}
}
