// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package foreign

import (
	"os"
	"path/filepath"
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
