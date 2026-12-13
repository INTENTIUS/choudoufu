// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package substrate

import (
	"fmt"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/providers"
)

// Cloudflare is the cloudflare/cloudflare family: a record-only family. No
// Cloudflare object carries a marker this fork writes. Most kinds have no
// tags at all, DNS record tags are refused on the Free plan (error 9300, a
// quota of 0, measured 2026-12-13), and the few that have a field a marker
// could sit in (a service token's tags, a DNS record's comment, a list's
// description, a KV key's metadata) are each the configuration's own
// argument. So every Cloudflare instance's identity is held by the estate's
// record, and nothing is written onto the object: not at create, not at
// adoption, not after.
//
// Before this family, cloudflare was a provider no family claimed, and the
// compatible default asked the AWS shape of its schemas: a service token's
// settable tags map read as a tag surface, so a plan stamped tofu-estate
// into it and live-import adopted it with a tags-only write.
var Cloudflare Substrate = cloudflare{}

type cloudflare struct{}

func (cloudflare) Name() string { return "cloudflare" }

func (cloudflare) ProviderTypes() []string { return []string{"cloudflare"} }

// Inventory: one list call per kind under an account and its zones (chant's
// Cloudflare lister); the scope is the account id.
func (cloudflare) Inventory() string { return "cloudflare" }

// Surfaces: none ([RecordOnly]).
func (cloudflare) Surfaces() []markers.Surface { return nil }

func (cloudflare) SurfaceOf(*configschema.Block) (markers.Surface, bool) { return "", false }

func (cloudflare) MarkersOf(markers.Surface, cty.Value) (map[string]string, bool) {
	return nil, false
}

func (cloudflare) Writes(markers.Surface) Writes { return Writes{} }

// CarriesAddress is false: nothing is carried on the object, the address
// included. The record holds it.
func (cloudflare) CarriesAddress() bool { return false }

func (cloudflare) AddressInMarkers() bool { return false }

func (cloudflare) AddressCarrier(markers.Surface) (key, noun string) { return "", "" }

// SweepRecordOnly: a family whose objects carry no marker has nothing a
// sweep could list them by. Its pass lists nothing, and a deleted block is
// found by the estate's record, as an untaggable type's always is.
const SweepRecordOnly Sweep = "record-only"

func (cloudflare) Sweep() Sweep { return SweepRecordOnly }

func (cloudflare) SweepFindsUnadmitted() bool { return false }

// MarkerOutlivesObject is false: there is no marker to outlive anything.
func (cloudflare) MarkerOutlivesObject() bool { return false }

// Unrecorded is [UnrecordedCreates], what a provider no family claimed got
// before this family existed. Whether a create at a held identity collides
// is per kind on Cloudflare (two DNS records may share a name and type; a
// queue name is unique in its account) and is not measured yet.
func (cloudflare) Unrecorded(string) Unrecorded { return UnrecordedCreates }

func (cloudflare) NewSweeper(cty.Value, bool) (Sweeper, error) { return nil, nil }

// SynthesizeIdentity claims nothing: cloudflare/cloudflare 5.30.0 serves no
// resource identity schema, and which source admits its types is not ruled.
func (cloudflare) SynthesizeIdentity(string, providers.Schema) (SynthesizedIdentity, bool) {
	return SynthesizedIdentity{}, false
}

func (cloudflare) CreateCollidesOnKey(markers.Surface) bool { return false }

func (cloudflare) CreateOverwritesAtKey(markers.Surface) bool { return false }

func (cloudflare) CarrierPhrase(markers.Surface) string { return "" }

func (cloudflare) NotACarrier(_ *configschema.Block, typeName string) string {
	return fmt.Sprintf("%s is a Cloudflare type, and Cloudflare objects carry no ownership marker this estate writes: the estate's record holds its identity.", typeName)
}

func (cloudflare) MarkerWriter() Write { return WriteNeverNeeded }

func (cloudflare) PostCreateNeeded(markers.Surface, Created, Facts) (string, bool) {
	return "", false
}

func (cloudflare) ManualMarkFix(_ Created, want map[string]string, _ Facts) string {
	return genericMarkFix(want)
}

func (cloudflare) CreatedObject(created Created) string { return idPhrase(created.Object) }

func (cloudflare) CarrierPaths(markers.Surface) []cty.Path { return nil }

func (cloudflare) MarkerNoun(markers.Surface) string { return "" }

func (cloudflare) ControllerHeld(HoldEvidence) (Hold, bool) { return Hold{}, false }

func (cloudflare) HoldRecognition() HoldRecognition {
	return HoldRecognition{
		Mechanism: "the listing's platform-made fact: chant's lister marks what Cloudflare made itself (a managed ruleset, the DNS record a custom domain adds), and pairing leaves those objects to Cloudflare",
		Keys:      []string{"listedFacts.platformMade"},
	}
}

// RecordOnly is why the family carries no marker surface.
func (cloudflare) RecordOnly() string {
	return "Cloudflare objects carry no ownership marker this fork writes; every instance's identity is held by the estate's record"
}

// recordOnly is a family that carries no marker surface at all, and says
// why. Its types are all untaggable, and live-import migrates them the way
// an untaggable type is migrated: identity into the record store, nothing
// written onto the object.
type recordOnly interface {
	RecordOnly() string
}

// RecordOnly is why providerType's family carries no marker surface, and
// false for a family that carries one or a provider no family claims.
func RecordOnly(providerType string) (string, bool) {
	s, ok := ForProvider(providerType)
	if !ok {
		return "", false
	}
	r, ok := s.(recordOnly)
	if !ok {
		return "", false
	}
	return r.RecordOnly(), true
}
