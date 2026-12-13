// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/format"
)

// LiveOmission is one resource instance that the live projection
// could not read from the live system, in a form this package can render
// without importing the projection builder.
//
// The three fields correspond to projection.Omission's Addr, Reason and
// Detail: the address that was not read, a stable machine-readable reason
// code, and a sentence for an operator.
//
// The json tags are GitHub issue #788's: [LivePlanDocument]'s own
// "omissions[]" marshals this struct directly rather than through a mirror
// type, per the issue's own text ("marshal these same structs...rather than
// re-deriving the data") - it was already exactly the JSON-ready shape the
// issue asks for, just without tags naming the keys.
type LiveOmission struct {
	Addr   string `json:"addr"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// LiveForeign is the foreign classification of one discovery pass, in a
// form this package can render without importing the classifier.
//
// The fields correspond to foreign.Result: the live resources nobody claims,
// the ones that exactly match a declared instance and are offered for
// adoption, the counts belonging to other estates, and - the part that must
// never be dropped for being boring - which resource types the sweep can
// speak for at all.
type LiveForeign struct {
	// Estate is the estate the classification was drawn around.
	Estate string

	// Items are the foreign resources: report only, never deletion
	// candidates.
	Items []LiveForeignItem

	// Candidates are the adoptable ones, each naming the declared address it
	// matches and the command that would claim it.
	Candidates []LiveBindCandidate

	// Removals are the live resources this estate owns at addresses the
	// configuration no longer declares, which the plan below proposes
	// destroying. Unlike everything else in this report they are not
	// report-only: each one is in the prior state the plan ran against.
	Removals []LiveRemoval

	// SweepGaps are the resource types the removal sweep could not
	// enumerate, and SweepCovered the ones it did. An empty Removals list
	// means "nothing undeclared was found among SweepCovered" and nothing
	// more.
	SweepGaps    []LiveSweepGap
	SweepCovered []string

	// Renames are the live resources this estate owns whose marker names a
	// for_each key the configuration no longer declares, paired with the
	// declared instance they are probably the same resource as.
	Renames []LiveRename

	// AmbiguousRenames are the resource blocks where such a pairing exists
	// but is not one-to-one, so no rename is offered.
	AmbiguousRenames []LiveRenameAmbiguity

	// OtherEstates are the per-estate counts. An empty Estate means the
	// resources were counted without their estate being recorded.
	OtherEstates []LiveEstateCount

	// Swept are the resource types that were listed in full.
	Swept []string

	// NativeSweepSkipped is how many admitted types the estate-wide
	// sweep's native per-type leg did not list, because this run did not
	// ask the account-inventory question and this estate's own record
	// store gave a narrower universe to sweep
	// ([discovery.Result.NativeSweepSkipped],
	// the stale-state ruling (#604)). Zero on any run that asked -
	// -adoption-only, or TOFU_LIVE_COLLECT_UNCLAIMED - and on any run with
	// no record store to narrow by.
	//
	// It is rendered rather than kept internal because the difference
	// between "we looked and there is nothing" and "we did not look" is
	// the whole content of this section, and a narrowed run has done less
	// looking than the wording alone implies.
	NativeSweepSkipped int

	// Unswept are the types this classification cannot speak for, with a
	// reason code and a sentence each.
	Unswept []LiveUnsweptType

	// ParentReads are the untaggable children a parent read found (issue
	// #60): resources with no marker and no declared block of their own,
	// found by reading a marked, admitted parent's identity instead. Each
	// says whether it also became a removal - the plan's own resource diff
	// carries the destroy itself for those, and this list is what says a
	// parent read is why.
	ParentReads []LiveParentRead

	// ControllerHeld are the live resources a controller holds rather than
	// a block, on either substrate, with the holder named
	// ([discovery.Result.ControllerHeld]; the 2026-09-26 ruling on #1604):
	// on AWS what ACK or Crossplane made from an object on the cluster side
	// (#1606), on Kubernetes what a Helm release installed (#1607). They
	// are never foreign, never adoptable and never destroyed here, and are
	// rendered so that markers on them read as what they are rather than
	// as nothing.
	ControllerHeld []LiveControllerHeld
}

// LiveControllerHeld is one controller-held live resource, AWS or
// Kubernetes, in one shape.
type LiveControllerHeld struct {
	TypeName    string
	LiveID      string
	DisplayName string

	// Kind is the Kubernetes kind of a Kubernetes object, empty on AWS.
	// The plan names the object by it when set, since that is the name a
	// cluster's operator knows it by.
	Kind string

	// Controller is the controller that holds it (ACK, Crossplane, Helm),
	// and HeldBy that controller and its object, as far as the resource
	// identifies it: "Helm release web/web", "ACK s3 controller
	// (s3-v1.0.14), custom resource in namespace team-a".
	Controller string
	HeldBy     string

	// Addr is the address this estate's marker names, set only when the
	// resource also carries this estate's markers at an address the
	// configuration does not declare.
	Addr string
}

// LiveParentRead is one live child a parent read found.
type LiveParentRead struct {
	TypeName    string
	Parent      string
	ParentAddr  string
	ParentValue string
	LiveID      string
	DisplayName string

	// Removal is true when this finding also entered the prior state as a
	// destroy.
	Removal bool

	// Withheld is why Removal is false, empty when Removal is true.
	Withheld string
}

// LiveForeignItem is one live resource nobody claims.
type LiveForeignItem struct {
	TypeName    string
	LiveID      string
	DisplayName string
	Tags        []LiveTag
	Why         string
}

// LiveBindCandidate is one live resource offered for adoption.
type LiveBindCandidate struct {
	Addr        string
	TypeName    string
	LiveID      string
	DisplayName string
	Tags        []LiveTag

	// Matched are the identity-bearing arguments the live resource and the
	// declared instance agreed on exactly.
	Matched []LiveTag

	// MarkerEstate and MarkerAddress are the tofu-estate and tofu-address
	// values that would adopt the resource.
	MarkerEstate  string
	MarkerAddress string

	// Hint is a one-line command that writes those two tags, empty for a
	// type live mode has no command for.
	Hint string
}

// LivePlanLookalike is one lookalike guard finding in its machine-readable
// form (GitHub issue #2452), the entry type of the "live_lookalikes" array in
// live-plan -json and in show -json of a saved live plan. The names are a
// contract read by terragucci's plan step; add fields, never rename one.
type LivePlanLookalike struct {
	// Address is the declared instance the plan proposes to create, and Type
	// its resource type.
	Address string `json:"address"`
	Type    string `json:"type"`

	// LiveID is the unowned live object's identity and DisplayName its
	// human-facing name, each left out when empty.
	LiveID      string `json:"live_id,omitempty"`
	DisplayName string `json:"display_name,omitempty"`

	// Basis says why the object was matched: "matched_attributes" when
	// identity-bearing arguments agree (MatchedOn lists them),
	// "single_unowned" when it is the only unowned object of a type with no
	// content rule, and "controller_held" when a controller holds the
	// object (HeldBy names it, and no adoption is offered).
	Basis     string                   `json:"basis"`
	MatchedOn []LivePlanLookalikeMatch `json:"matched_on,omitempty"`
	HeldBy    string                   `json:"held_by,omitempty"`

	// MarkerEstate and MarkerAddress are the tofu-estate and tofu-address
	// values that adopt the object instead of creating a duplicate, and
	// AdoptCommand the one-line command that writes them, when this fork has
	// one for the type. All three are left out for a controller-held object.
	MarkerEstate  string `json:"marker_estate,omitempty"`
	MarkerAddress string `json:"marker_address,omitempty"`
	AdoptCommand  string `json:"adopt_command,omitempty"`

	// PostCreateMarker is true when the type takes its markers only after
	// the create returns.
	PostCreateMarker bool `json:"post_create_marker,omitempty"`
}

// LivePlanLookalikeMatch is one argument a lookalike matched on.
type LivePlanLookalikeMatch struct {
	Attribute string `json:"attribute"`
	Value     string `json:"value"`
}

// LivePlanLookalikes converts the guard's findings to their JSON form. It
// returns nil for none, so a caller can leave the key out.
func LivePlanLookalikes(items []LiveLookalike) []LivePlanLookalike {
	if len(items) == 0 {
		return nil
	}
	out := make([]LivePlanLookalike, 0, len(items))
	for _, l := range items {
		e := LivePlanLookalike{
			Address:          l.Addr,
			Type:             l.TypeName,
			LiveID:           l.LiveID,
			DisplayName:      l.DisplayName,
			HeldBy:           l.HeldBy,
			MarkerEstate:     l.MarkerEstate,
			MarkerAddress:    l.MarkerAddress,
			AdoptCommand:     l.Hint,
			PostCreateMarker: l.PostCreateMarker,
		}
		switch {
		case l.HeldBy != "":
			e.Basis = "controller_held"
		case len(l.Matched) > 0:
			e.Basis = "matched_attributes"
		default:
			e.Basis = "single_unowned"
		}
		for _, m := range l.Matched {
			e.MatchedOn = append(e.MatchedOn, LivePlanLookalikeMatch{Attribute: m.Key, Value: m.Value})
		}
		out = append(out, e)
	}
	return out
}

// LiveLookalike is one lookalike guard warning: a declared instance the
// plan actually proposes to create, beside a live resource this estate does
// not own that might be the very thing being duplicated. The fields
// correspond to [foreign.Lookalike].
type LiveLookalike struct {
	// Addr is the declared instance the plan proposes to create - the same
	// address the resource diff's own "will be created" line names.
	Addr     string
	TypeName string

	// LiveID is the unowned live resource's identity, empty when the
	// provider sent no usable one.
	LiveID      string
	DisplayName string

	// Matched are the identity-bearing arguments that confirmed the match,
	// empty for the generic, cardinality-only warning.
	Matched []LiveTag

	// MarkerEstate and MarkerAddress are the tofu-estate and tofu-address
	// values that adopt the live resource instead of creating a duplicate.
	MarkerEstate  string
	MarkerAddress string

	// Hint is the one-line adoption command, empty for a type this fork has
	// no composable tagging verb for. Always empty when HeldBy is set.
	Hint string

	// HeldBy is set when the live resource this create matches is
	// controller-held (GitHub issue #1628): the controller and its object,
	// as [LiveControllerHeld.HeldBy] names it. MarkerEstate,
	// MarkerAddress and Hint are all empty in this case - #1604 ruled a
	// controller-held resource is never offered for adoption, so this
	// warning names it and stops there.
	HeldBy string

	// PostCreateMarker is set when the create's type cannot carry its
	// markers in its create call, so they are written only once the create
	// returns (GitHub issue #1084; the family's
	// [substrate.PostCreateWrite]). An apply killed between the two leaves
	// an object with no markers, and the warning says so (GitHub issue
	// #2009): this guard cannot tell that object apart from any other
	// unowned one.
	PostCreateMarker bool
}

// LiveRemoval is one live resource this estate owns and no longer
// declares, which the plan proposes destroying.
type LiveRemoval struct {
	// Addr is where it sits in the prior state, which is the address the
	// plan's own destroy line names.
	Addr string

	TypeName    string
	LiveID      string
	DisplayName string

	// Marker is the tofu-address value it carries, escaped as stored.
	Marker string

	// BlockGone distinguishes a deleted resource block from a block that no
	// longer expands to this instance key.
	BlockGone bool

	// Swept is true when the estate-wide sweep found it, which is the case a
	// config-driven scan cannot see at all.
	Swept bool

	// Why is one sentence saying what makes it a removal.
	Why string
}

// LiveSweepGap is one resource type the removal sweep could not cover.
type LiveSweepGap struct {
	TypeName string
	Reason   string
	Detail   string
}

// LiveRename is one live resource that may have moved to a new for_each
// key, with the command that would move its marker.
type LiveRename struct {
	// OldAddr is the address the live marker claims and NewAddr the declared
	// instance nothing claimed, both unescaped.
	OldAddr string
	NewAddr string

	TypeName    string
	LiveID      string
	DisplayName string

	// Command is the exact live-mv invocation, quoted for a shell.
	Command string
}

// LiveRenameAmbiguity is one resource block whose orphans and unclaimed
// declared instances do not pair one-to-one.
type LiveRenameAmbiguity struct {
	Block string

	// Live are the orphaned live resources, as "marker (live ID)".
	Live []string

	// Declared are the addresses nothing claimed.
	Declared []string

	// Detail is one sentence saying what the obstacle is.
	Detail string
}

// LiveEstateCount is how many live resources another estate owns.
type LiveEstateCount struct {
	Estate string
	Count  int
	Types  []string
}

// LiveUnsweptType is one resource type whose live population is unknown.
type LiveUnsweptType struct {
	TypeName string
	Reason   string
	Detail   string
}

// LiveTag is one key/value pair: a resource tag, or an argument a
// content match was made on.
type LiveTag struct {
	Key   string
	Value string
}

// LiveUnowned is one live resource the projection refused to admit: it
// sits at the identity a declared resource names and carries no ownership
// marker for this estate. The fields correspond to projection.Unowned, plus
// the two tag values that would adopt it, worked out by the caller.
//
// The json tags are GitHub issue #788's "unowned[]": Addr, TypeName and
// LiveID are the declared address, the type and "the identity" the Ask
// names; HeldBy is "the tofu-estate...it does carry (if any)"; MarkerEstate
// and MarkerAddress together are "the exact tag write that would adopt it".
// There is deliberately no field for a carried tofu-address: unlike
// tofu-estate, nothing upstream of this struct (projection.Unowned,
// internal/live/projection/ownership.go) reads or keeps whatever
// tofu-address tag the live object happens to carry - the check that
// produces an Unowned entry only ever asks "does this carry OUR marker",
// never "what does its own tofu-address say" - so there is no value here
// to marshal honestly. Adding one would mean teaching the ownership check
// itself a new read, which is out of this issue's own file scope
// (live_plan.go, live_plan_test.go, this file) and a bigger change than a
// JSON tag.
type LiveUnowned struct {
	// Addr is the declared instance whose identity found it.
	Addr string `json:"addr"`

	// TypeName is the resource type and LiveID the identity the live
	// resource was read with, which is the handle a human needs to go look
	// at it.
	TypeName string `json:"type"`
	LiveID   string `json:"identity"`

	// HeldBy is the tofu-estate marker the live resource carries, empty when
	// it carries none. A non-empty value means the resource is owned, just
	// not by this run.
	HeldBy string `json:"tofu_estate,omitempty"`

	// MarkerEstate and MarkerAddress are the tofu-estate and tofu-address
	// values that would adopt the resource, both empty when adoption is not
	// this run's to offer: the resource belongs to another estate, or this
	// run has no estate name to write.
	MarkerEstate  string `json:"adopt_tofu_estate,omitempty"`
	MarkerAddress string `json:"adopt_tofu_address,omitempty"`
}

// LivePolicyDeclared is one declared instance whose admission or tag
// handling GitHub issue #67's policy governed with a non-default verb -
// projection.PolicyOutcome, in a form this package can render without
// importing the projection builder.
type LivePolicyDeclared struct {
	Addr     string
	TypeName string

	// Tagged says which declared quadrant: declared_tagged when true,
	// declared_untagged when false.
	Tagged bool

	Verb string
}

// LivePolicyWithheld is one owned-but-undeclared resource
// (undeclared_tagged) a non-default policy verb kept out of the removal
// sweep - discovery.OwnedResource with a PolicyVerb set, mirrored into
// LiveRemoval's shape plus the verb and the withheld sentence.
type LivePolicyWithheld struct {
	TypeName    string
	LiveID      string
	DisplayName string
	Marker      string
	Verb        string
	Withheld    string
	// Quadrant is the policy attribute Verb came from. Empty reads as
	// undeclared_tagged, the only quadrant this list held before #1885.
	Quadrant string
}

// LiveUntagged is one resource instance a declared_tagged = "untag"
// verb released a tag key from - projection.UntagRelease, in this package's
// own shape. Per instance, not per block: the node writer decides each
// instance on its own, so a count or for_each block can have some instances
// here and some not (GitHub issue #1002).
type LiveUntagged struct {
	Addr         string
	Key          string
	EstateMarker bool
}

// LiveReleased is one owned-but-undeclared resource GitHub issue #67's
// undeclared_tagged = "untag" verb released a tag key from for real, during
// apply - internal/live/untag.Outcome, in this package's own shape.
//
// Distinct from [LiveUntagged]: that type reports a declared_tagged
// block's tag removal from the plan that proposes it, since the ordinary
// apply graph performs the write and a plan showing it is a true
// prediction. This resource has no configuration block and no graph node,
// so there is nothing to predict - only [liveRunner.AfterApply]'s own
// report, after a real apply, of what actually happened. OK false means
// the resource was left exactly as it was found; nothing here ever falls
// back to destroying it.
type LiveReleased struct {
	TypeName     string
	LiveID       string
	DisplayName  string
	Marker       string
	Key          string
	EstateMarker bool
	OK           bool
	Detail       string
}

// LiveReconcileCandidate is one live resource GitHub issue #67's
// undeclared_untagged = "delete" scoped account reconciliation would
// destroy - discovery.ReconcileCandidate, rendered with identity evidence
// per the issue's "no aggregate count without the roster" rule.
type LiveReconcileCandidate struct {
	TypeName    string
	LiveID      string
	DisplayName string

	// Withheld is why this candidate is on the roster and still will not
	// be destroyed by this run - today, only this run's -target / -exclude
	// leaving it out of the plan graph (GitHub issue #1257). Empty for a
	// candidate this run would destroy, which is every candidate on an
	// untargeted run.
	Withheld string
}

// LiveReconcileGap is one scope-selected type the reconciliation pass
// could not enumerate.
type LiveReconcileGap struct {
	TypeName string
	Reason   string
	Detail   string
}

// LiveReconcile is the outcome of one scoped account-reconciliation
// pass, when the resolved policy asked for one.
type LiveReconcile struct {
	Ran               bool
	Roster            []LiveReconcileCandidate
	Gaps              []LiveReconcileGap
	Threshold         int
	ThresholdExceeded bool
}

// LivePolicyReport is everything GitHub issue #67's policy block did
// this run beyond today's fixed behavior. Every field is empty on a run
// with no policy block, or one that only ever names default verbs - which
// is what makes "omitted policy = byte-identical current behavior" visible
// in the rendered output and not only in the underlying data.
type LivePolicyReport struct {
	Declared  []LivePolicyDeclared
	Withheld  []LivePolicyWithheld
	Untagged  []LiveUntagged
	Released  []LiveReleased
	Reconcile LiveReconcile
}

// Empty reports whether there is nothing to render.
func (r LivePolicyReport) Empty() bool {
	return len(r.Declared) == 0 && len(r.Withheld) == 0 && len(r.Untagged) == 0 && len(r.Released) == 0 && !r.Reconcile.Ran
}

// LiveProgress is one discovery heartbeat, already throttled by the
// caller: how many resource types have been scanned in total and how many
// live resources scanning has found, as of the type named in TypeName. It
// mirrors [discovery.ProgressEvent] rather than importing that package,
// the same way every other type in this file carries the projection and
// foreign packages' data across without importing them - see this file's
// other Live* types.
type LiveProgress struct {
	TypeName       string
	TypesScanned   int
	ResourcesFound int
}

// LivePlanBoundSource is which of this fork's admission paths supplied a
// [LivePlanBound] entry's identity - GitHub issue #788's own vocabulary for
// "bound[]", independent of issue #790's rung vocabulary for live-check
// (tag-governable / declaration-carried / record-only): the two issues were
// worked in parallel over the same identity and discovery packages, and
// #788's Ask defines these four values on its own terms rather than
// borrowing #790's. A shared enum may make sense once both have landed and
// someone can see both call sites at once; inventing one now, from one
// side, would be guessing at the other issue's needs.
type LivePlanBoundSource string

const (
	// LivePlanBoundMarker means this instance's identity came from the
	// estate-wide marker sweep (internal/live/discovery): the live object
	// carried this estate's tofu-estate/tofu-address tags, and that is how
	// the plan found it. This is the tag-governed path IAM can condition on.
	//
	// More precisely, it means the sweep is what this instance was WAITING
	// on: [liveBoundReport in package command] classifies by the
	// pre-sweep identity.ClassNeedsDiscovery set, which is the only thing
	// left once binding has rewritten the resolution. An instance the
	// sweep did not bind can still be materialized from its record by
	// GitHub issue #364's record-first read and reach a reader here.
	//
	// GitHub issue #1014 measured how common that is: it is the ORDINARY
	// case, and a lagging tag index is only the rare one. Every
	// marker-governed instance an apply has written an identity record for
	// is taken out of the sweep's binding demand before the sweep runs
	// (edge 3 of GitHub issue #388's plan-node seam,
	// discovery.Request.RecordBackedAddrs, on unless
	// CHOUDOUFU_NODE_RESOLVE=0), so from the first plan after an apply
	// onwards the record locates the object and the marker on the object
	// the projection reads back is what verifies it
	// (internal/live/projection's checkOwnership, recordFirst). "marker" on
	// such a row is therefore true of what governs the instance and of
	// what the binding was checked against, and approximate about what
	// found it.
	//
	// The [LivePlanBound.Identity] such a row carries is the record's, and
	// names the same live object either way; only the provenance this
	// value states is approximate. GitHub issue #967 found it while
	// fixing the identity and deliberately did not move it: narrowing
	// this value is a change to what an existing key MEANS, which needs
	// its own issue and its own word with the consumers.
	LivePlanBoundMarker LivePlanBoundSource = "marker"

	// LivePlanBoundRecord means this instance's identity came from the
	// estate's own record store rather than from a tag on the object
	// itself (identity.ClassRecordBacked / identity.ClassRecordLocated -
	// GitHub issues #73 and #270). Never produced by
	// [liveBoundReport in package command]'s own "-estate" form,
	// which has no live block and therefore never opens a record store -
	// see that function's own doc comment for why the value stays defined
	// here anyway.
	LivePlanBoundRecord LivePlanBoundSource = "record"

	// LivePlanBoundDerived means this instance's identity was computed
	// straight from configuration - a name already in the resource block,
	// or a formula over parent resources' own live IDs
	// (identity.ClassConcrete / identity.ClassParentDerived) - with no
	// marker sweep and no record store involved at all.
	LivePlanBoundDerived LivePlanBoundSource = "derived"

	// LivePlanBoundCache means this instance's identity was answered from
	// GitHub issue #685's local state cache
	// (projection.Options.StateCache) instead of a live read this run
	// made. Never produced by live-plan's own "-estate" form: that
	// pipeline "neither reads nor writes the #685 state cache" by design
	// (this fork's own doc comment on LivePlanCommand), so every bound
	// entry this command emits reflects a read made THIS run, live. The
	// value stays defined for the day plain "choudoufu plan"/"apply"
	// under a live block (live_mode.go's own pipeline, which does open
	// the cache) grows the same -json document.
	LivePlanBoundCache LivePlanBoundSource = "cache"
)

// LivePlanBound is one declared instance the projection actually admitted
// into prior state, and how - GitHub issue #788's "bound[]".
type LivePlanBound struct {
	// Addr is the declared instance's own address.
	Addr string `json:"addr"`

	// TypeName is the resource type.
	TypeName string `json:"type"`

	// Identity is the live id this instance bound to - an ARN, a
	// server-assigned ID, or whatever join the type's own identity
	// convention produces (live/MARKERS.md and the identity table govern
	// the shape). It is whatever the projection actually matched on:
	// [projection.Result.BoundIdentity], not the pre-projection
	// [identity.Resolution.ImportID], which for three of the four
	// [LivePlanBoundSource] paths is empty at the moment the row is built.
	//
	// ALWAYS PRESENT on the wire since GitHub issue #967, including as ""
	// - no omitempty, deliberately. It used to be omitted whenever it was
	// empty, which made the one row shape that was FOUND by its live
	// identity (a marker-bound instance) the one shape that could not
	// state it, and left a reader joining on Addr instead. behold pairs a
	// bound row with the live-ls item carrying the same id, so a key that
	// comes and goes with the tag index's freshness is worse for it than
	// a key that is sometimes "".
	//
	// Empty for exactly one shape: a record-backed instance (GitHub issue
	// #73, identity.ClassRecordBacked), whose values live in the estate's
	// record store and which has no cloud object for an id to name. Never
	// invented for one - a row with no live id says so.
	Identity string `json:"identity"`

	// IdentityValues is the identity broken out one component at a time -
	// [identity.Resolution.IdentityValues] - when the resolver kept that
	// form; nil whenever it did not (a marker-bound instance carries only
	// the joined Identity string, never this map - see
	// [identity.Resolution.IdentityValues]'s own doc comment).
	IdentityValues map[string]string `json:"identity_values,omitempty"`

	// Source is which admission path supplied Identity.
	Source LivePlanBoundSource `json:"source"`
}

// LivePlanDocument is live-plan -json's own structured snapshot (GitHub
// issue #788): the three live sections a stock plan's "-json" has no
// notion of at all, plus enough of a header that a reader can tell what
// produced it. The concrete consumer the issue names, behold
// (github.com/INTENTIUS/behold), reads exactly this: bound is the green
// paint, unowned is the amber, omissions is the blue, and anything this
// document does not cover is the "did not look" it renders honestly rather
// than guessing at.
//
// Deliberately NOT the stock plan-representation JSON format ("choudoufu
// show -json" of a saved plan, internal/command/jsonplan): this command
// refuses -out (liveRejections, live_mode.go) and so never has a
// saved plan to represent that way, and the issue's own text says as much
// - "the stock plan's -json...can stay separate. This is about the live
// sections that stock has no equivalent of." This document is printed on
// its own by [LivePlanJSON.Document], the same way
// [VersionMixed.printJsonVersion] prints the version command's own single
// JSON object rather than a line of [NewJSONView]'s general UI-message
// stream - see that method's own doc comment for why mixing the two
// protocols on one stdout would serve neither.
type LivePlanDocument struct {
	// Estate is this run's estate name, exactly as [LivePlanBound],
	// omissions and unowned were all computed against - empty only when
	// the run had none to search by, which every other section already
	// degrades gracefully for (see liveEstateFor's own callers).
	Estate string `json:"estate"`

	// ChoudoufuVersion is this fork's own release tag (tfversion.Fork),
	// empty on a development build - the same value the version command's
	// human-readable output names "choudoufu %s" and its own "-json"
	// output does not carry at all (views/version.go's versionOutput has
	// no field for it). A snapshot naming what produced it needs this even
	// when the version command's own JSON does not yet.
	ChoudoufuVersion string `json:"choudoufu_version"`

	// UpstreamVersion is the pinned OpenTofu base version this build's
	// engine is (tfversion.String(), the same value the version command's
	// human output prints as "OpenTofu v%s" and its JSON output carries as
	// "terraform_version") - the other half of "what produced it": a
	// choudoufu release and the upstream OpenTofu release it forked its
	// engine from are two different version numbers, and a renderer
	// comparing behaviour across snapshots needs to know both.
	UpstreamVersion string `json:"upstream_version"`

	// ObservedAt is when this run's live read started, RFC 3339 in UTC.
	// live-graph -from-plan (GitHub issue #2285) stamps the facts it takes
	// from this document with it, and an older document without it leaves
	// them unstamped.
	ObservedAt string `json:"observed_at,omitempty"`

	// Bound is every declared instance the plan admitted into prior state,
	// and how - see [LivePlanBound].
	Bound []LivePlanBound `json:"bound"`

	// Omissions is every declared instance the plan could not read from
	// the live system, and why - the same value the human-readable
	// "Omissions" section already renders as prose ([LiveOmission]).
	Omissions []LiveOmission `json:"omissions"`

	// Unowned is every live resource found at a declared identity without
	// this estate's marker - the same value the human-readable "Unowned"
	// section already renders as prose ([LiveUnowned]).
	Unowned []LiveUnowned `json:"unowned"`

	// Foreign is every live resource the estate-wide sweep found that nobody
	// claims - the machine-readable half of the "Not swept" / unclaimed prose
	// the human render already prints.
	//
	// It was absent from this document until #1197. The run computed it, the
	// human render showed it, and every machine reader - live-discover, and
	// INTENTIUS/chant's choudoufuLivePlan activity - had no way to ask "what
	// does nobody claim", even though the answer was in hand at the moment
	// this document was built. A category the document does not carry cannot
	// be selected on either, so this is the prerequisite for any account-side
	// filter.
	//
	// Empty on a run that did not ask the account-bounded question: the sweep
	// is only performed under -adoption-only or TOFU_LIVE_COLLECT_UNCLAIMED,
	// and an observation run has nothing to report here rather than a silent
	// zero meaning "nothing foreign exists". [LivePlanDocument.Swept] is what
	// says which types were actually listed, and it is the field to read
	// before concluding anything from an empty list.
	Foreign []LivePlanForeign `json:"foreign"`

	// Adoptable is every live resource the estate-wide sweep matched to a
	// declared instance BY CONTENT - the identity-bearing arguments agree
	// exactly, and the object carries no marker for this estate - the
	// same rows the human-readable "Adoptable" section renders
	// ([LiveBindCandidate]). GitHub issue #962: a declared aws_vpc
	// whose identity the server assigns lands in Omissions as
	// NEEDS_DISCOVERY, and until this field existed the document had no
	// row for the live VPC the sweep had already matched to it, while the
	// -adoption-only human render did. The two sections are disjoint on
	// purpose: Unowned is a live object read at an identity the
	// configuration DECLARES; Adoptable is one the sweep FOUND for a
	// declaration that declares no identity at all.
	//
	// Empty on any run that did not ask the account-inventory question
	// (an ordinary plan without TOFU_LIVE_COLLECT_UNCLAIMED, see
	// collectUnclaimedSetting), which is why Swept below travels with it.
	Adoptable []LivePlanAdoptable `json:"adoptable"`

	// Swept is every resource type the estate-wide sweep listed in full
	// on this run - the same list the human-readable "Foreign resources"
	// section counts. A consumer reads an empty Adoptable against it: no
	// rows with the declared type in Swept means the sweep looked and
	// found no match; no rows with Swept empty means this run did not
	// look, and "choudoufu plan -adoption-only" or
	// TOFU_LIVE_COLLECT_UNCLAIMED=1 is how to ask.
	Swept []string `json:"swept"`

	// ControllerHeld is every live resource this run found held by a
	// controller rather than a block (the 2026-09-26 ruling on #1604): on
	// AWS made by ACK or Crossplane from an object on the cluster side
	// (#1606), on Kubernetes installed by a Helm release (#1607). Never in
	// Foreign or Adoptable and never proposed for destroy. Absent when
	// there are none; -filter does not narrow it.
	ControllerHeld []LivePlanControllerHeld `json:"controller_held,omitempty"`

	// LiveLookalikes is the lookalike guard's findings as data (GitHub issue
	// #2452): the same entries the human view prints under "Possible
	// duplicates", and the same array "show -json" prints under the same key
	// for a saved live plan. Absent when the guard found nothing; -filter
	// does not narrow it.
	LiveLookalikes []LivePlanLookalike `json:"live_lookalikes,omitempty"`

	// Filter is the -filter categories this document was narrowed to
	// (GitHub issue #1197), in unowned, adoptable, foreign order. Absent
	// when no filter was given. When present, a category it does not name
	// is null above: left out by the filter, not found empty. A selected
	// category that matched nothing is [].
	Filter []string `json:"filter,omitempty"`

	// Diagnostics is every warning and error this run raised outside the
	// three sections above - a state file present but not consulted, a
	// provider version skew warning, and so on. It exists so that -json
	// can be the ONLY thing printed on a successful run without silently
	// dropping something [Run] would otherwise have told a human: see
	// [LivePlanJSON.Document]'s own caller
	// (LivePlanCommand.livePlan's jsonRequested branch) for why the
	// ordinary human-readable diagnostic rendering is skipped precisely
	// when this document exists to carry the same information instead.
	// Empty on the common run: most of this fork's own findings already
	// have a home in Omissions or Unowned above and never reach a bare
	// diagnostic at all.
	Diagnostics []LivePlanDiagnostic `json:"diagnostics,omitempty"`
}

// LivePlanAdoptable is one content-matched live resource in
// [LivePlanDocument.Adoptable]: [LiveBindCandidate] in the wire form
// INTENTIUS/chant's terraform lexicon reads (chant #2168), which is why the
// field names follow [LiveUnowned]'s rather than the Go type's - a
// consumer that already handles an unowned row handles this one with the
// same code, plus the match.
// LivePlanForeign is one live resource nobody claims, in the shape a machine
// reader consumes. Field names follow [LivePlanAdoptable]'s for the same
// reason that one follows [LiveUnowned]'s: a consumer that already
// handles an unowned or adoptable row handles this one with the same code.
//
// The difference from [LivePlanAdoptable] is the whole point of the category:
// an adoptable resource matched a declared instance exactly, and this one
// matched nothing. There is no address to adopt it to and no marker pair to
// write, which is why neither field appears here.
type LivePlanForeign struct {
	// TypeName and LiveID are the resource type and the identity the live
	// resource was found with.
	TypeName string `json:"type"`
	LiveID   string `json:"identity"`

	// DisplayName is the human-facing name the render shows, when the type
	// has one distinct from its identity.
	DisplayName string `json:"display_name,omitempty"`

	// HeldBy is the tofu-estate marker the resource carries, empty when it
	// carries none - the same field [LiveUnowned] uses under the same
	// name, read the same way. A foreign resource carries no marker for THIS
	// estate by construction; a non-empty value here means another estate
	// owns it, which is exactly what a reader chasing a mis-owned resource
	// is looking for.
	HeldBy string `json:"tofu_estate,omitempty"`

	// Why is the sweep's own one-line reason this resource counts as
	// unclaimed, carried verbatim rather than re-derived.
	Why string `json:"why,omitempty"`
}

// LivePlanControllerHeld is one row of [LivePlanDocument.ControllerHeld].
type LivePlanControllerHeld struct {
	TypeName    string `json:"type"`
	LiveID      string `json:"identity"`
	DisplayName string `json:"display_name,omitempty"`

	// Kind is a Kubernetes object's kind, absent on AWS.
	Kind string `json:"kind,omitempty"`

	// Controller is ACK, Crossplane or Helm; HeldBy names the controller
	// and its object, the same words and the same key live-ls -json uses.
	Controller string `json:"controller"`
	HeldBy     string `json:"held_by"`

	// Addr is the address this estate's marker names, when the resource
	// also carries this estate's markers for an undeclared address.
	Addr string `json:"addr,omitempty"`
}

type LivePlanAdoptable struct {
	// Addr is the declared instance the live resource matched.
	Addr string `json:"addr"`

	// TypeName and LiveID are the resource type and the identity the live
	// resource was found with - what "adopt with" below writes the two
	// markers onto.
	TypeName string `json:"type"`
	LiveID   string `json:"identity"`

	// Matched are the identity-bearing arguments the live resource and the
	// declared instance agreed on exactly, in the order the matcher
	// compared them - the "matched on:" line of the human render.
	Matched []LivePlanMatchedArgument `json:"matched"`

	// MarkerEstate and MarkerAddress are the tofu-estate and tofu-address
	// values that adopt the resource, the same pair [LiveUnowned]
	// carries under the same names.
	MarkerEstate  string `json:"adopt_tofu_estate"`
	MarkerAddress string `json:"adopt_tofu_address"`

	// AdoptCommand is the one-line AWS CLI command that writes those two
	// tags, exactly as the human render prints it after "adopt with:",
	// empty for a type live mode has no command for. Informational: a
	// consumer that writes markers itself uses the two fields above.
	AdoptCommand string `json:"adopt_command,omitempty"`
}

// LivePlanMatchedArgument is one argument a content match rested on.
type LivePlanMatchedArgument struct {
	Attribute string `json:"attribute"`
	Value     string `json:"value"`
}

// LivePlanDiagnostic is one warning or error a live-plan -json run raised,
// in the minimal form [LivePlanDocument.Diagnostics] carries them in. Not
// [jsonentities.Diagnostic] (the general UI-message stream's own
// diagnostic shape, snippet and all) on purpose: that type's extra detail
// - source ranges, config snippets - answers "where in the configuration"
// for a diagnostic tied to one, and every diagnostic this specific field
// carries is a run-level finding (a state file sitting in the working
// directory, a provider version skew) with no configuration range to
// point at in the first place.
type LivePlanDiagnostic struct {
	// Severity is "error" or "warning" (tfdiags.Diagnostic.Severity's own
	// String()).
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail,omitempty"`
}

// LivePlan renders the parts of live-plan's output that have no
// equivalent in a stock plan. The plan itself is rendered by the ordinary
// [Plan] view, so that live-plan and plan produce identical output for
// the part they have in common.
type LivePlan interface {
	// Progress reports one discovery heartbeat. It is the only method on
	// this interface that writes to stderr rather than stdout: a heartbeat
	// exists to prove a slow, silent sweep is still running, not to become
	// part of the plan's own output, and it must never appear in anything a
	// script reads from this command's stdout. The caller decides how often
	// to call it; every call here is rendered.
	Progress(p LiveProgress)

	// Omissions reports the instances that are missing from the projection,
	// which is why the plan that follows proposes to create them.
	Omissions(oms []LiveOmission)

	// Unowned reports the live resources found at declared identities
	// without this estate's marker: which of them a tag write adopts, and
	// which are simply in the way of the create the plan proposes.
	Unowned(items []LiveUnowned)

	// Foreign reports the live resources the estate does not own: what was
	// found, what could be adopted, and which types the sweep covered.
	Foreign(rep LiveForeign)

	// Policy reports what GitHub issue #67's policy block did this run:
	// which declared instances a non-default verb governed, which
	// undeclared_tagged resources a non-default verb withheld from the
	// sweep, which resources released a tag key, and the scoped
	// account-reconciliation roster when undeclared_untagged = "delete"
	// ran. A no-op when rep.Empty().
	Policy(rep LivePolicyReport)

	// GuidedFallback reports why a pass that had guided discovery
	// configured (issue #64) fell back to today's full sweep instead of
	// using it - a stale, missing or unreadable hint in the estate's
	// record store, in one sentence from
	// [discovery.Result.GuidedFallback]. reason is empty whenever guided
	// discovery was never configured for this pass, or whenever it engaged
	// successfully, and an empty reason renders nothing: this is
	// informational only, never a warning that something is wrong with the
	// plan itself, which the fallback's own safety argument (a stale or
	// missing hint costs one full re-read, never a wrong plan) is what
	// makes true.
	GuidedFallback(reason string)

	// Lookalikes reports the lookalike guard's findings: planned creates
	// that might duplicate a live resource this estate does not own, each
	// naming the resource and the adoption remedy. Printed last, immediately
	// above the plan itself, so the warning sits right next to the create it
	// is about.
	Lookalikes(items []LiveLookalike)

	// KubernetesDryRun reports the server-side dry run of every planned
	// kubernetes_manifest create or update (GitHub issue #1081, item 3):
	// one line per object, what the API server said when asked to write
	// exactly the planned object with dryRun=All. Printed above the plan,
	// beside the creates and updates it is evidence about. An empty list
	// renders nothing: a plan with no such object has nothing to report,
	// and a plan the server refused is a diagnostic, not a section.
	KubernetesDryRun(items []LiveKubernetesDryRun)

	// Adoption reports the whole adoption question - what can be adopted,
	// what cannot, and why - for GitHub issue #587's "-adoption-only" mode.
	// The pipeline calls it on every live run; only
	// [LiveAdoptionHuman] renders it, and that view renders nothing
	// else. See live_adoption.go.
	Adoption(rep LiveAdoption)

	// Document prints GitHub issue #788's live-plan "-json" output: one
	// object carrying the estate name, this fork's and OpenTofu's own
	// versions, and the bound/omissions/unowned sections as data instead
	// of prose - see [LivePlanDocument]'s own doc comment for the whole
	// shape and for why it does not reuse the fields above verbatim even
	// though two of them (Omissions, Unowned) already carry exactly this
	// data.
	//
	// Every implementation but [LivePlanJSON] no-ops here: a human or
	// adoption-ledger run has nothing to marshal and nowhere in its own
	// output this document would belong. It returns whether the print
	// succeeded, the same convention [Version.PrintVersion] uses for the
	// version command's own bespoke JSON output - the one other command in
	// this package whose "-json" is a single marshaled object rather than
	// a line in [NewJSONView]'s general UI-message stream.
	Document(doc LivePlanDocument) bool
}

// NewLivePlan returns the human-readable implementation. GitHub issue
// #788's document (LivePlanCommand.livePlan's own jsonRequested branch) uses
// [NewLivePlanJSON] instead; this constructor's own Document method is
// a no-op, since nothing about a human-readable run ever calls it.
func NewLivePlan(view *View) LivePlan {
	return &LivePlanHuman{view: view}
}

// NewLivePlanFiltered is [NewLivePlan] narrowed to the report
// categories filter names (GitHub issue #1197's -filter). An empty filter is
// exactly [NewLivePlan].
//
// Only the three category sections are narrowed - Unowned, Adoptable and the
// foreign items - and a selected category with nothing in it says so in a
// line of its own, so that a filter matching nothing never reads as silence.
// Everything else the report prints (omissions, removals, sweep gaps, renames,
// policy, lookalikes) and the resource diff itself are untouched: a filter
// narrows the report, never the plan.
func NewLivePlanFiltered(view *View, filter arguments.ReportFilter) LivePlan {
	return &LivePlanHuman{view: view, filter: filter}
}

// LivePlanHuman writes the omissions section as a titled block above the
// plan, in the same stream and with the same width and colouring rules as the
// plan renderer itself.
type LivePlanHuman struct {
	view *View

	// filter is -filter's category set; empty renders every category. See
	// [NewLivePlanFiltered].
	filter arguments.ReportFilter
}

var _ LivePlan = (*LivePlanHuman)(nil)

// NewLivePlanJSON returns live-plan -json's own renderer (GitHub issue
// #788). Every method but Document is a no-op: the prose those other
// methods print (Progress's heartbeat, Foreign, Policy, GuidedFallback,
// Lookalikes, and Omissions/Unowned themselves - their DATA reaches a
// reader through the one document instead) has no place beside a
// machine-readable run, and printing some of it as text next to a JSON
// document would leave stdout neither one thing nor the other - the same
// reasoning [LivePlanCommand.livePlan]'s own jsonRequested doc comment
// gives for skipping the ordinary resource-diff rendering too. A caller
// that wants foreign/policy detail as data does not have it from this
// command yet. Lookalike findings are the exception: they reach the
// document through [LivePlanDocument.LiveLookalikes] (GitHub issue #2452).
func NewLivePlanJSON(view *View) LivePlan {
	return &LivePlanJSON{view: view}
}

// LivePlanJSON marshals and prints [LivePlanDocument] as one
// indented JSON object, the same way [VersionMixed.printJsonVersion]
// prints the version command's own single object - not through
// [NewJSONView]'s hclog-based UI-message stream every OTHER "-json" view
// in this package writes through. That stream's envelope (one line per
// message, each tagged with a "type" - a resource diff, a diagnostic, a
// hook) has no slot this document fits without inventing a new message
// type for a document that is not a stream of anything; printing it
// directly, once, is both simpler and matches what a renderer reading
// exactly this document (behold, the issue's own named consumer) actually
// wants: one parse, one object, done.
type LivePlanJSON struct {
	view *View
}

var _ LivePlan = (*LivePlanJSON)(nil)

func (v *LivePlanJSON) Progress(LiveProgress)                   {}
func (v *LivePlanJSON) Omissions([]LiveOmission)                {}
func (v *LivePlanJSON) Unowned([]LiveUnowned)                   {}
func (v *LivePlanJSON) Foreign(LiveForeign)                     {}
func (v *LivePlanJSON) Policy(LivePolicyReport)                 {}
func (v *LivePlanJSON) GuidedFallback(string)                   {}
func (v *LivePlanJSON) Lookalikes([]LiveLookalike)              {}
func (v *LivePlanJSON) KubernetesDryRun([]LiveKubernetesDryRun) {}
func (v *LivePlanJSON) Adoption(LiveAdoption)                   {}

// Document is this view's whole reason to exist: marshal doc and print it,
// exactly once. Modeled on [VersionMixed.printJsonVersion] down to the
// indent and the error handling - a marshal failure here would mean a
// field in [LivePlanDocument] cannot round-trip through encoding/json at
// all (every field is a plain string, map or slice of one of these
// structs; there is no channel, func or cyclic pointer anywhere in this
// type for MarshalIndent to choke on), so this is defensive rather than an
// expected failure mode.
func (v *LivePlanJSON) Document(doc LivePlanDocument) bool {
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		_, _ = v.view.streams.Eprintln(fmt.Sprintf("\nError marshalling JSON: %s", err))
		return false
	}
	_, _ = v.view.streams.Println(string(b))
	return true
}

// Progress writes one heartbeat line to stderr, dark-grey like the
// horizontal rules elsewhere in this package (see format.HorizontalRule) so
// it reads as ambient status rather than as a result. It is deliberately
// plain: no section header, no word wrap, one line that a scrolling
// terminal simply carries away - the throttling that keeps this from
// becoming a log is the caller's job, not this method's.
//
// The wording says "so far" and names the type still being scanned rather
// than reading as a finished tally (issue #229): the caller's throttle
// (liveProgress) always lets the very first event through
// unconditionally, and a fast run - a small emulator estate finishes well
// under the 500ms throttle window - can end up printing only that one
// event. Before this fix that line was "discovering: 1 type scanned, 1 live
// resource found (aws_acm_certificate)", which reads exactly like a final
// count and sent a #229 investigation down the wrong path chasing why
// discovery only looked at one type, when in fact hundreds more had been
// scanned by the time the plan finished - this is the running count as of
// one type partway through, not the total.
func (v *LivePlanHuman) Progress(p LiveProgress) {
	noun := "resource"
	if p.ResourcesFound != 1 {
		noun = "resources"
	}
	typeNoun := "type"
	if p.TypesScanned != 1 {
		typeNoun = "types"
	}
	v.view.streams.Eprint(v.view.colorize.Color(fmt.Sprintf(
		"[dark_gray]discovering: %d %s scanned so far, %d live %s found so far (currently on %s)[reset]\n",
		p.TypesScanned, typeNoun, p.ResourcesFound, noun, p.TypeName,
	)))
}

const liveOmissionsIntro = `A live-markers run builds prior state by reading the live system. It could not read the following resource instances, so they are absent from the prior state and the plan below proposes to create them. This is not a claim that they do not exist: each line says why the instance could not be read.`

func (v *LivePlanHuman) Omissions(oms []LiveOmission) {
	if len(oms) == 0 {
		return
	}

	cols := v.view.outputColumns()

	noun := "instances"
	if len(oms) == 1 {
		noun = "instance"
	}
	v.view.streams.Print(v.view.colorize.Color(fmt.Sprintf(
		"\n[reset][bold]Not read from the live system: %d resource %s[reset]\n\n",
		len(oms), noun,
	)))
	v.view.streams.Print(format.WordWrap(liveOmissionsIntro, cols) + "\n\n")

	for _, om := range oms {
		v.view.streams.Print(v.view.colorize.Color(fmt.Sprintf(
			"  [bold]%s[reset] [%s]\n", om.Addr, om.Reason,
		)))
		for _, line := range strings.Split(strings.TrimRight(format.WordWrap(om.Detail, cols-6), "\n"), "\n") {
			v.view.streams.Print("      " + line + "\n")
		}
	}

	v.view.outputHorizRule()
}

// GuidedFallback renders the one-sentence reason a configured guided-discovery
// pass fell back to a full sweep, as a small informational note rather than a
// titled, itemized section like the ones around it: there is exactly one
// sentence to say, about the run as a whole rather than about any particular
// resource, so a heading-plus-intro-plus-list shape would be a lot of
// scaffolding around one line.
func (v *LivePlanHuman) GuidedFallback(reason string) {
	if reason == "" {
		return
	}

	cols := v.view.outputColumns()

	v.view.streams.Print(v.view.colorize.Color(
		"\n[reset][bold]Guided discovery: fell back to a full sweep[reset]\n\n",
	))
	v.view.streams.Print(format.WordWrap(reason, cols) + "\n")

	v.view.outputHorizRule()
}

// LiveKubernetesDryRun is one planned Kubernetes object's server-side
// dry run, [discovery.DryRunEvidence] in the view's wire format.
type LiveKubernetesDryRun struct {
	Addr      string
	Kind      string
	Namespace string
	Name      string
	Update    bool
	Defaulted int
	// NotSubmitted, when non-empty, is why there is no answer for this
	// object (values unknown until apply, a server that could not
	// answer, or the server's rejection, which the diagnostics carry in
	// full).
	NotSubmitted string
}

// KubernetesDryRun renders one line per planned object, in the order given
// (address order): the verdict tag, the object by kind and natural key,
// and what the server did with it. Accepted means validated against the
// kind's schema, defaulted and admitted by every admission policy the
// cluster runs, with nothing written; the defaulted count says how much
// the server would add on write.
func (v *LivePlanHuman) KubernetesDryRun(items []LiveKubernetesDryRun) {
	if len(items) == 0 {
		return
	}

	cols := v.view.outputColumns()

	out := func(s string) { v.view.streams.Print(s) }
	colored := func(f string, args ...any) {
		v.view.streams.Print(v.view.colorize.Color(fmt.Sprintf(f, args...)))
	}
	wrapped := func(s string, indent int) {
		for _, line := range strings.Split(strings.TrimRight(format.WordWrap(s, cols-indent), "\n"), "\n") {
			out(strings.Repeat(" ", indent) + line + "\n")
		}
	}

	accepted := 0
	for _, it := range items {
		if it.NotSubmitted == "" {
			accepted++
		}
	}
	colored("\n[reset][bold]Server-side dry run: %d of %d planned Kubernetes %s accepted by the API server[reset]\n\n",
		accepted, len(items), noun(len(items), "object", "objects"))
	wrapped(liveKubernetesDryRunIntro, 0)
	out("\n")

	for _, it := range items {
		verb := "create"
		if it.Update {
			verb = "update"
		}
		object := strings.TrimSpace(it.Kind + " " + naturalKey(it.Namespace, it.Name))
		switch {
		case it.NotSubmitted == "":
			colored("  [bold]%s[reset] [ACCEPTED] %s: %s accepted by the server's admission, dry run, nothing written (%d %s defaulted by the server)\n",
				it.Addr, object, verb, it.Defaulted, noun(it.Defaulted, "field", "fields"))
		case strings.HasPrefix(it.NotSubmitted, "rejected: "):
			colored("  [bold]%s[reset] [REJECTED] %s: %s refused by the server; see the error below\n", it.Addr, object, verb)
		default:
			colored("  [bold]%s[reset] [NOT SUBMITTED] %s\n", it.Addr, it.NotSubmitted)
		}
	}

	v.view.outputHorizRule()
}

const liveKubernetesDryRunIntro = `Each planned kubernetes_manifest create or update was sent to the API server exactly as the apply would write it, with dryRun=All: the server validated it against the kind's schema, applied its defaults and ran every admission policy, and persisted nothing. Built-in types (kubernetes_config_map and the rest) are not submitted: the mapping from their block shape to the API object is the provider's own.`

// naturalKey is NAMESPACE/NAME, or NAME for a cluster-scoped object; the
// join key every Kubernetes line in this view names an object by.
func naturalKey(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "/" + name
}

const liveUnownedIntro = `Each of these is a live resource sitting at the identity a declared resource names, without this estate's ownership marker on it. They are the plan's [UNOWNED] omissions, gathered here by what resolves each one. None of them is in the prior state this plan ran against, so nothing in the plan changes or destroys them, and the plan proposes creating what the configuration declares - a create the cloud will refuse while the live resource holds the identity. An [ADOPTABLE] entry becomes this estate's by writing the two tags shown, on purpose; an [IN_THE_WAY] entry is not this run's to claim.`

// Unowned renders the projection's refusals as their own section, between the
// omissions and the foreign report, so that "this needs adopting" and
// "something else is in the way of this address" read at a glance instead of
// out of the omission prose. Nothing renders when there is nothing to say:
// unlike the sweep behind the foreign section, this check runs on every
// instance the projection reads, so an empty list is not a coverage question.
func (v *LivePlanHuman) Unowned(items []LiveUnowned) {
	if !v.filter.Shows(arguments.ReportUnowned) {
		return
	}
	if len(items) == 0 {
		// Unfiltered, an empty list stays silent for the reason above. A
		// run that asked for this category by name gets an answer, so that
		// "-filter unowned" matching nothing is distinguishable from a
		// filter that never ran.
		if v.filter.Active() {
			v.view.streams.Print(v.view.colorize.Color("\n[reset][bold]No unowned resources.[reset]\n"))
		}
		return
	}

	cols := v.view.outputColumns()

	out := func(s string) { v.view.streams.Print(s) }
	colored := func(f string, args ...any) {
		v.view.streams.Print(v.view.colorize.Color(fmt.Sprintf(f, args...)))
	}
	wrapped := func(s string, indent int) {
		for _, line := range strings.Split(strings.TrimRight(format.WordWrap(s, cols-indent), "\n"), "\n") {
			out(strings.Repeat(" ", indent) + line + "\n")
		}
	}

	adoptable := 0
	for _, u := range items {
		if u.MarkerEstate != "" {
			adoptable++
		}
	}
	var parts []string
	if adoptable > 0 {
		parts = append(parts, fmt.Sprintf("%d adoptable", adoptable))
	}
	if n := len(items) - adoptable; n > 0 {
		parts = append(parts, fmt.Sprintf("%d in the way", n))
	}

	colored("\n[reset][bold]Unowned: %d live %s this configuration declares (%s)[reset]\n\n",
		len(items),
		noun(len(items), "resource holds an identity", "resources hold identities"),
		strings.Join(parts, ", "))
	wrapped(liveUnownedIntro, 0)
	out("\n")

	for _, u := range items {
		switch {
		case u.MarkerEstate != "":
			colored("  [bold]%s[reset] [ADOPTABLE] <- %s %s\n", u.Addr, u.TypeName, liveIDOrNone(u.LiveID))
			// Deliberately not word-wrapped, like the adoption hint in the
			// foreign section: this line exists to be copied.
			//
			// An empty MarkerAddress is a marker surface that has no
			// tofu-address to write - both Kubernetes label surfaces,
			// where #1016 ruled the marker is the estate label alone
			// (GitHub issue #1108). Printing "tofu-address=" with
			// nothing after it, or naming a marker nothing on that
			// substrate reads, would be a copyable instruction that does
			// not adopt the object.
			if u.MarkerAddress == "" {
				out("      adopt by writing: tofu-estate=" + u.MarkerEstate + "\n")
				wrapped("Write that marker with any tool that honors live/MARKERS.md, then re-run; the next plan binds it instead of proposing a duplicate.", 6)
			} else {
				out("      adopt by writing: tofu-estate=" + u.MarkerEstate + " tofu-address=" + u.MarkerAddress + "\n")
				wrapped("Write both tags with any tool that honors live/MARKERS.md, then re-run; the next plan binds it instead of proposing a duplicate.", 6)
			}
		case u.HeldBy != "":
			colored("  [bold]%s[reset] [IN_THE_WAY] <- %s %s\n", u.Addr, u.TypeName, liveIDOrNone(u.LiveID))
			wrapped(fmt.Sprintf("held by estate %q. Moving a resource between estates is a deliberate retag by its owner, never a side effect of this estate planning. Otherwise, point the declared resource at an identity nobody is using.", u.HeldBy), 6)
		default:
			colored("  [bold]%s[reset] [IN_THE_WAY] <- %s %s\n", u.Addr, u.TypeName, liveIDOrNone(u.LiveID))
			wrapped("Whether this estate owns it cannot be checked, because this run has no estate name. Pass -estate=<name>, or name the estate in the live block, and re-run.", 6)
		}
	}

	v.view.outputHorizRule()
}

const liveForeignIntro = `These live resources carry no ownership marker for this estate. This run reports them and does nothing else: nothing unowned is in the prior state this plan ran against, so no plan can propose destroying any of them. Adopting one means stamping its markers deliberately.`

const liveAdoptIntro = `Each of these matches a declared resource that discovery could not find, exactly, on the arguments that identify that resource type. None of them was bound: ownership is the tofu-estate and tofu-address tag pair and nothing else, so claiming one is a tag write you make on purpose.`

const liveSweepIntro = `A classification is only as wide as the sweep behind it. These resource types were not enumerated, so nothing above says whether foreign resources of these types exist.`

const liveRemovalIntro = `Each of these carries this estate's ownership marker for an address the configuration no longer declares. They are in the prior state this plan ran against, at the address their marker names, so the plan below proposes destroying them the same way it would destroy any resource whose configuration was deleted. Nothing unowned is here: a resource with no marker for this estate is never in the prior state and can never be planned for destruction.`

const liveControllerHeldIntro = `A controller made these from an object of its own, not a block, so they are controller-held: on AWS, a resource carrying ACK's or Crossplane's tags; on Kubernetes, an object carrying Helm's release annotation. This run never proposes destroying one and never offers one for adoption, whatever markers it carries. To change or remove one, change or remove the object that holds it.`

// liveControllerHeldHelm is added under the intro when a Helm release
// holds any of them: the estate's label on such an object came from the
// chart's values, and these are the two ways out.
const liveControllerHeldHelm = `An object a Helm release holds got this estate's label from the chart's values. To stop listing it, take tofu-estate out of the chart's values; to own it, render the chart into kubernetes_manifest blocks. helm_release itself is refused in a live root.`

const liveSweepGapIntro = `Finding a resource whose block was deleted means listing its type and reading the markers off what comes back, and these types could not be searched. This estate may own resources of them that no plan will propose destroying. An empty removal list is a statement about the types that were swept and about nothing else.`

// liveSweepGapReasons is the one paragraph each standing gap gets,
// written once for the group rather than once per type.
//
// TYPE_NOT_TAGGABLE's paragraph is GitHub issue #2119's D3 ruling, the same
// on every platform: the record leg (internal/live/discovery's
// recordorphan_read.go) plans a removed untaggable block's destroy while its
// record survives, and a lost record leaves the resource unowned with no
// per-run warning and live/RECOVERY.md's recovery. It used to tell the
// reader to destroy before removing the block, which the record leg made
// untrue.
var liveSweepGapReasons = map[string]string{
	"TYPE_NOT_LISTABLE": "The provider cannot list these types at all, so nothing of them can be enumerated and a resource of one of them whose block was deleted stays live and unplanned. Destroy it before removing its block, or delete it out of band.",
	"TYPE_NOT_TAGGABLE": "These types carry no tags, so they can carry no ownership marker and there is nothing for a sweep to search on. While the estate's record of such a resource survives, removing its block still plans the destroy: the record names the resource the block no longer does. With the record lost as well, no run can tell the resource was ever this estate's, so it is left running unowned, and no plan warns about it; live/RECOVERY.md, \"A removed block of an untaggable type, record lost\", says how to restore the record's previous version.",
}

const liveRenameIntro = `Each line below is a live resource this estate owns whose ownership marker names a for_each key the configuration no longer declares, beside the one declared instance of the same resource block that nothing claimed. They are probably the same resource under a new key. Nothing was renamed and the plan is unchanged by this: it still proposes creating the new key, and the live resource is still owned at an address nothing declares. Run the command if the pairing is right - rewriting that tag is the whole move.`

const liveParentReadIntro = `Each of these carries no tags and no ownership marker of its own, and no resource block declares it either. It was found by reading a marked, admitted parent's own identity instead: a bucket policy's identity is the bucket's own name, and so on for the other types below (see live/LIMITATIONS.md, "Some untaggable types are swept via a parent read instead"). REPORT ONLY means this pass can see it but does not yet trust the read to remove it; WILL BE DESTROYED means it does, and the destroy itself is in the resource diff above this section, the same as any other planned removal.`

const liveRenameAmbiguousIntro = `The resource blocks below have live resources this estate owns at for_each keys the configuration no longer declares, and declared instances of the same block that nothing claimed - but not one of each, so which live resource became which key is not something a marker answers. Nothing is offered and the plan is unchanged: it proposes creating the new keys, and the live resources are still owned at addresses nothing declares. Rename them one at a time with "choudoufu live-mv" if you know which is which.`

// Foreign renders the classification of the live resources this estate does
// not own, below the omissions and above the plan.
//
// The section is printed whenever discovery ran, including when it found
// nothing: "swept and found none" and "nothing was swept" are different
// answers, and only saying something when resources turn up would make them
// indistinguishable.
func (v *LivePlanHuman) Foreign(rep LiveForeign) {
	cols := v.view.outputColumns()

	out := func(s string) { v.view.streams.Print(s) }
	colored := func(f string, args ...any) {
		v.view.streams.Print(v.view.colorize.Color(fmt.Sprintf(f, args...)))
	}
	wrapped := func(s string, indent int) {
		for _, line := range strings.Split(strings.TrimRight(format.WordWrap(s, cols-indent), "\n"), "\n") {
			out(strings.Repeat(" ", indent) + line + "\n")
		}
	}

	showForeign := v.filter.Shows(arguments.ReportForeign)
	showAdoptable := v.filter.Shows(arguments.ReportAdoptable)

	switch {
	case !showForeign:
		// -filter left this category out (#1197). The sweep still ran and
		// the plan is the same; only the section is not printed.
	case len(rep.Items) > 0:
		colored("\n[reset][bold]Foreign resources: %d live %s not owned by estate %s[reset]\n\n",
			len(rep.Items), noun(len(rep.Items), "resource", "resources"), rep.Estate)
		wrapped(liveForeignIntro, 0)
		out("\n")
		for _, item := range rep.Items {
			colored("  [bold]%s %s[reset]%s\n", item.TypeName, liveIDOrNone(item.LiveID), displaySuffix(item.DisplayName, item.LiveID))
			out("      tags: " + tagSummary(item.Tags, 4) + "\n")
			if item.Why != "" {
				wrapped(item.Why, 6)
			}
		}
	case len(rep.Swept) > 0:
		colored("\n[reset][bold]Foreign resources: none among the %d %s swept[reset]\n\n",
			len(rep.Swept), noun(len(rep.Swept), "type", "types"))
		if len(rep.ControllerHeld) > 0 {
			wrapped("Every live resource of "+strings.Join(rep.Swept, ", ")+" carries an ownership marker or is controller-held (listed below). This is a statement about those types only.", 0)
		} else {
			wrapped("Every live resource of "+strings.Join(rep.Swept, ", ")+" carries an ownership marker. This is a statement about those types only.", 0)
		}
	default:
		colored("\n[reset][bold]Foreign resources: nothing was swept[reset]\n\n")
		wrapped("No resource type was listed in full during this run, so nothing is known about live resources that carry no ownership marker. This is not a report that there are none.", 0)
	}
	if rep.NativeSweepSkipped > 0 && (showForeign || showAdoptable) {
		out("\n")
		wrapped(fmt.Sprintf("This run did not ask which live resources carry no ownership marker at all, so %d admitted %s this estate has no record of ever having used %s not listed. Every resource this estate owns was still swept for. Run \"choudoufu plan -adoption-only\" for the account-wide question.",
			rep.NativeSweepSkipped,
			noun(rep.NativeSweepSkipped, "type", "types"),
			noun(rep.NativeSweepSkipped, "was", "were")), 0)
	}

	switch {
	case !showAdoptable:
		// Left out by -filter (#1197); see the foreign case above.
	case len(rep.Candidates) == 0 && v.filter.Active():
		// Unfiltered, no candidates means no section. Asked for by name,
		// the answer is printed, with what it covers: an empty sweep
		// is not a report that nothing matches.
		if len(rep.Swept) > 0 {
			colored("\n[reset][bold]No adoptable resources.[reset]\n\n")
			wrapped(fmt.Sprintf("Nothing among the %d %s swept matches a declared resource by content.",
				len(rep.Swept), noun(len(rep.Swept), "type", "types")), 0)
		} else {
			colored("\n[reset][bold]No adoptable resources: nothing was swept.[reset]\n\n")
			wrapped("No resource type was listed in full during this run, so nothing was matched against the configuration. This is not a report that there are none.", 0)
		}
	case len(rep.Candidates) > 0:
		colored("\n[reset][bold]Adoptable: %d live %s matches a declared resource[reset]\n\n",
			len(rep.Candidates), noun(len(rep.Candidates), "resource", "resources"))
		wrapped(liveAdoptIntro, 0)
		out("\n")
		for _, c := range rep.Candidates {
			colored("  [bold]%s[reset] <- %s %s%s\n", c.Addr, c.TypeName, liveIDOrNone(c.LiveID), displaySuffix(c.DisplayName, c.LiveID))
			out("      matched on: " + tagSummary(c.Matched, 0) + "\n")
			if c.Hint != "" {
				// Deliberately not word-wrapped: this line is meant to be
				// copied, and a wrapped command is a command that does not
				// run when pasted.
				out("      adopt with: " + c.Hint + "\n")
			}
			wrapped(fmt.Sprintf("or write %s=%s and %s=%s onto it with any tool that honors live/MARKERS.md.",
				"tofu-estate", c.MarkerEstate, "tofu-address", c.MarkerAddress), 6)
		}
	}

	if len(rep.Removals) > 0 {
		colored("\n[reset][bold]Owned and undeclared: %d live %s will be destroyed[reset]\n\n",
			len(rep.Removals), noun(len(rep.Removals), "resource", "resources"))
		wrapped(liveRemovalIntro, 0)
		out("\n")
		for _, rm := range rep.Removals {
			colored("  [bold]%s[reset] <- %s %s%s\n",
				rm.Addr, rm.TypeName, liveIDOrNone(rm.LiveID), displaySuffix(rm.DisplayName, rm.LiveID))
			if rm.Why != "" {
				wrapped(rm.Why, 6)
			}
		}
	}

	if len(rep.ControllerHeld) > 0 {
		colored("\n[reset][bold]Controller-held: %d live %s held by a controller, not a block[reset]\n\n",
			len(rep.ControllerHeld), noun(len(rep.ControllerHeld), "resource", "resources"))
		wrapped(liveControllerHeldIntro, 0)
		for _, h := range rep.ControllerHeld {
			if h.Controller == "Helm" { // kubesweep.ControllerHelm, not imported into views
				out("\n")
				wrapped(liveControllerHeldHelm, 0)
				break
			}
		}
		out("\n")
		for _, h := range rep.ControllerHeld {
			what := h.TypeName
			if h.Kind != "" {
				what = h.Kind
			}
			colored("  [bold]%s %s[reset]%s held by %s\n", what, liveIDOrNone(h.LiveID), displaySuffix(h.DisplayName, h.LiveID), h.HeldBy)
			if h.Addr != "" {
				wrapped(fmt.Sprintf("carries this estate's marker for %s, which the configuration does not declare; not destroyed.", h.Addr), 6)
			}
		}
	}

	if len(rep.SweepGaps) > 0 {
		// Grouped rather than itemized, because most of this list is the same
		// every run: which types a provider version can list, and which
		// types carry tags, are standing facts, and repeating a paragraph
		// about each of a dozen of them would bury the one entry that is
		// about this run. A list call that failed is itemized for exactly
		// that reason.
		byReason := make(map[string][]string)
		var order []string
		var itemized []LiveSweepGap
		for _, g := range rep.SweepGaps {
			if g.Reason != "TYPE_NOT_LISTABLE" && g.Reason != "TYPE_NOT_TAGGABLE" {
				itemized = append(itemized, g)
				continue
			}
			if _, seen := byReason[g.Reason]; !seen {
				order = append(order, g.Reason)
			}
			byReason[g.Reason] = append(byReason[g.Reason], g.TypeName)
		}

		colored("\n[reset][bold]Not swept for removal: %d resource %s[reset]\n\n",
			len(rep.SweepGaps), noun(len(rep.SweepGaps), "type", "types"))
		wrapped(liveSweepGapIntro, 0)
		out("\n")
		// A list call that failed is this run's own news and is never
		// collapsed: it is itemized above regardless of -verbose. The
		// standing-fact groups below - a provider version's fixed inability
		// to list or tag a type, true of every run against it - are what
		// makes a fresh estate's first plan "337 types deep" (GitHub issue
		// #78), so those are the ones a summary line stands in for by
		// default.
		for _, g := range itemized {
			colored("  [bold]%s[reset] [%s]\n", g.TypeName, g.Reason)
			wrapped(g.Detail, 6)
		}
		switch {
		case v.view.verbose:
			for _, reason := range order {
				colored("  [bold]%s[reset] [%s]\n", strings.Join(byReason[reason], ", "), reason)
				wrapped(liveSweepGapReasons[reason], 6)
			}
		case len(order) > 0:
			var collapsed int
			for _, reason := range order {
				collapsed += len(byReason[reason])
			}
			wrapped(fmt.Sprintf(
				"%d of them are %s: standing facts about what this provider version can list and tag, true of every run against it and not something this run discovered, so they are named here by count instead of one at a time. Rerun with -verbose to print every type by name, or see live/LIMITATIONS.md, \"Removal coverage is the admission table\", for the same list.",
				collapsed, strings.Join(order, " or "),
			), 0)
		}
	}

	if len(rep.ParentReads) > 0 {
		colored("\n[reset][bold]Swept via parent read: %d resource %s[reset]\n\n",
			len(rep.ParentReads), noun(len(rep.ParentReads), "type", "types"))
		wrapped(liveParentReadIntro, 0)
		out("\n")
		for _, f := range rep.ParentReads {
			status := "REPORT ONLY"
			if f.Removal {
				status = "WILL BE DESTROYED"
			}
			colored("  [bold]%s[reset] %s via [bold]%s[reset] %s [%s]\n",
				f.TypeName, liveIDOrNone(f.LiveID), f.Parent, f.ParentAddr, status)
			if f.Removal {
				wrapped(fmt.Sprintf("found by reading %s's own identity (%s); see the resource diff above for the destroy.", f.Parent, f.ParentValue), 6)
			} else {
				wrapped(f.Withheld, 6)
			}
		}
	}

	if len(rep.Renames) > 0 || len(rep.AmbiguousRenames) > 0 {
		colored("\n[reset][bold]Renamed keys? %s[reset]\n\n", renameHeadline(rep))
		if len(rep.Renames) > 0 {
			wrapped(liveRenameIntro, 0)
		} else {
			wrapped(liveRenameAmbiguousIntro, 0)
		}
		out("\n")
		for _, r := range rep.Renames {
			colored("  [bold]%s[reset] (live %s) -> [bold]%s[reset]\n",
				r.OldAddr, liveWithName(r.LiveID, r.DisplayName), r.NewAddr)
			// Deliberately not word-wrapped, for the same reason the adoption
			// hint is not: this line exists to be copied.
			out("      rename with: " + r.Command + "\n")
		}
		for _, a := range rep.AmbiguousRenames {
			colored("  [bold]%s[reset] [AMBIGUOUS]\n", a.Block)
			out("      live: " + strings.Join(a.Live, ", ") + "\n")
			out("      declared and unclaimed: " + strings.Join(a.Declared, ", ") + "\n")
			wrapped(a.Detail, 6)
		}
	}

	if len(rep.OtherEstates) > 0 {
		parts := make([]string, 0, len(rep.OtherEstates))
		total := 0
		for _, e := range rep.OtherEstates {
			total += e.Count
			name := e.Estate
			if name == "" {
				name = "estate not recorded"
			}
			parts = append(parts, fmt.Sprintf("%s %d [%s]", name, e.Count, strings.Join(e.Types, ", ")))
		}
		out("\n")
		wrapped(fmt.Sprintf("Other estates present: %d live %s carry another estate's marker and were left alone (%s).",
			total, noun(total, "resource", "resources"), strings.Join(parts, "; ")), 0)
	}

	if len(rep.Unswept) > 0 {
		var notScanned []string
		var itemized []LiveUnsweptType
		for _, u := range rep.Unswept {
			if u.Reason == "NOT_SCANNED" {
				notScanned = append(notScanned, u.TypeName)
				continue
			}
			itemized = append(itemized, u)
		}

		colored("\n[reset][bold]Not swept: %d resource %s[reset]\n\n",
			len(rep.Unswept), noun(len(rep.Unswept), "type", "types"))
		wrapped(liveSweepIntro, 0)
		out("\n")
		for _, u := range itemized {
			colored("  [bold]%s[reset] [%s]\n", u.TypeName, u.Reason)
			wrapped(u.Detail, 6)
		}
		if len(notScanned) > 0 {
			colored("  [bold]%s[reset] [NOT_SCANNED]\n", strings.Join(notScanned, ", "))
			wrapped("Nothing of these types needed marker discovery, so none of them was listed on this configuration's behalf. The removal sweep above may have listed them, but a sweep asks the provider for this estate's own resources and no others, so no unclaimed resource of these types ever crossed the wire. Their identities come out of configuration, which says nothing about what else exists in the account.", 6)
		}
	}

	v.view.outputHorizRule()
}

const livePolicyDeclaredIntro = `GitHub issue #67's policy block assigned a non-default verb to these declared instances. Each line names the quadrant the instance fell in (declared_tagged: already carries this estate's marker; declared_untagged: does not) and the verb that governed it.`

const livePolicyWithheldIntro = `These live resources carry this estate's ownership marker for an address the configuration no longer declares, and a policy verb kept them out of the removal sweep: they are not in the prior state this plan ran against, and nothing below proposes destroying them.`

const liveUntaggedIntro = `declared_tagged = "untag" released the named tag key from these resources' desired configuration. Each is otherwise stamped and managed exactly as it would be under converge; only the named key is affected. A resource marked "leaves management" released its own tofu-estate marker: this run's marker discovery can no longer find it by that marker, so a later plan will treat it as declared_untagged rather than converging it.`

const liveReleasedIntro = `undeclared_tagged = "untag" released the named tag key from these live resources after a real apply changed the cloud - an orphan has no configuration block for the ordinary plan graph to hang an update off of, so this happens once, outside the graph, and is reported here rather than predicted in the plan above. RELEASED means the tag is confirmed gone by a read that followed the write; the resource itself was never destroyed or replaced. FAILED means the resource was left exactly as it was found - read the detail line for why.`

const liveReconcileIntro = `undeclared_untagged = "delete" is scoped account reconciliation: every live resource of an admitted, enumerable type in this policy's scope that carries no estate marker and no preservation tag is planned for destruction, individually, with its identity evidence. This list is never a claim that the account is clean - see the gaps below for what this pass could not look at.`

// Policy renders GitHub issue #67's policy report as its own section,
// between Foreign and the plan. A no-op when rep.Empty(), so a run with no
// policy block - or one that only ever names default verbs - prints nothing
// new at all.
func (v *LivePlanHuman) Policy(rep LivePolicyReport) {
	if rep.Empty() {
		return
	}

	cols := v.view.outputColumns()
	out := func(s string) { v.view.streams.Print(s) }
	colored := func(f string, args ...any) {
		v.view.streams.Print(v.view.colorize.Color(fmt.Sprintf(f, args...)))
	}
	wrapped := func(s string, indent int) {
		for _, line := range strings.Split(strings.TrimRight(format.WordWrap(s, cols-indent), "\n"), "\n") {
			out(strings.Repeat(" ", indent) + line + "\n")
		}
	}

	if len(rep.Declared) > 0 {
		colored("\n[reset][bold]Policy: %d declared %s governed by a non-default verb[reset]\n\n",
			len(rep.Declared), noun(len(rep.Declared), "instance", "instances"))
		wrapped(livePolicyDeclaredIntro, 0)
		out("\n")
		for _, d := range rep.Declared {
			quadrant := "declared_untagged"
			if d.Tagged {
				quadrant = "declared_tagged"
			}
			colored("  [bold]%s[reset] <- %s [%s=%s]\n", d.Addr, d.TypeName, quadrant, d.Verb)
		}
	}

	if len(rep.Withheld) > 0 {
		colored("\n[reset][bold]Policy kept: %d owned %s withheld from the sweep[reset]\n\n",
			len(rep.Withheld), noun(len(rep.Withheld), "resource", "resources"))
		wrapped(livePolicyWithheldIntro, 0)
		out("\n")
		for _, w := range rep.Withheld {
			quadrant := w.Quadrant
			if quadrant == "" {
				quadrant = "undeclared_tagged"
			}
			colored("  [bold]%s %s[reset]%s [%s=%s]\n",
				w.TypeName, liveIDOrNone(w.LiveID), displaySuffix(w.DisplayName, w.LiveID), quadrant, w.Verb)
			if w.Withheld != "" {
				wrapped(w.Withheld, 6)
			}
		}
	}

	if len(rep.Untagged) > 0 {
		colored("\n[reset][bold]Policy untag: %d resource %s releasing a tag[reset]\n\n",
			len(rep.Untagged), noun(len(rep.Untagged), "instance", "instances"))
		wrapped(liveUntaggedIntro, 0)
		out("\n")
		for _, u := range rep.Untagged {
			status := ""
			if u.EstateMarker {
				status = " [LEAVES MANAGEMENT]"
			}
			colored("  [bold]%s[reset] releases %q%s\n", u.Addr, u.Key, status)
		}
	}

	if len(rep.Released) > 0 {
		failed := 0
		for _, u := range rep.Released {
			if !u.OK {
				failed++
			}
		}
		if failed > 0 {
			colored("\n[reset][bold]Policy untag (applied): %d of %d %s NOT released[reset]\n\n",
				failed, len(rep.Released), noun(len(rep.Released), "resource", "resources"))
		} else {
			colored("\n[reset][bold]Policy untag (applied): %d %s released a tag[reset]\n\n",
				len(rep.Released), noun(len(rep.Released), "resource", "resources"))
		}
		wrapped(liveReleasedIntro, 0)
		out("\n")
		for _, u := range rep.Released {
			status := "[bold][green]RELEASED[reset]"
			if !u.OK {
				status = "[bold][red]FAILED[reset]"
			}
			colored("  %s [bold]%s %s[reset]%s releases %q\n",
				status, u.TypeName, liveIDOrNone(u.LiveID), displaySuffix(u.DisplayName, u.LiveID), u.Key)
			if u.Detail != "" {
				wrapped(u.Detail, 6)
			}
		}
	}

	if rep.Reconcile.Ran {
		// The headline counts what this run will actually destroy, not what
		// the pass found: a candidate this run's -target / -exclude withheld
		// is still listed below, with its reason, but "will be destroyed" is
		// a claim about the plan and must not include it (GitHub issue
		// #1257). Identical on every untargeted run, where nothing is
		// withheld.
		n := 0
		withheld := 0
		for _, c := range rep.Reconcile.Roster {
			if c.Withheld == "" {
				n++
			} else {
				withheld++
			}
		}
		if rep.Reconcile.ThresholdExceeded {
			colored("\n[reset][bold]Policy delete REFUSED: %d candidate %s exceeds the threshold of %d[reset]\n\n",
				n, noun(n, "resource", "resources"), rep.Reconcile.Threshold)
			wrapped("Review the roster below, and raise policy.threshold deliberately once it has been reviewed. Nothing was deleted.", 0)
		} else {
			colored("\n[reset][bold]Policy delete: %d live %s will be destroyed (scoped account reconciliation)[reset]\n\n",
				n, noun(n, "resource", "resources"))
			wrapped(liveReconcileIntro, 0)
		}
		out("\n")
		for _, c := range rep.Reconcile.Roster {
			colored("  [bold]%s %s[reset]%s\n", c.TypeName, liveIDOrNone(c.LiveID), displaySuffix(c.DisplayName, c.LiveID))
			if c.Withheld != "" {
				wrapped("not destroyed here: "+c.Withheld, 6)
			}
		}
		if withheld > 0 {
			out("\n")
			wrapped(fmt.Sprintf("Withheld: %d of the %d %s above %s left alone by this run's -target/-exclude. The roster is still shown in full - narrowing a run does not narrow what the account holds.",
				withheld, len(rep.Reconcile.Roster), noun(len(rep.Reconcile.Roster), "candidate", "candidates"),
				noun(withheld, "is", "are")), 0)
		}
		if len(rep.Reconcile.Gaps) > 0 {
			out("\n")
			wrapped(fmt.Sprintf("Not reconciled: %d resource %s this pass could not enumerate. \"delete\" never implies the account is clean.",
				len(rep.Reconcile.Gaps), noun(len(rep.Reconcile.Gaps), "type", "types")), 0)
			for _, g := range rep.Reconcile.Gaps {
				colored("  [bold]%s[reset] [%s]\n", g.TypeName, g.Reason)
				wrapped(g.Detail, 6)
			}
		}
	}

	v.view.outputHorizRule()
}

// Adoption renders nothing on the ordinary plan view. The adoption ledger
// is a whole-run summary of what the sections above already say instance by
// instance, so printing it here as well would restate the same verdicts a
// second time in a report GitHub issue #587 exists because it is already too
// long. [LiveAdoptionHuman] is the view that renders it, and it renders
// nothing else.
func (v *LivePlanHuman) Adoption(LiveAdoption) {}

// Document renders nothing here: GitHub issue #788's document is
// [LivePlanJSON]'s own output, printed instead of a human-readable
// run's prose sections rather than beside them - see
// [LivePlanCommand.livePlan]'s jsonRequested branch, which is the only
// caller of this method and never holds a *LivePlanHuman when it
// calls it.
func (v *LivePlanHuman) Document(LivePlanDocument) bool { return true }

func noun(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// renameHeadline is the "Renamed keys?" subsection's one-line count: what can
// be offered, what cannot, or both.
func renameHeadline(rep LiveForeign) string {
	var parts []string
	if n := len(rep.Renames); n > 0 {
		parts = append(parts, fmt.Sprintf("%d live %s may have moved to a new key",
			n, noun(n, "resource", "resources")))
	}
	if n := len(rep.AmbiguousRenames); n > 0 {
		parts = append(parts, fmt.Sprintf("%d resource %s cannot be paired",
			n, noun(n, "block", "blocks")))
	}
	return strings.Join(parts, ", ")
}

// liveWithName is the live ID, plus the provider's label when it adds
// something, inside one set of parentheses.
func liveWithName(liveID, displayName string) string {
	id := liveIDOrNone(liveID)
	if displayName == "" || displayName == liveID {
		return id
	}
	return id + ", " + displayName
}

func liveIDOrNone(id string) string {
	if id == "" {
		return "(no identity)"
	}
	return id
}

func displaySuffix(displayName, liveID string) string {
	if displayName == "" || displayName == liveID {
		return ""
	}
	return " (" + displayName + ")"
}

// tagSummary renders at most n pairs as "k=v", with a count of the rest.
// n <= 0 renders all of them.
func tagSummary(tags []LiveTag, n int) string {
	if len(tags) == 0 {
		return "(none)"
	}
	shown, rest := tags, 0
	if n > 0 && len(shown) > n {
		rest = len(shown) - n
		shown = shown[:n]
	}
	parts := make([]string, 0, len(shown))
	for _, t := range shown {
		parts = append(parts, t.Key+"="+t.Value)
	}
	s := strings.Join(parts, ", ")
	if rest > 0 {
		s += fmt.Sprintf(" (+%d more)", rest)
	}
	return s
}

const liveLookalikeIntro = `Each of these is an instance the plan below proposes to create, beside a live resource this estate does not own that might be the very thing being duplicated - most often because its tofu-estate and tofu-address tags were stripped or never written. This is a warning, not a block: the create may be genuinely intended, and nothing about the plan below is changed by it. If the create does duplicate the live resource, adopt it instead of applying this plan: write the two tags shown, or run the command, then re-run.`

// Lookalikes renders the lookalike guard's findings, last of the
// live-plan-only sections and immediately above the plan diff itself, so
// that a warning about a create sits as close as this report gets to the
// create it is about.
//
// Printed only when there is something to say: unlike Foreign, this section
// is not a sweep-coverage question with its own thing to report when
// empty - a plan with nothing to warn about is simply a plan with nothing to
// warn about.
func (v *LivePlanHuman) Lookalikes(items []LiveLookalike) {
	if len(items) == 0 {
		return
	}

	cols := v.view.outputColumns()

	out := func(s string) { v.view.streams.Print(s) }
	colored := func(f string, args ...any) {
		v.view.streams.Print(v.view.colorize.Color(fmt.Sprintf(f, args...)))
	}
	wrapped := func(s string, indent int) {
		for _, line := range strings.Split(strings.TrimRight(format.WordWrap(s, cols-indent), "\n"), "\n") {
			out(strings.Repeat(" ", indent) + line + "\n")
		}
	}

	colored("\n[reset][bold]Possible duplicates: %d planned %s may duplicate a live resource this estate does not own[reset]\n\n",
		len(items), noun(len(items), "create", "creates"))
	wrapped(liveLookalikeIntro, 0)
	out("\n")

	for _, l := range items {
		colored("  [bold]%s[reset] [POSSIBLE DUPLICATE] ~ %s %s%s\n",
			l.Addr, l.TypeName, liveIDOrNone(l.LiveID), displaySuffix(l.DisplayName, l.LiveID))
		if l.HeldBy != "" {
			// GitHub issue #1628: a controller-held resource is never
			// offered for adoption (#1604's ruling), so this warning names
			// the controller and its object and stops there - no matched-on
			// line, no adopt line.
			wrapped(fmt.Sprintf(
				"%s will be created beside %s (held by %s); the controller owns that one, so this create will collide with it or duplicate it",
				l.Addr, liveIDOrNone(l.LiveID), l.HeldBy), 6)
			continue
		}
		var found string
		if len(l.Matched) > 0 {
			out("      matched on: " + tagSummary(l.Matched, 0) + "\n")
			found = fmt.Sprintf("a live %s this estate does not own matches this create exactly (%s)", l.TypeName, liveIDOrNone(l.LiveID))
		} else {
			found = fmt.Sprintf("a live %s this estate does not own exists (%s)", l.TypeName, liveIDOrNone(l.LiveID))
		}
		if l.PostCreateMarker {
			// GitHub issue #2009 (option D): no mechanism, only the
			// plain statement of the window #1084 leaves open.
			wrapped(fmt.Sprintf(
				"%s. %s cannot take its tofu-estate and tofu-address tags in its create call; they are written only after the create returns, so an apply killed between the create and that write leaves an unmarked %s, which this check cannot tell apart from any other unowned one. If this create duplicates it, adopt instead:",
				found, l.TypeName, l.TypeName), 6)
		} else {
			wrapped(found+"; if this create duplicates it, adopt instead:", 6)
		}
		if l.Hint != "" {
			// Deliberately not word-wrapped, like every other adoption
			// command in this view: this line exists to be copied.
			out("      adopt with: " + l.Hint + "\n")
		} else {
			out("      adopt by writing: tofu-estate=" + l.MarkerEstate + " tofu-address=" + l.MarkerAddress + "\n")
		}
	}

	v.view.outputHorizRule()
}
