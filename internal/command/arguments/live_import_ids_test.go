// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"strings"
	"testing"
)

// GitHub issue #2446: -ids takes the place of -state and -adopt, -json goes
// with it, and -pairs-from runs alone.
func TestParseLiveImportIDs(t *testing.T) {
	li, diags := ParseLiveImport([]string{"-ids=pairs.jsonl", "-json", "-approve"})
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %s", diags.Err())
	}
	if li.IDsPath != "pairs.jsonl" || !li.JSON || !li.Approve || li.StatePath != "" || li.AdoptPath != "" {
		t.Errorf("parsed %+v", li)
	}

	// -json goes with -state too, and with no source flag, the state the
	// backend block names.
	for _, args := range [][]string{{"-state=x.tfstate", "-json", "-approve"}, {"-json"}} {
		li, diags = ParseLiveImport(args)
		if diags.HasErrors() {
			t.Fatalf("%v: unexpected errors: %s", args, diags.Err())
		}
		if !li.JSON {
			t.Errorf("%v: parsed %+v", args, li)
		}
	}

	li, diags = ParseLiveImport([]string{"-pairs-from=ci.log", "-pairs-from=show.json"})
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %s", diags.Err())
	}
	if len(li.PairsFrom) != 2 || li.PairsFrom[0] != "ci.log" || li.PairsFrom[1] != "show.json" {
		t.Errorf("parsed %+v", li)
	}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"ids and state":          {[]string{"-ids=p.jsonl", "-state=x.tfstate"}, "More than one source named"},
		"ids and adopt":          {[]string{"-ids=p.jsonl", "-adopt=a.json", "-index-store=/s"}, "More than one source named"},
		"json with adopt":        {[]string{"-adopt=a.json", "-index-store=/s", "-json"}, "-json with -adopt"},
		"pairs-from with ids":    {[]string{"-pairs-from=ci.log", "-ids=p.jsonl"}, "-pairs-from runs alone"},
		"pairs-from and approve": {[]string{"-pairs-from=ci.log", "-approve"}, "-pairs-from runs alone"},
		"index-store with ids":   {[]string{"-ids=p.jsonl", "-index-store=/s"}, "-index-store without -adopt"},
	} {
		t.Run(name, func(t *testing.T) {
			_, diags := ParseLiveImport(tc.args)
			if !diags.HasErrors() || !strings.Contains(diags.Err().Error(), tc.want) {
				t.Errorf("diags = %v, want %q", diags.Err(), tc.want)
			}
		})
	}
}

// GitHub issue #2445: -imports-out goes with -ids, never with -approve.
func TestParseLiveImportImportsOut(t *testing.T) {
	li, diags := ParseLiveImport([]string{"-ids=pairs.jsonl", "-imports-out=imports.tf", "-json"})
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %s", diags.Err())
	}
	if li.ImportsOut != "imports.tf" || li.IDsPath != "pairs.jsonl" || li.Approve {
		t.Errorf("parsed %+v", li)
	}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"with approve": {[]string{"-ids=p.jsonl", "-imports-out=i.tf", "-approve"}, "-imports-out with -approve"},
		"without ids":  {[]string{"-imports-out=i.tf"}, "-imports-out without -ids"},
		"with state":   {[]string{"-state=x.tfstate", "-imports-out=i.tf"}, "-imports-out without -ids"},
	} {
		t.Run(name, func(t *testing.T) {
			_, diags := ParseLiveImport(tc.args)
			if !diags.HasErrors() || !strings.Contains(diags.Err().Error(), tc.want) {
				t.Errorf("diags = %v, want %q", diags.Err(), tc.want)
			}
		})
	}
}

// -read-variable goes with -ids alone: it prints one variable's value and
// writes nothing.
func TestParseLiveImportReadVariable(t *testing.T) {
	li, diags := ParseLiveImport([]string{"-ids=p.jsonl", "-read-variable=token", "-var-file=prod.tfvars"})
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %s", diags.Err())
	}
	if li.ReadVariable != "token" || li.IDsPath != "p.jsonl" {
		t.Errorf("parsed %+v", li)
	}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"alone":       {[]string{"-read-variable=token"}, "-read-variable without -ids"},
		"state":       {[]string{"-read-variable=token", "-state=x.tfstate"}, "-read-variable without -ids"},
		"adopt":       {[]string{"-read-variable=token", "-adopt=a.json", "-index-store=/s"}, "-read-variable without -ids"},
		"ids, state":  {[]string{"-read-variable=token", "-ids=p.jsonl", "-state=x.tfstate"}, "-read-variable without -ids"},
		"pair-out":    {[]string{"-read-variable=token", "-pair-out=p.jsonl", "-index-store=/s"}, "-read-variable without -ids"},
		"approve":     {[]string{"-read-variable=token", "-ids=p.jsonl", "-approve"}, "-read-variable runs alone"},
		"imports-out": {[]string{"-read-variable=token", "-ids=p.jsonl", "-imports-out=i.tf"}, "-read-variable runs alone"},
	} {
		t.Run(name, func(t *testing.T) {
			_, diags := ParseLiveImport(tc.args)
			if !diags.HasErrors() || !strings.Contains(diags.Err().Error(), tc.want) {
				t.Errorf("diags = %v, want %q", diags.Err(), tc.want)
			}
		})
	}
}

// -imports-out goes with -pair-out: the run checks the file it wrote.
func TestParseLiveImportPairOutImportsOut(t *testing.T) {
	li, diags := ParseLiveImport([]string{"-pair-out=p.jsonl", "-index-store=/s", "-imports-out=i.tf", "-json"})
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %s", diags.Err())
	}
	if li.PairOut != "p.jsonl" || li.ImportsOut != "i.tf" {
		t.Errorf("parsed %+v", li)
	}
	if _, diags := ParseLiveImport([]string{"-imports-out=i.tf"}); !diags.HasErrors() || !strings.Contains(diags.Err().Error(), "-imports-out without -ids") {
		t.Errorf("-imports-out alone: %v", diags.Err())
	}
}
