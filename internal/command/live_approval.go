// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/intentius/choudoufu/internal/addrs"
	terraformProvider "github.com/intentius/choudoufu/internal/builtin/providers/tf"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configload"
	"github.com/intentius/choudoufu/internal/configs/symlib"
	"github.com/intentius/choudoufu/internal/encryption"
	"github.com/intentius/choudoufu/internal/live/approval"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plans/planfile"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// GitHub issue #878, ruled 2026-09-05: stock-form "plan -out=<file>" and
// "apply <planfile>" are admitted under live resource markers, with apply
// re-planning live and refusing when its fresh plan differs from the file's.
//
// The pipeline shape this serves is the one CI has always run - plan on the
// pull request, a human approves, apply exactly what was approved - and the
// property it adds is that "what was approved" and "what ran" are the same
// thing or the run refuses. Same instances, same actions, same live objects,
// and - since the maintainer ruling on PR #889 - the same planned values;
// internal/live/approval's package doc says exactly what the value
// comparison covers and what it deliberately leaves out. What it does NOT add is a saved plan that apply
// trusts: the file is never prior state, never consulted for ownership, and
// never a substitute for the live read. HANDOFF.md's foundation holds
// unchanged - live wins, and a record is not permission.

// ExitApprovalRefused is the exit status "apply <planfile>" uses when the
// approved plan and this run's fresh plan of the live system disagree.
//
// It is deliberately neither of the two codes a pipeline already reads on
// this path. 1 is every ordinary failure, and routing a failed provider call
// back to a human reviewer would be wrong. 2 is "-detailed-exitcode"'s "there
// are changes", which the plan half of the very same pipeline returns. 3 is
// the lowest code with no meaning on the plan/apply pair, so a pipeline can
// read 0 as applied, 3 as "send it back to review", and anything else as
// broken. ("choudoufu fmt -check" also uses 3, in a different command's
// namespace; nothing routes an apply's exit code through fmt's meanings.)
const ExitApprovalRefused = 3

// The two refusals this file can raise. Both are hard: there is no
// warn-and-proceed mode, because an approval artifact that warns and applies
// anyway is the artifact lying about what it gates.
const (
	summaryApprovalMismatch    = "The approved plan no longer matches the live system"
	summaryApprovalWrongEstate = "The approved plan belongs to a different estate"
)

// approvedPlan is what an apply keeps from a saved plan file under live
// markers: the change set that was approved, and nothing else. The file's
// prior state, its config snapshot and its backend record are read to answer
// questions about the file and then dropped - the run builds all three for
// itself, from the live system and the working directory.
type approvedPlan struct {
	// Path is the file, for the refusal to name.
	Path string

	// Estate is the estate the live block in the file's config snapshot
	// names, or "" when the snapshot carries no live block at all.
	Estate string

	// Plan is the plan the file carries, with its own prior-state snapshot
	// attached, kept ONLY so the change set can be rendered later.
	//
	// It is not rendered here because rendering the planned values needs the
	// provider schemas, and at the moment this file is read no provider has
	// been launched. Deferring it to the guard also makes the comparison
	// apples-to-apples by construction: both plans are decoded through the
	// same schema set, so a difference can never be an artifact of two
	// different decodings. Nothing else in this struct is ever handed to the
	// operation - see readApprovedPlan.
	Plan *plans.Plan

	// EstateOutputsFromPlan is GitHub issue #2051's record: the other
	// estates whose outputs the plan read from their plans, output name to
	// the canonical JSON value read. Nil when it read none that way.
	EstateOutputsFromPlan map[string]map[string]string

	// Rerun is the tool command that plans again, for a joint plan (GitHub
	// issue #2213), whose own file lives in a temporary directory nobody
	// should be told to plan into.
	Rerun string
}

// readApprovedPlan opens a saved plan file for its approval content only.
//
// It never returns a *planfile.WrappedPlanFile to the caller, and the caller
// never hands one to the operation: a live-markers apply given a plan file
// runs the ordinary live pipeline, with op.PlanFile nil, so that discovery,
// projection and stamping all happen exactly as they do for a bare "apply".
func (c *ApplyCommand) readApprovedPlan(ctx context.Context, path string, live *configs.Live, enc encryption.Encryption) (*approvedPlan, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	wrapped, loadDiags := c.LoadPlanFile(path, enc)
	diags = diags.Append(loadDiags)
	if loadDiags.HasErrors() {
		return nil, diags
	}
	reader, ok := wrapped.Local()
	if !ok {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"A saved cloud plan cannot be an approval artifact",
			fmt.Sprintf("%q is a saved cloud plan, which records a run on a remote backend. A live-markers estate has no remote run to attach to. Produce the artifact with \"choudoufu plan -out\" in this directory.", path),
		))
		return nil, diags
	}

	plan, err := reader.ReadPlan()
	if err != nil {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid plan file",
			fmt.Sprintf("Failed to read the plan from %q: %s.", path, err),
		))
		return nil, diags
	}
	priorFile, err := reader.ReadStateFile()
	if err != nil {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid plan file",
			fmt.Sprintf("Failed to read the prior state snapshot from %q: %s.", path, err),
		))
		return nil, diags
	}
	if priorFile != nil {
		// ChangeSet reads the prior state only to name the live object each
		// change was computed against. This run does not adopt it, and
		// nothing downstream ever sees it.
		plan.PriorState = priorFile.State
	}

	estate, estateDiags := c.planFileEstate(ctx, path, reader)
	diags = diags.Append(estateDiags)
	if estateDiags.HasErrors() {
		return nil, diags
	}

	// A plan made with -estate on a root that declares no estate records
	// the name in its own entry, since its configuration snapshot names
	// none. That name is the one the plan was made under.
	if plan.LiveEstate != "" {
		estate = plan.LiveEstate
	}

	declared := ""
	if live != nil {
		declared = live.Estate
	}
	if estate != declared {
		detail := approvalWrongEstateDetail(path, estate, declared)
		if estate == "" && live != nil && live.EstateFromRun {
			detail = approvalUnnamedPlanDetail(path, declared)
		}
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			summaryApprovalWrongEstate,
			detail,
		))
		return nil, diags
	}

	fromPlan, fromDiags := readEstateOutputsFromPlan(path, reader)
	diags = diags.Append(fromDiags)
	if fromDiags.HasErrors() {
		return nil, diags
	}

	return &approvedPlan{Path: path, Estate: estate, Plan: plan, EstateOutputsFromPlan: fromPlan}, diags
}

// planFileEstate reads the estate named by the live block in the plan file's
// own configuration snapshot.
//
// The snapshot is the only thing in the file that says which estate the
// approval was about. Reading it is what makes "this file was made for
// another estate" a named refusal instead of a change set that happens to
// disagree everywhere, which is the same difference as a lock file's
// "created somewhere else" check.
func (c *ApplyCommand) planFileEstate(ctx context.Context, path string, reader *planfile.Reader) (string, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	snap, err := reader.ReadConfigSnapshot()
	if err != nil {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid plan file",
			fmt.Sprintf("Failed to read the configuration snapshot from %q: %s.", path, err),
		))
		return "", diags
	}
	root, ok := snap.Modules[""]
	if !ok {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid plan file",
			fmt.Sprintf("%q carries no root module in its configuration snapshot, so nothing in it says which estate it was approved for.", path),
		))
		return "", diags
	}

	call, callDiags := c.rootModuleCall(ctx, ".")
	diags = diags.Append(callDiags)
	if callDiags.HasErrors() {
		return "", diags
	}

	// SelectiveLoadBackend is the same narrow load liveSettings uses
	// for the working directory: enough of the file to see the live block,
	// and none of the resource bodies.
	// Static evaluation is a separate step since OpenTofu v1.13.0
	// (f831fa1aa4); finalizing here keeps this load reporting exactly what
	// the single call that did both used to (#1778).
	mod, hclDiags := configload.NewLoaderFromSnapshot(snap).LoadConfigDirSelective(root.Dir, configs.SelectiveLoadBackend)
	if mod != nil && !hclDiags.HasErrors() {
		hclDiags = append(hclDiags, mod.Finalize(symlib.EmptyTable, call)...)
	}
	if hclDiags.HasErrors() {
		diags = diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"Invalid plan file",
			fmt.Sprintf("The configuration snapshot in %q could not be read: %s.", path, hclDiags.Error()),
		))
		return "", diags
	}
	if mod == nil || mod.Live == nil {
		return "", diags
	}
	return mod.Live.Estate, diags
}

// approvalGuard is the plan guard a live-markers "apply <planfile>" installs.
//
// It runs at the one moment both plans exist: the fresh plan has been built
// from the live system and rendered in full, and nothing has been applied.
// So an operator refused here has already read the diff the refusal is
// about, and a pipeline capturing the output has the fresh plan to attach to
// the review it is sending the change back to.
//
// refused is set when the guard refuses, so the command can exit with
// [ExitApprovalRefused] rather than the 1 an ordinary failed operation
// returns. A pointer rather than a returned value because the guard is
// called from inside the backend operation, several frames down.
func approvalGuard(approved *approvedPlan, refused *bool) func(*plans.Plan, *tofu.Schemas) tfdiags.Diagnostics {
	return func(plan *plans.Plan, schemas *tofu.Schemas) tfdiags.Diagnostics {
		var diags tfdiags.Diagnostics
		if approved == nil || plan == nil {
			return diags
		}
		// One schema resolver for both plans. The approved plan's values
		// were encoded against the provider the plan ran with; decoding them
		// through THIS run's schema is what makes the two renderings
		// comparable, and a type this run has no schema for falls back to
		// comparing address, action and identity rather than to guessing.
		var schemaFor approval.SchemaFor
		if schemas != nil {
			schemaFor = func(provider addrs.Provider, mode addrs.ResourceMode, typeName string) *providers.Schema {
				schema, _ := schemas.ResourceTypeConfig(provider, mode, typeName)
				return schema
			}
		}
		diff := approval.Compare(
			approval.ChangeSet(approved.Plan, schemaFor),
			approval.ChangeSet(plan, schemaFor),
		)
		if diff.Empty() {
			return diags
		}
		*refused = true
		return diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			summaryApprovalMismatch,
			approvalMismatchDetail(approved.Path, approved.Rerun, diff),
		))
	}
}

// approvalMismatchDetail is the paragraph the mismatch refusal carries.
//
// A standalone function for [unmigrateRefusalDetail]'s reason: the wording is
// the product here, so it has to be testable without a plan, a backend or a
// provider.
func approvalMismatchDetail(path, rerun string, diff approval.Difference) string {
	var b strings.Builder
	fmt.Fprintf(&b,
		"This apply read the live system and planned against what it found, the way every live-markers run does. The result is not the plan %q describes, so the approval that file carries does not cover what this apply would do, and it is refused before anything changes.\n\n",
		path)
	if len(diff.Extra) > 0 {
		b.WriteString("This apply would do, and the approved plan does not include:\n")
		b.WriteString(approvalRowList(diff.Extra))
		b.WriteString("\n")
	}
	if len(diff.Missing) > 0 {
		b.WriteString("The approved plan includes, and this apply would not do:\n")
		b.WriteString(approvalRowList(diff.Missing))
		b.WriteString("\n")
	}
	if len(diff.Drifted) > 0 {
		b.WriteString("Both plans make this change to this live object, and disagree about the values it writes:\n")
		b.WriteString(approvalDriftList(diff.Drifted))
		b.WriteString("\n")
	}
	b.WriteString(
		"Three things produce this. The live system moved between the plan and the apply. Another apply landed in between, so what that file approved has already happened. Or the configuration changed since the file was written.\n\n")
	if rerun != "" {
		fmt.Fprintf(&b,
			"The plan above is what the live system asks for now. Plan again with the command that made the reviewed plan, review that plan, and apply it:\n  %s\n\nExit status %d says exactly this: send it back to review. Nothing was applied.",
			rerun, ExitApprovalRefused)
		return b.String()
	}
	fmt.Fprintf(&b,
		"The plan above is what the live system asks for now. Review it, and apply the artifact it produced:\n  choudoufu plan -out=%s\n  choudoufu apply %s\n\nExit status %d says exactly this: send it back to review. Nothing was applied.",
		path, path, ExitApprovalRefused)
	return b.String()
}

// approvalRowList renders rows, capped, for the same reason
// [affectedList] caps: the plan printed above already showed every one of
// them in full, and a refusal that reprints a hundred rows buries its own
// last paragraph.
func approvalRowList(rows []approval.Row) string {
	const limit = 10
	shown := rows
	if len(shown) > limit {
		shown = shown[:limit]
	}
	var b strings.Builder
	for _, r := range shown {
		fmt.Fprintf(&b, "  %s\n", r.String())
	}
	if len(rows) > len(shown) {
		fmt.Fprintf(&b, "  ... and %d more\n", len(rows)-len(shown))
	}
	return b.String()
}

// approvalDriftList renders the changes whose planned values moved, with the
// attributes that moved under each. Attribute NAMES only: a value that is
// sensitive must not be printed, and a value that is not sensitive was
// already printed in full in the plan above.
func approvalDriftList(drifted []approval.ValueDrift) string {
	const rowLimit = 10
	const attrLimit = 6
	shown := drifted
	if len(shown) > rowLimit {
		shown = shown[:rowLimit]
	}
	var b strings.Builder
	for _, d := range shown {
		fmt.Fprintf(&b, "  %s\n", d.Row.String())
		attrs := d.Attrs
		if len(attrs) > attrLimit {
			fmt.Fprintf(&b, "      %s, and %d more\n", strings.Join(attrs[:attrLimit], ", "), len(attrs)-attrLimit)
			continue
		}
		fmt.Fprintf(&b, "      %s\n", strings.Join(attrs, ", "))
	}
	if len(drifted) > len(shown) {
		fmt.Fprintf(&b, "  ... and %d more\n", len(drifted)-len(shown))
	}
	return b.String()
}

// approvalWrongEstateDetail is the paragraph the wrong-estate refusal
// carries. fileEstate and declared are empty when that side has no live
// block at all, which is a different mistake and says so.
func approvalWrongEstateDetail(path, fileEstate, declared string) string {
	name := func(s string) string {
		if s == "" {
			return "no live block, so it is a state-backed configuration"
		}
		return fmt.Sprintf("estate %q", s)
	}
	return fmt.Sprintf(
		"%q was produced from a configuration with %s. This directory's configuration has %s.\n\n"+
			"An estate is the unit of ownership here, so an approval for one estate says nothing about another: the markers, the records and the live objects are all different. Produce the artifact from this directory:\n  choudoufu plan -out=%s\n\nNothing was applied.",
		path, name(fileEstate), name(declared), path)
}

// approvalUnnamedPlanDetail is the wrong-estate paragraph for a plan file
// made without -estate, applied with -estate naming an estate: the plan was
// made under whatever name the configuration derived, which is not a name
// this run can check against.
func approvalUnnamedPlanDetail(path, runEstate string) string {
	return fmt.Sprintf(
		"%q was made without -estate, so it carries no estate name of its own, and this run names estate %q with -estate. An approval for one estate says nothing about another. Produce the artifact under the same name:\n  choudoufu plan -estate=%s -out=%s\n\nNothing was applied.",
		path, runEstate, runEstate, path)
}

// applyRunEstate settles the estate name an apply hands the configuration
// loader, and where it came from, for the messages. With no saved plan it is
// -estate. A saved plan made with -estate records its name, and the apply
// runs under that name: with no flag the file's is used, the same flag is
// accepted, and another is refused as a plan for another estate. A plan file
// that will not read leaves the name to -estate; readApprovedPlan, or the
// stock path, reports the file in its own words.
func (c *ApplyCommand) applyRunEstate(args *arguments.Apply, enc encryption.Encryption) (string, string, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	if args.PlanPath == "" {
		return args.Estate, "-estate", diags
	}
	fileEstate := ""
	if wrapped, loadDiags := c.LoadPlanFile(args.PlanPath, enc); !loadDiags.HasErrors() && wrapped != nil {
		if reader, ok := wrapped.Local(); ok {
			fileEstate, _ = reader.ReadLiveEstate()
		}
	}
	switch {
	case fileEstate == "" || fileEstate == args.Estate:
		return args.Estate, "-estate", diags
	case args.Estate == "":
		return fileEstate, fmt.Sprintf("The saved plan %q", args.PlanPath), diags
	default:
		return "", "", diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			summaryApprovalWrongEstate,
			fmt.Sprintf("%q was made under estate %q, named with -estate, and this run names estate %q. An approval for one estate says nothing about another: the markers, the records and the live objects are all different. Apply it with no -estate, or with -estate=%s.\n\nNothing was applied.", args.PlanPath, fileEstate, args.Estate, fileEstate),
		))
	}
}

// diagsHaveSummary reports whether any diagnostic carries the given summary.
//
// The exit status is part of the contract a pipeline reads, so it is decided
// from the refusal that was actually raised rather than from a second
// boolean somebody has to remember to set beside it.
func diagsHaveSummary(diags tfdiags.Diagnostics, summary string) bool {
	for _, d := range diags {
		if d.Description().Summary == summary {
			return true
		}
	}
	return false
}

// summaryApprovalEstateOutputs is GitHub issue #2051's refusal: the saved
// plan read another estate's outputs from that estate's plan, and what the
// other estate has recorded since is not what its plan said.
const summaryApprovalEstateOutputs = "Another estate's applied outputs differ from the planned ones this plan was made on"

// readEstateOutputsFromPlan decodes a saved plan's #2051 record, or nil
// when it has none.
func readEstateOutputsFromPlan(path string, reader *planfile.Reader) (map[string]map[string]string, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	raw, err := reader.ReadEstateOutputsFromPlan()
	if err == nil && raw != nil {
		var rec estateOutputsFromPlanRecord
		if err = json.Unmarshal(raw, &rec); err == nil {
			return rec.Estates, diags
		}
	}
	if err != nil {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Invalid plan file",
			fmt.Sprintf("Failed to read which estates' outputs %q read from their plans: %s.", path, err)))
	}
	return nil, diags
}

// estateOutputsFromPlanGuard is the plan guard half for GitHub issue
// #2051. The approved plan was made on other estates' PLANNED outputs, so
// it covers this apply only once those estates have applied and recorded
// exactly those values. This reads each from the record store now, the way
// terraform_estate_outputs does on this run, and refuses on any difference.
func estateOutputsFromPlanGuard(ctx context.Context, approved *approvedPlan, reader terraformProvider.EstateOutputReader, refused *bool) func(*plans.Plan, *tofu.Schemas) tfdiags.Diagnostics {
	return func(*plans.Plan, *tofu.Schemas) tfdiags.Diagnostics {
		diags, mismatch := compareEstateOutputsFromPlan(ctx, approved.Path, approved.EstateOutputsFromPlan, reader)
		if mismatch {
			*refused = true
		}
		return diags
	}
}

// compareEstateOutputsFromPlan is the comparison behind
// [estateOutputsFromPlanGuard], separate so it can be tested without a run.
// mismatch is true when a refusal was raised; a store that could not be
// read is an ordinary error.
func compareEstateOutputsFromPlan(ctx context.Context, path string, planned map[string]map[string]string, reader terraformProvider.EstateOutputReader) (tfdiags.Diagnostics, bool) {
	var diags tfdiags.Diagnostics
	var rows []string
	estates := make([]string, 0, len(planned))
	for e := range planned {
		estates = append(estates, e)
	}
	sort.Strings(estates)
	for _, estate := range estates {
		names := make([]string, 0, len(planned[estate]))
		for n := range planned[estate] {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			want := planned[estate][name]
			got := "(not recorded)"
			values, readDiags := reader.ReadEstateOutputs(ctx, estate, []string{name})
			if readDiags.HasErrors() {
				if !diagsHaveSummary(readDiags, projection.SummaryEstateOutputNotRecorded) {
					diags = diags.Append(readDiags)
					continue
				}
			} else if v, ok := values[name]; ok {
				text, err := projection.CanonicalOutputJSON(v)
				if err != nil {
					text = "(unrenderable: " + err.Error() + ")"
				}
				got = text
			}
			if got != want {
				rows = append(rows, fmt.Sprintf("  estate %q, output %q: planned %s, applied %s\n", estate, name, want, got))
			}
		}
	}
	if len(rows) == 0 {
		return diags, false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%q was planned on other estates' planned outputs (-estate-outputs-from), so it covers this apply only once those estates have applied and recorded the same values. The record store says otherwise:\n", path)
	for _, r := range rows {
		b.WriteString(r)
	}
	fmt.Fprintf(&b, "\nApply the upstream estate's approved plan first, or plan this estate again on what it has recorded:\n  choudoufu plan -out=%s\n\nExit status %d says exactly this: send it back to review. Nothing was applied.", path, ExitApprovalRefused)
	return diags.Append(tfdiags.Sourceless(tfdiags.Error, summaryApprovalEstateOutputs, b.String())), true
}
