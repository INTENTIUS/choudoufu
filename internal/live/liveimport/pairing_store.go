// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// IndexChoice is the index version pairing reads, and why that one.
type IndexChoice struct {
	Version  *adoption.IndexVersion
	ScopeKey string
	Name     string
	Path     string
	// Note says which scope of the store was read, the newest version of
	// how many, and which listings of other accounts were left unread.
	Note string
}

// ChooseIndexVersion picks the version pairing reads from the filesystem
// index store at storeDir, for a root whose credentials resolve to account.
//
// storeDir is the store's root, the directory that holds index/: for a
// listing made by behold index, $XDG_DATA_HOME/behold or
// ~/.local/share/behold (BEHOLD_INDEX_DIR names the index/ directory
// itself, and the store is its parent). Versions live under
// <storeDir>/index/cloud/aws/<account>/<scope digest>/<version>.json. A
// store may hold listings of several accounts, and of one account with
// different region or type sets: only the scopes of account are read, and
// of those the newest version wins. A store holding only listings of other
// accounts is refused, naming them.
func ChooseIndexVersion(storeDir, account string) (*IndexChoice, error) {
	return ChooseListing(storeDir, substrate.AWS.Inventory(), account)
}

// ChooseListing is [ChooseIndexVersion] for a listing of any family pairing
// reads: inventory is the substrate the listing's scope declares (aws,
// kubernetes), and scopeID the scope the root's provider configuration
// resolves to (an AWS account, a Kubernetes cluster as its listing names
// it). Versions live under <storeDir>/index/cloud/<inventory>/<scopeID>/.
func ChooseListing(storeDir, inventory, scopeID string) (*IndexChoice, error) {
	return chooseListing(storeDir, inventory, scopeID, "")
}

// IndexScope is the listing -pair-out is told to read: a substrate, the
// scope id its listing names, and optionally one scope digest of that scope
// id (a store holds one scope per location set it was listed with).
type IndexScope struct {
	Inventory string
	ScopeID   string
	Digest    string
}

// ParseIndexScope reads <substrate>/<scopeId>[/<digest>], as -index-scope
// takes it.
func ParseIndexScope(s string) (IndexScope, error) {
	parts := strings.Split(s, "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" || (len(parts) == 3 && parts[2] == "") {
		return IndexScope{}, fmt.Errorf("-index-scope is <substrate>/<scope id> or <substrate>/<scope id>/<scope digest>, and %q is neither", s)
	}
	if _, ok := listingFamilyOf(parts[0]); !ok {
		return IndexScope{}, fmt.Errorf("-index-scope names substrate %q, and pairing reads a cloud listing of %s", parts[0], pairedFamilies())
	}
	out := IndexScope{Inventory: parts[0], ScopeID: parts[1]}
	if len(parts) == 3 {
		out.Digest = parts[2]
	}
	return out, nil
}

// Family is the provider family whose listing the scope names.
func (s IndexScope) Family() substrate.Substrate {
	f, _ := listingFamilyOf(s.Inventory)
	return f.family
}

// Holds is whether the scope's listing can hold provider p's objects: the
// family's own providers, and a provider whose releases it lists.
func (s IndexScope) Holds(p addrs.Provider) bool {
	f, ok := listingFamilyOf(s.Inventory)
	return ok && f.holds(p)
}

// ChooseScopedListing is [ChooseListing] for the scope -index-scope names:
// with a digest, the newest version of that one scope; without one, the
// newest version across the scope id's scopes.
func ChooseScopedListing(storeDir string, scope IndexScope) (*IndexChoice, error) {
	return chooseListing(storeDir, scope.Inventory, scope.ScopeID, scope.Digest)
}

func chooseListing(storeDir, inventory, scopeID, digest string) (*IndexChoice, error) {
	fam, ok := listingFamilyOf(inventory)
	if !ok {
		return nil, fmt.Errorf("pairing reads a cloud listing of %s, not of %q", pairedFamilies(), inventory)
	}
	noun := fam.scopeNoun
	account := scopeID
	if account == "" {
		return nil, fmt.Errorf("the %s this root's %s is not known, so no listing can be chosen", noun, fam.reach)
	}
	if _, err := os.Stat(filepath.Join(storeDir, "index")); err != nil {
		if filepath.Base(filepath.Clean(storeDir)) == "index" {
			return nil, fmt.Errorf("-index-store names the store's root, the directory that holds index/; %s is the index directory itself, so pass -index-store=%s", storeDir, filepath.Dir(filepath.Clean(storeDir)))
		}
		return nil, fmt.Errorf("%s holds no index/ directory; -index-store names the store's root, where behold index writes index/ (for behold's own store, ~/.local/share/behold or $XDG_DATA_HOME/behold)", storeDir)
	}
	scopes, err := adoption.CloudScopes(storeDir, inventory)
	if err != nil {
		return nil, err
	}
	if len(scopes) == 0 {
		return nil, fmt.Errorf("the index store %s holds no listing of %s; run behold index %s first", storeDir, fam.listingOf, inventory)
	}

	var mine []adoption.StoredScope
	others := map[string]bool{}
	for _, s := range scopes {
		if s.ScopeID == account {
			if digest != "" && filepath.Base(s.ScopeKey) != digest {
				continue
			}
			mine = append(mine, s)
		} else {
			others[s.ScopeID] = true
		}
	}
	otherList := make([]string, 0, len(others))
	for a := range others {
		otherList = append(otherList, a)
	}
	sort.Strings(otherList)
	if len(mine) == 0 && digest != "" {
		return nil, fmt.Errorf("the index store %s holds no scope %s of %s %s", storeDir, digest, noun, account)
	}
	if len(mine) == 0 {
		return nil, fmt.Errorf("the index store %s holds listings of %s %s, and this root's %s %s %s. A listing of another %s pairs nothing here; list %s %s", storeDir, noun, strings.Join(otherList, ", "), fam.reach, noun, account, noun, noun, account)
	}

	best := mine[0]
	versions := 0
	for _, s := range mine {
		versions += s.Versions
		if s.Newest > best.Newest {
			best = s
		}
	}
	path := best.Path(storeDir)
	v, err := adoption.ReadIndexVersion(path)
	if err != nil {
		return nil, err
	}
	if v.Stamp.ScopeKey != best.ScopeKey {
		return nil, fmt.Errorf("%s: its stamp names scope %s, and it is stored under %s", path, v.Stamp.ScopeKey, best.ScopeKey)
	}
	if got := v.ScopeID(); got != account {
		return nil, fmt.Errorf("%s: its scope is %s %s, and this root's %s %s %s", path, noun, got, fam.reach, noun, account)
	}

	note := fmt.Sprintf("Read %s, the newest of %d version(s) in %d scope(s) of %s %s in %s.", best.Newest, versions, len(mine), noun, account, storeDir)
	if len(otherList) > 0 {
		note += fmt.Sprintf(" Listings of other %ss (%s) were not read.", noun, strings.Join(otherList, ", "))
	}
	return &IndexChoice{Version: v, ScopeKey: best.ScopeKey, Name: best.Newest, Path: path, Note: note}, nil
}
