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
//     "warnings":[...]}. Both keys must be present, once each and in lower
//     case, and hold arrays; rule and message must be non-empty strings;
//     resource may be empty. Nothing else may be printed on standard
//     output.
//   - Exit status 0 means the policies ran, and their denials are in the
//     document. Any other status refuses the operation, as does a command
//     that cannot be found, does not finish in time, or prints anything
//     other than that document.
package cmdpolicy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"sort"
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
	case out.LeftChild:
		return nil, fmt.Errorf("%q exited and left a process running, which choudoufu stopped. A policy command must finish what it starts before it exits, so its result is not read%s", e.command, stderr)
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

// ParseResult reads the document a policy command prints. It is strict,
// and says which rule a document breaks:
//
//   - the output is exactly one JSON object, with nothing after it;
//   - its keys are exactly "denials" and "warnings", each once, in lower
//     case: a key in another case, a key given twice (where the last would
//     otherwise win and could drop a denial), and any other key are errors;
//   - each holds an array (not null) of objects whose keys are "rule",
//     "resource" and "message", under the same rules;
//   - rule and message are non-empty strings; resource is a string, or null
//     or absent for none.
func ParseResult(stdout []byte) (*policy.Result, error) {
	if len(bytes.TrimSpace(stdout)) == 0 {
		return nil, errors.New("it printed nothing")
	}
	v, err := policy.DecodeStrictJSON(stdout)
	var dup *policy.DuplicateKeyError
	switch {
	case errors.As(err, &dup):
		return nil, fmt.Errorf("its result document is ambiguous: %w", err)
	case errors.Is(err, policy.ErrTrailingData):
		return nil, errors.New("it printed more after the result document")
	case err != nil:
		return nil, fmt.Errorf("its output is not the result document (%s)", err)
	}
	doc, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("its output is not the result document: it is not a JSON object")
	}
	if err := checkKeys("", doc, []string{"denials", "warnings"}); err != nil {
		return nil, fmt.Errorf("its output is not the result document: %w", err)
	}
	denials, okD := doc["denials"].([]any)
	warnings, okW := doc["warnings"].([]any)
	if !okD || !okW {
		return nil, errors.New(`the result document must have both "denials" and "warnings", each an array`)
	}
	res := &policy.Result{}
	if res.Denials, err = findings("denials", denials); err != nil {
		return nil, err
	}
	if res.Warnings, err = findings("warnings", warnings); err != nil {
		return nil, err
	}
	return res, nil
}

// checkKeys refuses a key of obj that is not one of known, naming it, and
// says so separately when it is a known key in another case. path prefixes
// the message ("denials[0]: ").
func checkKeys(path string, obj map[string]any, known []string) error {
	prefix := ""
	if path != "" {
		prefix = path + ": "
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if slices.Contains(known, k) {
			continue
		}
		for _, want := range known {
			if strings.EqualFold(k, want) {
				return fmt.Errorf(`%skey %q is %q in another case; keys are lower case`, prefix, k, want)
			}
		}
		return fmt.Errorf("%sunknown key %q", prefix, k)
	}
	return nil
}

func findings(key string, in []any) ([]policy.Finding, error) {
	var out []policy.Finding
	for i, item := range in {
		path := fmt.Sprintf("%s[%d]", key, i)
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s is not an object", path)
		}
		if err := checkKeys(path, obj, []string{"rule", "resource", "message"}); err != nil {
			return nil, err
		}
		str := func(name string) (string, bool, error) {
			v, present := obj[name]
			if !present || v == nil {
				return "", false, nil
			}
			s, ok := v.(string)
			if !ok {
				return "", false, fmt.Errorf("%s: %q is not a string", path, name)
			}
			return s, true, nil
		}
		rule, _, err := str("rule")
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(rule) == "" {
			return nil, fmt.Errorf("%s has no rule", path)
		}
		msg, _, err := str("message")
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(msg) == "" {
			return nil, fmt.Errorf("%s has no message", path)
		}
		res, _, err := str("resource")
		if err != nil {
			return nil, err
		}
		out = append(out, policy.Finding{Rule: rule, Resource: res, Message: msg})
	}
	return out, nil
}
