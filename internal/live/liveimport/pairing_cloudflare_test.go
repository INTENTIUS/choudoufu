// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// The small Cloudflare estate (testdata/pairing-cloudflare): thirty blocks,
// fourteen in the account and sixteen in one zone. listing.json is what
// chant's Cloudflare lister typed from the measured answers of a real
// account and zone, masked (synthetic account and zone ids, example.com),
// with the two DNS records Cloudflare adds for the custom domains and the
// zone's four managed rulesets marked platform-made. key.json is each
// block's import id built from the id its state recorded.

type cloudflareKey struct {
	AccountID string            `json:"account_id"`
	ZoneID    string            `json:"zone_id"`
	ZoneName  string            `json:"zone_name"`
	IDs       map[string]string `json:"ids"`
}

func readCloudflareKey(t *testing.T) cloudflareKey {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-cloudflare", "key.json"))
	if err != nil {
		t.Fatal(err)
	}
	var k cloudflareKey
	if err := json.Unmarshal(raw, &k); err != nil {
		t.Fatal(err)
	}
	return k
}

func cloudflareListingVersion(t *testing.T, edit func(nodes []adoption.Node) []adoption.Node) *adoption.IndexVersion {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "pairing-cloudflare", "listing.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Scope      map[string]any           `json:"scope"`
		Source     adoption.Source          `json:"source"`
		ObservedAt string                   `json:"observedAt"`
		Coverage   []adoption.CoverageEntry `json:"coverage"`
		Nodes      []adoption.Node          `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		f.Nodes = edit(f.Nodes)
	}
	data, _, _, err := adoption.EncodeIndexVersion(f.Scope, f.Source, f.ObservedAt, f.Coverage, f.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	v, err := adoption.ParseIndexVersion(data)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// cloudflareConfig is the estate's code, with replace applied to each
// file's text.
func cloudflareConfig(t *testing.T, k cloudflareKey, replace map[string]string, extra string) *configs.Config {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{"main.tf", "zone.tf", "variables.tf", "terraform.tf"} {
		src, err := os.ReadFile(filepath.Join("testdata", "pairing-cloudflare", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		s := string(src)
		for from, to := range replace {
			s = strings.ReplaceAll(s, from, to)
		}
		files[name] = s
	}
	if extra != "" {
		files["extra.tf"] = extra
	}
	return loadIDsConfigVars(t, files, map[string]cty.Value{
		"account_id":    cty.StringVal(k.AccountID),
		"zone_name":     cty.StringVal(k.ZoneName),
		"partner_token": cty.StringVal("not-a-secret"),
		"tunnel_secret": cty.StringVal("not-a-secret"),
	})
}

func runCloudflarePairing(t *testing.T, cfg *configs.Config, k cloudflareKey, v *adoption.IndexVersion) *PairingResult {
	t.Helper()
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config:      cfg,
		Estate:      testEstate,
		Index:       v,
		IndexName:   "fixture",
		RootAccount: k.AccountID,
		Providers: func(addr addrs.AbsProviderConfig) PairingProvider {
			return PairingProvider{Addr: addr, Name: addr.Provider.Type, Account: k.AccountID}
		},
		DataResults: map[string]cty.Value{"data.cloudflare_zone.this": cty.ObjectVal(map[string]cty.Value{
			"zone_id": cty.StringVal(k.ZoneID),
		})},
		PairsPath: "pairs.jsonl",
	})
	if diags.HasErrors() {
		t.Fatalf("PairDeclared: %s", diags.Err())
	}
	return res
}

// Every one of the thirty blocks pairs with the object its state recorded,
// on its listed row, with the import id its kind's import accepts: the
// account kinds on their names, the children (cron trigger, script
// subdomain, KV key, queue consumer, R2 custom domain) under their paired
// parents, the zone kinds under the zone the data source reads, the two
// DNS records that share a name and type on their content, and the Access
// application, whose import id the lister does not emit, on the id its
// zone_id renders. The six platform-made objects are left out, and nothing
// is unclaimed of the kinds the blocks are.
func TestPairingCloudflare_smallEstateAgainstItsKey(t *testing.T) {
	k := readCloudflareKey(t)
	res := runCloudflarePairing(t, cloudflareConfig(t, k, nil, ""), k, cloudflareListingVersion(t, nil))
	got := outcomes(res.Report)

	addrsSorted := make([]string, 0, len(k.IDs))
	for a := range k.IDs {
		addrsSorted = append(addrsSorted, a)
	}
	sort.Strings(addrsSorted)
	for _, a := range addrsSorted {
		o := got[a]
		t.Logf("%-50s %-9s %s %s", a, o.status, o.id, o.reason)
		if o.status != "paired" || o.id != k.IDs[a] || o.node == "" {
			t.Errorf("%s: %+v, want paired on its listed row with import id %s", a, o, k.IDs[a])
		}
	}
	if n := res.Report.Counts.Declared; n != 30 {
		t.Errorf("declared %d instances, want 30", n)
	}
	if n := len(res.Report.Paired); n != 30 {
		t.Errorf("paired %d, want 30", n)
	}
	if o := got["cloudflare_dns_record.dup_a"]; !strings.Contains(o.on, "content") {
		t.Errorf("dup_a paired on %q, want its content to have told the two apart", o.on)
	}
	for _, u := range res.Report.Unclaimed {
		if u.ListedType != "workers/scripts" || u.NativeID != "other-app" {
			t.Errorf("unclaimed %s %s: want only the Worker no block declares", u.ListedType, u.NativeID)
		}
	}
	held := false
	for _, n := range res.Report.Notes {
		if strings.Contains(n, "Left out 6 listed object(s) Cloudflare made itself") {
			held = true
		}
	}
	if !held {
		t.Errorf("notes %q: want the six platform-made objects left out", res.Report.Notes)
	}
}

// Two DNS records with one name and type, whose content does not render
// from configuration, are both ambiguous: the content is what tells them
// apart, and nothing is guessed.
func TestPairingCloudflare_duplicateNameWithoutContentIsAmbiguous(t *testing.T) {
	k := readCloudflareKey(t)
	cfg := cloudflareConfig(t, k, map[string]string{
		`content = "192.0.2.30"`: `content = cloudflare_workers_script.api.etag`,
		`content = "192.0.2.31"`: `content = cloudflare_workers_script.api.etag`,
	}, "")
	got := outcomes(runCloudflarePairing(t, cfg, k, cloudflareListingVersion(t, nil)).Report)
	for _, a := range []string{"cloudflare_dns_record.dup_a", "cloudflare_dns_record.dup_b"} {
		if o := got[a]; o.status != "ambiguous" || !strings.Contains(o.reason, "content") {
			t.Errorf("%s: %+v, want ambiguous for want of its content", a, o)
		}
	}
	if o := got["cloudflare_dns_record.api"]; o.status != "paired" {
		t.Errorf("cloudflare_dns_record.api: %+v, want paired as before", o)
	}
}

// A configuration pinned to provider major 4 is joined to nothing: its
// type names and import ids are another major's. Every block is unmatched
// with that reason, and none pairs.
func TestPairingCloudflare_otherMajorIsUnmatched(t *testing.T) {
	k := readCloudflareKey(t)
	for _, pin := range []string{`"~> 4.52"`, `">= 4.0"`} {
		cfg := cloudflareConfig(t, k, map[string]string{`"5.30.0"`: pin}, "")
		res := runCloudflarePairing(t, cfg, k, cloudflareListingVersion(t, nil))
		if n := len(res.Report.Paired); n != 0 {
			t.Errorf("pin %s: paired %d, want none", pin, n)
		}
		o := outcomes(res.Report)["cloudflare_queue.jobs"]
		if o.status != "unmatched" || !strings.Contains(o.reason, "major") {
			t.Errorf("pin %s: cloudflare_queue.jobs %+v, want unmatched naming the major", pin, o)
		}
	}
}

// A child whose parent pairs with nothing does not pair: the KV key's
// namespace is gone from the listing, so the key is left unmatched though
// a key of its name is listed.
func TestPairingCloudflare_childNeedsItsPairedParent(t *testing.T) {
	k := readCloudflareKey(t)
	v := cloudflareListingVersion(t, func(nodes []adoption.Node) []adoption.Node {
		var out []adoption.Node
		for _, n := range nodes {
			if n.ListedType != "storage/kv/namespaces" {
				out = append(out, n)
			}
		}
		return out
	})
	got := outcomes(runCloudflarePairing(t, cloudflareConfig(t, k, nil, ""), k, v).Report)
	if o := got["cloudflare_workers_kv.greeting"]; o.status != "unmatched" || !strings.Contains(o.reason, "cloudflare_workers_kv_namespace.cache") {
		t.Errorf("KV key: %+v, want unmatched naming its unpaired parent", o)
	}
}

// Cloudflare is a record-only family: no Cloudflare type has a marker
// surface, so neither a create nor an adoption writes anything onto the
// object. The service token's settable tags map, which an unclaimed
// provider's default read as AWS's tag surface, is not one.
func TestPairingCloudflare_recordOnlyNothingIsWritten(t *testing.T) {
	s, ok := substrate.ForProvider("cloudflare")
	if !ok || s != substrate.Cloudflare {
		t.Fatalf("cloudflare is claimed by %v, want the Cloudflare family", s)
	}
	if len(s.Surfaces()) != 0 || s.CarriesAddress() {
		t.Errorf("Cloudflare surfaces %v, carries address %v: want none", s.Surfaces(), s.CarriesAddress())
	}
	if _, ok := substrate.RecordOnly("cloudflare"); !ok {
		t.Error("Cloudflare does not say it is record-only")
	}
	if _, ok := s.SurfaceOf(nil); ok {
		t.Error("Cloudflare answered a surface")
	}
	for _, kind := range substrate.CloudflareKinds() {
		if kind.Terraform["5"] == "" {
			t.Errorf("%s: no major 5 type", kind.ListedType)
		}
	}
}

// cloudflareSchemas is a schema for every type cfg declares: a computed id,
// every argument the block sets, and the tags argument where provider
// 5.30.0 has one (a service token's settable map, a DNS record's set).
func cloudflareSchemas(cfg *configs.Config) map[string]providers.Schema {
	tagged := map[string]cty.Type{
		"cloudflare_zero_trust_access_service_token": cty.Map(cty.String),
		"cloudflare_dns_record":                      cty.Set(cty.String),
		"cloudflare_zero_trust_access_application":   cty.Set(cty.String),
	}
	out := map[string]providers.Schema{}
	for _, rc := range cfg.Module.ManagedResources {
		attrs := map[string]*configschema.Attribute{"id": {Type: cty.String, Computed: true}}
		body, _ := rc.Config.JustAttributes()
		for name := range body {
			attrs[name] = &configschema.Attribute{Type: cty.DynamicPseudoType, Optional: true}
		}
		if ty, ok := tagged[rc.Type]; ok {
			attrs["tags"] = &configschema.Attribute{Type: ty, Optional: true}
		}
		out[rc.Type] = providers.Schema{Block: &configschema.Block{Attributes: attrs}}
	}
	return out
}

// What -ids and -imports-out do with the thirty pairs, the provider
// reading each one back: every pair is read, and no ratification marks
// anything. A Cloudflare type is record-only, so none is stamped; and
// provider 5.30.0 serves no identity schema, no row of the identity table
// covers a Cloudflare type, so each is UNADMITTED_TYPE and its identity is
// not recorded yet. That is the status quo for a provider no family
// claimed, and admitting the types is a ruling this change does not make.
func TestPairingCloudflare_ratifiedPairsWriteNoMarker(t *testing.T) {
	k := readCloudflareKey(t)
	cfg := cloudflareConfig(t, k, nil, "")
	schemas := cloudflareSchemas(cfg)
	res := runCloudflarePairing(t, cfg, k, cloudflareListingVersion(t, nil))
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(string(res.File)))
	if err != nil {
		t.Fatal(err)
	}
	cloud := &kubeCloud{schemas: schemas, live: map[string]bool{}}
	for a, id := range k.IDs {
		cloud.live[strings.SplitN(a, ".", 2)[0]+"/"+id] = true
	}
	rat, rdiags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf,
		Imports: true,
		DataResults: map[string]cty.Value{"data.cloudflare_zone.this": cty.ObjectVal(map[string]cty.Value{
			"zone_id": cty.StringVal(k.ZoneID),
		})},
		Schemas: schemas,
	})
	if rdiags.HasErrors() {
		t.Fatalf("RatifyPairs: %s", rdiags.Err())
	}
	statuses := map[Status]int{}
	carriers := map[Carrier]int{}
	for _, r := range rat.Results {
		statuses[r.Status]++
		carriers[r.Carrier]++
		if len(r.Tags) > 0 {
			t.Errorf("%s: -approve would write tags %v; a Cloudflare object carries no marker", r.Pair.Addr, r.Tags)
		}
	}
	if statuses[StatusUnadmittedType] != 30 || len(statuses) != 1 || carriers[""] != 30 {
		t.Errorf("statuses %v carriers %v: want all thirty UNADMITTED_TYPE with no carrier", statuses, carriers)
	}
}

// A listing whose coverage says it tried a kind and could not read it (a
// token without that permission) leaves that kind's blocks as cannot
// tell, naming the kind, rather than unmatched; every other block pairs
// as before, and the report lists the kinds it did not observe.
func TestPairingCloudflare_anUnobservedKindIsCannotTell(t *testing.T) {
	k := readCloudflareKey(t)
	v := cloudflareListingVersion(t, func(nodes []adoption.Node) []adoption.Node {
		out := nodes[:0]
		for _, n := range nodes {
			if n.ListedType != "storage/kv/namespaces" && n.ListedType != "storage/kv/namespaces/keys" {
				out = append(out, n)
			}
		}
		return out
	})
	for i := range v.Coverage {
		if v.Coverage[i].ListedType == "storage/kv/namespaces" || v.Coverage[i].ListedType == "storage/kv/namespaces/keys" {
			v.Coverage[i].Verdict, v.Coverage[i].Detail = "read-failed", "HTTP 403"
		}
	}
	res := runCloudflarePairing(t, cloudflareConfig(t, k, nil, ""), k, v)
	got := map[string]views.LiveImportPairingCannotTell{}
	for _, c := range res.Report.CannotTell {
		got[c.Address] = c
	}
	for _, a := range []string{"cloudflare_workers_kv_namespace.cache", "cloudflare_workers_kv.greeting"} {
		c, ok := got[a]
		if !ok {
			t.Errorf("%s is not cannot_tell; unmatched: %+v", a, res.Report.Unmatched)
			continue
		}
		if len(c.Kinds) != 1 || !strings.Contains(c.Reason, "HTTP 403") {
			t.Errorf("%s: %+v, want its one unobserved kind and the lister's detail", a, c)
		}
	}
	for _, u := range res.Report.Unmatched {
		if strings.Contains(u.Address, "kv") {
			t.Errorf("%s is unmatched: %s", u.Address, u.Reason)
		}
	}
	if n := len(res.Report.Unobserved); n != 2 {
		t.Errorf("unobserved kinds = %+v, want the two KV kinds", res.Report.Unobserved)
	}
	if n := len(res.Report.Paired); n != 28 {
		t.Errorf("paired %d, want the other 28", n)
	}
}
