// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package foreign

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/discovery"
)

// GitHub issue #2444: an internet gateway matched by the VPC it is attached
// to, once that VPC is bound in the same run, and a route table matched
// through its declared association with a bound subnet, read through the
// provider's route table data source (a fake reader here).

const relationConfig = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_internet_gateway" "gw" {
  vpc_id = aws_vpc.main.id
}

resource "aws_subnet" "a" {
  vpc_id            = aws_vpc.main.id
  cidr_block        = "10.0.1.0/24"
  availability_zone = "us-east-1a"
}

resource "aws_route_table" "rt" {
  vpc_id = aws_vpc.main.id
}

resource "aws_route_table_association" "a" {
  subnet_id      = aws_subnet.a.id
  route_table_id = aws_route_table.rt.id
}
`

// relationTwoTables associates one subnet with two declared route tables.
const relationTwoTables = relationConfig + `
resource "aws_route_table" "rt2" {
  vpc_id = aws_vpc.main.id
}

resource "aws_route_table_association" "b" {
  subnet_id      = aws_subnet.a.id
  route_table_id = aws_route_table.rt2.id
}
`

// relationTwoGateways declares two gateways on one VPC.
const relationTwoGateways = relationConfig + `
resource "aws_internet_gateway" "gw2" {
  vpc_id = aws_vpc.main.id
}
`

func relationDir(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func classifyRelation(t *testing.T, src string, bound []discovery.Binding, report discovery.Report) *Result {
	t.Helper()
	out, diags := Classify(context.Background(), Request{
		Estate: estateName,
		Config: loadModuleConfig(t, relationDir(t, src)),
		Report: &report,
		Bound:  bound,
	})
	if diags.HasErrors() {
		t.Fatalf("classification failed:\n%s", renderDiags(diags))
	}
	return out
}

func binding(t *testing.T, addr, id string) discovery.Binding {
	return discovery.Binding{Addr: mustAddr(t, addr), ImportID: id, IdentityAttr: "id"}
}

// routeTable is a listed route table, with associations attached when given:
// a shape no listing produces (the managed route table has no associations
// attribute), used only to exercise a joining-type rule this package does
// not ship.
func routeTable(id string, assocs ...cty.Value) discovery.UnclaimedResource {
	attrs := map[string]cty.Value{
		"id":     cty.StringVal(id),
		"vpc_id": cty.StringVal("vpc-1"),
	}
	if len(assocs) > 0 {
		attrs["associations"] = cty.ListVal(assocs)
	}
	return discovery.UnclaimedResource{
		TypeName:     "aws_route_table",
		ImportID:     id,
		IdentityAttr: "id",
		Resource:     cty.ObjectVal(attrs),
	}
}

func association(subnet string, main bool) cty.Value {
	s := cty.NullVal(cty.String)
	if subnet != "" {
		s = cty.StringVal(subnet)
	}
	return cty.ObjectVal(map[string]cty.Value{"subnet_id": s, "main": cty.BoolVal(main)})
}

// TestRelationGatewayByAttachedVPC: a bound VPC and one unmarked gateway
// attached to it give one offer naming the relation.
func TestRelationGatewayByAttachedVPC(t *testing.T) {
	gw := mustAddr(t, "aws_internet_gateway.gw")
	res := classifyRelation(t, relationConfig,
		[]discovery.Binding{binding(t, "aws_vpc.main", "vpc-1")},
		discovery.Report{
			Scans:   []discovery.TypeScan{scan("aws_internet_gateway", 2)},
			Unbound: []addrs.AbsResourceInstance{gw},
			Unclaimed: []discovery.UnclaimedResource{
				live("aws_internet_gateway", "igw-1", "", nil, map[string]string{"vpc_id": "vpc-1"}),
				live("aws_internet_gateway", "igw-other", "", nil, map[string]string{"vpc_id": "vpc-9"}),
			},
		})

	c, ok := res.CandidateFor(gw)
	if !ok {
		t.Fatalf("the gateway attached to the bound VPC was not offered:\n%s", res)
	}
	if c.LiveID != "igw-1" {
		t.Errorf("offered %s, want igw-1", c.LiveID)
	}
	if len(c.Matched) != 1 || c.Matched[0].Attr != "attached to aws_vpc.main" || c.Matched[0].Value != "vpc-1" {
		t.Errorf("the offer does not name the relation: %+v", c.Matched)
	}
	if len(res.Candidates) != 1 {
		t.Errorf("want one offer:\n%s", res)
	}
}

// TestRelationViaJoiningType exercises the joining-type path (Via, ViaSelf,
// a collection LiveAttr and Exclude) with a rule registered for this test
// only: a bound subnet and one unmarked object whose listing names it give
// one offer, an excluded element keeps any offer away, and a listing that
// carries no collection is offered nothing.
func TestRelationViaJoiningType(t *testing.T) {
	shipped, hadShipped := relationTable["aws_route_table"]
	relationTable["aws_route_table"] = relationRule{
		Via:        "aws_route_table_association",
		ViaSelf:    "route_table_id",
		Argument:   "subnet_id",
		ParentType: "aws_subnet",
		LiveAttr:   []string{"associations", "subnet_id"},
		Exclude:    []string{"associations", "main"},
		Relation:   "associated with",
	}
	t.Cleanup(func() {
		if hadShipped {
			relationTable["aws_route_table"] = shipped
		} else {
			delete(relationTable, "aws_route_table")
		}
	})

	rt := mustAddr(t, "aws_route_table.rt")
	bound := []discovery.Binding{binding(t, "aws_vpc.main", "vpc-1"), binding(t, "aws_subnet.a", "subnet-1")}
	run := func(t *testing.T, live ...discovery.UnclaimedResource) *Result {
		return classifyRelation(t, relationConfig, bound, discovery.Report{
			Scans:     []discovery.TypeScan{scan("aws_route_table", len(live))},
			Unbound:   []addrs.AbsResourceInstance{rt},
			Unclaimed: live,
		})
	}

	t.Run("associated with the bound subnet", func(t *testing.T) {
		res := run(t, routeTable("rtb-1", association("subnet-1", false)), routeTable("rtb-2", association("subnet-2", false)))
		c, ok := res.CandidateFor(rt)
		if !ok || c.LiveID != "rtb-1" {
			t.Fatalf("want rtb-1 offered for %s:\n%s", rt, res)
		}
		if len(c.Matched) != 1 || c.Matched[0].Attr != "associated with aws_subnet.a" {
			t.Errorf("the offer does not name the relation: %+v", c.Matched)
		}
	})
	t.Run("an excluded element is never offered", func(t *testing.T) {
		res := run(t, routeTable("rtb-main", association("subnet-1", false), association("", true)))
		if _, ok := res.CandidateFor(rt); ok {
			t.Fatalf("an object with an excluded element was offered:\n%s", res)
		}
	})
	t.Run("a listing with no collection", func(t *testing.T) {
		res := run(t, routeTable("rtb-1"))
		if _, ok := res.CandidateFor(rt); ok {
			t.Fatalf("an object whose listing carries no associations was offered:\n%s", res)
		}
		if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "carries no associations") {
			t.Errorf("the reason does not say the listing carries no associations:\n%s", res)
		}
	})
}

// TestRelationUnboundParentWaits: with the VPC not bound in this run, the
// gateway is offered nothing and the reason says it waits on its parent.
func TestRelationUnboundParentWaits(t *testing.T) {
	gw := mustAddr(t, "aws_internet_gateway.gw")
	res := classifyRelation(t, relationConfig, nil, discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_internet_gateway", 1)},
		Unbound: []addrs.AbsResourceInstance{gw},
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_internet_gateway", "igw-1", "", nil, map[string]string{"vpc_id": "vpc-1"}),
		},
	})
	if len(res.Candidates) != 0 {
		t.Fatalf("a gateway was offered before its VPC was bound:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "waits on parent aws_vpc.main") {
		t.Errorf("the reason does not say it waits on its parent:\n%s", res)
	}
}

// TestRelationTwoGatewaysOnOneVPC: two gateways declared on one VPC give no
// offer for either: a live gateway attached to it matches both equally.
func TestRelationTwoGatewaysOnOneVPC(t *testing.T) {
	res := classifyRelation(t, relationTwoGateways,
		[]discovery.Binding{binding(t, "aws_vpc.main", "vpc-1")},
		discovery.Report{
			Scans:   []discovery.TypeScan{scan("aws_internet_gateway", 1)},
			Unbound: []addrs.AbsResourceInstance{mustAddr(t, "aws_internet_gateway.gw"), mustAddr(t, "aws_internet_gateway.gw2")},
			Unclaimed: []discovery.UnclaimedResource{
				live("aws_internet_gateway", "igw-1", "", nil, map[string]string{"vpc_id": "vpc-1"}),
			},
		})
	if len(res.Candidates) != 0 {
		t.Fatalf("one of two gateways declared on one VPC was offered:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "equally well") {
		t.Errorf("want igw-1 foreign, matching both equally well:\n%s", res)
	}
}

// fakeRouteReads is a relation reader that answers from a table keyed by the
// argument's value and records every read.
type fakeRouteReads struct {
	answers map[string]cty.Value
	errs    map[string]error
	calls   []string
}

func (f *fakeRouteReads) read(_ context.Context, dataSource, argument, value string) (cty.Value, error) {
	f.calls = append(f.calls, dataSource+" "+argument+"="+value)
	if err, ok := f.errs[value]; ok {
		return cty.NilVal, err
	}
	if v, ok := f.answers[value]; ok {
		return v, nil
	}
	return cty.NilVal, errors.New("no matching route table found")
}

// readTable is what the route table data source returns: the table's id and
// its associations.
func readTable(id string, assocs ...cty.Value) cty.Value {
	list := cty.ListValEmpty(association("", false).Type())
	if len(assocs) > 0 {
		list = cty.ListVal(assocs)
	}
	return cty.ObjectVal(map[string]cty.Value{
		"id":             cty.StringVal(id),
		"route_table_id": cty.StringVal(id),
		"vpc_id":         cty.StringVal("vpc-1"),
		"associations":   list,
	})
}

// listedTable is a listed route table as the managed resource's listing
// carries it: an id and a VPC, no associations.
func listedTable(id string, tags map[string]string) discovery.UnclaimedResource {
	return live("aws_route_table", id, "", tags, map[string]string{"id": id, "vpc_id": "vpc-1"})
}

func classifyWithReads(t *testing.T, src string, bound []discovery.Binding, report discovery.Report, read RelationReader) *Result {
	t.Helper()
	out, diags := Classify(context.Background(), Request{
		Estate: estateName,
		Config: loadModuleConfig(t, relationDir(t, src)),
		Report: &report,
		Bound:  bound,
		Read:   read,
	})
	if diags.HasErrors() {
		t.Fatalf("classification failed:\n%s", renderDiags(diags))
	}
	return out
}

func routeBound(t *testing.T) []discovery.Binding {
	return []discovery.Binding{binding(t, "aws_vpc.main", "vpc-1"), binding(t, "aws_subnet.a", "subnet-1")}
}

// TestRelationRouteTableByAssociatedSubnet: a bound subnet and one unmarked
// route table the data source names as explicitly associated with it give
// one offer naming the relation, after one read keyed by the subnet's id.
func TestRelationRouteTableByAssociatedSubnet(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-1": readTable("rtb-1", association("subnet-1", false)),
	}}
	res := classifyWithReads(t, relationConfig, routeBound(t), discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_route_table", 2)},
		Unbound: []addrs.AbsResourceInstance{rt},
		Unclaimed: []discovery.UnclaimedResource{
			listedTable("rtb-1", nil),
			listedTable("rtb-main", nil),
		},
	}, reads.read)

	c, ok := res.CandidateFor(rt)
	if !ok {
		t.Fatalf("the route table associated with the bound subnet was not offered:\n%s", res)
	}
	if c.LiveID != "rtb-1" {
		t.Errorf("offered %s, want rtb-1", c.LiveID)
	}
	if len(c.Matched) != 1 || c.Matched[0].Attr != "associated with aws_subnet.a" || c.Matched[0].Value != "subnet-1" {
		t.Errorf("the offer does not name the relation: %+v", c.Matched)
	}
	if len(res.Candidates) != 1 {
		t.Errorf("want one offer:\n%s", res)
	}
	if len(reads.calls) != 1 || reads.calls[0] != "aws_route_table subnet_id=subnet-1" {
		t.Errorf("want one read of the route table data source by subnet_id, got %v", reads.calls)
	}
}

// TestRelationRouteTableWaitsOnSubnet: with the subnet not bound, nothing is
// read and nothing offered, and the reason says it waits on its parent.
func TestRelationRouteTableWaitsOnSubnet(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-1": readTable("rtb-1", association("subnet-1", false)),
	}}
	res := classifyWithReads(t, relationConfig, []discovery.Binding{binding(t, "aws_vpc.main", "vpc-1")}, discovery.Report{
		Scans:     []discovery.TypeScan{scan("aws_route_table", 1)},
		Unbound:   []addrs.AbsResourceInstance{rt},
		Unclaimed: []discovery.UnclaimedResource{listedTable("rtb-1", nil)},
	}, reads.read)
	if len(res.Candidates) != 0 {
		t.Fatalf("a route table was offered before its subnet was bound:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "waits on parent aws_subnet.a") {
		t.Errorf("the reason does not say it waits on its parent:\n%s", res)
	}
	if len(reads.calls) != 0 {
		t.Errorf("read %v before the parent was bound", reads.calls)
	}
}

// TestRelationSubnetWithTwoDeclaredTables: one subnet associated with two
// declared route tables gives no offer for either: the live table matches
// both equally.
func TestRelationSubnetWithTwoDeclaredTables(t *testing.T) {
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-1": readTable("rtb-1", association("subnet-1", false)),
	}}
	res := classifyWithReads(t, relationTwoTables, routeBound(t), discovery.Report{
		Scans:     []discovery.TypeScan{scan("aws_route_table", 1)},
		Unbound:   []addrs.AbsResourceInstance{mustAddr(t, "aws_route_table.rt"), mustAddr(t, "aws_route_table.rt2")},
		Unclaimed: []discovery.UnclaimedResource{listedTable("rtb-1", nil)},
	}, reads.read)
	if len(res.Candidates) != 0 {
		t.Fatalf("one of two route tables associated with one subnet was offered:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "equally well") {
		t.Errorf("want rtb-1 foreign, matching both equally well:\n%s", res)
	}
	if len(reads.calls) != 1 {
		t.Errorf("want the subnet read once for both tables, got %v", reads.calls)
	}
}

// TestRelationSubnetWithNoExplicitAssociation: the data source resolves a
// subnet with no explicit association to its VPC's main table, which is
// never offered to a declared route table.
func TestRelationSubnetWithNoExplicitAssociation(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-1": readTable("rtb-main", association("", true)),
	}}
	res := classifyWithReads(t, relationConfig, routeBound(t), discovery.Report{
		Scans:     []discovery.TypeScan{scan("aws_route_table", 1)},
		Unbound:   []addrs.AbsResourceInstance{rt},
		Unclaimed: []discovery.UnclaimedResource{listedTable("rtb-main", nil)},
	}, reads.read)
	if len(res.Candidates) != 0 {
		t.Fatalf("a main route table was offered to a declared one:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "main true") {
		t.Errorf("the reason does not say the read named a main table:\n%s", res)
	}
}

// TestRelationRouteTableReadError: a failed read is a reason on the Foreign
// line, never an offer and never a failure of the classification.
func TestRelationRouteTableReadError(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{errs: map[string]error{
		"subnet-1": errors.New("query returned no results"),
	}}
	res := classifyWithReads(t, relationConfig, routeBound(t), discovery.Report{
		Scans:     []discovery.TypeScan{scan("aws_route_table", 1)},
		Unbound:   []addrs.AbsResourceInstance{rt},
		Unclaimed: []discovery.UnclaimedResource{listedTable("rtb-1", nil)},
	}, reads.read)
	if len(res.Candidates) != 0 {
		t.Fatalf("a route table was offered after a failed read:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "failed") || !strings.Contains(res.Foreign[0].Why, "query returned no results") {
		t.Errorf("the reason does not carry the failed read:\n%s", res)
	}
}

// TestRelationRouteTableNoReader: a run that makes no relation read offers
// nothing and says so.
func TestRelationRouteTableNoReader(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	res := classifyWithReads(t, relationConfig, routeBound(t), discovery.Report{
		Scans:     []discovery.TypeScan{scan("aws_route_table", 1)},
		Unbound:   []addrs.AbsResourceInstance{rt},
		Unclaimed: []discovery.UnclaimedResource{listedTable("rtb-1", nil)},
	}, nil)
	if len(res.Candidates) != 0 {
		t.Fatalf("a route table was offered with no read:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "makes no such read") {
		t.Errorf("the reason does not say no read was made:\n%s", res)
	}
}

// TestRelationRouteTableAlreadyMarked: the table the read names already
// carries another estate's marker, so it is that estate's and never offered.
func TestRelationRouteTableAlreadyMarked(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-1": readTable("rtb-1", association("subnet-1", false)),
	}}
	res := classifyWithReads(t, relationConfig, routeBound(t), discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_route_table", 1)},
		Unbound: []addrs.AbsResourceInstance{rt},
		Unclaimed: []discovery.UnclaimedResource{
			listedTable("rtb-1", map[string]string{discovery.TagEstate: "someone-else", "tofu-address": "aws_route_table.x"}),
		},
	}, reads.read)
	if len(res.Candidates) != 0 {
		t.Fatalf("a route table marked by another estate was offered:\n%s", res)
	}
	if len(res.OtherEstates) != 1 || res.OtherEstates[0].Estate != "someone-else" {
		t.Errorf("want rtb-1 counted under its estate:\n%s", res)
	}
}

// relationHeader is a configuration's provider requirement and its VPC, for
// the association forms below.
const relationHeader = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

locals {
  subnets = {
    a = "10.0.1.0/24"
    b = "10.0.2.0/24"
  }
}
`

// relationForEachOverSubnets associates one route table with every subnet
// through for_each over the subnets, the fixture estate's own form.
const relationForEachOverSubnets = relationHeader + `
resource "aws_subnet" "this" {
  for_each   = local.subnets
  vpc_id     = aws_vpc.main.id
  cidr_block = each.value
}

resource "aws_route_table" "rt" {
  vpc_id = aws_vpc.main.id
}

resource "aws_route_table_association" "this" {
  for_each       = aws_subnet.this
  subnet_id      = each.value.id
  route_table_id = aws_route_table.rt.id
}
`

// relationKeyedTables gives each subnet its own keyed route table and a
// keyed association between the two.
const relationKeyedTables = relationHeader + `
resource "aws_subnet" "this" {
  for_each   = local.subnets
  vpc_id     = aws_vpc.main.id
  cidr_block = each.value
}

resource "aws_route_table" "private" {
  for_each = local.subnets
  vpc_id   = aws_vpc.main.id
}

resource "aws_route_table_association" "private" {
  for_each       = local.subnets
  subnet_id      = aws_subnet.this[each.key].id
  route_table_id = aws_route_table.private[each.key].id
}
`

// relationCountIndexed associates one route table with counted subnets
// through a counted association.
const relationCountIndexed = relationHeader + `
resource "aws_subnet" "private" {
  count      = 2
  vpc_id     = aws_vpc.main.id
  cidr_block = cidrsubnet("10.0.0.0/16", 8, count.index)
}

resource "aws_route_table" "rt" {
  vpc_id = aws_vpc.main.id
}

resource "aws_route_table_association" "private" {
  count          = 2
  subnet_id      = aws_subnet.private[count.index].id
  route_table_id = aws_route_table.rt.id
}
`

// relationUnknownForEach associates the route table over a for_each that
// reads a data source, which configuration alone does not know.
const relationUnknownForEach = relationHeader + `
data "aws_subnets" "all" {}

resource "aws_route_table" "rt" {
  vpc_id = aws_vpc.main.id
}

resource "aws_route_table_association" "all" {
  for_each       = toset(data.aws_subnets.all.ids)
  subnet_id      = each.value
  route_table_id = aws_route_table.rt.id
}
`

func routeReport(unbound []addrs.AbsResourceInstance, listed ...discovery.UnclaimedResource) discovery.Report {
	return discovery.Report{
		Scans:     []discovery.TypeScan{scan("aws_route_table", len(listed))},
		Unbound:   unbound,
		Unclaimed: listed,
	}
}

// TestRelationForEachOverSubnets: `for_each = aws_subnet.this` with
// `subnet_id = each.value.id` resolves per instance to both subnets; the
// two reads name the same table, which is offered once.
func TestRelationForEachOverSubnets(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-a": readTable("rtb-1", association("subnet-a", false), association("subnet-b", false)),
		"subnet-b": readTable("rtb-1", association("subnet-a", false), association("subnet-b", false)),
	}}
	bound := []discovery.Binding{
		binding(t, "aws_vpc.main", "vpc-1"),
		binding(t, `aws_subnet.this["a"]`, "subnet-a"),
		binding(t, `aws_subnet.this["b"]`, "subnet-b"),
	}
	res := classifyWithReads(t, relationForEachOverSubnets, bound,
		routeReport([]addrs.AbsResourceInstance{rt}, listedTable("rtb-1", nil), listedTable("rtb-other", nil)), reads.read)

	c, ok := res.CandidateFor(rt)
	if !ok || c.LiveID != "rtb-1" {
		t.Fatalf("want rtb-1 offered for %s:\n%s", rt, res)
	}
	if len(c.Matched) != 2 || c.Matched[0].Attr != `associated with aws_subnet.this["a"]` || c.Matched[1].Attr != `associated with aws_subnet.this["b"]` {
		t.Errorf("the offer does not name both associations: %+v", c.Matched)
	}
	if len(res.Candidates) != 1 {
		t.Errorf("want one offer:\n%s", res)
	}
	if len(reads.calls) != 2 {
		t.Errorf("want one read per subnet, got %v", reads.calls)
	}
}

// TestRelationKeyedTables: two keyed route tables, each with its own keyed
// association, give one offer each.
func TestRelationKeyedTables(t *testing.T) {
	rtA := mustAddr(t, `aws_route_table.private["a"]`)
	rtB := mustAddr(t, `aws_route_table.private["b"]`)
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-a": readTable("rtb-a", association("subnet-a", false)),
		"subnet-b": readTable("rtb-b", association("subnet-b", false)),
	}}
	bound := []discovery.Binding{
		binding(t, "aws_vpc.main", "vpc-1"),
		binding(t, `aws_subnet.this["a"]`, "subnet-a"),
		binding(t, `aws_subnet.this["b"]`, "subnet-b"),
	}
	res := classifyWithReads(t, relationKeyedTables, bound,
		routeReport([]addrs.AbsResourceInstance{rtA, rtB}, listedTable("rtb-a", nil), listedTable("rtb-b", nil)), reads.read)

	for _, want := range []struct {
		addr addrs.AbsResourceInstance
		id   string
	}{{rtA, "rtb-a"}, {rtB, "rtb-b"}} {
		c, ok := res.CandidateFor(want.addr)
		if !ok || c.LiveID != want.id {
			t.Errorf("want %s offered for %s:\n%s", want.id, want.addr, res)
		}
	}
	if len(res.Candidates) != 2 {
		t.Errorf("want two offers:\n%s", res)
	}
}

// TestRelationCountIndexed: `subnet_id = aws_subnet.private[count.index].id`
// on a counted association resolves to each counted subnet.
func TestRelationCountIndexed(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-0": readTable("rtb-1", association("subnet-0", false), association("subnet-1", false)),
		"subnet-1": readTable("rtb-1", association("subnet-0", false), association("subnet-1", false)),
	}}
	bound := []discovery.Binding{
		binding(t, "aws_vpc.main", "vpc-1"),
		binding(t, "aws_subnet.private[0]", "subnet-0"),
		binding(t, "aws_subnet.private[1]", "subnet-1"),
	}
	res := classifyWithReads(t, relationCountIndexed, bound,
		routeReport([]addrs.AbsResourceInstance{rt}, listedTable("rtb-1", nil)), reads.read)

	c, ok := res.CandidateFor(rt)
	if !ok || c.LiveID != "rtb-1" {
		t.Fatalf("want rtb-1 offered for %s:\n%s", rt, res)
	}
	if len(c.Matched) != 2 || c.Matched[0].Attr != "associated with aws_subnet.private[0]" || c.Matched[1].Attr != "associated with aws_subnet.private[1]" {
		t.Errorf("the offer does not name both associations: %+v", c.Matched)
	}
	if len(reads.calls) != 2 {
		t.Errorf("want one read per subnet, got %v", reads.calls)
	}
}

// TestRelationUnknownForEach: an association whose for_each reads a data
// source cannot be enumerated from configuration, so its route table gets
// no offer and nothing is read.
func TestRelationUnknownForEach(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{}
	res := classifyWithReads(t, relationUnknownForEach, []discovery.Binding{binding(t, "aws_vpc.main", "vpc-1")},
		routeReport([]addrs.AbsResourceInstance{rt}, listedTable("rtb-1", nil)), reads.read)

	if len(res.Candidates) != 0 {
		t.Fatalf("a route table was offered through an association configuration cannot enumerate:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "aws_route_table_association.all cannot be enumerated from configuration") {
		t.Errorf("the reason does not say the association cannot be enumerated:\n%s", res)
	}
	if len(reads.calls) != 0 {
		t.Errorf("read %v for an association configuration cannot enumerate", reads.calls)
	}
}

// TestRelationAssociationsDisagree: two associations of one route table
// whose subnets the reads tie to different live tables give no offer.
func TestRelationAssociationsDisagree(t *testing.T) {
	rt := mustAddr(t, "aws_route_table.rt")
	reads := &fakeRouteReads{answers: map[string]cty.Value{
		"subnet-0": readTable("rtb-1", association("subnet-0", false)),
		"subnet-1": readTable("rtb-2", association("subnet-1", false)),
	}}
	bound := []discovery.Binding{
		binding(t, "aws_vpc.main", "vpc-1"),
		binding(t, "aws_subnet.private[0]", "subnet-0"),
		binding(t, "aws_subnet.private[1]", "subnet-1"),
	}
	res := classifyWithReads(t, relationCountIndexed, bound,
		routeReport([]addrs.AbsResourceInstance{rt}, listedTable("rtb-1", nil), listedTable("rtb-2", nil)), reads.read)

	if len(res.Candidates) != 0 {
		t.Fatalf("a route table whose associations name two live tables was offered:\n%s", res)
	}
	for _, f := range res.Foreign {
		if !strings.Contains(f.Why, "different live objects") {
			t.Errorf("the reason does not say the associations disagree: %s", f.Why)
		}
	}
	if len(res.Foreign) != 2 {
		t.Errorf("want both listed tables foreign:\n%s", res)
	}
}
