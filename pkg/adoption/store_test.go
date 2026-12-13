// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0

package adoption

import (
	"os"
	"path/filepath"
	"testing"
)

func writeStoreVersion(t *testing.T, store, account, observedAt string, nodes []Node) (string, string) {
	t.Helper()
	scope := map[string]any{"kind": "cloud", "substrate": "aws", "scopeId": account, "locations": []any{"us-east-1"}, "types": []any{"AWS::S3::Bucket"}}
	data, key, name, err := EncodeIndexVersion(scope, Source{Kind: "cloud", Name: "test"}, observedAt,
		[]CoverageEntry{{ListedType: "AWS::S3::Bucket", Location: "us-east-1", Verdict: "listed"}}, nodes)
	if err != nil {
		t.Fatal(err)
	}
	path := VersionPath(store, IndexRef{ScopeKey: key, Version: name})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return key, name
}

// An encoded version reads back through ReadIndexVersion, and CloudScopes
// lists each account's scope with its newest version.
func TestCloudScopesAndEncodedVersions(t *testing.T) {
	store := t.TempDir()
	node := func(native string) Node {
		return Node{ID: "aws/111111111111/us-east-1/AWS::S3::Bucket/" + native, Kind: "AWS::S3::Bucket", Lexicon: "aws",
			ListedType: "AWS::S3::Bucket", Location: "us-east-1", NativeID: native, Attrs: map[string]any{"BucketName": native}}
	}
	keyA, _ := writeStoreVersion(t, store, "111111111111", "2026-12-01T10:00:00Z", []Node{node("old")})
	_, newest := writeStoreVersion(t, store, "111111111111", "2026-12-02T10:00:00Z", []Node{node("new")})
	writeStoreVersion(t, store, "222222222222", "2026-12-03T10:00:00Z", nil)

	scopes, err := CloudScopes(store, "aws")
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 2 {
		t.Fatalf("scopes = %+v, want two", scopes)
	}
	var a StoredScope
	for _, s := range scopes {
		if s.ScopeID == "111111111111" {
			a = s
		}
	}
	if a.ScopeKey != keyA || a.Newest != newest || a.Versions != 2 {
		t.Errorf("account 111111111111's scope = %+v, want key %s, newest %s, two versions", a, keyA, newest)
	}
	v, err := ReadIndexVersion(a.Path(store))
	if err != nil {
		t.Fatalf("ReadIndexVersion: %s", err)
	}
	if v.ScopeID() != "111111111111" || v.Substrate() != "aws" || len(v.Locations()) != 1 || v.Locations()[0] != "us-east-1" {
		t.Errorf("scope read back as %s / %s / %v", v.ScopeID(), v.Substrate(), v.Locations())
	}
	if n, ok := v.Node("aws/111111111111/us-east-1/AWS::S3::Bucket/new"); !ok || n.NativeID != "new" {
		t.Errorf("the newest version's node is %+v, %v", n, ok)
	}

	if _, err := CloudScopes(filepath.Join(store, "index"), "aws"); err == nil {
		t.Errorf("CloudScopes took the index directory itself as a store")
	}
}
