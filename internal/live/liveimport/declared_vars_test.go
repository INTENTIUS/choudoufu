// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// The declared-address check with count and for_each driven by root
// variables, on both write paths. The values are what the command's loader
// hands the configuration from terraform.tfvars, -var, -var-file and TF_VAR_
// variables (internal/command's live_import_vars_test.go pins that half);
// here they are given to the loader directly. The defaults alone would
// declare one "many" bucket, no "named" one and one "kit" module instance.

var declaredVarsFiles = map[string]string{
	"main.tf": `
variable "n" {
  type    = number
  default = 1
}

variable "names" {
  type    = set(string)
  default = []
}

resource "aws_s3_bucket" "many" {
  count  = var.n
  bucket = "many-${count.index}"
}

resource "aws_s3_bucket" "named" {
  for_each = var.names
  bucket   = "named-${each.key}"
}

module "kit" {
  source = "./kit"
  count  = var.n
  names  = var.names
  prefix = "kit-${count.index}"
}

# Its count reads a resource attribute, which no variable value settles.
resource "aws_vpc" "derived" {
  count      = length(aws_s3_bucket.many[0].bucket) > 0 ? 1 : 0
  cidr_block = "10.0.0.0/16"
}
`,
	"kit/main.tf": `
variable "names" {
  type = set(string)
}

variable "prefix" {
  type = string
}

resource "aws_s3_bucket" "inner" {
  for_each = var.names
  bucket   = "${var.prefix}-${each.key}"
}
`,
}

// declaredVarsValues is the configuration's terraform.tfvars, as parsed.
func declaredVarsValues() map[string]cty.Value {
	return map[string]cty.Value{
		"n":     cty.NumberIntVal(2),
		"names": cty.TupleVal([]cty.Value{cty.StringVal("a"), cty.StringVal("b")}),
	}
}

func TestCheckDeclared_rootVariablesExpandCountForEachAndModules(t *testing.T) {
	cfg := loadIDsConfigVars(t, declaredVarsFiles, declaredVarsValues())
	for address, want := range map[string]DeclaredVerdict{
		`aws_s3_bucket.many[1]`:                    Declared,
		`aws_s3_bucket.many[2]`:                    Undeclared,
		`aws_s3_bucket.named["b"]`:                 Declared,
		`aws_s3_bucket.named["c"]`:                 Undeclared,
		`module.kit[1].aws_s3_bucket.inner["b"]`:   Declared,
		`module.kit[2].aws_s3_bucket.inner["b"]`:   Undeclared,
		`module.kit[0].aws_s3_bucket.inner["c"]`:   Undeclared,
		`aws_vpc.derived[0]`:                       DeclaredUndetermined,
		`module.kit[0].aws_s3_bucket.inner["a"]`:   Declared,
		`aws_s3_bucket.named["a"]`:                 Declared,
		`module.kit[1].aws_s3_bucket.inner["zzz"]`: Undeclared,
		`aws_s3_bucket.many[0]`:                    Declared,
	} {
		addr, diags := addrs.ParseAbsResourceInstanceStr(address)
		if diags.HasErrors() {
			t.Fatalf("%s does not parse: %s", address, diags.Err())
		}
		got := CheckDeclared(context.Background(), cfg, addr)
		if got.Verdict != want {
			t.Errorf("%s: %s (%s), want %s", address, got.Verdict, got.Reason, want)
		}
	}

	// The per-instance scope the -ids identity check evaluates arguments in
	// sees the module input the root variable passed down.
	addr, _ := addrs.ParseAbsResourceInstanceStr(`module.kit[1].aws_s3_bucket.inner["b"]`)
	got := CheckDeclared(context.Background(), cfg, addr)
	if got.Verdict != Declared || got.Instance.Resource == nil {
		t.Fatalf("inner[\"b\"]: %+v", got)
	}
}

func TestStateImport_declaredThroughRootVariables(t *testing.T) {
	cfg := loadIDsConfigVars(t, declaredVarsFiles, declaredVarsValues())
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("many-1", nil))
	cloud.put("aws_s3_bucket", liveBucket("named-b", nil))
	cloud.put("aws_s3_bucket", liveBucket("kit-1-b", nil))
	cloud.put("aws_vpc", liveVPC("vpc-derived", "10.0.0.0/16", nil))

	aws := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	state := states.NewState()
	put := func(address, attrs string) {
		addr, diags := addrs.ParseAbsResourceInstanceStr(address)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		state.EnsureModule(addr.Module).SetResourceInstanceCurrent(addr.Resource,
			&states.ResourceInstanceObjectSrc{AttrsJSON: []byte(attrs), Status: states.ObjectReady}, aws, addrs.NoKey)
	}
	put(`aws_s3_bucket.many[1]`, `{"id":"many-1","bucket":"many-1","tags":null}`)
	put(`aws_s3_bucket.named["b"]`, `{"id":"named-b","bucket":"named-b","tags":null}`)
	put(`module.kit[1].aws_s3_bucket.inner["b"]`, `{"id":"kit-1-b","bucket":"kit-1-b","tags":null}`)
	put(`aws_vpc.derived[0]`, `{"id":"vpc-derived","cidr_block":"10.0.0.0/16","tags":null}`)

	rat, diags := Ratify(context.Background(), Request{
		Estate:          testEstate,
		Config:          cfg,
		State:           state,
		Providers:       &fakeProviders{provider: cloud.provider()},
		RequireDeclared: true,
	})
	if diags.HasErrors() {
		t.Fatalf("Ratify: %s", diags.Err())
	}
	for _, a := range []string{`aws_s3_bucket.many[1]`, `aws_s3_bucket.named["b"]`, `module.kit[1].aws_s3_bucket.inner["b"]`} {
		if e := entryAt(t, rat, a); e.Undeclared != "" {
			t.Errorf("%s is withheld as %s (%s); the root variables declare it", a, e.Undeclared, e.Detail)
		}
	}
	if e := entryAt(t, rat, `aws_vpc.derived[0]`); e.Undeclared != DeclaredUndetermined {
		t.Errorf("derived[0] = %s (%s), want undetermined: its count reads a resource attribute", e.Undeclared, e.Detail)
	}
}

func TestIDs_declaredThroughRootVariables(t *testing.T) {
	vars := declaredVarsValues()
	cfg := loadIDsConfigVars(t, declaredVarsFiles, vars)
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("many-1", nil))
	cloud.put("aws_s3_bucket", liveBucket("named-b", nil))
	cloud.put("aws_s3_bucket", liveBucket("kit-1-b", nil))
	cloud.put("aws_vpc", liveVPC("vpc-derived", "10.0.0.0/16", nil))

	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(strings.Join([]string{
		`{"pairs":"v1"}`,
		`{"address":"aws_s3_bucket.many[1]","id":"many-1","from":"hand"}`,
		`{"address":"aws_s3_bucket.named[\"b\"]","id":"named-b","from":"hand"}`,
		`{"address":"module.kit[1].aws_s3_bucket.inner[\"b\"]","id":"kit-1-b","from":"hand"}`,
		`{"address":"aws_vpc.derived[0]","id":"vpc-derived","from":"hand"}`,
	}, "\n")+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf,
		Plan:    idsPlannerVars(cfg, vars),
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	for _, a := range []string{`aws_s3_bucket.many[1]`, `aws_s3_bucket.named["b"]`, `module.kit[1].aws_s3_bucket.inner["b"]`} {
		r := resultFor(t, rat, a)
		if r.Status == StatusRefused {
			t.Errorf("%s refused: %s", a, r.Reason)
		}
	}
	wantRefused(t, rat, `aws_vpc.derived[0]`, "cannot be decided from configuration alone")
}

// idsPlannerVars plans cfg as [idsPlanner] describes, with the root
// variable values in vars set and every other declared root variable
// offered unset (cty.NilVal), so it takes its default. That is what the
// command's planner passes: backend.ParseVariableValues gives core one entry
// per declared variable, and core refuses a plan that is missing one.
func idsPlannerVars(cfg *configs.Config, vars map[string]cty.Value) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{
				GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
					Provider:      providers.Schema{Block: &configschema.Block{}},
					ResourceTypes: idsSchemas(),
				},
			}
			p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
				return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
			}
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{
			Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
				addrs.NewDefaultProvider("aws"):    factory,
				addrs.NewDefaultProvider("random"): factory,
			}, nil),
		})
		if diags.HasErrors() {
			return nil, diags
		}
		set := tofu.InputValues{}
		for name := range cfg.Module.Variables {
			v, ok := vars[name]
			if !ok {
				v = cty.NilVal
			}
			set[name] = &tofu.InputValue{Value: v, SourceType: tofu.ValueFromCLIArg}
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: set})
	}
}
