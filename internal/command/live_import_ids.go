// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"strings"

	"github.com/intentius/choudoufu/internal/backend"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/encryption"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/liveimport"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// executeIDs is `live-import -ids` (GitHub issue #2446): the write gate over
// a pairs file, its report, and under -approve the tag writes, made only
// when the bar held in this same run. It exits 0 whenever the pairs file
// parsed and the gate ran, and no write failed; refused pairs and a bar that
// does not hold are in the report, not in the exit code. It exits 2 when the
// gate ran, the bar held and at least one entry's write ended FAILED: the
// report is complete on stdout, and the status tells a script to read it.
func (c *LiveImportCommand) executeIDs(ctx context.Context, args *arguments.LiveImport, diags tfdiags.Diagnostics) int {
	if args.ReadVariable != "" {
		return c.executeReadVariable(ctx, args)
	}
	view := views.NewLiveImport(c.View)
	if args.ImportsOut != "" {
		if d := importsOutWritable(args.ImportsOut); d != nil {
			c.View.Diagnostics(diags.Append(d))
			return 1
		}
		doc, more := c.idsImportsOut(ctx, args)
		diags = diags.Append(more)
		if doc != nil {
			if args.JSON {
				view.IDsJSON(*doc)
			} else {
				view.IDs(*doc)
			}
		}
		c.View.Diagnostics(diags)
		if diags.HasErrors() || doc == nil {
			return 1
		}
		return 0
	}
	_, _, paired, _, closeProviders, ratDiags := c.liveImportRatify(ctx, args)
	diags = diags.Append(ratDiags)
	diags = diags.Append(projection.SSMSecretsDiagnostics(c.store))

	if diags.HasErrors() || paired == nil {
		if closeProviders != nil {
			diags = diags.Append(closeProviders())
		}
		c.View.Diagnostics(diags)
		return 1
	}

	var stamp *liveimport.StampReport
	if args.Approve {
		// Approve writes nothing unless the bar held; the gate it stands
		// behind ran above, in this process, from fresh reads.
		var stampDiags tfdiags.Diagnostics
		stamp, stampDiags = paired.Approve(ctx)
		diags = diags.Append(stampDiags)
		diags = diags.Append(projection.SSMSecretsDiagnostics(c.store))
	}
	diags = diags.Append(closeProviders())

	doc := paired.Document(args.Approve, stamp)
	doc.LiveValues = liveimport.LiveValuesView(append(paired.LiveValues(c.consumers), paired.DerivedValues()...))
	if args.JSON {
		view.IDsJSON(doc)
	} else {
		view.IDs(doc)
	}
	c.View.Diagnostics(diags)
	if diags.HasErrors() {
		return 1
	}
	if stamp.Failed() > 0 {
		return liveImportExitWriteFailed
	}
	return 0
}

// idsImportsOut is the -ids run under -imports-out (GitHub issue #2445):
// the gate over args.IDsPath, then the import blocks written to
// args.ImportsOut and nothing else. The arguments refuse it with -approve.
// It returns the report without printing it; nil when the run stopped
// before the gate's report, with the diagnostics saying why.
func (c *LiveImportCommand) idsImportsOut(ctx context.Context, args *arguments.LiveImport) (*views.LiveImportIDsDocument, tfdiags.Diagnostics) {
	_, _, paired, _, closeProviders, diags := c.liveImportRatify(ctx, args)
	diags = diags.Append(projection.SSMSecretsDiagnostics(c.store))
	if closeProviders != nil {
		diags = diags.Append(closeProviders())
	}
	if diags.HasErrors() || paired == nil {
		return nil, diags
	}
	blocks, _ := paired.ImportBlocks()
	if err := writeFileReplacing(args.ImportsOut, liveimport.RenderImportBlocks(args.IDsPath, blocks)); err != nil {
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot write the import blocks", err.Error()))
	}
	doc := paired.Document(false, nil)
	doc.Imports = paired.ImportsSummary(args.ImportsOut)
	doc.LiveValues = liveimport.LiveValuesView(append(paired.LiveValues(c.consumers), paired.DerivedValues()...))
	return &doc, diags
}

// liveValueConsumers is [liveimport.VariableUses]'s readable uses for the
// root variables that have no value: no default, and none from
// terraform.tfvars, *.auto.tfvars, TF_VAR_<name>, -var or -var-file. It
// keeps the other readers on c.readers.
func (c *LiveImportCommand) liveValueConsumers(config *configs.Config) (map[string][]liveimport.VariableConsumer, error) {
	if config == nil || config.Module == nil {
		return nil, nil
	}
	raw, _ := c.collectVariableValues()
	unset := map[string]bool{}
	for name, v := range config.Module.Variables {
		if _, given := raw[name]; !given && v.Required() {
			unset[name] = true
		}
	}
	uses, err := liveimport.VariableUses(config.Module, unset)
	c.readers = uses.Others
	return uses.Readable, err
}

// readVariablePairs is pf cut down to the pairs of consumers' resources.
func readVariablePairs(pf *liveimport.PairsFile, consumers []liveimport.VariableConsumer) *liveimport.PairsFile {
	out := &liveimport.PairsFile{Path: pf.Path}
	for _, p := range pf.Pairs {
		for _, c := range consumers {
			if p.Addr.Module.IsRoot() && p.Addr.Resource.Resource.Equal(c.Resource) {
				out.Pairs = append(out.Pairs, p)
				break
			}
		}
	}
	return out
}

// liveImportLogVariables are the settings that send provider or core logs
// somewhere. A provider's own debug log can carry the response a read
// returned, so -read-variable refuses to run with any of them set.
var liveImportLogVariables = []string{"TF_LOG", "TF_LOG_CORE", "TF_LOG_PROVIDER", "TF_LOG_PATH"}

// executeReadVariable is -read-variable: read the objects whose argument is
// exactly the variable, and print one document on stdout with the value
// the read gave. The value goes nowhere else. It writes nothing.
func (c *LiveImportCommand) executeReadVariable(ctx context.Context, args *arguments.LiveImport) int {
	c.View.DiagnosticsOnStderr()
	view := views.NewLiveImport(c.View)
	name := args.ReadVariable
	fail := func(address, attribute, msg string, diags tfdiags.Diagnostics) int {
		view.ReadVariableJSON(views.LiveImportReadVariable{Variable: name, Address: address, Attribute: attribute, Error: msg})
		c.View.Diagnostics(diags)
		return 1
	}
	for _, env := range liveImportLogVariables {
		if os.Getenv(env) != "" {
			return fail("", "", fmt.Sprintf("%s is set, and a provider's log can carry what a read returns, so the value is not read; unset it and run again.", env), nil)
		}
	}

	_, _, paired, _, closeProviders, diags := c.liveImportRatify(ctx, args)
	if closeProviders != nil {
		diags = diags.Append(closeProviders())
	}
	if g, ok := paired.DerivedVariable(name); ok {
		// A secret generated value's import id, read back out of the
		// paired object that holds it (liveimport.GeneratedDerivation).
		id := g.ID
		view.ReadVariableJSON(views.LiveImportReadVariable{Variable: name, Address: g.FoundIn.String(), Attribute: g.Attribute, Value: &id})
		c.View.Diagnostics(diags)
		return 0
	}
	if c.consumersErr != nil {
		return fail("", "", fmt.Sprintf("The configuration could not be read for the variable's uses: %s.", c.consumersErr), diags)
	}
	consumers, ok := c.consumers[name]
	if !ok {
		if readers := c.readers[name]; len(readers) > 0 {
			return fail("", "", fmt.Sprintf("Variable %q is not one this can read: it is read by %s, and a value is read back from a resource argument (at the top of the resource or in its nested blocks), a list of the variable alone, or a map entry or list element of one, set to exactly var.%s.", name, strings.Join(readers, ", "), name), diags)
		}
		return fail("", "", fmt.Sprintf("Variable %q is not one this can read: it is not declared, it already has a value, or something other than a resource argument (at the top of the resource or in its nested blocks), a list of the variable alone, or a map entry or list element of one, set to exactly var.%s reads it.", name, name), diags)
	}
	if diags.HasErrors() || paired == nil {
		return fail("", "", "The run stopped before the objects were read; the diagnostics on stderr say why.", diags)
	}
	values := paired.LiveValues(map[string][]liveimport.VariableConsumer{name: consumers})
	if len(values) == 0 {
		return fail("", "", fmt.Sprintf("No pair in %s names %s, so there is nothing to read.", args.IDsPath, liveimport.ConsumerAddresses(consumers)), diags)
	}
	var got *liveimport.LiveValue
	for i := range values {
		v := &values[i]
		switch {
		case !v.Read:
			return fail(v.Address.String(), v.Attribute, "The object its pair names could not be read; the report of the same -ids run without -read-variable says why.", diags)
		case v.Reason != "":
			return fail(v.Address.String(), v.Attribute, v.Reason, diags)
		case !v.Returned():
			return fail(v.Address.String(), v.Attribute, "The provider's read gave this argument no value, so the live object does not show it.", diags)
		case got == nil:
			got = v
		case v.Text() != got.Text():
			return fail(v.Address.String(), v.Attribute, fmt.Sprintf("This object holds a different value from %s.", got.Address), diags)
		}
	}
	text := got.Text()
	view.ReadVariableJSON(views.LiveImportReadVariable{Variable: name, Address: got.Address.String(), Attribute: got.Attribute, Value: &text})
	c.View.Diagnostics(diags)
	return 0
}

// liveImportExitWriteFailed is the exit status of an -approve run that ran
// the gate, held the bar and wrote, but had at least one write end FAILED.
const liveImportExitWriteFailed = 2

// liveImportReadOnlyEstate is the estate a read-only -ids or -pair-out run
// uses when the root declares none (GitHub issue #2445): the name a live
// block would derive from the backend key or the root's path, else
// "cold-start". It labels the report and decides which markers count as this
// run's own; nothing is written under it.
func liveImportReadOnlyEstate(config *configs.Config) string {
	if config != nil && config.Module != nil {
		if name, _ := liveDerivedEstate(config.Module); name != "" && discovery.ValidEstateName(name) {
			return name
		}
	}
	return "cold-start"
}

// liveImportReadOnlyEstateWarning says that a dry run's estate is a label.
func liveImportReadOnlyEstateWarning(estate string) tfdiags.Diagnostic {
	return tfdiags.Sourceless(
		tfdiags.Warning,
		"No estate declared",
		fmt.Sprintf("This root declares no estate, so this read-only run uses %q to label its report. Nothing is written under it. -approve needs an estate declared in estate.chdf.hcl or given with -estate.", estate),
	)
}

// barPlanner is the bar's plan on -ids and -state: the root's
// configuration planned against the state RatifyPairs or RatifyState built
// from the live reads, refreshing nothing, with the variables a plan in this
// directory would read (terraform.tfvars, *.auto.tfvars, TF_VAR_ variables,
// -var and -var-file). It is the stock plan, with no marker writer and no
// discovery: the prior state is exactly the objects -approve would leave in
// place, so a declared instance outside it plans as a create. It writes
// nothing.
func (c *LiveImportCommand) barPlanner(config *configs.Config, coreOpts *tofu.ContextOpts, enc encryption.Encryption) liveimport.PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		var diags tfdiags.Diagnostics
		ctx = encryption.ContextWithEncryption(ctx, enc)

		opts := *coreOpts
		opts.Hooks = nil
		tfCtx, ctxDiags := tofu.NewContext(&opts)
		diags = diags.Append(ctxDiags)
		if ctxDiags.HasErrors() {
			return nil, diags
		}
		defer func() {
			if err := tfCtx.Close(context.WithoutCancel(ctx)); err != nil {
				log.Printf("[WARN] live-import: closing the bar plan's provider plugins: %s", err)
			}
		}()

		planConfig := withoutWrittenImports(config)
		raw, varDiags := c.collectVariableValues()
		diags = diags.Append(varDiags)
		for name := range raw {
			if _, declared := planConfig.Module.Variables[name]; !declared && config.Module.Variables[name] != nil {
				delete(raw, name)
			}
		}
		variables, parseDiags := backend.ParseVariableValues(raw, planConfig.Module.Variables)
		diags = diags.Append(parseDiags)
		if diags.HasErrors() {
			return nil, diags
		}

		plan, planDiags := tfCtx.Plan(ctx, planConfig, state, &tofu.PlanOpts{
			Mode:         plans.NormalMode,
			SkipRefresh:  true,
			SetVariables: variables,
		})
		diags = diags.Append(planDiags)
		return plan, diags
	}
}

// printPairsFrom is -pairs-from: read every named file as CI log text or
// show -json output, and print the pairs of the addresses the configuration
// in the working folder declares as a pairs v1 file on stdout. What it left
// out goes to stderr. It writes nothing else.
func (c *LiveImportCommand) printPairsFrom(ctx context.Context, paths []string) int {
	var diags tfdiags.Diagnostics
	var readings []liveimport.PairsReading
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot read a -pairs-from file", err.Error()))
			continue
		}
		r, err := liveimport.ReadPairsFile(path, data)
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot read pairs from a file", err.Error()))
			continue
		}
		readings = append(readings, r)
	}
	if diags.HasErrors() {
		c.View.Diagnostics(diags)
		return 1
	}
	// Only this folder's addresses are pairs here: a log often covers
	// several folders, or several deployments of this one.
	cfg, cfgDiags := c.loadConfig(ctx, ".")
	diags = diags.Append(cfgDiags)
	if cfgDiags.HasErrors() {
		c.View.Diagnostics(diags)
		return 1
	}
	sel := liveimport.SelectDeclared(ctx, cfg, readings)

	var buf bytes.Buffer
	if err := liveimport.WritePairs(&buf, sel.Pairs); err != nil {
		c.View.Diagnostics(diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot write the pairs", err.Error())))
		return 1
	}
	view := views.NewLiveImport(c.View)
	view.Pairs(buf.String())
	view.PairsSummary(pairsFromSummary(sel))
	c.View.Diagnostics(diags)
	return 0
}

// pairsFromSummary is sel as the view prints it.
func pairsFromSummary(sel liveimport.PairsSelection) views.LiveImportPairsFrom {
	out := views.LiveImportPairsFrom{
		Pairs:               len(sel.Pairs),
		UndeclaredLines:     sel.UndeclaredLines,
		UndeclaredAddresses: sel.UndeclaredAddresses,
		UndeterminedLines:   sel.UndeterminedLines,
		GeneratedLines:      sel.GeneratedLines,
		Undetermined:        []views.LiveImportPairsFromOut{},
		Ambiguous:           []views.LiveImportPairsFromAmbiguous{},
	}
	for _, u := range sel.Undetermined {
		out.Undetermined = append(out.Undetermined, views.LiveImportPairsFromOut{Address: u.Address, Reason: u.Reason})
	}
	for _, a := range sel.Ambiguous {
		out.Ambiguous = append(out.Ambiguous, views.LiveImportPairsFromAmbiguous{Address: a.Address, IDs: a.IDs, From: a.From})
	}
	return out
}

// importsOutWritable refuses an -imports-out path that holds a file this
// command did not write: one that exists and does not start with
// [liveimport.ImportsHeader]. A file it wrote before is replaced, and a new
// path is fine. Checked before anything is read, so a refused run costs
// nothing.
func importsOutWritable(path string) tfdiags.Diagnostic {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return tfdiags.Sourceless(tfdiags.Error, "Cannot check the -imports-out file",
			fmt.Sprintf("%s could not be read to check that this command wrote it: %s. Nothing was written. Choose another name, or move the file.", path, err))
	}
	defer f.Close()
	head := make([]byte, len(liveimport.ImportsHeader))
	n, _ := io.ReadFull(f, head)
	if string(head[:n]) == liveimport.ImportsHeader {
		return nil
	}
	return tfdiags.Sourceless(tfdiags.Error, "The -imports-out file was not written by live-import",
		fmt.Sprintf("%s exists and does not start with %q, so live-import did not write it and will not replace it. Nothing was written. Choose another name, or move the file.", path, liveimport.ImportsHeader))
}

// executeClassifyPlan is -classify-plan: the saved plan's updates,
// classified in this root with its providers configured as a plan would
// configure them, printed as one JSON document on stdout.
func (c *LiveImportCommand) executeClassifyPlan(ctx context.Context, args *arguments.LiveImport, diags tfdiags.Diagnostics) int {
	c.View.DiagnosticsOnStderr()
	// "-" reads the plan from stdin, so a plan holding secrets is never
	// put in a file.
	var raw []byte
	var err error
	if args.ClassifyPlan == "-" {
		raw, err = io.ReadAll(os.Stdin)
	} else {
		raw, err = os.ReadFile(args.ClassifyPlan)
	}
	if err != nil {
		c.View.Diagnostics(diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot read the plan", err.Error())))
		return 1
	}
	config, cfgDiags := c.loadConfig(ctx, ".")
	diags = diags.Append(cfgDiags)
	if cfgDiags.HasErrors() {
		c.View.Diagnostics(diags)
		return 1
	}
	coreOpts, err := c.contextOpts(ctx)
	if err != nil {
		c.View.Diagnostics(diags.Append(err))
		return 1
	}
	// A provider block configured from another estate's published outputs
	// reads them from the record store the live block names, as a plan of
	// this root does; the unread-argument proof reads each object through
	// that provider.
	estate := args.Estate
	if estate == "" {
		estate, _, _ = liveEstateFor(ctx, "", config)
	}
	c.pairOpenEstateOutputs(ctx, config, estate)
	provs := newProjectionProviders(config, coreOpts.Plugins)
	liveImportProviderDataReads(ctx, config, provs, nil, nil)
	plan, err := liveimport.ClassifyPlan(ctx, liveimport.ClassifyRequest{
		Config:    config,
		PlanJSON:  raw,
		Schemas:   provs.resourceSchemas(ctx),
		Providers: provs,
	})
	diags = diags.Append(provs.close(ctx))
	if err != nil {
		c.View.Diagnostics(diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot classify the plan", err.Error())))
		return 1
	}
	views.NewLiveImport(c.View).ClassifyJSON(views.LiveImportClassifyDocument{Format: views.LiveImportClassifyFormat, PlanFile: args.ClassifyPlan, Plan: plan})
	c.View.Diagnostics(diags)
	if diags.HasErrors() {
		return 1
	}
	return 0
}
