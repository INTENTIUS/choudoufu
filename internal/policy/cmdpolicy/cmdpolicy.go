// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package cmdpolicy is the evaluator behind -policy-command (GitHub issue
// #2478): it runs a command the operator named, writes the plan's JSON to
// its standard input, and reads a verdict from its standard output.
//
// The contract, which any language can meet (chant's TypeScript policies
// are one):
//
//   - The command line is run by the system shell (/bin/sh -c, or cmd /C on
//     Windows) in choudoufu's working directory, with choudoufu's
//     environment.
//   - Its standard input is the plan as "show -json" prints it. Nothing is
//     passed in an argument or a file.
//   - It prints one JSON document on standard output:
//     {"denials":[{"rule":"...","resource":"...","message":"..."}],
//     "warnings":[...]}. Both keys must be present and hold arrays; rule and
//     message must be non-empty strings; resource may be empty. Nothing else
//     may be printed on standard output.
//   - Exit status 0 means the policies ran, and their denials are in the
//     document. Any other status refuses the operation, as does a command
//     that cannot be found, does not finish in time, or prints anything
//     other than that document.
package cmdpolicy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"

	"github.com/intentius/choudoufu/internal/policy"
	"github.com/intentius/choudoufu/internal/policy/policyexec"
)

// Evaluator runs one command line.
type Evaluator struct {
	command string
}

// New returns the evaluator for the -policy-command value command.
func New(command string) policy.Evaluator {
	return &Evaluator{command: command}
}

// Name implements policy.Evaluator.
func (e *Evaluator) Name() string { return "policy command" }

// Evaluate implements policy.Evaluator.
func (e *Evaluator) Evaluate(ctx context.Context, in *policy.Input) (*policy.Result, error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", e.command)
	} else {
		cmd = exec.Command("/bin/sh", "-c", e.command)
	}
	out := policyexec.Run(ctx, cmd, in.PlanJSON)
	stderr := stderrNote(out.Stderr)

	switch {
	case errors.Is(out.Err, context.DeadlineExceeded):
		return nil, fmt.Errorf("%q did not finish within the time limit and was stopped%s", e.command, stderr)
	case errors.Is(out.Err, context.Canceled):
		return nil, fmt.Errorf("%q was stopped by an interrupt", e.command)
	case out.Err != nil:
		return nil, fmt.Errorf("%q could not be run: %w", e.command, out.Err)
	case notFound(out.ExitCode):
		return nil, fmt.Errorf("%q was not found: the shell could not run it (exit status %d)%s", e.command, out.ExitCode, stderr)
	case out.ExitCode != 0:
		return nil, fmt.Errorf("%q failed with exit status %d, so its policies did not run. A command reports a denial in its output and exits 0%s", e.command, out.ExitCode, stderr)
	case out.TooMuch:
		return nil, fmt.Errorf("%q printed more than %d bytes, which is not a policy result", e.command, policyexec.MaxOutput)
	}
	res, err := ParseResult(out.Stdout)
	if err != nil {
		return nil, fmt.Errorf("%q did not print a policy result: %w%s", e.command, err, stderr)
	}
	return res, nil
}

// notFound reports whether a shell's exit status says the command could not
// be found or run: 127 and 126 from a POSIX shell, 9009 from cmd.
func notFound(code int) bool {
	if runtime.GOOS == "windows" {
		return code == 9009
	}
	return code == 127 || code == 126
}

func stderrNote(stderr []byte) string {
	s := strings.TrimSpace(string(stderr))
	if s == "" {
		return "."
	}
	return ". It wrote on stderr:\n" + s
}

type wireResult struct {
	Denials  *[]wireFinding `json:"denials"`
	Warnings *[]wireFinding `json:"warnings"`
}

type wireFinding struct {
	Rule     *string `json:"rule"`
	Resource *string `json:"resource"`
	Message  *string `json:"message"`
}

// ParseResult reads the document a policy command prints. It is strict:
// unknown keys, missing keys, a null where an array belongs, an empty rule
// or message, and anything after the document are errors.
func ParseResult(stdout []byte) (*policy.Result, error) {
	if len(bytes.TrimSpace(stdout)) == 0 {
		return nil, errors.New("it printed nothing")
	}
	dec := json.NewDecoder(bytes.NewReader(stdout))
	dec.DisallowUnknownFields()
	var w wireResult
	if err := dec.Decode(&w); err != nil {
		return nil, fmt.Errorf("its output is not the result document (%s)", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("it printed more after the result document")
	}
	if w.Denials == nil || w.Warnings == nil {
		return nil, errors.New(`the result document must have both "denials" and "warnings", each an array`)
	}
	res := &policy.Result{}
	var err error
	if res.Denials, err = findings("denials", *w.Denials); err != nil {
		return nil, err
	}
	if res.Warnings, err = findings("warnings", *w.Warnings); err != nil {
		return nil, err
	}
	return res, nil
}

func findings(key string, in []wireFinding) ([]policy.Finding, error) {
	var out []policy.Finding
	for i, f := range in {
		if f.Rule == nil || strings.TrimSpace(*f.Rule) == "" {
			return nil, fmt.Errorf("%s[%d] has no rule", key, i)
		}
		if f.Message == nil || strings.TrimSpace(*f.Message) == "" {
			return nil, fmt.Errorf("%s[%d] has no message", key, i)
		}
		res := ""
		if f.Resource != nil {
			res = *f.Resource
		}
		out = append(out, policy.Finding{Rule: *f.Rule, Resource: res, Message: *f.Message})
	}
	return out, nil
}
