// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import (
	"context"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/providers"
)

// residue_cochange.go: a marker write's proven co-change is added to the
// residue record and nothing wider is, and a later migrate's classification
// of the same instance keeps it.

func coChangeResidueSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":       {Type: cty.String, Computed: true},
		"filename": {Type: cty.String, Optional: true},
		"flag":     {Type: cty.Bool, Optional: true, Computed: true},
		"secret":   {Type: cty.String, Optional: true, Computed: true, Sensitive: true},
		"labels":   {Type: cty.Map(cty.String), Optional: true},
	}}}
}

func coChangeResidueObject(filename, flag, secret cty.Value) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"id":       cty.StringVal("example-id"),
		"filename": filename,
		"flag":     flag,
		"secret":   secret,
		"labels":   cty.MapVal(map[string]cty.Value{"tofu-estate": cty.StringVal("example")}),
	})
}

// coChangeStateOnlyRead reads the identity and labels from the cloud and
// every other argument from the prior, as a provider does for arguments it
// keeps only in state.
func coChangeStateOnlyRead(prior cty.Value) (cty.Value, error) {
	vals := prior.AsValueMap()
	vals["id"] = cty.StringVal("example-id")
	vals["labels"] = cty.MapVal(map[string]cty.Value{"tofu-estate": cty.StringVal("example")})
	return cty.ObjectVal(vals), nil
}

func TestRecordCoChangeResidue_recordsTheProvenSetOnly(t *testing.T) {
	ctx := context.Background()
	store := NewRecordEnvelopeStore(localHintStore(t), RecordKeyPrefix("example"))
	addr := locatedTestAddr(t, "example_thing", "a")
	provider := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("example")}
	written := coChangeResidueObject(cty.StringVal("a.zip"), cty.True, cty.StringVal("example"))

	// labels is a map, secret is sensitive, id is the identity: none is
	// recorded whatever the caller names.
	got, err := RecordCoChangeResidue(ctx, store, addr, provider, coChangeResidueSchema(), written, []string{"flag", "secret", "labels", "id"}, strict.Store, cty.NilVal)
	if err != nil {
		t.Fatalf("RecordCoChangeResidue: %s", err)
	}
	if len(got) != 1 || got[0] != "flag" {
		t.Fatalf("recorded %v, want [flag]", got)
	}
	attrs, version, _, _, err := store.GetResidueFresh(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	if len(attrs) != 1 || !attrs["flag"].RawEquals(cty.True) {
		t.Fatalf("residue = %#v, want flag = true alone", attrs)
	}

	// The same value again records nothing and leaves the record alone.
	got, err = RecordCoChangeResidue(ctx, store, addr, provider, coChangeResidueSchema(), written, []string{"flag"}, strict.Store, cty.NilVal)
	if err != nil || len(got) != 0 {
		t.Fatalf("second call recorded %v (%v), want nothing", got, err)
	}
	if _, v2, _, _, _ := store.GetResidueFresh(ctx, addr); v2 != version {
		t.Errorf("version moved from %q to %q on a call with nothing new", version, v2)
	}
}

// After a marker write recorded flag, a later live-import run classifies
// the instance again from an import read that knows nothing of flag. The
// classification replaces the residue record and keeps flag.
func TestRecordResidueForInstance_keepsACoChangeTheReadDoesNotKnow(t *testing.T) {
	ctx := context.Background()
	store := NewRecordEnvelopeStore(localHintStore(t), RecordKeyPrefix("example"))
	addr := locatedTestAddr(t, "example_thing", "a")
	provider := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("example")}
	schema := coChangeResidueSchema()

	if _, err := RecordCoChangeResidue(ctx, store, addr, provider, schema, coChangeResidueObject(cty.StringVal("a.zip"), cty.True, cty.NullVal(cty.String)), []string{"flag"}, strict.Store, cty.NilVal); err != nil {
		t.Fatalf("RecordCoChangeResidue: %s", err)
	}

	applied := coChangeResidueObject(cty.StringVal("a.zip"), cty.NullVal(cty.Bool), cty.NullVal(cty.String))
	recorded, err := RecordResidueForInstance(ctx, store, addr, provider, schema, applied, strict.Store, coChangeStateOnlyRead, cty.NilVal, nil, nil)
	if err != nil || !recorded {
		t.Fatalf("RecordResidueForInstance: recorded %v, %v; want the filename classified", recorded, err)
	}
	attrs, _, _, _, err := store.GetResidueFresh(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	if !attrs["filename"].RawEquals(cty.StringVal("a.zip")) || !attrs["flag"].RawEquals(cty.True) || len(attrs) != 2 {
		t.Errorf("residue = %#v, want filename from the classification and flag kept", attrs)
	}

	// An applied value that does know flag is the classification's to
	// answer: here the provider reads it, so it is dropped.
	known := coChangeResidueObject(cty.StringVal("a.zip"), cty.False, cty.NullVal(cty.String))
	readsFlag := func(prior cty.Value) (cty.Value, error) {
		v, _ := coChangeStateOnlyRead(prior)
		vals := v.AsValueMap()
		vals["flag"] = cty.False
		return cty.ObjectVal(vals), nil
	}
	if _, err := RecordResidueForInstance(ctx, store, addr, provider, schema, known, strict.Store, readsFlag, cty.NilVal, nil, nil); err != nil {
		t.Fatal(err)
	}
	attrs, _, _, _, _ = store.GetResidueFresh(ctx, addr)
	if _, ok := attrs["flag"]; ok {
		t.Errorf("residue = %#v, want flag dropped once the applied value knows it", attrs)
	}
}
