// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"encoding/json"
	"fmt"
	"strings"
)

// LiveImportStateFormat is the version of the `live-import -state -json`
// document. Readers check it before reading anything else.
const LiveImportStateFormat = "v1"

// LiveImportStateDocument is the whole report of one `live-import` run from
// a state (-state, or the state the backend block names), printed as one
// JSON document under -json. The plan, bar and stamp counts have the shape
// of the -ids document's; every field is always present except the ones
// marked approve-only, which appear only when the run was given -approve
// and the bar held.
type LiveImportStateDocument struct {
	// Format is [LiveImportStateFormat].
	Format string `json:"live_import_state"`
	Estate string `json:"estate"`
	// StatePath is the -state file, or the backend the state was read
	// through.
	StatePath string `json:"state_path"`
	// Approve is whether the run was given -approve.
	Approve bool `json:"approve"`
	// BarHolds is whether the root's plan, with every instance -approve
	// would leave stamped or recorded in place, has no create, destroy or
	// replace. -approve writes nothing unless it is true.
	BarHolds bool `json:"bar_holds"`
	// BarReason says why the bar does not hold, or "" when it does.
	BarReason string `json:"bar_reason"`
	// Wrote is whether this run made any write: true only under -approve
	// with the bar holding.
	Wrote   bool                   `json:"wrote"`
	Counts  LiveImportStateCounts  `json:"counts"`
	Entries []LiveImportStateEntry `json:"entries"`
	Plan    LiveImportIDsPlan      `json:"plan"`
	// Stamped and IdentitiesRecorded are approve-only: the outcome counts,
	// as in the -ids document, and how many identity records were written.
	Stamped            *LiveImportIDsStamped `json:"stamped,omitempty"`
	IdentitiesRecorded *int                  `json:"identities_recorded,omitempty"`
}

// LiveImportStateCounts counts the entries as the text report groups them.
// The status counts leave out the undeclared entries, which are counted
// once, under Undeclared.
type LiveImportStateCounts struct {
	Instances      int `json:"instances"`
	Verified       int `json:"verified"`
	Drifted        int `json:"drifted"`
	Missing        int `json:"missing"`
	Untaggable     int `json:"untaggable"`
	UnadmittedType int `json:"unadmitted_type"`
	Undeclared     int `json:"undeclared"`
	// Eligible is Verified plus Drifted: the instances -approve stamps when
	// the bar holds.
	Eligible int `json:"eligible"`
}

// LiveImportStateEntry is one state instance and what became of it.
type LiveImportStateEntry struct {
	Address string `json:"address"`
	Type    string `json:"type"`
	// Status is the live read's verdict: VERIFIED, DRIFTED, MISSING,
	// UNTAGGABLE or UNADMITTED_TYPE. An undeclared entry keeps it.
	Status string `json:"status"`
	LiveID string `json:"live_id"`
	// Detail says why the entry has its status, and for an undeclared one
	// why nothing is written for it.
	Detail string `json:"detail"`
	// Drifted names each attribute that differs from the state, as
	// "name (state -> live)"; empty unless Status is DRIFTED.
	Drifted []string `json:"drifted"`
	// Undeclared is "" for a declared address, "undeclared" when no block
	// declares it, and "undetermined" when the configuration cannot say.
	// Nothing is written for either.
	Undeclared string `json:"undeclared"`
	// InPlan is whether the bar's plan held the instance in place, as
	// -approve would leave it. A declared instance with InPlan false plans
	// as a create.
	InPlan bool `json:"in_plan"`

	// Outcome and OutcomeDetail are approve-only: the write's outcome
	// (STAMPED, ALREADY_STAMPED, RECORDED, SENSITIVITY_RECORDED,
	// ALREADY_RECORDED, FAILED, SKIPPED).
	Outcome       string `json:"outcome,omitempty"`
	OutcomeDetail string `json:"outcome_detail,omitempty"`
}

// LiveImportBar is the plan and bar a run from a state adds to its text
// report.
type LiveImportBar struct {
	Plan   LiveImportIDsPlan
	Holds  bool
	Reason string
	// Approve is whether the run was given -approve, which decides the
	// report's last line when the bar does not hold.
	Approve bool
}

// StateJSON prints doc as one JSON document.
func (v *LiveImportHuman) StateJSON(doc LiveImportStateDocument) {
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		v.view.streams.Print(fmt.Sprintf("{\"error\": %q}\n", err.Error()))
		return
	}
	v.view.streams.Print(string(encoded) + "\n")
}

// The lines the text view heads each kind of update with, given the count.
// A consumer showing the JSON report says the same.
const (
	// LiveImportQuietUpdatesLine heads quiet_updates.
	LiveImportQuietUpdatesLine = "%d update(s) change how state marks a value's sensitivity; the apply records them in state and calls no provider"
	// LiveImportNoValueChangeUpdatesLine heads no_value_change_updates.
	LiveImportNoValueChangeUpdatesLine = "%d update(s) keep every value your live resources report; the provider still runs its update, so the cloud may record a new modification time"
)

// writeLiveImportUpdateKind prints one kind of update under its line, when
// there is any.
func writeLiveImportUpdateKind(b *strings.Builder, updates []LiveImportIDsQuietUpdate, line string) {
	if len(updates) == 0 {
		return
	}
	fmt.Fprintf(b, "  "+line+":\n", len(updates))
	for _, u := range updates {
		fmt.Fprintf(b, "    %s\n", u.Address)
	}
}

// LiveImportReplacePathsLine heads unread_replace_paths.
const LiveImportReplacePathsLine = "%d replace(s), with the arguments that force each"

// writeLiveImportReplacePaths prints each replace's forcing arguments: a
// proven one as one the provider never reads from the cloud, any other
// with its reason, and the planned changes an argument known only after
// the apply follows from.
func writeLiveImportReplacePaths(b *strings.Builder, replaces []LiveImportIDsReplacePaths) {
	if len(replaces) == 0 {
		return
	}
	fmt.Fprintf(b, "  "+LiveImportReplacePathsLine+":\n", len(replaces))
	for _, r := range replaces {
		fmt.Fprintf(b, "    %s\n", r.Address)
		for _, p := range r.Paths {
			if p.Proven {
				fmt.Fprintf(b, "      %s: proven, the provider never reads this argument from the cloud\n", p.Path)
			} else {
				fmt.Fprintf(b, "      %s: %s\n", p.Path, p.Reason)
			}
			if len(p.FollowsFrom) > 0 {
				fmt.Fprintf(b, "        follows from %s\n", strings.Join(p.FollowsFrom, ", "))
			}
		}
	}
}

// writeLiveImportPlan prints the bar's plan: one count line headed by
// heading, then each address that is not a no-op, creates first.
func writeLiveImportPlan(b *strings.Builder, heading string, p LiveImportIDsPlan) {
	if !p.Ran {
		fmt.Fprintf(b, "No plan was made: %s\n\n", p.Error)
		return
	}
	fmt.Fprintf(b, "%s: %d to create, %d to update in place, %d to destroy, %d to replace.\n", heading, p.Create, p.Update, p.Delete, p.Replace)
	for _, list := range []struct {
		label string
		addrs []string
	}{
		{"create", p.Creates},
		{"replace", p.Replaces},
		{"destroy", p.Deletes},
		{"update in place", p.Updates},
	} {
		for _, a := range list.addrs {
			fmt.Fprintf(b, "  %s: %s\n", list.label, a)
		}
	}
	writeLiveImportUpdateKind(b, p.Quiet, LiveImportQuietUpdatesLine)
	writeLiveImportUpdateKind(b, p.NoValueChange, LiveImportNoValueChangeUpdatesLine)
	writeLiveImportReplacePaths(b, p.UnreadReplacePaths)
	for _, w := range p.Writing {
		if w.Class == LiveImportUpdateManifestReadAsImport {
			fmt.Fprintf(b, "  %s is planned here from the object as an import reads it, before its label is written, so the provider plans its whole manifest. A plan under the estate reads the label and plans the difference between the configuration's manifest and the cluster's object; plan the root again to see it.\n", w.Address)
		}
	}
	b.WriteString("\n")
	writeLiveImportGenerated(b, p.Generated)
}
