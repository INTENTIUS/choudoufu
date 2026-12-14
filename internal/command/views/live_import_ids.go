// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// LiveImportIDsFormat is the version of the `live-import -ids -json`
// document. Readers check it before reading anything else.
const LiveImportIDsFormat = "v1"

// LiveImportIDsDocument is the whole report of one `live-import -ids` run
// (GitHub issue #2446), printed as one JSON document under -json and as
// text otherwise. Every field is always present except the ones marked
// approve-only, which appear only when the run was given -approve and the
// bar held.
type LiveImportIDsDocument struct {
	// Format is [LiveImportIDsFormat].
	Format    string `json:"live_import_ids"`
	Estate    string `json:"estate"`
	PairsFile string `json:"pairs_file"`
	// Approve is whether the run was given -approve.
	Approve bool `json:"approve"`
	// BarHolds is whether the root's plan, with every pair that would be
	// written marked, has no create, destroy or replace. -approve writes
	// nothing unless it is true.
	BarHolds bool `json:"bar_holds"`
	// BarReason says why the bar does not hold, or "" when it does.
	BarReason string `json:"bar_reason"`
	// BarOutsideOnly is set when the bar fails only on creates of
	// resources whose provider is outside the listing: matched by hand or
	// set aside, the bar can hold.
	BarOutsideOnly bool `json:"bar_outside_only,omitempty"`
	// Wrote is whether this run made any write: true only under -approve
	// with the bar holding.
	Wrote   bool                  `json:"wrote"`
	Counts  LiveImportIDsCounts   `json:"counts"`
	Entries []LiveImportIDsEntry  `json:"entries"`
	Plan    LiveImportIDsPlan     `json:"plan"`
	Stamped *LiveImportIDsStamped `json:"stamped,omitempty"`
	// Imports is the import blocks file a -imports-out run wrote, or null.
	// Added with GitHub issue #2445.
	Imports *LiveImportIDsImports `json:"imports"`
	// LiveValues is, for each root variable with no value whose every use
	// is a paired resource's argument set to exactly that variable, whether
	// the read of each such object gave the argument a value. Never the
	// value itself. Omitted when there is none.
	LiveValues []LiveImportIDsLiveValue `json:"live_values,omitempty"`
	// Recovered is, for each declared generated value (a resource with no
	// cloud object, such as a random value), where the run found it in a
	// paired object's argument and the import id that gives, or why it
	// found none. A secret's id is never here: its import block reads it
	// from ImportIDVariable. Omitted when there is none.
	Recovered []LiveImportIDsRecovered `json:"recovered,omitempty"`
}

// LiveImportIDsRecovered is one generated value read back from the cloud.
type LiveImportIDsRecovered struct {
	Address string `json:"address"`
	// FoundIn is the paired object and argument that hold the value, or
	// null when none does.
	FoundIn *LiveImportIDsFoundIn `json:"found_in"`
	// Secret is whether the import id is the secret itself.
	Secret bool `json:"secret"`
	// ImportID is the id the import block uses, for a value that is not a
	// secret.
	ImportID string `json:"import_id,omitempty"`
	// ImportIDVariable is the root variable a secret's import block reads
	// its id from. -read-variable with this name prints the id.
	ImportIDVariable string `json:"import_id_variable,omitempty"`
	// Error says why no import id was derived; "" when one was.
	Error string `json:"error,omitempty"`
}

// LiveImportIDsFoundIn is a paired object's argument.
type LiveImportIDsFoundIn struct {
	Address   string `json:"address"`
	Attribute string `json:"attribute"`
}

// LiveImportIDsLiveValue is one paired object that may still hold a
// variable's value.
type LiveImportIDsLiveValue struct {
	Variable  string `json:"variable"`
	Address   string `json:"address"`
	Attribute string `json:"attribute"`
	// Read is "returned" when the provider's read gave the argument a
	// value, and "empty" when it gave null or "" (an argument the provider
	// does not read back, or a write-only one).
	Read string `json:"read"`
}

// LiveImportReadVariable is the one document -read-variable prints. Value
// is set on success and Error otherwise, never both.
type LiveImportReadVariable struct {
	Variable  string  `json:"variable"`
	Address   string  `json:"address"`
	Attribute string  `json:"attribute"`
	Value     *string `json:"value,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// LiveImportIDsImports is the stock import blocks file -imports-out wrote.
type LiveImportIDsImports struct {
	// File is the path the blocks were written to.
	File string `json:"file"`
	// Blocks is the number of import blocks in it: one per pair the dry run
	// checked.
	Blocks int `json:"blocks"`
	// LeftOut is the number of pairs given no block: the REFUSED and
	// MISSING entries.
	LeftOut int `json:"left_out"`
}

// LiveImportIDsCounts counts the entries by what happens to them.
type LiveImportIDsCounts struct {
	Pairs int `json:"pairs"`
	// Refused is entries with status REFUSED, Missing with status MISSING.
	Refused int `json:"refused"`
	Missing int `json:"missing"`
	// WouldWrite is entries whose carrier is "tags": the marker writes
	// -approve makes when the bar holds.
	WouldWrite int `json:"would_write"`
	// FoundByConfiguration is entries a plan finds from the configuration
	// alone, with no marker to write (carrier "configuration").
	FoundByConfiguration int `json:"found_by_configuration"`
	// RecordCarried is entries whose ownership lives in the estate's record
	// store (carrier "record"), whether or not a record is written for them.
	RecordCarried int `json:"record_carried"`
	// WouldRecord is the record-carried entries with a record: the record
	// writes -approve makes when the bar holds, an ALREADY_RECORDED one
	// included. Added with GitHub issue #2454.
	WouldRecord int `json:"would_record"`
	// NotWritten is every other entry that passed the gate and has no
	// carrier: an unadmitted type, or one the second read could not verify.
	NotWritten int `json:"not_written"`
}

// LiveImportIDsEntry is one pair and what became of it.
type LiveImportIDsEntry struct {
	Address string `json:"address"`
	Type    string `json:"type"`
	ID      string `json:"id"`
	From    string `json:"from"`
	// Status is a ratification status (VERIFIED, DRIFTED, MISSING,
	// UNTAGGABLE, UNADMITTED_TYPE) or REFUSED.
	Status string `json:"status"`
	Reason string `json:"reason"`
	// Identity says what the identity check compared, or why there was
	// nothing to compare. Empty for an entry refused before the check.
	Identity string `json:"identity"`
	// Carrier is "tags", "configuration", "record" or "".
	Carrier string `json:"carrier"`
	// IDProof is set for a pair whose id was read from a log, show -json
	// or a state file, and says what the not-proven-id table of the type's
	// provider knows of that id as the import id: "proven" (the provider
	// has a table and it does not name the type), "refused" (the table
	// names the type, so the entry is REFUSED) or "none" (the provider has
	// no table, and the id is taken as the import id). Omitted for a pair
	// from a listing or by hand. Added with GitHub issue #2463.
	IDProof string `json:"id_proof,omitempty"`
	// Ownership is the rung that holds the object's ownership once the pair
	// is approved: "tag" (a tags map), "label" (a labels map, a Kubernetes
	// label or manifest), "record" (the estate's record store),
	// "configuration" (a plan finds the object from configuration alone)
	// or "none". OwnershipReason says why for "none". Present on -ids and
	// -imports-out runs alike.
	Ownership       string `json:"ownership"`
	OwnershipReason string `json:"ownership_reason,omitempty"`
	// Tags is every tag -approve writes on the object; empty unless the
	// carrier is "tags".
	Tags map[string]string `json:"tags"`
	// SlotNote is set for a count member that gets no tofu-slot from this
	// run, saying why and that the next plan adds it.
	SlotNote string `json:"slot_note"`
	// Record is the record -approve writes for a record-carried entry, or
	// null. Added with GitHub issue #2454.
	Record *LiveImportIDsRecord `json:"record"`

	// Outcome, OutcomeDetail and TagsWritten are approve-only: the write's
	// outcome (STAMPED, ALREADY_STAMPED, RECORDED, SENSITIVITY_RECORDED,
	// ALREADY_RECORDED, FAILED, SKIPPED) and the tags it wrote, empty unless
	// the outcome is STAMPED.
	Outcome       string            `json:"outcome,omitempty"`
	OutcomeDetail string            `json:"outcome_detail,omitempty"`
	TagsWritten   map[string]string `json:"tags_written,omitempty"`
}

// LiveImportIDsRecord is one record -approve writes into the estate's
// record store.
type LiveImportIDsRecord struct {
	// Kind is "object" (a record-backed type: the record is the whole
	// object) or "identity" (the object's import id or identity
	// components).
	Kind string `json:"kind"`
	// Store names the record store as the configuration's record_store
	// block does; Key is the record's key in it.
	Store string `json:"store"`
	Key   string `json:"key"`
	// Value is what the record holds, as an id: the object's id, or the
	// import id or identity components.
	Value string `json:"value"`
	// Existing is what the store holds at Key now: "none", or "same" when it
	// already holds this record and -approve writes nothing. A different
	// record refuses the pair instead.
	Existing string `json:"existing"`
}

// LiveImportIDsPlan is the root's plan with every pair that would be
// written marked.
type LiveImportIDsPlan struct {
	// Ran is whether a plan was made at all; Error says why it was not, or
	// what stopped it.
	Ran   bool   `json:"ran"`
	Error string `json:"error"`
	// NotRun is set whenever Ran is false: one plain sentence a consumer
	// can show as is, saying the plan was not run, why, that no update is
	// classified, and how to classify the plan that will be applied.
	NotRun   string   `json:"not_run,omitempty"`
	Create   int      `json:"create"`
	Update   int      `json:"update"`
	Delete   int      `json:"delete"`
	Replace  int      `json:"replace"`
	Creates  []string `json:"creates"`
	Updates  []string `json:"updates"`
	Deletes  []string `json:"deletes"`
	Replaces []string `json:"replaces"`
	// Blocked is set when no plan was made because the root reads another
	// root's state through a backend this run cannot reach; Error is then
	// its one plain line. nil otherwise.
	Blocked *LiveImportIDsPlanBlocked `json:"blocked,omitempty"`
	// Generated is every create whose value existed only in the lost
	// state, with what reads it. Absent when there are none.
	Generated []LiveImportIDsGenerated `json:"generated,omitempty"`
	// Quiet is every in-place update that writes nothing to the cloud: its
	// prior and planned values are equal and differ in sensitivity alone,
	// and the apply records the new sensitivity in state with no call to
	// the provider (stock's apply does the same). The update is still under
	// updates. Absent when there are none.
	Quiet []LiveImportIDsQuietUpdate `json:"quiet_updates,omitempty"`
	// NoValueChange is every in-place update whose every changed attribute
	// leaves the values a read of the live object shows as they are: an
	// argument the provider never reads back from the cloud, a resource tag
	// that repeats a provider default tag with the same value, or a map
	// whose merged view the cloud holds unchanged. The apply still calls
	// the provider's update for it, and a provider may send the object's
	// current values back to the cloud, which can then record a new
	// modification time or etag. Each entry carries Reason. The update is
	// still under updates, and is in neither quiet_updates nor
	// writing_updates. An update changing a sensitive attribute is never
	// here. Absent when there are none.
	NoValueChange []LiveImportIDsQuietUpdate `json:"no_value_change_updates,omitempty"`
	// Writing is every other in-place update, with the names of the
	// attributes it changes (never their values), so a reader can say
	// what the apply writes. Attributes is empty when no schema was
	// loaded for the type. An entry whose class is default_fills_null
	// also names the filled, unknown and sensitive attributes. Absent when
	// there are none.
	Writing []LiveImportIDsWritingUpdate `json:"writing_updates,omitempty"`
	// ComputedUnknown is every update whose every changed attribute is
	// one configuration cannot set (computed only) and whose planned value
	// is merely unknown: the provider plans it on every run, and nothing
	// in the configuration differs from what the cloud holds. It is not
	// quiet: the engine does not prove the apply sends no request, only
	// that the configuration asks for no change. Such an update is in
	// neither quiet_updates nor writing_updates. Absent when there are
	// none.
	ComputedUnknown []LiveImportIDsWritingUpdate `json:"computed_unknown_updates,omitempty"`
	// UnreadReplacePaths is every replace of an object the plan reads
	// before (one being imported or already managed) whose change names the
	// arguments that force it, with each of those arguments and whether the
	// unread-argument proof holds for it. A replace stays under replaces and
	// is never a quiet update, and the -ids bar still counts it. Set by
	// -classify-plan and by the -ids dry run, for its own plan, through
	// the same proof; absent when there are none.
	UnreadReplacePaths []LiveImportIDsReplacePaths `json:"unread_replace_paths,omitempty"`
}

// LiveImportIDsReplacePaths is one replace and the arguments that force
// it, in the plan's order.
type LiveImportIDsReplacePaths struct {
	Address string                     `json:"address"`
	Paths   []LiveImportIDsReplacePath `json:"paths"`
}

// LiveImportIDsReplacePath is one argument that forces a replace. Proven
// means the provider keeps this argument in state alone: with the planned
// value put in the prior state at this path, its read hands that value
// back, and the import's read held a different or null value there. The
// value the plan shows before the replace is then the provider's own, and
// the live value at this path is one the provider never observes; whether
// it equals the code is outside what any read shows. A sensitive argument
// is never proven, and no value is ever given.
type LiveImportIDsReplacePath struct {
	// Path is the argument in reference syntax:
	// access_config[0].enabled, with a set element as [...].
	Path string `json:"path"`
	// Steps is the path as the plan's replace_paths gives it, for a
	// reader that matches it exactly, with no value in it: attribute names
	// and map keys as strings, list indexes as numbers, and a set
	// element's step (the element's whole value in the plan) as null.
	Steps  json.RawMessage `json:"steps"`
	Proven bool            `json:"proven"`
	// Reason says why the proof did not hold or could not run, when Proven
	// is false.
	Reason string `json:"reason,omitempty"`
	// FollowsFrom is, when the planned value at this path is known only
	// after the apply, each planned create or replace the configuration's
	// expression for it refers to (directly or through a local value):
	// the replace follows from those. Sorted; absent when the value is
	// known or the expression refers to none.
	FollowsFrom []string `json:"follows_from,omitempty"`
}

// LiveImportIDsWritingUpdate is one update that writes to the cloud: the
// top-level attributes or blocks whose planned value differs from the
// object read, sorted.
type LiveImportIDsWritingUpdate struct {
	Address    string   `json:"address"`
	Attributes []string `json:"attributes"`
	// Class names the cause of a writing update when the engine knows it:
	// LiveImportUpdateDefaultFillsNull or LiveImportUpdateManifestReadAsImport.
	// Empty for any other writing update.
	Class string `json:"class,omitempty"`
	// DefaultFilled is each attribute the read returned null for that the
	// plan fills with a value configuration leaves to the provider (its
	// schema default). Set with Class default_fills_null.
	DefaultFilled []string `json:"default_filled,omitempty"`
	// UnknownAfter is each other attribute the update changes: computed,
	// left unset by configuration, and planned unknown by the provider as a
	// consequence of the fill. Set with Class default_fills_null.
	UnknownAfter []string `json:"unknown_after,omitempty"`
	// Sensitive is each attribute of Attributes that the schema or the plan
	// marks sensitive. An update naming one here is always a writing
	// update.
	Sensitive []string `json:"sensitive,omitempty"`
	// Unasked is each attribute of Attributes that the resource's
	// configuration body does not set, sorted: the provider plans the
	// change and the code asks for none there. The update is wholly
	// unasked when it names every attribute of Attributes. Absent when the
	// configuration sets every changed attribute, or when the body is not
	// found or cannot be read.
	Unasked []string `json:"unasked,omitempty"`
}

// LiveImportUpdateDefaultFillsNull is the class of a writing update whose
// every change comes from a schema default filling an attribute the read
// returned null for (an attribute the API never returns), together with the
// attributes the provider plans unknown because of it. It writes: the
// update needs a typed yes, as every writing update does.
const LiveImportUpdateDefaultFillsNull = "default_fills_null"

// LiveImportUpdateManifestReadAsImport is the class of a writing update of a
// resource whose marker is carried in its manifest (kubernetes_manifest),
// in the plan a pairs run makes before the label is written. That plan's
// prior is the object as an import reads it, so the provider plans the whole
// manifest, as upstream does after an import. A plan under the estate reads
// the written label and seeds the prior's manifest from the configuration,
// so its update is the difference between the configuration's manifest and
// the cluster's object, which may be none. The update still needs a typed
// yes, as every writing update does.
const LiveImportUpdateManifestReadAsImport = "manifest_read_as_import"

// The classes of an update under quiet_updates or no_value_change_updates.
const (
	// LiveImportUpdateUnreadOnly: under no_value_change_updates, every
	// changed attribute is one the provider's read never takes from the
	// cloud. Under quiet_updates, each path is one whose value is
	// unchanged and whose sensitivity alone differs.
	LiveImportUpdateUnreadOnly = "unread_only"
	// LiveImportUpdateDefaultTagsOverlap: every changed attribute is a tag
	// that repeats a provider default tag with the same value.
	LiveImportUpdateDefaultTagsOverlap = "default_tags_overlap"
	// LiveImportUpdateMergedViewUnchanged: the changed map is the
	// provider's record of which entries configuration or provider
	// defaults supply (tags, terraform_labels). Another computed map of the
	// same object, its merged view as the cloud holds it (tags_all,
	// effective_labels), is unchanged by the plan and already holds every
	// entry of the changed map with the same value.
	LiveImportUpdateMergedViewUnchanged = "merged_view_unchanged"
)

// LiveImportIDsNoValueChangeReason is the Reason of every entry under
// no_value_change_updates.
const LiveImportIDsNoValueChangeReason = "The apply calls the provider's update for this change. Every attribute it changes leaves the values a read of the object shows as they are; the cloud may record a new modification time."

// LiveImportIDsQuietUpdate is one update under quiet_updates or
// no_value_change_updates. Classes holds one or more classes, and each
// path is under its class.
type LiveImportIDsQuietUpdate struct {
	Address string   `json:"address"`
	Classes []string `json:"classes"`
	// Reason says what the apply does, for an entry under
	// no_value_change_updates ([LiveImportIDsNoValueChangeReason]). Absent
	// under quiet_updates.
	Reason             string   `json:"reason,omitempty"`
	UnreadOnly         []string `json:"unread_only,omitempty"`
	DefaultTagsOverlap []string `json:"default_tags_overlap,omitempty"`
	// MergedViewUnchanged is each entry, as attribute.key, a changed map
	// adds that its merged view already holds, with the view after a
	// colon: tags.env:tags_all.
	MergedViewUnchanged []string `json:"merged_view_unchanged,omitempty"`
	// AttributeClasses is each path above with its class, for a reader
	// that walks attributes rather than classes.
	AttributeClasses map[string]string `json:"attribute_classes,omitempty"`
}

// LiveImportPlanBlockedRemoteState is [LiveImportIDsPlanBlocked]'s
// condition when the root's plan cannot run because a
// terraform_remote_state read fails.
const LiveImportPlanBlockedRemoteState = "remote_state_unreachable"

// LiveImportIDsPlanBlocked is why the root's plan could not run, when the
// cause is a read of another root's state: the per-entry checks still ran,
// and the plan waits until those reads succeed (finish that root first, or
// point the read at state this run can reach).
type LiveImportIDsPlanBlocked struct {
	Condition string                         `json:"condition"`
	Reads     []LiveImportIDsUnreachableRead `json:"reads"`
	// Other is every other error the plan reported, which may be a
	// consequence of the same reads or a problem of its own.
	Other []string `json:"other"`
}

// LiveImportIDsUnreachableRead is one terraform_remote_state data source
// whose read failed.
type LiveImportIDsUnreachableRead struct {
	Address string `json:"address"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Backend string `json:"backend"`
	Reason  string `json:"reason"`
}

// LiveImportIDsStamped counts the outcomes of an -approve run's writes.
type LiveImportIDsStamped struct {
	Stamped        int `json:"stamped"`
	AlreadyStamped int `json:"already_stamped"`
	Failed         int `json:"failed"`
	Skipped        int `json:"skipped"`
	// Recorded, SensitivityRecorded and AlreadyRecorded count the record
	// writes, by the outcome of the same name. Added with GitHub issue
	// #2454; before it, -ids wrote no record.
	Recorded            int `json:"recorded"`
	SensitivityRecorded int `json:"sensitivity_recorded"`
	AlreadyRecorded     int `json:"already_recorded"`
}

// Pairs prints text, a pairs v1 file, to stdout unchanged.
func (v *LiveImportHuman) Pairs(text string) {
	v.view.streams.Print(text)
}

// LiveImportPairsFrom is what a -pairs-from run took from its files and
// what it left out. It is printed on stderr, so stdout stays the pairs file.
type LiveImportPairsFrom struct {
	// Pairs counts the pairs printed.
	Pairs int `json:"pairs"`
	// UndeclaredLines counts the lines naming an address the configuration
	// in the working folder does not declare, and UndeclaredAddresses those
	// addresses. None of them is printed.
	UndeclaredLines     int `json:"undeclared_lines"`
	UndeclaredAddresses int `json:"undeclared_addresses"`
	// Undetermined is every address whose block's count or for_each cannot
	// be expanded from configuration; none is printed.
	Undetermined      []LiveImportPairsFromOut `json:"undetermined"`
	UndeterminedLines int                      `json:"undetermined_lines"`
	// GeneratedLines counts the lines naming a value terraform generated:
	// its logged id is not its value, so none is printed.
	GeneratedLines int `json:"generated_lines"`
	// Ambiguous is every declared address a log gives more than one id
	// for; none of its ids is printed.
	Ambiguous []LiveImportPairsFromAmbiguous `json:"ambiguous"`
}

// LiveImportPairsFromOut is one address -pairs-from left out, and why.
type LiveImportPairsFromOut struct {
	Address string `json:"address"`
	Reason  string `json:"reason"`
}

// LiveImportPairsFromAmbiguous is one address a log gives several ids for.
type LiveImportPairsFromAmbiguous struct {
	Address string   `json:"address"`
	IDs     []string `json:"ids"`
	From    string   `json:"from"`
}

// PairsSummary prints what -pairs-from left out, on stderr. A run that left
// nothing out prints nothing.
func (v *LiveImportHuman) PairsSummary(s LiveImportPairsFrom) {
	var b strings.Builder
	if s.UndeclaredLines > 0 {
		fmt.Fprintf(&b, "%d log lines name resources this folder does not declare (%d addresses). They are not printed: a log of several folders or several deployments names every one of them, and only this folder's addresses are pairs here.\n", s.UndeclaredLines, s.UndeclaredAddresses)
	}
	if s.GeneratedLines > 0 {
		fmt.Fprintf(&b, "%d log lines name generated values: their logged id is not their value, so none is printed. The value is read back out of the resources that hold it.\n", s.GeneratedLines)
	}
	for _, a := range s.Ambiguous {
		fmt.Fprintf(&b, "The log has %d ids for %s (%s, in %s). None of them is printed: two deployments, or a replace, name one address with two objects. Pairing with a listing settles it, or a hand line.\n", len(a.IDs), a.Address, strings.Join(a.IDs, ", "), strings.TrimPrefix(a.From, "log:"))
	}
	for _, u := range s.Undetermined {
		fmt.Fprintf(&b, "%s is not printed: %s\n", u.Address, u.Reason)
	}
	if b.Len() == 0 {
		return
	}
	fmt.Fprintf(&b, "Printed %d pairs.\n", s.Pairs)
	_, _ = v.view.streams.Eprint(b.String())
}

// IDsJSON prints doc as one JSON document.
func (v *LiveImportHuman) IDsJSON(doc LiveImportIDsDocument) {
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		v.view.streams.Print(fmt.Sprintf("{\"error\": %q}\n", err.Error()))
		return
	}
	v.view.streams.Print(string(encoded) + "\n")
}

// ReadVariableJSON prints doc, the one document a -read-variable run
// prints, on stdout.
func (v *LiveImportHuman) ReadVariableJSON(doc LiveImportReadVariable) {
	encoded, err := json.Marshal(doc)
	if err != nil {
		v.view.streams.Print(fmt.Sprintf("{\"error\": %q}\n", err.Error()))
		return
	}
	v.view.streams.Print(string(encoded) + "\n")
}

// ClassifyJSON prints doc as one indented JSON document.
func (v *LiveImportHuman) ClassifyJSON(doc LiveImportClassifyDocument) {
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		v.view.streams.Print(fmt.Sprintf("{\"error\": %q}\n", err.Error()))
		return
	}
	v.view.streams.Print(string(encoded) + "\n")
}

// liveImportIDsGroups is the order entry groups print in: what will not be
// written first, so a refusal is never below the fold.
var liveImportIDsGroups = []struct {
	key, headline string
}{
	{"REFUSED", "refused; nothing is written for these"},
	{"MISSING", "the live system has no such object"},
	{"tags", "checked; -approve writes these tags"},
	{"configuration", "checked; a plan finds these from the configuration, so there is no marker to write"},
	{"record", "checked; ownership lives in the estate's record store, and -approve writes the record listed for each one that has one"},
	{"other", "not written"},
}

func liveImportIDsGroup(e LiveImportIDsEntry) string {
	switch {
	case e.Status == "REFUSED" || e.Status == "MISSING":
		return e.Status
	case e.Carrier != "":
		return e.Carrier
	default:
		return "other"
	}
}

// liveImportIDsImportGroups is the order entry groups print in on a
// -imports-out run: what gets no block first.
var liveImportIDsImportGroups = []struct {
	key, headline string
}{
	{"REFUSED", "refused; no import block is written for these"},
	{"MISSING", "the live system has no such object; no import block is written for these"},
	{"import", "checked; an import block is written for each"},
}

// IDs prints doc as text.
func (v *LiveImportHuman) IDs(doc LiveImportIDsDocument) {
	var b strings.Builder

	order := liveImportIDsGroups
	groupOf := liveImportIDsGroup
	if doc.Imports != nil {
		fmt.Fprintf(&b, "\nWriting import blocks from the pairs in %s. Each pair was checked against the configuration and read from the live system.\n\n", doc.PairsFile)
		order = liveImportIDsImportGroups
		groupOf = func(e LiveImportIDsEntry) string {
			if e.Status == "REFUSED" || e.Status == "MISSING" {
				return e.Status
			}
			return "import"
		}
	} else {
		fmt.Fprintf(&b, "\nAdopting from the pairs in %s into estate %q. Each pair was checked against the configuration and read from the live system.\n\n", doc.PairsFile, doc.Estate)
	}

	groups := map[string][]LiveImportIDsEntry{}
	for _, e := range doc.Entries {
		g := groupOf(e)
		groups[g] = append(groups[g], e)
	}
	for _, g := range order {
		entries := groups[g.key]
		if len(entries) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s (%d) - %s:\n", strings.ToUpper(g.key), len(entries), g.headline)
		for _, e := range entries {
			fmt.Fprintf(&b, "  %-42s %-24s id: %s\n", e.Address, e.Type, e.ID)
			if e.From != "" {
				fmt.Fprintf(&b, "    from: %s\n", e.From)
			}
			if e.Reason != "" {
				fmt.Fprintf(&b, "    %s\n", e.Reason)
			}
			if e.Identity != "" && e.Status != "REFUSED" {
				fmt.Fprintf(&b, "    identity: %s\n", e.Identity)
			}
			if len(e.Tags) > 0 {
				fmt.Fprintf(&b, "    tags: %s\n", liveImportIDsTags(e.Tags))
			}
			if e.SlotNote != "" {
				fmt.Fprintf(&b, "    %s\n", e.SlotNote)
			}
			if r := e.Record; r != nil {
				fmt.Fprintf(&b, "    record (%s): %s, key %s in %s", r.Kind, r.Value, r.Key, r.Store)
				if r.Existing == "same" {
					b.WriteString("; the store already holds it")
				}
				b.WriteString("\n")
			}
			if e.Outcome != "" {
				line := e.Outcome
				if e.OutcomeDetail != "" {
					line += ": " + e.OutcomeDetail
				}
				fmt.Fprintf(&b, "    -approve: %s\n", line)
			}
		}
		b.WriteString("\n")
	}

	if im := doc.Imports; im != nil {
		writeLiveImportPlan(&b, "The root's plan with every import block in place", doc.Plan)
		fmt.Fprintf(&b, "Wrote %d import block(s) to %s; %d pair(s) left out. Nothing was written to the cloud.\n", im.Blocks, im.File, im.LeftOut)
		if doc.BarHolds {
			b.WriteString("The plan has no create, destroy or replace.\n")
		} else {
			fmt.Fprintf(&b, "Do not apply yet: %s\n", doc.BarReason)
		}
		v.view.streams.Print(b.String())
		return
	}

	writeLiveImportPlan(&b, "The root's plan with every pair above marked", doc.Plan)

	c := doc.Counts
	fmt.Fprintf(&b, "%d pair(s): %d refused, %d missing, %d to tag, %d found by configuration, %d record-carried (%d with a record to write), %d not written.\n",
		c.Pairs, c.Refused, c.Missing, c.WouldWrite, c.FoundByConfiguration, c.RecordCarried, c.WouldRecord, c.NotWritten)

	switch {
	case !doc.BarHolds && doc.Approve:
		fmt.Fprintf(&b, "Nothing was written: %s\n", doc.BarReason)
	case !doc.BarHolds:
		fmt.Fprintf(&b, "No tag has been written, and -approve would write none: %s\n", doc.BarReason)
	case doc.Stamped != nil:
		s := doc.Stamped
		fmt.Fprintf(&b, "%d resource(s) stamped, %d already stamped, %d recorded, %d re-recorded for sensitivity only, %d already recorded, %d failed, %d skipped. Plan the root again before anything else.\n",
			s.Stamped, s.AlreadyStamped, s.Recorded, s.SensitivityRecorded, s.AlreadyRecorded, s.Failed, s.Skipped)
	case c.WouldWrite > 0 || c.WouldRecord > 0:
		b.WriteString("No tag or record has been written. The plan has no create, destroy or replace. Rerun with -approve to write the tags and records above; it checks everything again first.\n")
	default:
		b.WriteString("No tag has been written, and none would be: no pair above gets a marker or a record.\n")
	}

	v.view.streams.Print(b.String())
}

func liveImportIDsTags(tags map[string]string) string {
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+tags[k])
	}
	return strings.Join(parts, ", ")
}

// LiveImportClassifyFormat is the -classify-plan document's format. Fields
// are added under it, as live-plan-set's document adds them (its help says
// so); it moves when a field is renamed, dropped or changes meaning.
const LiveImportClassifyFormat = "live-import-classify/v1"

// LiveImportClassifyDocument is what live-import -classify-plan prints:
// the saved plan's changes, classified as an -ids run classifies its own
// plan. Plan is the -ids report's plan object; Blocked, Generated and
// NotRun are never set on it.
type LiveImportClassifyDocument struct {
	Format   string            `json:"format"`
	PlanFile string            `json:"plan_file"`
	Plan     LiveImportIDsPlan `json:"plan"`
}
