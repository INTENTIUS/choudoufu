// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/views"
)

// oldState is a stale state file: a module instance, a count and a for_each
// instance, a data source, a generated value and an attribute that must
// never leave it.
const oldState = `{
  "version": 4,
  "serial": 9,
  "lineage": "x",
  "resources": [
    {"mode": "managed", "type": "aws_vpc", "name": "main", "provider": "provider[\"registry.opentofu.org/hashicorp/aws\"]",
     "instances": [{"attributes": {"id": "vpc-0main", "cidr_block": "10.0.0.0/16"}}]},
    {"mode": "managed", "type": "aws_s3_bucket", "name": "remote",
     "instances": [{"attributes": {"id": "acme-remote", "bucket": "acme-remote"}}]},
    {"module": "module.net[\"eu\"]", "mode": "managed", "type": "aws_subnet", "name": "a",
     "instances": [{"index_key": 0, "attributes": {"id": "subnet-0a"}}, {"index_key": 1, "attributes": {"id": "subnet-0b"}}]},
    {"mode": "managed", "type": "aws_ssm_parameter", "name": "keyed",
     "instances": [{"index_key": "k", "attributes": {"id": "/acme/k", "value": "s3cr3t-value"}}]},
    {"mode": "data", "type": "aws_caller_identity", "name": "me",
     "instances": [{"attributes": {"id": "123456789012"}}]},
    {"mode": "managed", "type": "random_id", "name": "suffix",
     "instances": [{"attributes": {"id": "abcd", "hex": "69b7"}}]}
  ]
}`

func TestReadPairsFromState_addressAndIDOnly(t *testing.T) {
	r, err := ReadPairsFile("old.tfstate", []byte(oldState))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range r.Pairs {
		got[p.Address] = p.ID
		if p.From != "state:old.tfstate" {
			t.Errorf("%s from %q, want state:old.tfstate", p.Address, p.From)
		}
	}
	want := map[string]string{
		"aws_vpc.main":                     "vpc-0main",
		"aws_s3_bucket.remote":             "acme-remote",
		`module.net["eu"].aws_subnet.a[0]`: "subnet-0a",
		`module.net["eu"].aws_subnet.a[1]`: "subnet-0b",
		`aws_ssm_parameter.keyed["k"]`:     "/acme/k",
		"random_id.suffix":                 "abcd",
	}
	if len(got) != len(want) {
		t.Errorf("pairs = %v, want %v", got, want)
	}
	for a, id := range want {
		if got[a] != id {
			t.Errorf("%s = %q, want %q", a, got[a], id)
		}
	}
	var b strings.Builder
	if err := WritePairs(&b, r.Pairs); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "s3cr3t") || strings.Contains(b.String(), "10.0.0.0") {
		t.Errorf("a value other than the id left the state:\n%s", b.String())
	}
	if _, err := ParsePairs("pairs.jsonl", strings.NewReader(b.String())); err != nil {
		t.Errorf("the lines do not parse as a pairs file: %s", err)
	}
	if _, err := ReadPairsFile("v3.tfstate", []byte(`{"version": 3, "resources": []}`)); err == nil {
		t.Errorf("a version 3 state was read")
	}
}

// stateLines is a pairs file of old-state lines.
func stateLines(name string, pairs map[string]string) []byte {
	b := "{\"pairs\":\"v1\"}\n"
	for a, id := range pairs {
		b += `{"address":"` + strings.ReplaceAll(a, `"`, `\"`) + `","id":"` + id + `","from":"state:` + name + `"}` + "\n"
	}
	return []byte(b)
}

func overruledFor(rep views.LiveImportPairingReport, addr string) (views.LiveImportPairingKept, bool) {
	for _, o := range rep.Overruled {
		if o.Address == addr {
			return o, true
		}
	}
	return views.LiveImportPairingKept{}, false
}

// An old state's id pairs only once the provider's read finds the object;
// one the cloud no longer has is dropped with the read's reason; and one
// that names an object this folder's configuration gives another address
// yields.
func TestPairing_anOldStateIsEvidenceTheReadConfirms(t *testing.T) {
	const withCIDR = "  cidr_block = \"10.0.0.0/16\"\n  tags = {\n    Name = \"main\""
	tagsOnly := strings.Replace(roundsConfig, withCIDR, "  tags = {\n    Name = \"main\"", 1)
	cloud := roundsCloudObjects()
	cloud.objects["aws_s3_bucket/acme-remote"] = map[string]string{"id": "acme-remote", "bucket": "acme-remote"}

	res := runRoundsIn(t, cloud, tagsOnly, stateLines("old.tfstate", map[string]string{
		"aws_vpc.main":         "vpc-0main",
		"aws_s3_bucket.remote": "acme-remote",
		// Its id renders from configuration as acme-gone, and the read of
		// that finds nothing; the old state names another bucket the
		// configuration gives logs["b"].
		"aws_s3_bucket_versioning.gone": "acme-logs-b",
	}))
	rep := res.Report
	paired := pairedOf(rep)
	if v, ok := paired["aws_vpc.main"]; !ok || v.ID != "vpc-0main" || v.Node == "" || !strings.Contains(v.On, "state:old.tfstate") {
		t.Errorf("aws_vpc.main = %+v, want vpc-0main on its listed object, from the old state:\n%s", v, reportText(t, rep))
	}
	if v, ok := paired["aws_s3_bucket.remote"]; !ok || v.ID != "acme-remote" || !strings.Contains(v.On, "state:old.tfstate") {
		t.Errorf("aws_s3_bucket.remote = %+v, want acme-remote, read back:\n%s", v, reportText(t, rep))
	}
	for _, line := range []string{
		`{"address":"aws_vpc.main","id":"vpc-0main","from":"state:old.tfstate"}`,
		`{"address":"aws_s3_bucket.remote","id":"acme-remote","from":"state:old.tfstate"}`,
	} {
		if !strings.Contains(string(res.File), line) {
			t.Errorf("the pairs file has no %s:\n%s", line, res.File)
		}
	}
	if len(rep.NeedsConfirmation) != 0 {
		t.Errorf("the old state's id did not settle the tags-only block: %+v", rep.NeedsConfirmation)
	}
	if _, ok := paired["aws_s3_bucket_versioning.gone"]; ok {
		t.Errorf("aws_s3_bucket_versioning.gone paired")
	}
	if o, ok := overruledFor(rep, "aws_s3_bucket_versioning.gone"); !ok || o.From != "state:old.tfstate" {
		t.Errorf("overruled = %+v, want the old state's line for the versioning", rep.Overruled)
	}
	if v, ok := paired[`aws_s3_bucket.logs["b"]`]; !ok || v.ID != "acme-logs-b" {
		t.Errorf(`the old state took logs["b"]'s object from its configuration pair: %+v`, v)
	}

	// The same state with the object gone from the cloud.
	delete(cloud.objects, "aws_s3_bucket/acme-remote")
	res = runRoundsIn(t, cloud, tagsOnly, stateLines("old.tfstate", map[string]string{"aws_s3_bucket.remote": "acme-remote"}))
	if _, ok := pairedOf(res.Report)["aws_s3_bucket.remote"]; ok {
		t.Fatalf("an id the cloud no longer has paired")
	}
	if o, ok := overruledFor(res.Report, "aws_s3_bucket.remote"); !ok || !strings.Contains(o.Conflict, "found no object") {
		t.Errorf("overruled = %+v, want the line dropped with the read's reason", res.Report.Overruled)
	}
	if strings.Contains(string(res.File), "acme-remote") {
		t.Errorf("the dropped line was written:\n%s", res.File)
	}
}

// A state of another deployment: the addresses match and no id reads back,
// so it pairs nothing.
func TestPairing_anotherDeploymentsStatePairsNothing(t *testing.T) {
	const withCIDR = "  cidr_block = \"10.0.0.0/16\"\n  tags = {\n    Name = \"main\""
	tagsOnly := strings.Replace(roundsConfig, withCIDR, "  tags = {\n    Name = \"main\"", 1)
	res := runRoundsWith(t, tagsOnly, stateLines("prod.tfstate", map[string]string{
		"aws_vpc.main":         "vpc-0prod",
		"aws_s3_bucket.remote": "prod-remote",
	}))
	if strings.Contains(string(res.File), "state:prod.tfstate") {
		t.Errorf("another deployment's state paired:\n%s", res.File)
	}
	for _, a := range []string{"aws_vpc.main", "aws_s3_bucket.remote"} {
		if _, ok := overruledFor(res.Report, a); !ok {
			t.Errorf("%s's line is not reported as not written: %+v", a, res.Report.Overruled)
		}
	}
}
