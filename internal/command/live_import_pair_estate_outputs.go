// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	terraformProvider "github.com/intentius/choudoufu/internal/builtin/providers/tf"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// pairOpenEstateOutputs opens this command's terraform_estate_outputs
// holder for live-import -pair-out, from the record store the folder's live
// block (estate.chdf.hcl) names: the store a plan of the folder reads the
// same blocks from, read through the same reader
// ([projection.ReadEstateOutputs]). Pairing writes nothing, so the store is
// opened without its provisioning handshake ([projection.NewOutputsReadStore])
// and only another estate's published outputs are read from it.
//
// A configuration that declares no terraform_estate_outputs block opens
// nothing. One with no live block leaves the holder closed, and the builtin
// provider's "Estate outputs need a live block" stands; [pairingDataWaits]
// turns that into the reason an unrendered id gives. A store that cannot be
// opened is no refusal either: every read then says why, and so does the
// reason.
func (c *LiveImportCommand) pairOpenEstateOutputs(ctx context.Context, cfg *configs.Config, estate string) {
	if cfg == nil || cfg.Module == nil || cfg.Module.Live == nil || cfg.Module.Live.RecordStore == nil || !configReadsEstateOutputs(cfg) {
		return
	}
	live := cfg.Module.Live
	store, err := projection.NewOutputsReadStore(ctx, live.RecordStore, live.Retry, estate, ".")
	unavailable := ""
	if err != nil {
		log.Printf("[TRACE] live-import: pairing could not open the record store for estate outputs: %s", err)
		store = nil
		unavailable = fmt.Sprintf("this pairing could not open the live block's record_store %q: %s", live.RecordStore.Type, err)
	}
	c.liveEstateOutputs().open(store, live.RecordStore, estate, unavailable)
}

// pairingDataWaits is [liveimport.PairingRequest.DataWaits] for the
// terraform_estate_outputs blocks the data reads did not answer: for each,
// the sentence an unrendered id that reads it gives. An output the other
// estate has not published waits for it by name; a folder with no live
// block names the file that supplies the record store; any other failure
// gives the store's own words. A value is never part of a reason.
func (c *LiveImportCommand) pairingDataWaits(ctx context.Context, cfg *configs.Config, dataResults map[string]cty.Value) map[string]string {
	if cfg == nil || !configReadsEstateOutputs(cfg) {
		return nil
	}
	answered := map[string]bool{}
	for k := range dataResults {
		if addr, diags := addrs.ParseAbsResourceInstanceStr(k); !diags.HasErrors() {
			answered[addr.ConfigResource().String()] = true
		}
	}
	hasLive := cfg.Module != nil && cfg.Module.Live != nil
	waits := map[string]string{}
	cfg.DeepEach(func(mc *configs.Config) {
		if mc.Module == nil {
			return
		}
		for _, rc := range mc.Module.DataResources {
			if rc.Type != terraformProvider.EstateOutputsTypeName || mc.Module.ProviderForLocalConfig(rc.ProviderConfigAddr()) != addrs.NewBuiltInProvider("terraform") {
				continue
			}
			key := addrs.ConfigResource{Module: mc.Path, Resource: rc.Addr()}.String()
			if answered[key] {
				continue
			}
			estate, names := estateOutputsBlockArgs(rc)
			if w := c.estateOutputsWait(ctx, key, estate, names, hasLive); w != "" {
				waits[key] = w
			}
		}
	})
	if len(waits) == 0 {
		return nil
	}
	return waits
}

// estateOutputsWait is one block's sentence for [pairingDataWaits].
func (c *LiveImportCommand) estateOutputsWait(ctx context.Context, block, estate string, names []string, hasLive bool) string {
	if !hasLive {
		return fmt.Sprintf("Its import id reads %s, another estate's published outputs, which live-import reads from the record store the folder's live block names. This folder has none: an estate.chdf.hcl in it with the estate's name and the record_store block the other estate publishes to lets the next pairing read them.", block)
	}
	if estate == "" || len(names) == 0 {
		return ""
	}
	holder := c.liveEstateOutputs()
	var waiting []string
	for _, name := range names {
		_, diags := holder.ReadEstateOutputs(ctx, estate, []string{name})
		if !diags.HasErrors() {
			continue
		}
		if diagsHaveSummary(diags, projection.SummaryEstateOutputNotRecorded) {
			waiting = append(waiting, name)
			continue
		}
		for _, d := range diags {
			if d.Severity() == tfdiags.Error {
				return fmt.Sprintf("Its import id reads %s, and %s's outputs could not be read: %s", block, estate, d.Description().Detail)
			}
		}
	}
	if len(waiting) == 0 {
		return ""
	}
	outputs := make([]string, len(waiting))
	for i, n := range waiting {
		outputs[i] = fmt.Sprintf("output %s", n)
	}
	return fmt.Sprintf("Its import id waits for %s's %s to be published (%s reads %s from the record store). The next pairing after %s's apply publishes it renders the id.",
		estate, strings.Join(outputs, " and "), block, plural(len(waiting), "it", "them"), estate)
}

// estateOutputsBlockArgs is a terraform_estate_outputs block's estate and
// names, when each is a constant. Either is empty otherwise.
func estateOutputsBlockArgs(rc *configs.Resource) (string, []string) {
	attrs, diags := rc.Config.JustAttributes()
	if diags.HasErrors() {
		return "", nil
	}
	var estate string
	if a, ok := attrs["estate"]; ok {
		if v, d := a.Expr.Value(nil); !d.HasErrors() && v.Type() == cty.String && v.IsKnown() && !v.IsNull() {
			estate = v.AsString()
		}
	}
	var names []string
	if a, ok := attrs["names"]; ok {
		if v, d := a.Expr.Value(nil); !d.HasErrors() && v.IsWhollyKnown() && !v.IsNull() && v.CanIterateElements() {
			for it := v.ElementIterator(); it.Next(); {
				_, e := it.Element()
				if e.Type() == cty.String {
					names = append(names, e.AsString())
				}
			}
		}
	}
	sort.Strings(names)
	return estate, names
}
