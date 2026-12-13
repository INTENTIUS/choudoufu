// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0

package adoption

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
)

// A filesystem index store, as chant's local store keeps one and as behold
// index writes it: <store>/index/<scopeKey>/<version>.json. For a cloud
// listing the scope key is cloud/<substrate>/<scopeId>/<scope digest>, so a
// store that holds listings of several accounts holds one scope directory
// per account (and per region and type set listed), and each scope holds
// one version per run. Version names start with the observed time, so the
// greatest name in a scope is its newest version.

// StoredScope is one cloud scope directory in a filesystem index store and
// its newest version.
type StoredScope struct {
	// ScopeKey is the scope's key, the store path under index/.
	ScopeKey string
	// Substrate is the listed cloud (aws, azure, gcp, kubernetes).
	Substrate string
	// ScopeID is the scope id decoded from the key: the account on aws.
	ScopeID string
	// Newest is the scope's newest version file name, and Versions how many
	// versions the scope holds.
	Newest   string
	Versions int
}

// Path is where the scope's newest version lives under storeDir.
func (s StoredScope) Path(storeDir string) string {
	return VersionPath(storeDir, IndexRef{ScopeKey: s.ScopeKey, Version: s.Newest})
}

// CloudScopes lists the cloud scopes of substrate under storeDir, each with
// its newest version, sorted by scope key. storeDir is the store's root, the
// directory holding index/. A store with no listing of substrate gives none
// and no error; a storeDir with no index/ directory is an error.
func CloudScopes(storeDir, substrate string) ([]StoredScope, error) {
	indexDir := filepath.Join(storeDir, "index")
	if st, err := os.Stat(indexDir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s holds no index directory; an index store's versions live under <store>/index/<scopeKey>/<version>", storeDir)
	}
	base := filepath.Join(indexDir, "cloud", substrate)
	ids, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []StoredScope
	for _, idDir := range ids {
		if !idDir.IsDir() {
			continue
		}
		scopeID, err := decodeSegment(idDir.Name())
		if err != nil {
			continue
		}
		digests, err := os.ReadDir(filepath.Join(base, idDir.Name()))
		if err != nil {
			return nil, err
		}
		for _, dg := range digests {
			if !dg.IsDir() {
				continue
			}
			files, err := os.ReadDir(filepath.Join(base, idDir.Name(), dg.Name()))
			if err != nil {
				return nil, err
			}
			s := StoredScope{
				ScopeKey:  "cloud/" + substrate + "/" + idDir.Name() + "/" + dg.Name(),
				Substrate: substrate,
				ScopeID:   scopeID,
			}
			for _, f := range files {
				if f.IsDir() || !IsVersionName(f.Name()) {
					continue
				}
				s.Versions++
				if f.Name() > s.Newest {
					s.Newest = f.Name()
				}
			}
			if s.Versions > 0 {
				out = append(out, s)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ScopeKey < out[j].ScopeKey })
	return out, nil
}

// decodeSegment reverses [encodeSegment].
func decodeSegment(seg string) (string, error) {
	return url.PathUnescape(seg)
}

// ScopeID is the version's scope id: the account a cloud listing of aws
// covers. Empty when the scope carries none.
func (v *IndexVersion) ScopeID() string {
	var s struct {
		ScopeID string `json:"scopeId"`
	}
	_ = json.Unmarshal(v.Stamp.Scope, &s)
	return s.ScopeID
}

// Locations is the version's scope locations: the regions a cloud listing
// of aws covers, or ["*"] for every one.
func (v *IndexVersion) Locations() []string {
	var s struct {
		Locations any `json:"locations"`
	}
	_ = json.Unmarshal(v.Stamp.Scope, &s)
	switch l := s.Locations.(type) {
	case string:
		return []string{l}
	case []any:
		var out []string
		for _, e := range l {
			if str, ok := e.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

// Substrate is the version's scope substrate, for a cloud scope.
func (v *IndexVersion) Substrate() string {
	var s struct {
		Kind      string `json:"kind"`
		Substrate string `json:"substrate"`
	}
	_ = json.Unmarshal(v.Stamp.Scope, &s)
	if s.Kind != "cloud" {
		return ""
	}
	return s.Substrate
}

// EncodeIndexVersion builds one index version document from a scope, its
// source, the observed time, the coverage and the nodes (with no edges),
// stamped as chant stamps one: the scope key, the digest over the canonical
// coverage and graph, and the version name. [ParseIndexVersion] reads it
// back. It is how a test or a fixture writes a version without chant.
func EncodeIndexVersion(scope map[string]any, source Source, observedAt string, coverage []CoverageEntry, nodes []Node) (data []byte, scopeKey, name string, err error) {
	if coverage == nil {
		coverage = []CoverageEntry{}
	}
	if nodes == nil {
		nodes = []Node{}
	}
	scopeKey, err = ScopeKey(scope)
	if err != nil {
		return nil, "", "", err
	}
	graph := map[string]any{"nodes": nodes, "edges": []any{}}
	body, err := json.Marshal(map[string]any{"coverage": coverage, "graph": graph})
	if err != nil {
		return nil, "", "", err
	}
	decoded, err := decodeJSON(body)
	if err != nil {
		return nil, "", "", err
	}
	canon, err := canonicalJSON(decoded)
	if err != nil {
		return nil, "", "", err
	}
	sum := sha256.Sum256([]byte(canon))
	digest := hex.EncodeToString(sum[:])
	name, err = VersionName(observedAt, digest)
	if err != nil {
		return nil, "", "", err
	}
	scopeRaw, err := json.Marshal(scope)
	if err != nil {
		return nil, "", "", err
	}
	doc := map[string]any{
		"index": IndexDocumentVersion,
		"stamp": Stamp{
			Source:     source,
			Scope:      scopeRaw,
			ScopeKey:   scopeKey,
			ObservedAt: observedAt,
			Digest:     digest,
		},
		"coverage": coverage,
		"graph":    graph,
	}
	data, err = json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, "", "", err
	}
	return data, scopeKey, name, nil
}
