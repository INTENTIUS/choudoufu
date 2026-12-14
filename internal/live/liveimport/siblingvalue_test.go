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
	"github.com/intentius/choudoufu/internal/instances"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// An identity argument that reads another resource of the same folder,
// over a fake cloud and a real plan: the VPC's literal cidr_block under a
// subnet's cidrsubnet(), a paired object's id through a local and a module
// output, and the cases that stay unknown (a resource not paired, a
// cycle). Placeholder ids throughout.

// siblingCloud is the fake cloud: objects by "type/id", every attribute a
// string. Its plan asks for a replace when an argument in forceNew changes,
// as the AWS provider does for a subnet association's subnet_id.
type siblingCloud struct {
	schemas  map[string]providers.Schema
	objects  map[string]map[string]string
	forceNew map[string]bool
	applied  []string
}

// siblingSchemas is a string attribute for every name, a computed id and
// optional tags, for each type.
func siblingSchemas(types map[string][]string) map[string]providers.Schema {
	out := map[string]providers.Schema{}
	for typeName, names := range types {
		attrs := map[string]*configschema.Attribute{
			"id":   {Type: cty.String, Computed: true},
			"tags": {Type: cty.Map(cty.String), Optional: true},
		}
		for _, n := range names {
			attrs[n] = &configschema.Attribute{Type: cty.String, Optional: true, Computed: true}
		}
		out[typeName] = providers.Schema{Block: &configschema.Block{Attributes: attrs}}
	}
	return out
}

func (c *siblingCloud) object(typeName string, vals map[string]string) cty.Value {
	attrs := map[string]cty.Value{}
	for name, a := range c.schemas[typeName].Block.Attributes {
		attrs[name] = cty.NullVal(a.Type)
	}
	for k, v := range vals {
		attrs[k] = cty.StringVal(v)
	}
	return cty.ObjectVal(attrs)
}

func (c *siblingCloud) put(typeName string, vals map[string]string) {
	if c.objects == nil {
		c.objects = map[string]map[string]string{}
	}
	c.objects[typeName+"/"+vals["id"]] = vals
}

func (c *siblingCloud) mock() *tofu.MockProvider {
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: c.schemas,
	}}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State:    c.object(r.TypeName, map[string]string{"id": r.Target.ID}),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		vals, ok := c.objects[r.TypeName+"/"+r.PriorState.GetAttr("id").AsString()]
		if !ok {
			return providers.ReadResourceResponse{NewState: cty.NullVal(r.PriorState.Type())}
		}
		return providers.ReadResourceResponse{NewState: c.object(r.TypeName, vals)}
	}
	p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		resp := providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
		if r.ProposedNewState.IsNull() {
			return resp
		}
		if r.PriorState.IsNull() {
			// A create: a computed attribute configuration leaves unset is
			// known after apply. One that is not computed stays null, as
			// the protocol requires: the new runtime checks the create
			// half of a replace against it.
			attrs := c.schemas[r.TypeName].Block.Attributes
			vals := r.ProposedNewState.AsValueMap()
			for name, v := range vals {
				if v.IsNull() && attrs[name] != nil && attrs[name].Computed {
					vals[name] = cty.UnknownVal(v.Type())
				}
			}
			resp.PlannedState = cty.ObjectVal(vals)
			return resp
		}
		for name := range c.forceNew {
			if !r.PriorState.Type().HasAttribute(name) {
				continue
			}
			before, after := r.PriorState.GetAttr(name), r.ProposedNewState.GetAttr(name)
			if !after.IsKnown() || !before.RawEquals(after) {
				resp.RequiresReplace = append(resp.RequiresReplace, cty.GetAttrPath(name))
			}
		}
		return resp
	}
	p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		c.applied = append(c.applied, r.TypeName)
		return providers.ApplyResourceChangeResponse{NewState: r.PlannedState}
	}
	return p
}

// planner plans cfg with tofu's own planner against the cloud's mock.
func (c *siblingCloud) planner(cfg *configs.Config) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		core, diags := tofu.NewContext(&tofu.ContextOpts{
			Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
				addrs.NewDefaultProvider("aws"): func() (providers.Interface, error) { return c.mock(), nil },
			}, nil),
		})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true})
	}
}

func (c *siblingCloud) ratify(t *testing.T, cfg *configs.Config, lines ...string) *PairsRatification {
	t.Helper()
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+strings.Join(lines, "\n")+"\n"))
	if err != nil {
		t.Fatalf("ParsePairs: %s", err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: c.mock()}},
		Pairs:   pf,
		Plan:    c.planner(cfg),
		Schemas: c.schemas,
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	if len(c.applied) != 0 {
		t.Fatalf("the dry run wrote %v", c.applied)
	}
	return rat
}

// The cluster folder of the new-backend walk, trimmed to its network: two
// subnets whose cidr_block is cidrsubnet() of the VPC's, and the two route
// table associations that read the subnets' ids.
const siblingSubnetConfig = `
locals {
  azs = ["us-east-2a", "us-east-2b"]
}

resource "aws_vpc" "main" {
  cidr_block = "10.42.0.0/16"
  tags       = { Name = "cse1-vpc" }
}

resource "aws_subnet" "public" {
  count             = 2
  vpc_id            = aws_vpc.main.id
  cidr_block        = cidrsubnet(aws_vpc.main.cidr_block, 8, count.index)
  availability_zone = local.azs[count.index]
  tags              = { Name = "cse1-public-${local.azs[count.index]}" }
}

resource "aws_route_table_association" "public" {
  count          = 2
  subnet_id      = aws_subnet.public[count.index].id
  route_table_id = "rtb-0000000000000000a"
}
`

func subnetCloud() *siblingCloud {
	c := &siblingCloud{
		schemas: siblingSchemas(map[string][]string{
			"aws_vpc":                     {"cidr_block"},
			"aws_subnet":                  {"vpc_id", "cidr_block", "availability_zone"},
			"aws_route_table_association": {"subnet_id", "route_table_id"},
		}),
		forceNew: map[string]bool{"subnet_id": true},
	}
	c.put("aws_vpc", map[string]string{"id": "vpc-0000000000000000a", "cidr_block": "10.42.0.0/16"})
	c.put("aws_subnet", map[string]string{"id": "subnet-0000000000000000a", "vpc_id": "vpc-0000000000000000a", "cidr_block": "10.42.0.0/24", "availability_zone": "us-east-2a"})
	c.put("aws_subnet", map[string]string{"id": "subnet-0000000000000000b", "vpc_id": "vpc-0000000000000000a", "cidr_block": "10.42.1.0/24", "availability_zone": "us-east-2b"})
	c.put("aws_route_table_association", map[string]string{"id": "subnet-0000000000000000a/rtb-0000000000000000a", "subnet_id": "subnet-0000000000000000a", "route_table_id": "rtb-0000000000000000a"})
	c.put("aws_route_table_association", map[string]string{"id": "subnet-0000000000000000b/rtb-0000000000000000a", "subnet_id": "subnet-0000000000000000b", "route_table_id": "rtb-0000000000000000a"})
	return c
}

var subnetPairs = []string{
	`{"address":"aws_vpc.main","id":"vpc-0000000000000000a","from":"index:aws/123456789012/us-east-2/AWS::EC2::VPC/vpc-0000000000000000a"}`,
	`{"address":"aws_subnet.public[0]","id":"subnet-0000000000000000a","from":"index:aws/123456789012/us-east-2/AWS::EC2::Subnet/subnet-0000000000000000a"}`,
	`{"address":"aws_subnet.public[1]","id":"subnet-0000000000000000b","from":"index:aws/123456789012/us-east-2/AWS::EC2::Subnet/subnet-0000000000000000b"}`,
	`{"address":"aws_route_table_association.public[0]","id":"subnet-0000000000000000a/rtb-0000000000000000a","from":"config"}`,
	`{"address":"aws_route_table_association.public[1]","id":"subnet-0000000000000000b/rtb-0000000000000000a","from":"config"}`,
}

// Shape A in the -ids dry run: the subnets' cidr_block is the VPC's literal
// run through cidrsubnet(), so both pass, nothing is created, and the
// associations, which a created subnet would have replaced, are left in
// place.
func TestSiblingValues_idsSubnetCIDRFromTheVPCsConfiguration(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": siblingSubnetConfig})
	cloud := subnetCloud()
	rat := cloud.ratify(t, cfg, subnetPairs...)

	for addr, cidr := range map[string]string{"aws_subnet.public[0]": "10.42.0.0/24", "aws_subnet.public[1]": "10.42.1.0/24"} {
		r := resultFor(t, rat, addr)
		if r.Status == StatusRefused {
			t.Errorf("%s refused: %s", addr, r.Reason)
			continue
		}
		if !strings.Contains(r.Identity, `cidr_block "`+cidr+`" matches`) {
			t.Errorf("%s: identity %q, want its cidr_block %s compared", addr, r.Identity, cidr)
		}
		if strings.Contains(r.Identity, "read from paired") {
			t.Errorf("%s: identity %q rests on a pair, and the VPC's configuration answers it", addr, r.Identity)
		}
	}
	if len(rat.Plan.Creates) != 0 || len(rat.Plan.Replaces) != 0 || len(rat.Plan.Deletes) != 0 {
		t.Fatalf("plan creates %v, replaces %v, deletes %v; want none", rat.Plan.Creates, rat.Plan.Replaces, rat.Plan.Deletes)
	}
	if !rat.BarHolds {
		t.Fatalf("the bar does not hold: %s", rat.BarReason)
	}
}

// The control: a subnet cidr_block the VPC's configuration does not give
// reads a sibling no pair names, and stays unevaluable with the reason it
// had, and the plan creates it and replaces the association that reads it.
func TestSiblingValues_idsUnpairedSiblingStaysUnknown(t *testing.T) {
	src := strings.Replace(siblingSubnetConfig, `cidr_block = "10.42.0.0/16"`, `ipv4_ipam_pool_id = "ipam-pool-0000000000000000a"`, 1)
	cfg := loadIDsConfig(t, map[string]string{"main.tf": src})
	cloud := subnetCloud()
	cloud.schemas["aws_vpc"].Block.Attributes["ipv4_ipam_pool_id"] = &configschema.Attribute{Type: cty.String, Optional: true}
	rat := cloud.ratify(t, cfg, subnetPairs[1:]...)

	wantRefused(t, rat, "aws_subnet.public[0]", "cidr_block cannot be evaluated", "refers to aws_vpc")
	if !contains(rat.Plan.Creates, "aws_subnet.public[0]") || !contains(rat.Plan.Replaces, "aws_route_table_association.public[0]") {
		t.Errorf("plan creates %v, replaces %v (%s); want the subnet created and its association replaced", rat.Plan.Creates, rat.Plan.Replaces, rat.Plan.Error)
	}

	// With the VPC's line in the file, its own check refuses it (its block
	// sets no cidr_block to compare), so its read is not a pair the subnet
	// may rest on, and the subnet stays as it was.
	rat = cloud.ratify(t, cfg, subnetPairs...)
	wantRefused(t, rat, "aws_vpc.main", "cidr_block")
	wantRefused(t, rat, "aws_subnet.public[1]", "cidr_block cannot be evaluated", "refers to aws_vpc")
}

// A paired object's id through a module output and a local, into a name
// built with format(): the launch template's name is the VPC's id read
// back from the VPC's pair, which passed its own check first.
func TestSiblingValues_idsChainThroughALocalAndAModuleOutput(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{
		"main.tf": `
module "net" {
  source = "./net"
  cidr   = "10.7.0.0/16"
}

locals {
  prefix = module.net.vpc_id
}

resource "aws_launch_template" "web" {
  name = format("%s-web", local.prefix)
}
`,
		"net/main.tf": `
variable "cidr" {
  type = string
}

resource "aws_vpc" "main" {
  cidr_block = var.cidr
}

output "vpc_id" {
  value = aws_vpc.main.id
}
`,
	})
	cloud := &siblingCloud{schemas: siblingSchemas(map[string][]string{
		"aws_vpc":             {"cidr_block"},
		"aws_launch_template": {"name"},
	})}
	cloud.put("aws_vpc", map[string]string{"id": "vpc-0000000000000000c", "cidr_block": "10.7.0.0/16"})
	cloud.put("aws_launch_template", map[string]string{"id": "lt-0000000000000000c", "name": "vpc-0000000000000000c-web"})
	cloud.put("aws_launch_template", map[string]string{"id": "lt-0000000000000000d", "name": "other-web"})

	// The template's line comes first: it is checked again once the VPC's
	// pair has passed.
	rat := cloud.ratify(t, cfg,
		`{"address":"aws_launch_template.web","id":"lt-0000000000000000c","from":"hand"}`,
		`{"address":"module.net.aws_vpc.main","id":"vpc-0000000000000000c","from":"hand"}`,
	)
	r := resultFor(t, rat, "aws_launch_template.web")
	if r.Status == StatusRefused || !strings.Contains(r.Identity, `name "vpc-0000000000000000c-web" matches (read from paired module.net.aws_vpc.main)`) {
		t.Fatalf("aws_launch_template.web: %s %q (%s), want its name built from the paired VPC's id", r.Status, r.Identity, r.Reason)
	}
	if v := resultFor(t, rat, "module.net.aws_vpc.main"); v.Status == StatusRefused || !strings.Contains(v.Identity, `cidr_block "10.7.0.0/16" matches`) {
		t.Errorf("the VPC: %s %q (%s), want its cidr_block through the module variable", v.Status, v.Identity, v.Reason)
	}

	// The wrong template disagrees, and says which pair the value rests on.
	rat = cloud.ratify(t, cfg,
		`{"address":"aws_launch_template.web","id":"lt-0000000000000000d","from":"hand"}`,
		`{"address":"module.net.aws_vpc.main","id":"vpc-0000000000000000c","from":"hand"}`,
	)
	wantRefused(t, rat, "aws_launch_template.web", `name = "vpc-0000000000000000c-web" (read from paired module.net.aws_vpc.main)`, `"other-web"`)
}

// Two blocks whose names read each other: neither is answered by the
// other, paired or not, and both end unevaluable.
func TestSiblingValues_idsCycleEndsUnknown(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "aws_launch_template" "a" {
  name = "${aws_launch_template.b.name}-a"
}

resource "aws_launch_template" "b" {
  name = "${aws_launch_template.a.name}-b"
}
`})
	cloud := &siblingCloud{schemas: siblingSchemas(map[string][]string{"aws_launch_template": {"name"}})}
	cloud.put("aws_launch_template", map[string]string{"id": "lt-0000000000000000a", "name": "x-a"})
	cloud.put("aws_launch_template", map[string]string{"id": "lt-0000000000000000b", "name": "x-a-b"})
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}
{"address":"aws_launch_template.a","id":"lt-0000000000000000a","from":"hand"}
{"address":"aws_launch_template.b","id":"lt-0000000000000000b","from":"hand"}
`))
	if err != nil {
		t.Fatal(err)
	}
	// The plan of a cycle is an error, which the bar reports; the checks
	// are what this asserts.
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.mock()}},
		Pairs:   pf,
		Plan:    cloud.planner(cfg),
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	for _, a := range []string{"aws_launch_template.a", "aws_launch_template.b"} {
		wantRefused(t, rat, a, "name cannot be evaluated")
	}
}

// The evaluator on its own: a reference with neither a configured value
// nor a certain pair is unknown, and a pair the caller does not vouch for
// is never read.
func TestSiblingValues_onlyACertainPairIsRead(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "aws_vpc" "main" {
  tags = { Name = "main" }
}

resource "aws_subnet" "a" {
  cidr_block = cidrsubnet(aws_vpc.main.cidr_block, 8, 1)
}
`})
	vpc := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("vpc-0000000000000000a"), "cidr_block": cty.StringVal("10.9.0.0/16")})
	addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "aws_vpc", Name: "main"}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
	subnet := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "aws_subnet", Name: "a"}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
	rc := cfg.Module.ManagedResources["aws_subnet.a"]

	for name, certain := range map[string]bool{"not vouched for": false, "certain": true} {
		se := newSiblingEval(context.Background(), cfg, nil, func(a addrs.AbsResourceInstance) (cty.Value, bool) {
			if a.Equal(addr) && certain {
				return vpc, true
			}
			return cty.NilVal, false
		})
		v, rests, ok := se.argument(subnet, rc, instances.RepetitionData{}, "cidr_block")
		switch {
		case certain && (!ok || v != "10.9.1.0/24" || strings.Join(rests, ",") != "aws_vpc.main"):
			t.Errorf("%s: %q %v %v, want 10.9.1.0/24 resting on aws_vpc.main", name, v, rests, ok)
		case !certain && ok:
			t.Errorf("%s: %q, want unknown", name, v)
		}
	}
}
