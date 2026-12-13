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

// LiveImportPairingReport is live-import -pair-out's report (GitHub issue
// #2445): which declared instances of the root were paired with which
// listed objects of one local index version, and why the rest were not. It
// is printed under -json and always written beside the pairs file as
// <file>.report.json. Other tools read it; a field is added, never renamed.
type LiveImportPairingReport struct {
	// Pairing is the report's format version, "v1".
	Pairing string `json:"pairing"`
	// PairsFile is the pairs file written, as named on the command line.
	PairsFile string `json:"pairs_file"`
	// Estate is the estate the root's plans run under, which decides what
	// is "in the way" and what is "already owned".
	Estate string                 `json:"estate"`
	Index  LiveImportPairingIndex `json:"index"`

	Paired    []LiveImportPairingPaired   `json:"paired"`
	Ambiguous []LiveImportPairingInstance `json:"ambiguous"`
	// NeedsConfirmation is every instance one listed object matches on its
	// tags alone: not written as a pair, asked of the person, and settled
	// by the candidate's line kept as a hand pair.
	NeedsConfirmation []LiveImportPairingConfirm   `json:"needs_confirmation"`
	Unmatched         []LiveImportPairingInstance  `json:"unmatched"`
	Unclaimed         []LiveImportPairingNode      `json:"unclaimed"`
	NotListed         []LiveImportPairingNotListed `json:"not_listed"`
	// OutsideListing is every declared instance whose provider is not the
	// one the listing's scopes belong to: no listing here can name its
	// objects, so it is matched by hand or set aside.
	OutsideListing []LiveImportPairingOutside `json:"outside_listing"`
	Kept           []LiveImportPairingKept    `json:"kept"`
	// Overruled is every log or show -json line of the pairs file a run
	// started from that the listing contradicts on this root's
	// configuration: not written, with why under conflict.
	Overruled []LiveImportPairingKept      `json:"overruled,omitempty"`
	Uncovered []LiveImportPairingProvider  `json:"uncovered_providers"`
	Owned     []LiveImportPairingPaired    `json:"owned"`
	Undecided []LiveImportPairingUndecided `json:"undetermined"`
	// CannotTell is every declared instance whose listed kind the listing
	// tried and could not read (its coverage verdict is not listed or
	// filtered: denied, failed): whether its object exists cannot be told,
	// so it is never taken as absent. Absent when there are none.
	CannotTell []LiveImportPairingCannotTell `json:"cannot_tell,omitempty"`
	// Unobserved is every listed kind, by location, the listing's coverage
	// says it did not observe, with the verdict and detail the lister gave.
	Unobserved []LiveImportPairingUnobserved `json:"unobserved_kinds,omitempty"`
	// Unpaired is every declared address this run leaves with no pair,
	// whatever group says why, sorted by address: the one list to walk
	// for what is still to answer. Status names the group (ambiguous,
	// needs_confirmation, unmatched, not_listed, outside_listing or
	// undetermined, or suppressed for a listing pair a kept line's
	// conflict kept out), and Reason is that group's.
	Unpaired []LiveImportPairingUnpaired `json:"unpaired"`
	Counts   LiveImportPairingCounts     `json:"counts"`
	Notes    []string                    `json:"notes"`
	Next     string                      `json:"next,omitempty"`
	// ImportsOut is, on a -pair-out run given -imports-out, the report of
	// the -ids run over the pairs file just written, which wrote the
	// import blocks. Never in the report file beside the pairs file.
	ImportsOut *LiveImportIDsDocument `json:"imports_out,omitempty"`
}

// LiveImportPairingIndex names the index version read.
type LiveImportPairingIndex struct {
	Scope   string   `json:"scope"`
	Version string   `json:"version"`
	Account string   `json:"account"`
	Regions []string `json:"regions"`
	// Store is the -index-store directory, and Chosen says which of its
	// scopes was read and why.
	Store  string `json:"store,omitempty"`
	Chosen string `json:"chosen,omitempty"`
}

// LiveImportPairingPaired is one instance paired with one listed object.
// Under "owned" it is an instance whose listed object already carries this
// estate's marker at this address: nothing is written for it.
type LiveImportPairingPaired struct {
	Address    string `json:"address"`
	Type       string `json:"type"`
	ID         string `json:"id"`
	Node       string `json:"node"`
	ListedType string `json:"listed_type"`
	NativeID   string `json:"native_id"`
	On         string `json:"on"`
}

// LiveImportPairingInstance is one declared instance that was not paired.
type LiveImportPairingInstance struct {
	Address    string                  `json:"address"`
	Type       string                  `json:"type"`
	Reason     string                  `json:"reason"`
	Candidates []LiveImportPairingNode `json:"candidates"`
}

// LiveImportPairingConfirm is one instance whose only evidence is its tags,
// with the one listed object they match.
type LiveImportPairingConfirm struct {
	Address string `json:"address"`
	Type    string `json:"type"`
	Reason  string `json:"reason"`
	// Tags are the declared tags the candidate carries, default_tags
	// merged in: every key and value the match was made on.
	Tags map[string]string `json:"tags"`
	// OnlyCandidate is true: no other listed object of its type and
	// location carries those tags.
	OnlyCandidate bool                  `json:"only_candidate"`
	Candidate     LiveImportPairingNode `json:"candidate"`
}

// LiveImportPairingNode is one listed object: a candidate for an instance,
// or an unclaimed object.
type LiveImportPairingNode struct {
	Node       string `json:"node"`
	ListedType string `json:"listed_type"`
	NativeID   string `json:"native_id"`
	// ID is the import id the engine would take, empty when there is none;
	// IDReason then says why.
	ID       string            `json:"id"`
	IDReason string            `json:"id_reason,omitempty"`
	Name     string            `json:"name"`
	Tags     map[string]string `json:"tags"`
	// Owner is the estate or other owner the object's markers name, empty
	// when unmarked. An object with another owner is in the way.
	Owner string `json:"owner"`
	// Line is the pairs v1 line that would settle a candidate, present
	// whenever ID is.
	Line string `json:"line,omitempty"`
	// Reason says why an unclaimed object was claimed by no block.
	Reason string `json:"reason,omitempty"`
	// Type is the Terraform type the id was translated for.
	Type string `json:"type,omitempty"`
}

// LiveImportPairingNotListed is one declared type the index version did
// not list where the root's instances of it live.
type LiveImportPairingNotListed struct {
	Type      string   `json:"type"`
	Addresses []string `json:"addresses"`
	Reason    string   `json:"reason"`
}

// LiveImportPairingOutside is one declared instance of a provider outside
// the listing. ImportID is the import id when it renders from configuration.
type LiveImportPairingOutside struct {
	Address  string `json:"address"`
	Type     string `json:"type"`
	Provider string `json:"provider"`
	Reason   string `json:"reason"`
	ImportID string `json:"import_id,omitempty"`
}

// LiveImportPairingKept is one log or hand line a run left as written.
type LiveImportPairingKept struct {
	Address  string `json:"address"`
	ID       string `json:"id"`
	From     string `json:"from"`
	Conflict string `json:"conflict"`
	Line     int    `json:"line"`
	// IDProof is the line's id_proof, as on a live-import -ids entry
	// ([LiveImportIDsEntry.IDProof]): "proven", "refused" or "none" for a
	// line read from a log, show -json or a state file, omitted for a hand
	// line.
	IDProof string `json:"id_proof,omitempty"`
}

// LiveImportPairingProvider is one provider configuration whose account or
// region the listing does not cover.
type LiveImportPairingProvider struct {
	Provider string `json:"provider"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Account  string `json:"account"`
	Region   string `json:"region"`
	Reason   string `json:"reason"`
}

// LiveImportPairingUndecided is a resource block or module call whose
// count, for_each or enabled cannot be expanded from configuration, so its
// instances are not known.
type LiveImportPairingUnpaired struct {
	Address string `json:"address"`
	Type    string `json:"type,omitempty"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
}

// LiveImportPairingCannotTell is one declared instance whose kind the
// listing did not observe.
type LiveImportPairingCannotTell struct {
	Address string `json:"address"`
	Type    string `json:"type"`
	// Kinds are the listed kinds its objects would be, none of them
	// observed.
	Kinds  []string `json:"kinds"`
	Reason string   `json:"reason"`
}

// LiveImportPairingUnobserved is one coverage entry the listing could not
// read.
type LiveImportPairingUnobserved struct {
	ListedType string `json:"listed_type"`
	Location   string `json:"location,omitempty"`
	Verdict    string `json:"verdict"`
	Detail     string `json:"detail,omitempty"`
}

// LiveImportPairingUndecided is one block whose instances are not known.
type LiveImportPairingUndecided struct {
	Address string `json:"address"`
	Reason  string `json:"reason"`
}

// LiveImportPairingCounts counts each group. Declared is every declared
// resource instance after expansion.
type LiveImportPairingCounts struct {
	Declared  int `json:"declared"`
	Paired    int `json:"paired"`
	Ambiguous int `json:"ambiguous"`
	// NeedsConfirmation counts the instances under needs_confirmation.
	NeedsConfirmation int `json:"needs_confirmation"`
	Unmatched         int `json:"unmatched"`
	Unclaimed         int `json:"unclaimed"`
	NotListed         int `json:"not_listed"`
	// OutsideListing counts the instances under outside_listing.
	OutsideListing int `json:"outside_listing"`
	Kept           int `json:"kept"`
	// Overruled counts the lines under overruled.
	Overruled    int `json:"overruled,omitempty"`
	Owned        int `json:"owned"`
	Undetermined int `json:"undetermined"`
	Unpaired     int `json:"unpaired"`
	// CannotTell counts the instances under cannot_tell.
	CannotTell int `json:"cannot_tell,omitempty"`
}

// PairingJSON prints rep as one JSON document.
func (v *LiveImportHuman) PairingJSON(rep LiveImportPairingReport) {
	encoded, err := MarshalLiveImportPairing(rep)
	if err != nil {
		v.view.streams.Print(fmt.Sprintf("{\"error\": %q}\n", err.Error()))
		return
	}
	v.view.streams.Print(string(encoded))
}

// MarshalLiveImportPairing is the report as written to <file>.report.json
// and printed under -json: indented, no HTML escaping, a final newline.
func MarshalLiveImportPairing(rep LiveImportPairingReport) ([]byte, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// Pairing prints rep as text.
func (v *LiveImportHuman) Pairing(rep LiveImportPairingReport) {
	var b strings.Builder
	fmt.Fprintf(&b, "\nPaired the declared instances of this root (estate %q) with index version %s, scope %s, account %s. Nothing was written to the cloud.\n", rep.Estate, rep.Index.Version, rep.Index.Scope, rep.Index.Account)
	if rep.Index.Chosen != "" {
		fmt.Fprintf(&b, "%s\n", rep.Index.Chosen)
	}
	c := rep.Counts
	fmt.Fprintf(&b, "\n%d declared: %d paired, %d already owned, %d ambiguous, %d unmatched, %d of types not listed, %d of providers outside this listing, %d undetermined blocks. %d listed objects unclaimed. %d log or hand lines kept.\n\n",
		c.Declared, c.Paired, c.Owned, c.Ambiguous, c.Unmatched, notListedInstances(rep.NotListed), c.OutsideListing, c.Undetermined, c.Unclaimed, c.Kept)

	for _, p := range rep.Paired {
		fmt.Fprintf(&b, "  paired     %s = %s (%s)\n", p.Address, p.ID, p.On)
	}
	for _, p := range rep.Owned {
		fmt.Fprintf(&b, "  owned      %s = %s (already carries this estate's marker)\n", p.Address, p.ID)
	}
	for _, e := range rep.Ambiguous {
		fmt.Fprintf(&b, "  ambiguous  %s: %s\n", e.Address, e.Reason)
		for _, cand := range e.Candidates {
			if cand.Line != "" {
				fmt.Fprintf(&b, "               %s\n", cand.Line)
			} else {
				fmt.Fprintf(&b, "               %s (%s)\n", cand.Node, cand.IDReason)
			}
		}
	}
	for _, e := range rep.Unmatched {
		fmt.Fprintf(&b, "  unmatched  %s: %s\n", e.Address, e.Reason)
	}
	for _, n := range rep.NotListed {
		fmt.Fprintf(&b, "  not listed %s (%d): %s\n", n.Type, len(n.Addresses), n.Reason)
	}
	for _, o := range rep.OutsideListing {
		fmt.Fprintf(&b, "  outside    %s: %s. Match it by hand, or set it aside until after the import.\n", o.Address, o.Reason)
	}
	for _, u := range rep.Undecided {
		fmt.Fprintf(&b, "  undetermined %s: %s\n", u.Address, u.Reason)
	}
	for _, p := range rep.Uncovered {
		fmt.Fprintf(&b, "  provider   %s: %s\n", p.Provider, p.Reason)
	}
	for _, k := range rep.Kept {
		if k.Conflict != "" {
			fmt.Fprintf(&b, "  kept       %s = %s (%s): %s\n", k.Address, k.ID, k.From, k.Conflict)
		}
	}
	if len(rep.Overruled) > 0 {
		fmt.Fprintf(&b, "\n%d log lines lost to the listing, which pairs on this root's configuration:\n", len(rep.Overruled))
	}
	for _, k := range rep.Overruled {
		fmt.Fprintf(&b, "  overruled  %s = %s (%s): %s\n", k.Address, k.ID, k.From, k.Conflict)
	}
	for _, n := range rep.Notes {
		fmt.Fprintf(&b, "\n%s\n", n)
	}
	fmt.Fprintf(&b, "\nWrote %s and %s.report.json.\n", rep.PairsFile, rep.PairsFile)
	if rep.Next != "" {
		fmt.Fprintf(&b, "%s\n", rep.Next)
	}
	v.view.streams.Print(b.String())
}

func notListedInstances(groups []LiveImportPairingNotListed) int {
	n := 0
	for _, g := range groups {
		n += len(g.Addresses)
	}
	return n
}
