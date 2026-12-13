// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/jsonplan"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
)

// A type whose record holds secret material imports by the secret itself.
// The plan's importing id is never that secret; a plain type's is its id.
func TestJSONPlan_secretImportID(t *testing.T) {
	provider := addrs.NewDefaultProvider("random")
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":     {Type: cty.String, Computed: true},
		"result": {Type: cty.String, Computed: true, Sensitive: true},
	}}}
	schemas := &plugins.Schemas{Providers: map[addrs.Provider]providers.ProviderSchema{
		provider: {ResourceTypes: map[string]providers.Schema{"random_password": schema, "random_id": schema}},
	}}
	const secret = "Zq7Rk2mW9xTb"
	var srcs []*plans.ResourceInstanceChangeSrc
	for typeName, id := range map[string]string{"random_password": secret, "random_id": "OnqO9Q"} {
		addr := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: typeName, Name: "x"}.Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance)
		obj := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("none"), "result": cty.StringVal(id)})
		src, err := (&plans.ResourceInstanceChange{
			Addr: addr, PrevRunAddr: addr,
			ProviderAddr: addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: provider},
			Change:       plans.Change{Action: plans.NoOp, Before: obj, After: obj, Importing: &plans.Importing{ID: id}},
		}).Encode(&schema)
		if err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, src)
	}
	got, err := jsonplan.MarshalResourceChanges(srcs, schemas)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"random_password.x": "(sensitive value)", "random_id.x": "OnqO9Q"}
	for _, rc := range got {
		if rc.Change.Importing == nil || rc.Change.Importing.ID != want[rc.Address] {
			t.Errorf("%s importing = %+v, want id %q", rc.Address, rc.Change.Importing, want[rc.Address])
		}
	}
}
