// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package regopolicy is the evaluator for *.rego files in a -policies
// directory (GitHub issue #2478). It runs the opa program found on PATH and
// does not link OPA.
//
// What it does, in order:
//
//   - finds opa on PATH and refuses one older than 1.0, or none, saying how
//     to install it;
//   - parses each file with "opa parse", skipping *_test.rego, and refuses
//     the directory when package main has no deny, violation or warn rule
//     (or a deny_<name>, violation_<name> or warn_<name> one), listing the
//     packages it found; a hold rule is an error;
//   - writes OPA's own capabilities less http.send, net.lookup_ip_addr and
//     opa.runtime to a temporary file, so a policy reaches neither the
//     network nor the environment;
//   - runs "opa eval --format json --strict-builtin-errors --capabilities
//     <file> --timeout <limit> --stdin-input --data <file>... data.main",
//     with the plan on stdin, so a builtin that fails is an error rather
//     than a rule that quietly does not fire;
//   - counts deny and violation values as denials and warn values as
//     warnings.
package regopolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/intentius/choudoufu/internal/policy"
	"github.com/intentius/choudoufu/internal/policy/policyexec"
)

// Package is the Rego package whose rules are read.
const Package = "main"

// installHint is how to get opa, for the refusal when it is missing or old.
const installHint = "Install OPA 1.0 or later (https://www.openpolicyagent.org/docs/latest/#1-download-opa) and put the opa program on PATH. choudoufu does not download it."

// denied are the capabilities left out of what a policy may call.
var denied = map[string]bool{
	"http.send":          true,
	"net.lookup_ip_addr": true,
	"opa.runtime":        true,
}

var ruleName = regexp.MustCompile(`^(deny|violation|warn)(_[A-Za-z0-9_]+)?$`)
var holdName = regexp.MustCompile(`^hold(_[A-Za-z0-9_]+)?$`)

// Evaluator runs opa.
type Evaluator struct{}

// New returns the Rego evaluator.
func New() policy.Evaluator { return &Evaluator{} }

// Name implements policy.Evaluator.
func (e *Evaluator) Name() string { return "rego" }

// Preflight implements policy.Preflighter: opa is installed and recent
// enough, and the files parse and hold rules choudoufu reads.
func (e *Evaluator) Preflight(ctx context.Context, dir string, files []string) error {
	_, _, err := prepare(ctx, files)
	return err
}

// Evaluate implements policy.Evaluator.
func (e *Evaluator) Evaluate(ctx context.Context, in *policy.Input) (*policy.Result, error) {
	opa, files, err := prepare(ctx, in.Files)
	if err != nil {
		return nil, err
	}
	caps, cleanup, err := capabilitiesFile(ctx, opa)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	args := []string{"eval", "--format", "json", "--strict-builtin-errors", "--capabilities", caps}
	if deadline, ok := ctx.Deadline(); ok {
		limit := time.Until(deadline)
		if limit <= 0 {
			return nil, context.DeadlineExceeded
		}
		args = append(args, "--timeout", limit.String())
	}
	args = append(args, "--stdin-input")
	for _, f := range files {
		args = append(args, "--data", f)
	}
	args = append(args, "data."+Package)

	out := policyexec.Run(ctx, exec.Command(opa, args...), in.PlanJSON)
	if err := runErr(out, "opa eval"); err != nil {
		return nil, err
	}
	return readEval(out.Stdout, out.ExitCode, out.Stderr)
}

// prepare finds opa, checks its version and parses the files, returning the
// path to opa and the files to load.
func prepare(ctx context.Context, all []string) (string, []string, error) {
	opa, err := exec.LookPath("opa")
	if err != nil {
		return "", nil, fmt.Errorf("the *.rego policies need the opa program, and it is not on PATH. %s", installHint)
	}
	if err := checkVersion(ctx, opa); err != nil {
		return "", nil, err
	}
	var files []string
	for _, f := range all {
		if !strings.HasSuffix(filepath.Base(f), "_test.rego") {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return "", nil, errors.New("the policy directory holds only *_test.rego files, which are tests and are not read")
	}
	packages := map[string]bool{}
	found := false
	for _, f := range files {
		pkg, rules, err := parseFile(ctx, opa, f)
		if err != nil {
			return "", nil, err
		}
		packages[pkg] = true
		if pkg != Package {
			continue
		}
		for _, r := range rules {
			if holdName.MatchString(r) {
				return "", nil, fmt.Errorf("%s: rule %q: choudoufu has no hold; a rule denies (deny, violation) or warns (warn)", f, r)
			}
			if ruleName.MatchString(r) {
				found = true
			}
		}
	}
	if !found {
		var names []string
		for p := range packages {
			names = append(names, p)
		}
		sort.Strings(names)
		return "", nil, fmt.Errorf("package %s in the policy directory has no deny, violation or warn rule (nor deny_<name>, violation_<name> or warn_<name>), so it would pass every plan. Packages found: %s", Package, strings.Join(names, ", "))
	}
	return opa, files, nil
}

var versionLine = regexp.MustCompile(`(?m)^Version:\s*v?(\d+)\.(\d+)\.(\d+)`)

func checkVersion(ctx context.Context, opa string) error {
	out := policyexec.Run(ctx, exec.Command(opa, "version"), nil)
	if err := runErr(out, "opa version"); err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("%s version failed (exit status %d). %s", opa, out.ExitCode, installHint)
	}
	m := versionLine.FindSubmatch(out.Stdout)
	if m == nil {
		return fmt.Errorf("%s did not report its version. %s", opa, installHint)
	}
	major, _ := strconv.Atoi(string(m[1]))
	if major < 1 {
		return fmt.Errorf("%s is OPA %s.%s.%s, and choudoufu needs 1.0 or later. %s", opa, m[1], m[2], m[3], installHint)
	}
	return nil
}

// parseFile runs "opa parse" on one file and returns its package (without
// the "data." prefix) and the names of its rules.
func parseFile(ctx context.Context, opa, file string) (string, []string, error) {
	out := policyexec.Run(ctx, exec.Command(opa, "parse", "--format", "json", file), nil)
	if err := runErr(out, "opa parse"); err != nil {
		return "", nil, err
	}
	if out.ExitCode != 0 {
		msg := strings.TrimSpace(string(out.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out.Stdout))
		}
		return "", nil, fmt.Errorf("%s does not parse:\n%s", file, msg)
	}
	var doc struct {
		Package struct {
			Path []struct {
				Value any `json:"value"`
			} `json:"path"`
		} `json:"package"`
		Rules []struct {
			Head struct {
				Name string `json:"name"`
				Ref  []struct {
					Value any `json:"value"`
				} `json:"ref"`
			} `json:"head"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(out.Stdout, &doc); err != nil {
		return "", nil, fmt.Errorf("opa parse %s printed something choudoufu cannot read: %w", file, err)
	}
	var parts []string
	for i, p := range doc.Package.Path {
		s := fmt.Sprint(p.Value)
		if i == 0 && s == "data" {
			continue
		}
		parts = append(parts, s)
	}
	var rules []string
	for _, r := range doc.Rules {
		name := r.Head.Name
		if name == "" && len(r.Head.Ref) > 0 {
			name = fmt.Sprint(r.Head.Ref[0].Value)
		}
		rules = append(rules, name)
	}
	return strings.Join(parts, "."), rules, nil
}

// capabilitiesFile writes opa's own capabilities, less the denied builtins,
// to a temporary file.
func capabilitiesFile(ctx context.Context, opa string) (string, func(), error) {
	out := policyexec.Run(ctx, exec.Command(opa, "capabilities", "--current"), nil)
	if err := runErr(out, "opa capabilities"); err != nil {
		return "", nil, err
	}
	if out.ExitCode != 0 {
		return "", nil, fmt.Errorf("opa capabilities --current failed (exit status %d): %s", out.ExitCode, strings.TrimSpace(string(out.Stderr)))
	}
	var caps map[string]json.RawMessage
	if err := json.Unmarshal(out.Stdout, &caps); err != nil {
		return "", nil, fmt.Errorf("opa capabilities --current printed something choudoufu cannot read: %w", err)
	}
	var builtins []map[string]json.RawMessage
	if err := json.Unmarshal(caps["builtins"], &builtins); err != nil {
		return "", nil, fmt.Errorf("opa capabilities --current has no builtins list: %w", err)
	}
	kept := builtins[:0]
	for _, b := range builtins {
		var name string
		_ = json.Unmarshal(b["name"], &name)
		if !denied[name] {
			kept = append(kept, b)
		}
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return "", nil, err
	}
	caps["builtins"] = raw
	body, err := json.Marshal(caps)
	if err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp("", "choudoufu-opa-capabilities-*.json")
	if err != nil {
		return "", nil, fmt.Errorf("cannot write OPA's capabilities file: %w", err)
	}
	name := f.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, fmt.Errorf("cannot write OPA's capabilities file: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("cannot write OPA's capabilities file: %w", err)
	}
	return name, cleanup, nil
}

// runErr turns a run that did not end on its own into an error.
func runErr(out policyexec.Outcome, what string) error {
	switch {
	case errors.Is(out.Err, context.DeadlineExceeded):
		return fmt.Errorf("%s did not finish within the time limit and was stopped", what)
	case errors.Is(out.Err, context.Canceled):
		return fmt.Errorf("%s was stopped by an interrupt", what)
	case out.Err != nil:
		return fmt.Errorf("%s could not be run: %w", what, out.Err)
	case out.TooMuch:
		return fmt.Errorf("%s printed more than %d bytes", what, policyexec.MaxOutput)
	}
	return nil
}

type evalOutput struct {
	Result []struct {
		Expressions []struct {
			Value json.RawMessage `json:"value"`
		} `json:"expressions"`
	} `json:"result"`
	Errors []struct {
		Message  string `json:"message"`
		Code     string `json:"code"`
		Location *struct {
			File string `json:"file"`
			Row  int    `json:"row"`
			Col  int    `json:"col"`
		} `json:"location"`
	} `json:"errors"`
}

// readEval reads "opa eval --format json" output.
func readEval(stdout []byte, exitCode int, stderr []byte) (*policy.Result, error) {
	var doc evalOutput
	if err := json.Unmarshal(stdout, &doc); err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(stdout))
		}
		return nil, fmt.Errorf("opa eval failed (exit status %d): %s", exitCode, msg)
	}
	if len(doc.Errors) > 0 {
		var lines []string
		for _, e := range doc.Errors {
			loc := ""
			if e.Location != nil && e.Location.File != "" {
				loc = fmt.Sprintf("%s:%d: ", e.Location.File, e.Location.Row)
			}
			lines = append(lines, fmt.Sprintf("%s%s (%s)", loc, e.Message, e.Code))
		}
		return nil, fmt.Errorf("opa eval failed:\n%s", strings.Join(lines, "\n"))
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("opa eval failed (exit status %d): %s", exitCode, strings.TrimSpace(string(stderr)))
	}
	res := &policy.Result{}
	if len(doc.Result) == 0 || len(doc.Result[0].Expressions) == 0 {
		// data.main is undefined: every rule in it is undefined, and
		// prepare has already seen that it declares one.
		return res, nil
	}
	dec := json.NewDecoder(strings.NewReader(string(doc.Result[0].Expressions[0].Value)))
	dec.UseNumber()
	var value map[string]any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("data.%s is not an object: %w", Package, err)
	}
	names := make([]string, 0, len(value))
	for name := range value {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		m := ruleName.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		found, err := ruleFindings(name, value[name])
		if err != nil {
			return nil, err
		}
		if m[1] == "warn" {
			res.Warnings = append(res.Warnings, found...)
		} else {
			res.Denials = append(res.Denials, found...)
		}
	}
	return res, nil
}

// ruleFindings reads one rule's value: a set (array) of messages or of
// objects carrying msg (or message) and, optionally, resource (or address);
// or a boolean, where true is one finding.
func ruleFindings(rule string, v any) ([]policy.Finding, error) {
	switch t := v.(type) {
	case bool:
		if !t {
			return nil, nil
		}
		return []policy.Finding{{Rule: rule, Message: fmt.Sprintf("rule %s is true", rule)}}, nil
	case string:
		return []policy.Finding{{Rule: rule, Message: t}}, nil
	case []any:
		var out []policy.Finding
		for _, item := range t {
			f, err := itemFinding(rule, item)
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
		return out, nil
	case map[string]any:
		// A rule written as a map (deny[key] := value): each value is one
		// finding.
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var out []policy.Finding
		for _, k := range keys {
			f, err := itemFinding(rule, t[k])
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
		return out, nil
	case nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("rule %s has a value choudoufu cannot read as findings (%v); use a set of messages", rule, v)
	}
}

func itemFinding(rule string, item any) (policy.Finding, error) {
	switch t := item.(type) {
	case string:
		return policy.Finding{Rule: rule, Message: t}, nil
	case map[string]any:
		f := policy.Finding{Rule: rule}
		for _, k := range []string{"msg", "message"} {
			if s, ok := t[k].(string); ok && s != "" {
				f.Message = s
				break
			}
		}
		for _, k := range []string{"resource", "address"} {
			if s, ok := t[k].(string); ok && s != "" {
				f.Resource = s
				break
			}
		}
		if f.Message == "" {
			b, _ := json.Marshal(t)
			f.Message = string(b)
		}
		return f, nil
	default:
		b, _ := json.Marshal(t)
		return policy.Finding{Rule: rule, Message: string(b)}, nil
	}
}
