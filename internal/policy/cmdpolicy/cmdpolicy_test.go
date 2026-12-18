// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cmdpolicy

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/intentius/choudoufu/internal/policy"
)

const plan = `{"format_version":"1.2","resource_changes":[{"address":"null_resource.a","type":"null_resource"}]}`

func script(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test commands are POSIX shell scripts")
	}
	p := filepath.Join(t.TempDir(), "judge.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func eval(t *testing.T, command string, timeout time.Duration) (*policy.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return New(command).Evaluate(ctx, &policy.Input{PlanJSON: []byte(plan)})
}

func TestCommandDenies(t *testing.T) {
	// The plan arrives on stdin, and nowhere else: the script reads it and
	// denies the address it finds there.
	cmd := script(t, `addr=$(sed -n 's/.*"address":"\([^"]*\)".*/\1/p')
printf '{"denials":[{"rule":"no-null","resource":"%s","message":"null resources are not allowed"}],"warnings":[{"rule":"w","resource":"","message":"heads up"}]}\n' "$addr"
`)
	res, err := eval(t, cmd, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Denials) != 1 || res.Denials[0].Resource != "null_resource.a" || res.Denials[0].Rule != "no-null" {
		t.Fatalf("denials %+v", res.Denials)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Message != "heads up" {
		t.Fatalf("warnings %+v", res.Warnings)
	}
}

func TestCommandPasses(t *testing.T) {
	cmd := script(t, `cat >/dev/null; echo '{"denials":[],"warnings":[]}'`)
	res, err := eval(t, cmd, 10*time.Second)
	if err != nil || res.Denied() {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestCommandRefusals(t *testing.T) {
	cases := map[string]struct {
		command string
		body    string
		timeout time.Duration
		want    string
	}{
		"crashes":         {body: `echo 'stack trace here' >&2; exit 3`, want: "failed with exit status 3"},
		"denies by exit":  {body: `echo '{"denials":[],"warnings":[]}'; exit 1`, want: "failed with exit status 1"},
		"hangs":           {body: `sleep 30`, timeout: 300 * time.Millisecond, want: "did not finish within the time limit"},
		"prints garbage":  {body: `echo 'all good!'`, want: "did not print a policy result"},
		"prints nothing":  {body: `exit 0`, want: "it printed nothing"},
		"prints {}":       {body: `echo '{}'`, want: `must have both "denials" and "warnings"`},
		"null denials":    {body: `echo '{"denials":null,"warnings":[]}'`, want: `must have both`},
		"unknown key":     {body: `echo '{"denials":[],"warnings":[],"verdict":"pass"}'`, want: "not the result document"},
		"two documents":   {body: `echo '{"denials":[],"warnings":[]}{"denials":[],"warnings":[]}'`, want: "more after the result document"},
		"denial no rule":  {body: `echo '{"denials":[{"message":"x"}],"warnings":[]}'`, want: "denials[0] has no rule"},
		"missing command": {command: "choudoufu-no-such-policy-command-xyz", want: "was not found"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cmd := tc.command
			if cmd == "" {
				cmd = script(t, tc.body)
			} else if runtime.GOOS == "windows" {
				t.Skip("POSIX shell")
			}
			timeout := tc.timeout
			if timeout == 0 {
				timeout = 10 * time.Second
			}
			start := time.Now()
			res, err := eval(t, cmd, timeout)
			if err == nil {
				t.Fatalf("accepted: %+v", res)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q, want it to contain %q", err, tc.want)
			}
			if name == "hangs" && time.Since(start) > 5*time.Second {
				t.Fatalf("a hung command was not stopped promptly (%s)", time.Since(start))
			}
		})
	}
}

func TestCommandStoppedByInterrupt(t *testing.T) {
	cmd := script(t, `sleep 30`)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	start := time.Now()
	_, err := New(cmd).Evaluate(ctx, &policy.Input{PlanJSON: []byte(plan)})
	if err == nil || !strings.Contains(err.Error(), "stopped by an interrupt") {
		t.Fatalf("got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("not stopped promptly")
	}
}
