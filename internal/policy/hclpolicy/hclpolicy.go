// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package hclpolicy is choudoufu's evaluator for .policy.hcl files, written
// from HashiCorp's public documentation of the format
// (https://developer.hashicorp.com/terraform/policy) and GitHub issue #2478.
//
// It supports the policy block with required_providers, input blocks (set
// from their defaults), file-level and policy-level locals, and
// resource_policy blocks with filter, operations, enforcement_level and
// enforce; the attrs, prior_attrs and meta objects; and the functions
// core::getresources and core::length. Anything else is an error that
// names it.
//
// Each file is evaluated on its own. A condition or filter that cannot be
// decided until apply counts as failed at its policy's level: a mandatory
// policy denies and an advisory one warns, naming the attributes it waited
// on. mandatory_overridable denies like mandatory, since choudoufu has no
// override.
package hclpolicy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/intentius/choudoufu/internal/policy"
)

type evaluator struct{}

// New returns the .policy.hcl evaluator.
func New() policy.Evaluator {
	return evaluator{}
}

func (evaluator) Name() string { return "policy.hcl" }

func (evaluator) Evaluate(ctx context.Context, in *policy.Input) (*policy.Result, error) {
	if len(in.Files) == 0 {
		return nil, fmt.Errorf("no .policy.hcl files to evaluate")
	}
	doc := in.Plan
	if doc == nil {
		var err error
		doc, err = policy.DecodePlan(in.PlanJSON)
		if err != nil {
			return nil, fmt.Errorf("reading the plan: %w", err)
		}
	}

	res := &policy.Result{}
	for _, path := range in.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		display := path
		if in.Dir != "" {
			if rel, err := filepath.Rel(in.Dir, path); err == nil {
				display = rel
			}
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", display, err)
		}
		pf, err := parseFile(display, src)
		if err != nil {
			return nil, err
		}
		// Each file gets its own view of the plan, so nothing one file
		// evaluates can reach another.
		pd, err := readPlan(doc)
		if err != nil {
			return nil, err
		}
		r, err := evaluateFile(ctx, pf, pd)
		if err != nil {
			return nil, err
		}
		res.Add(r)
	}
	return res, nil
}
