// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package substrate

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

// cloudflareKindsJSON is the join from a Cloudflare listing's listed types
// to the provider's resource types, per provider major
// (cloudflare-kinds.json). It is vendored from chant's lister table rather
// than read off a listing: a listing names the API's kinds and no provider,
// the provider renamed its types between majors (v4's cloudflare_record is
// v5's cloudflare_dns_record), and which major a configuration means is the
// configuration's to say, so the join belongs to the side that reads the
// configuration.
//
//go:embed cloudflare-kinds.json
var cloudflareKindsJSON []byte

// CloudflareKind is one listed kind and what pairing knows of it.
type CloudflareKind struct {
	ListedType string `json:"listedType"`
	// Terraform is the resource type the kind's objects are, by provider
	// major ("5").
	Terraform map[string]string `json:"terraform"`
	// ImportID are the import id's forms, in order: the first whose
	// variables all have values renders. {account} is the listing's
	// account, {id} the listed object's id, any other {name} the block's
	// argument of that name.
	ImportID []string `json:"importId"`
	// Parent is the argument naming the object this kind lists under, and
	// that object's listed type.
	Parent *CloudflareParent `json:"parent,omitempty"`
	// Attrs maps a Terraform attribute to the listed property holding it;
	// "@native" is the listed object's native id.
	Attrs map[string]string `json:"attrs"`
	// Match is compared, all of it, with each listed object; Tiebreak
	// only when Match leaves more than one.
	Match    []string `json:"match"`
	Tiebreak []string `json:"tiebreak,omitempty"`
	Measured bool     `json:"measured"`
}

// CloudflareParent is a kind's parent argument.
type CloudflareParent struct {
	Arg        string `json:"arg"`
	ListedType string `json:"listedType"`
}

type cloudflareKinds struct {
	Provider string            `json:"provider"`
	Measured map[string]string `json:"measured"`
	Kinds    []CloudflareKind  `json:"kinds"`
}

var cloudflareTable = func() cloudflareKinds {
	var t cloudflareKinds
	if err := json.Unmarshal(cloudflareKindsJSON, &t); err != nil {
		panic(fmt.Sprintf("cloudflare-kinds.json: %s", err))
	}
	return t
}()

// CloudflareProviderSource is the provider the join is for.
func CloudflareProviderSource() string { return cloudflareTable.Provider }

// CloudflareMajors are the provider majors the join is measured for, with
// the version each was measured at, sorted.
func CloudflareMajors() (majors []int, measuredAt map[int]string) {
	measuredAt = map[int]string{}
	for k, v := range cloudflareTable.Measured {
		m, err := strconv.Atoi(k)
		if err != nil {
			continue
		}
		majors = append(majors, m)
		measuredAt[m] = v
	}
	sort.Ints(majors)
	return majors, measuredAt
}

// CloudflareKindForType is the listed kind whose objects resource type
// typeName is at provider major, or false.
func CloudflareKindForType(major int, typeName string) (CloudflareKind, bool) {
	key := strconv.Itoa(major)
	for _, k := range cloudflareTable.Kinds {
		if k.Terraform[key] == typeName {
			return k, true
		}
	}
	return CloudflareKind{}, false
}

// CloudflareKindOf is the kind of a listed type, or false.
func CloudflareKindOf(listedType string) (CloudflareKind, bool) {
	for _, k := range cloudflareTable.Kinds {
		if k.ListedType == listedType {
			return k, true
		}
	}
	return CloudflareKind{}, false
}

// CloudflareKinds is every kind, in the table's order.
func CloudflareKinds() []CloudflareKind {
	return append([]CloudflareKind(nil), cloudflareTable.Kinds...)
}
