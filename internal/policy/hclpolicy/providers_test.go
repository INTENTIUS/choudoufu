// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

// provider_policy and module_policy over a plan. Every expected result comes
// from HashiCorp's public documentation, or, where it is silent, from the
// fail-closed choices recorded on GitHub issue #2496. Each case names its
// source.

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	docProviderPolicy = "https://developer.hashicorp.com/terraform/policy/reference/policy/provider-policy"
	docModulePolicy   = "https://developer.hashicorp.com/terraform/policy/reference/policy/module-policy"
	docWritePolicies  = "https://developer.hashicorp.com/terraform/policy/write/policies"
)

// configPlan is a show -json document with no resource changes and the
// given configuration.
func configPlan(t *testing.T, providerConfig map[string]any, moduleCalls map[string]any) []byte {
	t.Helper()
	cfg := map[string]any{}
	if providerConfig != nil {
		cfg["provider_config"] = providerConfig
	}
	root := map[string]any{}
	if moduleCalls != nil {
		root["module_calls"] = moduleCalls
	}
	cfg["root_module"] = root
	b, err := json.Marshal(map[string]any{"format_version": "1.2", "configuration": cfg})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func constExpr(v any) map[string]any { return map[string]any{"constant_value": v} }

func refExpr(refs ...string) map[string]any { return map[string]any{"references": refs} }

// Source: docProviderPolicy, "Enforce provider source and version".
const approvedProviderPolicy = awsProviders + `
provider_policy "aws" "approved_provider" {
  enforcement_level = "mandatory"

  enforce {
    condition     = meta.source == "registry.terraform.io/hashicorp/aws"
    error_message = "Only the official HashiCorp AWS provider is permitted."
  }

  enforce {
    condition     = meta.version != null && core::semverconstraint(meta.version, ">= 5.0.0")
    error_message = "The AWS provider version must be at least 5.0.0."
  }
}
`

func TestProviderPolicySourceAndVersion(t *testing.T) {
	// The plan records the provider's full source and its version
	// constraint. An exact constraint names the version; no constraint
	// means no version is specified, so meta.version is null
	// (docProviderPolicy, "meta object attributes": null when no version
	// is specified).
	plan := configPlan(t, map[string]any{
		"aws": map[string]any{
			"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws",
			"version_constraint": "5.2.0",
		},
	}, nil)
	counts(t, mustRun(t, approvedProviderPolicy, plan), 0, 0)

	plan = configPlan(t, map[string]any{
		"aws": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws", "version_constraint": "= 4.9.0"},
	}, nil)
	res := mustRun(t, approvedProviderPolicy, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Message != "The AWS provider version must be at least 5.0.0." || res.Denials[0].Resource != `provider["registry.terraform.io/hashicorp/aws"]` {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// No constraint: meta.version is null, so the guard is false.
	plan = configPlan(t, map[string]any{
		"aws": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws"},
	}, nil)
	counts(t, mustRun(t, approvedProviderPolicy, plan), 1, 0)

	// A provider from another source fails the first enforce block. A plan
	// made by choudoufu records the OpenTofu registry, so the documented
	// check denies it.
	plan = configPlan(t, map[string]any{
		"aws": map[string]any{"name": "aws", "full_name": "registry.opentofu.org/hashicorp/aws", "version_constraint": "5.2.0"},
	}, nil)
	res = mustRun(t, approvedProviderPolicy, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Message != "Only the official HashiCorp AWS provider is permitted." {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}
}

func TestProviderVersionRangeIsNotKnown(t *testing.T) {
	// A version range does not say which version is installed, and the
	// plan does not record it. A condition that needs it cannot be decided
	// and counts as failed at its level, naming meta.version (issue2478's
	// rule for values the plan does not know; recorded on issue2496).
	plan := configPlan(t, map[string]any{
		"aws": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws", "version_constraint": ">= 5.0.0, < 6.0.0"},
	}, nil)
	res := mustRun(t, approvedProviderPolicy, plan)
	counts(t, res, 1, 0)
	if !strings.Contains(res.Denials[0].Message, "cannot be decided from the plan") || !strings.Contains(res.Denials[0].Message, "meta.version") {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// Advisory: the same is a warning.
	adv := strings.Replace(approvedProviderPolicy, `enforcement_level = "mandatory"`, `enforcement_level = "advisory"`, 1)
	counts(t, mustRun(t, adv, plan), 0, 1)
}

func TestProviderPolicyAttrsAndFilter(t *testing.T) {
	// Source: docProviderPolicy, "Filter by provider alias": the filter
	// selects the aliased configuration, whose region is checked.
	src := awsProviders + `
provider_policy "aws" "secondary_region_check" {
  filter = meta.alias != null && meta.alias == "secondary"

  enforce {
    condition     = attrs.region == "us-west-2"
    error_message = "The secondary AWS provider must use the us-west-2 region."
  }
}
`
	plan := configPlan(t, map[string]any{
		"aws": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws",
			"expressions": map[string]any{"region": constExpr("eu-west-1")}},
		"aws.secondary": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws", "alias": "secondary",
			"expressions": map[string]any{"region": constExpr("eu-central-1")}},
		"aws.tertiary": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws", "alias": "tertiary",
			"expressions": map[string]any{"region": constExpr("eu-central-1")}},
	}, nil)
	res := mustRun(t, src, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Resource != `provider["registry.terraform.io/hashicorp/aws"].secondary` {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// A region set from a variable is not in the plan, and a region the
	// provider block leaves out may come from the environment: both count
	// as failed and name attrs.region (issue2496).
	for name, exprs := range map[string]map[string]any{
		"from a variable": {"region": refExpr("var.region")},
		"left out":        {},
	} {
		plan := configPlan(t, map[string]any{
			"aws.secondary": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws", "alias": "secondary", "expressions": exprs},
		}, nil)
		res := mustRun(t, src, plan)
		counts(t, res, 1, 0)
		if !strings.Contains(res.Denials[0].Message, "attrs.region") {
			t.Fatalf("%s: unexpected denial %+v", name, res.Denials[0])
		}
	}

	// Nested blocks: a block written once is an object, written many times
	// a list of objects (the shape docGetDataSource describes for nested
	// blocks in a policy).
	nested := awsProviders + `
provider_policy "aws" "tags" {
  enforce {
    condition = attrs.default_tags[0].tags.ManagedBy == "terraform"
  }
}
`
	plan = configPlan(t, map[string]any{
		"aws": map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws",
			"expressions": map[string]any{"default_tags": []any{map[string]any{"tags": constExpr(map[string]any{"ManagedBy": "terraform"})}}}},
	}, nil)
	counts(t, mustRun(t, nested, plan), 0, 0)
}

func TestProviderPolicyWildcardAndMeta(t *testing.T) {
	// Source: docProviderPolicy, "Use wildcard to match all providers"
	// splits meta.source on "/". The page's example takes element 0, which
	// for a full source is the registry host; element 1 is the namespace.
	src := awsProviders + `
provider_policy "*" "require_official_providers" {
  enforcement_level = "mandatory"

  enforce {
    condition     = core::contains(["hashicorp", "terraform-providers"], core::split("/", meta.source)[1])
    error_message = "Only official HashiCorp providers are allowed. Provider ${meta.source} is not permitted."
  }
}
`
	plan := configPlan(t, map[string]any{
		"aws":  map[string]any{"name": "aws", "full_name": "registry.terraform.io/hashicorp/aws"},
		"evil": map[string]any{"name": "evil", "full_name": "registry.terraform.io/acme/evil"},
	}, nil)
	res := mustRun(t, src, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Message != "Only official HashiCorp providers are allowed. Provider registry.terraform.io/acme/evil is not permitted." {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// Source: docProviderPolicy, "meta object attributes": alias, name,
	// namespace, source, type and version, and the tfe_* containers.
	show := awsProviders + `
provider_policy "*" "show" {
  enforce {
    condition     = false
    error_message = "${meta.alias == null}|${meta.name}|${meta.namespace}|${meta.source}|${meta.type}|${meta.version}|${meta.tfe_stack.stack_name == null}|${core::length(meta.tfe_workspace.tags)}"
  }
}
`
	plan = configPlan(t, map[string]any{
		"myaws": map[string]any{"name": "myaws", "full_name": "registry.terraform.io/hashicorp/aws", "version_constraint": "5.1.0"},
	}, nil)
	res = mustRun(t, show, plan)
	counts(t, res, 1, 0)
	if want := "true|myaws|hashicorp|registry.terraform.io/hashicorp/aws|aws|5.1.0|true|0"; res.Denials[0].Message != want {
		t.Fatalf("got %q, want %q", res.Denials[0].Message, want)
	}

	// The first label is the provider name. A provider whose local name
	// differs from its type is matched by either (issue2496: the label is
	// matched against both, so a policy is not skipped by a rename).
	byType := awsProviders + `
provider_policy "aws" "x" {
  enforce {
    condition = false
  }
}
`
	counts(t, mustRun(t, byType, plan), 1, 0)
}

func TestProviderAndModulePolicyRules(t *testing.T) {
	plan := configPlan(t, nil, nil)
	// Source: docWritePolicies: prior_attrs is only available in
	// resource_policy blocks, and is a parse error elsewhere.
	mustFail(t, awsProviders+`
provider_policy "aws" "x" {
  enforce { condition = prior_attrs.region == "x" }
}
`, plan, "prior_attrs is available only inside a resource_policy")
	mustFail(t, `
module_policy "*" "x" {
  enforce { condition = prior_attrs.a == "x" }
}
`, plan, "prior_attrs is available only inside a resource_policy")
	// Source: docPolicyIndex: operations selects lifecycle operations for a
	// resource_policy; docProviderPolicy and docModulePolicy list no
	// operations argument.
	mustFail(t, `
module_policy "*" "x" {
  operations = ["create"]
  enforce { condition = true }
}
`, plan, `"operations" is not supported in a module_policy`)
	// Source: docPolicyBlock: the policy block is required in files with
	// resource or provider policies.
	mustFail(t, `
provider_policy "aws" "x" {
  enforce { condition = true }
}
`, plan, "needs a policy block")
	// ... and not in a file with only module policies.
	counts(t, mustRun(t, `
module_policy "*" "x" {
  enforce { condition = true }
}
`, plan), 0, 0)
	// Source: docLocals: a policy-scoped local reusing a top-level name is
	// an error (issue2478's choice, kept for every policy block type).
	mustFail(t, `
locals {
  min = "1.0.0"
}
module_policy "*" "x" {
  locals {
    min = "2.0.0"
  }
  enforce { condition = true }
}
`, plan, `"min"`)
	// Source: docPolicyIndex: the second label is unique within the file,
	// across policy block types.
	mustFail(t, awsProviders+`
provider_policy "aws" "same" {
  enforce { condition = true }
}
module_policy "*" "same" {
  enforce { condition = true }
}
`, plan, `"same" is already used`)

	// A plan document without a configuration has no providers or modules
	// to read, so a provider or module policy fails closed rather than
	// matching nothing (issue2496).
	mustFail(t, `
module_policy "*" "x" {
  enforce { condition = true }
}
`, planJSON(t), "needs the plan's configuration")
}

// Source: docModulePolicy, "Enforce source and version checks".
const moduleCheckPolicy = `
locals {
  approved_sources = [
    "./modules/networking",
    "git::github.com/org/terraform-aws-vpc"
  ]
}

module_policy "*" "comprehensive_check" {
  enforcement_level = "mandatory"

  enforce {
    condition     = core::contains(local.approved_sources, meta.source)
    error_message = "The module source ${meta.source} is not in the approved list."
  }

  enforce {
    condition     = meta.version != null && core::semverconstraint(meta.version, ">= 1.0.0")
    error_message = "Module version must be at least 1.0.0."
    info_message  = "Current module version: ${meta.version}"
  }
}
`

func TestModulePolicy(t *testing.T) {
	plan := configPlan(t, nil, map[string]any{
		"vpc": map[string]any{
			"source": "git::github.com/org/terraform-aws-vpc", "version_constraint": "1.4.0",
			"module": map[string]any{
				"module_calls": map[string]any{
					"subnets": map[string]any{"source": "git::github.com/elsewhere/subnets", "version_constraint": "2.0.0"},
				},
			},
		},
		"net": map[string]any{"source": "./modules/networking"},
	})
	res := mustRun(t, moduleCheckPolicy, plan)
	// module.net: approved source, but no version (null), so the second
	// enforce block fails. module.vpc: passes both, so its info_message is
	// a warning (issue2496). module.vpc.module.subnets: unapproved source,
	// and a passing second block with its info_message.
	counts(t, res, 2, 2)
	got := map[string]string{}
	for _, d := range res.Denials {
		got[d.Resource] = d.Message
	}
	if got["module.net"] != "Module version must be at least 1.0.0." {
		t.Errorf("module.net: got %q", got["module.net"])
	}
	if got["module.vpc.module.subnets"] != "The module source git::github.com/elsewhere/subnets is not in the approved list." {
		t.Errorf("module.vpc.module.subnets: got %q", got["module.vpc.module.subnets"])
	}
	if w := res.Warnings[0]; w.Resource != "module.vpc" || w.Message != "info: Current module version: 1.4.0" {
		t.Errorf("unexpected warning %+v", w)
	}
	if w := res.Warnings[1]; w.Resource != "module.vpc.module.subnets" || w.Message != "info: Current module version: 2.0.0" {
		t.Errorf("unexpected warning %+v", w)
	}

	// Source: docModulePolicy, "Enforce minimum module version": the first
	// label is the module source, matched as the module block writes it.
	src := `
module_policy "git::github.com/org/terraform-aws-vpc" "minimum_version" {
  enforcement_level = "mandatory"

  enforce {
    condition     = meta.version != null && core::semverconstraint(meta.version, ">= 2.0.0")
    error_message = "The VPC module must be at version 2.0.0 or higher."
  }
}
`
	res = mustRun(t, src, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Resource != "module.vpc" {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// A version range does not name the version the plan used, so the
	// condition counts as failed and names meta.version (issue2496).
	ranged := configPlan(t, nil, map[string]any{
		"vpc": map[string]any{"source": "git::github.com/org/terraform-aws-vpc", "version_constraint": "~> 2.0"},
	})
	res = mustRun(t, src, ranged)
	counts(t, res, 1, 0)
	if !strings.Contains(res.Denials[0].Message, "meta.version") {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// Source: docModulePolicy, "Terraform-assigned attributes": address,
	// source and version; docWritePolicies: module attributes are read with
	// attrs. A module input set to a constant is known; one set from a
	// reference is not.
	show := `
module_policy "./modules/networking" "show" {
  enforce {
    condition     = attrs.cidr == "10.0.0.0/16"
    error_message = "${meta.address}|${meta.source}|${meta.version == null}"
  }
}
`
	withInputs := configPlan(t, nil, map[string]any{
		"net":   map[string]any{"source": "./modules/networking", "expressions": map[string]any{"cidr": constExpr("10.1.0.0/16")}},
		"other": map[string]any{"source": "./modules/networking", "expressions": map[string]any{"cidr": refExpr("var.cidr")}},
	})
	res = mustRun(t, show, withInputs)
	counts(t, res, 2, 0)
	got = map[string]string{}
	for _, d := range res.Denials {
		got[d.Resource] = d.Message
	}
	if got["module.net"] != "module.net|./modules/networking|true" {
		t.Errorf("module.net: got %q", got["module.net"])
	}
	if !strings.Contains(got["module.other"], "attrs.cidr") {
		t.Errorf("module.other: got %q", got["module.other"])
	}
}

func TestVersionFromConstraint(t *testing.T) {
	// The plan records constraints (issue2496): only an exact one names
	// the version.
	for c, want := range map[string]string{
		"":                "null",
		"1.2.3":           "1.2.3",
		"= 1.2.3":         "1.2.3",
		"=1.2.3-beta.1":   "1.2.3-beta.1",
		">= 1.2.3":        "unknown",
		"~> 1.2":          "unknown",
		"1.2":             "unknown",
		"1.2.3, != 1.2.4": "unknown",
	} {
		v := versionFromConstraint(c)
		got := "unknown"
		switch {
		case !v.IsKnown():
		case v.IsNull():
			got = "null"
		default:
			got = v.AsString()
		}
		if got != want {
			t.Errorf("versionFromConstraint(%q) = %s, want %s", c, got, want)
		}
	}
}
