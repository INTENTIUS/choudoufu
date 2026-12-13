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

// LiveCheckReport is one configuration's verdict, in a form this package can
// render without importing internal/live/check.
//
// It follows [LiveMvReport]'s convention for the same reason: the
// analysis package decides what is true, and this package decides how it
// reads. The fields are already-decided facts - the ranking, the site cap
// and the type summarization all happen before a report gets here.
type LiveCheckReport struct {
	// Dir is the directory that was checked, as the user named it.
	Dir string

	// Blocked is whether anything refused the configuration.
	Blocked bool

	// Instances is how many managed resource instances resolved, and Sites
	// how many refused positions were found.
	Instances int
	Sites     int

	// Reads is how many sites resolve at plan time through an eligible
	// data-source read. That finding is listed with the others but never
	// makes Blocked true (GitHub issue #2295), so a clear verdict names the
	// count in its headline.
	Reads int

	// StoreAssumedWritable and RecordOnly are GitHub issue #2296's
	// statement: the record store the stamp check took as writable, and how
	// many instances that exempted. Empty and zero when it exempted nothing.
	StoreAssumedWritable string
	RecordOnly           int

	// Findings are the refusals, already ranked.
	Findings []LiveCheckFinding

	// Warnings are non-fatal diagnostics, as a title and a count each.
	Warnings []LiveCheckCount

	// Checked, Partial and Unchecked name the live-path stages behind this
	// verdict: the ones run in full, the ones run in part, and the ones
	// nobody looked at. All three are always printed: see
	// [LiveCheckHuman.Report].
	Checked   []string
	Partial   []string
	Unchecked []string

	// Schemas is whether provider schemas were available.
	Schemas bool

	// UnresolvedModules are module calls whose contents went unchecked.
	UnresolvedModules []LiveCheckModule

	// UnsetVariables are required input variables that had no value.
	UnsetVariables []string

	// VariableDependentFindings is how many refusals have at least one site
	// reading an unset variable, and FullyVariableDependent how many have
	// no other kind of site. The second is the number that would go away if
	// the variables were supplied; the first is the number that might
	// change. Issue #161.
	VariableDependentFindings int
	FullyVariableDependent    int

	// OnlyBackendRemains is true when the configuration is not blocked and
	// the only warning is the state-backend rule: the sole remaining
	// friction is a backend or cloud block, which choudoufu ignores rather
	// than reads. Since GitHub issue #2213 it stays beside a live block, and
	// since #2293 an s3, gcs or azurerm backend is where the records go, so
	// the verdict says to keep it.
	//
	// Before #214 demoted state-backend from a fatal finding to a warning,
	// this named the "one edit from moving" case (#175): 11 of 145 real
	// published estates were blocked on exactly this rule and nothing else.
	// That case cannot occur anymore - state-backend never reaches
	// Findings, so it can no longer be what blocks a configuration - but the
	// clean verdict it now describes is still worth calling out by name
	// rather than folding into an unqualified "nothing is refused".
	OnlyBackendRemains bool

	// Estate is the name this configuration's own "live" block declares,
	// when it declares one and sets the argument - [check.Report.Estate]
	// passed straight through. Empty for most directories this command
	// runs against, since it runs with no live block by design. Printed
	// only by -json (see [LiveCheckJSON.Report]): the human report has
	// never named the estate, and #790 does not ask it to start.
	//
	// Since GitHub issue #2293 it is the name a run would resolve (see
	// Setup), and empty only when nothing resolves.
	Estate string

	// Setup is GitHub issue #2293's resolved estate and record store, for a
	// caller that reads no HCL. Nil leaves estate_source and record_store
	// out of the document.
	Setup *LiveSetup

	// InstanceRoster and References are GitHub issue #790's declared
	// roster: every instance this analysis named an address for
	// ([check.Report.Roster]), and every cross-estate data-source edge
	// live/OUTPUTS.md's pattern describes ([check.Report.References]).
	// Both are empty in the human report - [LiveCheckJSON.Report] is their
	// sole reader - because the text report already carries the same facts
	// one summarized count at a time (Instances above, and the Findings a
	// refused instance falls under) and #790 asks for a per-instance
	// restatement in JSON, not a new paragraph in the prose.
	InstanceRoster []LiveCheckInstance
	References     []LiveCheckReference

	// Hosted is GitHub issue #2448's section: what the configuration still
	// asks of the hosted platform. Nil leaves it out of both outputs.
	Hosted *LiveCheckHosted
}

// LiveCheckHosted is the hosted-service section. Its JSON form is the
// contract terragucci's init reads from "live-check -json": one object under
// "hosted_service", absent when the configuration has no cloud block and no
// remote backend, holding the host and one array of findings. The kind values
// are fixed (see internal/live/check, the Hosted* constants); add one, never
// rename one.
type LiveCheckHosted struct {
	Host     string                   `json:"host"`
	Findings []LiveCheckHostedFinding `json:"findings"`
}

// LiveCheckHostedFinding is one dependency on the hosted platform. File is
// relative to the checked directory and slash-separated, Line is 1-based,
// Address is the module call, resource, variable or provider block when there
// is one, and Replacement is what to do instead.
type LiveCheckHostedFinding struct {
	Kind        string `json:"kind"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Address     string `json:"address,omitempty"`
	Message     string `json:"message"`
	Replacement string `json:"replacement"`
}

// LiveCheckInstance is one declared address in #790's roster: an
// [check.Instance] shaped for JSON, with the field names the issue's own
// Ask fixes ("instances[]: address, type, rung ..., and for a refused
// instance the rule and the reason").
type LiveCheckInstance struct {
	Address string `json:"address"`
	Type    string `json:"type,omitempty"`
	Rung    string `json:"rung,omitempty"`
	Refused bool   `json:"refused,omitempty"`
	Rule    string `json:"rule,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// LiveCheckReference is one cross-estate edge: a [check.Reference] shaped
// for JSON, with the field names the issue's own Ask fixes ("references[]:
// every data source whose filters name tag:tofu-estate ..., as {from,
// estate, address}, plus the resources in this configuration that read
// it").
type LiveCheckReference struct {
	From    string   `json:"from"`
	Estate  string   `json:"estate"`
	Address string   `json:"address,omitempty"`
	ReadBy  []string `json:"read_by,omitempty"`
}

// LiveCheckFinding is one refusal and where it fired.
type LiveCheckFinding struct {
	// Rule is the refusal's stable identity (check.Refusal.ID): the lint
	// rule id, or the Summary an identity or data-read diagnostic carries.
	// Only -json prints it.
	Rule string

	// Title is the refusal's one-line summary, and Layer which pass
	// produced it.
	Title string
	Layer string

	// SiteCount is how many places it fired, which may exceed the number of
	// Examples.
	SiteCount int

	// Types is the per-resource-type breakdown for a type-shaped rule, and
	// is empty for every other rule. When it is set it replaces Examples in
	// the output: a rule that fires on four hundred resources of nine types
	// is read as nine lines, not four hundred.
	Types []LiveCheckCount

	// Examples are the first few positions, as "file:line" and an address.
	Examples []LiveCheckSite

	// MoreSites is how many positions were not shown.
	MoreSites int

	// Remedy is what to do about it, and DocsRef the shipped document that
	// explains it. An empty DocsRef is printed as the gap it is rather than
	// omitted.
	Remedy  string
	DocsRef string

	// UnsetVarRefs are the valueless input variables this refusal's sites
	// read, and UnsetVarSites how many of its sites read one.
	UnsetVarRefs  []string
	UnsetVarSites int
}

// LiveCheckRefusal is one refusal in -json's top-level "refusals" array:
// everything that makes "blocked" true, including the refusals that are not
// tied to one roster instance (a logical resource resolves an identity and
// is still refused by a lint rule). Fields are named for what a CI consumer
// prints: rule, the one-line reason, and where it fired.
type LiveCheckRefusal struct {
	Rule      string               `json:"rule"`
	Layer     string               `json:"layer,omitempty"`
	Reason    string               `json:"reason"`
	Remedy    string               `json:"remedy,omitempty"`
	DocsRef   string               `json:"docs_ref,omitempty"`
	Count     int                  `json:"count"`
	Types     []LiveCheckTypeCount `json:"types,omitempty"`
	Sites     []LiveCheckSiteJSON  `json:"sites,omitempty"`
	MoreSites int                  `json:"more_sites,omitempty"`
}

// LiveCheckTypeCount is one resource type's share of a type-shaped refusal.
type LiveCheckTypeCount struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// LiveCheckSiteJSON is one position a refusal fired at.
type LiveCheckSiteJSON struct {
	Address  string `json:"address,omitempty"`
	Location string `json:"location,omitempty"`
}

// LiveCheckSite is one position.
type LiveCheckSite struct {
	Location string
	Address  string
}

// LiveCheckCount is a labelled count: a resource type's share of a
// type-shaped refusal, or a warning and how often it fired.
type LiveCheckCount struct {
	Label string
	Count int
}

// LiveCheckModule is one module call that could not be read.
type LiveCheckModule struct {
	Path   string
	Source string
}

// LiveCheck renders what "choudoufu live-check" prints. Diagnostics do not
// come through here; they go to [View] like every other command's.
type LiveCheck interface {
	Report(rep LiveCheckReport)
}

// NewLiveCheck returns the human-readable implementation.
//
// There was no JSON implementation before GitHub issue #790: the other
// consumer of this analysis, tools/corpus-gen, calls internal/live/check
// directly rather than parsing command output, and nothing outside this
// repository had a reason to run the binary at all. #790 is that reason -
// behold, named in the issue, draws an estate as boxes with cross-member
// edges and parses no HCL of its own by design, so it needs the compiler's
// own output the way a chant project's compiler already gives it one. See
// [NewLiveCheckJSON].
func NewLiveCheck(view *View) LiveCheck {
	return &LiveCheckHuman{view: view}
}

// LiveCheckHuman writes the verdict to the view's output stream.
type LiveCheckHuman struct {
	view *View
}

var _ LiveCheck = (*LiveCheckHuman)(nil)

// Report prints the verdict, then what stops it, then what to do about each,
// then what was not checked.
//
// The last section is not optional and is not conditional on the verdict. It
// is the one a reader of a clean report most needs, because a clean report
// covers three of the six live-path stages and would otherwise read as a
// promise about the other three.
func (v *LiveCheckHuman) Report(rep LiveCheckReport) {
	var b strings.Builder

	if rep.Blocked {
		// The headline distinguishes refusals that survive missing
		// variable values from ones that may not (issue #161). Someone
		// assessing compatibility reads this line and stops, so a count
		// inflated by unsupplied variables is wrong in the direction that
		// makes this fork look worse than it is - and the audiences most
		// worth winning, whose variables come from a pipeline, are exactly
		// the ones who run with none of them set.
		settled := len(rep.Findings) - rep.FullyVariableDependent
		switch {
		case settled == 0 && rep.FullyVariableDependent > 0:
			fmt.Fprintf(&b, "\n%s is inconclusive: every refusal below depends on an input variable that\n", rep.Dir)
			fmt.Fprintf(&b, "had no value. Supply %s and run this again.\n", varPhrase(rep.UnsetVariables))
			fmt.Fprintf(&b, "%d refusal(s) across %d site(s); %d managed resource instance(s) resolved.\n",
				len(rep.Findings), rep.Sites, rep.Instances)
		case rep.FullyVariableDependent > 0:
			fmt.Fprintf(&b, "\n%s cannot move under live resource markers yet.\n", rep.Dir)
			fmt.Fprintf(&b, "%d refusal(s) across %d site(s); %d managed resource instance(s) resolved.\n",
				len(rep.Findings), rep.Sites, rep.Instances)
			fmt.Fprintf(&b, "%d of those refusal(s) depend entirely on an input variable that had no value and\n", rep.FullyVariableDependent)
			fmt.Fprintf(&b, "may not be real; supply %s to find out.\n", varPhrase(rep.UnsetVariables))
		default:
			fmt.Fprintf(&b, "\n%s cannot move under live resource markers yet.\n", rep.Dir)
			fmt.Fprintf(&b, "%d refusal(s) across %d site(s); %d managed resource instance(s) resolved.\n",
				len(rep.Findings), rep.Sites, rep.Instances)
		}
	} else if rep.OnlyBackendRemains {
		// #215: the estate is clean, but the only warning below is its
		// backend or cloud block. Since #2213 the block stays beside a live
		// block, ignored for state, and since #2293 it is where records go
		// and where live-import reads the old state, so this sentence says
		// to keep it. Before #2213 it said to delete it, because a live
		// block beside one refused to load (#268).
		fmt.Fprintf(&b, "\n%s already moves under live resource markers.\n", rep.Dir)
		fmt.Fprintf(&b, "The only warning below is its backend or cloud block, which this check does not read.\n")
		fmt.Fprintf(&b, "Keep it when you add a live block: it is ignored for state, live-import reads the old\n")
		fmt.Fprintf(&b, "state from it, and an s3, gcs or azurerm backend holds the records unless the live\n")
		fmt.Fprintf(&b, "block names a record_store.\n")
		fmt.Fprintf(&b, "%d managed resource instance(s) resolved.\n", rep.Instances)
	} else {
		fmt.Fprintf(&b, "\nNothing in %s is refused by the two checks below.\n", rep.Dir)
		fmt.Fprintf(&b, "%d managed resource instance(s) resolved.\n", rep.Instances)
	}
	if rep.StoreAssumedWritable != "" {
		// GitHub issue #2296: live-plan exempts these only after probing the
		// store, so the verdict says which store it assumed.
		fmt.Fprintf(&b, "The stamp check took the %s record store as writable: %d instance(s)\n", rep.StoreAssumedWritable, rep.RecordOnly)
		fmt.Fprintf(&b, "with nowhere to carry a marker are found by the record the apply writes. A run\n")
		fmt.Fprintf(&b, "that may only read that store still refuses them.\n")
	}
	if !rep.Blocked && rep.Reads > 0 {
		// GitHub issue #2295: the eligible read is not a refusal, but the
		// plan depends on it, so a clear verdict says how much does.
		fmt.Fprintf(&b, "%d site(s) resolve at plan time through a data-source read, which this check\n", rep.Reads)
		fmt.Fprintf(&b, "does not perform. live-plan reads them before resolution.\n")
	}

	for _, finding := range rep.Findings {
		fmt.Fprintf(&b, "\n%s  (%d site(s), %s)\n", finding.Title, finding.SiteCount, finding.Layer)
		if finding.UnsetVarSites > 0 {
			if finding.UnsetVarSites == finding.SiteCount {
				fmt.Fprintf(&b, "  May not be real: every site reads %s, which had no value.\n", varPhrase(finding.UnsetVarRefs))
			} else {
				fmt.Fprintf(&b, "  %d of these site(s) read %s, which had no value, and may not be real.\n",
					finding.UnsetVarSites, varPhrase(finding.UnsetVarRefs))
			}
		}

		switch {
		case len(finding.Types) > 0:
			for _, tc := range finding.Types {
				fmt.Fprintf(&b, "    %-40s %d\n", tc.Label, tc.Count)
			}
		default:
			for _, site := range finding.Examples {
				switch {
				case site.Location == "" && site.Address == "":
					// A site with neither a position nor an address has
					// nothing to show, and printing it produced a line of
					// four spaces. internal/live/projection raises both of
					// the refusals internal/live/check computes offline with
					// tfdiags.Sourceless, so this is every site of every
					// projection finding today. The remedy and the docs
					// reference below carry what is known about it.
					continue
				case site.Address != "":
					fmt.Fprintf(&b, "    %s  %s\n", site.Location, site.Address)
				default:
					fmt.Fprintf(&b, "    %s\n", site.Location)
				}
			}
		}
		if finding.MoreSites > 0 {
			fmt.Fprintf(&b, "    ... and %d more\n", finding.MoreSites)
		}

		if finding.Remedy != "" {
			fmt.Fprintf(&b, "  %s\n", finding.Remedy)
		}
		if finding.DocsRef != "" {
			fmt.Fprintf(&b, "  See %s.\n", finding.DocsRef)
		} else {
			fmt.Fprintf(&b, "  No shipped document describes this refusal yet.\n")
		}
	}

	fmt.Fprintf(&b, "\nChecked: %s.\n", strings.Join(rep.Checked, ", "))
	if len(rep.Partial) > 0 {
		fmt.Fprintf(&b, "Partly checked: %s.\n", strings.Join(rep.Partial, ", "))
	}
	// The caveat survives an empty Unchecked list; the sentence naming the
	// stages does not.
	//
	// "Not checked: ." is what the unconditional version printed once
	// Unchecked went empty, and issue #261 was closed partly on the argument
	// that emptying that list would make this report overstate the run.
	// Nothing asserted on the text, so the argument rested on a renderer
	// nobody had read. What is true either way is the last clause: no stage
	// here makes a cloud call, and the partly-checked stages still have
	// refusals that need one. That is what has to keep printing.
	if len(rep.Unchecked) > 0 {
		fmt.Fprintf(&b, "Not checked: %s. Each of those needs a cloud, and this command makes no cloud calls,\n", strings.Join(rep.Unchecked, ", "))
		b.WriteString("so a clean result above is not a promise that an apply succeeds.\n")
	} else {
		b.WriteString("No stage went entirely unchecked. This command still makes no cloud calls, so a clean\n")
		b.WriteString("result above is not a promise that an apply succeeds.\n")
	}

	if !rep.Schemas {
		b.WriteString("\nNo provider schemas were available, so resource types were judged from the built-in\n")
		b.WriteString("admission table alone. Types the provider's own identity schema would have admitted read\n")
		b.WriteString("as refused above. Run \"choudoufu init\" here for the accurate answer.\n")
	}

	if len(rep.UnresolvedModules) > 0 {
		fmt.Fprintf(&b, "\n%d module call(s) could not be read without installing them; nothing inside them was\n", len(rep.UnresolvedModules))
		b.WriteString("checked. Run \"choudoufu init\" to fetch them:\n")
		for _, mod := range rep.UnresolvedModules {
			fmt.Fprintf(&b, "    %-24s %s\n", mod.Path, mod.Source)
		}
	}

	if len(rep.UnsetVariables) > 0 {
		fmt.Fprintf(&b, "\n%d required input variable(s) had no value: %s\n",
			len(rep.UnsetVariables), strings.Join(rep.UnsetVariables, ", "))
		b.WriteString("Expressions reading them are not statically evaluable. ")
		if rep.VariableDependentFindings > 0 {
			b.WriteString("The refusals this affects are\nmarked above.\n")
		} else {
			b.WriteString("No refusal above reads one, so none\nof them is an artifact of this.\n")
		}
	}

	if rep.Hosted != nil {
		fmt.Fprintf(&b, "\nHosted platform (%s): %d item(s) this configuration still asks of it. These are warnings and do not change the result above.\n", rep.Hosted.Host, len(rep.Hosted.Findings))
		if len(rep.Hosted.Findings) == 0 {
			b.WriteString("Nothing beyond the block itself was found.\n")
		}
		for _, f := range rep.Hosted.Findings {
			where := f.File
			if f.Line > 0 {
				where = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			fmt.Fprintf(&b, "    %s  %s  %s\n", where, f.Kind, f.Address)
			fmt.Fprintf(&b, "      %s\n      Instead: %s\n", f.Message, f.Replacement)
		}
	}

	if len(rep.Warnings) > 0 {
		b.WriteString("\nWarnings, which do not stop a run:\n")
		for _, warning := range rep.Warnings {
			fmt.Fprintf(&b, "    %-60s %d\n", warning.Label, warning.Count)
		}
	}

	v.view.streams.Print(b.String())
}

// liveCheckDocument is what -json actually prints: GitHub issue #790's
// contract, not this package's. The field names and nesting are what a
// caller outside this repository parses, so they are fixed by the issue's
// own Ask ("instances[]: address, type, rung ..."; "references[]: ...
// {from, estate, address}") rather than chosen for symmetry with
// [LiveCheckReport]'s own field names, which the human report already
// fixed for a different reason before #790 existed.
type liveCheckDocument struct {
	Dir    string `json:"dir"`
	Estate string `json:"estate,omitempty"`

	// EstateSource and RecordStore are GitHub issue #2293's contract: where
	// the estate name came from, and where records go.
	EstateSource string          `json:"estate_source,omitempty"`
	RecordStore  *LiveSetupStore `json:"record_store,omitempty"`

	Blocked  bool `json:"blocked"`
	ExitCode int  `json:"exit_code"`

	// Reads is the eligible data-read site count (GitHub issue #2295). The
	// finding is still listed under Refusals by its own ID, but it never
	// makes Blocked true, so a consumer reads the verdict from Blocked and
	// this count beside it. Omitted at zero.
	Reads int `json:"reads,omitempty"`

	// StoreAssumedWritable and RecordOnly are GitHub issue #2296's: the
	// record store the stamp check took as writable, and how many instances
	// that exempted from the unmarked apply refusal. Omitted when it
	// exempted nothing.
	StoreAssumedWritable string `json:"store_assumed_writable,omitempty"`
	RecordOnly           int    `json:"record_only,omitempty"`

	// Schemas is GitHub issue #966's answer to "what was this computed
	// from": [SchemaSourceProvider] when the provider's own schemas backed
	// the rungs below, [SchemaSourceBuiltin] when internal/live/check's
	// rungForType fell back to the built-in admission table because the
	// directory was never initialized.
	//
	// It is a document-level field rather than a third rung value, which
	// the issue also allowed. A rung is a fact about the resource TYPE
	// (rungForType's own doc comment), and "we could not read this type's
	// schema" is a fact about the RUN - it is true of every instance at
	// once, and no instance is ever unknown while another is known. Folding
	// it into the rung would also have widened an enum three shipped
	// readers already switch on (behold, live/READINESS.md's tier
	// names, tools/readiness-gen's TierDeclarationCarried),
	// where adding a top-level key breaks none of them.
	//
	// No omitempty: the un-initialized case is the one #966 was filed
	// about, so it is exactly the case that must not render as an absent
	// key.
	Schemas string `json:"schemas"`

	Instances  []LiveCheckInstance  `json:"instances"`
	References []LiveCheckReference `json:"references"`

	// Refusals lists every refusal that makes Blocked true, plus the
	// eligible data read (see Reads), one entry per rule: the rule id, the reason (the one-line summary the text report
	// heads the refusal with), the count and the sites. A refusal need not
	// name a roster instance, so Instances alone cannot explain a blocked
	// verdict. Never null; empty when nothing is refused.
	Refusals []LiveCheckRefusal `json:"refusals"`

	// Checked, Partial and Unchecked are #790's own "what was not checked
	// (stamping, discovery, projection) ... so a consumer cannot read a
	// clean roster as a promise" - the identical strings [LiveCheckHuman.
	// Report] prints under "Checked:"/"Partly checked:"/"Not checked:",
	// including Partial's own embedded refusal counts ("projection (2 of
	// 27 refusals; the rest need a cloud)"). Reusing them rather than
	// re-deriving a JSON-shaped equivalent is what makes the "Done when"
	// clause - "the text and JSON agree on every count" - true by
	// construction instead of by two authors remembering to agree.
	Checked   []string `json:"checked"`
	Partial   []string `json:"partial,omitempty"`
	Unchecked []string `json:"unchecked,omitempty"`

	// HostedService is GitHub issue #2448's section, a contract read by
	// terragucci's init. Absent when the configuration has no cloud block and
	// no remote backend. Warnings only: nothing in it changes Blocked or
	// ExitCode.
	HostedService *LiveCheckHosted `json:"hosted_service,omitempty"`
}

func liveCheckRefusals(findings []LiveCheckFinding) []LiveCheckRefusal {
	out := make([]LiveCheckRefusal, 0, len(findings))
	for _, f := range findings {
		r := LiveCheckRefusal{
			Rule:      f.Rule,
			Layer:     f.Layer,
			Reason:    f.Title,
			Remedy:    f.Remedy,
			DocsRef:   f.DocsRef,
			Count:     f.SiteCount,
			MoreSites: f.MoreSites,
		}
		for _, tc := range f.Types {
			r.Types = append(r.Types, LiveCheckTypeCount{Type: tc.Label, Count: tc.Count})
		}
		for _, site := range f.Examples {
			r.Sites = append(r.Sites, LiveCheckSiteJSON{Address: site.Address, Location: site.Location})
		}
		out = append(out, r)
	}
	return out
}

// LiveCheckJSON is the machine-readable implementation GitHub issue #790
// adds. See [NewLiveCheckJSON].
type LiveCheckJSON struct {
	view *View
}

var _ LiveCheck = (*LiveCheckJSON)(nil)

// NewLiveCheckJSON returns #790's roster writer: the same [LiveCheckReport]
// [LiveCheckHuman] renders as prose, marshaled instead as the document
// [liveCheckDocument] shapes. No cloud call happens here either - it
// renders exactly the [check.Report] [LiveCheckCommand.liveCheck] already
// computed, the same as the human path.
func NewLiveCheckJSON(view *View) *LiveCheckJSON {
	return &LiveCheckJSON{view: view}
}

// Report marshals rep as one JSON document and prints it, newline-
// terminated. Instances and References are never nil in the printed
// document even when empty - encoding/json renders a nil slice as `null`,
// and a roster reading "null" rather than "[]" would make a caller check
// for a case that is not actually different from zero entries.
func (v *LiveCheckJSON) Report(rep LiveCheckReport) {
	exitCode := 0
	if rep.Blocked {
		exitCode = 1
	}
	doc := liveCheckDocument{
		Dir:        rep.Dir,
		Estate:     rep.Estate,
		Blocked:    rep.Blocked,
		ExitCode:   exitCode,
		Reads:      rep.Reads,
		Schemas:    schemaSource(rep.Schemas),
		Instances:  rep.InstanceRoster,
		References: rep.References,
		Refusals:   liveCheckRefusals(rep.Findings),
		Checked:    rep.Checked,
		Partial:    rep.Partial,
		Unchecked:  rep.Unchecked,

		StoreAssumedWritable: rep.StoreAssumedWritable,
		RecordOnly:           rep.RecordOnly,
		HostedService:        rep.Hosted,
	}
	if rep.Setup != nil {
		doc.EstateSource = rep.Setup.EstateSource
		store := rep.Setup.RecordStore
		doc.RecordStore = &store
	}
	if doc.Instances == nil {
		doc.Instances = []LiveCheckInstance{}
	}
	if doc.References == nil {
		doc.References = []LiveCheckReference{}
	}

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		// Every field above is a plain string, bool, int or slice of the
		// same - nothing this package ever hands MarshalIndent can fail to
		// encode, so this is defensive rather than a real path a test can
		// drive. Printing what json/encoding says beats silently emitting
		// nothing for a command whose whole contract is "prints a document".
		v.view.streams.Print(fmt.Sprintf("{\"error\": %q}\n", err.Error()))
		return
	}
	v.view.streams.Print(string(encoded) + "\n")
}

// varPhrase renders variable names as prose: "var.account_id", or
// "var.a and var.b", or "var.a, var.b and var.c".
func varPhrase(names []string) string {
	switch len(names) {
	case 0:
		return "an input variable"
	case 1:
		return "var." + names[0]
	}
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = "var." + n
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}
