// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
)

// GitHub issue #2445: live-import -pair-out over a fixture configuration
// and an index version built in the test. Nothing here touches a network:
// the one model read goes through a fake ModelSource, and the provider
// configurations' regions and accounts are given.

const pairAccount = "123456789012"

const pairingConfig = `
provider "aws" {
  region = "us-east-1"
}

provider "aws" {
  alias  = "replica"
  region = "eu-west-1"
}

provider "aws" {
  alias  = "other"
  region = "us-east-1"
}

# Pairs: a client-named bucket, two for_each instances, a VPC by its
# cidr_block, a queue whose URL renders from configuration, and a function
# whose listed identifier is its ARN, so its id needs the model.
resource "aws_s3_bucket" "assets" {
  bucket = "acme-assets"
}

resource "aws_s3_bucket" "logs" {
  for_each = toset(["eu", "us"])
  bucket   = "acme-logs-${each.key}"
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_sqs_queue" "orders" {
  name = "orders"
}

resource "aws_lambda_function" "handler" {
  function_name = "handler"
  role          = "arn:aws:iam::123456789012:role/handler"
  handler       = "index.handler"
  runtime       = "nodejs20.x"
}

# No pair: two listed groups named web.
resource "aws_security_group" "web" {
  name = "web"
}

# No pair: one listed VPC two instances could claim.
resource "aws_vpc" "a" {
  cidr_block = "10.1.0.0/16"
}

resource "aws_vpc" "b" {
  cidr_block = "10.1.0.0/16"
}

# No pair: another estate's marker.
resource "aws_s3_bucket" "taken" {
  bucket = "acme-taken"
}

# No pair: the listed type has no translation to this type's import id.
resource "aws_iam_role_policy" "inline" {
  role   = "app"
  name   = "inline"
  policy = "{}"
}

# Already owned: the listed bucket carries this estate's marker here.
resource "aws_s3_bucket" "mine" {
  bucket = "acme-mine"
}

# Not listed, and its id renders from configuration: paired on that id.
resource "aws_cloudwatch_log_group" "app" {
  name = "/app"
}

# Not listed, and EC2 assigns its id: not paired.
resource "aws_internet_gateway" "gw" {
  vpc_id = "vpc-0main"
}

# Outside the listing: another region, another account.
resource "aws_s3_bucket" "replica" {
  provider = aws.replica
  bucket   = "acme-replica"
}

resource "aws_s3_bucket" "other" {
  provider = aws.other
  bucket   = "acme-other"
}

# A hand line names another id than the listing.
resource "aws_iam_role" "app" {
  name               = "app"
  assume_role_policy = "{}"
}

# Not an AWS listing's type at all.
resource "random_id" "suffix" {
  byte_length = 4
}

# Its count reads a resource attribute: undetermined.
resource "aws_s3_bucket" "derived" {
  count  = length(aws_s3_bucket.assets.bucket) > 3 ? 1 : 0
  bucket = "acme-derived"
}
`

const lambdaARN = "arn:aws:lambda:us-east-1:123456789012:function:handler"
const ordersURL = "https://sqs.us-east-1.amazonaws.com/123456789012/orders"

func pairNode(location, cfnType, native string, attrs map[string]any, tags map[string]string) adoption.Node {
	return adoption.Node{
		ID:         "aws/" + pairAccount + "/" + location + "/" + cfnType + "/" + native,
		Kind:       cfnType,
		Lexicon:    "aws",
		ListedType: cfnType,
		Location:   location,
		NativeID:   native,
		Attrs:      attrs,
		Tags:       tags,
	}
}

func pairNodeID(location, cfnType, native string) string {
	return "aws/" + pairAccount + "/" + location + "/" + cfnType + "/" + native
}

// pairingVersion is the fixture's index version: account pairAccount,
// us-east-1 plus IAM's global location, log groups not listed.
func pairingVersion(t *testing.T) (*adoption.IndexVersion, []byte, string, string) {
	t.Helper()
	east := "us-east-1"
	nodes := []adoption.Node{
		pairNode(east, "AWS::S3::Bucket", "acme-assets", map[string]any{"BucketName": "acme-assets"}, nil),
		pairNode(east, "AWS::S3::Bucket", "acme-logs-eu", map[string]any{"BucketName": "acme-logs-eu"}, nil),
		pairNode(east, "AWS::S3::Bucket", "acme-logs-us", map[string]any{"BucketName": "acme-logs-us"}, nil),
		pairNode(east, "AWS::S3::Bucket", "acme-taken", map[string]any{"BucketName": "acme-taken"}, map[string]string{"tofu-estate": "other-estate", "tofu-address": "aws_s3_bucket.data"}),
		pairNode(east, "AWS::S3::Bucket", "acme-mine", map[string]any{"BucketName": "acme-mine"}, map[string]string{"tofu-estate": testEstate, "tofu-address": "aws_s3_bucket.mine"}),
		pairNode(east, "AWS::S3::Bucket", "stray-bucket", map[string]any{"BucketName": "stray-bucket"}, nil),
		pairNode(east, "AWS::EC2::VPC", "vpc-0main", map[string]any{"VpcId": "vpc-0main", "CidrBlock": "10.0.0.0/16"}, map[string]string{"Name": "main"}),
		pairNode(east, "AWS::EC2::VPC", "vpc-0shared", map[string]any{"VpcId": "vpc-0shared", "CidrBlock": "10.1.0.0/16"}, nil),
		pairNode(east, "AWS::EC2::VPC", "vpc-0other", map[string]any{"VpcId": "vpc-0other", "CidrBlock": "10.9.0.0/16"}, nil),
		pairNode(east, "AWS::SQS::Queue", ordersURL, map[string]any{"QueueUrl": ordersURL}, nil),
		pairNode(east, "AWS::Lambda::Function", lambdaARN, map[string]any{}, nil),
		pairNode(east, "AWS::EC2::SecurityGroup", "sg-0aaa", map[string]any{"Id": "sg-0aaa", "GroupName": "web", "VpcId": "vpc-0main"}, nil),
		pairNode(east, "AWS::EC2::SecurityGroup", "sg-0bbb", map[string]any{"Id": "sg-0bbb", "GroupName": "web", "VpcId": "vpc-0other"}, nil),
		pairNode("global", "AWS::IAM::Role", "app", map[string]any{"RoleName": "app"}, nil),
		pairNode("global", "AWS::IAM::RolePolicy", "inline|app", map[string]any{"PolicyName": "inline", "RoleName": "app"}, nil),
	}
	var coverage []adoption.CoverageEntry
	for _, ty := range []string{"AWS::S3::Bucket", "AWS::EC2::VPC", "AWS::SQS::Queue", "AWS::Lambda::Function", "AWS::EC2::SecurityGroup"} {
		coverage = append(coverage, adoption.CoverageEntry{ListedType: ty, Location: east, Verdict: "listed"})
	}
	for _, ty := range []string{"AWS::IAM::Role", "AWS::IAM::RolePolicy"} {
		coverage = append(coverage, adoption.CoverageEntry{ListedType: ty, Location: "global", Verdict: "listed"})
	}
	scope := map[string]any{"kind": "cloud", "substrate": "aws", "scopeId": pairAccount, "locations": []any{east}, "types": "*"}
	data, key, name, err := adoption.EncodeIndexVersion(scope, adoption.Source{Kind: "cloud", Name: "behold-lister"}, "2026-12-12T10:00:00Z", coverage, nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(data)
	if err != nil {
		t.Fatalf("the fixture version does not parse: %s", err)
	}
	return v, data, key, name
}

func pairingProviders(addr addrs.AbsProviderConfig) PairingProvider {
	p := PairingProvider{Addr: addr, Name: "aws", File: "main.tf", Line: 2, Region: "us-east-1", Account: pairAccount}
	switch addr.Alias {
	case "replica":
		p.Name, p.Line, p.Region = "aws.replica", 6, "eu-west-1"
	case "other":
		p.Name, p.Line, p.Account = "aws.other", 11, "444444444444"
	}
	return p
}

type fakeModels struct {
	calls []string
}

func (f *fakeModels) source() ModelSource {
	return func(_ context.Context, region, cfnType, identifier string) (map[string]any, error) {
		f.calls = append(f.calls, region+" "+cfnType+" "+identifier)
		if identifier == lambdaARN {
			return map[string]any{"FunctionName": "handler", "Arn": lambdaARN}, nil
		}
		return nil, fmt.Errorf("no such object %s", identifier)
	}
}

const pairingExisting = `{"pairs":"v1"}
{"address":"aws_vpc.main","id":"vpc-0main","from":"log:ci.log:12"}
{"address": "aws_iam_role.app",  "id": "app-role", "from": "hand"}
{"address":"aws_s3_bucket.gone","id":"acme-gone","from":"index:aws/123456789012/us-east-1/AWS::S3::Bucket/acme-gone"}
`

func runPairing(t *testing.T, existing []byte, models *fakeModels) *PairingResult {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": pairingConfig})
	v, _, key, name := pairingVersion(t)
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       v,
		IndexScope:  key,
		IndexName:   name,
		IndexStore:  "/store",
		RootAccount: pairAccount,
		Providers:   pairingProviders,
		Models:      models.source(),
		PairsPath:   "pairs.jsonl",
		Existing:    existing,
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

// runPairingEdited is [runPairing] with no pairs file, over the listing
// with edit applied to each of its nodes.
func runPairingEdited(t *testing.T, edit func(*adoption.Node)) *PairingResult {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": pairingConfig})
	v, _, key, name := pairingVersion(t)
	for i := range v.Nodes {
		edit(&v.Nodes[i])
	}
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexScope: key, IndexName: name, IndexStore: "/store",
		RootAccount: pairAccount, Providers: pairingProviders, Models: (&fakeModels{}).source(), PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

func pairedOf(rep views.LiveImportPairingReport) map[string]views.LiveImportPairingPaired {
	out := map[string]views.LiveImportPairingPaired{}
	for _, p := range rep.Paired {
		out[p.Address] = p
	}
	return out
}

func instanceIn(group []views.LiveImportPairingInstance, address string) (views.LiveImportPairingInstance, bool) {
	for _, e := range group {
		if e.Address == address {
			return e, true
		}
	}
	return views.LiveImportPairingInstance{}, false
}

func TestPairing_pairsWithTheIDTheProviderTakes(t *testing.T) {
	models := &fakeModels{}
	res := runPairing(t, nil, models)
	paired := pairedOf(res.Report)

	for address, want := range map[string]struct{ id, node string }{
		`aws_s3_bucket.assets`:        {"acme-assets", pairNodeID("us-east-1", "AWS::S3::Bucket", "acme-assets")},
		`aws_s3_bucket.logs["eu"]`:    {"acme-logs-eu", pairNodeID("us-east-1", "AWS::S3::Bucket", "acme-logs-eu")},
		`aws_s3_bucket.logs["us"]`:    {"acme-logs-us", pairNodeID("us-east-1", "AWS::S3::Bucket", "acme-logs-us")},
		`aws_vpc.main`:                {"vpc-0main", pairNodeID("us-east-1", "AWS::EC2::VPC", "vpc-0main")},
		`aws_sqs_queue.orders`:        {ordersURL, pairNodeID("us-east-1", "AWS::SQS::Queue", ordersURL)},
		`aws_lambda_function.handler`: {"handler", pairNodeID("us-east-1", "AWS::Lambda::Function", lambdaARN)},
		`aws_iam_role.app`:            {"app", pairNodeID("global", "AWS::IAM::Role", "app")},
	} {
		got, ok := paired[address]
		if !ok {
			t.Errorf("%s is not paired; report:\n%s", address, reportText(t, res.Report))
			continue
		}
		if got.ID != want.id || got.Node != want.node {
			t.Errorf("%s paired with %s (%s), want %s (%s)", address, got.ID, got.Node, want.id, want.node)
		}
		line := string(pairLine(Pair{Address: address, ID: want.id, From: PairFromIndex + ":" + want.node}))
		if !bytes.Contains(res.File, []byte(line+"\n")) {
			t.Errorf("the pairs file has no line %s:\n%s", line, res.File)
		}
	}
	if p := paired[`aws_vpc.main`]; p.On != "cidr_block = 10.0.0.0/16" {
		t.Errorf("aws_vpc.main paired on %q, want its cidr_block", p.On)
	}

	// The model was read once, for the function, in its region.
	if len(models.calls) != 1 || models.calls[0] != "us-east-1 AWS::Lambda::Function "+lambdaARN {
		t.Errorf("model reads = %v, want one for the function", models.calls)
	}

	if _, err := ParsePairs("pairs.jsonl", bytes.NewReader(res.File)); err != nil {
		t.Errorf("the pairs file does not parse: %s\n%s", err, res.File)
	}
}

func TestPairing_noPairCasesGiveAReason(t *testing.T) {
	res := runPairing(t, nil, &fakeModels{})
	rep := res.Report
	paired := pairedOf(rep)
	for _, a := range []string{"aws_security_group.web", "aws_vpc.a", "aws_vpc.b", "aws_s3_bucket.taken", "aws_iam_role_policy.inline", "aws_s3_bucket.mine"} {
		if _, ok := paired[a]; ok {
			t.Errorf("%s is paired; it must not be", a)
		}
		if bytes.Contains(res.File, []byte(`"`+a+`"`)) {
			t.Errorf("the pairs file names %s", a)
		}
	}

	web, ok := instanceIn(rep.Ambiguous, "aws_security_group.web")
	if !ok || len(web.Candidates) != 2 || !strings.Contains(web.Reason, "2 listed objects match name = web") {
		t.Errorf("web = %+v, want ambiguous with two candidates", web)
	}
	for _, c := range web.Candidates {
		want := string(pairLine(Pair{Address: "aws_security_group.web", ID: c.ID, From: PairFromHand}))
		if c.ID == "" || c.Line != want || c.Name != "web" {
			t.Errorf("candidate %+v: want an id, the name web and the line %s", c, want)
		}
	}

	for _, a := range []string{"aws_vpc.a", "aws_vpc.b"} {
		e, ok := instanceIn(rep.Ambiguous, a)
		if !ok || !strings.Contains(e.Reason, "matches 2 declared instances") || len(e.Candidates) != 1 || e.Candidates[0].NativeID != "vpc-0shared" {
			t.Errorf("%s = %+v, want ambiguous over the one shared VPC", a, e)
		}
	}

	taken, ok := instanceIn(rep.Unmatched, "aws_s3_bucket.taken")
	if !ok || !strings.Contains(taken.Reason, "in the way") || len(taken.Candidates) != 1 || taken.Candidates[0].Owner != "other-estate" {
		t.Errorf("taken = %+v, want unmatched, in the way of other-estate", taken)
	}

	inline, ok := instanceIn(rep.Unmatched, "aws_iam_role_policy.inline")
	if !ok || len(inline.Candidates) != 1 || inline.Candidates[0].ID != "" || !strings.Contains(inline.Candidates[0].IDReason, "no translation") || inline.Candidates[0].Line != "" {
		t.Errorf("inline = %+v, want unmatched with its listed object, no id and the reason", inline)
	}

	if len(rep.Owned) != 1 || rep.Owned[0].Address != "aws_s3_bucket.mine" || rep.Owned[0].ID != "acme-mine" {
		t.Errorf("owned = %+v, want aws_s3_bucket.mine", rep.Owned)
	}

	// Unclaimed: the stray bucket and VPC, the shared VPC, both groups and
	// the bucket in the way, with its owner.
	unclaimed := map[string]views.LiveImportPairingNode{}
	for _, u := range rep.Unclaimed {
		unclaimed[u.NativeID] = u
	}
	for _, native := range []string{"stray-bucket", "vpc-0other", "vpc-0shared", "sg-0aaa", "sg-0bbb", "acme-taken"} {
		if _, ok := unclaimed[native]; !ok {
			t.Errorf("%s is not unclaimed: %+v", native, rep.Unclaimed)
		}
	}
	if u := unclaimed["acme-taken"]; u.Owner != "other-estate" || u.ID != "acme-taken" {
		t.Errorf("acme-taken unclaimed as %+v, want owner other-estate and its id", u)
	}
	for _, held := range []string{"acme-assets", "acme-mine", "vpc-0main"} {
		if _, ok := unclaimed[held]; ok {
			t.Errorf("%s is listed unclaimed, and an instance holds it", held)
		}
	}

	if len(rep.Undecided) != 1 || rep.Undecided[0].Address != "aws_s3_bucket.derived" {
		t.Errorf("undetermined = %+v, want aws_s3_bucket.derived", rep.Undecided)
	}
	if rep.Counts.Declared != 18 {
		t.Errorf("declared = %d, want 18", rep.Counts.Declared)
	}
}

func TestPairing_notListedAndUncoveredProviders(t *testing.T) {
	rep := runPairing(t, nil, &fakeModels{}).Report

	types := map[string]views.LiveImportPairingNotListed{}
	for _, n := range rep.NotListed {
		types[n.Type] = n
	}
	if gw := types["aws_internet_gateway"]; len(gw.Addresses) != 1 || gw.Addresses[0] != "aws_internet_gateway.gw" || !strings.Contains(gw.Reason, "AWS::EC2::InternetGateway") {
		t.Errorf("internet gateway not listed as %+v", gw)
	}
	// A type the version did not list pairs on the id its configuration
	// renders; with no provider to read it, -ids is what checks it.
	if lg, ok := pairedOf(rep)["aws_cloudwatch_log_group.app"]; !ok || lg.ID != "/app" || lg.Node != "" || !strings.Contains(lg.On, "not listed") {
		t.Errorf("log group = %+v, want paired on its rendered id", lg)
	}
	if r := types["random_id"]; len(r.Addresses) != 1 || !strings.Contains(r.Reason, "value terraform generated") {
		t.Errorf("random_id not listed as %+v", r)
	}

	provs := map[string]views.LiveImportPairingProvider{}
	for _, p := range rep.Uncovered {
		provs[p.Provider] = p
	}
	if p := provs["aws.replica"]; p.Region != "eu-west-1" || p.File != "main.tf" || !strings.Contains(p.Reason, "does not cover region eu-west-1") {
		t.Errorf("aws.replica = %+v", p)
	}
	if p := provs["aws.other"]; p.Account != "444444444444" || !strings.Contains(p.Reason, "account 444444444444") {
		t.Errorf("aws.other = %+v", p)
	}
	for _, a := range []string{"aws_s3_bucket.replica", "aws_s3_bucket.other"} {
		if e, ok := instanceIn(rep.Unmatched, a); !ok || !strings.Contains(e.Reason, "outside the listing") {
			t.Errorf("%s = %+v, want unmatched as outside the listing", a, e)
		}
	}
}

func TestPairing_rerunKeepsLogAndHandLines(t *testing.T) {
	res := runPairing(t, []byte(pairingExisting), &fakeModels{})
	rep := res.Report
	file := string(res.File)

	// Log and hand lines are kept byte for byte; the old index line is
	// rewritten away.
	for _, line := range []string{
		`{"address":"aws_vpc.main","id":"vpc-0main","from":"log:ci.log:12"}`,
		`{"address": "aws_iam_role.app",  "id": "app-role", "from": "hand"}`,
	} {
		if !strings.Contains(file, line+"\n") {
			t.Errorf("the kept line %s is not in the file as written:\n%s", line, file)
		}
	}
	if strings.Contains(file, "acme-gone") {
		t.Errorf("the old index line survived:\n%s", file)
	}
	if strings.Count(file, `"aws_vpc.main"`) != 1 || strings.Count(file, `"aws_iam_role.app"`) != 1 {
		t.Errorf("a kept address is written twice:\n%s", file)
	}

	kept := map[string]views.LiveImportPairingKept{}
	for _, k := range rep.Kept {
		kept[k.Address] = k
	}
	if k := kept["aws_vpc.main"]; k.Conflict != "" || k.From != "log:ci.log:12" {
		t.Errorf("aws_vpc.main kept as %+v, want no conflict", k)
	}
	if k := kept["aws_iam_role.app"]; !strings.Contains(k.Conflict, `"app"`) || !strings.Contains(k.Conflict, `"app-role"`) {
		t.Errorf("aws_iam_role.app kept as %+v, want the conflict with the listing's id", k)
	}
	if _, ok := kept["aws_s3_bucket.gone"]; ok {
		t.Errorf("an index line is reported as kept")
	}
	if _, ok := pairedOf(rep)["aws_iam_role.app"]; ok {
		t.Errorf("aws_iam_role.app is reported paired, and its hand line was kept in its place")
	}
	if _, err := ParsePairs("pairs.jsonl", strings.NewReader(file)); err != nil {
		t.Errorf("the rewritten file does not parse: %s\n%s", err, file)
	}

	// A second run over its own output is stable.
	again := runPairing(t, res.File, &fakeModels{})
	if !bytes.Equal(again.File, res.File) {
		t.Errorf("a re-run changed the file:\n%s\nthen:\n%s", res.File, again.File)
	}
}

func TestPairing_refusesAListingOfAnotherAccount(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": pairingConfig})
	v, _, key, name := pairingVersion(t)
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexScope: key, IndexName: name,
		RootAccount: "999999999999", Providers: pairingProviders, PairsPath: "pairs.jsonl",
	})
	if res != nil || !diags.HasErrors() || !strings.Contains(diags.Err().Error(), "Listing of another account") {
		t.Fatalf("res = %v, diags = %v; want the account refusal", res, diags.Err())
	}
}

func TestPairing_chooseIndexVersionByAccount(t *testing.T) {
	store := t.TempDir()
	_, data, key, name := pairingVersion(t)
	path := adoption.VersionPath(store, adoption.IndexRef{ScopeKey: key, Version: name})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// A listing of another account beside it.
	otherScope := map[string]any{"kind": "cloud", "substrate": "aws", "scopeId": "222222222222", "locations": []any{"us-east-1"}, "types": "*"}
	odata, okey, oname, err := adoption.EncodeIndexVersion(otherScope, adoption.Source{Kind: "cloud", Name: "behold-lister"}, "2026-12-12T11:00:00Z", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	opath := adoption.VersionPath(store, adoption.IndexRef{ScopeKey: okey, Version: oname})
	if err := os.MkdirAll(filepath.Dir(opath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opath, odata, 0o600); err != nil {
		t.Fatal(err)
	}

	choice, err := ChooseIndexVersion(store, pairAccount)
	if err != nil {
		t.Fatalf("ChooseIndexVersion: %s", err)
	}
	if choice.ScopeKey != key || choice.Name != name || !strings.Contains(choice.Note, "222222222222") {
		t.Errorf("choice = %+v, want %s/%s and a note naming the other account", choice, key, name)
	}

	if _, err := ChooseIndexVersion(store, "999999999999"); err == nil || !strings.Contains(err.Error(), "resolve to account 999999999999") {
		t.Errorf("a store with no listing of the root's account: %v", err)
	}
	if _, err := ChooseIndexVersion(filepath.Join(store, "index"), pairAccount); err == nil || !strings.Contains(err.Error(), "-index-store="+store) {
		t.Errorf("the index directory itself as the store: %v", err)
	}
}

// The report carries the five groups the readers in other repositories
// were built against, and decodes field for field from the fixture saved
// for them.
func TestPairing_reportCarriesTheFiveGroups(t *testing.T) {
	rep := runPairing(t, []byte(pairingExisting), &fakeModels{}).Report
	encoded, err := views.MarshalLiveImportPairing(rep)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pairing", "pairs_file", "estate", "index", "paired", "ambiguous", "unmatched", "unclaimed", "not_listed", "kept", "uncovered_providers", "counts"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("the report has no %q:\n%s", key, encoded)
		}
	}
	for _, group := range []string{"paired", "ambiguous", "unmatched", "unclaimed", "not_listed"} {
		var entries []json.RawMessage
		if err := json.Unmarshal(doc[group], &entries); err != nil || len(entries) == 0 {
			t.Errorf("%s is empty or not a list: %s", group, doc[group])
		}
	}
	if rep.Pairing != "v1" || rep.Index.Account != pairAccount || rep.Estate != testEstate {
		t.Errorf("header = %s, %s, %s", rep.Pairing, rep.Index.Account, rep.Estate)
	}

	fixture, err := os.ReadFile(filepath.Join("testdata", "pairing", "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(fixture))
	dec.DisallowUnknownFields()
	var saved views.LiveImportPairingReport
	if err := dec.Decode(&saved); err != nil {
		t.Fatalf("testdata/pairing/report.json does not decode as the report: %s", err)
	}
	if saved.Pairing != "v1" || len(saved.Paired) == 0 || len(saved.Ambiguous) == 0 || len(saved.Unmatched) == 0 || len(saved.Unclaimed) == 0 || len(saved.NotListed) == 0 || len(saved.Kept) == 0 {
		t.Errorf("the saved report does not show every group: %+v", saved.Counts)
	}
}

func reportText(t *testing.T, rep views.LiveImportPairingReport) string {
	t.Helper()
	b, _ := views.MarshalLiveImportPairing(rep)
	return string(b)
}

// A hand line settles its address: a re-run lists it under kept and never
// again as unmatched, so a reader counting what is still open sees it done.
func TestPairing_aHandLineTakesItsAddressOutOfUnmatched(t *testing.T) {
	first := runPairing(t, nil, &fakeModels{})
	if _, ok := instanceIn(first.Report.Unmatched, "aws_s3_bucket.replica"); !ok {
		t.Fatalf("aws_s3_bucket.replica is not unmatched without a hand line; the test tests nothing: %+v", first.Report.Unmatched)
	}
	existing := []byte(`{"pairs":"v1"}` + "\n" + `{"address":"aws_s3_bucket.replica","id":"acme-replica","from":"hand"}` + "\n")
	rep := runPairing(t, existing, &fakeModels{}).Report
	if e, ok := instanceIn(rep.Unmatched, "aws_s3_bucket.replica"); ok {
		t.Errorf("aws_s3_bucket.replica has a hand line and is still unmatched: %+v", e)
	}
	if _, ok := instanceIn(rep.Ambiguous, "aws_s3_bucket.replica"); ok {
		t.Errorf("aws_s3_bucket.replica has a hand line and is listed as ambiguous")
	}
	found := false
	for _, k := range rep.Kept {
		found = found || k.Address == "aws_s3_bucket.replica"
	}
	if !found {
		t.Errorf("the hand line is not under kept: %+v", rep.Kept)
	}
	if rep.Counts.Unmatched != len(first.Report.Unmatched)-1 {
		t.Errorf("unmatched count = %d, want one fewer than %d", rep.Counts.Unmatched, len(first.Report.Unmatched))
	}
}

// A generated value is not listed whatever its provider block says: a
// random provider with no region is not an uncovered provider, and the value
// is never unmatched, so nothing asks for a pair it cannot have.
func TestPairing_aGeneratedValueIsNotListedEvenWithoutARegion(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "random_password" "signing" {
  length = 32
}
`})
	v, _, key, name := pairingVersion(t)
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexScope: key, IndexName: name,
		RootAccount: pairAccount,
		Providers:   func(a addrs.AbsProviderConfig) PairingProvider { return PairingProvider{Addr: a, Name: "random"} },
		PairsPath:   "pairs.jsonl",
	})
	if diags.HasErrors() || res == nil {
		t.Fatalf("pairing failed: %v", diags.Err())
	}
	rep := res.Report
	if _, ok := instanceIn(rep.Unmatched, "random_password.signing"); ok {
		t.Errorf("a generated value is unmatched: %+v", rep.Unmatched)
	}
	found := false
	for _, n := range rep.NotListed {
		for _, a := range n.Addresses {
			found = found || (a == "random_password.signing" && strings.Contains(n.Reason, "lived in the lost state") && !strings.Contains(n.Reason, "Pair it"))
		}
	}
	if !found {
		t.Errorf("random_password.signing is not under not_listed with its reason: %+v", rep.NotListed)
	}
	if len(rep.Uncovered) != 0 {
		t.Errorf("the random provider is reported as an uncovered provider: %+v", rep.Uncovered)
	}
}

// A root that mixes providers: only the listing's provider pairs. Every
// other provider's resources go under outside_listing, named by provider,
// and none of them is unmatched or not listed, even when every provider
// configuration answers with the listing's region and account (as an
// environment region would make it).
func TestPairing_aProviderOutsideTheListingIsItsOwnGroup(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "pairing", "mixed.tf.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadIDsConfig(t, map[string]string{"main.tf": string(src)})
	v, _, key, name := pairingVersion(t)
	asked := map[string]bool{}
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexScope: key, IndexName: name,
		RootAccount: pairAccount,
		Providers: func(a addrs.AbsProviderConfig) PairingProvider {
			asked[a.Provider.Type] = true
			return PairingProvider{Addr: a, Name: a.Provider.Type, Region: "us-east-1", Account: pairAccount}
		},
		PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() || res == nil {
		t.Fatalf("pairing failed: %v", diags.Err())
	}
	rep := res.Report
	got := map[string]views.LiveImportPairingOutside{}
	for _, o := range rep.OutsideListing {
		got[o.Address] = o
	}
	for addr, prov := range map[string]string{"kubernetes_namespace.app": "kubernetes", "helm_release.web": "helm", "github_repository.infra": "github"} {
		o, ok := got[addr]
		if !ok || o.Provider != prov || o.Reason != "provider "+prov+" is outside this listing" {
			t.Errorf("%s = %+v, want outside the listing with provider %s", addr, o, prov)
		}
		if _, ok := instanceIn(rep.Unmatched, addr); ok {
			t.Errorf("%s is also unmatched", addr)
		}
		if asked[prov] {
			t.Errorf("provider %s was asked for a region and an account", prov)
		}
	}
	if rep.Counts.OutsideListing != 3 || len(rep.OutsideListing) != 3 {
		t.Errorf("counts.outside_listing = %d, outside_listing = %+v", rep.Counts.OutsideListing, rep.OutsideListing)
	}
	for _, n := range rep.NotListed {
		for _, a := range n.Addresses {
			if _, ok := got[a]; ok {
				t.Errorf("%s is also not listed", a)
			}
		}
	}
	if len(rep.Uncovered) != 0 {
		t.Errorf("a provider outside the listing is reported as uncovered: %+v", rep.Uncovered)
	}
	if lg, ok := pairedOf(rep)["aws_cloudwatch_log_group.app"]; !ok || lg.ID != "/app" {
		t.Errorf("the log group = %+v, want paired on its rendered id", lg)
	}
}

// The -ids bar, failing only on creates of providers outside the listing,
// says so and names the two ways forward.
func TestPlanSummary_barNamesTheWaysForwardForProvidersOutsideTheListing(t *testing.T) {
	s := PlanSummary{Ran: true, Creates: []string{"github_repository.infra", "kubernetes_namespace.app"}, OutsideCreates: []string{"github_repository.infra", "kubernetes_namespace.app"}}
	if !s.OutsideOnly() {
		t.Fatal("OutsideOnly = false")
	}
	holds, why := s.barFor("with every import block in place")
	want := "with every import block in place, the root's plan has 2 to create (github_repository.infra, kubernetes_namespace.app). Each is a resource of a provider, which the listing does not hold, so no pair names it. Match each one by hand, or set it aside until after the import. Then run again."
	if holds || why != want {
		t.Errorf("barFor = %v, %q\nwant %q", holds, why, want)
	}
	s.Creates = append(s.Creates, "aws_s3_bucket.b")
	if s.OutsideOnly() {
		t.Error("OutsideOnly with a create of the listed provider")
	}
	if _, why := s.barFor("p"); strings.Contains(why, "does not hold") {
		t.Errorf("a mixed bar speaks only of outside providers: %q", why)
	}
}

// The plan's creates are sorted by provider: those outside the listing,
// less generated values, are OutsideCreates.
func TestSummarizePlan_findsTheCreatesOutsideTheListing(t *testing.T) {
	change := func(typ, name, provider string) *plans.ResourceInstanceChangeSrc {
		addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: typ, Name: name}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
		return &plans.ResourceInstanceChangeSrc{
			Addr: addr, PrevRunAddr: addr,
			ProviderAddr: addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider(provider)},
			ChangeSrc:    plans.ChangeSrc{Action: plans.Create},
		}
	}
	p := &plans.Plan{Changes: &plans.Changes{Resources: []*plans.ResourceInstanceChangeSrc{
		change("aws_s3_bucket", "b", "aws"),
		change("kubernetes_namespace", "app", "kubernetes"),
		change("random_id", "suffix", "random"),
	}}}
	s := summarizePlan(p, listedProviders{})
	if len(s.OutsideCreates) != 1 || s.OutsideCreates[0] != "kubernetes_namespace.app" || s.OutsideOnly() {
		t.Errorf("OutsideCreates = %v, OutsideOnly = %v", s.OutsideCreates, s.OutsideOnly())
	}
}

// A log line is a claim about some deployment of some folder. Where the
// listing pairs its address with another object, on this root's
// configuration, the log line loses: it is not written, the listing pair is,
// and the line is reported under overruled. A hand line in the same place
// is kept (TestPairing_rerunKeepsLogAndHandLines).
func TestPairing_aLogLineTheListingContradictsLoses(t *testing.T) {
	existing := []byte(`{"pairs":"v1"}
{"address":"aws_vpc.main","id":"vpc-0main","from":"log:ci.log:12"}
{"address":"aws_iam_role.app","id":"app-role","from":"log:ci.log:30"}
`)
	res := runPairing(t, existing, &fakeModels{})
	rep, file := res.Report, string(res.File)
	if strings.Contains(file, `"app-role"`) {
		t.Errorf("the overruled log line was written:\n%s", file)
	}
	if p, ok := pairedOf(rep)["aws_iam_role.app"]; !ok || p.ID != "app" {
		t.Errorf("aws_iam_role.app paired as %+v, want the listing's id app", p)
	}
	if len(rep.Overruled) != 1 || rep.Overruled[0].Address != "aws_iam_role.app" || rep.Overruled[0].ID != "app-role" || !strings.Contains(rep.Overruled[0].Conflict, `"app"`) || rep.Counts.Overruled != 1 {
		t.Errorf("overruled = %+v (count %d), want the log line for aws_iam_role.app", rep.Overruled, rep.Counts.Overruled)
	}
	for _, k := range rep.Kept {
		if k.Address == "aws_iam_role.app" {
			t.Errorf("the overruled line is also under kept: %+v", k)
		}
	}
	if !strings.Contains(file, `{"address":"aws_vpc.main","id":"vpc-0main","from":"log:ci.log:12"}`+"\n") {
		t.Errorf("the log line the listing agrees with was not kept:\n%s", file)
	}
	if _, err := ParsePairs("pairs.jsonl", strings.NewReader(file)); err != nil {
		t.Errorf("the file does not parse: %s\n%s", err, file)
	}
}

// A log never leaves a pair worse than no log. A log line for a type whose
// logged id is not proven to be its import id is refused by -ids for coming
// from a log, even when it is the right id. Where the listing and the
// configuration pair the address, the listing pair is written in its place
// and the line is reported under overruled. With no listing pair, the line
// is kept as before.
func TestPairing_aLogLineWithAnUnprovenIDLosesToTheConfigurationPair(t *testing.T) {
	if _, ok := pkgidentity.IDNotProvenWholeTypes["aws_cloudwatch_log_stream"]; !ok {
		t.Fatal("aws_cloudwatch_log_stream is no longer an unproven type; pick another, or the test tests nothing")
	}
	files := map[string]string{"main.tf": `
provider "aws" {
  region = "us-east-1"
}

resource "aws_cloudwatch_log_stream" "s" {
  log_group_name = "/app"
  name           = "s1"
}
`}
	run := func(cfgFiles map[string]string, existing string) *PairingResult {
		t.Helper()
		cfg := loadIDsConfig(t, cfgFiles)
		v, _, key, name := pairingVersion(t)
		res, diags := PairDeclared(context.Background(), PairingRequest{
			Config: cfg, Estate: testEstate, Index: v, IndexScope: key, IndexName: name,
			RootAccount: pairAccount, Providers: pairingProviders, Models: (&fakeModels{}).source(),
			PairsPath: "pairs.jsonl", Existing: []byte(existing),
		})
		if diags.HasErrors() {
			t.Fatalf("PairDeclared: %s", diags.Err())
		}
		return res
	}
	logLine := `{"address":"aws_cloudwatch_log_stream.s","id":"/app:s1","from":"log:ci.log:7"}`

	res := run(files, `{"pairs":"v1"}`+"\n"+logLine+"\n")
	file := string(res.File)
	if strings.Contains(file, `"from":"log:ci.log:7"`) {
		t.Errorf("the log line was kept in place of the configuration pair:\n%s", file)
	}
	if p, ok := pairedOf(res.Report)["aws_cloudwatch_log_stream.s"]; !ok || p.ID != "/app:s1" {
		t.Errorf("the log stream is not paired on its rendered id: %+v\n%s", p, file)
	}
	if len(res.Report.Overruled) != 1 || !strings.Contains(res.Report.Overruled[0].Conflict, "nothing proves") {
		t.Errorf("overruled = %+v, want the log line with the reason", res.Report.Overruled)
	}

	// No configuration pair (the name reads a data source no one read):
	// the line stays.
	files["main.tf"] = strings.Replace(files["main.tf"], `name           = "s1"`, `name           = data.aws_caller_identity.c.user_id`, 1) + `
data "aws_caller_identity" "c" {}
`
	res = run(files, `{"pairs":"v1"}`+"\n"+logLine+"\n")
	if !strings.Contains(string(res.File), logLine+"\n") || len(res.Report.Overruled) != 0 {
		t.Errorf("with no configuration pair the log line was not kept:\n%s\noverruled %+v", res.File, res.Report.Overruled)
	}
}

// A generated value's logged id in the pairs file a -pair-out run starts
// from is not kept: it is reported under overruled, and the address is
// settled as with no log (not listed, a value terraform generated).
func TestPairing_aLoggedGeneratedValueIsNotKept(t *testing.T) {
	existing := `{"pairs":"v1"}` + "\n" + `{"address":"random_id.suffix","id":"none","from":"log:ci.log:4"}` + "\n"
	res := runPairing(t, []byte(existing), &fakeModels{})
	if strings.Contains(string(res.File), `"random_id.suffix"`) {
		t.Errorf("the logged generated value was kept:\n%s", res.File)
	}
	if len(res.Report.Overruled) != 1 || res.Report.Overruled[0].Address != "random_id.suffix" || !strings.Contains(res.Report.Overruled[0].Conflict, "value terraform generated") {
		t.Errorf("overruled = %+v", res.Report.Overruled)
	}
	found := false
	for _, n := range res.Report.NotListed {
		for _, a := range n.Addresses {
			found = found || a == "random_id.suffix"
		}
	}
	if !found {
		t.Errorf("random_id.suffix is not settled as with no log: not_listed %+v", res.Report.NotListed)
	}
}

// A create of the listing's own provider is no create outside it: with an
// Azure listing pair in the file, an azurerm create breaks the bar as an
// object no pair names yet, and a kubernetes one is named as a provider the
// azure listing does not hold.
func TestSummarizePlan_theListingsOwnProviderIsNotOutside(t *testing.T) {
	change := func(typ, name, provider string) *plans.ResourceInstanceChangeSrc {
		addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: typ, Name: name}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
		return &plans.ResourceInstanceChangeSrc{
			Addr: addr, PrevRunAddr: addr,
			ProviderAddr: addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider(provider)},
			ChangeSrc:    plans.ChangeSrc{Action: plans.Create},
		}
	}
	listed := listedProvidersOf(&PairsFile{Pairs: []Pair{{Address: "azurerm_resource_group.rg", ID: "/subscriptions/s/resourceGroups/rg", From: "index:azure/s/eastus/microsoft.resources%2Fsubscriptions%2Fresourcegroups/rg"}}})
	s := summarizePlan(&plans.Plan{Changes: &plans.Changes{Resources: []*plans.ResourceInstanceChangeSrc{
		change("azurerm_servicebus_queue", "jobs", "azurerm"),
	}}}, listed)
	if len(s.OutsideCreates) != 0 || s.OutsideOnly() {
		t.Errorf("an azurerm create is outside the azure listing: %v", s.OutsideCreates)
	}
	if _, why := s.barFor("p"); strings.Contains(why, "does not hold") {
		t.Errorf("bar reason: %q", why)
	}
	s = summarizePlan(&plans.Plan{Changes: &plans.Changes{Resources: []*plans.ResourceInstanceChangeSrc{
		change("kubernetes_namespace", "app", "kubernetes"),
	}}}, listed)
	if _, why := s.barFor("p"); !strings.Contains(why, "provider kubernetes, which the azure listing does not hold") {
		t.Errorf("bar reason: %q", why)
	}
}

// unpaired is one list of every declared address with no pair, whatever
// group says why: each address of ambiguous, needs_confirmation,
// unmatched, not_listed and outside_listing is in it once, with its group,
// and a hand line takes its address out.
func TestPairing_unpairedListsEveryAddressWithNoPair(t *testing.T) {
	rep := runPairing(t, nil, &fakeModels{}).Report
	want := map[string]string{}
	for _, e := range rep.Ambiguous {
		want[e.Address] = "ambiguous"
	}
	for _, e := range rep.NeedsConfirmation {
		want[e.Address] = "needs_confirmation"
	}
	for _, e := range rep.Unmatched {
		want[e.Address] = "unmatched"
	}
	for _, g := range rep.NotListed {
		for _, a := range g.Addresses {
			want[a] = "not_listed"
		}
	}
	for _, e := range rep.OutsideListing {
		want[e.Address] = "outside_listing"
	}
	for _, e := range rep.Undecided {
		want[e.Address] = "undetermined"
	}
	if len(want) == 0 || len(rep.NotListed) == 0 {
		t.Fatalf("the fixture leaves too little unpaired to test: %+v", rep.Counts)
	}
	got := map[string]string{}
	for _, u := range rep.Unpaired {
		if _, dup := got[u.Address]; dup {
			t.Errorf("%s is listed twice", u.Address)
		}
		got[u.Address] = u.Status
		if u.Reason == "" {
			t.Errorf("%s has no reason", u.Address)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unpaired = %v\nwant %v", got, want)
	}
	if rep.Counts.Unpaired != len(rep.Unpaired) {
		t.Errorf("count %d, list %d", rep.Counts.Unpaired, len(rep.Unpaired))
	}

	existing := []byte(`{"pairs":"v1"}` + "\n" + `{"address":"aws_s3_bucket.replica","id":"acme-replica","from":"hand"}` + "\n")
	for _, u := range runPairing(t, existing, &fakeModels{}).Report.Unpaired {
		if u.Address == "aws_s3_bucket.replica" {
			t.Errorf("a hand line's address is unpaired: %+v", u)
		}
	}
}

// An object a kept line names is claimed, so it is never also reported
// unclaimed: a hand line settles the ambiguous security group on sg-0aaa,
// and sg-0aaa leaves unclaimed while sg-0bbb stays.
func TestPairing_anObjectAKeptLineNamesIsNotUnclaimed(t *testing.T) {
	existing := []byte(`{"pairs":"v1"}` + "\n" + `{"address":"aws_security_group.web","id":"sg-0aaa","from":"hand"}` + "\n")
	rep := runPairing(t, existing, &fakeModels{}).Report
	got := map[string]bool{}
	for _, u := range rep.Unclaimed {
		got[u.NativeID] = true
	}
	if got["sg-0aaa"] || !got["sg-0bbb"] {
		t.Errorf("unclaimed = %v, want sg-0bbb and not the kept line's sg-0aaa", got)
	}
}

// A pair whose import id is composite claims the listed object whose own
// id is the one its provider's read gave: a route table association
// imported as subnet/table is the listed rtbassoc-* object.
func TestPairing_aCompositeImportIDClaimsTheObjectItsReadNamed(t *testing.T) {
	pg := &pairing{ids: map[string][2]string{}}
	n := &adoption.Node{ID: "aws/a/r/AWS::EC2::SubnetRouteTableAssociation/rtbassoc-1", NativeID: "rtbassoc-1"}
	other := &adoption.Node{ID: "aws/a/r/AWS::EC2::SubnetRouteTableAssociation/rtbassoc-2", NativeID: "rtbassoc-2"}
	pg.ids["aws_route_table_association\x00"+n.ID] = [2]string{"rtbassoc-1", ""}
	pg.ids["aws_route_table_association\x00"+other.ID] = [2]string{"rtbassoc-2", ""}
	claims := []lineClaim{{id: "subnet-1/rtb-1", live: "rtbassoc-1"}}
	if !pg.claimedByLine(n, "aws_route_table_association", "", claims) {
		t.Error("the association its read named is not claimed")
	}
	if pg.claimedByLine(other, "aws_route_table_association", "", claims) {
		t.Error("another association is claimed")
	}
}

// A listed object whose listedFacts.platformMade names why the platform
// made it is left out of every family's candidates and unclaimed objects,
// and the report says how many.
func TestPairing_aPlatformMadeObjectIsLeftOutInAnyFamily(t *testing.T) {
	base := runPairing(t, nil, &fakeModels{}).Report
	found := false
	for _, u := range base.Unclaimed {
		found = found || u.NativeID == "stray-bucket"
	}
	if !found {
		t.Fatal("stray-bucket is not unclaimed without the fact; the test tests nothing")
	}
	rep := runPairingEdited(t, func(n *adoption.Node) {
		if n.NativeID == "stray-bucket" {
			n.ListedFacts = json.RawMessage(`{"platformMade":"a service made it"}`)
		}
	}).Report
	for _, u := range rep.Unclaimed {
		if u.NativeID == "stray-bucket" {
			t.Errorf("a platform-made object is unclaimed: %+v", u)
		}
	}
	note := false
	for _, n := range rep.Notes {
		note = note || strings.Contains(n, "the platform made itself")
	}
	if !note {
		t.Errorf("no note says the platform made one: %v", rep.Notes)
	}
}

// The regional family answers the same: a region whose coverage of a type
// failed leaves that type's blocks cannot tell, never unmatched.
func TestPairing_aTypeTheRegionDidNotObserveIsCannotTell(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": pairingConfig})
	v, _, key, name := pairingVersion(t)
	hit := false
	for i := range v.Coverage {
		if v.Coverage[i].ListedType == "AWS::EC2::VPC" {
			v.Coverage[i].Verdict, v.Coverage[i].Detail = "read-failed", "AccessDenied"
			hit = true
		}
	}
	if !hit {
		t.Fatal("the fixture's coverage has no VPC entry")
	}
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexScope: key, IndexName: name, IndexStore: "/store",
		RootAccount: pairAccount, Providers: pairingProviders, Models: (&fakeModels{}).source(), PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	got := map[string]bool{}
	for _, c := range res.Report.CannotTell {
		got[c.Address] = strings.Contains(c.Reason, "AccessDenied")
	}
	if !got["aws_vpc.a"] || !got["aws_vpc.b"] {
		t.Errorf("cannot_tell = %+v, want both VPCs with the lister's detail", res.Report.CannotTell)
	}
	if len(res.Report.Unobserved) == 0 {
		t.Error("no unobserved kind is reported")
	}
}

// A data source the data reads left unread is named once in the report,
// with its reason, and only there.
func TestPairing_anUnreadDataSourceIsNamedOnce(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": pairingConfig})
	v, _, key, name := pairingVersion(t)
	const addr = "data.terraform_remote_state.network"
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexScope: key, IndexName: name, IndexStore: "/store",
		RootAccount: pairAccount, Providers: pairingProviders, Models: (&fakeModels{}).source(), PairsPath: "pairs.jsonl",
		DataUnread: map[string]string{addr: "reading data.terraform_remote_state.network from its backend failed; the backend said: Unable to find remote state."},
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	doc, err := json.Marshal(res.Report)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(doc), addr); n != 1 {
		t.Errorf("the report names %s %d times, want once: %v", addr, n, res.Report.Notes)
	}
	named := false
	for _, n := range res.Report.Notes {
		named = named || (strings.Contains(n, addr) && strings.Contains(n, "Unable to find remote state"))
	}
	if !named {
		t.Errorf("no note names the unread read with its reason: %v", res.Report.Notes)
	}
}
