// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// The cold-start walk's pairing rounds over a fake cloud: ids that render
// from the caller's account, from a paired parent's read, and through a
// for_each over another block; an unread data source that leaves unknown
// only what depends on it; tags and relations that tell listed objects
// apart. Nothing here touches a network.

const roundsConfig = `
provider "aws" {
  region = "us-east-1"
  default_tags {
    tags = { team = "platform" }
  }
}

data "aws_caller_identity" "me" {}

data "terraform_remote_state" "other" {
  backend = "remote"
  config = {
    organization = "acme"
    workspaces   = { name = "other" }
  }
}

locals {
  settings = [
    { key = "a", value = data.terraform_remote_state.other.outputs.a },
    { key = "b", value = "plain" },
  ]
}

# A name built from the caller's account.
resource "aws_s3_bucket" "data" {
  bucket = "acme-data-${data.aws_caller_identity.me.account_id}"
}

# A type the listing does not cover, its id the paired bucket's.
resource "aws_s3_bucket_versioning" "data" {
  bucket = aws_s3_bucket.data.id
  versioning_configuration {
    status = "Enabled"
  }
}

# A for_each over another block's instances.
resource "aws_s3_bucket" "logs" {
  for_each = toset(["a", "b"])
  bucket   = "acme-logs-${each.key}"
}

resource "aws_s3_bucket_public_access_block" "logs" {
  for_each = aws_s3_bucket.logs
  bucket   = each.value.id
}

# A count over a list whose length is written out, one element of which
# reads a data source pairing cannot read.
resource "aws_ssm_parameter" "setting" {
  count = length(local.settings)
  name  = "/acme/${local.settings[count.index].key}"
  type  = "String"
  value = local.settings[count.index].value
}

# Two listed VPCs share the CIDR; the tags tell them apart.
resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
  tags = {
    Name = "main"
  }
}

# A subscription told from the topic's other one by its relation to the
# paired topic and its protocol.
resource "aws_sns_topic" "orders" {
  name = "orders"
}

resource "aws_sns_topic_subscription" "to_queue" {
  topic_arn = aws_sns_topic.orders.arn
  protocol  = "sqs"
  endpoint  = "arn:aws:sqs:us-east-1:123456789012:orders-worker"
}

# Its id renders, and no object has it.
resource "aws_s3_bucket_versioning" "gone" {
  bucket = "acme-gone"
  versioning_configuration {
    status = "Enabled"
  }
}

# Its name is the unread data source's.
resource "aws_s3_bucket" "remote" {
  bucket = data.terraform_remote_state.other.outputs.bucket
}
`

const (
	topicARN = "arn:aws:sns:us-east-1:123456789012:orders"
	subQueue = topicARN + ":0001"
	subOther = topicARN + ":0002"
)

// roundsCloud is the fake cloud: objects by "type/id", every read counted.
type roundsCloud struct {
	objects map[string]map[string]string
	reads   []string
}

func roundsSchemas() map[string]providers.Schema {
	attrs := func(names ...string) providers.Schema {
		a := map[string]*configschema.Attribute{
			"id":   {Type: cty.String, Computed: true},
			"arn":  {Type: cty.String, Computed: true},
			"tags": {Type: cty.Map(cty.String), Optional: true},
		}
		for _, n := range names {
			a[n] = &configschema.Attribute{Type: cty.String, Optional: true}
		}
		return providers.Schema{Block: &configschema.Block{Attributes: a}}
	}
	return map[string]providers.Schema{
		"aws_s3_bucket":                     attrs("bucket"),
		"aws_s3_bucket_versioning":          attrs("bucket"),
		"aws_s3_bucket_public_access_block": attrs("bucket"),
		"aws_ssm_parameter":                 attrs("name", "type", "value"),
		"aws_vpc":                           attrs("cidr_block"),
		"aws_sns_topic":                     attrs("name"),
		"aws_sns_topic_subscription":        attrs("topic_arn", "protocol", "endpoint"),
	}
}

func (c *roundsCloud) provider() *tofu.MockProvider {
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider:      providers.Schema{Block: &configschema.Block{}},
			ResourceTypes: roundsSchemas(),
		},
	}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State:    cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal(r.Target.ID)}),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		key := r.TypeName + "/" + r.PriorState.GetAttr("id").AsString()
		c.reads = append(c.reads, key)
		obj, ok := c.objects[key]
		if !ok {
			return providers.ReadResourceResponse{NewState: cty.NullVal(r.PriorState.Type())}
		}
		vals := map[string]cty.Value{}
		for k, v := range obj {
			vals[k] = cty.StringVal(v)
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	return p
}

func roundsCloudObjects() *roundsCloud {
	obj := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	data := "acme-data-" + pairAccount
	return &roundsCloud{objects: map[string]map[string]string{
		"aws_s3_bucket/" + data:                         obj("id", data, "bucket", data, "arn", "arn:aws:s3:::"+data),
		"aws_s3_bucket/acme-logs-a":                     obj("id", "acme-logs-a", "bucket", "acme-logs-a", "arn", "arn:aws:s3:::acme-logs-a"),
		"aws_s3_bucket/acme-logs-b":                     obj("id", "acme-logs-b", "bucket", "acme-logs-b", "arn", "arn:aws:s3:::acme-logs-b"),
		"aws_s3_bucket_versioning/" + data:              obj("id", data, "bucket", data),
		"aws_s3_bucket_public_access_block/acme-logs-a": obj("id", "acme-logs-a", "bucket", "acme-logs-a"),
		"aws_s3_bucket_public_access_block/acme-logs-b": obj("id", "acme-logs-b", "bucket", "acme-logs-b"),
		"aws_ssm_parameter//acme/a":                     obj("id", "/acme/a", "name", "/acme/a"),
		"aws_ssm_parameter//acme/b":                     obj("id", "/acme/b", "name", "/acme/b"),
		"aws_vpc/vpc-0main":                             obj("id", "vpc-0main", "cidr_block", "10.0.0.0/16"),
		"aws_sns_topic/" + topicARN:                     obj("id", topicARN, "arn", topicARN, "name", "orders"),
		"aws_sns_topic_subscription/" + subQueue:        obj("id", subQueue, "arn", subQueue),
		"aws_sns_topic_subscription/" + subOther:        obj("id", subOther, "arn", subOther),
	}}
}

// roundsModels answers the one-by-one reads of listed objects that the
// listing carries no properties or tags for.
func roundsModels(calls *[]string) ModelSource {
	models := map[string]map[string]any{
		"vpc-0main":  {"VpcId": "vpc-0main", "CidrBlock": "10.0.0.0/16", "Tags": []any{map[string]any{"Key": "Name", "Value": "main"}, map[string]any{"Key": "team", "Value": "platform"}}},
		"vpc-0other": {"VpcId": "vpc-0other", "CidrBlock": "10.0.0.0/16", "Tags": []any{map[string]any{"Key": "Name", "Value": "other"}, map[string]any{"Key": "team", "Value": "platform"}}},
		subQueue:     {"TopicArn": topicARN, "Protocol": "sqs", "Endpoint": "arn:aws:sqs:us-east-1:123456789012:orders-worker"},
		subOther:     {"TopicArn": topicARN, "Protocol": "lambda", "Endpoint": "arn:aws:lambda:us-east-1:123456789012:function:handler"},
	}
	return func(_ context.Context, region, cfnType, identifier string) (map[string]any, error) {
		*calls = append(*calls, cfnType+" "+identifier)
		if m, ok := models[identifier]; ok {
			return m, nil
		}
		return nil, fmt.Errorf("no such object %s", identifier)
	}
}

func roundsVersion(t *testing.T) *adoption.IndexVersion {
	t.Helper()
	east := "us-east-1"
	data := "acme-data-" + pairAccount
	nodes := []adoption.Node{
		pairNode(east, "AWS::S3::Bucket", data, map[string]any{"BucketName": data}, nil),
		pairNode(east, "AWS::S3::Bucket", "acme-logs-a", map[string]any{"BucketName": "acme-logs-a"}, nil),
		pairNode(east, "AWS::S3::Bucket", "acme-logs-b", map[string]any{"BucketName": "acme-logs-b"}, nil),
		pairNode(east, "AWS::EC2::VPC", "vpc-0main", map[string]any{}, nil),
		pairNode(east, "AWS::EC2::VPC", "vpc-0other", map[string]any{}, nil),
		pairNode(east, "AWS::SNS::Topic", topicARN, map[string]any{}, nil),
		pairNode(east, "AWS::SNS::Subscription", subQueue, map[string]any{}, nil),
		pairNode(east, "AWS::SNS::Subscription", subOther, map[string]any{}, nil),
	}
	var coverage []adoption.CoverageEntry
	for _, ty := range []string{"AWS::S3::Bucket", "AWS::EC2::VPC", "AWS::SNS::Topic", "AWS::SNS::Subscription"} {
		coverage = append(coverage, adoption.CoverageEntry{ListedType: ty, Location: east, Verdict: "listed"})
	}
	scope := map[string]any{"kind": "cloud", "substrate": "aws", "scopeId": pairAccount, "locations": []any{east}, "types": "*"}
	raw, _, _, err := adoption.EncodeIndexVersion(scope, adoption.Source{Kind: "cloud", Name: "behold-lister"}, "2026-12-12T10:00:00Z", coverage, nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func runRounds(t *testing.T, cloud *roundsCloud, modelCalls *[]string) *PairingResult {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": roundsConfig})
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       roundsVersion(t),
		IndexScope:  "cloud/aws/" + pairAccount + "/x",
		IndexName:   "v.json",
		RootAccount: pairAccount,
		Providers:   pairingProviders,
		Models:      roundsModels(modelCalls),
		Schemas:     roundsSchemas(),
		// The identity data read the command runs before pairing; the
		// remote state is not among them, as its platform is gone.
		DataResults: map[string]cty.Value{
			"data.aws_caller_identity.me": cty.ObjectVal(map[string]cty.Value{"account_id": cty.StringVal(pairAccount)}),
		},
		Live:      &fakeProviders{provider: cloud.provider()},
		PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

func TestPairingRounds_rendersReadsAndTellsApart(t *testing.T) {
	cloud := roundsCloudObjects()
	var modelCalls []string
	res := runRounds(t, cloud, &modelCalls)
	rep := res.Report
	paired := pairedOf(rep)
	data := "acme-data-" + pairAccount

	for address, want := range map[string]string{
		`aws_s3_bucket.data`:                          data,
		`aws_s3_bucket_versioning.data`:               data,
		`aws_s3_bucket.logs["a"]`:                     "acme-logs-a",
		`aws_s3_bucket_public_access_block.logs["a"]`: "acme-logs-a",
		`aws_s3_bucket_public_access_block.logs["b"]`: "acme-logs-b",
		`aws_ssm_parameter.setting[0]`:                "/acme/a",
		`aws_ssm_parameter.setting[1]`:                "/acme/b",
		`aws_vpc.main`:                                "vpc-0main",
		`aws_sns_topic.orders`:                        topicARN,
		`aws_sns_topic_subscription.to_queue`:         subQueue,
	} {
		got, ok := paired[address]
		if !ok {
			t.Errorf("%s is not paired; report:\n%s", address, reportText(t, rep))
			continue
		}
		if got.ID != want {
			t.Errorf("%s paired with %q, want %q", address, got.ID, want)
		}
	}

	// A pair with no listed object behind it says so, and its line names
	// configuration as its source.
	if v := paired[`aws_s3_bucket_versioning.data`]; v.Node != "" || !strings.Contains(v.On, "the provider's read confirms it") {
		t.Errorf("versioning = %+v, want a pair no listed object is behind, confirmed by its read", v)
	}
	if !strings.Contains(string(res.File), `{"address":"aws_s3_bucket_versioning.data","id":"`+data+`","from":"config"}`) {
		t.Errorf("the pairs file has no config line for the versioning:\n%s", res.File)
	}
	if v := paired[`aws_vpc.main`]; !strings.Contains(v.On, "tags Name = main, team = platform") {
		t.Errorf("vpc paired on %q, want its tags with default_tags merged", v.On)
	}
	if s := paired[`aws_sns_topic_subscription.to_queue`]; !strings.Contains(s.On, "topic_arn = "+topicARN+" (a paired parent's)") || !strings.Contains(s.On, "protocol = sqs") {
		t.Errorf("subscription paired on %q, want its relation to the topic and its protocol", s.On)
	}

	// The rendered id no object has is not paired, and says why.
	gone, ok := instanceIn(rep.Unmatched, "aws_s3_bucket_versioning.gone")
	if !ok || !strings.Contains(gone.Reason, "found no object") {
		t.Errorf("gone = %+v, want unmatched: the read found no object", gone)
	}
	// What depends on the unread data source does not pair.
	if _, ok := paired["aws_s3_bucket.remote"]; ok {
		t.Errorf("aws_s3_bucket.remote is paired, and its name is the unread data source's")
	}
	for _, line := range strings.Split(string(res.File), "\n") {
		if strings.Contains(line, "remote") {
			t.Errorf("the pairs file names the remote bucket: %s", line)
		}
	}
	if len(rep.Undecided) != 0 {
		t.Errorf("undetermined = %+v, want none", rep.Undecided)
	}

	// The models read are the VPCs' and the subscriptions', once each.
	if len(modelCalls) != 4 {
		t.Errorf("model reads = %v, want the two VPCs and the two subscriptions", modelCalls)
	}
	// Every pair was read once and nothing more.
	seen := map[string]int{}
	for _, r := range cloud.reads {
		seen[r]++
	}
	for k, n := range seen {
		if n != 1 {
			t.Errorf("%s read %d times", k, n)
		}
	}
}

// Two instances whose tags match one listed object pair neither.
func TestPairingRounds_tagsOneToOneOrNothing(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
provider "aws" {
  region = "us-east-1"
}

resource "aws_vpc" "a" {
  cidr_block = "10.0.0.0/16"
  tags = { Name = "main" }
}

resource "aws_vpc" "b" {
  cidr_block = "10.0.0.0/16"
  tags = { Name = "main" }
}
`})
	var calls []string
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: roundsVersion(t), IndexScope: "s", IndexName: "v.json",
		RootAccount: pairAccount, Providers: pairingProviders, Models: roundsModels(&calls),
		Schemas: roundsSchemas(), Live: &fakeProviders{provider: roundsCloudObjects().provider()}, PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	for _, a := range []string{"aws_vpc.a", "aws_vpc.b"} {
		if _, ok := pairedOf(res.Report)[a]; ok {
			t.Errorf("%s is paired; two instances claim one VPC", a)
		}
		if e, ok := instanceIn(res.Report.Ambiguous, a); !ok || !strings.Contains(e.Reason, "matches 2 declared instances") {
			t.Errorf("%s = %+v, want ambiguous", a, e)
		}
	}
}

// overBlockInstances gives a block whose for_each is another block's
// instances exactly that block's keys.
func TestPairingRounds_forEachOverABlock(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "aws_sns_topic" "this" {
  for_each = toset(["a", "b"])
  name     = each.key
}

resource "aws_sns_topic_subscription" "s" {
  for_each  = aws_sns_topic.this
  topic_arn = each.value.arn
  protocol  = "sqs"
  endpoint  = "x"
}
`})
	// The expansion follows the for_each to the block's own keys
	// ([staticeval.ForEachKeysByShape]), so nothing is left for
	// overBlockInstances.
	known, und := expandDeclared(context.Background(), cfg)
	if len(und) != 0 {
		t.Fatalf("undetermined = %+v, want none", und)
	}
	want := map[string]bool{`aws_sns_topic_subscription.s["a"]`: true, `aws_sns_topic_subscription.s["b"]`: true}
	for _, d := range known {
		delete(want, d.Addr.String())
	}
	if len(want) != 0 {
		t.Errorf("expansion lacks %v", want)
	}
	if more, still := overBlockInstances(cfg, known, und); len(more) != 0 || len(still) != 0 {
		t.Errorf("more = %v, still = %v; want nothing left", more, still)
	}
}

// withUnreadUnknown answers only the data sources the read phase did not.
func TestPairingRounds_unreadDataIsUnknown(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": roundsConfig})
	read := cty.ObjectVal(map[string]cty.Value{"account_id": cty.StringVal(pairAccount)})
	got := withUnreadUnknown(cfg, map[string]cty.Value{"data.aws_caller_identity.me": read})
	if v := got["data.aws_caller_identity.me"]; !v.RawEquals(read) {
		t.Errorf("the read data source = %#v, want its read value", v)
	}
	if v, ok := got["data.terraform_remote_state.other"]; !ok || v.IsKnown() {
		t.Errorf("the unread data source = %#v, want unknown", v)
	}
}

// A listed object whose properties leave out a value relation evidence
// compares (a rule listed without its group) is read; one whose properties
// carry every value is not.
func TestPairingEvidence_readsWhatTheListingLeavesOut(t *testing.T) {
	var calls []string
	pg := &pairing{
		ctx:        context.Background(),
		req:        PairingRequest{Models: roundsModels(&calls)},
		modelReads: map[string]map[string]any{},
		modelErrs:  map[string]string{},
	}
	st := &pairState{cfnType: "AWS::SNS::Subscription"}
	partial := pairNode("us-east-1", "AWS::SNS::Subscription", subQueue, map[string]any{"Protocol": "sqs"}, nil)
	whole := pairNode("us-east-1", "AWS::SNS::Subscription", subOther, map[string]any{"TopicArn": topicARN, "Protocol": "sqs"}, nil)
	ev := evidence{rel: []evidenceValue{{"topic_arn", topicARN}}, vals: []evidenceValue{{"protocol", "sqs"}}}
	view, why := pg.evidenceView(st, []*adoption.Node{&partial, &whole}, ev)
	if why != "" {
		t.Fatal(why)
	}
	if len(calls) != 1 || !strings.HasSuffix(calls[0], subQueue) {
		t.Fatalf("model reads = %v, want only the object listed without its topic", calls)
	}
	attrs, _ := view(&partial)
	if !evidenceMatches(partial.ListedType, attrs, nil, ev) {
		t.Errorf("the read object %v does not match %+v", attrs, ev)
	}
}

// A managed policy's ARN is composed from its name, its path and the
// account, so it pairs with its listed object by that id: no listed policy
// is read one by one, however many the account lists.
func TestPairingRounds_composedARN(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
provider "aws" {
  region = "us-east-1"
}

resource "aws_iam_policy" "team" {
  name   = "acme-team"
  path   = "/teams/"
  policy = "{}"
}
`})
	arn := "arn:aws:iam::" + pairAccount + ":policy/teams/acme-team"
	nodes := []adoption.Node{pairNode("global", "AWS::IAM::ManagedPolicy", arn, map[string]any{}, nil)}
	for i := 0; i < 2*evidenceReadBound; i++ {
		nodes = append(nodes, pairNode("global", "AWS::IAM::ManagedPolicy", fmt.Sprintf("arn:aws:iam::aws:policy/Managed%d", i), map[string]any{}, nil))
	}
	scope := map[string]any{"kind": "cloud", "substrate": "aws", "scopeId": pairAccount, "locations": []any{"us-east-1"}, "types": "*"}
	raw, _, _, err := adoption.EncodeIndexVersion(scope, adoption.Source{Kind: "cloud", Name: "behold-lister"}, "2026-12-12T10:00:00Z",
		[]adoption.CoverageEntry{{ListedType: "AWS::IAM::ManagedPolicy", Location: "global", Verdict: "listed"}}, nodes)
	if err != nil {
		t.Fatal(err)
	}
	version, err := adoption.ParseIndexVersion(raw)
	if err != nil {
		t.Fatal(err)
	}
	cloud := &roundsCloud{objects: map[string]map[string]string{
		"aws_iam_policy/" + arn: {"id": arn, "arn": arn, "name": "acme-team", "path": "/teams/"},
	}}
	schemas := roundsSchemas()
	schemas["aws_iam_policy"] = providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":     {Type: cty.String, Computed: true},
		"arn":    {Type: cty.String, Computed: true},
		"name":   {Type: cty.String, Optional: true},
		"path":   {Type: cty.String, Optional: true},
		"policy": {Type: cty.String, Optional: true},
	}}}
	p := cloud.provider()
	p.GetProviderSchemaResponse.ResourceTypes = schemas
	var calls []string
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: version, IndexScope: "s", IndexName: "v.json",
		RootAccount: pairAccount, Providers: pairingProviders, Models: roundsModels(&calls),
		Schemas: schemas, Live: &fakeProviders{provider: p}, PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	got, ok := pairedOf(res.Report)["aws_iam_policy.team"]
	if !ok || got.ID != arn {
		t.Fatalf("aws_iam_policy.team = %+v (%v), want paired with %s; report:\n%s", got, ok, arn, reportText(t, res.Report))
	}
	if !strings.Contains(got.On, "ARN composed from its configuration and the account") {
		t.Errorf("paired on %q, want the composed ARN", got.On)
	}
	if len(calls) != 0 {
		t.Errorf("model reads = %d, want none", len(calls))
	}
}
