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
//     the directory when the package it reads (main, or the one
//     -policy-package names) has no deny, violation or warn rule (or a
//     deny_<name>, violation_<name> or warn_<name> one), listing the
//     packages it found; a hold rule is an error;
//   - writes OPA's own capabilities less http.send, net.lookup_ip_addr,
//     opa.runtime, json.match_schema and json.verify_schema (and any other
//     http.* or net.lookup_* builtin) to a temporary file, so a policy
//     reaches neither the network nor the environment through them;
//   - compiles the files with "opa check --capabilities <file>" in preflight,
//     each named as a file:// URL like --data below, so a policy calling a
//     removed builtin is refused before the plan is made;
//   - runs "opa eval --format json --strict-builtin-errors --capabilities
//     <file> --timeout <limit> --stdin-input --data file://<file>...
//     data.<package>",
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
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/intentius/choudoufu/internal/policy"
	"github.com/intentius/choudoufu/internal/policy/policyexec"
)

// DefaultPackage is the Rego package whose rules are read when
// -policy-package does not name another (GitHub issue #2479).
const DefaultPackage = "main"

// packageSegment is one dot-separated part of a package name a user may
// give: a Rego variable name.
var packageSegment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidatePackage checks a -policy-package value: one or more Rego names
// joined by dots, such as "main" or "terraform.policies", written without
// the "data." prefix OPA puts in front of every package.
func ValidatePackage(name string) error {
	if name == "" {
		return errors.New("-policy-package is empty; name a Rego package such as main or terraform.policies")
	}
	parts := strings.Split(name, ".")
	if parts[0] == "data" {
		return fmt.Errorf("-policy-package=%s: write the package as its package line does, without the data. prefix", name)
	}
	for _, p := range parts {
		if !packageSegment.MatchString(p) {
			return fmt.Errorf("-policy-package=%s is not a Rego package name: use names of letters, digits and underscores joined by dots, such as terraform.policies", name)
		}
	}
	return nil
}

// installHint is how to get opa, for the refusal when it is missing or old.
const installHint = "Install OPA 1.0 or later (https://www.openpolicyagent.org/docs/latest/#1-download-opa) and put the opa program on PATH. choudoufu does not download it."

// removed are the builtins left out of what a policy may call, because each
// can reach outside the opa process (GitHub issues #2478 and #2484):
//
//   - http.send makes HTTP requests;
//   - net.lookup_ip_addr makes DNS queries;
//   - opa.runtime returns opa's environment variables and configuration;
//   - json.match_schema and json.verify_schema fetch a schema's remote
//     $ref (shown with OPA 1.21.4 against a local listener).
//
// Every other builtin of OPA 1.21.4 computes from its arguments alone, or
// reads the clock (time.now_ns), randomness (rand.intn, uuid.rfc4122) or the
// time zone database (time.date and the like, which refuse a zone name with
// ".."). io.jwt.*, graphql.*, crypto.x509.* and providers.aws.sign_req take
// their keys, schemas and certificates as arguments and fetch nothing.
var removed = map[string]bool{
	"http.send":          true,
	"net.lookup_ip_addr": true,
	"opa.runtime":        true,
	"json.match_schema":  true,
	"json.verify_schema": true,
}

// removedPrefixes are families left out whole, so a later opa that adds
// another builtin to one does not hand it to a policy.
var removedPrefixes = []string{"http.", "net.lookup_"}

// removedBuiltin reports whether the capabilities file leaves name out.
func removedBuiltin(name string) bool {
	if removed[name] {
		return true
	}
	for _, p := range removedPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

var ruleName = regexp.MustCompile(`^(deny|violation|warn)(_[A-Za-z0-9_]+)?$`)
var holdName = regexp.MustCompile(`^hold(_[A-Za-z0-9_]+)?$`)

// Evaluator runs opa.
type Evaluator struct {
	// pkg is the package whose rules are read, without "data.".
	pkg string
}

// New returns the Rego evaluator for package main.
func New() policy.Evaluator { return &Evaluator{pkg: DefaultPackage} }

// NewPackage returns the Rego evaluator for the named package, which the
// caller has checked with [ValidatePackage]. An empty name is main.
func NewPackage(name string) policy.Evaluator {
	if name == "" {
		name = DefaultPackage
	}
	return &Evaluator{pkg: name}
}

// Name implements policy.Evaluator.
func (e *Evaluator) Name() string { return "rego" }

// Preflight implements policy.Preflighter: opa is installed and recent
// enough, the files parse and hold rules choudoufu reads, and they compile
// against the same capabilities file eval uses, so a policy that calls a
// removed builtin is refused before the plan is made.
func (e *Evaluator) Preflight(ctx context.Context, dir string, files []string) error {
	opa, files, err := prepare(ctx, e.pkg, files)
	if err != nil {
		return err
	}
	caps, cleanup, err := capabilitiesFile(ctx, opa)
	if err != nil {
		return err
	}
	defer cleanup()
	args := []string{"check", "--capabilities", caps}
	for _, f := range files {
		d, err := dataArg(f)
		if err != nil {
			return err
		}
		args = append(args, d)
	}
	out := policyexec.Run(ctx, exec.Command(opa, args...), nil)
	if err := runErr(out, "opa check"); err != nil {
		return err
	}
	if out.ExitCode != 0 {
		msg := strings.TrimSpace(string(out.Stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(out.Stdout))
		}
		return fmt.Errorf("the policies do not compile with the builtins choudoufu allows (no http.*, net.lookup_*, opa.runtime, json.match_schema or json.verify_schema):\n%s", msg)
	}
	return nil
}

// Evaluate implements policy.Evaluator.
func (e *Evaluator) Evaluate(ctx context.Context, in *policy.Input) (*policy.Result, error) {
	opa, files, err := prepare(ctx, e.pkg, in.Files)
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
		d, err := dataArg(f)
		if err != nil {
			return nil, err
		}
		args = append(args, "--data", d)
	}
	args = append(args, "data."+e.pkg)

	out := policyexec.Run(ctx, exec.Command(opa, args...), in.PlanJSON)
	if err := runErr(out, "opa eval"); err != nil {
		return nil, err
	}
	return readEval(e.pkg, out.Stdout, out.ExitCode, out.Stderr)
}

// prepare finds opa, checks its version and parses the files, returning the
// path to opa and the files to load. pkg is the package whose rules are read.
func prepare(ctx context.Context, pkg string, all []string) (string, []string, error) {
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
		filePkg, rules, err := parseFile(ctx, opa, f)
		if err != nil {
			return "", nil, err
		}
		packages[filePkg] = true
		if filePkg != pkg {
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
		return "", nil, fmt.Errorf("package %s in the policy directory has no deny, violation or warn rule (nor deny_<name>, violation_<name> or warn_<name>), so it would pass every plan. Packages found: %s. To read another package, name it with -policy-package=<name>, such as -policy-package=%s", pkg, strings.Join(names, ", "), suggestPackage(pkg, names))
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
// the "data." prefix) and the names of its rules. Functions, whose heads
// take arguments, are left out. opa parse reads its path argument as it is,
// a ":" included.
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
				Args []json.RawMessage `json:"args"`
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
		if len(r.Head.Args) > 0 {
			// A function (deny(x) := ...) never appears in data.<pkg>,
			// so it is no rule choudoufu reads, whatever its name.
			continue
		}
		name := r.Head.Name
		if name == "" && len(r.Head.Ref) > 0 {
			name = fmt.Sprint(r.Head.Ref[0].Value)
		}
		rules = append(rules, name)
	}
	return strings.Join(parts, "."), rules, nil
}

// capabilitiesFile writes opa's own capabilities, less the removed builtins,
// to a temporary file, with an empty allow_net.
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
		if !removedBuiltin(name) {
			kept = append(kept, b)
		}
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return "", nil, err
	}
	caps["builtins"] = raw
	// An empty allow_net lets no builtin that honours it reach any host:
	// a second fence behind the removed builtins (OPA 1.21.4 refuses a
	// remote schema $ref under it).
	caps["allow_net"] = json.RawMessage("[]")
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

// dataArg is how a policy file is named to "opa eval --data". opa reads the
// text before a ":" in a --data path as a prefix for the data it loads, so
// a plain path holding ":" would load another file (GitHub issue #2486).
// A file:// URL has no prefix, and opa decodes its percent-escapes, so the
// file is named as a URL with every character that needs one escaped.
// Tried with OPA 1.21.4 against directories named "a:b:c", "h#x", "q?y",
// "p%20q" and "sp ace".
//
// On Windows the path is passed as it is when nothing past its volume name
// holds a ":", and refused otherwise; the URL form is not tried there.
func dataArg(path string) (string, error) {
	if runtime.GOOS == "windows" {
		if strings.Contains(path[len(filepath.VolumeName(path)):], ":") {
			return "", fmt.Errorf("%s: choudoufu cannot hand opa a policy path holding \":\" on Windows; rename the directory or file", path)
		}
		return path, nil
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s: the policy path is not absolute (this is a bug in choudoufu)", path)
	}
	u := url.URL{Scheme: "file", Path: path}
	return u.String(), nil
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
	case out.LeftChild:
		return fmt.Errorf("%s exited and left a process running, which choudoufu stopped", what)
	case out.TooMuch:
		return fmt.Errorf("%s printed more than %d bytes", what, policyexec.MaxOutput)
	}
	return nil
}

// suggestPackage is the package the refusal offers as an example: the first
// package found other than the one read, or terraform.policies when there
// is none.
func suggestPackage(read string, found []string) string {
	for _, n := range found {
		if n != read && ValidatePackage(n) == nil {
			return n
		}
	}
	return "terraform.policies"
}

// readEval reads "opa eval --format json" output for package pkg.
//
// It decodes strictly (GitHub issue #2488): keys are matched exactly, and an
// object holding a key twice is an error rather than one whose last copy
// wins, so no denial can be dropped by how the output is read.
func readEval(pkg string, stdout []byte, exitCode int, stderr []byte) (*policy.Result, error) {
	failed := func() error {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(stdout))
		}
		return fmt.Errorf("opa eval failed (exit status %d): %s", exitCode, msg)
	}
	v, err := policy.DecodeStrictJSON(stdout)
	var dup *policy.DuplicateKeyError
	if errors.As(err, &dup) {
		return nil, fmt.Errorf("opa eval printed a result choudoufu cannot read unambiguously: %w", err)
	}
	if err != nil {
		return nil, failed()
	}
	doc, ok := v.(map[string]any)
	if !ok {
		return nil, failed()
	}
	if errs, present := doc["errors"]; present {
		list, _ := errs.([]any)
		var lines []string
		for _, item := range list {
			e, _ := item.(map[string]any)
			msg, _ := e["message"].(string)
			code, _ := e["code"].(string)
			loc := ""
			if l, ok := e["location"].(map[string]any); ok {
				if file, _ := l["file"].(string); file != "" {
					loc = fmt.Sprintf("%s:%v: ", file, l["row"])
				}
			}
			lines = append(lines, fmt.Sprintf("%s%s (%s)", loc, msg, code))
		}
		if len(lines) == 0 {
			return nil, failed()
		}
		return nil, fmt.Errorf("opa eval failed:\n%s", strings.Join(lines, "\n"))
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("opa eval failed (exit status %d): %s", exitCode, strings.TrimSpace(string(stderr)))
	}
	for k := range doc {
		if k != "result" && (strings.EqualFold(k, "result") || strings.EqualFold(k, "errors")) {
			return nil, fmt.Errorf("opa eval printed %q, which is not the key choudoufu reads in that case", k)
		}
	}
	res := &policy.Result{}
	results, _ := doc["result"].([]any)
	if _, present := doc["result"]; present && results == nil {
		return nil, errors.New(`opa eval printed a "result" that is not a list`)
	}
	if len(results) == 0 {
		// data.<pkg> is undefined: every rule in it is undefined, and
		// prepare has already seen that it declares one.
		return res, nil
	}
	if len(results) != 1 {
		return nil, fmt.Errorf("opa eval printed %d results for one query", len(results))
	}
	first, _ := results[0].(map[string]any)
	exprs, _ := first["expressions"].([]any)
	if len(exprs) != 1 {
		return nil, fmt.Errorf("opa eval printed %d expressions for one query", len(exprs))
	}
	expr, _ := exprs[0].(map[string]any)
	value, ok := expr["value"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("data.%s is not an object", pkg)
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
