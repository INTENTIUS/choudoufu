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
)

// GitHub issue #2445, the cold-start walk: -ids resolves identity the way
// pairing does ([rootResolver]), so a pair pairing wrote is not refused for
// a reason pairing had resolved: a name built from the caller's account, and
// a for_each over another block's instances.
const idsResolverConfig = `
data "aws_caller_identity" "me" {}

resource "aws_s3_bucket" "data" {
  bucket = "acme-data-${data.aws_caller_identity.me.account_id}"
}

resource "aws_s3_bucket" "site" {
  for_each = toset(["eu", "us"])
  bucket   = "acme-site-${each.key}"
}

resource "aws_iam_role_policy_attachment" "site" {
  for_each   = aws_s3_bucket.site
  role       = "site-${each.key}"
  policy_arn = "arn:aws:iam::aws:policy/ReadOnlyAccess"
}
`

func TestIDs_resolvesAsPairingDoes(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": idsResolverConfig})
	data := "acme-data-" + pairAccount
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket(data, nil))
	cloud.put("aws_s3_bucket", liveBucket("acme-site-eu", nil))
	cloud.put("aws_s3_bucket", liveBucket("acme-site-us", nil))
	attachment := func(role string) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{
			"id":         cty.StringVal(role + "/arn:aws:iam::aws:policy/ReadOnlyAccess"),
			"role":       cty.StringVal(role),
			"policy_arn": cty.StringVal("arn:aws:iam::aws:policy/ReadOnlyAccess"),
		})
	}
	cloud.put("aws_iam_role_policy_attachment", attachment("site-eu"))
	cloud.put("aws_iam_role_policy_attachment", attachment("site-us"))

	lines := []string{
		`{"address":"aws_s3_bucket.data","id":"` + data + `","from":"config"}`,
		`{"address":"aws_s3_bucket.site[\"eu\"]","id":"acme-site-eu","from":"hand"}`,
		`{"address":"aws_s3_bucket.site[\"us\"]","id":"acme-site-us","from":"hand"}`,
		`{"address":"aws_iam_role_policy_attachment.site[\"eu\"]","id":"site-eu/arn:aws:iam::aws:policy/ReadOnlyAccess","from":"config"}`,
		`{"address":"aws_iam_role_policy_attachment.site[\"us\"]","id":"site-us/arn:aws:iam::aws:policy/ReadOnlyAccess","from":"config"}`,
	}
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+strings.Join(lines, "\n")+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	ratify := func(dataResults map[string]cty.Value) *PairsRatification {
		t.Helper()
		rat, diags := RatifyPairs(context.Background(), PairsRequest{
			Request:     Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
			Pairs:       pf,
			DataResults: dataResults,
			Account:     pairAccount,
			Region:      "us-east-1",
		})
		if diags.HasErrors() {
			t.Fatalf("RatifyPairs: %s", diags.Err())
		}
		return rat
	}

	rat := ratify(map[string]cty.Value{
		"data.aws_caller_identity.me": cty.ObjectVal(map[string]cty.Value{"account_id": cty.StringVal(pairAccount)}),
	})
	for _, r := range rat.Results {
		if r.Status == StatusRefused || r.Status == StatusMissing {
			t.Errorf("%s: %s (%s), want it to pass its per-entry check", r.Pair.Addr, r.Status, r.Reason)
		}
	}
	if got := resultFor(t, rat, "aws_s3_bucket.data").Identity; !strings.Contains(got, `"`+data+`" matches`) {
		t.Errorf("the account-named bucket's identity = %q, want its rendered name compared", got)
	}
	if got := resultFor(t, rat, `aws_iam_role_policy_attachment.site["eu"]`).Identity; !strings.Contains(got, "matches") {
		t.Errorf("the attachment's identity = %q, want its rendered id compared", got)
	}

	// The caller's account unread: the bucket built from it does not
	// render, and says so; the for_each over the buckets still expands.
	rat = ratify(nil)
	if r := resultFor(t, rat, "aws_s3_bucket.data"); r.Status != StatusRefused {
		t.Errorf("with the account unread, the account-named bucket = %s (%s), want refused", r.Status, r.Reason)
	}
	if r := resultFor(t, rat, `aws_iam_role_policy_attachment.site["us"]`); r.Status == StatusRefused {
		t.Errorf("with the account unread, the attachment over the buckets is refused: %s", r.Reason)
	}
}

// A managed policy's pair is compared with the ARN composed from its name
// and the account, as pairing renders it: the right ARN passes, another
// policy's is refused.
func TestIDs_composedARNIsCompared(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "aws_iam_policy" "team" {
  name = "acme-team"
}

resource "aws_iam_policy" "other" {
  name = "acme-other"
}
`})
	arn := func(name string) string { return "arn:aws:iam::" + pairAccount + ":policy/" + name }
	policy := func(name string) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{
			"id": cty.StringVal(arn(name)), "arn": cty.StringVal(arn(name)), "name": cty.StringVal(name),
			"path": cty.StringVal("/"), "tags": cty.NullVal(cty.Map(cty.String)),
		})
	}
	cloud := &idsCloud{}
	cloud.put("aws_iam_policy", policy("acme-team"))
	cloud.put("aws_iam_policy", policy("acme-other"))
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+
		`{"address":"aws_iam_policy.team","id":"`+arn("acme-team")+`"}`+"\n"+
		`{"address":"aws_iam_policy.other","id":"`+arn("acme-team")+`-x"}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	cloud.put("aws_iam_policy", cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal(arn("acme-team") + "-x"), "arn": cty.StringVal(arn("acme-team") + "-x"), "name": cty.StringVal("acme-team-x"),
		"path": cty.StringVal("/"), "tags": cty.NullVal(cty.Map(cty.String)),
	}))
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf,
		Account: pairAccount,
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	if r := resultFor(t, rat, "aws_iam_policy.team"); r.Status == StatusRefused || !strings.Contains(r.Identity, "ARN composed from its configuration and the account, \""+arn("acme-team")+"\" matches") {
		t.Errorf("team: %s %q (%s), want its composed ARN compared and matching", r.Status, r.Identity, r.Reason)
	}
	wantRefused(t, rat, "aws_iam_policy.other", "the ARN composed from its configuration and the account,", "does not name the object")
}
