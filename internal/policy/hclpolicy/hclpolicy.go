// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package hclpolicy is choudoufu's evaluator for .policy.hcl files, written
// from HashiCorp's public documentation of the format
// (https://developer.hashicorp.com/terraform/policy) and GitHub issue #2478.
//
// It supports the policy block with required_providers, input blocks (set
// from their defaults in a plan check, and from inputs blocks in a
// .policytest.hcl file), file-level and policy-level locals, and
// resource_policy, provider_policy and module_policy blocks with filter,
// enforcement_level and enforce (and operations on resource_policy); the
// attrs, prior_attrs and meta objects; and the documented core:: functions
// except core::gethttprequest, which reaches the network and is refused by
// name (GitHub issue #2496). core::getdatasource runs only in an evaluator
// built with [NewWithDataSources] (GitHub issue #2497); [New] refuses it by
// name. Anything else is an error that names it.
//
// provider_policy and module_policy read the provider configurations and
// module calls in the plan's configuration. The plan records version
// constraints, not the versions installed, so meta.version is known only
// for an exact constraint.
//
// Each file is evaluated on its own. A condition or filter that cannot be
// decided from the plan counts as failed at its policy's level: a mandatory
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

type evaluator struct {
	reader DataSourceReader // nil: core::getdatasource is refused
}

// New returns the .policy.hcl evaluator, which refuses core::getdatasource.
func New() policy.Evaluator {
	return evaluator{}
}

func (evaluator) Name() string { return "policy.hcl" }

func (e evaluator) Evaluate(ctx context.Context, in *policy.Input) (*policy.Result, error) {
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
		pf, err := parseFile(display, src, parseOptions{dataSources: e.reader != nil})
		if err != nil {
			return nil, err
		}
		// Each file gets its own view of the plan, so nothing one file
		// evaluates can reach another.
		pd, err := readPlan(doc)
		if err != nil {
			return nil, err
		}
		out, err := evaluateFileWith(ctx, pf, pd, evalOptions{reader: e.reader})
		if err != nil {
			return nil, err
		}
		res.Add(out.res)
	}
	return res, nil
}
