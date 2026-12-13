// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"fmt"

	"github.com/intentius/choudoufu/internal/tfdiags"
)

// defaultLiveImportParallelism is [liveimport.DefaultParallelism], restated
// here rather than imported: this package cannot import internal/live/
// liveimport at all, because liveimport reaches internal/live/discovery,
// which reaches the root live package, whose own tests import this one - a
// cycle the build refuses. The two are pinned equal by
// TestLiveImportParallelismDefaultMatchesTheStampDefault in internal/command,
// which can see both.
const defaultLiveImportParallelism = 10

// LiveImport represents the command-line arguments for the live-import
// command.
type LiveImport struct {
	// StatePath is the tfstate file to read, once, read-only. There is no
	// terraform.tfstate default, because reading a stray file by accident is
	// exactly what this command's whole design refuses to do. Empty with no
	// AdoptPath means the state the configuration's backend block names
	// (GitHub issue #2293).
	StatePath string

	// AdoptPath is the `adopt: v1` adoption file -adopt names (GitHub issue
	// #2287), read in place of a state file. Exactly one of StatePath and
	// AdoptPath is set.
	AdoptPath string

	// IDsPath is the `pairs v1` file -ids names (GitHub issue #2446): one
	// root adopted from (address, id) pairs behind the write gate, in place
	// of a state or an adoption file.
	IDsPath string

	// JSON prints the report as one JSON document: a -state run's (or one
	// from the backend's state), a -ids run's or a -pair-out run's. Refused
	// with -adopt.
	JSON bool

	// PairsFrom is the files -pairs-from names: CI log text or show -json
	// output, read for `pairs v1` lines printed to stdout for review. A run
	// with it reads those files and nothing else.
	PairsFrom []string

	// IndexStore is the filesystem index store directory the adoption
	// file's index version is read from: <dir>/index/<scopeKey>/<version>.
	// Required with AdoptPath and with PairOut.
	IndexStore string

	// IndexScope is the listing -pair-out reads, as
	// <substrate>/<scope id>[/<scope digest>]: a listing of a cluster or a
	// subscription, whose scope the root's credentials cannot be asked for
	// the way an AWS account is. Empty means the AWS account the root's
	// credentials resolve to, as before. Only with PairOut.
	IndexScope string

	// PairOut is the pairs file -pair-out writes (GitHub issue #2445): the
	// root's declared instances paired with the newest listing in
	// IndexStore of the account the root's credentials resolve to. The
	// report is written beside it as <PairOut>.report.json.
	PairOut string

	// ImportsOut is the file -imports-out writes (GitHub issue #2445): one
	// stock import block per pair of IDsPath the dry run checked, for a
	// person who finishes with their own plan and apply. Only with IDsPath,
	// or with PairOut, whose file it then reads in the same run; never with
	// Approve: the run writes no tag or record.
	ImportsOut string

	// ReadVariable is -read-variable: with IDsPath, read the paired objects
	// whose argument is exactly this root variable, and print the value the
	// read gives as one JSON document on stdout. Nothing is written.
	ReadVariable string

	// ClassifyPlan is -classify-plan: a saved plan's show -json output,
	// whose changes are classified as an -ids run classifies its own plan
	// and printed as one JSON document. Nothing is written.
	ClassifyPlan string

	// Estate names the estate this run would stamp. Empty means the name a
	// live run of this configuration resolves (GitHub issue #2293); a
	// configuration with no live block resolves none, and the command
	// refuses.
	Estate string

	// Approve turns the run from a read-only ratification into one that also
	// stamps: without it, the report prints and nothing is written; with it,
	// every VERIFIED or DRIFTED resource from that same report is stamped.
	Approve bool

	// Parallelism is how many resources -approve may stamp at once, spelled
	// and defaulted exactly as stock's apply spells and defaults it, because
	// it is the same budget over the same kind of work: one provider
	// plan+apply round trip per instance. It has no effect without -approve,
	// since a ratification only reads.
	//
	// GitHub issue #583. Stamping was sequential, and #566 measured it as the
	// dominant cost of migrating a terralith: 33.1s for 26 resources, 127.6s
	// for 89.
	Parallelism int

	// ProgressJSON writes one JSON line to stderr per resource as -approve's
	// marker write for it returns, refusals and skips included - GitHub
	// issue #2063. It has no effect without -approve, since a ratification
	// writes nothing. Stdout is unchanged by it.
	ProgressJSON bool

	// Vars is -var and -var-file: root variable values on top of
	// terraform.tfvars, *.auto.tfvars and TF_VAR_ variables, read the way a
	// plan in this directory reads them. The declared-address check expands
	// count and for_each with them, and -ids plans with them.
	Vars *Vars
}

// BindLiveImport registers live-import's options on cli.
func BindLiveImport(cli *CommandLine) *LiveImport {
	li := &LiveImport{}
	BindView(cli, viewFlagNone)

	// -input is accepted and ignored: this command never prompts, and
	// scripts pass it to every OpenTofu command out of habit.
	var input bool

	cli.StringVar(&li.StatePath, "state", "", "The tfstate file to read. Defaults to the state the backend block names.").SetDisplay("=path")
	cli.StringVar(&li.AdoptPath, "adopt", "", "An adoption file (adopt: v1) to adopt indexed objects from, in place of -state.").SetDisplay("=path")
	cli.StringVar(&li.IDsPath, "ids", "", "A pairs file (pairs v1) of addresses and the ids their objects import by, to adopt one root from.").SetDisplay("=path")
	cli.BoolVar(&li.JSON, "json", false, "Print the report as one JSON document. Not with -adopt.")
	cli.StringArrayVar(&li.PairsFrom, "pairs-from", nil, "Print pairs v1 lines read from CI log text, show -json output or an old state file, and do nothing else. Repeatable.").SetDisplay("=path")
	cli.StringVar(&li.IndexStore, "index-store", "", "With -adopt or -pair-out, the index store directory: the one holding index/.").SetDisplay("=dir")
	cli.StringVar(&li.IndexScope, "index-scope", "", "With -pair-out, the listing to pair with, as <substrate>/<scope id>[/<scope digest>] (kubernetes/<cluster>); without it, the AWS account the root's credentials resolve to.").SetDisplay("=scope")
	cli.StringVar(&li.PairOut, "pair-out", "", "Pair the root's declared instances with the newest listing in -index-store of the root's account, and write the pairs file here.").SetDisplay("=path")
	cli.StringVar(&li.ImportsOut, "imports-out", "", "With -ids or -pair-out, write a stock import block for each pair the dry run checked to this file, and no tag or record.").SetDisplay("=path")
	cli.StringVar(&li.ClassifyPlan, "classify-plan", "", "Classify the updates of a saved plan, given as its show -json output (- reads it from stdin), and print them as one JSON document. Writes nothing.").SetDisplay("=path")
	cli.StringVar(&li.ReadVariable, "read-variable", "", "With -ids, print the value the live object holds for a root variable that has none, as one JSON document. Writes nothing.").SetDisplay("=name")
	cli.StringVar(&li.Estate, "estate", "", "The estate this run verifies against and, with -approve, stamps. Defaults to the estate the live block resolves.").SetDisplay("=name")
	cli.BoolVar(&li.Approve, "approve", false, "Stamp every VERIFIED or DRIFTED resource from the ratification report.")
	cli.BoolVar(&input, "input", true, "Accepted and ignored: this command never prompts.").SetDisplay("=false")
	cli.IntVar(&li.Parallelism, "parallelism", defaultLiveImportParallelism, "Limit the number of resources stamped at once.").SetDisplay("=n")
	cli.BoolVar(&li.ProgressJSON, "progress-json", false, "With -approve, write one JSON line to stderr per resource as its marker write returns.")
	li.Vars = BindVars(cli)

	var rest []string
	cli.VariadicArg(&rest, "ARGS")

	cli.PreHook(func() tfdiags.Diagnostics {
		var diags tfdiags.Diagnostics
		if len(rest) != 0 {
			return diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Unexpected arguments",
				fmt.Sprintf("live-import takes no positional arguments; got %d. Name the state file with -state and the estate with -estate.", len(rest)),
			))
		}

		sources := 0
		for _, set := range []bool{li.StatePath != "", li.AdoptPath != "", li.IDsPath != "", len(li.PairsFrom) > 0, li.PairOut != ""} {
			if set {
				sources++
			}
		}
		switch {
		case li.ClassifyPlan != "" && (sources > 0 || li.Approve || li.ImportsOut != "" || li.ReadVariable != ""):
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-classify-plan runs alone",
				"-classify-plan classifies a saved plan and writes nothing; it takes no -state, -adopt, -ids, -pair-out, -pairs-from, -imports-out, -read-variable or -approve.",
			))
		case li.ReadVariable != "" && (li.IDsPath == "" || sources > 1):
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-read-variable without -ids",
				"-read-variable reads the objects a pairs file names; name the file with -ids, and no -state, -adopt, -pair-out or -pairs-from.",
			))
		case li.ReadVariable != "" && (li.Approve || li.ImportsOut != ""):
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-read-variable runs alone",
				"-read-variable prints one variable's value and writes nothing; it takes no -approve or -imports-out.",
			))
		case len(li.PairsFrom) > 0 && (sources > 1 || li.Approve || li.JSON):
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-pairs-from runs alone",
				"-pairs-from prints pairs v1 lines for review and does nothing else; it takes no -state, -adopt, -ids, -approve or -json.",
			))
		case li.PairOut != "" && sources > 1:
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"More than one source named",
				"-pair-out pairs the root with a listing and writes a pairs file; it takes no -state, -adopt or -ids. Check the file it writes with -ids in a second run.",
			))
		case li.PairOut != "" && li.Approve:
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-pair-out writes no marker",
				"-pair-out writes a pairs file and nothing else. Check it with \"live-import -ids=FILE\", then add -approve to that run.",
			))
		case li.PairOut != "" && li.IndexStore == "":
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"No index store named",
				"-pair-out pairs with a listing in a filesystem index store; pass -index-store=<dir> naming the store's root, the directory that holds index/ (behold index writes ~/.local/share/behold/index, so the store is ~/.local/share/behold).",
			))
		case li.IndexScope != "" && li.PairOut == "":
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-index-scope without -pair-out",
				"-index-scope names the listing -pair-out pairs with, and has no meaning without -pair-out.",
			))
		case li.ImportsOut != "" && li.IDsPath == "" && li.PairOut == "":
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-imports-out without -ids",
				"-imports-out writes import blocks for the pairs of a pairs file; name the file with -ids, or write it in the same run with -pair-out.",
			))
		case li.ImportsOut != "" && li.Approve:
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-imports-out with -approve",
				"-imports-out ends the run with import blocks for your own plan and apply, and writes no tag or record; -approve writes tags and records instead. Run one or the other.",
			))
		case li.IDsPath != "" && sources > 1:
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"More than one source named",
				"live-import adopts from a pairs file (-ids), a tfstate file (-state) or an adoption file (-adopt), one per run.",
			))
		case li.JSON && li.AdoptPath != "":
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-json with -adopt",
				"-json prints the report of a -state, -ids or -pair-out run; the -adopt report is text only.",
			))
		case li.StatePath != "" && li.AdoptPath != "":
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Both -state and -adopt named",
				"live-import migrates from a tfstate file (-state) or adopts from an adoption file (-adopt), not both in one run.",
			))
		// Neither -state nor -adopt: the state is read from the backend
		// block (GitHub issue #2293), and the command refuses there when
		// the configuration has none.
		case li.AdoptPath != "" && li.IndexStore == "":
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"No index store named",
				"An adoption file names an index version by scope key and version; pass -index-store=<dir> naming the store that holds it (the directory whose index/ subdirectory behold index writes).",
			))
		case li.AdoptPath == "" && li.PairOut == "" && li.IndexStore != "":
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"-index-store without -adopt",
				"-index-store says where an adoption file's index version, or the listing -pair-out pairs with, lives, and has no meaning without -adopt or -pair-out.",
			))
		}
		// No -estate: the command resolves it from the configuration the
		// way a live run does (GitHub issue #2293), and refuses there when
		// nothing resolves.

		// The same refusal stock's own -parallelism makes, in the same words:
		// internal/tofu/context.go rejects a non-positive value rather than
		// reading it as "no limit", and a migration that silently stamped an
		// estate with no bound at all would be exactly the wrong reading.
		if li.Parallelism < 1 {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Invalid parallelism value",
				fmt.Sprintf("The parallelism must be a positive value. Not %d.", li.Parallelism),
			))
		}
		return diags
	})
	return li
}

// ParseLiveImport processes CLI arguments through [BindLiveImport],
// returning a LiveImport value and errors. If errors are encountered, a
// LiveImport value is still returned representing the best effort
// interpretation of the arguments.
func ParseLiveImport(args []string) (*LiveImport, tfdiags.Diagnostics) {
	cli := new(CommandLine)
	li := BindLiveImport(cli)
	closer, diags := cli.parseWithHooks("live-import", args)
	closer()
	return li, diags
}
