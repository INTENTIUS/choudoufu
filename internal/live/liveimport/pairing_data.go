// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"slices"
	"sort"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

// PairingDataSource is one data block [PairingDataDemands] asks to have
// read. Its fields are dataread.Demand's, so a caller converts it with
// dataread.Demand(s). liveimport does not import dataread: dataread imports
// internal/live/lint, whose admission-route test imports liveimport, and Go
// refuses that cycle in the test build.
type PairingDataSource struct {
	Module   addrs.Module
	Resource addrs.Resource
	NeededBy string
}

// PairingDataDemands is every data source pairing with a listing of
// inventory asks to have read before it renders ids: each data block, in
// any module, of one of the listing family's own providers, declared with
// no count or for_each. An id is often built from one (a name suffix from
// data.azurerm_client_config's subscription_id) that identity resolution's
// own probe does not demand. Whether each can be read before the plan (its
// arguments known, its provider in the run) is dataread.Analyze's
// classification, as for every other demand; a read is a provider's read of
// its own data source, and pairing reads no other provider's.
func PairingDataDemands(cfg *configs.Config, inventory string) []PairingDataSource {
	fam, ok := listingFamilyOf(inventory)
	if !ok || cfg == nil {
		return nil
	}
	var out []PairingDataSource
	cfg.DeepEach(func(c *configs.Config) {
		if c.Module == nil {
			return
		}
		for _, rc := range c.Module.DataResources {
			if rc.Count != nil || rc.ForEach != nil {
				continue
			}
			p := c.Module.ProviderForLocalConfig(rc.ProviderConfigAddr())
			if !slices.Contains(fam.family.ProviderTypes(), p.Type) {
				continue
			}
			out = append(out, PairingDataSource{
				Module:   c.Path,
				Resource: rc.Addr(),
				NeededBy: fmt.Sprintf("the ids live-import pairs with a listing of %s", fam.listingOf),
			})
		}
	})
	sort.Slice(out, func(i, j int) bool {
		return out[i].Module.String()+out[i].Resource.String() < out[j].Module.String()+out[j].Resource.String()
	})
	return out
}
