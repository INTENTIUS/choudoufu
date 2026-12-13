// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"fmt"
	"sort"
	"strings"
)

// LiveImportEntry is one resource instance's ratification verdict, in a
// form this package can render without importing the liveimport package.
// The fields correspond to liveimport.Entry.
type LiveImportEntry struct {
	Addr     string
	TypeName string
	Status   string
	Detail   string
	LiveID   string
	Drifted  []string

	// Undeclared is "undeclared" or "undetermined" when the configuration
	// does not declare Addr, or cannot say whether it does (GitHub issue
	// #2455). Such an entry is listed under its own heading, never with the
	// eligible ones, and nothing is written for it.
	Undeclared string
}

// LiveImportReport is the whole ratification report "choudoufu
// live-import" prints before any tag is written.
type LiveImportReport struct {
	Estate    string
	StatePath string
	Entries   []LiveImportEntry

	// Adopt is set for a run from an adoption file (-adopt, GitHub issue
	// #2287) in place of a state file; StatePath is then empty.
	Adopt *LiveImportAdoption

	// Bar is set for a run from a state: the root's plan with every instance
	// -approve would leave in place, and whether it clears the bar.
	Bar *LiveImportBar
}

// LiveImportAdoption is what a -adopt run adds to the report: the file and
// index version it read, the selections it refused, and every marker write
// -approve would make, each a tags-only write.
type LiveImportAdoption struct {
	AdoptPath    string
	ScopeKey     string
	IndexVersion string
	Refused      []LiveImportAdoptRefusal
	Writes       []LiveImportMarkerWrite
}

// LiveImportAdoptRefusal is one selection a -adopt run will not adopt.
type LiveImportAdoptRefusal struct {
	Node     string
	As       string
	TypeName string
	ImportID string
	Reason   string
}

// LiveImportMarkerWrite is one tags-only write -approve would make.
type LiveImportMarkerWrite struct {
	Addr     string
	TypeName string
	Node     string
	ImportID string
	// Tags is every key the write sets, rendered key=value, sorted.
	Tags []string
}

// LiveImportOutcome is one resource instance's stamp outcome, in a form
// this package can render without importing the liveimport package. The
// fields correspond to liveimport.StampOutcome.
type LiveImportOutcome struct {
	Addr     string
	TypeName string
	Outcome  string
	Detail   string
}

// LiveImportStamped is what one -approve run did.
type LiveImportStamped struct {
	Estate   string
	Outcomes []LiveImportOutcome

	// IdentitiesRecorded is [liveimport.StampReport.IdentitiesRecorded]:
	// GitHub issue #364 unit A2's count of instances that now carry a
	// kind=identity record, across every carrier that can hold one -
	// stamped, untaggable, and markers=record selected - and never a
	// record-backed instance's own kind=object value. Rendered as its own
	// sentence rather than folded into the outcome line below, so every
	// crossing script's existing grep against that exact line keeps
	// matching byte for byte.
	IdentitiesRecorded int
}

// LiveImport renders what "choudoufu live-import" produces: the
// ratification report first, always, and the stamp report only on a run
// given -approve. Diagnostics do not come through here: they go to [View]
// and out to stderr, the way every other command's do.
type LiveImport interface {
	Ratification(rep LiveImportReport)
	Stamped(rep LiveImportStamped)
	// IDs and IDsJSON print a -ids run's report (GitHub issue #2446).
	IDs(doc LiveImportIDsDocument)
	IDsJSON(doc LiveImportIDsDocument)
	// ReadVariableJSON prints a -read-variable run's one document.
	ReadVariableJSON(doc LiveImportReadVariable)
	// ClassifyJSON prints a -classify-plan document on stdout.
	ClassifyJSON(doc LiveImportClassifyDocument)
	// StateJSON prints a run from a state as one JSON document.
	StateJSON(doc LiveImportStateDocument)
	// Pairs prints -pairs-from's pairs v1 lines exactly as given.
	Pairs(text string)
	// PairsSummary prints, on stderr, what -pairs-from left out.
	PairsSummary(s LiveImportPairsFrom)
	// Pairing and PairingJSON print a -pair-out run's report (GitHub issue
	// #2445).
	Pairing(rep LiveImportPairingReport)
	PairingJSON(rep LiveImportPairingReport)
}

// NewLiveImport returns the human-readable implementation. There is no
// JSON implementation, matching live-mv.
func NewLiveImport(view *View) LiveImport {
	return &LiveImportHuman{view: view}
}

// LiveImportHuman writes both reports to the view's output stream.
type LiveImportHuman struct {
	view *View
}

var _ LiveImport = (*LiveImportHuman)(nil)

// liveImportStatusOrder is the order statuses print in: the two
// something-to-see-here statuses first, then the three that a run cannot
// act on, each explained once above its group rather than once per row.
var liveImportStatusOrder = []string{"VERIFIED", "DRIFTED", "MISSING", "UNTAGGABLE", "UNADMITTED_TYPE"}

var liveImportStatusHeadline = map[string]string{
	"VERIFIED":        "verified against the live system",
	"DRIFTED":         "verified, but drifted from the live system",
	"MISSING":         "could not be verified",
	"UNTAGGABLE":      "outside the taggable subset",
	"UNADMITTED_TYPE": "outside the admitted type set",
}

func (v *LiveImportHuman) Ratification(rep LiveImportReport) {
	if rep.Adopt != nil {
		v.adoption(rep)
		return
	}
	var b strings.Builder

	fmt.Fprintf(&b, "\nRatifying %s for estate %q against the live system. This was read-only: nothing was written.\n\n", rep.StatePath, rep.Estate)

	byStatus := make(map[string][]LiveImportEntry)
	var undeclared []LiveImportEntry
	for _, e := range rep.Entries {
		if e.Undeclared != "" {
			undeclared = append(undeclared, e)
			continue
		}
		byStatus[e.Status] = append(byStatus[e.Status], e)
	}

	if len(rep.Entries) == 0 {
		b.WriteString("The state file names no managed resource instances. Nothing to ratify.\n")
	}

	if len(undeclared) > 0 {
		sort.Slice(undeclared, func(i, j int) bool { return undeclared[i].Addr < undeclared[j].Addr })
		fmt.Fprintf(&b, "UNDECLARED (%d) - the configuration here does not declare these addresses, or cannot say from configuration alone whether it does; nothing is written for them:\n", len(undeclared))
		for _, e := range undeclared {
			liveID := e.LiveID
			if liveID == "" {
				liveID = "-"
			}
			fmt.Fprintf(&b, "  %-42s %-24s live id: %s (%s)\n", e.Addr, e.TypeName, liveID, e.Status)
			fmt.Fprintf(&b, "    %s\n", e.Detail)
		}
		b.WriteString("\n")
	}

	for _, status := range liveImportStatusOrder {
		entries := byStatus[status]
		if len(entries) == 0 {
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Addr < entries[j].Addr })
		fmt.Fprintf(&b, "%s (%d) - %s:\n", status, len(entries), liveImportStatusHeadline[status])
		for _, e := range entries {
			liveID := e.LiveID
			if liveID == "" {
				liveID = "-"
			}
			fmt.Fprintf(&b, "  %-42s %-24s live id: %s\n", e.Addr, e.TypeName, liveID)
			fmt.Fprintf(&b, "    %s\n", e.Detail)
		}
		b.WriteString("\n")
	}

	verified := len(byStatus["VERIFIED"]) + len(byStatus["DRIFTED"])
	fmt.Fprintf(&b, "%d of %d resource instance(s) are eligible for stamping (VERIFIED or DRIFTED).\n", verified, len(rep.Entries))
	b.WriteString(fmt.Sprintf("\n%s was opened once, read-only, and will not be opened again by this run - not to write it, and not to read it a second time.\n", rep.StatePath))
	if bar := rep.Bar; bar != nil {
		b.WriteString("\n")
		writeLiveImportPlan(&b, "The root's plan with every instance -approve would stamp or record in place", bar.Plan)
		if !bar.Holds {
			// Under -approve this report is the run's last word: no stamp
			// report follows, so its count line ("... failed, ... skipped.")
			// is absent, and a reader that looks for it reads the run as
			// not stamped.
			if bar.Approve {
				fmt.Fprintf(&b, "Nothing was written: %s\n", bar.Reason)
			} else {
				fmt.Fprintf(&b, "No tag has been written, and -approve would write none: %s\n", bar.Reason)
			}
			v.view.streams.Print(b.String())
			return
		}
	}
	if verified > 0 {
		b.WriteString("No tag has been written. Rerun with -approve to stamp tofu-estate and tofu-address onto every eligible resource above.\n")
	} else {
		b.WriteString("No tag has been written, and none would be: nothing above is eligible for stamping.\n")
	}

	v.view.streams.Print(b.String())
}

// liveImportOutcomeOrder is the order outcome groups print in: what was
// written first, then what was already so, then what was not attempted. An
// outcome missing from this list renders nowhere at all, so a resource
// carrying it vanishes from the report rather than printing oddly -
// TestEveryStampOutcomePrintsAHeadline holds the list and the headline map
// against each other for that reason.
var liveImportOutcomeOrder = []string{
	"STAMPED", "ALREADY_STAMPED", "RECORDED", "SENSITIVITY_RECORDED", "ALREADY_RECORDED", "FAILED", "SKIPPED",
}

// liveImportOutcomeHeadline explains each outcome group once, above the
// group, rather than once per row.
//
// SENSITIVITY_RECORDED is a separate group from RECORDED on purpose, and the
// distinction is a count rather than a wording: a re-migrated estate's
// long-standing records are rewritten to carry the sensitivity a newer
// choudoufu persists, and calling that "newly recorded" tells an operator
// that fifty resources were just seeded into a store that has held them for
// weeks. See liveimport.OutcomeSensitivityRecorded.
var liveImportOutcomeHeadline = map[string]string{
	"STAMPED":              "stamped",
	"ALREADY_STAMPED":      "already carried this estate's markers; no write made",
	"RECORDED":             "record-backed: its value was seeded into the estate's record store, which is where such a resource's identity lives",
	"SENSITIVITY_RECORDED": "record-backed, and the record store already held this exact value; the record was rewritten to carry which of its attributes are sensitive, and nothing else changed",
	"ALREADY_RECORDED":     "record-backed, and the record store already held exactly this object; no write made",
	"SKIPPED":              "not attempted (see the ratification report above)",
	"FAILED":               "a write was attempted and refused, or failed",
}

// pluralIdentitySuffix is "y" for exactly one identity and "ies" otherwise,
// so the sentence it feeds reads "1 identity recorded." rather than
// "1 identities recorded.".
func pluralIdentitySuffix(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

func (v *LiveImportHuman) Stamped(rep LiveImportStamped) {
	var b strings.Builder

	b.WriteString("\nApprove: stamping tofu-estate and tofu-address on every eligible resource, and seeding the record store for every record-backed one. This was a cloud write, one tags-only apply per stamped resource.\n\n")

	byOutcome := make(map[string][]LiveImportOutcome)
	for _, o := range rep.Outcomes {
		byOutcome[o.Outcome] = append(byOutcome[o.Outcome], o)
	}

	for _, outcome := range liveImportOutcomeOrder {
		outcomes := byOutcome[outcome]
		if len(outcomes) == 0 {
			continue
		}
		sort.Slice(outcomes, func(i, j int) bool { return outcomes[i].Addr < outcomes[j].Addr })
		fmt.Fprintf(&b, "%s (%d) - %s:\n", outcome, len(outcomes), liveImportOutcomeHeadline[outcome])
		for _, o := range outcomes {
			fmt.Fprintf(&b, "  %-42s %-24s %s\n", o.Addr, o.TypeName, o.Detail)
		}
		b.WriteString("\n")
	}

	stamped := len(byOutcome["STAMPED"])
	failed := len(byOutcome["FAILED"])
	// "newly recorded" counts RECORDED alone. A SENSITIVITY_RECORDED record
	// was already there and is counted in its own term, because the whole
	// point of the distinction is that a re-migration of an estate that has
	// been recorded for weeks must not print that number as new work.
	fmt.Fprintf(&b, "%d resource(s) newly stamped, %d already stamped, %d newly recorded, %d re-recorded for sensitivity only, %d already recorded, %d failed, %d skipped.\n",
		stamped, len(byOutcome["ALREADY_STAMPED"]), len(byOutcome["RECORDED"]), len(byOutcome["SENSITIVITY_RECORDED"]), len(byOutcome["ALREADY_RECORDED"]), failed, len(byOutcome["SKIPPED"]))
	// GitHub issue #364 unit A2. A separate sentence, deliberately: the line
	// above is what every live/e2e crossing script's own grep matches by
	// exact substring, and appending a clause to it - even after its own
	// final period - would still risk a script anchored on "... skipped."
	// meaning "and nothing after". This line is new territory instead.
	fmt.Fprintf(&b, "%d identit%s recorded.\n", rep.IdentitiesRecorded, pluralIdentitySuffix(rep.IdentitiesRecorded))
	b.WriteString("The tfstate file was not touched: it was read once, at the start of this run, and never opened again.\n")
	if failed > 0 {
		b.WriteString("Nothing about a FAILED resource's live tags was changed; it is exactly as it was before this run. Re-running live-import is safe: STAMPED and ALREADY_STAMPED resources are no-ops the second time.\n")
	}

	v.view.streams.Print(b.String())
}

// adoption is [LiveImportHuman.Ratification] for a -adopt run. Every marker
// write is listed as what it is, a tags-only write (Q3 of the ruling on
// GitHub issue #2284), and every refused selection is named with its reason.
func (v *LiveImportHuman) adoption(rep LiveImportReport) {
	var b strings.Builder
	a := rep.Adopt

	fmt.Fprintf(&b, "\nAdopting from %s (index %s, version %s) into estate %q. Each object was read again from the live system; the index only named it. This was read-only: nothing was written.\n\n",
		a.AdoptPath, a.ScopeKey, a.IndexVersion, rep.Estate)

	if len(a.Refused) > 0 {
		refused := append([]LiveImportAdoptRefusal(nil), a.Refused...)
		sort.Slice(refused, func(i, j int) bool { return refused[i].Node < refused[j].Node })
		fmt.Fprintf(&b, "REFUSED (%d) - will not be adopted:\n", len(refused))
		for _, r := range refused {
			typeName := r.TypeName
			if typeName == "" {
				typeName = "-"
			}
			fmt.Fprintf(&b, "  %-42s %-24s node: %s\n", r.As, typeName, r.Node)
			fmt.Fprintf(&b, "    %s\n", r.Reason)
		}
		b.WriteString("\n")
	}

	byStatus := make(map[string][]LiveImportEntry)
	for _, e := range rep.Entries {
		byStatus[e.Status] = append(byStatus[e.Status], e)
	}
	for _, status := range liveImportStatusOrder {
		entries := byStatus[status]
		if len(entries) == 0 {
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Addr < entries[j].Addr })
		fmt.Fprintf(&b, "%s (%d) - %s:\n", status, len(entries), liveImportStatusHeadline[status])
		for _, e := range entries {
			liveID := e.LiveID
			if liveID == "" {
				liveID = "-"
			}
			fmt.Fprintf(&b, "  %-42s %-24s live id: %s\n", e.Addr, e.TypeName, liveID)
			fmt.Fprintf(&b, "    %s\n", e.Detail)
		}
		b.WriteString("\n")
	}

	if len(a.Writes) > 0 {
		fmt.Fprintf(&b, "Marker writes -approve would make (%d), each a tags-only write that changes nothing else on the object:\n", len(a.Writes))
		for _, w := range a.Writes {
			fmt.Fprintf(&b, "  %-42s %-24s import id: %s\n", w.Addr, w.TypeName, w.ImportID)
			fmt.Fprintf(&b, "    tags only: %s\n", strings.Join(w.Tags, ", "))
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "%d selection(s) refused, %d instance(s) eligible for a marker write.\n", len(a.Refused), len(a.Writes))
	if len(a.Writes) > 0 {
		b.WriteString("No tag has been written. Rerun with -approve to make the marker writes above. A plan that would replace an object or change anything besides its tags is still refused at -approve.\n")
	} else {
		b.WriteString("No tag has been written, and none would be: nothing above is eligible for a marker write.\n")
	}
	v.view.streams.Print(b.String())
}
