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

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
)

// A parent paired by a hand line gives its dependents' ids the attributes
// its id alone does not carry, read through its provider; the hand lines'
// order does not matter. Nothing here touches a network.

const keptParentConfig = `
provider "aws" {
  region = "us-east-1"
}

# Both carry another estate's markers, so only a hand line pairs them.
resource "aws_iam_role" "r" {
  name               = "acme-app"
  assume_role_policy = "{}"
}

resource "aws_iam_policy" "p" {
  name   = "acme-write"
  policy = "{}"
}

resource "aws_iam_role_policy_attachment" "a" {
  role       = aws_iam_role.r.name
  policy_arn = aws_iam_policy.p.arn
}

resource "aws_subnet" "s" {
  vpc_id     = "vpc-1"
  cidr_block = "10.0.1.0/24"
}

resource "aws_route_table" "rt" {
  vpc_id = "vpc-1"
}

resource "aws_route" "internet" {
  route_table_id         = aws_route_table.rt.id
  destination_cidr_block = "0.0.0.0/0"
  gateway_id             = "igw-1"
}

resource "aws_route_table_association" "s" {
  subnet_id      = aws_subnet.s.id
  route_table_id = aws_route_table.rt.id
}
`

const keptPolicyARN = "arn:aws:iam::" + pairAccount + ":policy/acme-write"

func keptParentSchemas() map[string]providers.Schema {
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
		"aws_iam_role":                   attrs("name", "assume_role_policy"),
		"aws_iam_policy":                 attrs("name", "policy"),
		"aws_iam_role_policy_attachment": attrs("role", "policy_arn"),
		"aws_subnet":                     attrs("vpc_id", "cidr_block"),
		"aws_route_table":                attrs("vpc_id"),
		"aws_route":                      attrs("route_table_id", "destination_cidr_block", "gateway_id"),
		"aws_route_table_association":    attrs("subnet_id", "route_table_id"),
	}
}

func keptParentCloud() *roundsCloud {
	return &roundsCloud{objects: map[string]map[string]string{
		"aws_iam_role/acme-app":                                    {"id": "acme-app", "name": "acme-app", "arn": "arn:aws:iam::" + pairAccount + ":role/acme-app"},
		"aws_iam_policy/" + keptPolicyARN:                          {"id": keptPolicyARN, "arn": keptPolicyARN, "name": "acme-write"},
		"aws_iam_role_policy_attachment/acme-app/" + keptPolicyARN: {"id": "acme-app-20260101", "role": "acme-app", "policy_arn": keptPolicyARN},
		"aws_subnet/subnet-1":                                      {"id": "subnet-1"},
		"aws_route_table/rtb-1":                                    {"id": "rtb-1"},
		"aws_route/rtb-1_0.0.0.0/0":                                {"id": "r-rtb-1"},
		"aws_route_table_association/subnet-1/rtb-1":               {"id": "rtbassoc-1"},
	}}
}

func runKeptParent(t *testing.T, cloud *roundsCloud, lines ...string) *PairingResult {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": keptParentConfig})
	schemas := keptParentSchemas()
	p := cloud.provider()
	p.GetProviderSchemaResponse.ResourceTypes = schemas
	read := p.ReadResourceFn
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		resp := read(r)
		if (r.TypeName == "aws_iam_role" || r.TypeName == "aws_iam_policy") && !resp.NewState.IsNull() {
			vals := resp.NewState.AsValueMap()
			vals["tags"] = cty.MapVal(map[string]cty.Value{"tofu-estate": cty.StringVal("other")})
			resp.NewState = cty.ObjectVal(vals)
		}
		return resp
	}
	var calls []string
	existing := `{"pairs":"v1"}` + "\n" + strings.Join(lines, "\n") + "\n"
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: roundsVersion(t), IndexScope: "s", IndexName: "v.json",
		RootAccount: pairAccount, Providers: pairingProviders, Models: roundsModels(&calls),
		Schemas: schemas, Live: &fakeProviders{provider: p}, PairsPath: "pairs.jsonl",
		Existing: []byte(existing),
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

// Dependents' lines come first in no order, and the parents' hand lines
// last: each dependent still pairs on the id its parents give it.
func TestPairingKeptParent_handParentsRenderDependents(t *testing.T) {
	res := runKeptParent(t, keptParentCloud(),
		`{"address":"aws_route_table.rt","id":"rtb-1","from":"hand"}`,
		`{"address":"aws_subnet.s","id":"subnet-1","from":"hand"}`,
		`{"address":"aws_iam_policy.p","id":"`+keptPolicyARN+`","from":"hand"}`,
		`{"address":"aws_iam_role.r","id":"acme-app","from":"hand"}`,
	)
	paired := pairedOf(res.Report)
	for address, want := range map[string]string{
		"aws_iam_role_policy_attachment.a": "acme-app/" + keptPolicyARN,
		"aws_route.internet":               "rtb-1_0.0.0.0/0",
		"aws_route_table_association.s":    "subnet-1/rtb-1",
	} {
		got, ok := paired[address]
		if !ok {
			t.Errorf("%s is not paired; report:\n%s", address, reportText(t, res.Report))
			continue
		}
		if got.ID != want {
			t.Errorf("%s paired with %q, want %q", address, got.ID, want)
		}
		if !strings.Contains(string(res.File), `{"address":"`+address+`","id":"`+want+`","from":"config"}`) {
			t.Errorf("the pairs file has no config line for %s:\n%s", address, res.File)
		}
	}
}

// A hand-paired parent its provider finds no object for leaves the
// dependent unmatched, with the attribute that could not be read.
func TestPairingKeptParent_unreadableParentLeavesDependentUnmatched(t *testing.T) {
	cloud := keptParentCloud()
	delete(cloud.objects, "aws_iam_policy/"+keptPolicyARN)
	res := runKeptParent(t, cloud,
		`{"address":"aws_iam_policy.p","id":"`+keptPolicyARN+`","from":"hand"}`,
		`{"address":"aws_iam_role.r","id":"acme-app","from":"hand"}`,
	)
	if _, ok := pairedOf(res.Report)["aws_iam_role_policy_attachment.a"]; ok {
		t.Fatalf("the attachment is paired, and its policy could not be read")
	}
	e, ok := instanceIn(res.Report.Unmatched, "aws_iam_role_policy_attachment.a")
	if !ok {
		t.Fatalf("the attachment is not unmatched; report:\n%s", reportText(t, res.Report))
	}
	for _, want := range []string{"aws_iam_policy.p.arn", "found no object"} {
		if !strings.Contains(e.Reason, want) {
			t.Errorf("reason %q does not name %q", e.Reason, want)
		}
	}
}
