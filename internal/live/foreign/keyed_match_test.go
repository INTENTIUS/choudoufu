// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package foreign

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/discovery"
)

// GitHub issue #2443: content matching gives count and for_each instances
// slots of their own, each evaluated with its own count.index or each.key.

const keyedMatchConfig = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

variable "base" {
  default = "10.0.0.0/8"
}

resource "aws_vpc" "pool" {
  count      = 2
  cidr_block = cidrsubnet(var.base, 8, count.index)
}

resource "aws_security_group" "tier" {
  for_each = toset(["web", "db"])
  name     = "app-${each.key}"
  vpc_id   = aws_vpc.pool[0].id
}

# A count pool whose match argument does not read count.index: both slots
# are identical.
resource "aws_vpc" "same" {
  count      = 2
  cidr_block = "172.16.0.0/16"
}

# A match argument read from another resource's attribute, which is not
# known from configuration alone.
resource "aws_security_group" "derived" {
  for_each = toset(["x"])
  name     = aws_vpc.pool[0].id
}
`

func keyedMatchDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(keyedMatchConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestClassifyCountAndForEachInstancesAreOffered: a count pool whose CIDR
// reads count.index, and a two-key for_each security group, give one offer
// per instance, each naming its own keyed address.
func TestClassifyCountAndForEachInstancesAreOffered(t *testing.T) {
	want := map[string]string{
		"aws_vpc.pool[0]":                "vpc-0",
		"aws_vpc.pool[1]":                "vpc-1",
		`aws_security_group.tier["web"]`: "sg-web",
		`aws_security_group.tier["db"]`:  "sg-db",
	}
	var unbound []addrs.AbsResourceInstance
	for a := range want {
		unbound = append(unbound, mustAddr(t, a))
	}
	res := classifyModuleFixture(t, keyedMatchDir(t), discovery.Result{Report: discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_vpc", 2), scan("aws_security_group", 2)},
		Unbound: unbound,
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_vpc", "vpc-0", "", nil, map[string]string{"cidr_block": "10.0.0.0/16"}),
			live("aws_vpc", "vpc-1", "", nil, map[string]string{"cidr_block": "10.1.0.0/16"}),
			live("aws_security_group", "sg-web", "", nil, map[string]string{"name": "app-web"}),
			live("aws_security_group", "sg-db", "", nil, map[string]string{"name": "app-db"}),
		},
	}})

	if len(res.Candidates) != len(want) {
		t.Fatalf("want %d offers, one per instance:\n%s", len(want), res)
	}
	for a, id := range want {
		addr := mustAddr(t, a)
		c, ok := res.CandidateFor(addr)
		if !ok {
			t.Errorf("%s was offered nothing:\n%s", a, res)
			continue
		}
		if c.LiveID != id {
			t.Errorf("%s was offered %s, want %s", a, c.LiveID, id)
		}
		marker := discovery.EscapeAddress(addr.String())
		if c.MarkerAddress != marker {
			t.Errorf("%s: marker address %q, want the keyed address %q", a, c.MarkerAddress, marker)
		}
		if c.Hint != "" && !strings.Contains(c.Hint, marker) {
			t.Errorf("%s: the hint does not carry the keyed address %q:\n%s", a, marker, c.Hint)
		}
	}
}

// TestClassifyIdenticalKeyedSlotsGiveNoOffer: two instances of a count pool
// whose argument evaluates the same give no offer for a live object that
// matches both: which member it is is a slot marker's answer, not content's.
func TestClassifyIdenticalKeyedSlotsGiveNoOffer(t *testing.T) {
	res := classifyModuleFixture(t, keyedMatchDir(t), discovery.Result{Report: discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_vpc", 1)},
		Unbound: []addrs.AbsResourceInstance{mustAddr(t, "aws_vpc.same[0]"), mustAddr(t, "aws_vpc.same[1]")},
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_vpc", "vpc-same", "", nil, map[string]string{"cidr_block": "172.16.0.0/16"}),
		},
	}})
	if len(res.Candidates) != 0 {
		t.Fatalf("a live object matching two identical slots was offered:\n%s", res)
	}
	if len(res.Foreign) != 1 || !strings.Contains(res.Foreign[0].Why, "equally well") {
		t.Errorf("want vpc-same foreign, matching both slots equally well:\n%s", res)
	}
}

// TestClassifyKeyedArgumentFromAResourceGivesNoOffer: a match argument that
// reads another resource's attribute has no configuration value, so the
// instance is offered nothing and the reason says so.
func TestClassifyKeyedArgumentFromAResourceGivesNoOffer(t *testing.T) {
	res := classifyModuleFixture(t, keyedMatchDir(t), discovery.Result{Report: discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_security_group", 1)},
		Unbound: []addrs.AbsResourceInstance{mustAddr(t, `aws_security_group.derived["x"]`)},
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_security_group", "sg-x", "", nil, map[string]string{"name": "vpc-123"}),
		},
	}})
	if len(res.Candidates) != 0 {
		t.Fatalf("an instance whose argument is not known from configuration was offered:\n%s", res)
	}
	if len(res.Foreign) != 1 {
		t.Fatalf("want sg-x foreign:\n%s", res)
	}
	if why := res.Foreign[0].Why; !strings.Contains(why, `aws_security_group.derived["x"]`) || !strings.Contains(why, "name") {
		t.Errorf("the reason does not name the instance and its argument: %q", why)
	}
}
