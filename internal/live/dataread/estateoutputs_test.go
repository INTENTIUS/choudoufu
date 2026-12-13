// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package dataread

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	tf "github.com/intentius/choudoufu/internal/builtin/providers/tf"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// estateOutputsDeclared is what the command layer measures off each
// provider's own schema for the estate-outputs fixture: the builtin terraform
// provider serves terraform_data and nothing else, which is logical, so the
// provider boundary's tier 1 does not admit it on its own. Without this map
// the boundary fails open (see TestIdentityBoundaryFailsOpenWithoutSchemas)
// and the tests below would pass whether or not the exemption exists.
func estateOutputsDeclared() map[addrs.Provider]map[string]bool {
	return map[addrs.Provider]map[string]bool{
		addrs.NewBuiltInProvider("terraform"): {"terraform_data": true},
		addrs.NewDefaultProvider("aws"):       {"aws_cloudwatch_log_group": true},
	}
}

// fakeEstateOutputs answers the builtin provider's terraform_estate_outputs
// read the way internal/command's liveEstateOutputs does once a live run has
// opened its record store, without a store.
type fakeEstateOutputs struct {
	values map[string]cty.Value
	diags  tfdiags.Diagnostics
	asked  []string
}

func (f *fakeEstateOutputs) ReadEstateOutputs(_ context.Context, estate string, names []string) (map[string]cty.Value, tfdiags.Diagnostics) {
	f.asked = append(f.asked, estate)
	if f.diags.HasErrors() {
		return nil, f.diags
	}
	out := make(map[string]cty.Value, len(names))
	for _, n := range names {
		out[n] = f.values[n]
	}
	return out, f.diags
}

// TestEstateOutputsCrossTheProviderBoundary is GitHub issue #1575's
// classification half: terraform_estate_outputs is read through the builtin
// terraform provider, which manages no live object, and the boundary used to
// refuse it under [SummaryProviderNotLive]. It is now a cross-stack source,
// exempt per source the way terraform_remote_state is, and both halves of the
// boundary - the analysis and the command layer's provider seam - admit it.
func TestEstateOutputsCrossTheProviderBoundary(t *testing.T) {
	cfg := loadConfig(t, filepath.Join("testdata", "estate-outputs-read"), nil)
	declared := estateOutputsDeclared()
	analysis := Analyze(context.Background(), cfg, Options{ProviderManagedTypes: declared})

	src, ok := analysis.SourceFor(addrs.RootModule, dataAddr(EstateOutputsTypeName, "network"))
	if !ok {
		t.Fatalf("data.terraform_estate_outputs.network was not demanded, so this proves nothing; demanded: %v", demandedKeys(analysis))
	}
	if !src.EstateOutputs {
		t.Errorf("the source was not marked as an estate-outputs read")
	}
	if !src.Eligible {
		t.Fatalf("refused (%s: %s); an estate-outputs read with static arguments must be readable before the plan", src.ReasonSummary, src.ReasonDetail)
	}

	builtin := addrs.NewBuiltInProvider("terraform")
	if NewBoundary(cfg, declared, false).Allows(builtin, false) {
		t.Fatalf("the boundary admits the builtin terraform provider with no exemption, so the exemption this test pins is not what admitted the source")
	}
	if !ReadableProviders(cfg, analysis, declared)[builtin] {
		t.Errorf("the command layer's provider seam would not configure the builtin terraform provider for this read")
	}
}

// TestReadEstateOutputsResolvesTheIdentity is the read half: the phase reads
// the source through the builtin provider's real ReadDataSource, which asks
// the run's estate-outputs reader, and resolution then settles the identity
// from the other estate's recorded value.
func TestReadEstateOutputsResolvesTheIdentity(t *testing.T) {
	cfg := loadConfig(t, filepath.Join("testdata", "estate-outputs-read"), nil)
	analysis := Analyze(context.Background(), cfg, Options{ProviderManagedTypes: estateOutputsDeclared()})

	reader := &fakeEstateOutputs{values: map[string]cty.Value{"vpc_id": cty.StringVal("vpc-0123")}}
	results, diags := Read(context.Background(), cfg, analysis, &fakeProviders{provider: tf.NewProviderWithEstateOutputs(reader)})
	if diags.HasErrors() {
		t.Fatalf("read failed: %s", diags.Err())
	}
	if len(reader.asked) != 1 || reader.asked[0] != "network" {
		t.Errorf("the reader was asked for %v, want exactly [network]", reader.asked)
	}
	val, ok := results["data.terraform_estate_outputs.network"]
	if !ok {
		t.Fatalf("no result under data.terraform_estate_outputs.network; keys: %v", keysOf(results))
	}
	if got := val.GetAttr("values").GetAttr("vpc_id"); got.IsNull() || got.AsString() != "vpc-0123" {
		t.Errorf("values.vpc_id = %#v, want \"vpc-0123\"", got)
	}

	res, resDiags := identity.ResolveWith(context.Background(), cfg, identity.Context{DataResults: results})
	if resDiags.HasErrors() {
		t.Fatalf("resolution over the estate-outputs read failed: %s", resDiags.Err())
	}
	addr, addrDiags := addrs.ParseAbsResourceInstanceStr("aws_cloudwatch_log_group.per_network")
	if addrDiags.HasErrors() {
		t.Fatal(addrDiags.Err())
	}
	resolution, ok := res.Get(addr)
	if !ok {
		t.Fatalf("aws_cloudwatch_log_group.per_network did not resolve")
	}
	if want := "/networks/vpc-0123"; resolution.ImportID != want {
		t.Errorf("resolved to %q, want %q", resolution.ImportID, want)
	}
}

// TestReadEstateOutputsRefusalKeepsTheStoresWords: a read the record store
// refuses - here a missing grant - surfaces from this phase under the
// store's own registered summary, not wrapped in [SummaryReadFailed]. The
// store's sentence names the grant to add; burying it behind "the provider
// said" would make the refusal less actionable in this phase than the same
// refusal raised by the plan walk.
func TestReadEstateOutputsRefusalKeepsTheStoresWords(t *testing.T) {
	cfg := loadConfig(t, filepath.Join("testdata", "estate-outputs-read"), nil)
	analysis := Analyze(context.Background(), cfg, Options{ProviderManagedTypes: estateOutputsDeclared()})

	const detail = "add the read grant for estate network"
	var refusal tfdiags.Diagnostics
	refusal = refusal.Append(tfdiags.Sourceless(tfdiags.Error, projection.SummaryEstateOutputsDenied, detail))
	reader := &fakeEstateOutputs{diags: refusal}

	results, diags := Read(context.Background(), cfg, analysis, &fakeProviders{provider: tf.NewProviderWithEstateOutputs(reader)})
	if results != nil {
		t.Fatalf("a refused read still returned results: %v", keysOf(results))
	}
	if !diags.HasErrors() {
		t.Fatalf("a refused estate-outputs read did not refuse the run")
	}
	found := false
	for _, d := range diags {
		switch d.Description().Summary {
		case projection.SummaryEstateOutputsDenied:
			found = true
			if d.Description().Detail != detail {
				t.Errorf("the store's detail was reworded: %q", d.Description().Detail)
			}
		case SummaryReadFailed:
			t.Errorf("the store's refusal was wrapped in the generic read failure: %s", d.Description().Detail)
		}
	}
	if !found {
		t.Fatalf("no %q refusal; got: %s", projection.SummaryEstateOutputsDenied, diags.Err())
	}
}

// TestReadEstateOutputsWithoutAReaderRefuses: a command that never filled
// the holder (any run without a live block) answers with the provider's own
// "needs a live block" refusal, not a value and not a silent skip.
func TestReadEstateOutputsWithoutAReaderRefuses(t *testing.T) {
	cfg := loadConfig(t, filepath.Join("testdata", "estate-outputs-read"), nil)
	analysis := Analyze(context.Background(), cfg, Options{ProviderManagedTypes: estateOutputsDeclared()})

	results, diags := Read(context.Background(), cfg, analysis, &fakeProviders{provider: tf.NewProvider()})
	if results != nil || !diags.HasErrors() {
		t.Fatalf("a read with no estate-outputs reader did not refuse; results: %v", keysOf(results))
	}
	want := tf.EstateOutputsNeedLiveBlock().Description().Summary
	for _, d := range diags {
		if d.Description().Summary == want {
			return
		}
	}
	t.Fatalf("no %q refusal; got: %s", want, diags.Err())
}

// TestEstateOutputsTypeNameMatchesTheProvider holds this package's copy of
// the data source's type name to the builtin provider's own.
func TestEstateOutputsTypeNameMatchesTheProvider(t *testing.T) {
	if EstateOutputsTypeName != tf.EstateOutputsTypeName {
		t.Fatalf("dataread reads %q as the estate-outputs data source; the provider names it %q", EstateOutputsTypeName, tf.EstateOutputsTypeName)
	}
}

// TestEstateOutputsStayConfinedForRootOutputs pins the other side of the
// exemption: the root-output class does not read terraform_estate_outputs
// before the plan. A root output's prior value is this estate's own recorded
// output; reading the other estate's current record instead made a plan for
// an estate that had never applied show "No changes" for the output
// (internal/command's TestEstateOutputsReadCrossesEstates).
func TestEstateOutputsStayConfinedForRootOutputs(t *testing.T) {
	cfg := loadConfig(t, filepath.Join("testdata", "estate-outputs-read"), nil)
	declared := estateOutputsDeclared()
	analysis := AnalyzeRootOutputs(context.Background(), cfg, Options{ProviderManagedTypes: declared})

	src, ok := analysis.SourceFor(addrs.RootModule, dataAddr(EstateOutputsTypeName, "network"))
	if !ok {
		t.Fatalf("the root output did not demand the source, so this proves nothing; demanded: %v", demandedKeys(analysis))
	}
	if src.Eligible {
		t.Fatalf("the root-output class classified a terraform_estate_outputs source readable before the plan")
	}
	if src.ReasonSummary != SummaryProviderNotLive {
		t.Errorf("refused under %q, want %q", src.ReasonSummary, SummaryProviderNotLive)
	}
	if ReadableProviders(cfg, analysis, declared)[addrs.NewBuiltInProvider("terraform")] {
		t.Errorf("the provider seam would configure the builtin terraform provider for the root-output class")
	}
}

// estateOutputsInAProvider reads a cluster endpoint another estate recorded
// into a provider block: a folder that deploys onto a cluster another
// folder made.
const estateOutputsInAProvider = `
data "terraform_estate_outputs" "platform" {
  estate = "platform"
  names  = ["endpoint"]
}

provider "kubernetes" {
  host = data.terraform_estate_outputs.platform.values.endpoint
}

resource "kubernetes_namespace_v1" "app" {
  metadata {
    name = "app"
  }
}
`

// estateOutputsInAProviderDeclared is the provider schemas the command layer
// measures for [estateOutputsInAProvider]: the builtin terraform provider
// serves only a logical type, so tier 1 of the boundary does not admit it.
func estateOutputsInAProviderDeclared() map[addrs.Provider]map[string]bool {
	return map[addrs.Provider]map[string]bool{
		addrs.NewBuiltInProvider("terraform"):  {"terraform_data": true},
		addrs.NewDefaultProvider("kubernetes"): {"kubernetes_namespace_v1": true},
	}
}

// loadEstateOutputsInAProvider writes [estateOutputsInAProvider] to a temp
// dir rather than keeping it under testdata, so the identity golden's sweep
// of committed configurations does not take it in.
func loadEstateOutputsInAProvider(t *testing.T) *configs.Config {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(estateOutputsInAProvider), 0o600); err != nil {
		t.Fatal(err)
	}
	return loadConfig(t, dir, nil)
}

// TestEstateOutputsInAProviderBlockAreReadBeforeThePlan is GitHub issue
// #2462's classification half: a terraform_estate_outputs read inside a
// provider block's arguments is readable by the provider-configuration
// class, exempt from the provider boundary per source as the identity
// class's is, and the command layer's provider seam configures the builtin
// terraform provider for it.
func TestEstateOutputsInAProviderBlockAreReadBeforeThePlan(t *testing.T) {
	cfg := loadEstateOutputsInAProvider(t)
	declared := estateOutputsInAProviderDeclared()
	analysis := AnalyzeProviderConfigs(context.Background(), cfg, Options{ProviderManagedTypes: declared})
	src, ok := analysis.SourceFor(addrs.RootModule, dataAddr(EstateOutputsTypeName, "platform"))
	if !ok {
		t.Fatalf("the provider block did not demand the source, so this proves nothing; demanded: %v", demandedKeys(analysis))
	}
	if !src.EstateOutputs {
		t.Errorf("the source was not marked as an estate-outputs read")
	}
	if !src.Eligible {
		t.Fatalf("refused (%s: %s); the provider-configuration class reads terraform_estate_outputs before the plan", src.ReasonSummary, src.ReasonDetail)
	}
	builtin := addrs.NewBuiltInProvider("terraform")
	if NewBoundary(cfg, declared, true).Allows(builtin, false) {
		t.Fatalf("the scoped boundary admits the builtin terraform provider with no exemption, so the exemption this test pins is not what admitted the source")
	}
	if !ReadableProviders(cfg, analysis, declared)[builtin] {
		t.Errorf("the provider seam would not configure the builtin terraform provider for the provider-configuration class")
	}
}

// TestAClusterEndpointFromAnotherEstateConfiguresTheProvider is the estate
// case GitHub issue #2462 names: a folder that deploys onto a cluster
// another folder made, its provider "kubernetes" host taken from
// data.terraform_estate_outputs.platform.values.endpoint. The
// provider-configuration pass reads the other estate's recorded endpoint
// through the builtin provider's real ReadDataSource, and the provider
// block's host evaluates to it the way internal/command's
// providerConfigValue evaluates it.
//
// An output the other estate never recorded - a sensitive one is never
// recorded - costs this provider configuration alone: the read is skipped
// with the store's own words as a warning, and the run is not refused.
func TestAClusterEndpointFromAnotherEstateConfiguresTheProvider(t *testing.T) {
	cfg := loadEstateOutputsInAProvider(t)
	declared := estateOutputsInAProviderDeclared()
	analysis := AnalyzeProviderConfigs(context.Background(), cfg, Options{ProviderManagedTypes: declared})

	const endpoint = "https://cluster.example.internal:6443"
	reader := &fakeEstateOutputs{values: map[string]cty.Value{"endpoint": cty.StringVal(endpoint)}}
	results, diags := ReadProviderConfigs(context.Background(), cfg, analysis, &fakeProviders{provider: tf.NewProviderWithEstateOutputs(reader)})
	if diags.HasErrors() {
		t.Fatalf("read failed: %s", diags.Err())
	}
	if len(reader.asked) != 1 || reader.asked[0] != "platform" {
		t.Errorf("the reader was asked for %v, want exactly [platform]", reader.asked)
	}

	pc, ok := cfg.Module.ProviderConfigs["kubernetes"]
	if !ok {
		t.Fatalf("no provider \"kubernetes\" block in the fixture")
	}
	eval := cfg.Module.StaticEvaluator
	if lookup, bad := identity.DataLookupFor(results, addrs.RootModule); lookup != nil {
		eval = eval.WithDataResults(lookup)
	} else {
		t.Fatalf("no data lookup over the provider-configuration results (bad keys %v); keys: %v", bad, keysOf(results))
	}
	if live := ProviderConfigEvaluator(context.Background(), cfg, addrs.RootModule, pc, results, nil); live != nil {
		eval = live
	}
	attrs, attrDiags := pc.Config.JustAttributes()
	if attrDiags.HasErrors() {
		t.Fatal(attrDiags.Error())
	}
	host, ok := attrs["host"]
	if !ok {
		t.Fatalf("the provider block has no host argument")
	}
	got, evalDiags := eval.Evaluate(context.Background(), host.Expr, configs.StaticIdentifier{Module: addrs.RootModule, Subject: "provider.kubernetes", DeclRange: pc.DeclRange})
	if evalDiags.HasErrors() {
		t.Fatalf("the provider block's host did not evaluate: %s", evalDiags.Error())
	}
	if !got.RawEquals(cty.StringVal(endpoint)) {
		t.Errorf("host = %#v, want %q", got, endpoint)
	}

	var unrecorded tfdiags.Diagnostics
	unrecorded = unrecorded.Append(tfdiags.Sourceless(tfdiags.Error, projection.SummaryEstateOutputNotRecorded, "estate platform has no recorded output endpoint"))
	missing := &fakeEstateOutputs{diags: unrecorded}
	results, diags = ReadProviderConfigs(context.Background(), cfg, analysis, &fakeProviders{provider: tf.NewProviderWithEstateOutputs(missing)})
	if diags.HasErrors() {
		t.Fatalf("an unrecorded output refused the run rather than costing the one provider configuration: %s", diags.Err())
	}
	if _, ok := results["data.terraform_estate_outputs.platform"]; ok {
		t.Errorf("an unrecorded output still produced a value")
	}
	found := false
	for _, d := range diags {
		if d.Description().Summary == projection.SummaryEstateOutputNotRecorded {
			found = true
		}
	}
	if !found {
		t.Errorf("the store's own refusal was not kept as a warning; got: %v", diags)
	}
}
