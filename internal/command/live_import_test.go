// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/liveimport"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/terminal"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/zclconf/go-cty/cty"
)

// The live-import tests drive the whole command - argument parsing, the
// state read, ratification and (with -approve) the stamp write - through a
// mock AWS provider standing in for a cloud, over the committed fixture
// testdata/live-import-basic/import.tfstate.

func TestLiveImport_reportsWithoutWriting(t *testing.T) {
	cloud := importNewCloud()
	cloud.put("aws_s3_bucket", "tofu-import-unit-data",
		map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
		map[string]string{})

	c, done := newLiveImportCommand(t, cloud)
	code := c.Run([]string{"-no-color", "-state=import.tfstate", "-estate=live-unit"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}

	report := output.Stdout()
	for _, want := range []string{
		"Ratifying",
		"import.tfstate",
		"live-unit",
		"VERIFIED",
		"aws_s3_bucket.data",
		"No tag has been written",
		"Rerun with -approve",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not mention %q:\n%s", want, report)
		}
	}

	if len(cloud.applied) != 0 {
		t.Errorf("a run without -approve applied to %v; it must write nothing", cloud.applied)
	}
	if got := cloud.tagsOf("aws_s3_bucket", "tofu-import-unit-data")["tofu-estate"]; got != "" {
		t.Errorf("tofu-estate was written without -approve: %q", got)
	}
}

func TestLiveImport_approveStampsAndReportsSuccess(t *testing.T) {
	cloud := importNewCloud()
	cloud.put("aws_s3_bucket", "tofu-import-unit-data",
		map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
		map[string]string{})

	c, done := newLiveImportCommand(t, cloud)
	code := c.Run([]string{"-no-color", "-state=import.tfstate", "-estate=live-unit", "-approve"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}

	report := output.Stdout()
	for _, want := range []string{
		"STAMPED",
		"aws_s3_bucket.data",
		"cloud write",
		"was not touched",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not mention %q:\n%s", want, report)
		}
	}

	tags := cloud.tagsOf("aws_s3_bucket", "tofu-import-unit-data")
	if tags["tofu-estate"] != "live-unit" {
		t.Errorf("tofu-estate = %q, want live-unit", tags["tofu-estate"])
	}
	if tags["tofu-address"] != "aws_s3_bucket.data" {
		t.Errorf("tofu-address = %q, want aws_s3_bucket.data", tags["tofu-address"])
	}
	if len(cloud.applied) != 1 {
		t.Errorf("applied = %v, want exactly one write", cloud.applied)
	}
}

func TestLiveImport_requiresStateAndEstate(t *testing.T) {
	cloud := importNewCloud()

	c, done := newLiveImportCommand(t, cloud)
	code := c.Run([]string{"-no-color"})
	output := done(t)
	if code == 0 {
		t.Fatalf("exit code 0 with neither -state nor -estate given\nstdout:\n%s", output.Stdout())
	}
	stderr := output.Stderr()
	if !strings.Contains(stderr, "No state file named") {
		t.Errorf("missing -state was not reported:\n%s", stderr)
	}
	if !strings.Contains(stderr, "No estate named") {
		t.Errorf("missing -estate was not reported:\n%s", stderr)
	}
}

func TestLiveImport_secondRunWithApproveIsIdempotent(t *testing.T) {
	cloud := importNewCloud()
	cloud.put("aws_s3_bucket", "tofu-import-unit-data",
		map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
		map[string]string{})

	c1, done1 := newLiveImportCommand(t, cloud)
	if code := c1.Run([]string{"-no-color", "-state=import.tfstate", "-estate=live-unit", "-approve"}); code != 0 {
		t.Fatalf("first run exit code %d\n%s", code, done1(t).Stdout())
	}
	done1(t)
	if len(cloud.applied) != 1 {
		t.Fatalf("first run applied %v, want exactly one write", cloud.applied)
	}

	c2, done2 := newLiveImportCommand(t, cloud)
	code2 := c2.Run([]string{"-no-color", "-state=import.tfstate", "-estate=live-unit", "-approve"})
	output2 := done2(t)
	if code2 != 0 {
		t.Fatalf("second run exit code %d\n%s", code2, output2.Stdout())
	}
	if len(cloud.applied) != 1 {
		t.Errorf("second run applied again: %v", cloud.applied)
	}
	if !strings.Contains(output2.Stdout(), "ALREADY_STAMPED") {
		t.Errorf("the second run does not report ALREADY_STAMPED:\n%s", output2.Stdout())
	}
}

// The plan bar on -state: with every declared block in the state the bar
// holds, and -json prints the run as one document.
func TestLiveImport_stateJSONDocument(t *testing.T) {
	cloud := importNewCloud()
	cloud.put("aws_s3_bucket", "tofu-import-unit-data",
		map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
		map[string]string{})

	c, done := newLiveImportCommand(t, cloud)
	code := c.Run([]string{"-no-color", "-state=import.tfstate", "-estate=live-unit", "-json"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}
	var doc views.LiveImportStateDocument
	if err := json.Unmarshal([]byte(output.Stdout()), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %s\n%s", err, output.Stdout())
	}
	if doc.Format != views.LiveImportStateFormat || doc.Estate != "live-unit" || doc.StatePath != "import.tfstate" {
		t.Errorf("header = %q %q %q", doc.Format, doc.Estate, doc.StatePath)
	}
	if !doc.Plan.Ran || !doc.BarHolds || doc.Wrote || doc.Approve {
		t.Errorf("plan ran %v (%s), bar %v (%s), wrote %v, approve %v; want a plan, the bar holding, nothing written", doc.Plan.Ran, doc.Plan.Error, doc.BarHolds, doc.BarReason, doc.Wrote, doc.Approve)
	}
	if len(doc.Entries) != 1 || doc.Entries[0].Address != "aws_s3_bucket.data" || doc.Entries[0].Status != "VERIFIED" || !doc.Entries[0].InPlan {
		t.Errorf("entries = %+v", doc.Entries)
	}
	if doc.Counts.Instances != 1 || doc.Counts.Eligible != 1 {
		t.Errorf("counts = %+v", doc.Counts)
	}
	if len(cloud.applied) != 0 {
		t.Errorf("a run without -approve wrote %v", cloud.applied)
	}
}

// A declared block the state holds no instance of plans as a create, so
// -approve writes nothing: the report says why, carries no stamp count
// line, and the exit status is 0, as on -ids.
func TestLiveImport_stateApproveWithAnUnbuiltBlockWritesNothing(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		t.Run(fmt.Sprintf("json=%v", asJSON), func(t *testing.T) {
			cloud := importNewCloud()
			cloud.put("aws_s3_bucket", "tofu-import-unit-data",
				map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
				map[string]string{})

			c, done := newLiveImportCommand(t, cloud)
			extra := "\nresource \"aws_s3_bucket\" \"extra\" {\n  bucket = \"tofu-import-unit-extra\"\n}\n"
			f, err := os.OpenFile("main.tf", os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString(extra); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}

			args := []string{"-no-color", "-state=import.tfstate", "-estate=live-unit", "-approve"}
			if asJSON {
				args = append(args, "-json")
			}
			code := c.Run(args)
			output := done(t)
			if code != 0 {
				t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
			}
			if len(cloud.applied) != 0 {
				t.Errorf("-approve wrote %v with a create in the plan", cloud.applied)
			}
			stdout := output.Stdout()
			if asJSON {
				var doc views.LiveImportStateDocument
				if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
					t.Fatalf("stdout is not one JSON document: %s\n%s", err, stdout)
				}
				if doc.BarHolds || doc.Wrote || doc.Stamped != nil || doc.Plan.Create != 1 || doc.Plan.Creates[0] != "aws_s3_bucket.extra" {
					t.Errorf("bar %v wrote %v stamped %+v plan %+v", doc.BarHolds, doc.Wrote, doc.Stamped, doc.Plan)
				}
				if !strings.Contains(doc.BarReason, "not built yet") {
					t.Errorf("bar reason %q does not give the course for an unbuilt resource", doc.BarReason)
				}
				return
			}
			for _, want := range []string{"create: aws_s3_bucket.extra", "Nothing was written: ", "comment its block out"} {
				if !strings.Contains(stdout, want) {
					t.Errorf("the report does not contain %q:\n%s", want, stdout)
				}
			}
			for _, gone := range []string{"newly stamped", "failed, ", "Rerun with -approve"} {
				if strings.Contains(stdout, gone) {
					t.Errorf("the report contains %q with nothing written:\n%s", gone, stdout)
				}
			}
		})
	}
}

// A write that ends FAILED exits 2 with the report complete on stdout; the
// same run with no failure exits 0 (TestLiveImport_approveStampsAndReportsSuccess).
func TestLiveImport_approveExitsTwoWhenAWriteFailed(t *testing.T) {
	for _, mode := range []string{"state", "ids"} {
		t.Run(mode, func(t *testing.T) {
			cloud := importNewCloud()
			cloud.put("aws_s3_bucket", "tofu-import-unit-data",
				map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
				map[string]string{})
			cloud.failApply = true
			c, done := newLiveImportCommand(t, cloud)
			args := []string{"-no-color", "-estate=live-unit", "-approve", "-json"}
			if mode == "state" {
				args = append(args, "-state=import.tfstate")
			} else {
				pairs := "{\"pairs\":\"v1\"}\n{\"address\":\"aws_s3_bucket.data\",\"id\":\"tofu-import-unit-data\",\"from\":\"hand\"}\n"
				if err := os.WriteFile("pairs.jsonl", []byte(pairs), 0o600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "-ids=pairs.jsonl")
			}
			code := c.Run(args)
			output := done(t)
			if code != 2 {
				t.Fatalf("exit code %d, want 2\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
			}
			var doc struct {
				BarHolds bool `json:"bar_holds"`
				Wrote    bool `json:"wrote"`
			}
			if err := json.Unmarshal([]byte(output.Stdout()), &doc); err != nil {
				t.Fatalf("stdout is not one JSON document: %s\n%s", err, output.Stdout())
			}
			if !doc.BarHolds || !doc.Wrote || !strings.Contains(output.Stdout(), "FAILED") {
				t.Errorf("report incomplete: bar %v wrote %v\n%s", doc.BarHolds, doc.Wrote, output.Stdout())
			}
		})
	}
}

func newLiveImportCommand(t *testing.T, cloud *importCloud) (*LiveImportCommand, func(*testing.T) *terminal.TestOutput) {
	t.Helper()

	td := t.TempDir()
	testCopyDir(t, testFixturePath("live-import-basic"), td)
	t.Chdir(td)

	view, done := testView(t)
	c := &LiveImportCommand{
		Meta: Meta{
			WorkingDir: workdir.NewDir("."),
			View:       view,
			testingOverrides: &testingOverrides{
				Providers: map[addrs.Provider]providers.Factory{
					addrs.NewDefaultProvider("aws"): providers.FactoryFixed(cloud.provider()),
				},
			},
		},
	}
	return c, done
}

// ---------------------------------------------------------------------------
// A mock AWS provider with a mutable cloud behind it
// ---------------------------------------------------------------------------

// importCloud is a map of live objects keyed by type and id, served through
// a provider that speaks the calls live-import makes: schema, read, and the
// plan/apply pair that performs the tag write.
type importCloud struct {
	attrs map[string]map[string]string
	tags  map[string]map[string]string

	applied []string

	// failApply makes every tag write fail in the provider.
	failApply bool
}

func importNewCloud() *importCloud {
	return &importCloud{
		attrs: make(map[string]map[string]string),
		tags:  make(map[string]map[string]string),
	}
}

func (c *importCloud) put(typeName, id string, attrs, tags map[string]string) {
	c.attrs[typeName+"/"+id] = attrs
	c.tags[typeName+"/"+id] = tags
}

func (c *importCloud) tagsOf(typeName, id string) map[string]string {
	return c.tags[typeName+"/"+id]
}

func importCloudSchemas() map[string]providers.Schema {
	return map[string]providers.Schema{
		"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":     {Type: cty.String, Computed: true},
			"bucket": {Type: cty.String, Required: true},
			"tags":   {Type: cty.Map(cty.String), Optional: true},
		}}},
	}
}

func (c *importCloud) provider() providers.Interface {
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider: providers.Schema{Block: &configschema.Block{
				Attributes: map[string]*configschema.Attribute{
					"region": {Type: cty.String, Optional: true},
				},
			}},
			ResourceTypes: importCloudSchemas(),
		},
	}
	p.ConfigureProviderCalled = true

	toObject := func(typeName, id string) cty.Value {
		attrs := c.attrs[typeName+"/"+id]
		tags := c.tags[typeName+"/"+id]
		tagVals := make(map[string]cty.Value, len(tags))
		for k, v := range tags {
			tagVals[k] = cty.StringVal(v)
		}
		tagsVal := cty.MapValEmpty(cty.String)
		if len(tagVals) > 0 {
			tagsVal = cty.MapVal(tagVals)
		}
		return cty.ObjectVal(map[string]cty.Value{
			"id":     cty.StringVal(id),
			"bucket": cty.StringVal(attrs["bucket"]),
			"tags":   tagsVal,
		})
	}

	// -ids imports each pair's id before it reads it: an object carrying
	// only that id, which the read then fills in.
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State: cty.ObjectVal(map[string]cty.Value{
				"id":     cty.StringVal(r.Target.ID),
				"bucket": cty.NullVal(cty.String),
				"tags":   cty.NullVal(cty.Map(cty.String)),
			}),
		}}}
	}

	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		id := r.PriorState.GetAttr("id").AsString()
		key := r.TypeName + "/" + id
		if _, ok := c.attrs[key]; !ok {
			return providers.ReadResourceResponse{NewState: cty.NullVal(r.PriorState.Type())}
		}
		return providers.ReadResourceResponse{NewState: toObject(r.TypeName, id)}
	}

	p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
	}

	p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		if c.failApply {
			return providers.ApplyResourceChangeResponse{
				NewState:    r.PriorState,
				Diagnostics: tfdiags.Diagnostics{}.Append(fmt.Errorf("simulated write failure")),
			}
		}
		id := r.PlannedState.GetAttr("id").AsString()
		key := r.TypeName + "/" + id
		tags := map[string]string{}
		tagsVal := r.PlannedState.GetAttr("tags")
		if !tagsVal.IsNull() {
			for it := tagsVal.ElementIterator(); it.Next(); {
				k, v := it.Element()
				tags[k.AsString()] = v.AsString()
			}
		}
		c.tags[key] = tags
		c.applied = append(c.applied, key)
		return providers.ApplyResourceChangeResponse{NewState: r.PlannedState}
	}

	return p
}

// TestEveryStampOutcomeIsRenderedWithAHeadline holds the pair of lists behind
// live-import -approve's report against liveimport's own Outcome constants.
//
// One list decides which outcome groups render and in what order; the other
// carries each group's one-line explanation. An outcome missing from the
// first renders NOWHERE - the resource vanishes from the report rather than
// printing oddly, so an operator is never told it was touched - and one
// missing from the second prints as a bare code with nothing after the dash.
//
// Neither list can see [liveimport.Outcome]: internal/command/views takes
// outcomes as plain strings on purpose, so nothing over there can notice a
// new constant. Nor can live/summary_line_guard_test.go, where the rest of
// this seam's guards live - liveimport reaches internal/live/discovery, which
// imports package live, so importing it from there is a cycle. This package
// is the one place both are in scope AND `just ci`'s fast tier runs
// (./internal/command/, the package itself).
//
// The constants are referenced rather than spelled, so renaming one breaks
// the build here instead of quietly weakening the check.
func TestEveryStampOutcomeIsRenderedWithAHeadline(t *testing.T) {
	all := []liveimport.Outcome{
		liveimport.OutcomeStamped,
		liveimport.OutcomeAlreadyStamped,
		liveimport.OutcomeRecorded,
		liveimport.OutcomeSensitivityRecorded,
		liveimport.OutcomeAlreadyRecorded,
		liveimport.OutcomeSkipped,
		liveimport.OutcomeFailed,
	}

	rep := &liveimport.StampReport{Estate: "guard-estate"}
	for i, outcome := range all {
		rep.Outcomes = append(rep.Outcomes, liveimport.StampOutcome{
			Addr: addrs.Resource{Mode: addrs.ManagedResourceMode, Type: "aws_vpc", Name: fmt.Sprintf("guard%d", i)}.
				Instance(addrs.NoKey).Absolute(addrs.RootModuleInstance),
			TypeName: "aws_vpc",
			Outcome:  outcome,
			Detail:   "guard fixture",
		})
	}

	streams, done := terminal.StreamsForTesting(t)
	views.NewLiveImport(views.NewView(streams)).Stamped(liveImportStampReport(rep))
	out := done(t).Stdout()

	for i, outcome := range all {
		if !strings.Contains(out, fmt.Sprintf("aws_vpc.guard%d", i)) {
			t.Errorf("a resource whose outcome is %s does not appear in the -approve report at all. The view "+
				"renders only the outcomes its order list names, so this one is dropped silently.\n%s", outcome, out)
			continue
		}
		// The group heading is "<OUTCOME> (n) - <headline>:". An outcome with
		// no headline still prints a heading, with nothing after the dash.
		head := fmt.Sprintf("%s (1) - ", outcome)
		idx := strings.Index(out, head)
		if idx < 0 {
			t.Errorf("%s renders no group heading of its own:\n%s", outcome, out)
			continue
		}
		rest := out[idx+len(head):]
		if end := strings.IndexByte(rest, '\n'); end >= 0 {
			rest = rest[:end]
		}
		if strings.TrimSuffix(strings.TrimSpace(rest), ":") == "" {
			t.Errorf("%s's group heading carries no explanation, so it prints as a bare code", outcome)
		}
	}
}

// TestLiveImportParallelismDefaultMatchesTheStampDefault pins the one thing
// GitHub issue #583's flag had to duplicate.
//
// internal/command/arguments cannot import internal/live/liveimport: the
// import runs arguments -> liveimport -> internal/live/discovery -> the root
// live package, whose own test files import arguments back, and the build
// refuses the cycle. So the flag's default is a literal in that package and
// [liveimport.DefaultParallelism] is the real one, and the two can drift
// silently - a run would then stamp at a bound nobody documented.
//
// This test is the only place in the tree that can see both, which is why it
// lives here rather than beside either of them.
func TestLiveImportParallelismDefaultMatchesTheStampDefault(t *testing.T) {
	args, diags := arguments.ParseLiveImport([]string{"-state=x.tfstate", "-estate=e"})
	if diags.HasErrors() {
		t.Fatalf("ParseLiveImport: %s", diags.Err())
	}
	if args.Parallelism != liveimport.DefaultParallelism {
		t.Errorf("live-import's -parallelism default is %d, but liveimport.DefaultParallelism is %d. They must be the same number: arguments cannot import liveimport (an import cycle through internal/live/discovery and the root live package), so the flag restates it and this test is what keeps them equal.",
			args.Parallelism, liveimport.DefaultParallelism)
	}

	// And the refusal stock makes, made here too: a non-positive bound is an
	// error, never silently read as "no limit".
	for _, bad := range []string{"-parallelism=0", "-parallelism=-1"} {
		_, badDiags := arguments.ParseLiveImport([]string{"-state=x.tfstate", "-estate=e", bad})
		if !badDiags.HasErrors() {
			t.Errorf("%s was accepted; want the same refusal stock's own -parallelism makes", bad)
		}
	}
}
