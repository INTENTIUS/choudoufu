// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package policy is the shared surface of choudoufu's experimental policy
// check, the one behind the -policies and -policy-command flags on plan,
// apply and destroy (GitHub issue #2478).
//
// It is not the ownership "policy" block inside a live root
// (internal/configs/live.go); messages say "policy check" or name the flag
// to keep the two apart.
//
// Each language is an [Evaluator]. The caller (internal/command) finds the
// policy files, hands each evaluator the files of its kind, collects the
// [Result] of every evaluator that ran and refuses the operation on any
// denial or any error. Evaluators therefore never decide whether the
// operation proceeds, never print, and never redact: the caller redacts
// sensitive values from every message after the evaluator returns.
package policy

import (
	"bytes"
	"context"
	"encoding/json"
)

// Finding is one denial or one warning.
type Finding struct {
	// Rule names the rule that produced the finding, in the evaluator's own
	// terms, precisely enough for the user to find it in their files: for
	// Rego the rule name ("deny", "deny_tags"); for a command whatever it
	// printed. It must not be empty for a file-based evaluator; one that
	// cannot name a rule uses the file's base name.
	Rule string `json:"rule"`

	// Resource is the resource instance address the finding is about, as it
	// appears in the plan's "address" fields ("aws_s3_bucket.b",
	// "module.m.aws_instance.a[0]"). Empty when the finding is about the plan
	// as a whole.
	Resource string `json:"resource"`

	// Message is the human-readable text. It may quote values from the plan;
	// the caller replaces any sensitive value it contains before showing it.
	Message string `json:"message"`
}

// Result is what one evaluator, or all of them together, concluded.
//
// A Result with any Denials refuses the operation. Warnings are printed and
// never refuse. A nil *Result with a nil error is treated as an empty Result.
type Result struct {
	Denials  []Finding `json:"denials"`
	Warnings []Finding `json:"warnings"`
}

// Add appends other's findings to r. other may be nil.
func (r *Result) Add(other *Result) {
	if other == nil {
		return
	}
	r.Denials = append(r.Denials, other.Denials...)
	r.Warnings = append(r.Warnings, other.Warnings...)
}

// Denied reports whether r holds at least one denial.
func (r *Result) Denied() bool {
	return r != nil && len(r.Denials) > 0
}

// Input is everything an evaluator receives besides its context.
//
// The caller fills every field before calling [Evaluator.Evaluate]; an
// evaluator must treat Input as read-only (several evaluators share one).
type Input struct {
	// Dir is the absolute path of the directory given to -policies, with
	// symlinks resolved.
	// Empty for the command evaluator, which gets no directory.
	Dir string

	// Files are the absolute paths of the files of this evaluator's kind
	// (see [Kind.Suffix]) found anywhere under Dir, subdirectories included,
	// sorted lexically. The caller only calls an evaluator when Files is
	// non-empty, so an evaluator never sees an empty list from a directory.
	// Files that the evaluator's language treats specially (for example
	// *_test.rego) are still listed; skipping them is the evaluator's job.
	// Empty for the command evaluator.
	Files []string

	// PlanJSON is the plan in the same JSON document "tofu show -json <plan>"
	// prints for that plan (internal/command/jsonplan.Marshal): format
	// version, resource_changes with before/after/after_unknown and
	// before_sensitive/after_sensitive, prior_state, configuration, and so on.
	// Sensitive values appear in it in clear, as they do in show -json.
	PlanJSON []byte

	// Plan is PlanJSON already decoded with encoding/json into generic
	// values (map[string]any, []any, string, bool, nil, and json.Number for
	// numbers: the decoder runs with UseNumber, so large integers keep their
	// exact digits). It is the same document as PlanJSON. Evaluators must
	// not modify it.
	Plan map[string]any
}

// Evaluator runs the policies of one language against one plan.
//
// Implementations must be safe to call from one goroutine at a time; the
// caller never calls Evaluate concurrently on the same value.
type Evaluator interface {
	// Name is a short lowercase name for messages, such as "rego",
	// "policy.hcl" or "command". The caller prefixes errors with it.
	Name() string

	// Evaluate judges the plan in in and returns its findings.
	//
	// ctx carries the time limit (a deadline) and is cancelled when the user
	// interrupts. Evaluate must return promptly once ctx is done, with an
	// error (ctx.Err() or one wrapping it); work it started, such as a child
	// process, must be stopped. The caller holds the state lock while
	// Evaluate runs.
	//
	// Evaluate fails closed: it returns a non-nil error, and the caller
	// refuses the operation, when a policy file cannot be read or parsed,
	// when it uses something the evaluator does not support (the error names
	// it), when evaluation itself fails, or when the files hold nothing the
	// evaluator can evaluate. It must not return a partial Result alongside
	// an error; the caller ignores the Result when the error is non-nil.
	//
	// A nil error means every policy ran; denials go in the Result, not in
	// the error. The error text should name the file (and line, if known) and
	// may span several lines; the caller shows it as the detail of a
	// "Policy check failed" error.
	Evaluate(ctx context.Context, in *Input) (*Result, error)
}

// Kind binds a file suffix in a -policies directory to the evaluator that
// reads such files.
type Kind struct {
	// Suffix is matched against each file's base name, case-sensitively:
	// ".rego", ".policy.hcl". A name that ends in it in another case is
	// refused, not skipped.
	Suffix string

	// New constructs the evaluator. A nil New means choudoufu recognises the
	// suffix but cannot evaluate it yet: a directory holding any such file
	// is refused rather than having those files ignored.
	New func() Evaluator
}

// DecodePlan decodes a show -json document into the generic form described
// at [Input.Plan].
func DecodePlan(planJSON []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(planJSON))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	return doc, nil
}
