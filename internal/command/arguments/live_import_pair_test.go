// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"strings"
	"testing"
)

// GitHub issue #2445: -pair-out is a mode of its own, takes -index-store
// and -json, and writes no marker.
func TestParseLiveImportPairOut(t *testing.T) {
	li, diags := ParseLiveImport([]string{"-pair-out=pairs.jsonl", "-index-store=/store", "-json", "-estate=acme", "-var-file=prod.tfvars"})
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %s", diags.Err())
	}
	if li.PairOut != "pairs.jsonl" || li.IndexStore != "/store" || !li.JSON || li.Estate != "acme" {
		t.Errorf("parsed %+v", li)
	}
	if li.Vars == nil || len(*li.Vars) != 1 || (*li.Vars)[0].Name != "-var-file" {
		t.Errorf("-var-file not parsed: %+v", li.Vars)
	}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no index store":      {[]string{"-pair-out=p.jsonl"}, "No index store named"},
		"with approve":        {[]string{"-pair-out=p.jsonl", "-index-store=/s", "-approve"}, "-pair-out writes no marker"},
		"with ids":            {[]string{"-pair-out=p.jsonl", "-index-store=/s", "-ids=q.jsonl"}, "More than one source named"},
		"with state":          {[]string{"-pair-out=p.jsonl", "-index-store=/s", "-state=x.tfstate"}, "More than one source named"},
		"index store, no use": {[]string{"-state=x.tfstate", "-index-store=/s"}, "-index-store without -adopt"},
	} {
		t.Run(name, func(t *testing.T) {
			_, diags := ParseLiveImport(tc.args)
			if !diags.HasErrors() || !strings.Contains(diags.Err().Error(), tc.want) {
				t.Errorf("diags = %v, want %q", diags.Err(), tc.want)
			}
		})
	}
}

// -index-scope names the listing -pair-out reads.
func TestParseLiveImportIndexScope(t *testing.T) {
	li, diags := ParseLiveImport([]string{"-pair-out=pairs.jsonl", "-index-store=/store", "-index-scope=kubernetes/qfl-coldstart-big/9063bc16efab"})
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %s", diags.Err())
	}
	if li.IndexScope != "kubernetes/qfl-coldstart-big/9063bc16efab" {
		t.Errorf("IndexScope = %q", li.IndexScope)
	}
	if _, diags := ParseLiveImport([]string{"-state=x.tfstate", "-index-scope=kubernetes/c"}); !diags.HasErrors() || !strings.Contains(diags.Err().Error(), "-index-scope without -pair-out") {
		t.Errorf("-index-scope without -pair-out: %v", diags.Err())
	}
}
