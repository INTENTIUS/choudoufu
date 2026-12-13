// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package untag

import (
	"context"
	"fmt"

	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// ReleaseEstate removes this estate's ownership markers from every target
// that carries them: live-release's write. It is [Release] with a wider
// removal and a fixed guard. Each target is read, and only when its
// tofu-estate marker is exactly estate are the marker keys it carries
// ([markers.TagKeys], and on a manifest-shape object the address
// annotation) removed, all in one marker-only write planned and judged
// exactly as [Release]'s is. A target with no tofu-estate, or another
// estate's, is left as it is and reported with Carried false. Tags that are
// not markers are never touched, and nothing is destroyed or replaced.
//
// dryRun reads and plans each write and applies none.
//
// As with [Release], a failure on one target never stops the rest; the
// result has one outcome per target, in order. The diagnostics carry only
// what stops the whole batch (no estate, no provider, no schema); a
// per-target failure is an outcome with OK false, for the caller to report.
func ReleaseEstate(ctx context.Context, provider providers.Interface, cluster kubesweep.LabelReleaser, estate string, dryRun bool, targets []Target) (*Result, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	res := &Result{Key: markers.TagEstate}
	if len(targets) == 0 {
		return res, diags
	}
	if estate == "" {
		return res, diags.Append(tfdiags.Sourceless(tfdiags.Error,
			"No estate for the marker release",
			fmt.Sprintf("%d resource(s) were to be checked for this estate's markers, but no estate name was given, so this estate's markers cannot be told from another's. Nothing was changed. This is a bug.", len(targets))))
	}
	if provider == nil {
		return res, diags.Append(tfdiags.Sourceless(tfdiags.Error,
			"No provider for the marker release",
			fmt.Sprintf("%d resource(s) were to be checked for estate %q's markers, but there is no configured provider to read them through. Nothing was changed.", len(targets), estate)))
	}
	schemaResp := provider.GetProviderSchema(ctx)
	if schemaResp.Diagnostics.HasErrors() {
		return res, diags.Append(tfdiags.Sourceless(tfdiags.Error,
			"Provider schema unavailable for the marker release",
			fmt.Sprintf("The provider failed to serve its schema, so none of the %d resource(s) could be checked for estate %q's markers: %s. Nothing was changed.", len(targets), estate, schemaResp.Diagnostics.Err())))
	}

	sp := spec{
		guardKey:     markers.TagEstate,
		guardValue:   estate,
		keys:         markers.TagKeys(),
		dryRun:       dryRun,
		requireGuard: true,
	}
	for _, t := range targets {
		res.Outcomes = append(res.Outcomes, releaseOne(ctx, provider, cluster, schemaResp.ResourceTypes, sp, t))
	}
	return res, diags
}
