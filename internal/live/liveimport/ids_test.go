// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// GitHub issue #2446: live-import -ids over a fake cloud and a real plan of
// a real configuration. Nothing here touches a network. The fake answers
// ImportResourceState with an object carrying only the id it was given and
// ReadResource from its own object map; the plan runs the configuration
// through tofu's own planner against a mock provider.

type idsCloud struct {
	objects map[string]cty.Value // "type/id" -> live object
	imports []string
	applied []string
}

func idsSchemas() map[string]providers.Schema {
	id := &configschema.Attribute{Type: cty.String, Computed: true}
	tags := &configschema.Attribute{Type: cty.Map(cty.String), Optional: true}
	return map[string]providers.Schema{
		"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":     id,
			"bucket": {Type: cty.String, Optional: true},
			"tags":   tags,
		}}},
		"aws_vpc": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":         id,
			"cidr_block": {Type: cty.String, Required: true},
			"tags":       tags,
		}}},
		"aws_key_pair": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":       id,
			"key_name": {Type: cty.String, Optional: true},
			"tags":     tags,
		}}},
		"aws_iam_role_policy_attachment": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":         id,
			"role":       {Type: cty.String, Required: true},
			"policy_arn": {Type: cty.String, Required: true},
		}}},
		"aws_iam_policy": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":   id,
			"arn":  {Type: cty.String, Computed: true},
			"name": {Type: cty.String, Optional: true},
			"path": {Type: cty.String, Optional: true},
			"tags": tags,
		}}},
		"random_id": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":          id,
			"byte_length": {Type: cty.Number, Required: true},
		}}},
		"random_password": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":      id,
			"result":  {Type: cty.String, Computed: true, Sensitive: true},
			"length":  {Type: cty.Number, Required: true},
			"special": {Type: cty.Bool, Optional: true},
		}}},
		"aws_ssm_parameter": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":    id,
			"name":  {Type: cty.String, Optional: true},
			"type":  {Type: cty.String, Required: true},
			"value": {Type: cty.String, Optional: true, Sensitive: true},
		}}},
		"aws_cloudwatch_event_rule": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":             id,
			"arn":            {Type: cty.String, Computed: true},
			"name":           {Type: cty.String, Optional: true},
			"event_bus_name": {Type: cty.String, Optional: true},
		}}},
	}
}

// nullObject is typeName's object with every attribute null but id.
func nullObject(typeName, id string) cty.Value {
	attrs := map[string]cty.Value{}
	for name, a := range idsSchemas()[typeName].Block.Attributes {
		attrs[name] = cty.NullVal(a.Type)
	}
	attrs["id"] = cty.StringVal(id)
	return cty.ObjectVal(attrs)
}

func tagsVal(tags map[string]string) cty.Value {
	if tags == nil {
		return cty.NullVal(cty.Map(cty.String))
	}
	if len(tags) == 0 {
		return cty.MapValEmpty(cty.String)
	}
	m := map[string]cty.Value{}
	for k, v := range tags {
		m[k] = cty.StringVal(v)
	}
	return cty.MapVal(m)
}

func liveBucket(name string, tags map[string]string) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"id":     cty.StringVal(name),
		"bucket": cty.StringVal(name),
		"tags":   tagsVal(tags),
	})
}

func liveVPC(id, cidr string, tags map[string]string) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"id":         cty.StringVal(id),
		"cidr_block": cty.StringVal(cidr),
		"tags":       tagsVal(tags),
	})
}

func (c *idsCloud) put(typeName string, obj cty.Value) {
	if c.objects == nil {
		c.objects = map[string]cty.Value{}
	}
	c.objects[typeName+"/"+obj.GetAttr("id").AsString()] = obj
}

func (c *idsCloud) provider() *tofu.MockProvider {
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider:      providers.Schema{Block: &configschema.Block{}},
			ResourceTypes: idsSchemas(),
		},
	}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		c.imports = append(c.imports, r.TypeName+"/"+r.Target.ID)
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State:    nullObject(r.TypeName, r.Target.ID),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		obj, ok := c.objects[r.TypeName+"/"+r.PriorState.GetAttr("id").AsString()]
		if !ok {
			return providers.ReadResourceResponse{NewState: cty.NullVal(r.PriorState.Type())}
		}
		return providers.ReadResourceResponse{NewState: obj}
	}
	p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
	}
	p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		key := r.TypeName + "/" + r.PriorState.GetAttr("id").AsString()
		c.objects[key] = r.PlannedState
		c.applied = append(c.applied, key)
		return providers.ApplyResourceChangeResponse{NewState: r.PlannedState}
	}
	return p
}

func (c *idsCloud) liveTags(t *testing.T, key string) map[string]string {
	t.Helper()
	obj, ok := c.objects[key]
	if !ok {
		t.Fatalf("no live object %s", key)
	}
	out := map[string]string{}
	v := obj.GetAttr("tags")
	if v.IsNull() {
		return out
	}
	for k, e := range v.AsValueMap() {
		out[k] = e.AsString()
	}
	return out
}

// loadIDsConfig writes files into a temporary root and loads it the way
// the command loads a working directory: parsed and built, child modules
// from their local sources, every variable at its default.
func loadIDsConfig(t *testing.T, files map[string]string) *configs.Config {
	t.Helper()
	return loadIDsConfigVars(t, files, nil)
}

// loadIDsConfigVars is [loadIDsConfig] with root variable values, as the
// command's loader takes them from terraform.tfvars, -var and TF_VAR_
// variables: a variable vars names gets that value, any other its default.
func loadIDsConfigVars(t *testing.T, files map[string]string, vars map[string]cty.Value) *configs.Config {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	parser := configs.NewParser(nil)
	call := configs.NewStaticModuleCall(addrs.RootModule, hcl.Range{},
		func(v *configs.Variable) (cty.Value, hcl.Diagnostics) {
			if val, ok := vars[v.Name]; ok {
				return val, nil
			}
			if v.Required() {
				return cty.NilVal, hcl.Diagnostics{{
					Severity: hcl.DiagError,
					Summary:  "No value for required variable",
					Detail:   "The root module input variable " + v.Name + " is not set.",
					Subject:  v.DeclRange.Ptr(),
				}}
			}
			return v.Default, nil
		},
		dir, "default")
	mod, diags := parser.LoadConfigDir(dir)
	if diags.HasErrors() {
		t.Fatalf("loading %s: %s", dir, diags.Error())
	}
	dirs := map[string]string{"": dir}
	cfg, cfgDiags := configs.BuildConfig(context.Background(), mod, call, configs.ModuleWalkerFunc(
		func(_ context.Context, req *configs.ModuleRequest) (*configs.Module, *version.Version, hcl.Diagnostics) {
			if req.SourceAddr == nil {
				return nil, nil, nil
			}
			src := filepath.Join(dirs[req.Parent.Path.String()], req.SourceAddr.String())
			dirs[req.Path.String()] = src
			child, d := parser.LoadConfigDir(src)
			return child, nil, d
		}, parser.LoadSymbolFilesInDir,
	))
	if cfgDiags.HasErrors() {
		t.Fatalf("building config: %s", cfgDiags.Error())
	}
	return cfg
}

// idsPlanner plans cfg with tofu's own planner, against a fresh mock of
// every provider the fixtures use, refreshing nothing, every root variable
// at its default: what the command's planner does, with the mock in place of
// the plugins. It is [idsPlannerVars] with no values set.
func idsPlanner(cfg *configs.Config) PlanFunc {
	return idsPlannerVars(cfg, nil)
}

func ratifyPairsFor(t *testing.T, cloud *idsCloud, cfg *configs.Config, lines ...string) *PairsRatification {
	t.Helper()
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+strings.Join(lines, "\n")+"\n"))
	if err != nil {
		t.Fatalf("ParsePairs: %s", err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf,
		Plan:    idsPlanner(cfg),
	})
	if diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", diags.Err())
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("the dry run wrote %v; it must never write", cloud.applied)
	}
	return rat
}

func resultFor(t *testing.T, rat *PairsRatification, address string) PairResult {
	t.Helper()
	for _, r := range rat.Results {
		if r.Pair.Addr.String() == address {
			return r
		}
	}
	t.Fatalf("no result for %s in %+v", address, rat.Results)
	return PairResult{}
}

func wantRefused(t *testing.T, rat *PairsRatification, address string, wantIn ...string) {
	t.Helper()
	r := resultFor(t, rat, address)
	if r.Status != StatusRefused {
		t.Errorf("%s: status %s (%s), want REFUSED", address, r.Status, r.Reason)
		return
	}
	for _, w := range wantIn {
		if !strings.Contains(r.Reason, w) {
			t.Errorf("%s: reason %q does not contain %q", address, r.Reason, w)
		}
	}
	if len(r.Tags) != 0 || r.Carrier != "" {
		t.Errorf("%s: a refused pair lists tags %v / carrier %q", address, r.Tags, r.Carrier)
	}
}

func approvePairs(t *testing.T, rat *PairsRatification) *StampReport {
	t.Helper()
	rep, diags := rat.Approve(context.Background())
	if diags.HasErrors() {
		t.Fatalf("Approve: %s", diags.Err())
	}
	return rep
}

func outcomeFor(rep *StampReport, address string) Outcome {
	for _, o := range rep.Outcomes {
		if o.Addr.String() == address {
			return o.Outcome
		}
	}
	return ""
}

func wantAddressTags(addr string) map[string]string {
	out := map[string]string{"tofu-estate": testEstate}
	for i, chunk := range discovery.SplitAddress(discovery.EscapeAddress(addr)) {
		out[discovery.AddressTagKey(i)] = chunk
	}
	return out
}

func sameTags(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

const idsBasicConfig = `
variable "env" {
  default = "prod"
}

resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs-${var.env}"
}

resource "aws_s3_bucket" "site" {
  for_each = toset(["eu", "us"])
  bucket   = "acme-site-${each.key}"
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}
`

// A bucket, a for_each instance and a VPC pass the gate, the plan has
// nothing to create, and -approve writes exactly the tags the dry run
// listed. An undeclared pair beside them is refused, never read, and never
// written.
func TestIDs_bucketForEachAndVPCPassAndApproveWritesTheirTags(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsBasicConfig})
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("acme-logs-prod", nil))
	cloud.put("aws_s3_bucket", liveBucket("acme-site-eu", nil))
	cloud.put("aws_s3_bucket", liveBucket("acme-site-us", nil))
	cloud.put("aws_s3_bucket", liveBucket("acme-ghost", nil))
	cloud.put("aws_vpc", liveVPC("vpc-0abc", "10.0.0.0/16", map[string]string{"Name": "main"}))

	rat := ratifyPairsFor(t, cloud, cfg,
		`{"address":"aws_s3_bucket.logs","id":"acme-logs-prod","from":"log:ci.log:4"}`,
		`{"address":"aws_s3_bucket.site[\"eu\"]","id":"acme-site-eu","from":"hand"}`,
		`{"address":"aws_s3_bucket.site[\"us\"]","id":"acme-site-us","from":"hand"}`,
		`{"address":"aws_vpc.main","id":"vpc-0abc","from":"show-json:show.json"}`,
		`{"address":"aws_s3_bucket.ghost","id":"acme-ghost","from":"hand"}`,
	)

	wantRefused(t, rat, "aws_s3_bucket.ghost", "No resource block aws_s3_bucket.ghost")
	for _, imp := range cloud.imports {
		if strings.HasSuffix(imp, "/acme-ghost") {
			t.Errorf("the undeclared pair was read (%s); the declared check comes first", imp)
		}
	}

	for _, a := range []string{"aws_s3_bucket.logs", `aws_s3_bucket.site["eu"]`, `aws_s3_bucket.site["us"]`, "aws_vpc.main"} {
		r := resultFor(t, rat, a)
		if r.Status != StatusVerified || r.Carrier != CarrierTags {
			t.Errorf("%s: status %s carrier %q (%s), want VERIFIED with tags", a, r.Status, r.Carrier, r.Reason)
		}
		if !strings.Contains(r.Identity, "matches") {
			t.Errorf("%s: identity %q, want a compared value", a, r.Identity)
		}
		if !sameTags(r.Tags, wantAddressTags(a)) {
			t.Errorf("%s: tags %v, want %v", a, r.Tags, wantAddressTags(a))
		}
	}
	if !strings.Contains(resultFor(t, rat, "aws_vpc.main").Identity, `cidr_block "10.0.0.0/16"`) {
		t.Errorf("the VPC was not checked on its cidr_block: %q", resultFor(t, rat, "aws_vpc.main").Identity)
	}

	if !rat.Plan.Ran || len(rat.Plan.Creates)+len(rat.Plan.Deletes)+len(rat.Plan.Replaces) != 0 {
		t.Fatalf("plan = %+v, want it to have run with no create, destroy or replace", rat.Plan)
	}
	if !rat.BarHolds {
		t.Fatalf("the bar does not hold: %s", rat.BarReason)
	}

	rep := approvePairs(t, rat)
	if rep == nil {
		t.Fatal("Approve wrote nothing with the bar holding")
	}
	for key, addr := range map[string]string{
		"aws_s3_bucket/acme-logs-prod": "aws_s3_bucket.logs",
		"aws_s3_bucket/acme-site-eu":   `aws_s3_bucket.site["eu"]`,
		"aws_s3_bucket/acme-site-us":   `aws_s3_bucket.site["us"]`,
		"aws_vpc/vpc-0abc":             "aws_vpc.main",
	} {
		if got := outcomeFor(rep, addr); got != OutcomeStamped {
			t.Errorf("%s: outcome %s, want STAMPED", addr, got)
		}
		live := cloud.liveTags(t, key)
		for k, v := range wantAddressTags(addr) {
			if live[k] != v {
				t.Errorf("%s: live tag %s = %q, want %q (live %v)", addr, k, live[k], v, live)
			}
		}
		if _, slot := live[discovery.TagSlot]; slot {
			t.Errorf("%s: a non-count instance got a tofu-slot", addr)
		}
	}
	if cloud.liveTags(t, "aws_vpc/vpc-0abc")["Name"] != "main" {
		t.Errorf("the VPC's own tags were not kept")
	}
	if contains(cloud.applied, "aws_s3_bucket/acme-ghost") {
		t.Errorf("the refused pair was written")
	}
}

const idsRefusalConfig = `
resource "aws_s3_bucket" "alpha" {
  bucket = "acme-alpha"
}

resource "aws_s3_bucket" "beta" {
  bucket = "acme-beta"
}

resource "aws_s3_bucket" "site" {
  for_each = toset(["eu"])
  bucket   = "acme-site-${each.key}"
}

resource "aws_vpc" "base" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_vpc" "peer" {
  cidr_block = aws_vpc.base.cidr_block
}

resource "aws_vpc" "lone" {
  cidr_block = aws_s3_bucket.alpha.id
}
`

// An undeclared address (no block, and a for_each key the block does not
// expand to), two bucket pairs with their addresses swapped, and a VPC whose
// identifying argument cannot be evaluated (it reads the id of a bucket
// whose own pair is refused) are each refused, and nothing is written for
// any of them. The VPC whose cidr_block is the base VPC's literal passes.
func TestIDs_refusedPairsWriteNothing(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsRefusalConfig})
	cloud := &idsCloud{}
	for _, b := range []string{"acme-alpha", "acme-beta", "acme-site-eu", "acme-site-fr", "acme-ghost"} {
		cloud.put("aws_s3_bucket", liveBucket(b, nil))
	}
	cloud.put("aws_vpc", liveVPC("vpc-base", "10.0.0.0/16", nil))
	cloud.put("aws_vpc", liveVPC("vpc-peer", "10.0.0.0/16", nil))
	cloud.put("aws_vpc", liveVPC("vpc-lone", "10.1.0.0/16", nil))

	rat := ratifyPairsFor(t, cloud, cfg,
		`{"address":"aws_s3_bucket.ghost","id":"acme-ghost","from":"hand"}`,
		`{"address":"aws_s3_bucket.site[\"fr\"]","id":"acme-site-fr","from":"hand"}`,
		`{"address":"aws_s3_bucket.site[\"eu\"]","id":"acme-site-eu","from":"hand"}`,
		`{"address":"aws_s3_bucket.alpha","id":"acme-beta","from":"hand"}`,
		`{"address":"aws_s3_bucket.beta","id":"acme-alpha","from":"hand"}`,
		`{"address":"aws_vpc.base","id":"vpc-base","from":"hand"}`,
		`{"address":"aws_vpc.peer","id":"vpc-peer","from":"hand"}`,
		`{"address":"aws_vpc.lone","id":"vpc-lone","from":"hand"}`,
	)

	wantRefused(t, rat, "aws_s3_bucket.ghost", "No resource block aws_s3_bucket.ghost")
	wantRefused(t, rat, `aws_s3_bucket.site["fr"]`, `for_each has no key "fr"`)
	wantRefused(t, rat, "aws_s3_bucket.alpha", `"acme-alpha"`, `"acme-beta"`)
	wantRefused(t, rat, "aws_s3_bucket.beta", `"acme-beta"`, `"acme-alpha"`)
	wantRefused(t, rat, "aws_vpc.lone", "cidr_block cannot be evaluated")
	for _, imp := range cloud.imports {
		if strings.HasSuffix(imp, "/acme-ghost") || strings.HasSuffix(imp, "/acme-site-fr") {
			t.Errorf("an undeclared pair was read: %s", imp)
		}
	}
	for _, a := range []string{`aws_s3_bucket.site["eu"]`, "aws_vpc.base", "aws_vpc.peer"} {
		if r := resultFor(t, rat, a); r.Status != StatusVerified || r.Carrier != CarrierTags {
			t.Errorf("%s: %s %q (%s), want VERIFIED with tags", a, r.Status, r.Carrier, r.Reason)
		}
	}

	// The refused declared instances are not in the state the root is
	// planned over, so they plan as creates and the bar does not hold.
	if rat.BarHolds {
		t.Fatalf("the bar holds with declared instances refused; plan %+v", rat.Plan)
	}
	for _, a := range []string{"aws_s3_bucket.alpha", "aws_s3_bucket.beta", "aws_vpc.lone"} {
		if !contains(rat.Plan.Creates, a) {
			t.Errorf("plan creates %v, want %s among them", rat.Plan.Creates, a)
		}
	}

	rep := approvePairs(t, rat)
	if rep != nil || len(cloud.applied) != 0 {
		t.Fatalf("Approve with the bar not holding wrote %v (report %+v)", cloud.applied, rep)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

const idsPlanConfig = `
resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs"
}

resource "aws_s3_bucket" "data" {
  bucket = "acme-data"
  tags = {
    team = "data"
  }
}
`

// A pairs file missing one declared instance plans a create, the bar does
// not hold, and -approve writes nothing at all. An in-place change is
// listed and does not stop the write.
func TestIDs_planBar(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsPlanConfig})

	t.Run("a declared instance with no pair is a create", func(t *testing.T) {
		cloud := &idsCloud{}
		cloud.put("aws_s3_bucket", liveBucket("acme-logs", nil))
		cloud.put("aws_s3_bucket", liveBucket("acme-data", map[string]string{"team": "data"}))
		rat := ratifyPairsFor(t, cloud, cfg,
			`{"address":"aws_s3_bucket.logs","id":"acme-logs","from":"hand"}`,
		)
		if !rat.Plan.Ran || !contains(rat.Plan.Creates, "aws_s3_bucket.data") {
			t.Fatalf("plan = %+v, want a create of aws_s3_bucket.data", rat.Plan)
		}
		if rat.BarHolds || !strings.Contains(rat.BarReason, "aws_s3_bucket.data") {
			t.Fatalf("bar holds %v, reason %q", rat.BarHolds, rat.BarReason)
		}
		// The pair that passed is still listed with the tags it would get.
		if r := resultFor(t, rat, "aws_s3_bucket.logs"); r.Carrier != CarrierTags || len(r.Tags) == 0 {
			t.Errorf("logs = %+v", r)
		}
		if rep := approvePairs(t, rat); rep != nil || len(cloud.applied) != 0 {
			t.Fatalf("Approve wrote %v with a create in the plan", cloud.applied)
		}
	})

	t.Run("an in-place change is listed and allowed", func(t *testing.T) {
		cloud := &idsCloud{}
		cloud.put("aws_s3_bucket", liveBucket("acme-logs", nil))
		cloud.put("aws_s3_bucket", liveBucket("acme-data", map[string]string{"team": "web"}))
		rat := ratifyPairsFor(t, cloud, cfg,
			`{"address":"aws_s3_bucket.logs","id":"acme-logs","from":"hand"}`,
			`{"address":"aws_s3_bucket.data","id":"acme-data","from":"hand"}`,
		)
		if !rat.Plan.Ran || len(rat.Plan.Creates) != 0 || !contains(rat.Plan.Updates, "aws_s3_bucket.data") {
			t.Fatalf("plan = %+v, want one in-place update of aws_s3_bucket.data", rat.Plan)
		}
		if !rat.BarHolds {
			t.Fatalf("an in-place update stopped the bar: %s", rat.BarReason)
		}
		rep := approvePairs(t, rat)
		if rep == nil || outcomeFor(rep, "aws_s3_bucket.data") != OutcomeStamped || outcomeFor(rep, "aws_s3_bucket.logs") != OutcomeStamped {
			t.Fatalf("Approve = %+v, want both stamped", rep)
		}
		if got := cloud.liveTags(t, "aws_s3_bucket/acme-data"); got["team"] != "web" || got["tofu-estate"] != testEstate {
			t.Errorf("live tags %v: the marker write must add the markers and change nothing else", got)
		}
	})
}

// A three-member count set paired at every index gets tofu-slot; one paired
// at 0 and 2 gets none and each member says the next plan adds it; an
// address too long for one tag gets continuation tags.
func TestIDs_countSlotsAndContinuationTags(t *testing.T) {
	long := strings.Repeat("k", 300)
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
locals {
  long = "` + long + `"
}

resource "aws_vpc" "pool" {
  count      = 3
  cidr_block = "10.${count.index}.0.0/16"
}

resource "aws_vpc" "long" {
  for_each   = toset([local.long])
  cidr_block = "10.9.0.0/16"
}
`})
	longAddr := `aws_vpc.long["` + long + `"]`
	newCloud := func() *idsCloud {
		c := &idsCloud{}
		c.put("aws_vpc", liveVPC("vpc-p0", "10.0.0.0/16", nil))
		c.put("aws_vpc", liveVPC("vpc-p1", "10.1.0.0/16", nil))
		c.put("aws_vpc", liveVPC("vpc-p2", "10.2.0.0/16", nil))
		c.put("aws_vpc", liveVPC("vpc-long", "10.9.0.0/16", nil))
		return c
	}
	longLine := `{"address":"aws_vpc.long[\"` + long + `\"]","id":"vpc-long","from":"hand"}`

	t.Run("every index paired", func(t *testing.T) {
		cloud := newCloud()
		rat := ratifyPairsFor(t, cloud, cfg,
			`{"address":"aws_vpc.pool[0]","id":"vpc-p0","from":"hand"}`,
			`{"address":"aws_vpc.pool[1]","id":"vpc-p1","from":"hand"}`,
			`{"address":"aws_vpc.pool[2]","id":"vpc-p2","from":"hand"}`,
			longLine,
		)
		for i, slot := range []string{"0", "1", "2"} {
			addr := "aws_vpc.pool[" + slot + "]"
			r := resultFor(t, rat, addr)
			if r.Tags[discovery.TagSlot] != slot || r.SlotNote != "" {
				t.Errorf("%s: tags %v note %q, want tofu-slot %d", addr, r.Tags, r.SlotNote, i)
			}
		}
		lr := resultFor(t, rat, longAddr)
		if _, ok := lr.Tags[discovery.AddressTagKey(1)]; !ok {
			t.Fatalf("long address tags %v, want a continuation tag", keysOf(lr.Tags))
		}
		if !sameTags(lr.Tags, wantAddressTags(longAddr)) {
			t.Errorf("long address tags %v, want %v", keysOf(lr.Tags), keysOf(wantAddressTags(longAddr)))
		}
		if !rat.BarHolds {
			t.Fatalf("bar: %s", rat.BarReason)
		}

		rep := approvePairs(t, rat)
		if rep == nil {
			t.Fatal("nothing written")
		}
		if got := cloud.liveTags(t, "aws_vpc/vpc-p1")[discovery.TagSlot]; got != "1" {
			t.Errorf("pool[1] live tofu-slot = %q, want 1", got)
		}
		live := cloud.liveTags(t, "aws_vpc/vpc-long")
		for k, v := range wantAddressTags(longAddr) {
			if live[k] != v {
				t.Errorf("long: live %s = %q, want %q", k, live[k], v)
			}
		}
	})

	t.Run("indices 0 and 2 get no slot", func(t *testing.T) {
		cloud := newCloud()
		rat := ratifyPairsFor(t, cloud, cfg,
			`{"address":"aws_vpc.pool[0]","id":"vpc-p0","from":"hand"}`,
			`{"address":"aws_vpc.pool[2]","id":"vpc-p2","from":"hand"}`,
			longLine,
		)
		for _, addr := range []string{"aws_vpc.pool[0]", "aws_vpc.pool[2]"} {
			r := resultFor(t, rat, addr)
			if _, slot := r.Tags[discovery.TagSlot]; slot {
				t.Errorf("%s: tags %v, want no tofu-slot", addr, r.Tags)
			}
			if !strings.Contains(r.SlotNote, "next plan adds it") {
				t.Errorf("%s: slot note %q", addr, r.SlotNote)
			}
		}
		if !contains(rat.Plan.Creates, "aws_vpc.pool[1]") || rat.BarHolds {
			t.Errorf("plan %+v bar %v: the unpaired index is a create", rat.Plan, rat.BarHolds)
		}
	})
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

const idsMarkerConfig = `
resource "aws_s3_bucket" "other" {
  bucket = "acme-other"
}

resource "aws_s3_bucket" "moved" {
  bucket = "acme-moved"
}

resource "aws_key_pair" "deployer" {
  key_name = "deployer"
}

resource "aws_s3_bucket" "gone" {
  bucket = "acme-gone"
}

resource "aws_iam_role_policy_attachment" "app" {
  role       = "app"
  policy_arn = "arn:aws:iam::aws:policy/ReadOnlyAccess"
}
`

// Another estate's marker and this estate's marker at another address are
// refused on the live read, create-only tags and a logged id for a type
// whose logged id is not proven to be its import id are refused before any
// provider call, and a gone id is MISSING.
func TestIDs_markerRefusalsAndMissing(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsMarkerConfig})
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("acme-other", map[string]string{"tofu-estate": "other-team", "tofu-address": "aws_s3_bucket.other"}))
	cloud.put("aws_s3_bucket", liveBucket("acme-moved", map[string]string{"tofu-estate": testEstate, "tofu-address": "aws_s3_bucket.elsewhere"}))
	cloud.put("aws_key_pair", cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("deployer"), "key_name": cty.StringVal("deployer"), "tags": tagsVal(nil),
	}))

	rat := ratifyPairsFor(t, cloud, cfg,
		`{"address":"aws_s3_bucket.other","id":"acme-other","from":"hand"}`,
		`{"address":"aws_s3_bucket.moved","id":"acme-moved","from":"hand"}`,
		`{"address":"aws_key_pair.deployer","id":"deployer","from":"hand"}`,
		`{"address":"aws_s3_bucket.gone","id":"acme-gone","from":"index:aws/000000000000/us-east-1/AWS::S3::Bucket/acme-gone"}`,
		`{"address":"aws_iam_role_policy_attachment.app","id":"app-20261130091406","from":"log:ci.log:9"}`,
	)

	wantRefused(t, rat, "aws_s3_bucket.other", `tofu-estate = "other-team"`)
	wantRefused(t, rat, "aws_s3_bucket.moved", `"aws_s3_bucket.elsewhere"`, "live-mv")
	wantRefused(t, rat, "aws_key_pair.deployer", "only when it is created")
	wantRefused(t, rat, "aws_iam_role_policy_attachment.app", "Pair it by hand")
	for _, imp := range cloud.imports {
		if strings.HasPrefix(imp, "aws_key_pair/") || strings.HasPrefix(imp, "aws_iam_role_policy_attachment/") {
			t.Errorf("%s was read; its refusal comes before any provider call", imp)
		}
	}

	gone := resultFor(t, rat, "aws_s3_bucket.gone")
	if gone.Status != StatusMissing || !strings.Contains(gone.Reason, "does not exist") || len(gone.Tags) != 0 {
		t.Errorf("gone = %+v, want MISSING with no tags", gone)
	}

	rep := approvePairs(t, rat)
	if rep != nil || len(cloud.applied) != 0 {
		t.Errorf("Approve wrote %v", cloud.applied)
	}
}

// The declared check by itself: module instances and keys included, and an
// expansion that cannot be evaluated is undetermined, never a pass.
func TestCheckDeclared(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{
		"main.tf": `
module "team" {
  source   = "./team"
  for_each = toset(["a", "b"])
  name     = each.key
}

module "single" {
  source = "./team"
  name   = "single"
}

resource "aws_s3_bucket" "seed" {
  bucket = "acme-seed"
}

resource "aws_vpc" "lots" {
  count      = length(aws_s3_bucket.seed.bucket)
  cidr_block = "10.0.0.0/16"
}
`,
		"team/main.tf": `
variable "name" {
  type = string
}

resource "aws_s3_bucket" "this" {
  bucket = "acme-${var.name}"
}
`,
	})
	for addr, want := range map[string]DeclaredVerdict{
		`module.team["a"].aws_s3_bucket.this`: Declared,
		`module.team["c"].aws_s3_bucket.this`: Undeclared,
		`module.team.aws_s3_bucket.this`:      Undeclared,
		`module.single.aws_s3_bucket.this`:    Declared,
		`module.single[0].aws_s3_bucket.this`: Undeclared,
		`module.nope.aws_s3_bucket.this`:      Undeclared,
		`module.team["a"].aws_s3_bucket.that`: Undeclared,
		`aws_vpc.lots[0]`:                     DeclaredUndetermined,
		`aws_vpc.lots`:                        Undeclared,
		`aws_vpc.missing`:                     Undeclared,
	} {
		t.Run(addr, func(t *testing.T) {
			a, diags := addrs.ParseAbsResourceInstanceStr(addr)
			if diags.HasErrors() {
				t.Fatal(diags.Err())
			}
			got := CheckDeclared(context.Background(), cfg, a)
			if got.Verdict != want {
				t.Fatalf("verdict %s (%s), want %s", got.Verdict, got.Reason, want)
			}
			if want == Declared && (got.Instance.Resource == nil || got.Module == nil) {
				t.Errorf("declared with no block or module: %+v", got)
			}
			if want != Declared && got.Reason == "" {
				t.Errorf("verdict %s with no reason", got.Verdict)
			}
		})
	}
}
