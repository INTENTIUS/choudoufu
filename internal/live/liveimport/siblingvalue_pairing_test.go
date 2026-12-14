// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
	"github.com/zclconf/go-cty/cty"
)

// Pairing with an identity argument that reads another resource of the
// folder: a subnet's cidr_block from the VPC's configuration, or from the
// VPC's read once its pair is certain, and never from a VPC matched by its
// tags alone and not yet confirmed.

const siblingPairingConfig = `
provider "aws" {
  region = "us-east-1"
}

resource "aws_vpc" "main" {
  VPC_ARGUMENT
  tags = {
    Name = "main"
  }
}

resource "aws_subnet" "public" {
  count             = 2
  vpc_id            = aws_vpc.main.id
  cidr_block        = cidrsubnet(aws_vpc.main.cidr_block, 8, count.index)
  availability_zone = "us-east-1a"
}
`

// siblingPairingListing is one VPC and three subnets in one zone: two of
// the VPC's, and one whose CIDR is outside it. Only the CIDR tells them
// apart.
func siblingPairingListing(t *testing.T) (*adoption.IndexVersion, ModelSource) {
	t.Helper()
	east := "us-east-1"
	models := map[string]map[string]any{
		"vpc-0000000000000000a":    {"VpcId": "vpc-0000000000000000a", "CidrBlock": "10.0.0.0/16", "Tags": []any{map[string]any{"Key": "Name", "Value": "main"}}},
		"subnet-0000000000000000a": {"SubnetId": "subnet-0000000000000000a", "CidrBlock": "10.0.0.0/24", "AvailabilityZone": "us-east-1a"},
		"subnet-0000000000000000b": {"SubnetId": "subnet-0000000000000000b", "CidrBlock": "10.0.1.0/24", "AvailabilityZone": "us-east-1a"},
		"subnet-0000000000000000c": {"SubnetId": "subnet-0000000000000000c", "CidrBlock": "10.9.0.0/24", "AvailabilityZone": "us-east-1a"},
	}
	var nodes []adoption.Node
	nodes = append(nodes, pairNode(east, "AWS::EC2::VPC", "vpc-0000000000000000a", map[string]any{}, nil))
	for _, s := range []string{"a", "b", "c"} {
		nodes = append(nodes, pairNode(east, "AWS::EC2::Subnet", "subnet-0000000000000000"+s, map[string]any{}, nil))
	}
	var coverage []adoption.CoverageEntry
	for _, ty := range []string{"AWS::EC2::VPC", "AWS::EC2::Subnet"} {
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
	return v, func(_ context.Context, _, _, identifier string) (map[string]any, error) {
		return models[identifier], nil
	}
}

func siblingPairingSchemas() map[string]providers.Schema {
	s := roundsSchemas()
	attrs := map[string]*configschema.Attribute{
		"id":   {Type: cty.String, Computed: true},
		"arn":  {Type: cty.String, Computed: true},
		"tags": {Type: cty.Map(cty.String), Optional: true},
	}
	for _, n := range []string{"vpc_id", "cidr_block", "availability_zone"} {
		attrs[n] = &configschema.Attribute{Type: cty.String, Optional: true}
	}
	s["aws_subnet"] = providers.Schema{Block: &configschema.Block{Attributes: attrs}}
	s["aws_vpc"].Block.Attributes["ipv4_ipam_pool_id"] = &configschema.Attribute{Type: cty.String, Optional: true}
	return s
}

func runSiblingPairing(t *testing.T, vpcArgument, existing string) *PairingResult {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": strings.Replace(siblingPairingConfig, "VPC_ARGUMENT", vpcArgument, 1)})
	cloud := &roundsCloud{objects: map[string]map[string]string{
		"aws_vpc/vpc-0000000000000000a":       {"id": "vpc-0000000000000000a", "cidr_block": "10.0.0.0/16"},
		"aws_subnet/subnet-0000000000000000a": {"id": "subnet-0000000000000000a", "cidr_block": "10.0.0.0/24", "availability_zone": "us-east-1a"},
		"aws_subnet/subnet-0000000000000000b": {"id": "subnet-0000000000000000b", "cidr_block": "10.0.1.0/24", "availability_zone": "us-east-1a"},
		"aws_subnet/subnet-0000000000000000c": {"id": "subnet-0000000000000000c", "cidr_block": "10.9.0.0/24", "availability_zone": "us-east-1a"},
	}}
	schemas := siblingPairingSchemas()
	p := cloud.provider()
	p.GetProviderSchemaResponse.ResourceTypes = schemas
	v, models := siblingPairingListing(t)
	req := PairingRequest{
		Config: cfg, Estate: testEstate, Index: v, IndexScope: "s", IndexName: "v.json",
		RootAccount: pairAccount, Providers: pairingProviders, Models: models,
		Schemas: schemas, Live: &fakeProviders{provider: p}, PairsPath: "pairs.jsonl",
	}
	if existing != "" {
		req.Existing = []byte(existing)
	}
	res, diags := PairDeclared(context.Background(), req)
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

// Shape A in pairing: the subnets' cidr_block is the VPC's literal through
// cidrsubnet(), which tells the three listed subnets apart.
func TestSiblingValues_pairingSubnetCIDRFromTheVPCsConfiguration(t *testing.T) {
	res := runSiblingPairing(t, `cidr_block = "10.0.0.0/16"`, "")
	paired := pairedOf(res.Report)
	for addr, want := range map[string]string{
		"aws_subnet.public[0]": "subnet-0000000000000000a",
		"aws_subnet.public[1]": "subnet-0000000000000000b",
	} {
		got, ok := paired[addr]
		if !ok || got.ID != want {
			t.Errorf("%s = %+v (%v), want paired with %s; report:\n%s", addr, got, ok, want, reportText(t, res.Report))
			continue
		}
		if !strings.Contains(got.On, "cidr_block = 10.0.") || strings.Contains(got.On, "read from paired") {
			t.Errorf("%s paired on %q, want its cidr_block from the VPC's configuration", addr, got.On)
		}
	}
}

// The VPC's block sets no cidr_block, so the subnets' cidr_block is the
// VPC's read. A VPC its tags alone match is asked of the person, and its
// read is never taken: the subnets stay unpaired. With the person's line
// for the VPC in the pairs file, the read is taken, and the subnets say
// they rest on it.
func TestSiblingValues_pairingRestsOnlyOnACertainPair(t *testing.T) {
	const ipam = `ipv4_ipam_pool_id = "ipam-pool-0000000000000000a"`

	res := runSiblingPairing(t, ipam, "")
	asked := false
	for _, c := range res.Report.NeedsConfirmation {
		asked = asked || c.Address == "aws_vpc.main"
	}
	if !asked {
		t.Fatalf("aws_vpc.main is not asked of the person; report:\n%s", reportText(t, res.Report))
	}
	for _, a := range []string{"aws_subnet.public[0]", "aws_subnet.public[1]"} {
		if got, ok := pairedOf(res.Report)[a]; ok {
			t.Errorf("%s paired on %q, resting on a VPC its tags alone match", a, got.On)
		}
	}

	res = runSiblingPairing(t, ipam, `{"pairs":"v1"}
{"address":"aws_vpc.main","id":"vpc-0000000000000000a","from":"hand"}
`)
	paired := pairedOf(res.Report)
	for addr, want := range map[string]string{
		"aws_subnet.public[0]": "subnet-0000000000000000a",
		"aws_subnet.public[1]": "subnet-0000000000000000b",
	} {
		got, ok := paired[addr]
		if !ok || got.ID != want {
			t.Errorf("%s = %+v (%v), want paired with %s; report:\n%s", addr, got, ok, want, reportText(t, res.Report))
			continue
		}
		if !strings.Contains(got.On, "(read from paired aws_vpc.main)") {
			t.Errorf("%s paired on %q, want it to name the VPC's pair", addr, got.On)
		}
	}
}
