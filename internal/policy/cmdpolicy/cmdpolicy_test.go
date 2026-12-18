// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cmdpolicy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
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

// GitHub issue #2488: the result document is read strictly. Exactly the two
// keys, in lower case, each once; the same for each finding's keys. Each
// problem has its own message.
func TestParseResultStrict(t *testing.T) {
	for name, tc := range map[string]struct{ doc, want string }{
		"keys in upper case":      {`{"DENIALS":[],"WARNINGS":[]}`, `"DENIALS" is "denials" in another case`},
		"one key in another case": {`{"denials":[],"Warnings":[]}`, `"Warnings" is "warnings" in another case`},
		"a duplicate key drops a denial": {
			`{"denials":[{"rule":"r","resource":"","message":"m"}],"warnings":[],"denials":[]}`,
			`"denials" appears twice`,
		},
		"a duplicate warnings key": {`{"denials":[],"warnings":[],"warnings":[]}`, `"warnings" appears twice`},
		"a finding key in another case": {
			`{"denials":[{"Rule":"r","message":"m"}],"warnings":[]}`,
			`denials[0]: key "Rule" is "rule" in another case`,
		},
		"a duplicate finding key": {
			`{"denials":[{"rule":"r","message":"m","message":"other"}],"warnings":[]}`,
			`denials[0]: key "message" appears twice`,
		},
		"a duplicate key deep inside": {
			`{"denials":[],"warnings":[{"rule":"r","message":"m","resource":"a","resource":"b"}]}`,
			`warnings[0]: key "resource" appears twice`,
		},
		"an unknown finding key":          {`{"denials":[{"rule":"r","message":"m","severity":"high"}],"warnings":[]}`, `denials[0]: unknown key "severity"`},
		"an unknown key":                  {`{"denials":[],"warnings":[],"verdict":"pass"}`, `unknown key "verdict"`},
		"a finding that is not an object": {`{"denials":["no"],"warnings":[]}`, `denials[0] is not an object`},
		"a rule that is not a string":     {`{"denials":[{"rule":1,"message":"m"}],"warnings":[]}`, `denials[0]: "rule" is not a string`},
		"not an object":                   {`[]`, `not a JSON object`},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := ParseResult([]byte(tc.doc))
			if err == nil {
				t.Fatalf("accepted: %+v", res)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q, want %q", err, tc.want)
			}
		})
	}
	// What was accepted before still is.
	res, err := ParseResult([]byte(`{"warnings":[{"rule":"w","message":"m","resource":null}],"denials":[{"rule":"r","resource":"a.b","message":"no"}]}` + "\n"))
	if err != nil || len(res.Denials) != 1 || res.Denials[0] != (policy.Finding{Rule: "r", Resource: "a.b", Message: "no"}) || len(res.Warnings) != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
}

// GitHub issue #2488: a command that leaves a process behind is refused
// with a message that says so, and the process is stopped, on every way the
// command can end.
func TestCommandLeavesAChildBehind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell and process groups")
	}
	for name, tc := range map[string]struct {
		body string
		want string
	}{
		"holding stdout": {
			body: `cat >/dev/null; sleep 60 & echo $! > "$PIDFILE"; echo '{"denials":[],"warnings":[]}'`,
			want: "left a process running",
		},
		"not holding stdout": {
			body: `cat >/dev/null; sleep 60 >/dev/null 2>&1 </dev/null & echo $! > "$PIDFILE"; echo '{"denials":[],"warnings":[]}'`,
			want: "left a process running",
		},
		"and failing": {
			body: `cat >/dev/null; sleep 60 >/dev/null 2>&1 </dev/null & echo $! > "$PIDFILE"; exit 4`,
			want: "left a process running",
		},
	} {
		t.Run(name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			t.Setenv("PIDFILE", pidFile)
			cmd := script(t, tc.body)
			start := time.Now()
			res, err := eval(t, cmd, 20*time.Second)
			if err == nil {
				t.Fatalf("accepted: %+v", res)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q, want %q", err, tc.want)
			}
			if time.Since(start) > 10*time.Second {
				t.Errorf("took %s", time.Since(start))
			}
			pid := readPID(t, pidFile)
			deadline := time.Now().Add(3 * time.Second)
			for processAlive(pid) {
				if time.Now().After(deadline) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatalf("the child %d is still running", pid)
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// processAlive reports whether pid runs and is not a zombie waiting to be
// reaped.
func processAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	return !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}
