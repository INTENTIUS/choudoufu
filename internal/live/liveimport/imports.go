// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
)

// Stock import blocks from a pairs file (GitHub issue #2445, ruling
// 2026-12-12): `live-import -ids=FILE -imports-out=PATH`. A person who only
// wants a root's state back finishes with stock tooling: the pairing and the
// gate are this engine's, and the write is an ordinary import by the
// person's own plan and apply. No tag or record is written for it.
//
// A block is written only for a pair the dry run checked: its address is
// declared by the expanded configuration, its id was imported and read, the
// object carries no other owner's marker, and the configuration's identity
// agrees with what was read. A REFUSED or MISSING pair gets none, so no block
// names an address no block declares or an id the cloud does not have.
//
// The block's id is one the gate imported by, so the provider is known to
// accept it: the pair's id, or the shorter form of it the object's own
// attributes hold and that reads the same object ([preferredImportID]), which
// is the form a create leaves in state. A logged id the package cannot prove
// is the import id is refused before it reaches here.
//
// Every carrier imports alike: a type whose ownership would live in a record
// (record-backed, untaggable) is imported like any other.

// ImportBlock is one stock import block: the instance address and the id its
// provider imports it by.
type ImportBlock struct {
	Addr addrs.AbsResourceInstance
	ID   string
	// Variable is set for a secret: the block's id is var.<Variable>, the
	// file declares the variable, and ID is never written. FoundIn is
	// where the value was read, for the variable's description.
	Variable string
	FoundIn  string
	// FromEnv is the environment variable the pair's value_from named, in
	// place of FoundIn.
	FromEnv string
}

// ImportLeftOut is a pair that gets no import block, and why.
type ImportLeftOut struct {
	Addr   string
	Status Status
	Reason string
}

// ImportBlocks is the import blocks for every pair the gate passed, in
// address order, and the pairs left out.
func (p *PairsRatification) ImportBlocks() ([]ImportBlock, []ImportLeftOut) {
	var blocks []ImportBlock
	var left []ImportLeftOut
	for _, r := range p.Results {
		switch r.Status {
		case StatusRefused, StatusMissing, "":
			left = append(left, ImportLeftOut{Addr: r.Pair.Addr.String(), Status: r.Status, Reason: r.Reason})
			continue
		}
		id := r.Pair.ID
		if r.ImportID != "" {
			id = r.ImportID
		}
		blk := ImportBlock{Addr: r.Pair.Addr, ID: id}
		if r.Variable != "" {
			blk = ImportBlock{Addr: r.Pair.Addr, Variable: r.Variable, FoundIn: strings.TrimPrefix(r.Pair.From, PairFromRead+":")}
			if name, ok := r.Pair.ValueFromEnv(); ok {
				blk.FoundIn, blk.FromEnv = "", name
			}
		}
		blocks = append(blocks, blk)
	}
	sort.SliceStable(blocks, func(i, j int) bool { return blocks[i].Addr.Less(blocks[j].Addr) })
	return blocks, left
}

// ImportsHeader opens the first line of every file [RenderImportBlocks]
// writes. -imports-out overwrites a file only when it starts with this, so
// it never replaces a file it did not write.
const ImportsHeader = "# Written by choudoufu live-import -imports-out"

// RenderImportBlocks is the HCL file of blocks, with a header naming what
// wrote it and the pairs file it came from. An address renders as the
// engine prints it: instance keys in HCL's own quoting, so a key holding a
// quote, a backslash or a template sequence parses back to the same key.
// The id is an HCL string literal.
func RenderImportBlocks(pairsPath string, blocks []ImportBlock) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s from %s.\n", ImportsHeader, pairsPath)
	b.WriteString("# One block per pair the dry run checked. Delete this file after the apply.\n")
	for _, blk := range blocks {
		id := hclwrite.TokensForValue(cty.StringVal(blk.ID)).Bytes()
		if blk.Variable != "" {
			id = []byte("var." + blk.Variable)
		}
		fmt.Fprintf(&b, "\nimport {\n  to = %s\n  id = %s\n}\n", blk.Addr.String(), id)
	}
	for _, blk := range blocks {
		if blk.Variable == "" {
			continue
		}
		text := fmt.Sprintf("The value of %s. It is in %s.", blk.Addr, blk.FoundIn)
		if blk.FromEnv != "" {
			text = fmt.Sprintf("The import id of %s, which the pairs file reads from the environment variable %s.", blk.Addr, blk.FromEnv)
		}
		desc := hclwrite.TokensForValue(cty.StringVal(text)).Bytes()
		fmt.Fprintf(&b, "\nvariable %q {\n  type        = string\n  description = %s\n}\n", blk.Variable, desc)
	}
	return hclwrite.Format(b.Bytes())
}

// ImportsSummary is the -json document's imports field for a run that wrote
// path.
func (p *PairsRatification) ImportsSummary(path string) *views.LiveImportIDsImports {
	blocks, left := p.ImportBlocks()
	return &views.LiveImportIDsImports{File: path, Blocks: len(blocks), LeftOut: len(left)}
}
