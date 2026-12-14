// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/lang/marks"
)

// readableUses is testdata/readable_uses.json: the use shapes the engine
// and behold's listing route read. behold keeps the same file.
type readableUses struct {
	Cases []struct {
		Name    string `json:"name"`
		Code    string `json:"code"`
		Engine  bool   `json:"engine"`
		Listing bool   `json:"listing"`
		Why     string `json:"why"`
	} `json:"cases"`
}

func TestVariableConsumers_readableUsesFixture(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "readable_uses.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx readableUses
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range fx.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			if tc.Engine != tc.Listing && tc.Why == "" {
				t.Errorf("the engine and the listing route differ with no why")
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("variable \"v\" {}\n"+tc.Code), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := VariableConsumers(&configs.Module{SourceDir: dir}, map[string]bool{"v": true})
			if err != nil {
				t.Fatal(err)
			}
			if read := len(got["v"]) > 0; read != tc.Engine {
				t.Errorf("read = %v, want %v (%+v)", read, tc.Engine, got)
			}
		})
	}
}

// shapeRead is the value LiveValues gives for consumer c against the read
// live, with its reason.
func shapeRead(t *testing.T, c VariableConsumer, live cty.Value) LiveValue {
	t.Helper()
	addr := mustInstance(t, c.Resource.String())
	p := &PairsRatification{
		Results: []PairResult{{Pair: Pair{Addr: addr}}},
		reads:   map[string]cty.Value{addr.String(): live},
	}
	vals := p.LiveValues(map[string][]VariableConsumer{"v": {c}})
	if len(vals) != 1 {
		t.Fatalf("live values = %+v", vals)
	}
	return vals[0]
}

func TestLiveValues_listAndNestedShapes(t *testing.T) {
	res := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "x_thing", Name: "t"}
	str := cty.StringVal
	obj := func(m map[string]cty.Value) cty.Value { return cty.ObjectVal(m) }
	key := func(s string) cty.Value { return obj(map[string]cty.Value{"user": str("ops"), "key": str(s)}) }
	single := VariableConsumer{Resource: res, Attribute: "ranges", Single: true}
	nested := VariableConsumer{Resource: res, Blocks: []string{"login"}, Attribute: "key"}
	deep := VariableConsumer{Resource: res, Blocks: []string{"profile", "login"}, Attribute: "key"}
	nestedSingle := VariableConsumer{Resource: res, Blocks: []string{"net"}, Attribute: "ranges", Single: true}
	typed := VariableConsumer{Resource: res, Attribute: "size", Type: cty.Number}

	for name, tc := range map[string]struct {
		c      VariableConsumer
		live   cty.Value
		text   string
		reason string
	}{
		"list of one, a set":  {single, obj(map[string]cty.Value{"ranges": cty.SetVal([]cty.Value{str("10.0.0.0/16")})}), "10.0.0.0/16", ""},
		"list of one, a list": {single, obj(map[string]cty.Value{"ranges": cty.ListVal([]cty.Value{str("10.0.0.0/16")})}), "10.0.0.0/16", ""},
		"list of one, two live": {single, obj(map[string]cty.Value{"ranges": cty.ListVal([]cty.Value{str("10.0.0.0/16"), str("10.1.0.0/16")})}), "",
			"holds 2 values there"},
		"list of one, no list live": {single, obj(map[string]cty.Value{"ranges": str("10.0.0.0/16")}), "", "a value that is no list"},
		"list of one, empty live":   {single, obj(map[string]cty.Value{"ranges": cty.ListValEmpty(cty.String)}), "", "holds 0 values there"},
		"block held as one object":  {nested, obj(map[string]cty.Value{"login": key("ssh-ed25519 AAAA0000")}), "ssh-ed25519 AAAA0000", ""},
		"block list of one":         {nested, obj(map[string]cty.Value{"login": cty.ListVal([]cty.Value{key("ssh-ed25519 AAAA0000")})}), "ssh-ed25519 AAAA0000", ""},
		"block set, all agree": {nested, obj(map[string]cty.Value{"login": cty.ListVal([]cty.Value{key("ssh-ed25519 AAAA0000"), key("ssh-ed25519 AAAA0000")})}),
			"ssh-ed25519 AAAA0000", ""},
		"block set, two differ": {nested, obj(map[string]cty.Value{"login": cty.SetVal([]cty.Value{key("ssh-ed25519 AAAA0000"), key("ssh-ed25519 BBBB0000")})}), "",
			"holds 2 login blocks with different values for key"},
		"block list, one without": {nested, obj(map[string]cty.Value{"login": cty.ListVal([]cty.Value{key("ssh-ed25519 AAAA0000"), obj(map[string]cty.Value{"user": str("ops"), "key": cty.NullVal(cty.String)})})}), "",
			"different values for key"},
		"no block live": {nested, obj(map[string]cty.Value{"login": cty.ListValEmpty(key("").Type())}), "", ""},
		"two blocks down": {deep, obj(map[string]cty.Value{"profile": cty.ListVal([]cty.Value{obj(map[string]cty.Value{"login": cty.ListVal([]cty.Value{key("ssh-ed25519 AAAA0000")})})})}),
			"ssh-ed25519 AAAA0000", ""},
		"list of one in a block": {nestedSingle, obj(map[string]cty.Value{"net": cty.ListVal([]cty.Value{obj(map[string]cty.Value{"ranges": cty.SetVal([]cty.Value{str("10.0.0.0/16")})})})}),
			"10.0.0.0/16", ""},
		"converts to the declared type": {typed, obj(map[string]cty.Value{"size": str("3")}), "3", ""},
		"declared type refused":         {typed, obj(map[string]cty.Value{"size": str("large")}), "", "the variable is declared number"},
	} {
		t.Run(name, func(t *testing.T) {
			v := shapeRead(t, tc.c, tc.live)
			if v.Text() != tc.text {
				t.Errorf("Text() = %q, want %q", v.Text(), tc.text)
			}
			if tc.reason == "" && v.Reason != "" || !strings.Contains(v.Reason, tc.reason) {
				t.Errorf("Reason = %q, want %q", v.Reason, tc.reason)
			}
			if tc.reason != "" && v.Value != cty.NilVal {
				t.Errorf("a refusal carries a value")
			}
			if strings.Contains(v.Reason, "AAAA0000") || strings.Contains(v.Reason, "10.0.0.0") || strings.Contains(v.Reason, "large") {
				t.Errorf("the reason carries the value: %s", v.Reason)
			}
		})
	}

	// The read of a sensitive block keeps its sensitivity.
	v := shapeRead(t, nested, obj(map[string]cty.Value{"login": cty.ListVal([]cty.Value{key("ssh-ed25519 AAAA0000")}).Mark("sensitive")}))
	if !v.Value.IsMarked() || v.Text() != "ssh-ed25519 AAAA0000" {
		t.Errorf("sensitive block read = %#v", v.Value)
	}
}

// The configuration side: each shape gives its consumer, the variable's
// declared type and the place configuration spells it.
func TestVariableConsumers_listAndNestedShapes(t *testing.T) {
	dir := t.TempDir()
	src := `
variable "range" {}
variable "key" {}
variable "deep" {}
variable "meta" {}

resource "x_net" "n" {
  ranges = [var.range]
}
resource "x_group" "g" {
  login {
    user = "ops"
    key  = var.key
  }
  profile {
    login {
      key = var.deep
    }
  }
  lifecycle {
    ignore_changes = [tags]
  }
  connection {
    host = var.meta
  }
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	// The type as a loaded configuration carries it once decoded.
	mod := &configs.Module{SourceDir: dir, Variables: map[string]*configs.Variable{"range": {Name: "range", ConstraintType: cty.String}}}
	got, err := VariableConsumers(mod, map[string]bool{"range": true, "key": true, "deep": true, "meta": true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["meta"]; ok || len(got) != 3 {
		t.Fatalf("consumers = %+v", got)
	}
	r, k, d := got["range"][0], got["key"][0], got["deep"][0]
	if !r.Single || r.Where() != "ranges" || r.Type != cty.String {
		t.Errorf("range = %+v at %s", r, r.Where())
	}
	if k.Where() != "login.key" || d.Where() != "profile.login.key" {
		t.Errorf("key at %s, deep at %s", k.Where(), d.Where())
	}
}

// A secret read back through a list holding the variable alone, or through
// a nested block, stays marked sensitive however deep its mark sits in the
// read; a mark on another argument stays off it.
func TestLiveValues_sensitiveStaysMarked(t *testing.T) {
	res := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "x_thing", Name: "t"}
	secret := cty.StringVal("placeholder-secret").Mark(marks.Sensitive)
	obj := func(m map[string]cty.Value) cty.Value { return cty.ObjectVal(m) }
	single := VariableConsumer{Resource: res, Attribute: "keys", Single: true}
	nested := VariableConsumer{Resource: res, Blocks: []string{"login"}, Attribute: "key"}
	deep := VariableConsumer{Resource: res, Blocks: []string{"profile", "login"}, Attribute: "key"}
	plain := VariableConsumer{Resource: res, Attribute: "name"}
	login := func(key cty.Value) cty.Value {
		return obj(map[string]cty.Value{"user": cty.StringVal("ops"), "key": key})
	}

	for name, tc := range map[string]struct {
		c    VariableConsumer
		live cty.Value
		want bool
	}{
		"[var.x], the element marked":          {single, obj(map[string]cty.Value{"keys": cty.ListVal([]cty.Value{secret})}), true},
		"[var.x], a set, the element marked":   {single, obj(map[string]cty.Value{"keys": cty.SetVal([]cty.Value{secret})}), true},
		"[var.x], the list marked":             {single, obj(map[string]cty.Value{"keys": cty.ListVal([]cty.Value{cty.StringVal("placeholder-secret")}).Mark(marks.Sensitive)}), true},
		"nested block, the argument marked":    {nested, obj(map[string]cty.Value{"login": cty.ListVal([]cty.Value{login(secret)})}), true},
		"nested block held as one object":      {nested, obj(map[string]cty.Value{"login": login(secret)}), true},
		"two blocks down, the argument marked": {deep, obj(map[string]cty.Value{"profile": cty.ListVal([]cty.Value{obj(map[string]cty.Value{"login": cty.ListVal([]cty.Value{login(secret)})})})}), true},
		"another argument marked":              {plain, obj(map[string]cty.Value{"name": cty.StringVal("example"), "keys": cty.ListVal([]cty.Value{secret})}), false},
	} {
		t.Run(name, func(t *testing.T) {
			v := shapeRead(t, tc.c, tc.live)
			if v.Reason != "" || v.Value == cty.NilVal {
				t.Fatalf("read = %+v", v)
			}
			if got := marks.Contains(v.Value, marks.Sensitive); got != tc.want {
				t.Errorf("sensitive = %v, want %v (%#v)", got, tc.want, v.Value)
			}
			if tc.want && v.Text() != "placeholder-secret" {
				t.Errorf("Text() = %q", v.Text())
			}
		})
	}
}
