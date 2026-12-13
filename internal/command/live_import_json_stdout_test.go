// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// assertOneJSONDocument fails unless stdout holds exactly one JSON value
// and nothing after it but white space.
func assertOneJSONDocument(t *testing.T, stdout string) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewBufferString(stdout))
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("stdout does not start with a JSON document: %s\n%s", err, stdout)
	}
	if err := dec.Decode(&v); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout holds more than one JSON document (next read: %v):\n%s", err, stdout)
	}
	if _, ok := v.(map[string]any); !ok {
		t.Fatalf("stdout's JSON value is not an object:\n%s", stdout)
	}
}

// withProviderVersionWarning gives live-import-basic's provider block a
// version argument, which the configuration loader warns about on every
// run, so a mode with no warning of its own has one to place.
func withProviderVersionWarning(t *testing.T) {
	t.Helper()
	src, err := os.ReadFile("main.tf")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(src), "region = \"us-east-1\"", "region  = \"us-east-1\"\n  version = \">= 0.0.0\"", 1)
	if text == string(src) {
		t.Fatal("main.tf has no provider region line to add a version beside")
	}
	if err := os.WriteFile("main.tf", []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// With -json, stdout is exactly one JSON document, and the warnings a run
// has go to stderr.
func TestLiveImport_jsonKeepsWarningsOutOfStdout(t *testing.T) {
	const versionWarning = "Version constraints inside provider configuration blocks are deprecated"
	for name, tc := range map[string]struct {
		args    []string
		warn    func(*testing.T)
		warning string
	}{
		"-ids with no estate": {
			args:    []string{"-ids=pairs.jsonl"},
			warning: "No estate declared",
		},
		"-ids -imports-out": {
			args:    []string{"-ids=pairs.jsonl", "-imports-out=imports.tf"},
			warn:    withProviderVersionWarning,
			warning: versionWarning,
		},
		"-state": {
			args:    []string{"-state=import.tfstate", "-estate=live-unit"},
			warn:    withProviderVersionWarning,
			warning: versionWarning,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, done := newLiveImportCommand(t, importsTestCloud())
			writeImportsTestPairs(t)
			if tc.warn != nil {
				tc.warn(t)
			}
			code := c.Run(append([]string{"-no-color", "-json"}, tc.args...))
			output := done(t)
			if code != 0 {
				t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
			}
			assertOneJSONDocument(t, output.Stdout())
			if !strings.Contains(output.Stderr(), tc.warning) {
				t.Errorf("stderr does not carry the warning %q:\n%s", tc.warning, output.Stderr())
			}
		})
	}
}
