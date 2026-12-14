// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package substrate is the contract GitHub issue #1118 asks for between
// this fork's live path and a provider family: one [Substrate] value per
// family (AWS, Kubernetes) that answers which marker surface a schema
// carries, how the marker is read off a live or planned object, how it is
// written, and which sweep client the family's provider block builds.
//
// Before it, those answers were three dispatches that each asked the
// internal/live/markers predicates on their own: the projection's ownership
// read (markerSurfaceOf and markersOf), live-mv's surfaceOf, and
// live-import's ratifyOne carriers. Each was found missing a surface after
// the unit that should have covered it had merged (#1108, #1104, #1109).
// They now ask this package, and this package is the one place a new
// surface has to be taught. The completeness guard in
// internal/live/markers/seams_test.go measures the functions here the same
// way it measures every other seam, so a fourth surface fails every
// dispatch below until it is handled.
//
// It is an extraction: every answer here is the answer the dispatch it
// replaced gave. GitHub issue #1589: the projection's ownership read used to
// ask a looser tag question than [SurfaceOf] (markers.HasTagsAttribute (since deleted)),
// kept apart in case the two ever disagreed on a real AWS or Kubernetes
// type. The 2026-09-26 decision package measured the disagreement empty at
// every pinned provider version, so the ownership read now asks [SurfaceOf]
// like every other caller and the second question is gone.
package substrate

import (
	"fmt"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// Write is how a marker reaches a live object.
type Write string

const (
	// WriteInCreate: the marker rides in the create call's own arguments,
	// put there by the node-path stamp (internal/live/projection).
	WriteInCreate Write = "in-create"

	// WriteTagsPlan: a plan-then-apply through the provider that changes
	// the tags map and nothing else, refused if it would change anything
	// more (internal/live/liveimport's tags.go, internal/live/mv's
	// rewrite.go).
	WriteTagsPlan Write = "tags-only-plan"

	// WriteLabelsPlan: the same, confined to metadata[0].labels
	// ([markers.WithLabels]; liveimport's labels.go, mv's label.go).
	WriteLabelsPlan Write = "labels-only-plan"

	// WriteAPIPatch: one merge patch of the label straight to the API
	// server under the caller's own credential, sent first with
	// dryRun=All and refused if the answer changes anything beyond the
	// labels (kubesweep.LabelPatcher; liveimport's manifest.go, ruled on
	// #1109 and #1104).
	WriteAPIPatch Write = "api-patch"
)

// Writes is how one surface's marker is written, by occasion.
type Writes struct {
	// Create is a resource this run creates.
	Create Write
	// Adopt is an existing object a migration (live-import -approve) or a
	// move between estates (live-mv -from-estate) marks.
	Adopt Write
	// PostCreate is a resource this run creates whose create call cannot
	// carry the marker, so it is written onto the object once the create
	// returns (GitHub issue #1587, [WriteTaggingAPI], [WriteNeverNeeded]).
	PostCreate Write
}

// Sweep is which estate-sweep client a family's provider block builds.
type Sweep string

const (
	// SweepTaggingIndex is the AWS sweep: the discovery legs (the
	// Resource Groups Tagging API index, the provider's own list
	// resources, Cloud Control, direct reads), all driven through the
	// configured provider itself, so no client is built from the block.
	SweepTaggingIndex Sweep = "tagging-index"

	// SweepLabelList is the Kubernetes sweep: one label-selected list per
	// served kind, through a cluster client built from the provider
	// block's own connection arguments (Substrate.NewSweeper).
	SweepLabelList Sweep = "label-list"
)

// Substrate is one provider family's answers. There is one value per
// family ([AWS], [Kubernetes]), each in its own file, and the package-level
// functions below dispatch over [All]. A family answers only for its own
// surfaces; the dispatch is what answers for a schema or a surface whose
// family is not yet known.
//
// The split is also what keeps the completeness guard
// (internal/live/markers/seams_test.go) able to see the callers. The guard
// credits a caller in another package with the surfaces a callee references
// itself, and the dispatch functions here reference none: they reach the
// markers predicates only through the family methods. So a caller that
// asks [SurfaceOf] and then acts per surface handles exactly the
// [markers.Surface] constants it names, and one that forgets a surface is
// red.
type Substrate interface {
	// Name is the family's name. It is one of [Substrate.ProviderTypes],
	// and the key a family's entry in [Facts] is filed under.
	Name() string

	// ProviderTypes are the provider type names [ForProvider] matches to
	// this family: ["aws"] and ["kubernetes"], or more than one where a
	// family is served by two providers that share its types, such as
	// google and google-beta, whose blocks keep the same identity when they
	// switch between the two. No type name belongs to two families
	// (TestEverySubstrateAnswersEveryQuestion).
	ProviderTypes() []string

	// Inventory is the name a cloud listing of this family's objects
	// declares as its scope's substrate (chant's index scope vocabulary:
	// aws, azure, gcp, kubernetes), the inventory API it was read from.
	// No two families share one ([ForInventory]).
	Inventory() string

	// Surfaces are the marker surfaces this family's types carry. No
	// surface belongs to two families.
	Surfaces() []markers.Surface

	// SurfaceOf is the surface a resource type's schema carries when it is
	// one of this family's, read off the schema and never off the type
	// name.
	SurfaceOf(block *configschema.Block) (markers.Surface, bool)

	// MarkersOf reads the marker map off an object from wherever surface,
	// one of this family's, keeps it.
	MarkersOf(surface markers.Surface, obj cty.Value) (map[string]string, bool)

	// Writes is how surface's marker, one of this family's, is written.
	Writes(surface markers.Surface) Writes

	// CarriesAddress is whether this family's objects carry the block
	// address beside tofu-estate, so that the sweep can bind a live object
	// back to the block that made it: the AWS tofu-address tag, or the
	// Kubernetes address annotation (GitHub issues #1639 to #1641). Where
	// the address sits is [Substrate.AddressInMarkers]'s question.
	CarriesAddress() bool

	// Sweep is which sweep client the family's provider block builds.
	Sweep() Sweep

	// SweepFindsUnadmitted is whether the family's sweep finds its objects
	// independently of internal/live/identity's admission table, drawing
	// its universe from the provider and the service rather than from the
	// table's rows, so a type with no row is still found once its last
	// block is removed ([Sweeps], GitHub issue #1742).
	SweepFindsUnadmitted() bool

	// MarkerOutlivesObject is whether a deleted object's marker can still
	// be listed after the object is gone, which is the only thing a record
	// tombstone is for (internal/live/projection's tombstoneFields): AWS's
	// tagging index lists a terminated instance's tags for a while. On a
	// family whose marker is a field of the object it is false, a tombstone
	// has no reader, and a destroy deletes the record instead (GitHub issue
	// #1883; live/MARKERS.md's record table).
	MarkerOutlivesObject() bool

	// Unrecorded is what a declared instance of typeName, one of this
	// family's markerless types (no surface at all), means when a record
	// store is in play, it holds no record for the instance, and an object
	// is live at the identity its configuration computes ([Unrecorded], the
	// maintainer's ruling of 2026-10-20). It is per type because whether a
	// create at a held identity collides is: enabling a google project
	// service that is already enabled succeeds, creating a firewall whose
	// name is taken does not. A family answers from its own facts about the
	// type, never from a list in a caller.
	Unrecorded(typeName string) Unrecorded

	// NewSweeper builds the family's estate-sweep client from its provider
	// block's evaluated configuration (ok false when the run holds none):
	// nil with no error for a family whose sweep runs through the
	// configured provider itself ([SweepTaggingIndex]), and the error for a
	// block the client cannot be built from. The client is a [Sweeper],
	// never a family's concrete type (GitHub issue #1580).
	NewSweeper(providerConfig cty.Value, ok bool) (Sweeper, error)

	// --- Admission (GitHub issue #1586; see identity.go) ---

	// SynthesizeIdentity is how this family's schema identifies an
	// instance of a type the ratified table does not cover, or false when
	// the schema is not one of this family's shapes. Asked in [All]'s
	// order by internal/live/identity's synthesizeTypeIdentity, and the
	// first family to answer decides.
	SynthesizeIdentity(typeName string, schema providers.Schema) (SynthesizedIdentity, bool)

	// surfaceWording is GitHub issue #1584's block, below.
	surfaceWording

	// markerWriting is GitHub issue #1587's block, below.
	markerWriting

	// postCreateNeed is GitHub issue #1642's block, below.
	postCreateNeed
	// postCreateFix is GitHub issue #1653's block, below.
	postCreateFix
	// createdPhrase is GitHub issue #1708's block, below.
	createdPhrase
	// markerCarrier is GitHub issue #1649's block, below.
	markerCarrier

	// addressCarrier is GitHub issue #1641's block, below.
	addressCarrier

	// controllerHolding is GitHub issue #1706's block, below.
	controllerHolding
}

// All is every family, in the order an ordered question asks them.
//
// AWS is last, and that is load-bearing for [Substrate.SynthesizeIdentity]
// (GitHub issue #1586): the AWS answer is the identity-schema route, which
// claims every type, so a family with a convention of its own has to be
// asked before it. TestTheCatchAllFamilyIsLast holds it (GitHub issue
// #1742). The surface questions are asked of the provider's own family
// ([SurfaceOf]), so for a claimed provider the order does not decide them.
var All = []Substrate{Kubernetes, Azure, Google, Cloudflare, AWS}

// ForProvider is the family a provider type name belongs to ("aws",
// "kubernetes"): the one whose [Substrate.ProviderTypes] lists it. It
// matches the type name alone, which is what every provider-family check
// it replaced asked.
func ForProvider(providerType string) (Substrate, bool) {
	for _, s := range All {
		for _, name := range s.ProviderTypes() {
			if name == providerType {
				return s, true
			}
		}
	}
	return nil, false
}

// ForInventory is the family whose objects a cloud listing of inventory
// name holds: the one whose [Substrate.Inventory] it is.
func ForInventory(name string) (Substrate, bool) {
	for _, s := range All {
		if s.Inventory() == name {
			return s, true
		}
	}
	return nil, false
}

// Sweeps reports whether providerType names a family whose own sweep leg
// finds its objects independently of internal/live/identity's admission
// table (GitHub issue #1581): a type belonging to such a family needs no
// row there to be found again once its last block is removed.
//
// It is the family's [Substrate.SweepFindsUnadmitted] (GitHub issue
// #1742: it used to compare the sweep kind to [SweepLabelList], which a
// third family's own sweep could never answer). Kubernetes qualifies: its
// leg lists every kind the cluster serves and joins the result against the
// estate's objects. Azure answers true from its Resource Graph sweep's
// design ([azure.SweepFindsUnadmitted]); until that leg is built, the
// plan's NO_SWEEP_LEG gap names the family instead. GCP's Asset Inventory
// leg sees every labelled asset type but plans no removal and cannot see an
// unlabelled type, so it answers false and its deleted blocks are the record
// leg's (GitHub issue #2134). AWS's own sweep ([SweepTaggingIndex]) is
// the admission table read a different way, so a type with no row gets
// nothing extra from it, and neither does an unregistered provider
// ForProvider does not recognise at all.
//
// This is the question [internal/live/identity]'s no-orphan-recovery
// warning needs, and it is asked by provider - the resource's own resolved
// provider configuration, never by a type's schema shape. A type can share
// a Kubernetes-shaped schema (an object-metadata block, say) with an
// unrelated provider's type by coincidence; only the provider says which
// sweep leg, if any, will actually look for it again.
func Sweeps(providerType string) bool {
	s, ok := ForProvider(providerType)
	return ok && s.SweepFindsUnadmitted()
}

// RecordsRemoveUnrowed reports whether providerType's family removes a
// deleted block's objects from the estate's records alone, for a type with
// no admission-table row as well as one with a row: the record-orphan leg
// admits an unrowed type through the provider's identity schema on such a
// pass. True for the GCP family, whose Asset Inventory leg plans no removal
// of its own (GitHub issue #2134, item 1). [Sweeps] stays false for it,
// because the deposed-record and label-list paths that read [Sweeps] need a
// sweep that lists, and the Asset search does not list for removal.
//
// The identity package's no-orphan-recovery warning asks both: a type of
// such a family is recovered from its record once its last block is
// deleted, which is what the warning says nothing does.
func RecordsRemoveUnrowed(providerType string) bool {
	s, ok := ForProvider(providerType)
	return ok && s.Sweep() == SweepAssetSearch
}

// TombstonesRead reports whether a record tombstone written for an object
// of providerType's family can ever be read: true unless the family is
// known and its marker dies with the object ([Substrate.MarkerOutlivesObject]).
// An unregistered provider answers true, which keeps the tombstone, the
// conservative side.
func TombstonesRead(providerType string) bool {
	s, ok := ForProvider(providerType)
	return !ok || s.MarkerOutlivesObject()
}

// Unrecorded is a family's answer for a declared instance of a markerless
// type that has no record in the estate's record store while an object is
// live at the identity its configuration computes.
//
// The ruling (maintainer, 2026-10-20, "option A"): such an object is not
// owned. Nothing on it says whose it is, and the record is the only place
// this estate could have written that it made the object. Somebody else may
// have, and a destroy that left the object in place (a google service with
// disable_on_destroy unset) leaves exactly the same shape behind. What
// follows depends on whether the create the configuration declares would
// collide with the object, which is the family's to say.
type Unrecorded string

const (
	// UnrecordedCreates: not owned, and the plan proposes the create. The
	// default for a family that claims nothing, and right wherever a create
	// at a held identity is idempotent or cannot conflict.
	UnrecordedCreates Unrecorded = "creates"

	// UnrecordedNameHeld: not owned, and the create would be refused while
	// the object holds the identity, so the plan stops with the name-held
	// refusal instead of proposing it.
	UnrecordedNameHeld Unrecorded = "name-held"

	// UnrecordedParentOwned: admitted as before. The family's markerless
	// types are attachments and associations identified by a composite of
	// tagged parents, so their ownership is their parents' ownership and a
	// refusal would only ever be a false accusation (internal/live/
	// projection's checkOwnership doc comment, live/MARKERS.md).
	UnrecordedParentOwned Unrecorded = "parent-owned"
)

// UnrecordedFor is [Substrate.Unrecorded] for providerType's family, and
// [UnrecordedCreates] for a provider no family claims: nothing vouches that
// its markerless objects are anybody's, and nothing says a create there
// collides.
func UnrecordedFor(providerType, typeName string) Unrecorded {
	if s, ok := ForProvider(providerType); ok {
		return s.Unrecorded(typeName)
	}
	return UnrecordedCreates
}

// For is the family a surface belongs to, or nil for the zero Surface.
func For(surface markers.Surface) Substrate {
	for _, s := range All {
		for _, own := range s.Surfaces() {
			if own == surface {
				return s
			}
		}
	}
	return nil
}

// SurfaceOf is the marker surface a resource type of provider providerType
// carries, read off its schema, or false when it has none.
//
// GitHub issue #1742: the family is chosen by provider, the rule
// [NotACarrier] and [ForProvider] use, and only that family is asked. A
// schema alone cannot tell two families apart - an azurerm type's tags map
// is shaped exactly like an AWS type's - so dispatching on it handed one
// family's types to whichever claimed the shape first. A provider no
// family claims (azurerm, datadog today) keeps the compatible default the
// node stamp has always had: every family is asked in [All]'s order and
// the first surface its schema carries is the one stamped (maintainer
// ruling on #1742, 2026-10-02).
//
// This is the question live-mv's surface switch and live-import's carrier
// choice asked.
func SurfaceOf(providerType string, block *configschema.Block) (markers.Surface, bool) {
	if s, ok := ForProvider(providerType); ok {
		return s.SurfaceOf(block)
	}
	for _, s := range All {
		if !askedByDefault(s) {
			continue
		}
		if surface, ok := s.SurfaceOf(block); ok {
			return surface, true
		}
	}
	return "", false
}

// askedByDefault reports whether [SurfaceOf]'s compatible default asks
// family s about a provider no family claims. Every family is, except
// [Azure] (GitHub issue #1120): its surface is the AWS tags shape with
// case-insensitive keys, which is a property of Azure Resource Manager and
// not of an unclaimed provider's API, and asked ahead of AWS in [All] it
// would take every such provider's tags map from the AWS answer the
// default has always given it.
func askedByDefault(s Substrate) bool {
	return s != Azure
}

// MarkersOf reads the marker map off an object from wherever surface keeps
// it. The second return is the surface reader's own: false means the object
// has no such map at all, which on a type whose schema declares one is a
// provider bug and never a licence to adopt. False for the zero Surface.
func MarkersOf(surface markers.Surface, obj cty.Value) (map[string]string, bool) {
	s := For(surface)
	if s == nil {
		return nil, false
	}
	return s.MarkersOf(surface, obj)
}

// CarriesAddress reports whether an object on surface carries its block
// address, which is its family's [Substrate.CarriesAddress]. Both families
// do: AWS in the tofu-address tag, Kubernetes in the address annotation
// beside the estate label (GitHub issue #1641, step 3 of the ruling on
// #1605). False for the zero Surface.
//
// On Kubernetes an object can still lack the annotation - one an older
// build created, or one migrated from stock state before live-import
// stamped it - so a reader that needs the address of one particular
// object asks that object, not this.
func CarriesAddress(surface markers.Surface) bool {
	s := For(surface)
	return s != nil && s.CarriesAddress()
}

// WritesOf is how surface's marker is written. Every surface is written in
// the create call; what differs is how an existing object is marked. The
// zero Writes for the zero Surface.
func WritesOf(surface markers.Surface) Writes {
	s := For(surface)
	if s == nil {
		return Writes{}
	}
	return s.Writes(surface)
}

// ---- GitHub issue #1580: the sweep client behind an interface ----
//
// Kept in its own block: several units of #1579 add methods to this file.

// Sweeper is a family's estate-sweep client as [Substrate.NewSweeper]
// builds it from the provider block. SweepKind is the sweep it serves,
// which must be its family's own [Substrate.Sweep]: internal/command's
// leg for that sweep checks it, then asks the client for the capability
// the leg lists through (for [SweepLabelList], kubesweep.Sweeper), never
// for a family's concrete type, so a third family's client plugs in by
// naming a sweep and serving its leg (GitHub issues #1580, #1742).
type Sweeper interface {
	SweepKind() Sweep
}

// LabelListSweeper is the Kubernetes family's client: the cluster client
// built from the provider block, whose methods it carries
// (kubesweep.Sweeper, kubesweep.LabelPatcher).
type LabelListSweeper struct {
	*kubesweep.Client
}

// SweepKind is [SweepLabelList].
func (LabelListSweeper) SweepKind() Sweep { return SweepLabelList }

// ---- GitHub issue #1584: one surface enum ----
//
// Until #1584 the projection kept its own marker-surface enum
// (markerSurface, with createCollidesOnKey and carrierPhrase switching on
// it) and live-mv kept another (mv.Surface), each mapped from
// [markers.Surface] by hand. A surface was then declared in three places,
// and the answers switching on the shadow enums were invisible to the
// completeness guard, which counts only [markers.Surface] constants: a
// fourth surface would have read as the tags attribute and as never
// colliding on its key, with nothing going red. The answers now live on the
// family that owns the surface, beside the rest of its answers.

// surfaceWording is the part of [Substrate] #1584 added.
type surfaceWording interface {
	// CreateCollidesOnKey reports whether, for a declared resource on
	// surface (one of this family's), an object read at its identity means
	// the resource's own create would be refused by the server as a
	// duplicate. See the package-level [CreateCollidesOnKey].
	CreateCollidesOnKey(surface markers.Surface) bool

	// CreateOverwritesAtKey reports whether, for a declared resource on
	// surface, the resource's own create sent at an identity where an
	// object already exists would update that object in place rather than
	// fail. See the package-level [CreateOverwritesAtKey].
	CreateOverwritesAtKey(surface markers.Surface) bool

	// CarrierPhrase names where surface's marker map lives on an object,
	// for a message telling an operator the provider returned no such map.
	CarrierPhrase(surface markers.Surface) string

	// NotACarrier explains, for one of this family's resource types whose
	// schema carries none of the family's surfaces, why there is nowhere on
	// it to carry a marker. It is a sentence that names the type.
	NotACarrier(block *configschema.Block, typeName string) string
}

// CreateCollidesOnKey reports whether, for a declared resource on surface,
// an object read at its identity means the resource's own create would be
// refused by the server as a duplicate: the first half of GitHub issue
// #1546's ruling, "its identity is a server-enforced unique key". False for
// the zero Surface.
//
// True for the Kubernetes label surface only, and each family's answer
// says why its other surfaces are excluded ([kubernetes.CreateCollidesOnKey],
// [aws.CreateCollidesOnKey]).
func CreateCollidesOnKey(surface markers.Surface) bool {
	s := For(surface)
	return s != nil && s.CreateCollidesOnKey(surface)
}

// CreateOverwritesAtKey reports whether, for a declared resource on
// surface, a create sent at an identity where an object already exists
// updates that object in place instead of failing: [CreateCollidesOnKey]'s
// opposite case, and the dangerous one (GitHub issue #1120, ruled on #1122).
// A server that refuses the duplicate stops the plan by itself; one that
// accepts it hands the existing object, with whatever it holds, to the
// configuration that "created" it, with no estate marker ever read. So the
// projection refuses such a create by name before it is proposed (its
// SummaryOverwriteAtKey), the declared_untagged quadrant's default refusal
// made an error. False for the zero Surface.
//
// True for Azure's arm-tags surface only: an ARM create is a PUT, which is
// create-or-update ([azure.CreateOverwritesAtKey]).
func CreateOverwritesAtKey(surface markers.Surface) bool {
	s := For(surface)
	return s != nil && s.CreateOverwritesAtKey(surface)
}

// nameHeldWording is the optional half of a family whose own words for
// GitHub issue #1546's refusal differ from the Kubernetes sentence the
// projection carries: what keys the object, and which markers adopt it.
type nameHeldWording interface {
	NameHeldDetail(typeName, importID string, addr addrs.AbsResourceInstance, estate string) string
}

// NameHeldDetail is surface's family's sentence for an unlabelled object
// holding the name a declared create would send, and false when the family
// has none of its own. The first GCP gauntlet run printed the Kubernetes
// sentence (API server, kind and namespace, one label) for a compute
// instance.
func NameHeldDetail(surface markers.Surface, typeName, importID string, addr addrs.AbsResourceInstance, estate string) (string, bool) {
	w, ok := For(surface).(nameHeldWording)
	if !ok {
		return "", false
	}
	return w.NameHeldDetail(typeName, importID, addr, estate), true
}

// CarrierPhrase names where surface's marker map lives ("tags attribute",
// "metadata.labels map"), for the one refusal that has to tell an operator
// the provider returned no such map. Empty for the zero Surface, which has
// no map to be missing: a caller asks this only of a surface it read.
func CarrierPhrase(surface markers.Surface) string {
	s := For(surface)
	if s == nil {
		return ""
	}
	return s.CarrierPhrase(surface)
}

// NotACarrier explains why a resource type of provider providerType has
// nowhere to carry an ownership marker, in its family's own words: the AWS
// "no tags map this configuration can set" (or the tags map the marker
// vocabulary cannot round-trip, [markers.NotAMarkerSurface]), and the
// Kubernetes "no metadata.labels map". A provider with no family gets a
// sentence that names no carrier rather than the AWS one. The caller has
// already established the type carries no surface ([SurfaceOf] false).
func NotACarrier(providerType string, block *configschema.Block, typeName string) string {
	if s, ok := ForProvider(providerType); ok {
		return s.NotACarrier(block, typeName)
	}
	return fmt.Sprintf("%s is from a provider this fork has no marker surface for, so there is nowhere to carry an ownership marker.", typeName)
}

// UnclaimedProviderCourse is the way forward the unadmitted-type refusal
// gives a resource type whose provider no family claims ([ForProvider]),
// so that nothing in this fork can carry a marker on its objects. A root
// with no live block runs such a type as upstream does, with its own state;
// live/MARKERS.md and live/COMPATIBILITY.md give that course for these
// providers. Empty when a family claims providerType, or when it is not
// known.
func UnclaimedProviderCourse(providerType, typeName string) string {
	if providerType == "" {
		return ""
	}
	if _, ok := ForProvider(providerType); ok {
		return ""
	}
	return fmt.Sprintf("%s is from a provider this fork has no marker surface for. A root with no live block runs it with its own state, as upstream does: keep this block in such a root beside this estate, and read the values this estate needs from it through its outputs.", typeName)
}

// ---- GitHub issue #1587: the post-create marker write ----
//
// Kept in its own block: several units of #1579 add methods to this file.
//
// Before #1587 the post-create write (internal/live/projection's
// nodetagoncreate.go) asked nobody which writer to use: the command layer
// built a Resource Groups Tagging API client when the provider type string
// was "aws" and nil otherwise, and [Writes] had no reader outside tests. A
// family whose marker is a side resource written after the create (GCP's
// tag bindings are one) would have had its creates left unmarked with
// nothing saying why. Now the surface's [Writes.PostCreate] names the
// write, the family's [Substrate.MarkerWriter] names the writer its
// provider configurations build, and internal/command builds the client
// from a table keyed on the [Write], refusing by name a write it has no
// client for.

const (
	// WriteTaggingAPI: the Resource Groups Tagging API's TagResources,
	// addressed by the arn the provider returned, issued after the create
	// of a type whose create call cannot carry tags (live/registry.json's
	// tag_on_create false, GitHub issue #1084).
	WriteTaggingAPI Write = "tagging-api"

	// WriteNeverNeeded: the create call always carries the marker, so no
	// write follows it. Named rather than left empty so that a family that
	// has not answered is distinguishable from one that answered "never".
	WriteNeverNeeded Write = "never-needed"
)

// markerWriting is the part of [Substrate] #1587 added.
type markerWriting interface {
	// MarkerWriter is the post-create write every provider configuration
	// of this family builds a client for: [WriteNeverNeeded] for a family
	// whose every surface rides the create call. It is a property of the
	// family, so it takes no provider configuration; the configuration
	// reaches the client builder in internal/command instead (GitHub
	// issue #1742 item 8: no family's answer ever read it).
	MarkerWriter() Write
}

// ---- GitHub issue #1642: whether a create needs the post-create write ----
//
// Kept in its own block, like #1587's above.
//
// #1587 let the family name the post-create writer and #1638 handed that
// writer the created instance, but whether a create needs the write at all
// was still asked of the AWS CloudFormation registry alone
// (internal/live/projection's tagsAfterCreate read live/mapping.json and
// live/registry.json's tag_on_create). A type with no CloudFormation
// counterpart read false, so no other family's type ever reached its
// writer. The question is now the family's: AWS answers from the registry
// exactly as before, Kubernetes answers never, and a family whose marker is
// written after the create (a GCP tag binding, say) answers for its own
// types.

// postCreateNeed is the part of [Substrate] #1642 added. GitHub issue
// #1708 replaced its AWS-shaped inputs (a type name and the registry read)
// with the neutral [Created] and [Facts].
type postCreateNeed interface {
	// PostCreateNeeded reports whether a create of created, whose schema
	// carries surface (one of this family's), cannot carry the marker in
	// its create call, so the marker is withheld from the create and
	// written once it returns through [Writes.PostCreate]. The reason is
	// the sentence an operator reads when that write fails, naming the
	// fact the answer came from; empty when the answer is false.
	//
	// It is asked twice for one instance, before the create (to withhold)
	// and after it (to write), and the two answers must agree, so only
	// created.Addr is set: the provider configuration and the object are
	// not known on the create side. facts is the run's [Facts]; a family
	// reads its own entry and nothing else.
	PostCreateNeeded(surface markers.Surface, created Created, facts Facts) (reason string, needed bool)
}

// PostCreateNeeded is [Substrate.PostCreateNeeded] asked of surface's
// family. False for the zero Surface.
func PostCreateNeeded(surface markers.Surface, created Created, facts Facts) (string, bool) {
	s := For(surface)
	if s == nil {
		return "", false
	}
	return s.PostCreateNeeded(surface, created, facts)
}

// ---- GitHub issue #1653: the manual-mark hint is the family's answer ----
//
// Kept in its own block, like #1587's and #1642's above.
//
// Before it, the post-create write's failure diagnostic
// (internal/live/projection's nodetagoncreate.go) chose its manual remedy
// by whether the applied object happened to carry an "arn" attribute: with
// one, it printed the AWS Tagging API's resourcegroupstaggingapi command
// whatever the family, because an object having an arn says nothing about
// which family wrote it. Now the sentence is asked of the surface's own
// family, the same one [Substrate.PostCreateNeeded] answered.

// postCreateFix is the part of [Substrate] #1653 added.
type postCreateFix interface {
	// ManualMarkFix names the command or step an operator runs by hand to
	// mark created, once the post-create write ([Writes.PostCreate])
	// failed: the family's own manual remedy, given want, the markers the
	// write was trying to set. The family reads whatever it addresses the
	// object by off created.Object itself (GitHub issue #1708), and facts
	// is the same [Facts] [Substrate.PostCreateNeeded] read.
	ManualMarkFix(created Created, want map[string]string, facts Facts) string
}

// ManualMarkFix is [Substrate.ManualMarkFix] asked of surface's family. A
// surface with no family - the zero Surface, or one [For] does not
// recognise - gets the generic sentence naming only the markers, since
// there is no family to name a command for.
func ManualMarkFix(surface markers.Surface, created Created, want map[string]string, facts Facts) string {
	if s := For(surface); s != nil {
		return s.ManualMarkFix(created, want, facts)
	}
	return genericMarkFix(want)
}

// genericMarkFix is the manual remedy that names only the markers.
func genericMarkFix(want map[string]string) string {
	return fmt.Sprintf("Mark it by hand with the markers %s, then plan again.", markers.TagsArgument(want))
}

// ---- GitHub issue #1649: the carrier's wholly-known read ----
//
// The stateful un-migration guard (internal/live/markerstrip) compares the
// marker map on a planned update's prior and planned objects. A surface
// reader answers "this object carries no markers" for an unknown map
// ([markers.LabelsOf] returns an empty map, ok true), which is right for the
// question it answers and wrong for that comparison: a planned object whose
// labels are not yet known would read as one whose marker was removed. So
// the known-ness check sits outside the reader, on the carrier alone.

// markerCarrier is the part of [Substrate] #1649 added.
type markerCarrier interface {
	// CarrierPaths are the paths, from a resource object's root, of the
	// maps surface's marker lives in: tags and tags_all, metadata[0].labels,
	// manifest.metadata.labels.
	CarrierPaths(surface markers.Surface) []cty.Path

	// MarkerNoun is what one entry of surface's marker map is called, for
	// wording that names it: "tag" or "label".
	MarkerNoun(surface markers.Surface) string
}

// KnownMarkersOf is [MarkersOf] for a caller that must not read an unknown
// marker map as an empty one. It reports false when the object is null or
// unknown, when any carrier path reaches an unknown value (the map, or
// anything on the way to it), or when the surface reader itself reports
// false. A value beside the carrier being unknown, such as a planned
// object's metadata.resource_version, does not hide a marker that is known.
//
// A carrier path that ends early at a null, or indexes past an empty list,
// is not unknown: the reader decides what that object carries.
func KnownMarkersOf(surface markers.Surface, obj cty.Value) (map[string]string, bool) {
	s := For(surface)
	if s == nil || obj == cty.NilVal || obj.IsNull() || !obj.IsKnown() || !obj.Type().IsObjectType() {
		return nil, false
	}
	for _, path := range s.CarrierPaths(surface) {
		if !carrierKnown(obj, path) {
			return nil, false
		}
	}
	return s.MarkersOf(surface, obj)
}

// carrierKnown walks path from obj and reports whether it reaches a wholly
// known value, or stops at a null or a missing step before it.
func carrierKnown(obj cty.Value, path cty.Path) bool {
	// Known-ness is all this asks, and a mark never changes it; the
	// reader keeps its own discipline about reading a marked value.
	v, _ := obj.UnmarkDeep()
	for _, step := range path {
		if !v.IsKnown() {
			return false
		}
		if v.IsNull() {
			return true
		}
		next, err := step.Apply(v)
		if err != nil {
			// A missing attribute, a non-object, an index past the end:
			// no carrier here, which the reader answers for itself.
			return true
		}
		v = next
	}
	return v.IsWhollyKnown()
}

// MarkerNoun is what one entry of surface's marker map is called ("tag",
// "label"), or "marker" for the zero Surface.
func MarkerNoun(surface markers.Surface) string {
	if s := For(surface); s != nil {
		if n := s.MarkerNoun(surface); n != "" {
			return n
		}
	}
	return "marker"
}

// ---- GitHub issue #1641: where the address rides ----
//
// Until #1641, [Substrate.CarriesAddress] answered two questions at once,
// because only one family carried an address: whether an object carries
// its block address at all, and whether that address is a key of the
// marker map [MarkersOf] reads (tofu-address and its continuation tags).
// Kubernetes carries the address in an annotation, outside the label map
// that is its marker, so the two answers part there. #1617's refusal asks
// the first; the ownership read's address check, the stale-record check,
// the adoption hint and live-mv's tag path ask the second, and each of
// those still reads or writes the tofu-address tag key specifically.

// addressCarrier is the part of [Substrate] #1641 added.
type addressCarrier interface {
	// AddressInMarkers is whether the block address is a key of the
	// marker map [Substrate.MarkersOf] reads, written as tofu-address
	// beside tofu-estate: true for the AWS tag map. False for Kubernetes,
	// whose marker map is the labels and whose address is the
	// markers.AddressAnnotation annotation beside them.
	AddressInMarkers() bool

	// AddressCarrier names where surface's block address lives on an
	// object, for a message that has to tell an operator the address is
	// missing: the key it is written under, and what one entry there is
	// called ("tag", "annotation"). GitHub issue #1705 moved the
	// Kubernetes wording #1641's refusal hard-coded behind this.
	AddressCarrier(surface markers.Surface) (key, noun string)
}

// AddressInMarkers reports whether surface's marker map holds the
// tofu-address key, which is its family's [Substrate.AddressInMarkers].
// False for the zero Surface.
func AddressInMarkers(surface markers.Surface) bool {
	s := For(surface)
	return s != nil && s.AddressInMarkers()
}

// AddressCarrier is surface's family's [Substrate.AddressCarrier]: the key
// the block address is written under and what one entry there is called.
// Empty for the zero Surface, which carries no address.
func AddressCarrier(surface markers.Surface) (key, noun string) {
	s := For(surface)
	if s == nil {
		return "", ""
	}
	return s.AddressCarrier(surface)
}

// ---- GitHub issue #1706: controller-held is the family's answer ----
//
// Kept in its own block: several units of #1579 add methods to this file.
//
// Until #1706 each sweep leg asked its own question: the AWS leg read
// markers.ControllerHeld off a resource's tags (internal/live/discovery's
// controllerheld.go), the Kubernetes leg took the holder kubesweep named
// from Helm's release annotation, and tools/substrates-gen kept a hand map
// keyed by family name to describe both. A third family's controller had
// nowhere to be taught but a third leg and a third map entry. Now the
// family answers whether a live object is held and by what, and both legs
// and the generator ask it.
//
// The Kubernetes answer is the annotation read alone. Whether the release
// the annotation names still exists (GitHub issue #1625) needs the cluster,
// so it stays in kubesweep's Client.List, which hands the leg only the
// objects whose release it confirmed.

// HoldEvidence is what a sweep leg read off one live object that a family
// may recognise a controller's hold in. A leg fills what its object carries
// and leaves the rest empty; each family reads only its own field.
type HoldEvidence struct {
	// Tags are an AWS resource's tags.
	Tags map[string]string
	// Annotations are a Kubernetes object's metadata.annotations.
	Annotations map[string]string
	// ManagedBy is an Azure Resource Manager object's managedBy property:
	// the id of the resource that manages it, empty when none does (#1122).
	ManagedBy string
	// ARMTags are an Azure Resource Manager object's tags, kept apart from
	// Tags so that each family still reads only its own field.
	ARMTags map[string]string
	// Labels are a GCP resource's labels, and AssetType its Cloud Asset
	// Inventory asset type (compute.googleapis.com/Instance): a GCP hold
	// is recognised by a reserved label key on a given kind of asset.
	Labels    map[string]string
	AssetType string
}

// Hold is a family's answer for a held object.
type Hold struct {
	// Controller is the controller that holds it: ACK, Crossplane, Helm.
	Controller string
	// HeldBy names the controller and the object of its that holds this
	// one, in one line an operator can act on: "Helm release web/web",
	// "ACK s3 controller (s3-v1.0.14), custom resource in namespace team-a".
	HeldBy string
}

// HoldRecognition describes how a family recognises a held object, for the
// capability matrix (live/substrates.json). Keys empty means the family
// recognises no controller at all.
type HoldRecognition struct {
	Mechanism string
	Keys      []string
}

// controllerHolding is the part of [Substrate] #1706 added.
type controllerHolding interface {
	// ControllerHeld reports whether the object ev was read from is held
	// by a controller of this family's, and by what.
	ControllerHeld(ev HoldEvidence) (Hold, bool)

	// HoldRecognition is how ControllerHeld recognises a hold, read from
	// the same facts it reads.
	HoldRecognition() HoldRecognition
}

// ControllerHeld asks every family in [All]'s order whether the object ev
// was read from is held by a controller, and the first to answer decides.
// The families read disjoint fields of ev, so the order cannot decide an
// answer today.
func ControllerHeld(ev HoldEvidence) (Hold, bool) {
	for _, s := range All {
		if h, ok := s.ControllerHeld(ev); ok {
			return h, true
		}
	}
	return Hold{}, false
}

// ---- GitHub issue #1708: the post-create questions take neutral inputs ----
//
// Kept in its own block: several units of #1579 add methods to this file.
//
// #1642 and #1653 moved the post-create questions onto the families but
// kept AWS's inputs on the shared interface: a CreateTagFacts parameter
// whose two methods were live/mapping.json's CloudFormation join and
// live/registry.json's tag_on_create, and an arn the shared node path
// pulled off the applied object, which also phrased a failed object as
// having "no arn and no id". Now every family is handed the same two
// things - the created instance ([Created]) and the run's facts ([Facts]) -
// and AWS reads its registry and its arn inside aws.go.

// Created is the instance a post-create question or write is about: its
// address, the provider configuration it was applied under, and the object
// the provider returned. internal/live/projection's CreatedInstance, which
// the post-create writer is handed, is this type.
type Created struct {
	Addr     addrs.AbsResourceInstance
	Provider addrs.AbsProviderConfig
	// Object is the object ApplyResourceChange returned; cty.NilVal where
	// the question is asked before the create.
	Object cty.Value
}

// Type is the created instance's resource type name.
func (c Created) Type() string { return c.Addr.Resource.Resource.Type }

// Facts is what the run knows about types beyond their schemas, keyed by
// family [Substrate.Name] and built once per run by the command layer (for
// AWS, the registry roster: see [AWSCreateTagFacts]). Each family reads
// its own entry and asserts it to the shape it owns; an absent entry, a
// nil one, or one of another shape reads as a family with no facts, which
// is an ordinary state (a run whose embedded artifacts did not parse).
type Facts map[string]any

// Of is family's entry, or nil.
func (f Facts) Of(family string) any { return f[family] }

// createdPhrase is the part of [Substrate] #1708 added.
type createdPhrase interface {
	// CreatedObject names created's object for an operator, as the family
	// addresses it: the words after "was created as" when its post-create
	// write failed.
	CreatedObject(created Created) string
}

// CreatedObject is [Substrate.CreatedObject] asked of surface's family. A
// surface with no family gets the object's id, the one attribute every
// provider's object has.
func CreatedObject(surface markers.Surface, created Created) string {
	if s := For(surface); s != nil {
		return s.CreatedObject(created)
	}
	return idPhrase(created.Object)
}

// idPhrase is "[id=...]", or a sentence saying the object has no id.
func idPhrase(obj cty.Value) string {
	if id := ObjectString(obj, "id"); id != "" {
		return fmt.Sprintf("[id=%s]", id)
	}
	return "an object with no id in what the provider returned"
}

// ObjectString reads one top-level string attribute off obj, or "" when
// it is absent, null, unknown, marked or not a string.
func ObjectString(obj cty.Value, name string) string {
	if obj == cty.NilVal || obj.IsNull() || !obj.IsKnown() || obj.IsMarked() || !obj.Type().IsObjectType() || !obj.Type().HasAttribute(name) {
		return ""
	}
	v := obj.GetAttr(name)
	if v.IsNull() || !v.IsKnown() || v.IsMarked() || v.Type() != cty.String {
		return ""
	}
	return v.AsString()
}

// ---- GitHub issue #1742: the post-create answers, held together ----
//
// Kept in its own block, like #1642's above.
//
// The post-create question had three answers asked in three places:
// [Substrate.PostCreateNeeded] decided the create withheld the marker,
// [Writes.PostCreate] named the write that would put it back, and the
// family's MarkerWriter named the write a provider configuration builds a
// client for. Nothing tied them together, so a family that withheld and
// named [WriteNeverNeeded] created an object with no marker and reported
// nothing: the create side withheld, the write side returned on "never
// needed". Both sides now ask [PostCreateWrite], which answers all three
// at once and says which disagree.

// PostCreateWrite is the post-create answer for a create of created whose
// schema carries surface: whether the create withholds the marker
// ([Substrate.PostCreateNeeded]), the reason, and the write that puts it
// back ([Writes.PostCreate]). err is non-nil when needed is true and the
// family's answers cannot mark the object:
//
//   - the surface names no write, or [WriteNeverNeeded];
//   - created.Provider is set and the family's MarkerWriter names a
//     different write than the surface does;
//   - the family carries the block address ([Substrate.CarriesAddress])
//     outside its marker map ([Substrate.AddressInMarkers] false), where
//     the post-create write, which sets the marker map, cannot put it.
//
// The create side asks it with only created.Addr set, as
// [Substrate.PostCreateNeeded] is asked, so the MarkerWriter check is the
// write side's. False, with no error, for the zero Surface.
func PostCreateWrite(surface markers.Surface, created Created, facts Facts) (reason string, write Write, needed bool, err error) {
	s := For(surface)
	if s == nil {
		return "", "", false, nil
	}
	reason, needed = s.PostCreateNeeded(surface, created, facts)
	if !needed {
		return "", "", false, nil
	}
	write = s.Writes(surface).PostCreate
	switch {
	case write == "" || write == WriteNeverNeeded:
		err = fmt.Errorf("provider family %s withholds the %s surface's marker from this create (%s) and names post-create write %q, so nothing would mark the object", s.Name(), surface, reason, write)
	case created.Provider.Provider != (addrs.Provider{}) && s.MarkerWriter() != write:
		err = fmt.Errorf("the %s surface names post-create write %q and provider family %s builds %q for provider configuration %s", surface, write, s.Name(), s.MarkerWriter(), created.Provider)
	case s.CarriesAddress() && !s.AddressInMarkers():
		key, noun := s.AddressCarrier(surface)
		err = fmt.Errorf("provider family %s carries the block address in the %s %s, outside the marker map post-create write %q sets, so the object would be written without it", s.Name(), key, noun, write)
	}
	return reason, write, true, err
}

// CarrierPaths is surface's family's [Substrate.CarrierPaths]: the paths of
// the maps its marker lives in. Nil for the zero Surface.
func CarrierPaths(surface markers.Surface) []cty.Path {
	if s := For(surface); s != nil {
		return s.CarrierPaths(surface)
	}
	return nil
}
