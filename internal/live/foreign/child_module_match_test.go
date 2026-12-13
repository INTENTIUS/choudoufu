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

const childMatchRoot = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

module "net" {
  source = "./child"
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}
`

const childMatchChild = `
resource "aws_vpc" "main" {
  cidr_block = "10.9.0.0/16"
}
`

// TestClassifyChildModuleInstanceUsesItsOwnBlock: the root module and module.net
// each declare aws_vpc.main, with different CIDRs, and both instances are
// unbound. Each must be offered the live VPC carrying its own block's CIDR (or,
// for the child, nothing); never the other block's VPC.
func TestClassifyChildModuleInstanceUsesItsOwnBlock(t *testing.T) {
	t.Run("both unbound", func(t *testing.T) {
		childMatchBoth(t)
	})
	t.Run("only the child unbound", func(t *testing.T) {
		childMatchOnlyChild(t)
	})
}

func childMatchDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(childMatchRoot), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "child", "main.tf"), []byte(childMatchChild), 0o600); err != nil {
		t.Fatal(err)
	}

	return dir
}

func childMatchBoth(t *testing.T) {
	dir := childMatchDir(t)
	rootAddr := mustAddr(t, "aws_vpc.main")
	childAddr := mustAddr(t, "module.net.aws_vpc.main")

	res := classifyModuleFixture(t, dir, discovery.Result{Report: discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_vpc", 2)},
		Unbound: []addrs.AbsResourceInstance{rootAddr, childAddr},
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_vpc", "vpc-root", "root", nil, map[string]string{"cidr_block": "10.0.0.0/16"}),
			live("aws_vpc", "vpc-child", "child", nil, map[string]string{"cidr_block": "10.9.0.0/16"}),
		},
	}})

	if c, ok := res.CandidateFor(rootAddr); ok && c.LiveID != "vpc-root" {
		t.Errorf("%s was offered %s, want vpc-root (its own block's CIDR)", rootAddr, c.LiveID)
	}
	if c, ok := res.CandidateFor(childAddr); ok && c.LiveID != "vpc-child" {
		t.Errorf("%s was offered %s, want vpc-child or nothing, never the root's VPC", childAddr, c.LiveID)
	}
	t.Logf("result:\n%s", res)
}

// childMatchOnlyChild leaves the root instance bound (absent from Unbound) and
// offers only a live VPC carrying the ROOT block's CIDR. The child's block says
// 10.9.0.0/16, so that VPC must not be offered for the child address.
func childMatchOnlyChild(t *testing.T) {
	dir := childMatchDir(t)
	childAddr := mustAddr(t, "module.net.aws_vpc.main")

	res := classifyModuleFixture(t, dir, discovery.Result{Report: discovery.Report{
		Scans:   []discovery.TypeScan{scan("aws_vpc", 1)},
		Unbound: []addrs.AbsResourceInstance{childAddr},
		Unclaimed: []discovery.UnclaimedResource{
			live("aws_vpc", "vpc-other", "other", nil, map[string]string{"cidr_block": "10.0.0.0/16"}),
		},
	}})
	if c, ok := res.CandidateFor(childAddr); ok {
		t.Errorf("%s was offered %s on %v, but its own block declares 10.9.0.0/16", childAddr, c.LiveID, c.Matched)
	}
	t.Logf("result:\n%s", res)
}

const childMatchVarRoot = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

module "net" {
  source = "./child"
  cidr   = aws_vpc.main.cidr_block
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}
`

const childMatchVarChild = `
variable "cidr" {}

resource "aws_vpc" "main" {
  cidr_block = var.cidr
}
`

const childMatchCountedRoot = `
terraform {
  required_providers {
    aws = {
      source = "hashicorp/aws"
    }
  }
}

module "net" {
  source = "./child"
  count  = 2
  cidr   = "10.${count.index + 8}.0.0/16"
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}
`

// TestClassifyChildModuleArgumentsUseTheCallersScope: a child-module
// instance's match argument reads a module variable, so its value is what the
// caller passes that instance. When the caller's argument has no static value
// the child gets no offer and the reason is recorded; it is never read from
// the root's block of the same name. When the call has count, each instance
// is matched on its own count.index's value.
func TestClassifyChildModuleArgumentsUseTheCallersScope(t *testing.T) {
	t.Run("module variable with no static value gives no offer and says why", func(t *testing.T) {
		dir := childMatchFixtureDir(t, childMatchVarRoot, childMatchVarChild)
		childAddr := mustAddr(t, "module.net.aws_vpc.main")

		// The root instance is bound; the only unowned VPC carries the root
		// block's CIDR, which is also what var.cidr would hold after apply.
		res := classifyModuleFixture(t, dir, discovery.Result{Report: discovery.Report{
			Scans:   []discovery.TypeScan{scan("aws_vpc", 1)},
			Unbound: []addrs.AbsResourceInstance{childAddr},
			Unclaimed: []discovery.UnclaimedResource{
				live("aws_vpc", "vpc-other", "other", nil, map[string]string{"cidr_block": "10.0.0.0/16"}),
			},
		}})
		if c, ok := res.CandidateFor(childAddr); ok {
			t.Fatalf("%s was offered %s on %v, but its cidr_block reads a module variable with no static value:\n%s", childAddr, c.LiveID, c.Matched, res)
		}
		f, ok := res.ForeignByID("vpc-other")
		if !ok {
			t.Fatalf("vpc-other is not reported foreign:\n%s", res)
		}
		for _, want := range []string{"could not be compared with it", childAddr.String(), "cidr_block"} {
			if !strings.Contains(f.Why, want) {
				t.Errorf("reason %q does not contain %q", f.Why, want)
			}
		}
	})

	t.Run("counted module call matches each instance on its own value", func(t *testing.T) {
		dir := childMatchFixtureDir(t, childMatchCountedRoot, childMatchVarChild)
		childAddr := mustAddr(t, "module.net[1].aws_vpc.main")

		res := classifyModuleFixture(t, dir, discovery.Result{Report: discovery.Report{
			Scans:   []discovery.TypeScan{scan("aws_vpc", 2)},
			Unbound: []addrs.AbsResourceInstance{childAddr},
			Unclaimed: []discovery.UnclaimedResource{
				live("aws_vpc", "vpc-root", "root", nil, map[string]string{"cidr_block": "10.0.0.0/16"}),
				live("aws_vpc", "vpc-nine", "nine", nil, map[string]string{"cidr_block": "10.9.0.0/16"}),
			},
		}})
		c, ok := res.CandidateFor(childAddr)
		if !ok {
			t.Fatalf("%s was offered nothing; module.net[1] passes 10.9.0.0/16:\n%s", childAddr, res)
		}
		if c.LiveID != "vpc-nine" {
			t.Errorf("%s was offered %s, want vpc-nine", childAddr, c.LiveID)
		}
	})
}

func childMatchFixtureDir(t *testing.T, root, child string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(root), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "child", "main.tf"), []byte(child), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}
