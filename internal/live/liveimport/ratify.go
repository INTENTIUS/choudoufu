// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"sort"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tracing"
	"github.com/intentius/choudoufu/internal/tracing/traceattrs"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// Providers supplies a configured provider instance for a provider
// configuration address - the same seam
// [github.com/intentius/choudoufu/internal/live/projection.Providers] and the
// command package's projectionProviders both implement, narrowed to the one
// method this package calls. Nothing here lists a resource type and nothing
// here evaluates a provider block a second time; state already gives every
// resource its identity.
type Providers interface {
	ConfiguredProvider(ctx context.Context, addr addrs.AbsProviderConfig) (providers.Interface, error)
}

// Clusters supplies the Kubernetes cluster client for a provider
// configuration - the same seam internal/command's projectionProviders
// already implements for the estate sweep and the server-side dry run,
// narrowed to the one write this package makes.
//
// It exists because the manifest shape's marker is not written through
// the provider (GitHub issue #1109, ruled with #1104 on 2026-09-13): a
// kubernetes_manifest object has no typed metadata block, so a
// labels-only write through the provider would be a re-apply of the whole
// manifest, and the label goes as one merge patch under the caller's own
// credential instead. See pkg/kubesweep/patch.go.
//
// A nil Clusters is what every caller before this existed supplied, and
// the effect is exactly what it was for them: no manifest-shape resource
// can be labelled, and -approve says so per resource rather than failing
// the run.
type Clusters interface {
	LabelPatcher(ctx context.Context, addr addrs.AbsProviderConfig) (kubesweep.LabelPatcher, error)
}

// Status is the ratification verdict for one resource instance. Every value
// is one of the five the issue names; nothing in this package produces a
// sixth.
type Status string

const (
	// StatusVerified means this run read the identity the state recorded off
	// the live system and every attribute matched. Eligible for stamping.
	StatusVerified Status = "VERIFIED"

	// StatusMissing means the live system could not confirm the identity the
	// state recorded - a real deletion, a provider or schema this run could
	// not use, or a read call that failed; Detail says which. Never
	// stamped: there is nothing live to carry a marker.
	StatusMissing Status = "MISSING"

	// StatusDrifted means the live system answered, but at least one
	// attribute besides tags_all (the provider's own computed rollup)
	// differs from what the state recorded. Reported, not fatal: the
	// resource is still eligible for stamping, the same way a plan still
	// proposes reconciling drift on a resource whose ownership is already
	// settled. The marker goes onto the object as it is now; the state's
	// recorded values are not written back, and the tag write is refused
	// as for any other object if its plan would change anything besides
	// tags.
	StatusDrifted Status = "DRIFTED"

	// StatusUnadmittedType means the resource type has no row in the
	// identity package's admission table, so this package has no knowledge
	// of how to read or write it at all. Never stamped.
	StatusUnadmittedType Status = "UNADMITTED_TYPE"

	// StatusUntaggable means the provider's schema for the type has no tags
	// argument of the shape live/MARKERS.md describes, so there is nowhere
	// on the live object to write a marker. Never stamped, and not a
	// problem in itself - see the stamp package's doc comment on why an
	// untaggable type is not a gap in an estate's records.
	//
	// A record-backed type reaches this status too, and for a stronger
	// reason: it has no live object at all. What separates the two is what
	// Approve then does - see [recordable] and GitHub issue #340. There is
	// deliberately no sixth Status for it, because the ratification verdict
	// is the same one ("nowhere to write a marker"); what differs is the
	// carrier, which is Approve's business, not Ratify's.
	//
	// The same is true a third time for GitHub issue #341: an ordinary,
	// admitted, untaggable cloud resource keeps this exact verdict and still
	// has its argument residue recorded, through [residuable]. This status
	// answers "is there anywhere to write a marker" and nothing else. Reading
	// it as "there is nothing this run owes this resource" is the mistake
	// #341 was.
	StatusUntaggable Status = "UNTAGGABLE"
)

// Entry is one resource instance's ratification verdict, safe to hand to a
// view: nothing on it needs a live provider connection to render.
type Entry struct {
	Addr     addrs.AbsResourceInstance
	TypeName string
	Status   Status
	Detail   string

	// LiveID is the identity attribute value this run read the object by,
	// when one is known. Empty when nothing was attempted (StatusUnadmittedType)
	// or no identity attribute could be read.
	LiveID string

	// Drifted names the top-level attributes whose live value differs from
	// the state's recorded value, each rendered "name (state -> live)". Set
	// only when Status is StatusDrifted.
	Drifted []string

	// Undeclared is set when [Request.RequireDeclared] found that the
	// configuration does not declare Addr ([Undeclared]) or cannot say
	// whether it does ([DeclaredUndetermined]). Status keeps what the live
	// read made it; nothing is written for the instance either way, and
	// Detail says why.
	Undeclared DeclaredVerdict
}

// residuable is what Approve needs to classify and record ONE instance's
// argument residue - GitHub issue #275's class, through
// [projection.RecordResidueForInstance]: a live provider connection, the
// type's schema, and the object whose argument values are under test.
//
// It is its own carrier rather than a field of [eligible], and GitHub issue
// #341 is what happened while it was not. "Write a marker" and "record what
// we sent" are different jobs with different preconditions - the first needs
// a tags argument in the provider's schema, the second needs nothing but a
// provider and an object - and while one carrier gated both, an untaggable
// resource migrated with no residue record at all. That is not an edge: of
// [identity.DefaultTable]'s 1040 rows, live/survey-full.json's own taggable
// signal calls 683 taggable and 342 untaggable (15 rows it does not cover at
// all), and the whole association/attachment/membership family is in the 342.
//
// Nothing here reads that artifact, and nothing may. The gate is
// [taggable] over the schema the provider itself served this run, which is
// what decides the 15 too.
//
// applied is already unmarked, because a marked leaf cannot cross the plugin
// channel and cannot be encoded into a record.
type residuable struct {
	provider providers.Interface
	schema   providers.Schema
	typeName string

	// providerAddr is the managing provider instance address the migrated
	// state file recorded for this resource (states.Resource.ProviderConfig),
	// with its provider source as this configuration resolves it
	// ([recordedProviderAddr]) - GitHub issue #389 research, written into
	// every record this migration seeds so a record is a source of that fact
	// later (issue #361's deposed-object case, and issue #69's
	// undeclared-resource provider selection) that is not a sweep.
	providerAddr addrs.AbsProviderConfig

	// applied is the object this instance's arguments are classified from.
	//
	// For a stampable instance it is the live object [Ratify] just read - the
	// same value the tag write is planned against. For an untaggable one it
	// is the state's own recorded object, decoded against the provider's
	// current schema, which is the same source [projection.WriteBack] takes
	// an applied object from after an apply. That is deliberate rather than a
	// shortcut: a residue attribute is by definition one no read ever returns,
	// so the value the last apply sent is the only value there is, and the
	// state file is where it is written down.
	applied cty.Value

	// manifestKeys is GitHub issue #1391's seed: for a manifest-shaped
	// instance, the metadata.labels and metadata.annotations keys the
	// STATE's own recorded manifest declares, plus the marker key this
	// migration writes. nil for every other type. Computed at ratification
	// because that is where the state's recorded object is in hand -
	// applied above is the live read for a stampable instance, and this
	// question is about what the last apply declared. See
	// [seedManifestKeys].
	manifestKeys map[string][]string

	identity cty.Value
	private  []byte
}

// eligible is what Approve needs for one resource beyond what its Entry
// already reports: the live connection and the freshly read object, carried
// forward from Ratify so Approve never reads the tfstate or the live
// system's identity a second time - only the write itself is a new call.
//
// It embeds [residuable] because every stampable instance is also a residue
// subject; the reverse is not true, which is the whole of issue #341.
type eligible struct {
	residuable

	// labelled says the marker is carried as a Kubernetes label
	// (metadata[0].labels, [markers.LabelSurface]) rather than a tags map,
	// so Approve writes it through [approveLabel] and the slot pass never
	// settles it (GitHub issue #1073). The two surfaces are disjoint by
	// construction; a type is one or the other or untaggable.
	labelled bool

	// manifested says the marker is carried inside a dynamic manifest
	// argument ([markers.ManifestSurface]) - a custom resource declared
	// through kubernetes_manifest - so Approve writes it through
	// [approveManifest], one API merge patch rather than a write through
	// the provider (GitHub issue #1109, ruled with #1104 on 2026-09-13).
	// The three surfaces are disjoint by construction, and the slot pass
	// never settles a manifest member for [labelled]'s own reason: the
	// Kubernetes marker is one label and carries no address.
	manifested bool

	// armTagged says the marker is carried in an Azure Resource Manager tags
	// map ([markers.SurfaceARMTags], GitHub issue #1120): the same tags-only
	// write [approveOne] makes on AWS, with the marker keys read
	// case-insensitively and written under the spelling the object already
	// uses, because ARM tag keys are case-insensitive.
	armTagged bool

	// armInBody says the ARM marker goes in an azapi_resource's body.tags
	// rather than its top-level tags argument, because that is where the
	// object's own configuration keeps its tags and azapi then ignores the
	// top-level argument ([projection.ARMTagPlacement], GitHub issue #1120
	// unit 19). Set only when armTagged.
	armInBody bool

	// googleLabelled says the marker is carried in a hashicorp/google
	// resource's top-level labels map ([markers.GoogleLabelSurface],
	// GitHub issue #1119), so Approve writes it through
	// [approveGoogleLabels]. It takes a slot exactly as the tags map does.
	googleLabelled bool

	// manifestKey is the natural key read out of the state's own recorded
	// object, [markers.ManifestKeyOf]. Set only when manifested.
	manifestKey markers.ManifestKey

	// fieldManager is the field manager the migrated block declared, or ""
	// for the provider's own default. Set when manifested or
	// fieldGranular.
	fieldManager string

	// fieldGranular says the instance is one of the field-granular
	// Kubernetes types, whose marker is the field manager its writes are
	// made under (GitHub issue #1191), so Approve hands the fields the
	// state records from fieldManager to the estate's manager through
	// [approveFieldGranular] rather than writing a label (#1863).
	// fieldWrite is what the state records the instance writing, and
	// fieldWriteOK whether it could be read; transferer is the cluster
	// client the hand-over goes through, nil with patcherErr saying why.
	fieldGranular bool
	fieldWrite    discovery.FieldGranularWrite
	fieldWriteOK  bool
	transferer    kubesweep.FieldTransferer

	// patcher is the cluster client Approve makes the label write through,
	// built at ratification so that Approve opens no new connection - the
	// same reason provider above is carried forward rather than reopened.
	// nil when this run could not build one, and patcherErr then says why,
	// which is what Approve reports instead of writing. Set when
	// manifested, and when labelled under a run with a cluster client,
	// where the label write reads the object's metadata through it.
	patcher    kubesweep.LabelPatcher
	patcherErr error
}

// recordable is [eligible]'s sibling for a record-backed instance: what
// Approve needs to seed the estate's record store for one resource whose
// value has no live object to hang off, carried forward from Ratify the same
// way and for the same reason.
//
// The two are disjoint by construction. A resource is eligible when the live
// system can be asked about it and its schema offers somewhere to write a
// tag; it is recordable when [identity.TypeIdentity.RecordBacked] says the
// record IS the identity, which is precisely the case where neither of those
// is true. Nothing is ever both, and GitHub issue #340 is what happened while
// only the first of the two existed: a migrated estate's random_pet,
// null_resource, terraform_data and local_file were reported SKIPPED and
// their generated values were dropped on the floor, so the first live-plan
// after a clean migrate proposed creating every one of them from nothing.
//
// value is already unmarked (see [ratifyRecordBacked]).
type recordable struct {
	typeName string
	value    cty.Value
	private  []byte
	status   states.ObjectStatus

	// schema is the provider schema value was decoded with, kept so the
	// -state plan bar can hold the object in its planned state.
	schema providers.Schema

	// providerAddr is [residuable.providerAddr]'s same fact for a
	// record-backed instance.
	providerAddr addrs.AbsProviderConfig
}

// located is [eligible]'s sibling for an instance an operator's
// `strict { markers "record" }` selection covers (GitHub issue #365,
// HANDOFF.md's third principle): the live object exists and can carry a
// marker, but the operator has chosen to hold its identity in the estate's
// record store's LOCATED namespace instead - the same choice
// internal/live/stamp honours at plan/apply time and
// internal/live/projection's writeBackLocated honours after an apply.
//
// It embeds [residuable] for the reason [eligible] does: a record-located
// instance is still a residue subject (issue #341 does not care which
// carrier holds the identity), and Approve reaches this instance's residue
// through the exact same call it makes for an ordinary [eligible] one.
//
// Before this existed, ratifyOne never produced it: every instance the
// selection covered still went through the ordinary taggable path and was
// tag-stamped like any other, because this package's stamping
// implementation never consulted identity.SelectionFor at all. That is
// GitHub issue #365 slice 2's own incompleteness - the plan/apply side
// honoured the selection and the migrate side did not - found for real by
// live/e2e/corpus-sumaform-aws's own crossing: a clean migrate of an
// aws_instance and an aws_ebs_volume the estate selected still tag-stamped
// both, wrote no located record for either, and the first live-plan after
// the migration read them ABSENT.
type located struct {
	residuable
}

// Request is one ratification pass.
type Request struct {
	// Estate is the estate this run would stamp, matching the tofu-estate
	// marker grammar. Required: unlike live-plan and live-mv, there is no
	// configuration here to derive it from if it is left empty.
	Estate string

	// Config is the configuration this estate would be planned or applied
	// from, read only for its root module's `strict { markers "record" }`
	// selection (identity.SelectionFor) - the same and only thing every
	// other consumer of a live block reads it for at this layer. Nil
	// selects nothing, which is the correct behavior for every migration
	// before this field existed: every instance is tag-stamped exactly as
	// it always was.
	//
	// It also serves GitHub issue #372's remainder: [Ratification.
	// migrationSlots]'s gate 4 could previously settle a slotless count
	// set's tofu-slot only for a SERVER-ASSIGNED type, because whether a
	// CLIENT-NAMED instance needs one at all is a question about its own
	// declaration, and a migration reading a state file has none. With
	// Config in hand, [identity.ResolveWith] - the exact function a
	// live replan's own [identity.Result] comes from - can be asked
	// the identical question here, and its answer is consulted rather than
	// guessed at.
	//
	// Deliberately resolved with a zero [identity.Context]: no real
	// command populates identity.Context.Cloud today (grep confirms it),
	// so the zero value is not a degraded case here, it is the SAME input
	// the subsequent live-plan's own resolution runs with. Schemas is left
	// nil too - the population this is used for below is restricted to
	// types [identity.LookupType] already admits from the hand table, and
	// that lookup never consults Schemas, so omitting it changes nothing
	// for them and only ever makes an unrelated, schema-only-admitted type
	// resolve to nothing, which [migrationSlots] already treats as "stay
	// blocked". See that function's "gate 4" doc for the full argument.
	Config *configs.Config

	// RequireDeclared makes [Ratify] ask [CheckDeclared] about every
	// instance in State and write nothing for one Config does not declare
	// (GitHub issue #2455). A state older than its code, or one from another
	// root, names addresses no block declares, and a marker at such an
	// address falls under the undeclared-tagged policy, whose default is to
	// destroy what it marks. An expansion that cannot be decided from
	// configuration alone ([DeclaredUndetermined]) is withheld the same
	// way: listing it and writing nothing cannot write a wrong marker, and
	// stamping it can.
	//
	// live-import -state sets it. It is a field rather than the default so
	// that a caller handing Config over only to reach its providers keeps
	// the behaviour it had; the -ids and -adopt paths make their own
	// address checks and do not read it.
	RequireDeclared bool

	// Cloud is what the run's environment says about the cloud, the
	// [identity.CloudContext] a live plan's identity resolution is given:
	// today the ARM_SUBSCRIPTION_ID an azurerm or azapi provider block that
	// names no subscription_id falls back to. GitHub issue #2135: the
	// identity record Approve writes for an azurerm type holds that
	// subscription, answered from Config's provider block and this through
	// [identity.ProviderCloudValue], so the record names the object under
	// the subscription a later plan's identity route would. The zero value
	// leaves a provider block that sets subscription_id statically
	// answered and every other one unrecorded.
	Cloud identity.CloudContext

	// State is the state to read, already parsed by the caller - through
	// [github.com/intentius/choudoufu/internal/states/statefile] - and never
	// touched again by this package. Every module's managed resources are
	// considered, root and child alike; see the package doc, "Scope (v1)".
	State *states.State

	// Providers supplies a configured provider per provider configuration
	// address, keyed exactly as [states.Resource.ProviderConfig] names it.
	Providers Providers

	// Clusters supplies the Kubernetes cluster client the manifest shape's
	// one-label merge patch is sent through (GitHub issue #1109). Nil for
	// a caller that has none, which is every caller with no Kubernetes
	// resource in its state file and every test that does not exercise
	// the write; see [Clusters].
	Clusters Clusters

	// Secrets is the root module's `strict { secrets = ... }` setting,
	// GitHub issue #365, resolved by the caller with identity.SecretsFor.
	//
	// It reaches two decisions in this package, and the second is the one
	// that matters most. The first is whether the residue this migration
	// records may include an argument the provider marks sensitive, which is
	// what stock's own state file holds for the estate being migrated FROM.
	// The second is whether a record-backed type whose value IS secret
	// material gets its record seeded at all ([ratifyOne]) - and this path
	// runs no lint pass and builds no resolver, so it is the ONLY gate that
	// stands between `secrets = "refuse"` and a stock state file's
	// random_password landing in the estate's record store in clear.
	//
	// The zero value is Secrets(""), which strict.StoresSecrets reads as
	// false - so a caller that builds a Request without setting it gets the
	// behavior every migrate had before this field existed. That is the
	// right default for a struct literal and the WRONG one for a real run,
	// which is why the command layer resolves it through identity.SecretsFor
	// rather than leaving it zero: an omitted argument means
	// strict.DefaultSecrets, not the zero value. See identity.SecretsFor.
	Secrets strict.Secrets

	// RecordStore is GitHub issue #364's one per-instance record store,
	// opened by the same caller from the same record_store block: GitHub
	// issue #73's record-backed values, issue #270's record-located
	// identities (what [located] needed and never had before the two
	// shared a store - without it, an instance [Config]'s selection covers
	// has nowhere for Approve to write its identity, so it falls back to
	// being tag-stamped exactly as it was before this field existed) and
	// issue #275's residue (Approve, not Ratify, is where this gets used -
	// recording residue is a write, and this package's whole contract is
	// that Ratify never writes anything).
	//
	// Issue #340: a record-backed instance has no live object to tag, so its
	// whole migration IS this write. Nil - no live block, or a live block
	// with no record_store - makes Approve leave every record-backed
	// instance SKIPPED exactly as it did before, which is the right answer
	// there: without a store, internal/live/lint does not admit a
	// record-backed type for planning either. The same nil-safety fails
	// every other one of these facts back to its own pre-#364 fallback -
	// see [recordOne], [locateOne] and [recordResidueFor].
	RecordStore *projection.RecordStore

	// RootOutputStore is GitHub issue #349's root-output namespace, a
	// second store rather than a member of the one above: an output names
	// no live object at all, and RecordStore is where instance-shaped facts
	// live, but a root output is not an instance and orphan discovery never
	// needs to see it, opened by the same caller from the same record_store
	// block.
	//
	// A migration is where an estate's remembered output values come from,
	// and it is the only place they can come from for an estate that has
	// never been applied by choudoufu: the stock state file this run is
	// pointed at holds them, and nothing else on this side does. Nil - no
	// live block, or a live block with no record_store - leaves every root
	// output with no prior value, exactly as before, which renders as
	// "+ name = ..." on the next live plan.
	//
	// Like the record store it is used by Approve and not by Ratify:
	// writing is what Approve is for.
	RootOutputStore *projection.RootOutputStore

	// Parallelism is how many resources [Ratification.Approve] may stamp at
	// once - GitHub issue #583, where stamping was measured as the largest
	// single cost in a terralith migration (~1.3-1.4s per resource, entirely
	// sequential, 127.6s for 89 resources at #566's scale-4 tier).
	//
	// Zero, the zero value, means [DefaultParallelism], which is stock's own
	// apply default and is argued for there. Ratify itself ignores this: a
	// ratification reads, and this is a budget for writing.
	Parallelism int

	// Progress, when set, is called by Approve once per entry, the moment
	// that entry's marker (or record) write returns, or at once for an
	// entry with nothing to write - GitHub issue #2063's -progress-json.
	// Approve runs up to Parallelism entries at once, so Progress is called
	// from several goroutines and must be safe for that; the calls arrive in
	// the order the writes returned, not ratification order. Ratify ignores
	// it.
	Progress func(Entry, StampOutcome)
}

// Ratification is one pass's read-only findings, plus what a later Approve
// call needs to act on them. Entries is safe to render on its own - the rest
// is unexported, so that "the report comes first" is a property of this
// type's shape and not only of the order a caller happens to call things in.
type Ratification struct {
	Estate  string
	Entries []Entry

	eligible   map[string]*eligible
	recordable map[string]*recordable

	// located holds the instances [Request.Config]'s `markers "record"`
	// selection covers and can honour - see [located]'s doc comment. Approve
	// writes these to locatedStore instead of stamping a tag.
	located map[string]*located

	// residuable holds the instances that are NOT stampable but still have
	// arguments worth recording - GitHub issue #341. A stampable instance is
	// deliberately not in here: its carrier is its *eligible or *located,
	// both of which embed the same thing.
	residuable map[string]*residuable

	// secrets is [Request.Secrets], carried through to Approve because that
	// is where residue is written. See that field.
	secrets strict.Secrets

	// recordStore is [Request.RecordStore], carried through because that is
	// where a record-backed instance's value, a [located] instance's
	// identity and every eligible instance's residue are all written -
	// Approve, not Ratify, is where every write in this package happens.
	recordStore *projection.RecordStore

	// config and cloud are [Request.Config] and [Request.Cloud], carried
	// through to Approve for the provider components of an identity record
	// (GitHub issue #2135; see [Ratification.providerValues]).
	config *configs.Config
	cloud  identity.CloudContext

	// rootOutputStore and rootOutputs are GitHub issue #349's migration
	// half. A stock state file holds the value every root-level `output`
	// block settled on at the last apply, and until this existed a migration
	// dropped every one of them: HANDOFF.md's "migration from a stock state
	// file is lossless" had a hole in it exactly the size of the estate's
	// outputs, and the next live plan rendered all of them as newly
	// created.
	//
	// rootOutputs is the whole state rather than the values, because
	// [projection.WriteRootOutputValues] takes a state and reads the
	// sensitivity flag off each [states.OutputValue] itself - and the state
	// is the only place that flag exists here, regardless of whether
	// Config is also in hand: a state's OutputValue carries the flag a
	// configuration's `output` block does not restate at read time.
	rootOutputStore *projection.RootOutputStore
	rootOutputs     *states.State

	// parallelism is [Request.Parallelism], carried through because Approve
	// is the only thing that writes and therefore the only thing with a
	// write budget to spend. Zero means [DefaultParallelism].
	parallelism int

	// progress is [Request.Progress], carried through for Approve.
	progress func(Entry, StampOutcome)

	// resolved is [Request.Config] resolved through [identity.ResolveWith],
	// when Config was given; nil otherwise, which [migrationSlots] already
	// treats as "nothing more is known than the type table says". See
	// [Request.Config]'s doc comment for why a zero [identity.Context] is
	// the right input here rather than a gap.
	resolved *identity.Result
}

// Ratify reads every managed resource instance in req.State - root module
// and child module alike - and verifies it against the live system through
// req.Providers, producing one Entry per instance. It writes nothing: every
// call it makes is GetProviderSchema or ReadResource, both read-only on the
// provider protocol.
//
// It is the observe half of adoption, traced as "live-adopt.ratify" with the
// children "live-adopt.ratify.resolve" and "live-adopt.ratify.entries".
func Ratify(ctx context.Context, req Request) (*Ratification, tfdiags.Diagnostics) {
	ctx, span := tracing.Tracer().Start(ctx, "live-adopt.ratify",
		tracing.SpanAttributes(traceattrs.String("live.estate", req.Estate)),
	)
	defer span.End()

	rat, diags := ratify(ctx, req)
	if rat != nil && req.RequireDeclared {
		rat.withholdUndeclared(ctx, req.Config)
	}
	if rat != nil {
		refusals := 0
		for _, e := range rat.Entries {
			// Every status but VERIFIED is a resource this pass would not
			// adopt as it stands.
			if e.Status != StatusVerified || e.Undeclared != "" {
				refusals++
			}
		}
		span.SetAttributes(
			traceattrs.Int64("live.entries", int64(len(rat.Entries))),
			traceattrs.Int64("live.refusals", int64(refusals)),
		)
	}
	if diags.HasErrors() {
		tracing.SetSpanError(span, diags)
	}
	return rat, diags
}

func ratify(ctx context.Context, req Request) (*Ratification, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	switch {
	case !discovery.ValidEstateName(req.Estate):
		return nil, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid estate name",
			fmt.Sprintf("A migration needs the estate's name, matching the tofu-estate marker grammar in live/MARKERS.md (a lowercase letter followed by lowercase letters, digits or hyphens, at most 128 characters). Got %q.", req.Estate),
		))
	case req.State == nil:
		return nil, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"No state to ratify",
			"live-import needs a parsed tfstate to read, and none was given.",
		))
	case req.Providers == nil:
		return nil, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"No provider access",
			"Verifying a resource against the live system needs a configured provider, and none was given.",
		))
	}

	rat := &Ratification{
		Estate:          req.Estate,
		eligible:        make(map[string]*eligible),
		recordable:      make(map[string]*recordable),
		located:         make(map[string]*located),
		residuable:      make(map[string]*residuable),
		secrets:         req.Secrets,
		recordStore:     req.RecordStore,
		config:          req.Config,
		cloud:           req.Cloud,
		rootOutputStore: req.RootOutputStore,
		rootOutputs:     req.State,
		parallelism:     req.Parallelism,
		progress:        req.Progress,
	}

	if req.Config != nil {
		// Diagnostics are deliberately dropped: this is a best-effort
		// second opinion for [migrationSlots] alone, never a gate on the
		// migration itself. A configuration this run cannot fully resolve
		// - a type resolution refuses, a module instance error - still
		// yields a *Result with every instance that DID resolve, because
		// [identity.ResolveWith]'s own walk continues past a failed
		// instance rather than aborting (see resolve.go's walkModule); the
		// rest simply have no entry, and [migrationSlots] already treats
		// "not found" as "stay blocked", its safe default.
		resolveCtx, resolveSpan := tracing.Tracer().Start(ctx, "live-adopt.ratify.resolve")
		resolved, _ := identity.ResolveWith(resolveCtx, req.Config, identity.Context{})
		resolveSpan.End()
		rat.resolved = resolved
	}

	// The root module's `markers "record"` selection, read once for the
	// whole pass rather than once per instance - identity.SelectionFor does
	// its own parsing, and every instance in this state asks the same
	// question of the same configuration. A nil req.Config (every call site
	// before this field existed) selects nothing, so every instance below
	// takes exactly the path it always took.
	selection := identity.SelectionFor(req.Config)

	// GitHub issue #1396. Counted while the entries are built, because the
	// carrier is what decides it and the carrier is only known once the
	// provider's schema for that type has been read. See the refusal below
	// the loop for what it is for.
	labelCarriers := 0

	// What the state's attachment-type instances say about their parents,
	// read once for the whole pass. See siblingowned.go.
	siblings := buildSiblingIndex(req.State)

	entriesCtx, entriesSpan := tracing.Tracer().Start(ctx, "live-adopt.ratify.entries")
	for _, mod := range sortedModules(req.State) {
		for _, res := range sortedResources(mod) {
			if res.Addr.Resource.Mode != addrs.ManagedResourceMode {
				continue
			}
			for _, key := range sortedInstanceKeys(res) {
				addr := res.Addr.Instance(key)
				entry, car := ratifyOne(entriesCtx, req, res, addr, res.Instances[key], selection, siblings)
				rat.Entries = append(rat.Entries, entry)
				if car.eligible != nil {
					rat.eligible[addr.String()] = car.eligible
					if car.eligible.labelled || car.eligible.manifested {
						labelCarriers++
					}
				}
				if car.recordable != nil {
					rat.recordable[addr.String()] = car.recordable
				}
				if car.located != nil {
					rat.located[addr.String()] = car.located
				}
				if car.residuable != nil {
					rat.residuable[addr.String()] = car.residuable
				}
			}
		}
	}

	entriesSpan.End()

	// GitHub issue #1396. An estate name may be 128 characters of [a-z0-9-]
	// ([markers.ValidEstateName]); a Kubernetes label value may be 63 and
	// must begin and end with a letter or digit ([markers.ValidLabelValue]).
	// So a name the bucket, the IAM policy and every AWS tag accept can be
	// one no object on the label or manifest surface can carry.
	//
	// [approveLabel] and [approveManifest] each test it per object, which is
	// the right place for a backstop and the wrong place for the only test:
	// a migration of 200 Kubernetes objects printed 200 identical FAILED
	// lines, and this read-only step - whose whole job is to say what
	// -approve will do - said nothing at all. It is said once here instead,
	// with the count, and the per-object tests stay where they are for a
	// caller that assembles an [eligible] some other way.
	//
	// The condition is the carrier, not the provider or the type name: an
	// AWS-only state under a 64-character estate is untouched by this,
	// because no entry in it carries a marker as a label.
	if labelCarriers > 0 && !markers.ValidLabelValue(req.Estate) {
		// Written out twice rather than assembled from a count and a
		// plural "s": the sentence disagrees with itself in four places at
		// once ("instances ... carry their ... these objects ... every one
		// of them"), and one object is the ordinary case for a small
		// estate.
		detail := fmt.Sprintf(
			"%d resource instances in this state carry their ownership marker as a Kubernetes label, and the estate name %q cannot be written as one: %s. An estate name may be up to 128 characters, so this name is legal for an AWS estate and not for these objects. Nothing was ratified and nothing was written; -approve would have failed on every one of them. Migrate them under a name that is a legal label value.",
			labelCarriers, req.Estate, labelValueProblem(req.Estate))
		if labelCarriers == 1 {
			detail = fmt.Sprintf(
				"1 resource instance in this state carries its ownership marker as a Kubernetes label, and the estate name %q cannot be written as one: %s. An estate name may be up to 128 characters, so this name is legal for an AWS estate and not for this object. Nothing was ratified and nothing was written; -approve would have failed on it. Migrate it under a name that is a legal label value.",
				req.Estate, labelValueProblem(req.Estate))
		}
		return nil, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Estate name cannot be written as a Kubernetes label",
			detail,
		))
	}

	return rat, diags
}

// withholdUndeclared is [Request.RequireDeclared]: every entry whose address
// cfg does not declare, or cannot be shown to declare, loses its carriers,
// so Approve writes nothing for it (no marker, no record, no residue) and
// reports it SKIPPED with Detail saying why. The check is [CheckDeclared],
// the same one live-import -ids gates a pair on.
//
// It runs after the live read, so the entry keeps the status that read gave
// it: an undeclared object that is there and matches the state is still
// VERIFIED, and the report lists it under its own heading.
func (r *Ratification) withholdUndeclared(ctx context.Context, cfg *configs.Config) {
	for i := range r.Entries {
		e := &r.Entries[i]
		check := CheckDeclared(ctx, cfg, e.Addr)
		if check.Verdict == Declared {
			continue
		}
		key := e.Addr.String()
		delete(r.eligible, key)
		delete(r.recordable, key)
		delete(r.located, key)
		delete(r.residuable, key)
		e.Undeclared = check.Verdict
		e.Detail = fmt.Sprintf("%s Nothing is written for it. The live read: %s", check.Reason, e.Detail)
	}
}

// carriers is what one instance hands Approve beyond its Entry. At most one
// field is ever set, and which one is the whole of what a migration means for
// that instance: stamp a marker onto it ([eligible]), record its identity in
// the estate's record store because an operator selected it there
// ([located]), seed a record for it because its value IS its identity
// ([recordable]), or record only what its arguments sent ([residuable]).
//
// A struct rather than a widening list of return values, so that a new
// carrier cannot be added by silently appending a nil to twelve return
// statements.
type carriers struct {
	eligible   *eligible
	recordable *recordable
	located    *located
	residuable *residuable
}

// ratifyOne is the whole verdict for one resource instance: admission, the
// schema, the state's own recorded object, and - past every gate that would
// make a live call meaningless - one ReadResource call.
//
// selection is [Request.Config]'s root-module `markers "record"` selection,
// resolved once by [Ratify] rather than re-parsed per instance.
func ratifyOne(ctx context.Context, req Request, res *states.Resource, addr addrs.AbsResourceInstance, inst *states.ResourceInstance, selection *strict.Selection, siblings *siblingIndex) (Entry, carriers) {
	typeName := res.Addr.Resource.Type
	entry := Entry{Addr: addr, TypeName: typeName}

	providerAddr := impliedProviderAddr(req.Config, res)
	recordedProvider := recordedProviderAddr(req.Config, typeName, res.ProviderConfig)
	if _, admitted := identity.LookupType(typeName); !admitted {
		// The two schema doors below both need the provider. A provider
		// this run cannot reach is said by name, as MISSING, and never
		// filed as an unadmitted type: until GitHub issue #1120's first
		// Azure lane run it was, and every azapi_resource in a stock state
		// file was reported "no identity knowledge for resource type
		// azapi_resource" when what had failed was reaching
		// registry.opentofu.org/hashicorp/azapi, a provider that does not
		// exist (see [impliedProviderAddr]).
		resp, err := providerSchemaFor(ctx, req, providerAddr)
		if err != nil {
			entry.Status = StatusMissing
			entry.Detail = fmt.Sprintf("Provider %s could not be used, so this run cannot tell whether resource type %q is admitted, and could not verify this instance: %s.", providerAddr, typeName, err)
			return entry, carriers{}
		}
		if !admittedByProviderSchema(resp, typeName) && !locatedByProviderSchema(resp, typeName) {
			entry.Status = StatusUnadmittedType
			entry.Detail = fmt.Sprintf(
				"There is no identity knowledge for resource type %q, so this run cannot read or verify it. See live/LIMITATIONS.md, \"unadmitted-type\", for the admitted set.",
				typeName)
			return entry, carriers{}
		}
	}

	if inst == nil || inst.Current == nil {
		entry.Status = StatusMissing
		entry.Detail = "The state has no current object for this instance - only a deposed one, or none at all - so there is nothing recorded to verify against the live system."
		return entry, carriers{}
	}

	provider, err := req.Providers.ConfiguredProvider(ctx, providerAddr)
	if err != nil {
		entry.Status = StatusMissing
		entry.Detail = fmt.Sprintf("Provider %s could not be used, so this instance could not be verified: %s.", providerAddr, err)
		return entry, carriers{}
	}

	schema, schemaErr := resourceSchema(ctx, provider, typeName)
	if schemaErr != nil {
		entry.Status = StatusMissing
		entry.Detail = schemaErr.Error()
		return entry, carriers{}
	}

	// Issue #340, and deliberately ahead of the taggability check: a
	// record-backed instance is untaggable for a stronger reason than a
	// missing tags argument - there is no live object at all - and the
	// verdict it would reach below is the right one. What it must not do is
	// fall off the end of a migration with nothing written anywhere, which
	// is what happened while this branch did not exist.
	if recordBackedType(typeName) && req.RecordStore != nil {
		if secretMaterialType(typeName) && !strict.StoresSecrets(req.Secrets) {
			// GitHub issue #365 slice 3. This is the one place in this
			// package where the secrets setting decides what gets WRITTEN
			// rather than what gets recorded as residue, and it is here
			// rather than in Approve because the carrier is the decision:
			// an instance with no [recordable] is one Approve cannot seed a
			// record for.
			//
			// It matters more here than anywhere else the setting is read.
			// live-import runs no lint pass and builds no resolver, so the
			// two gates that refuse such a type everywhere else are both
			// absent from this path - and what this path would write is not
			// an identity or a residue attribute but the instance's WHOLE
			// prior object, secret included, straight out of the stock state
			// file. An operator who set `secrets = "refuse"` and then
			// migrated would have got exactly the thing they turned off.
			//
			// The verdict left behind is the ordinary one for a type with no
			// live object to tag, which is what it is; only the record write
			// is withheld, and the Detail says so.
			entry.Status = StatusUntaggable
			entry.Detail = fmt.Sprintf(
				"%s has no live object to tag, and this configuration sets strict { secrets = %q }, so its value is "+
					"not seeded into the estate's record store either: that value is the secret material the setting "+
					"refuses to keep. Nothing was written for it and nothing was lost - the state file is untouched. "+
					"Remove the argument to get the default, %q, which keeps the value the way this state file already "+
					"keeps it.",
				typeName, req.Secrets, strict.DefaultSecrets)
			return entry, carriers{}
		}
		return ratifyRecordBacked(entry, typeName, schema, inst, recordedProvider)
	}

	// GitHub issue #365 slice 2's migrate-time half. Checked ahead of the
	// taggability test below, the same order internal/live/stamp's
	// resource() checks it in and for the same reason: a selection is the
	// operator's own choice, not a fact this pass discovers about the type,
	// and [identity.SelectedLocatedRefusal]'s own conditions name nothing
	// about taggability - a selection could in principle cover an
	// untaggable type too. selected is false whenever the selection cannot
	// be honoured (no schema evidence here, a composite identity a record
	// cannot hold whole, a sensitive identity attribute), and in that case
	// this falls through to the ordinary taggable/untaggable branches below
	// exactly as it always has: the marker is written, never a
	// half-applied selection. See [located]'s doc comment for the gap this
	// closes and internal/live/projection's writeBackLocated for the
	// apply-time half this now matches.
	selected := selection.Selects(addr.ConfigResource()) &&
		identity.SelectedLocatedType(typeName, map[string]providers.Schema{typeName: schema})

	// The carrier is how the substrate writes a marker onto an object that
	// already exists (GitHub issue #1118 moved the choice into
	// internal/live/substrate):
	//
	//   - a tags-only plan on the AWS tag map;
	//   - a labels-only plan on metadata[0].labels (GitHub issue #1073: a
	//     Kubernetes type was UNTAGGABLE here until the label surface
	//     became a carrier too);
	//   - a labels-only plan on a hashicorp/google resource's top-level
	//     labels map (GitHub issue #1119);
	//   - an API patch on manifest.metadata.labels (GitHub issue #1109: the
	//     manifest shape was not a carrier, so every kubernetes_manifest
	//     entry in a stock state file - every custom resource an estate
	//     declares - was ratified UNTAGGABLE and migrated without its
	//     label).
	//
	// A type with no marker surface at all is untaggable.
	//
	// Each carrier is named here, so a surface this switch has not learned
	// is one the completeness guard (internal/live/markers/seams_test.go)
	// reports rather than one a migration silently leaves unmarked.
	var labelled, manifested, armTagged, googleLabelled bool
	// GitHub issue #1863: a field-granular Kubernetes type carries no
	// surface - its marker is the field manager its writes are made under
	// (#1191) - and is not untaggable for that: what a migration owes it is
	// the hand-over of its fields to the estate's manager. See
	// fieldgranular.go. A markers = record selection does not change
	// that; the fields are still written under a manager.
	fieldGranular := fieldGranularType(providerAddr, schema)
	if fieldGranular {
		selected = false
	}
	surface, _ := substrate.SurfaceOf(providerAddr.Provider.Type, schema.Block)
	switch {
	case fieldGranular:
	case surface == markers.SurfaceTags:
	case surface == markers.SurfaceARMTags:
		armTagged = true
	case surface == markers.SurfaceLabels:
		labelled = !selected
	case surface == markers.SurfaceManifest:
		manifested = !selected
	case surface == markers.SurfaceGoogleLabels:
		googleLabelled = !selected
	default:
		if !selected {
			return ratifyUntaggable(entry, provider, schema, typeName, inst, recordedProvider)
		}
	}

	prior, decErr := inst.Current.Decode(schema.Block.ImpliedType())
	if decErr != nil {
		entry.Status = StatusMissing
		entry.Detail = fmt.Sprintf("The recorded state does not fit the provider's current schema for %s: %s.", typeName, decErr)
		return entry, carriers{}
	}
	priorVal, _ := prior.Value.UnmarkDeep()
	entry.LiveID = liveIDFrom(typeName, priorVal)

	// GitHub issue #1120 unit 19. The arm-tags surface is answered from the
	// schema, and azapi_resource's schema has a tags argument for every ARM
	// type; whether this object can carry a marker is a property of the ARM
	// type and API version its type argument names. One that takes no tags
	// is migrated the way an untaggable AWS type is (aws_route, the
	// fixture's UNTAGGABLE row, and #364 unit A2's identity record): its
	// identity goes into the record store and no marker is written. The
	// stamp makes the same decision for a planned object (armTagTarget),
	// so a migrated estate and a greenfield one agree.
	var armInBody bool
	if armTagged && !selected {
		inBody, placed, why := projection.ARMTagPlacement(addr, schema.Block, priorVal)
		if !placed {
			untaggable, car := ratifyUntaggable(entry, provider, schema, typeName, inst, recordedProvider)
			untaggable.Detail = why + " It is migrated as an untaggable type is: its identity is recorded in the estate's record store when one is configured."
			return untaggable, car
		}
		armInBody = inBody
	}

	// GitHub issue #1109. A manifest-shape instance has no flat id
	// attribute at all - its whole object is one dynamic argument - so
	// [liveIDFrom] answers "" for it and the report used to print "live
	// id: -" for every custom resource. Its live id is the provider's own
	// documented import id, built from the four natural-key components
	// inside the manifest, which is the same string the sweep files a
	// listed object under and the same one identity resolution renders
	// from a declaration.
	var manifestKey markers.ManifestKey
	if manifested {
		var keyOK bool
		manifestKey, keyOK = markers.ManifestKeyOf(priorVal)
		if keyOK {
			entry.LiveID = kubesweep.ManifestImportID(manifestKey.APIVersion, manifestKey.Kind, manifestKey.Namespace, manifestKey.Name)
		}
	}

	readResp := provider.ReadResource(ctx, providers.ReadResourceRequest{
		TypeName:      typeName,
		PriorState:    priorVal,
		Private:       prior.Private,
		PriorIdentity: prior.Identity,
	})
	if readResp.Diagnostics.HasErrors() {
		entry.Status = StatusMissing
		entry.Detail = fmt.Sprintf("The provider failed while reading this resource from the live system: %s.", readResp.Diagnostics.Err())
		return entry, carriers{}
	}
	if readResp.NewState == cty.NilVal || readResp.NewState.IsNull() {
		entry.Status = StatusMissing
		entry.Detail = "The live system reports that this identity no longer exists."
		return entry, carriers{}
	}

	explained := siblings.siblingExplained(typeName, priorVal, readResp.NewState)
	if drifted := driftedAttrs(schema.Block, priorVal, readResp.NewState, explained); len(drifted) > 0 {
		entry.Status = StatusDrifted
		entry.Drifted = drifted
		entry.Detail = fmt.Sprintf("The live object differs from the state's recorded attributes: %s. Verification does not fix drift; a live-plan after stamping will show it.", joinList(drifted))
	} else {
		entry.Status = StatusVerified
		entry.Detail = "The live object matches the state's recorded attributes."
	}

	sub := residuable{
		provider:     provider,
		schema:       schema,
		typeName:     typeName,
		applied:      readResp.NewState,
		manifestKeys: seedManifestKeys(schema, priorVal),
		identity:     readResp.NewIdentity,
		private:      readResp.Private,
		providerAddr: recordedProvider,
	}
	if selected {
		// The identity lives in the estate's record store, not in a marker:
		// Approve writes sub's applied object there through [located]
		// rather than tag-stamping it. Residue is unaffected either way -
		// see [located]'s doc comment.
		return entry, carriers{located: &located{sub}}
	}
	elig := &eligible{residuable: sub, labelled: labelled, manifested: manifested, armTagged: armTagged, armInBody: armInBody, googleLabelled: googleLabelled}
	if fieldGranular {
		// GitHub issue #1863: the write the state records and the manager
		// it was made under, read from the state's own object, never from
		// a re-read under another manager. See fieldgranular.go.
		ratifyFieldGranular(ctx, req, &entry, elig, providerAddr, schema, typeName, priorVal)
		return entry, carriers{eligible: elig}
	}
	if labelled && req.Clusters != nil {
		// The label write reads the live object's whole metadata through
		// this client, for the keys the provider's read leaves out
		// ([withHiddenMetadata]). Without one it plans from the
		// provider's view alone.
		elig.patcher, elig.patcherErr = manifestPatcher(ctx, req, providerAddr)
	}
	if manifested {
		elig.manifestKey = manifestKey
		elig.fieldManager = manifestFieldManager(priorVal)
		elig.patcher, elig.patcherErr = manifestPatcher(ctx, req, providerAddr)
		if !manifestKey.Complete() {
			// Said here rather than only at Approve, so the READ-ONLY run
			// reports it: a dry run whose whole job is to tell an operator
			// what -approve will do must not stay silent about a resource
			// -approve is going to fail on. The verdict itself stays what
			// the live read made it - the object is there and it does
			// match - because what is missing is this run's ability to
			// NAME it, not the object.
			entry.Detail += fmt.Sprintf(" Its recorded state names no apiVersion, kind and metadata.name, so -approve cannot find the live object to label it: it will report %s failed.", addr)
		} else if elig.patcher == nil {
			entry.Detail += fmt.Sprintf(" No cluster client could be built from provider configuration %s, so -approve cannot write its tofu-estate label: %s.", providerAddr, elig.patcherErr)
		}
	}
	return entry, carriers{eligible: elig}
}

// manifestPatcher is the cluster client one manifest-shape instance's
// label write goes through, from [Request.Clusters], or the error that
// stood in its way. A run whose caller supplied no [Clusters] at all - a
// test, or a command that has not been given the seam - reports the
// absence as the error, because to a manifest-shape resource it is the
// same outcome: no label can be written, and the reason has to be said
// rather than swallowed.
//
// A nil client with a nil error never reaches Approve: the error is
// substituted here.
func manifestPatcher(ctx context.Context, req Request, providerAddr addrs.AbsProviderConfig) (kubesweep.LabelPatcher, error) {
	if req.Clusters == nil {
		return nil, fmt.Errorf("this run was started without a Kubernetes cluster client")
	}
	patcher, err := req.Clusters.LabelPatcher(ctx, providerAddr)
	if err != nil {
		return nil, err
	}
	if patcher == nil {
		return nil, fmt.Errorf("no cluster client was built for %s", providerAddr)
	}
	return patcher, nil
}

// ratifyUntaggable is ratifyOne's verdict for an ADMITTED instance whose
// provider schema offers nowhere to write a marker - GitHub issue #341.
//
// The verdict itself is exactly what it always was, and deliberately so:
// StatusUntaggable, never stamped, never counted as eligible. Untaggability
// is not an identity problem (live/MARKERS.md, and HANDOFF's invariant): the
// association, attachment and membership family is admitted precisely
// because its identity re-derives from tagged parents or from its own
// declaration. What changes is that the run no longer throws away the one
// other thing a migration owes such an instance.
//
// # What was thrown away
//
// A residue attribute is an argument the provider's own Read never returns -
// aws_route53_record.allow_overwrite is the founding case, and
// projection/residue.go's doc comment already named it. Stock OpenTofu never
// notices, because the state file remembers what was sent; issue #73 deletes
// the state file, so the FIRST live-plan after a clean migrate sees it null
// and proposes an update that applying does not settle. Issue #327 closed
// that for stamped resources and could not reach an untaggable one, because
// the only carrier out of Ratify was the one taggability gates.
//
// # No ReadResource here, and that is not an optimisation either
//
// The object handed forward is the state's own, decoded against the
// provider's current schema - the same source [projection.WriteBack] takes an
// applied object from. Three reasons, in order of weight:
//
//  1. It is the RIGHT object. A residue attribute is by definition one no
//     read returns, so a fresh read cannot tell us anything about it that the
//     state does not already say, and the last apply's value is the value.
//  2. Reaching a read here would let an untaggable instance come back
//     MISSING or DRIFTED, moving live-import's reported counts for resources
//     this run was never going to write to.
//  3. A per-instance read for every untaggable instance is new live traffic
//     at migrate time. The classifier's own two reads still happen, at
//     Approve, and only for an instance that has a candidate argument at all.
//
// A store-less run (no live block, or a live block with no record_store)
// builds no carrier, so it behaves exactly as it did before this existed.
func ratifyUntaggable(entry Entry, provider providers.Interface, schema providers.Schema, typeName string, inst *states.ResourceInstance, providerAddr addrs.AbsProviderConfig) (Entry, carriers) {
	entry.Status = StatusUntaggable
	entry.Detail = fmt.Sprintf("%s has no tags argument in the provider's schema, so there is nowhere on it to carry an ownership marker.", typeName)

	prior, decErr := inst.Current.Decode(schema.Block.ImpliedType())
	if decErr != nil {
		// Deliberately NOT StatusMissing: this instance was untaggable before
		// this run tried to decode anything, that verdict is already correct
		// and already reported, and a decode failure here only means no
		// residue can be classified. Downgrading the verdict would move
		// live-import's own UNTAGGABLE count for a reason that has nothing to
		// do with markers.
		entry.Detail += fmt.Sprintf(" Its recorded state does not fit the provider's current schema, so no argument values could be recorded for it either: %s.", decErr)
		return entry, carriers{}
	}
	applied, _ := prior.Value.UnmarkDeep()
	entry.LiveID = liveIDFrom(typeName, applied)

	return entry, carriers{residuable: &residuable{
		provider:     provider,
		schema:       schema,
		typeName:     typeName,
		applied:      applied,
		manifestKeys: seedManifestKeys(schema, applied),
		identity:     prior.Identity,
		private:      prior.Private,
		providerAddr: providerAddr,
	}}
}

// recordBackedType is the one property this whole mechanism keys on, read
// from the same place [projection.WriteBack] reads it after an apply:
// [identity.TypeIdentity.RecordBacked], which tools/row-gen derives from
// live/logical-schemas.json's per-provider store_only gate. There is no list
// of type names here and there must never be one - a provider whose types
// row-gen newly classifies store_only is migrated by this path the moment
// the table regenerates, with nothing in Go to edit.
func recordBackedType(typeName string) bool {
	ti, ok := identity.LookupType(typeName)
	return ok && ti.RecordBacked
}

// secretMaterialType is [recordBackedType]'s companion for GitHub issue
// #365's secrets setting: whether the record this migration would seed holds
// secret material.
//
// Derived from [identity.TypeIdentity.SecretMaterial], from the same table by
// the same lookup, and for [recordBackedType]'s stated reason there is no list
// of type names here and there must never be one.
func secretMaterialType(typeName string) bool {
	ti, ok := identity.LookupType(typeName)
	return ok && ti.SecretMaterial
}

// ratifyRecordBacked is ratifyOne's verdict for a record-backed instance: the
// state's own object, decoded against the provider's current schema and
// carried forward for Approve to seed the record store with.
//
// No ReadResource call is made, and that is not an optimisation. There is
// nothing in the live system to read: the value a record-backed resource has
// was generated once, by the provider, and the state file is the only place
// it has ever existed. hashicorp/random's Read is a pure prior-passthrough,
// so a call would answer with exactly the object handed to it and prove
// nothing - and hashicorp/local's would answer about a file on whichever
// machine ran the migration. The state is the source of truth here in the
// way the live system is the source of truth for a stamped resource, which
// is the same split [projection.WriteBack] makes when it takes the final
// state's object rather than re-reading the provider.
func ratifyRecordBacked(entry Entry, typeName string, schema providers.Schema, inst *states.ResourceInstance, providerAddr addrs.AbsProviderConfig) (Entry, carriers) {
	prior, decErr := inst.Current.Decode(schema.Block.ImpliedType())
	if decErr != nil {
		entry.Status = StatusMissing
		entry.Detail = fmt.Sprintf("The recorded state does not fit the provider's current schema for %s: %s.", typeName, decErr)
		return entry, carriers{}
	}
	// The MARKED object is what goes into the record store, and the unmark
	// here is only for this function's own reads.
	//
	// [states.ResourceInstanceObjectSrc.Decode] re-applies the state's
	// AttrSensitivePaths, so a record-backed instance with a sensitive
	// attribute arrives marked - hashicorp/local marks local_file.content
	// sensitive and local_file is RECORD_BACKED (issue #314), so this is the
	// ordinary case rather than an edge one. [projection.encodeRecordPayload]
	// now splits that value from its sensitivity and persists both, the way
	// a state file persists AttrSensitivePaths beside AttrsJSON; passing it
	// an already-unmarked value would silently drop the sensitivity and
	// leave the first live-plan after a migration proposing a
	// sensitivity-only in-place update forever.
	//
	// liveIDFrom reads attributes out of the object, so it takes the
	// unmarked copy: an identity component is a cloud tag in plaintext and
	// must never be composed from a marked value.
	val, _ := prior.Value.UnmarkDeep()

	entry.Status = StatusUntaggable
	entry.LiveID = liveIDFrom(typeName, val)
	entry.Detail = fmt.Sprintf("%s has no live object to tag: its value IS its identity, so an approved migration seeds this estate's record store from the state's own object for it rather than writing a marker.", typeName)
	return entry, carriers{recordable: &recordable{
		typeName:     typeName,
		value:        prior.Value,
		private:      prior.Private,
		status:       prior.Status,
		schema:       schema,
		providerAddr: providerAddr,
	}}
}

// impliedProviderAddr is the provider configuration this run reaches a
// resource through: the default provider implied by its type ("aws" for
// every "aws_*" type), in the root module, keeping whatever alias the state
// recorded. This is deliberately unconditional on which module res itself
// lives in - a child-module resource inheriting its caller's default
// provider (the common case, and the only case a module block with no
// explicit `providers = {...}` map can produce) resolves exactly the same
// way a root resource does.
//
// It is deliberately not res.ProviderConfig verbatim. A tfstate written by
// an older, unrelated tool - real Terraform, most realistically, which is
// exactly who this package exists to migrate from - records a provider
// address under registry.terraform.io; this run's own plugin cache, and the
// working directory's own "init", know only registry.opentofu.org. Every
// other live-* command resolves a resource's provider from its configuration
// for the same reason, never from a recorded address. A future alias- or
// namespace-aware config lookup could refine this further - a module given
// an explicit `providers = {...}` map that rebinds an alias resolves wrong
// here, same as a root resource on a non-default provider always has - but
// v1 does not need one: the default provider address is what "choudoufu
// init" in this directory already prepared.
//
// "Default" means the configuration's own: the root module's
// required_providers entry for the type's implied local name when it has one
// (configs.Module.ImpliedProviderForUnqualifiedType, the lookup stock makes
// for a resource block with no provider argument), and the hashicorp
// namespace only when it has none. GitHub issue #1120: azure/azapi is not
// in the hashicorp namespace, so the bare implied address,
// registry.opentofu.org/hashicorp/azapi, named a provider nobody publishes
// and "choudoufu init" never installed; every azapi_resource in the Azure
// lane's first stock state files failed to reach its provider and was
// skipped. A configuration cannot have been initialised for an azapi
// resource at all without such an entry, because init resolves the same
// way. cfg nil (a caller with no configuration) keeps the hashicorp default.
func impliedProviderAddr(cfg *configs.Config, res *states.Resource) addrs.AbsProviderConfig {
	return configProviderAddr(cfg, res.Addr.Resource.Type, res.ProviderConfig.Alias)
}

// configProviderAddr is [impliedProviderAddr] for a resource type and alias:
// the root-module provider configuration the configuration's
// required_providers resolve typeName's implied local name to.
func configProviderAddr(cfg *configs.Config, typeName, alias string) addrs.AbsProviderConfig {
	local := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: typeName}.ImpliedProvider()
	provider := addrs.ImpliedProviderForUnqualifiedType(local)
	if cfg != nil && cfg.Module != nil {
		provider = cfg.Module.ImpliedProviderForUnqualifiedType(local)
	}
	return addrs.AbsProviderConfig{
		Module:   addrs.RootModule,
		Provider: provider,
		Alias:    alias,
	}
}

// recordedProviderAddr is the provider configuration address a record this
// migration seeds names: the one the state file recorded (its module path
// and alias), with the provider source replaced by the one this
// configuration's required_providers resolve the type to
// ([configProviderAddr]) when that is the same namespace and type.
//
// GitHub issue #1120. A stock terraform state records its providers under
// registry.terraform.io; a live plan resolves the configuration's,
// registry.opentofu.org, and its write-back records that address on every
// apply. A multi-provider plan scopes each discovery pass to one configured
// address, and the record leg proposes a removed block's record only in the
// pass whose address the record names. Recorded verbatim, every record this
// migration seeded named an address no pass runs, so a removed untaggable
// resource (the Azure estates' role assignment, found only through its
// record) was refused as RECORDED_PROVIDER_ABSENT instead of destroyed.
// Normalised here, once, rather than by an equivalence rule at each reader:
// OpenTofu treats the two hosts as two providers everywhere else, and only
// the configuration can say which one it means.
//
// A configuration that resolves the type to a different namespace or type
// (a fork, or no required_providers entry for a non-hashicorp provider)
// keeps the state's address: nothing here can tell that it is the same
// provider, and an unrecognised address is refused by name downstream.
func recordedProviderAddr(cfg *configs.Config, typeName string, recorded addrs.AbsProviderConfig) addrs.AbsProviderConfig {
	resolved := configProviderAddr(cfg, typeName, recorded.Alias).Provider
	if resolved.Namespace != recorded.Provider.Namespace || resolved.Type != recorded.Provider.Type {
		return recorded
	}
	recorded.Provider = resolved
	return recorded
}

// providerSchemaFor is the provider schema the two schema admission doors
// read, or the error that stood in the way of reaching the provider at all,
// which ratifyOne reports by name rather than as an unadmitted type.
func providerSchemaFor(ctx context.Context, req Request, providerAddr addrs.AbsProviderConfig) (providers.GetProviderSchemaResponse, error) {
	provider, err := req.Providers.ConfiguredProvider(ctx, providerAddr)
	if err != nil {
		return providers.GetProviderSchemaResponse{}, err
	}
	resp := provider.GetProviderSchema(ctx)
	if resp.Diagnostics.HasErrors() {
		return resp, fmt.Errorf("the provider's schema could not be read: %w", resp.Diagnostics.Err())
	}
	return resp, nil
}

// admittedByProviderSchema is the schema-based admission fallback
// internal/live/lint's admitted() already applies at plan/lint time
// (identity.SynthesizeTypeIdentity): a type identity.DefaultTable does not
// cover, but whose identity the provider's own schema settles completely
// from a single required argument, the same way row-gen itself proposes a
// [client-named] row. Without this, live-import refused to even read a
// type that a plain live-plan over the identical configuration admits fine
// - aws_s3_bucket_acl among six sibling aws_s3_bucket_* types, found
// crossing terraform-aws-modules/terraform-aws-s3-bucket's "complete"
// example, none of which have a static table row because the runtime
// schema fallback already covers them everywhere else in this fork.
//
// Fetching the provider or its schema is the caller's ([providerSchemaFor]),
// and a failure there is reported as the provider failure it is, never as
// "no identity knowledge" (GitHub issue #1120).
//
// The claim above - that this is the same admission lint applies - is a
// claim about ONE function, [identity.SynthesizeTypeIdentity], and it was
// briefly false. Issue #331's veto landed inside lint's own admitted() and
// not inside the fallback, so for a day this function admitted a type
// (aws_iam_policy_attachment) that a live-plan over the identical
// configuration refused: live-import migrated it out of a tfstate and
// reported success, and the next plan said it was not admitted. The veto now
// sits in the fallback itself ([identity.NotImportable]), so the equivalence
// this comment asserts is held by construction rather than by two functions
// being kept in step - which is what live/notimportable_routes_test.go
// measures over the whole provider surface.
func admittedByProviderSchema(resp providers.GetProviderSchemaResponse, typeName string) bool {
	_, ok := identity.SynthesizeTypeIdentity(typeName, resp.ResourceTypes, nil)
	return ok
}

// locatedByProviderSchema is ratifyOne's third door into admission,
// alongside a ratified table row ([identity.LookupType]) and a provider-
// served wire identity schema ([admittedByProviderSchema]): a type
// [identity.LocatedType] would route onto the record-located path (GitHub
// issue #270's own admission rule - [identity.MarkerlessTypes] membership,
// no ratified row, and a schema this run can fully record an identity
// from) is a type this run already knows how to verify and record, even
// though neither of the other two doors opens for it.
//
// aws_cognito_user_pool_client is exactly this shape: no ratified table
// row, no wire identity schema the provider serves (so
// [admittedByProviderSchema] answers false), but a documented import ID
// grammar [identity.LocatedIdentityPlanFor] can read
// (tools/importdocs-gen's possessive-of parse of its Import section) that
// [identity.RecordableIdentitySchema] accepts. Before this existed,
// ratifyOne never asked [identity.LocatedType] at all, so a migration
// stamped such a type StatusUnadmittedType and wrote no record for it -
// live-plan's own projection has admitted the identical type through this
// exact door since the commits that cleared [identity.LocatedType]'s own
// conditions for it, so a migrated estate's next live-plan read the
// instance as unclaimed and proposed creating a second one, having never
// been given the chance to record the first.
func locatedByProviderSchema(resp providers.GetProviderSchemaResponse, typeName string) bool {
	schema, ok := resp.ResourceTypes[typeName]
	if !ok || schema.Block == nil {
		return false
	}
	return identity.LocatedType(typeName, map[string]providers.Schema{typeName: schema})
}

func resourceSchema(ctx context.Context, provider providers.Interface, typeName string) (providers.Schema, error) {
	resp := provider.GetProviderSchema(ctx)
	if resp.Diagnostics.HasErrors() {
		return providers.Schema{}, fmt.Errorf("the provider's schema could not be read: %w", resp.Diagnostics.Err())
	}
	schema, ok := resp.ResourceTypes[typeName]
	if !ok || schema.Block == nil {
		return providers.Schema{}, fmt.Errorf("the provider offers no schema for resource type %q", typeName)
	}
	return schema, nil
}

// liveIDFrom is the identity of a decoded state object, following the
// identity table's IdentityAttrs for the type and falling back to "id" -
// the same lookup [github.com/intentius/choudoufu/internal/live/mv] uses.
func liveIDFrom(typeName string, obj cty.Value) string {
	if obj == cty.NilVal || obj.IsNull() || !obj.Type().IsObjectType() {
		return ""
	}
	attrs := []string{"id"}
	if ti, ok := identity.LookupType(typeName); ok && len(ti.IdentityAttrs) > 0 {
		attrs = ti.IdentityAttrs
	}
	for _, name := range attrs {
		if !obj.Type().HasAttribute(name) {
			continue
		}
		v, _ := obj.GetAttr(name).Unmark()
		if v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
			continue
		}
		if s := v.AsString(); s != "" {
			return s
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Deterministic walk order
// ---------------------------------------------------------------------------

func sortedModules(state *states.State) []*states.Module {
	mods := make([]*states.Module, 0, len(state.Modules))
	for _, m := range state.Modules {
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].Addr.String() < mods[j].Addr.String() })
	return mods
}

func sortedResources(mod *states.Module) []*states.Resource {
	out := make([]*states.Resource, 0, len(mod.Resources))
	for _, r := range mod.Resources {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Addr.String() < out[j].Addr.String() })
	return out
}

func sortedInstanceKeys(res *states.Resource) []addrs.InstanceKey {
	keys := make([]addrs.InstanceKey, 0, len(res.Instances))
	for k := range res.Instances {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return res.Addr.Instance(keys[i]).String() < res.Addr.Instance(keys[j]).String()
	})
	return keys
}

func joinList(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
