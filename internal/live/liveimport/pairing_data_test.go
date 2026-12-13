// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"testing"

	"github.com/intentius/choudoufu/internal/live/dataread"
)

// The small Azure estate builds its storage account and Service Bus names
// from data.azurerm_client_config.current, which takes no argument.
// Identity resolution's probe does not demand it, so before pairing
// demanded its family's data sources itself nothing read it and both
// blocks were left to a hand answer. Now it is demanded and classified
// readable, and a data source whose argument reads a managed resource's
// computed attribute is demanded but refused, never read.
func TestPairingDataDemands_familyDataSourcesAreRead(t *testing.T) {
	cfg := azureConfig(t)
	if a := dataread.Analyze(context.Background(), cfg, dataread.Options{Schemas: azureEstateSchemas(t, cfg)}); !a.Empty() {
		t.Fatalf("the probe alone demands %d sources; this test's premise is that it demands none", len(a.Demanded()))
	}
	demand := PairingDataDemands(cfg, "azure")
	if len(demand) != 1 || demand[0].Resource.String() != "data.azurerm_client_config.current" {
		t.Fatalf("demands %+v, want data.azurerm_client_config.current alone", demand)
	}
	a := dataread.Analyze(context.Background(), cfg, dataread.Options{Schemas: azureEstateSchemas(t, cfg), Demand: asDemands(demand)})
	got := a.Demanded()
	if len(got) != 1 || !got[0].Eligible {
		t.Fatalf("demanded %+v, want the client config, readable", got)
	}

	k := readCloudflareKey(t)
	cf := cloudflareConfig(t, k, nil, `
data "cloudflare_zone" "late" {
  filter = { name = cloudflare_workers_script.api.etag }
}
`)
	if d := PairingDataDemands(cf, "azure"); len(d) != 0 {
		t.Errorf("an Azure listing demands %+v of a Cloudflare root, want none: only the family's own providers", d)
	}
	cd := PairingDataDemands(cf, "cloudflare")
	if len(cd) != 2 {
		t.Fatalf("demands %+v, want the two cloudflare_zone blocks", cd)
	}
	ca := dataread.Analyze(context.Background(), cf, dataread.Options{Demand: asDemands(cd)})
	for _, s := range ca.Demanded() {
		want := s.Resource.Name == "this"
		if s.Eligible != want {
			t.Errorf("%s: eligible %v, want %v (%s)", s.Resource, s.Eligible, want, s.ReasonDetail)
		}
	}
}

// asDemands converts pairing's sources into the demands dataread analyses,
// as internal/command does before reading them.
func asDemands(sources []PairingDataSource) []dataread.Demand {
	out := make([]dataread.Demand, len(sources))
	for i, s := range sources {
		out[i] = dataread.Demand(s)
	}
	return out
}
