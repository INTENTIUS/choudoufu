// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/live/armtypes"
	"github.com/intentius/choudoufu/internal/live/substrate"
)

func testRepoRoot(t *testing.T) string {
	t.Helper()
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readCommitted(t *testing.T, root string) Artifact {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(OutputJSONRel))) //nolint:gosec // a fixed path in the checkout
	if err != nil {
		t.Fatalf("reading %s: %v (run `go run ./tools/substrates-gen` and commit it)", OutputJSONRel, err)
	}
	var art Artifact
	if err := json.Unmarshal(data, &art); err != nil {
		t.Fatalf("decoding %s: %v", OutputJSONRel, err)
	}
	return art
}

// TestArtifactMatchesCommitted is the staleness guard #1588 asks for,
// the same drift pattern tools/readiness-gen's TestArtifactMatchesCommitted
// and tools/row-gen's TestBucketsArtifactMatchesCommitted use: recompute
// from the same committed inputs and hold the artifact to it. Because
// Build() asks internal/live/substrate.All directly, this goes red both
// when live/substrates.json is hand-edited (the recomputed value differs
// from the edit) and when a Substrate method's answer changes without
// regenerating (the recomputed value differs from what is still committed).
func TestArtifactMatchesCommitted(t *testing.T) {
	root := testRepoRoot(t)
	want, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	got := readCommitted(t, root)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s is stale; run `go run ./tools/substrates-gen` and commit it", OutputJSONRel)
	}
}

// TestBuildIsDeterministic: two in-process Build() calls over the same tree
// must produce byte-identical JSON.
func TestBuildIsDeterministic(t *testing.T) {
	root := testRepoRoot(t)
	a, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	aj, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	bj, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(aj) != string(bj) {
		t.Errorf("two Build() runs over the same tree produced different output")
	}
}

// TestOneRowPerFamily is the Accept criterion's shape: the artifact has
// exactly one row per family in internal/live/substrate.All, no more and no
// fewer - so a GCP or Azure Substrate landing later (out of scope for
// #1588, ruled "not yet" on #1119/#1120) is exactly what would make this
// test's row count grow, rather than something silently missing here.
func TestOneRowPerFamily(t *testing.T) {
	root := testRepoRoot(t)
	art, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(art.Rows) != len(substrate.All) {
		t.Fatalf("got %d rows, substrate.All has %d families", len(art.Rows), len(substrate.All))
	}
	seen := map[string]bool{}
	for _, r := range art.Rows {
		if seen[r.Family] {
			t.Errorf("family %q appears twice", r.Family)
		}
		seen[r.Family] = true
	}
	for _, s := range substrate.All {
		if !seen[s.Name()] {
			t.Errorf("substrate.All names %q, which has no row", s.Name())
		}
	}
}

// TestGCPRowIsNotAddedAndAzureIs pins the ruling on #1119/#1120 the issue
// body states ("GCP and Azure rows are not added" until their epics), as
// it stands once #1120 registered substrate.Azure: aws, azurerm and
// kubernetes, and no GCP row. The google row came with its epic, and the
// cloudflare row with the record-only family.
func TestGCPRowIsNotAddedAndAzureIs(t *testing.T) {
	root := testRepoRoot(t)
	art, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	var families []string
	for _, r := range art.Rows {
		families = append(families, r.Family)
		if r.Family == "gcp" || r.Family == "azure" || r.Family == "azapi" {
			t.Errorf("row %q: the GCP family is the one row named google (#1119), and the Azure family the one named azurerm (#1122)", r.Family)
		}
	}
	if want := []string{"aws", "azurerm", "cloudflare", "google", "kubernetes"}; !reflect.DeepEqual(families, want) {
		t.Errorf("got families %v, want %v", families, want)
	}
}

// TestEveryFamilyHasFenceNotes and TestEveryFamilyHasHarnessFacts are the
// ledger-completeness guards on the two hand-kept lookups: every family in
// substrate.All must have an entry, so a third substrate does not silently
// read the zero value in either. The controller-held column is the
// family's own answer (TestControllerHeldColumnIsTheFamilysAnswer).
func TestEveryFamilyHasFenceNotes(t *testing.T) {
	for _, s := range substrate.All {
		if _, ok := fenceByFamily[s.Name()]; !ok {
			t.Errorf("fenceByFamily has no entry for %q", s.Name())
		}
	}
	for name := range fenceByFamily {
		if _, ok := substrate.ForProvider(name); !ok {
			t.Errorf("fenceByFamily names %q, which substrate.ForProvider does not recognize; delete the entry", name)
		}
	}
}

func TestEveryFamilyHasHarnessFacts(t *testing.T) {
	for _, s := range substrate.All {
		if _, ok := harnessByFamily[s.Name()]; !ok {
			t.Errorf("harnessByFamily has no entry for %q", s.Name())
		}
	}
	for name := range harnessByFamily {
		if _, ok := substrate.ForProvider(name); !ok {
			t.Errorf("harnessByFamily names %q, which substrate.ForProvider does not recognize; delete the entry", name)
		}
	}
}

// TestUntaggableCountsAreConsistentWithReadiness cross-checks the
// untaggable tally against live/readiness.json's own counts, so a join
// mistake (wrong field, wrong slice) shows up as an arithmetic mismatch
// rather than a plausible-looking number nobody checked.
func TestUntaggableCountsAreConsistentWithReadiness(t *testing.T) {
	root := testRepoRoot(t)
	rf, err := loadReadinessFacts(root)
	if err != nil {
		t.Fatal(err)
	}
	art, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	byFamily := map[string]Row{}
	for _, r := range art.Rows {
		byFamily[r.Family] = r
	}

	wantAWS := 0
	for _, ty := range rf.awsTypes {
		if !ty.Facts.Taggable {
			wantAWS++
		}
	}
	if got := byFamily["aws"].Untaggable.Count; got != wantAWS {
		t.Errorf("aws untaggable count = %d, recomputing from live/readiness.json gives %d", got, wantAWS)
	}

	wantK8s := 0
	for _, ty := range rf.k8sTypes {
		if !ty.Facts.LabelSurface {
			wantK8s++
		}
	}
	if got := byFamily["kubernetes"].Untaggable.Count; got != wantK8s {
		t.Errorf("kubernetes untaggable count = %d, recomputing from live/readiness.json gives %d", got, wantK8s)
	}
}

// TestHarnessPinFilesAreReadFromDisk proves the pin field is not typed
// prose: it must equal what is on disk right now, byte for byte after
// trimming.
func TestHarnessPinFilesAreReadFromDisk(t *testing.T) {
	root := testRepoRoot(t)
	art, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range art.Rows {
		if r.Harness.PinFile == "" {
			// Not yet pinned (floci-az, GitHub issue #1120): no pin may be
			// claimed without a file to read it from.
			if r.Harness.Pin != "" {
				t.Errorf("%s: harness.pin = %q with no pin file", r.Family, r.Harness.Pin)
			}
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Harness.PinFile)))
		if err != nil {
			t.Fatalf("%s: reading %s: %v", r.Family, r.Harness.PinFile, err)
		}
		if r.Harness.Pin == "" {
			t.Errorf("%s: harness.pin is empty", r.Family)
		}
		if got, want := r.Harness.Pin, strings.TrimSpace(string(data)); got != want {
			t.Errorf("%s: harness.pin = %q, want the trimmed content of %s (%q)", r.Family, got, r.Harness.PinFile, want)
		}
	}
}

// holdingFamily is a third family for TestControllerHeldColumnIsTheFamilysAnswer:
// AWS's answers, by embedding, under another name and with its own
// controller-held recognition.
type holdingFamily struct{ substrate.Substrate }

func (holdingFamily) Name() string            { return "fakehold" }
func (holdingFamily) ProviderTypes() []string { return []string{"fakehold"} }
func (holdingFamily) HoldRecognition() substrate.HoldRecognition {
	return substrate.HoldRecognition{Mechanism: "the fake controller's tag", Keys: []string{"fake.example/held-by"}}
}

// TestControllerHeldColumnIsTheFamilysAnswer (GitHub issue #1706): the
// controller-held column is read off each family's
// [substrate.Substrate.HoldRecognition], not a hand map keyed by family
// name. A third family registered in substrate.All gets its column with no
// edit here; the build then stops at the fence, which is still hand-kept.
func TestControllerHeldColumnIsTheFamilysAnswer(t *testing.T) {
	root := testRepoRoot(t)
	art, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range art.Rows {
		s, _ := substrate.ForProvider(r.Family)
		rec := s.HoldRecognition()
		if r.ControllerHeld.Mechanism != rec.Mechanism || !reflect.DeepEqual(r.ControllerHeld.Keys, rec.Keys) || r.ControllerHeld.Recognized != (len(rec.Keys) > 0) {
			t.Errorf("%s controller_held = %+v, want the family's own %+v", r.Family, r.ControllerHeld, rec)
		}
	}

	orig := substrate.All
	substrate.All = append(append([]substrate.Substrate(nil), orig...), holdingFamily{Substrate: substrate.AWS})
	t.Cleanup(func() { substrate.All = orig })
	_, err = Build(root)
	if err == nil || strings.Contains(err.Error(), "controller-held") || !strings.Contains(err.Error(), "fence") {
		t.Errorf("Build with a third family: err = %v, want it to stop at the hand-kept fence and not at controller-held", err)
	}
}

// TestAzureUntaggableCountIsArmtypes (GitHub issue #2119): the Azure row's
// untaggable count is the azurerm types armtypes' azurerm tags table does
// not give an ARM tags map, read from that table rather than from
// live/readiness.json, so the cell cannot agree with the artifact by
// reading the artifact. Every one is declaration-carried or record-carried.
func TestAzureUntaggableCountIsArmtypes(t *testing.T) {
	root := testRepoRoot(t)
	rf, err := loadReadinessFacts(root)
	if err != nil {
		t.Fatal(err)
	}
	art, err := Build(root)
	if err != nil {
		t.Fatal(err)
	}
	var row Row
	for _, r := range art.Rows {
		if r.Family == "azurerm" {
			row = r
		}
	}
	tags := armtypes.DefaultRMTags()
	notARM := map[string]bool{}
	for _, n := range tags.NotARMTags {
		notARM[n] = true
	}
	tagged := 0
	for _, r := range tags.Rows() {
		if !notARM[r.Type] {
			tagged++
		}
	}
	if len(rf.azurermTypes) == 0 {
		t.Fatal("live/readiness.json has no azure.azurerm types; the Azure section is missing")
	}
	if want := len(rf.azurermTypes) - tagged; row.Untaggable.Count != want {
		t.Errorf("azurerm untaggable = %d, want %d: %d azurerm types less the %d armtypes gives an ARM tags map",
			row.Untaggable.Count, want, len(rf.azurermTypes), tagged)
	}
	sum := 0
	for tier, n := range row.Untaggable.ByTier {
		if tier != "declaration-carried" && tier != "record-carried" {
			t.Errorf("an untaggable azurerm type is %s; only declaration-carried and record-carried hold one", tier)
		}
		sum += n
	}
	if sum != row.Untaggable.Count {
		t.Errorf("by_tier sums to %d, count is %d", sum, row.Untaggable.Count)
	}
}
