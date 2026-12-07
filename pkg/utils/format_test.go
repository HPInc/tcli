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
