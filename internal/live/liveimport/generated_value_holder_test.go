// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/strict"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/states"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// A generated value held in a map entry of a paired object: a password a
// Kubernetes Secret keeps under data["signing_key"]. The read-back finds it
// at that path, and a pairs line can name its id by value_from, so the
// value is resolved in memory on every run and written to no file.

const holderSecret = "Kq4Wm8Zt2Rx7"

const holderConfig = `
resource "random_password" "webhook_signing" {
  length  = 12
  special = false
}

resource "kubernetes_secret_v1" "webhook_signing" {
  metadata {
    name      = "qfl-webhook-signing"
    namespace = "qfl-orders"
  }

  data = {
    signing_key = random_password.webhook_signing.result
  }
}
`

// holderWrappedConfig holds the password behind a function: the engine
// does not invert one, so no holder is claimed.
const holderWrappedConfig = `
resource "random_password" "webhook_signing" {
  length  = 12
  special = false
}

resource "kubernetes_secret_v1" "webhook_signing" {
  metadata {
    name      = "qfl-webhook-signing"
    namespace = "qfl-orders"
  }

  data = {
    signing_key = base64encode(random_password.webhook_signing.result)
  }
}
`

const holderSecretPair = `{"address":"kubernetes_secret_v1.webhook_signing","id":"qfl-orders/qfl-webhook-signing","from":"hand"}`

func holderSchemas() map[string]providers.Schema {
	s := idsSchemas()
	s["kubernetes_secret_v1"] = providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":   {Type: cty.String, Optional: true, Computed: true},
			"data": {Type: cty.Map(cty.String), Optional: true, Sensitive: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"metadata": {Nesting: configschema.NestingList, MinItems: 1, MaxItems: 1, Block: configschema.Block{
				Attributes: map[string]*configschema.Attribute{
					"name":        {Type: cty.String, Optional: true, Computed: true},
					"namespace":   {Type: cty.String, Optional: true},
					"labels":      {Type: cty.Map(cty.String), Optional: true},
					"annotations": {Type: cty.Map(cty.String), Optional: true},
					"uid":         {Type: cty.String, Computed: true},
				},
			}},
		},
	}}
	s["aws_lambda_function"] = providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":            {Type: cty.String, Computed: true},
			"function_name": {Type: cty.String, Required: true},
			"tags":          {Type: cty.Map(cty.String), Optional: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"environment": {Nesting: configschema.NestingList, MaxItems: 1, Block: configschema.Block{
				Attributes: map[string]*configschema.Attribute{
					"variables": {Type: cty.Map(cty.String), Optional: true},
				},
			}},
		},
	}}
	return s
}

// holderLambdaConfig holds the password in a map entry inside a nested
// block, on a type whose markers are tags: the -approve runs below write
// them with no cluster client.
const holderLambdaConfig = `
resource "random_password" "webhook_signing" {
  length  = 12
  special = false
}

resource "aws_lambda_function" "webhook" {
  function_name = "qfl-webhook"

  environment {
    variables = {
      SIGNING_KEY = random_password.webhook_signing.result
    }
  }
}
`

const holderLambdaPair = `{"address":"aws_lambda_function.webhook","id":"qfl-webhook","from":"hand"}`

// holderCloud is the fake behind every provider: random and kubernetes.
// namedOnly makes the Secret's read return a data entry only when the
// prior state names its key, the way a provider that filters a map by
// its prior behaves.
type holderCloud struct {
	objects   map[string]cty.Value
	applied   []string
	namedOnly bool
	// priors is every data map a Secret read was given.
	priors []cty.Value
}

func newHolderCloud(password string) *holderCloud {
	c := &holderCloud{objects: map[string]cty.Value{}}
	c.objects["kubernetes_secret_v1/qfl-orders/qfl-webhook-signing"] = cty.ObjectVal(map[string]cty.Value{
		"id":   cty.StringVal("qfl-orders/qfl-webhook-signing"),
		"data": cty.MapVal(map[string]cty.Value{"signing_key": cty.StringVal(password)}),
		"metadata": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"name": cty.StringVal("qfl-webhook-signing"), "namespace": cty.StringVal("qfl-orders"),
			"labels": cty.NullVal(cty.Map(cty.String)), "annotations": cty.NullVal(cty.Map(cty.String)),
			"uid": cty.StringVal("00000000-0000-0000-0000-000000000000"),
		})}),
	})
	c.objects["aws_lambda_function/qfl-webhook"] = cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("qfl-webhook"), "function_name": cty.StringVal("qfl-webhook"),
		"tags": cty.MapValEmpty(cty.String),
		"environment": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"variables": cty.MapVal(map[string]cty.Value{"SIGNING_KEY": cty.StringVal(password)}),
		})}),
	})
	c.objects["random_password/"+password] = cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("none"), "result": cty.StringVal(password),
		"length": cty.NumberIntVal(int64(len(password))), "special": cty.True,
	})
	return c
}

func (c *holderCloud) nullOf(typeName string) cty.Value {
	return cty.NullVal(holderSchemas()[typeName].Block.ImpliedType())
}

func (c *holderCloud) provider() *tofu.MockProvider {
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider:      providers.Schema{Block: &configschema.Block{}},
			ResourceTypes: holderSchemas(),
		},
	}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		key := r.TypeName + "/" + r.Target.ID
		obj, ok := c.objects[key]
		if !ok {
			return providers.ImportResourceStateResponse{Diagnostics: tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, "not found", "no such object"))}
		}
		// The import leaves the key in Private, as the read finds it.
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName, State: obj, Private: []byte(key),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		obj, ok := c.objects[string(r.Private)]
		if !ok {
			return providers.ReadResourceResponse{NewState: c.nullOf(r.TypeName)}
		}
		if r.TypeName == "kubernetes_secret_v1" {
			prior, _ := r.PriorState.UnmarkDeep()
			c.priors = append(c.priors, prior.GetAttr("data"))
			if c.namedOnly {
				named := map[string]cty.Value{}
				if pd := prior.GetAttr("data"); !pd.IsNull() {
					for k := range pd.AsValueMap() {
						if v, ok := obj.GetAttr("data").AsValueMap()[k]; ok {
							named[k] = v
						}
					}
				}
				attrs := obj.AsValueMap()
				attrs["data"] = cty.NullVal(cty.Map(cty.String))
				if len(named) > 0 {
					attrs["data"] = cty.MapVal(named)
				}
				obj = cty.ObjectVal(attrs)
			}
		}
		return providers.ReadResourceResponse{NewState: obj, Private: r.Private}
	}
	p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
	}
	p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		c.applied = append(c.applied, r.TypeName)
		return providers.ApplyResourceChangeResponse{NewState: r.PlannedState, Private: r.PlannedPrivate}
	}
	return p
}

func holderPlanner(cfg *configs.Config) PlanFunc {
	return func(ctx context.Context, state *states.State) (*plans.Plan, tfdiags.Diagnostics) {
		factory := func() (providers.Interface, error) {
			p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
				Provider:      providers.Schema{Block: &configschema.Block{}},
				ResourceTypes: holderSchemas(),
			}}
			p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
				return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
			}
			return p, nil
		}
		core, diags := tofu.NewContext(&tofu.ContextOpts{Plugins: plugins.NewLibrary(map[addrs.Provider]providers.Factory{
			addrs.NewDefaultProvider("aws"):        factory,
			addrs.NewDefaultProvider("random"):     factory,
			addrs.NewDefaultProvider("kubernetes"): factory,
		}, nil)})
		if diags.HasErrors() {
			return nil, diags
		}
		return core.Plan(ctx, cfg, state, &tofu.PlanOpts{Mode: plans.NormalMode, SkipRefresh: true, SetVariables: tofu.InputValues{}})
	}
}

// holderRun is one -ids run: the root's directory (the working directory,
// where the pairs file sits), the record store's, and the ratification.
type holderRun struct {
	dir, storeDir string
	rat           *PairsRatification
	diags         tfdiags.Diagnostics
}

func ratifyHolder(t *testing.T, cloud *holderCloud, config string, storeDir string, lines ...string) holderRun {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": config})
	dir := cfg.Module.SourceDir
	pairs := `{"pairs":"v1"}` + "\n" + strings.Join(lines, "\n") + "\n"
	path := filepath.Join(dir, "pairs.jsonl")
	if err := os.WriteFile(path, []byte(pairs), 0o600); err != nil {
		t.Fatal(err)
	}
	pf, err := OpenPairs(path)
	if err != nil {
		t.Fatalf("OpenPairs: %s", err)
	}
	req := Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}, Secrets: strict.DefaultSecrets}
	if storeDir != "" {
		raw, err := staterecord.NewLocalStore(storeDir)
		if err != nil {
			t.Fatal(err)
		}
		req.RecordStore = projection.NewRecordEnvelopeStore(raw, idsRecordPrefix())
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{Request: req, Pairs: pf, Plan: holderPlanner(cfg)})
	return holderRun{dir: dir, storeDir: storeDir, rat: rat, diags: diags}
}

func noLogVariables(t *testing.T) {
	t.Helper()
	for _, env := range liveLogVariables {
		t.Setenv(env, "")
	}
}

func TestHolder_mapEntryIsFoundAndReadBack(t *testing.T) {
	noLogVariables(t)
	for _, namedOnly := range []bool{false, true} {
		name := "returns the map"
		if namedOnly {
			name = "returns an entry only when the prior names it"
		}
		t.Run(name, func(t *testing.T) {
			cloud := newHolderCloud(holderSecret)
			cloud.namedOnly = namedOnly
			run := ratifyHolder(t, cloud, holderConfig, "", holderSecretPair)
			if run.diags.HasErrors() {
				t.Fatalf("RatifyPairs: %s", run.diags.Err())
			}
			g, ok := derivedFor(run.rat, "random_password.webhook_signing")
			if !ok || g.Error != "" || g.ID != holderSecret || !g.Secret {
				t.Fatalf("random_password = %+v", g)
			}
			if g.FoundIn.String() != "kubernetes_secret_v1.webhook_signing" || g.Attribute != `data["signing_key"]` {
				t.Errorf("found in %s at %s", g.FoundIn, g.Attribute)
			}
			view := RecoveredView(run.rat.Derived)
			if len(view) != 1 || view[0].FoundIn == nil || view[0].FoundIn.Attribute != `data["signing_key"]` || view[0].ImportID != "" {
				t.Errorf("recovered view = %+v", view)
			}
			values := run.rat.DerivedValues()
			if len(values) != 1 || values[0].Attribute != `data["signing_key"]` {
				t.Fatalf("derived values = %+v", values)
			}
			if namedOnly {
				seeded := false
				for _, prior := range cloud.priors {
					if !prior.IsNull() && prior.Type().IsMapType() && prior.HasIndex(cty.StringVal("signing_key")).True() {
						seeded = true
					}
				}
				if !seeded {
					t.Errorf("no read named signing_key in its prior: %#v", cloud.priors)
				}
			}
		})
	}
}

// The read that leaves the entry out every time: no holder is claimed.
func TestHolder_entryTheReadNeverGivesIsNotClaimed(t *testing.T) {
	noLogVariables(t)
	cloud := newHolderCloud(holderSecret)
	key := "kubernetes_secret_v1/qfl-orders/qfl-webhook-signing"
	attrs := cloud.objects[key].AsValueMap()
	attrs["data"] = cty.MapVal(map[string]cty.Value{"other": cty.StringVal("x")})
	cloud.objects[key] = cty.ObjectVal(attrs)
	run := ratifyHolder(t, cloud, holderConfig, "", holderSecretPair)
	if run.diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", run.diags.Err())
	}
	g, _ := derivedFor(run.rat, "random_password.webhook_signing")
	if g.Error == "" || g.Attribute != "" || g.ID != "" {
		t.Errorf("random_password = %+v; want no holder claimed", g)
	}
}

func TestHolder_behindAFunctionIsNotClaimed(t *testing.T) {
	noLogVariables(t)
	run := ratifyHolder(t, newHolderCloud(holderSecret), holderWrappedConfig, "", holderSecretPair)
	if run.diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", run.diags.Err())
	}
	g, ok := derivedFor(run.rat, "random_password.webhook_signing")
	if !ok || g.Error == "" || g.Attribute != "" || g.ID != "" {
		t.Errorf("random_password = %+v; want listed with an error and no found_in", g)
	}
}

// approveHolder runs the gate and -approve, as the dry run and the approve
// run each do, and returns every output the runs made: the reports, the
// import blocks and the log.
func approveHolder(t *testing.T, cloud *holderCloud, lines ...string) (holderRun, string) {
	t.Helper()
	var logged bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(prev)

	storeDir := t.TempDir()
	var outputs []string
	report := func(run holderRun, approve bool, stamp *StampReport) {
		doc := run.rat.Document(approve, stamp)
		doc.LiveValues = LiveValuesView(run.rat.DerivedValues())
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		blocks, _ := run.rat.ImportBlocks()
		outputs = append(outputs, string(raw), string(RenderImportBlocks("pairs.jsonl", blocks)))
		for _, d := range run.diags {
			outputs = append(outputs, d.Description().Summary, d.Description().Detail)
		}
	}

	dry := ratifyHolder(t, cloud, holderLambdaConfig, storeDir, lines...)
	if dry.diags.HasErrors() {
		t.Fatalf("dry run: %s", dry.diags.Err())
	}
	report(dry, false, nil)
	if !dry.rat.BarHolds {
		t.Fatalf("the bar does not hold: %s\n%+v", dry.rat.BarReason, dry.rat.Results)
	}

	run := ratifyHolder(t, cloud, holderLambdaConfig, storeDir, lines...)
	if run.diags.HasErrors() {
		t.Fatalf("approve run: %s", run.diags.Err())
	}
	rep := approvePairs(t, run.rat)
	if rep == nil {
		t.Fatal("Approve wrote nothing with the bar holding")
	}
	if got := outcomeFor(rep, "random_password.webhook_signing"); got != OutcomeRecorded {
		t.Errorf("random_password: outcome %s, want RECORDED", got)
	}
	report(run, true, rep)
	outputs = append(outputs, logged.String())
	return run, strings.Join(outputs, "\n")
}

// filesHolding is every file under dir whose bytes hold s.
func filesHolding(t *testing.T, dir, s string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(s)) {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// checkNoSecretOutside holds a value_from run to the rule: the value is in
// no output and no file under the working directory (the root, with its
// pairs file); the record store is the one place that keeps it, as it
// keeps every generated value's object (live/SECRETS.md).
func checkNoSecretOutside(t *testing.T, run holderRun, outputs string) {
	t.Helper()
	if strings.Contains(outputs, holderSecret) {
		t.Errorf("an output holds the value:\n%s", outputs)
	}
	if got := filesHolding(t, run.dir, holderSecret); len(got) != 0 {
		t.Errorf("files under the working directory hold the value: %v", got)
	}
	if got := filesHolding(t, run.storeDir, holderSecret); len(got) != 1 {
		t.Errorf("the record store holds the value in %v, want the one record of random_password.webhook_signing", got)
	}
}

func TestValueFrom_holderRecoversAtIDsAndApprove(t *testing.T) {
	noLogVariables(t)
	cloud := newHolderCloud(holderSecret)
	run, outputs := approveHolder(t, cloud, holderLambdaPair,
		`{"address":"random_password.webhook_signing","value_from":"holder","from":"hand"}`)
	r := resultFor(t, run.rat, "random_password.webhook_signing")
	if r.Pair.ID != holderSecret || r.Pair.ValueFrom != PairValueFromHolder || r.Variable == "" {
		t.Errorf("result = %+v", r.Pair)
	}
	if !strings.Contains(outputs, `"id":"var.import_random_password_webhook_signing"`) {
		t.Errorf("the report does not name the variable that carries the id:\n%s", outputs)
	}
	checkNoSecretOutside(t, run, outputs)
}

func TestValueFrom_envRecoversAtIDsAndApprove(t *testing.T) {
	noLogVariables(t)
	t.Setenv("QFL_WEBHOOK_SIGNING", holderSecret)
	cloud := newHolderCloud(holderSecret)
	run, outputs := approveHolder(t, cloud, holderLambdaPair,
		`{"address":"random_password.webhook_signing","value_from":"env:QFL_WEBHOOK_SIGNING","from":"hand"}`)
	r := resultFor(t, run.rat, "random_password.webhook_signing")
	if r.Pair.ID != holderSecret || r.Variable != "import_random_password_webhook_signing" {
		t.Errorf("result = %+v", r)
	}
	checkNoSecretOutside(t, run, outputs)

	blocks, _ := run.rat.ImportBlocks()
	file := string(RenderImportBlocks("pairs.jsonl", blocks))
	if !strings.Contains(file, "id = var.import_random_password_webhook_signing") || !strings.Contains(file, "environment variable QFL_WEBHOOK_SIGNING") {
		t.Errorf("import blocks:\n%s", file)
	}
}

// An environment value that differs from the one its holder gives is
// refused without either value in the report.
func TestValueFrom_envThatDisagreesWithItsHolder(t *testing.T) {
	noLogVariables(t)
	const typed = "Typed1Wrong2"
	t.Setenv("QFL_WEBHOOK_SIGNING", typed)
	run := ratifyHolder(t, newHolderCloud(holderSecret), holderConfig, "", holderSecretPair,
		`{"address":"random_password.webhook_signing","value_from":"env:QFL_WEBHOOK_SIGNING","from":"hand"}`)
	if run.diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", run.diags.Err())
	}
	g, _ := derivedFor(run.rat, "random_password.webhook_signing")
	if !strings.Contains(g.Error, "another id than the value") {
		t.Errorf("derivation = %+v", g)
	}
	raw, _ := json.Marshal(run.rat.Document(false, nil))
	view, _ := json.Marshal(RecoveredView(run.rat.Derived))
	for _, s := range []string{typed, holderSecret} {
		if strings.Contains(string(raw)+string(view), s) {
			t.Errorf("the report holds a value")
		}
	}
}

func TestValueFrom_missingEnvironmentVariable(t *testing.T) {
	noLogVariables(t)
	for name, set := range map[string]bool{"unset": false, "empty": true} {
		t.Run(name, func(t *testing.T) {
			if set {
				t.Setenv("QFL_NOT_GIVEN", "")
			} else {
				os.Unsetenv("QFL_NOT_GIVEN")
			}
			run := ratifyHolder(t, newHolderCloud(holderSecret), holderConfig, "", holderSecretPair,
				`{"address":"random_password.webhook_signing","value_from":"env:QFL_NOT_GIVEN","from":"hand"}`)
			if !run.diags.HasErrors() {
				t.Fatal("no error for an environment variable that is not set")
			}
			msg := run.diags.Err().Error()
			if !strings.Contains(msg, "QFL_NOT_GIVEN is not set") || !strings.Contains(msg, "random_password.webhook_signing") {
				t.Errorf("error %q does not name the variable and the pair", msg)
			}
			if strings.Contains(msg, holderSecret) {
				t.Errorf("the error holds the value")
			}
		})
	}
}

func TestValueFrom_holderWithNoHolderIsRefused(t *testing.T) {
	noLogVariables(t)
	run := ratifyHolder(t, newHolderCloud(holderSecret), holderWrappedConfig, "", holderSecretPair,
		`{"address":"random_password.webhook_signing","value_from":"holder","from":"hand"}`)
	if run.diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", run.diags.Err())
	}
	wantRefused(t, run.rat, "random_password.webhook_signing", "value_from holder")
}

func TestValueFrom_withALogSetTheEnvironmentIsNotRead(t *testing.T) {
	noLogVariables(t)
	t.Setenv("TF_LOG", "trace")
	t.Setenv("QFL_WEBHOOK_SIGNING", holderSecret)
	run := ratifyHolder(t, newHolderCloud(holderSecret), holderConfig, "", holderSecretPair,
		`{"address":"random_password.webhook_signing","value_from":"env:QFL_WEBHOOK_SIGNING","from":"hand"}`)
	if run.diags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", run.diags.Err())
	}
	wantRefused(t, run.rat, "random_password.webhook_signing", "TF_LOG is set", "QFL_WEBHOOK_SIGNING")
}

func TestPairs_valueFromLines(t *testing.T) {
	parse := func(line string) (*PairsFile, error) {
		return ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+line+"\n"))
	}
	for _, line := range []string{
		`{"address":"random_password.a","value_from":"holder"}`,
		`{"address":"random_password.a","value_from":"env:A_1","from":"hand"}`,
	} {
		pf, err := parse(line)
		if err != nil {
			t.Errorf("%s: %s", line, err)
			continue
		}
		var out bytes.Buffer
		pf.Pairs[0].ID = holderSecret // as RatifyPairs resolves it
		if err := WritePairs(&out, pf.Pairs); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), holderSecret) || strings.Contains(out.String(), `"id"`) {
			t.Errorf("WritePairs wrote the resolved id: %s", out.String())
		}
	}
	for line, want := range map[string]string{
		`{"address":"random_password.a","id":"x","value_from":"holder"}`: "both id and value_from",
		`{"address":"random_password.a","value_from":"file:/tmp/x"}`:     "is not one of env:<NAME> or holder",
		`{"address":"random_password.a","value_from":"env:1A"}`:          "is not one of env:<NAME> or holder",
		`{"address":"random_password.a"}`:                                "names no id",
	} {
		if _, err := parse(line); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %q", line, err, want)
		}
	}
}
