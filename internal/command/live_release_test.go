// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// releaseCloud is liveBlockCloud whose applies land: a tags write replaces
// the stored object's tags, so a second run reads what the first left.
// deny names the objects (type/id) whose writes the cloud refuses, the way
// an account without tag permission on them does.
func releaseCloud(t *testing.T, deny map[string]bool) (*liveTestCloud, providers.Interface) {
	t.Helper()
	cloud := liveBlockCloud()
	// A tag that is not a marker, on the bucket, which must survive.
	cloud.tags["aws_s3_bucket/tofu-live-unit-data"]["team"] = "data"
	p := cloud.provider().(*liveTestProvider)
	apply := p.ApplyResourceChangeFn
	p.ApplyResourceChangeFn = func(req providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		if req.PlannedState.IsNull() {
			t.Errorf("live-release proposed destroying a %s", req.TypeName)
			return apply(req)
		}
		key := req.TypeName + "/" + req.PlannedState.GetAttr("id").AsString()
		if deny[key] {
			var resp providers.ApplyResourceChangeResponse
			resp.Diagnostics = resp.Diagnostics.Append(errors.New("AccessDenied: not authorized to perform tag:UntagResources"))
			return resp
		}
		resp := apply(req)
		cloud.mu.Lock()
		cloud.tags[key] = liveTestTagsOf(req.PlannedState)
		cloud.mu.Unlock()
		return resp
	}
	return cloud, p
}

func runLiveRelease(t *testing.T, p providers.Interface, args ...string) (int, string, string) {
	t.Helper()
	view, done := testView(t)
	meta := Meta{
		WorkingDir: workdir.NewDir("."),
		View:       view,
		testingOverrides: &testingOverrides{
			Providers: map[addrs.Provider]providers.Factory{
				addrs.NewDefaultProvider("aws"): providers.FactoryFixed(p),
			},
		},
	}
	code := dispatchNewCLI(t, meta, append([]string{"live-release", "-no-color"}, args...)...)
	out := done(t)
	return code, out.Stdout(), out.Stderr()
}

// inLiveBlock moves into a copy of the live-block root, whose implied
// record store is .tofu-records beside it, and seeds that store with one of
// this estate's output records and one of a sibling estate's.
func inLiveBlock(t *testing.T) staterecord.Store {
	t.Helper()
	td := t.TempDir()
	testCopyDir(t, testFixturePath("live-block"), td)
	t.Chdir(td)
	store, err := staterecord.NewLocalStore(filepath.Join(td, ".tofu-records"))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"tofu-outputs/live-unit/vpc_id", "tofu-outputs/live-unit-eu/vpc_id"} {
		if _, err := store.PutIfAbsent(context.Background(), k, []byte(`{"value":"vpc-owned"}`)); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func TestLiveRelease_dryRunListsAndWritesNothing(t *testing.T) {
	inLiveBlock(t)
	cloud, p := releaseCloud(t, nil)

	code, stdout, stderr := runLiveRelease(t, p, "-json")
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if len(cloud.applied) != 0 {
		t.Fatalf("a dry run wrote: %v", cloud.applied)
	}

	got := strings.ReplaceAll(stdout, "\r\n", "\n")
	want, err := os.ReadFile(liveReleaseFixturePath)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("-json document differs from %s\ngot:\n%s\nwant:\n%s", liveReleaseFixture, got, want)
	}

	var doc views.LiveReleaseDocument
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Format != views.LiveReleaseFormat || doc.Approve || !doc.Complete {
		t.Fatalf("document header %+v", doc)
	}
}

const liveReleaseFixture = "testdata/live-release/dry-run.json"

// liveReleaseFixturePath is the fixture's absolute path, taken before any
// test moves into a temporary root.
var liveReleaseFixturePath = func() string {
	wd, _ := os.Getwd()
	return filepath.Join(wd, liveReleaseFixture)
}()

func TestLiveRelease_approveRemovesOnlyMarkers(t *testing.T) {
	store := inLiveBlock(t)
	cloud, p := releaseCloud(t, nil)

	code, stdout, stderr := runLiveRelease(t, p, "-approve")
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := cloud.tags["aws_s3_bucket/tofu-live-unit-data"]; !reflect.DeepEqual(got, map[string]string{"team": "data"}) {
		t.Errorf("bucket tags after release %v, want only the team tag", got)
	}
	if got := cloud.tags["aws_vpc/vpc-owned"]; len(got) != 0 {
		t.Errorf("VPC tags after release %v, want none", got)
	}
	if len(cloud.destroyed) != 0 {
		t.Errorf("destroyed %v", cloud.destroyed)
	}
	if !strings.Contains(stdout, "Removed the markers from 2 resource(s) and deleted 1 record object(s)") {
		t.Errorf("stdout:\n%s", stdout)
	}
	// The store's own provisioning sentinel is not a record and stays.
	if got := liveReleaseKeys(t, store); !reflect.DeepEqual(got, []string{"tofu-outputs/live-unit-eu/vpc_id", "tofu-records/live-unit/.store-sentinel"}) {
		t.Errorf("store after release %v, want only the sibling estate's output and the store's sentinel", got)
	}
}

// A denied untag is reported for that resource; the other is released; the
// exit status says the job is not done; a rerun once the permission is
// there finishes it.
func TestLiveRelease_partialFailureIsReportedAndRerunFinishes(t *testing.T) {
	store := inLiveBlock(t)
	deny := map[string]bool{"aws_vpc/vpc-owned": true}
	cloud, p := releaseCloud(t, deny)

	code, stdout, stderr := runLiveRelease(t, p, "-approve")
	if code != 1 {
		t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "FAILED aws_vpc.main") || !strings.Contains(stderr+stdout, "Some markers were not removed") {
		t.Errorf("the denied resource is not reported\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	if got := cloud.tags["aws_vpc/vpc-owned"]["tofu-estate"]; got != "live-unit" {
		t.Errorf("the denied VPC lost its marker: %v", cloud.tags["aws_vpc/vpc-owned"])
	}
	if _, ok := cloud.tags["aws_s3_bucket/tofu-live-unit-data"]["tofu-estate"]; ok {
		t.Errorf("the bucket was not released after the VPC failed: %v", cloud.tags["aws_s3_bucket/tofu-live-unit-data"])
	}
	if got := liveReleaseKeys(t, store); len(got) != 3 {
		t.Errorf("records deleted while a marker remains: %v", got)
	}

	delete(deny, "aws_vpc/vpc-owned")
	code, stdout, stderr = runLiveRelease(t, p, "-approve", "-json")
	if code != 0 {
		t.Fatalf("rerun exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var doc views.LiveReleaseDocument
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Resources) != 1 || doc.Resources[0].Address != "aws_vpc.main" || doc.Resources[0].Outcome != views.LiveReleaseRemoved || !doc.Complete {
		t.Fatalf("rerun resources %+v complete %v, want only the VPC, removed", doc.Resources, doc.Complete)
	}
	if len(cloud.tags["aws_vpc/vpc-owned"]) != 0 {
		t.Errorf("VPC tags after rerun %v", cloud.tags["aws_vpc/vpc-owned"])
	}
	if got := liveReleaseKeys(t, store); !reflect.DeepEqual(got, []string{"tofu-outputs/live-unit-eu/vpc_id", "tofu-records/live-unit/.store-sentinel"}) {
		t.Errorf("store after rerun %v", got)
	}
}

// liveReleaseStore is a local store holding this estate's records, outputs
// and hint beside a sibling estate's records and another namespace.
func liveReleaseStore(t *testing.T) staterecord.Store {
	t.Helper()
	store, err := staterecord.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{
		"tofu-records/prod/YXdzX3ZwYy5tYWlu",
		"tofu-records/prod/.store-sentinel",
		"tofu-outputs/prod/vpc_id",
		"tofu-hints/prod/guided",
		"tofu-records/prod-eu/YXdzX3ZwYy5tYWlu",
		"tofu-outputs/prod-eu/vpc_id",
		"tofu-receipts/prod/r1",
	} {
		if _, err := store.PutIfAbsent(context.Background(), k, []byte(`{}`)); err != nil {
			t.Fatalf("seeding %s: %s", k, err)
		}
	}
	return store
}

func liveReleaseKeys(t *testing.T, store staterecord.Store) []string {
	t.Helper()
	keys, err := store.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

var liveReleaseTestPrefixes = []string{"tofu-records/prod/", "tofu-outputs/prod/", "tofu-hints/prod/"}

func TestLiveReleaseRecords_dryRunListsOnlyThisEstate(t *testing.T) {
	store := liveReleaseStore(t)
	before := liveReleaseKeys(t, store)

	rec, diags := liveReleaseRecords(context.Background(), store, liveReleaseTestPrefixes, false, true)
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	var got []string
	for _, o := range rec.Objects {
		if o.Outcome != views.LiveReleaseWould {
			t.Errorf("%s: outcome %q in a dry run", o.Key, o.Outcome)
		}
		got = append(got, o.Key)
	}
	want := []string{"tofu-hints/prod/guided", "tofu-outputs/prod/vpc_id", "tofu-records/prod/YXdzX3ZwYy5tYWlu"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("listed %v, want %v", got, want)
	}
	if after := liveReleaseKeys(t, store); !reflect.DeepEqual(after, before) {
		t.Fatalf("a dry run changed the store: %v -> %v", before, after)
	}
}

func TestLiveReleaseRecords_approveDeletesOnlyThisEstate(t *testing.T) {
	store := liveReleaseStore(t)

	rec, diags := liveReleaseRecords(context.Background(), store, liveReleaseTestPrefixes, true, true)
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	for _, o := range rec.Objects {
		if o.Outcome != views.LiveReleaseRemoved {
			t.Errorf("%s: outcome %q", o.Key, o.Outcome)
		}
	}
	want := []string{
		"tofu-outputs/prod-eu/vpc_id",
		"tofu-receipts/prod/r1",
		"tofu-records/prod-eu/YXdzX3ZwYy5tYWlu",
		"tofu-records/prod/.store-sentinel",
	}
	if got := liveReleaseKeys(t, store); !reflect.DeepEqual(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}

// Records outlive markers: with a marker removal failed, nothing is deleted.
func TestLiveReleaseRecords_keptWhileAMarkerRemains(t *testing.T) {
	store := liveReleaseStore(t)
	before := liveReleaseKeys(t, store)

	rec, _ := liveReleaseRecords(context.Background(), store, liveReleaseTestPrefixes, true, false)
	if rec.Kept == "" {
		t.Fatal("records were not reported kept")
	}
	if after := liveReleaseKeys(t, store); !reflect.DeepEqual(after, before) {
		t.Fatalf("records deleted while a marker remains: %v -> %v", before, after)
	}
}

// deniedDeleteStore refuses one key's delete.
type deniedDeleteStore struct {
	staterecord.Store
	deny string
}

func (s deniedDeleteStore) Delete(ctx context.Context, key, version string) error {
	if key == s.deny {
		return errors.New("AccessDenied: s3:DeleteObject")
	}
	return s.Store.Delete(ctx, key, version)
}

func TestLiveReleaseRecords_failedDeleteIsReportedAndTheRestGo(t *testing.T) {
	store := deniedDeleteStore{Store: liveReleaseStore(t), deny: "tofu-outputs/prod/vpc_id"}

	rec, diags := liveReleaseRecords(context.Background(), store, liveReleaseTestPrefixes, true, true)
	if !diags.HasErrors() {
		t.Fatal("a failed delete raised no error")
	}
	outcomes := map[string]string{}
	for _, o := range rec.Objects {
		outcomes[o.Key] = o.Outcome
	}
	if outcomes["tofu-outputs/prod/vpc_id"] != views.LiveReleaseFailed || outcomes["tofu-hints/prod/guided"] != views.LiveReleaseRemoved || outcomes["tofu-records/prod/YXdzX3ZwYy5tYWlu"] != views.LiveReleaseRemoved {
		t.Fatalf("outcomes %v", outcomes)
	}

	// A rerun deletes what is left.
	store.deny = ""
	rec, diags = liveReleaseRecords(context.Background(), store, liveReleaseTestPrefixes, true, true)
	if diags.HasErrors() || len(rec.Objects) != 1 || rec.Objects[0].Outcome != views.LiveReleaseRemoved {
		t.Fatalf("rerun %+v %v", rec, diags.Err())
	}
}

// seedVPCRecord writes the identity record -approve writes beside a stamped
// object, for aws_vpc.main. With it, discovery binds the VPC from its record
// and sweeps for no marker; the VPC still carries one.
func seedVPCRecord(t *testing.T, store staterecord.Store) string {
	t.Helper()
	addr, diags := addrs.ParseAbsResourceInstanceStr("aws_vpc.main")
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	key := projection.RecordKey(projection.RecordKeyPrefix("live-unit"), addr)
	if _, err := store.PutIfAbsent(context.Background(), key, []byte(`{"format_version":2,"address":"aws_vpc.main","kind":"identity","identity":{"import_id":"vpc-owned"}}`)); err != nil {
		t.Fatal(err)
	}
	return key
}

// A resource that carries this estate's marker and has a record is listed
// and released like one found by its marker: the record is not a reason to
// pass it over. Then the records go.
func TestLiveRelease_aRecordedResourceStillCarryingAMarkerIsReleased(t *testing.T) {
	store := inLiveBlock(t)
	key := seedVPCRecord(t, store)
	cloud, p := releaseCloud(t, nil)

	code, stdout, stderr := runLiveRelease(t, p)
	if code != 0 {
		t.Fatalf("dry run exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "aws_vpc.main (aws_vpc vpc-owned): tofu-address, tofu-estate") {
		t.Fatalf("the dry run does not list the recorded VPC\nstdout:\n%s", stdout)
	}

	code, stdout, stderr = runLiveRelease(t, p, "-approve")
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := cloud.tags["aws_vpc/vpc-owned"]; len(got) != 0 {
		t.Errorf("VPC tags after release %v, want none", got)
	}
	for _, k := range liveReleaseKeys(t, store) {
		if k == key {
			t.Errorf("the VPC's record was kept after every marker was removed")
		}
	}
}

// The two rules the help states, for a recorded resource: while it still
// carries a marker its record is kept, and the run exits 1.
func TestLiveRelease_aRecordedResourceWhoseMarkerStaysKeepsItsRecord(t *testing.T) {
	store := inLiveBlock(t)
	key := seedVPCRecord(t, store)
	cloud, p := releaseCloud(t, map[string]bool{"aws_vpc/vpc-owned": true})

	code, stdout, stderr := runLiveRelease(t, p, "-approve")
	if code != 1 {
		t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if got := cloud.tags["aws_vpc/vpc-owned"]["tofu-estate"]; got != "live-unit" {
		t.Fatalf("the denied VPC lost its marker: %v", cloud.tags["aws_vpc/vpc-owned"])
	}
	kept := false
	for _, k := range liveReleaseKeys(t, store) {
		kept = kept || k == key
	}
	if !kept {
		t.Errorf("the VPC's record was deleted while its marker remains: %v", liveReleaseKeys(t, store))
	}
}
