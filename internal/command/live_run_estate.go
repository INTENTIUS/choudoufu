// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"

	"github.com/hashicorp/hcl/v2"

	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// The -estate flag on plan and apply names the estate of a live root whose
// live block or estate.chdf.hcl declares none. A hosted platform can run one
// directory as several workspaces, each with its own state; under live
// markers each of those is an estate, and the run says which. The
// configuration still holds the record_store and the policy; only the name
// comes from the command line.
//
// The name goes in at the configuration loader ([Meta.useRunEstate]), so
// every load of the root's live configuration in this process carries it,
// exactly as if it had been written there: the marker writer, the record
// store's key prefix, discovery, the outputs record, the "Records:" line and
// a saved plan all read the one name. A configuration that declares an
// estate keeps it, and [liveRunEstateCheck] refuses a flag that names
// another, which is what live-plan's -estate refusal has always meant.

// summaryRunEstateConflict is the refusal for a flag that names an estate the
// configuration does not. It is the wording live-plan's -estate refusal has
// always used.
const summaryRunEstateConflict = "Estate named by both the live block and -estate"

// useRunEstate hands -estate to the configuration loader, for the root module
// of this run's working directory. An empty name changes nothing.
func (m *Meta) useRunEstate(name string) {
	if name == "" {
		return
	}
	m.configLoader().SetRunEstate(m.WorkingDir.NormalizePath("."), name)
}

// liveRunEstateCheck says whether name, given with -estate (or recorded in a
// saved plan, when from says so), can be this run's estate under settings,
// the root's live configuration as [Meta.liveSettings] loaded it after
// [Meta.useRunEstate].
//
// No name is always fine. A name must match the marker grammar. It needs a
// live block or sidecar on the root itself: with none there is no live run
// for it to name (live-plan's -estate covers a configuration with no live
// block), and a root that composes several estates names each in its child
// module's live block. A configuration that declares its estate keeps it:
// the same name is accepted and another is refused.
func liveRunEstateCheck(settings *configs.Live, name, from string) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if name == "" {
		return diags
	}
	if !discovery.ValidEstateName(name) {
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid estate name",
			fmt.Sprintf("%s names estate %q, which does not match the tofu-estate marker grammar in live/MARKERS.md: a lowercase letter followed by lowercase letters, digits or hyphens, at most 128 characters.", from, name),
		))
	}
	if settings == nil {
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"-estate needs a live block",
			fmt.Sprintf("%s names the estate of a root under live resource markers, and this configuration has no live block and no %s file. \"choudoufu live-plan -estate=%s\" plans a configuration with no live block against an estate's markers.", from, configs.LiveSidecarFilename, name),
		))
	}
	if settings.IsComposed() {
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"-estate names one estate",
			fmt.Sprintf("This root composes the estates its child modules' live blocks name, so there is no one estate for %s to name. Name each estate in its module's live block or %s file.", from, configs.LiveSidecarFilename),
		))
	}
	if settings.EstateSet && !settings.EstateFromRun && settings.Estate != name {
		return diags.Append(&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  summaryRunEstateConflict,
			Detail:   fmt.Sprintf("This configuration names its estate %q, and %s names %q. A configuration that declares its estate keeps it; %s names the estate only of a root that declares none. Remove the flag, or the estate argument if this directory runs as several instances.", settings.Estate, from, name, from),
			Subject:  settings.EstateRange.Ptr(),
		})
	}
	return diags
}

// liveRunEstateTags is the other half of "the configuration declares an
// estate": resources that stamp a tofu-estate tag of their own. found is
// what they stamp ([liveEstateFromConfig]); a run whose estate -estate named
// cannot write markers for one estate on resources that declare another.
func liveRunEstateTags(name string, found []string) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	for _, f := range found {
		if f != name {
			return diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				summaryRunEstateConflict,
				fmt.Sprintf("Resources in this configuration stamp %s = %q, and -estate names %q. A configuration that stamps its estate keeps it. Remove the flag, or the tag if this directory runs as several instances.", discovery.TagEstate, f, name),
			))
		}
	}
	return diags
}

// liveEstateFromRun reports whether estate is the name -estate gave config's
// root for this run, rather than one its configuration declares.
func liveEstateFromRun(config *configs.Config, estate string) bool {
	if config == nil || config.Module == nil || config.Module.Live == nil {
		return false
	}
	live := config.Module.Live
	return live.EstateFromRun && live.Estate == estate
}

// liveImportRunEstate is -estate on live-import, by the rule plan and apply
// follow: the name goes in at the loader ([Meta.useRunEstate], called before
// the configuration is loaded), a configuration that declares its estate
// keeps it and a flag naming another is refused, and a name -estate gives a
// root that declares none must agree with the tofu-estate tags its resources
// stamp. Whatever live-import then writes (tags, records, a pairs file's
// classification) is for the estate this root's plans run under.
//
// One difference from plan: a root with no live block still takes -estate
// here, as live-import always has, because adopting a root is how it comes
// under live markers. Its tofu-estate tags are checked all the same.
func liveImportRunEstate(ctx context.Context, config *configs.Config, estate string) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if estate == "" || config == nil {
		return diags
	}
	if config.Module != nil && config.Module.Live != nil {
		return liveCheckRunEstate(ctx, config, estate)
	}
	if !discovery.ValidEstateName(estate) {
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid estate name",
			fmt.Sprintf("-estate names estate %q, which does not match the tofu-estate marker grammar in live/MARKERS.md: a lowercase letter followed by lowercase letters, digits or hyphens, at most 128 characters.", estate),
		))
	}
	found, foundDiags := liveEstateFromConfig(ctx, config)
	diags = diags.Append(foundDiags)
	return diags.Append(liveRunEstateTags(estate, found))
}
