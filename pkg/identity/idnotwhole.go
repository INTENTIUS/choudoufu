// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package identity

import "strings"

// IDProof says what [IDNotProvenWholeByProvider] knows about a type's `id`
// attribute as its import string. A run that takes an id from a log or from
// `show -json` takes the state's `id` attribute, so this is the check that
// decides whether that id is the one the provider imports by.
type IDProof string

const (
	// IDProofProven is a type whose provider has a table that does not
	// name it: its documented import is flat, or its page proves `id`
	// holds the whole composite string.
	IDProofProven IDProof = "proven"
	// IDProofRefused is a type its provider's table names: its page
	// documents a composite import string and nothing proves `id` holds
	// all of it. A logged id for it is refused.
	IDProofRefused IDProof = "refused"
	// IDProofNone is a type whose provider has no table. A logged id for
	// it is taken as the import id, as it was before tables were keyed by
	// provider.
	IDProofNone IDProof = "none"
)

// ProviderOfType is the provider type a resource type name implies: the
// part before its first underscore, as OpenTofu's own implied-provider rule
// reads it ("aws" for aws_s3_bucket, "google" for google_storage_bucket).
// [IDNotProvenWholeByProvider] is keyed by it.
func ProviderOfType(typeName string) string {
	if i := strings.Index(typeName, "_"); i >= 0 {
		return typeName[:i]
	}
	return typeName
}

// IDProofOf is what [IDNotProvenWholeByProvider] says of typeName's `id`
// attribute: [IDProofNone] when typeName's provider has no table,
// [IDProofRefused] when the table names it, and [IDProofProven] otherwise.
func IDProofOf(typeName string) IDProof {
	table, ok := IDNotProvenWholeByProvider[ProviderOfType(typeName)]
	if !ok {
		return IDProofNone
	}
	if _, unproven := table[typeName]; unproven {
		return IDProofRefused
	}
	return IDProofProven
}

// IDNotProvenWholeTypes is every provider's [IDNotProvenWholeByProvider]
// set in one: each resource type whose Import section documents a
// composite import string and for which no independent source proves the
// exported `id` attribute holds that whole string. Type names carry their
// provider's prefix, so the sets never overlap.
var IDNotProvenWholeTypes = idNotProvenWholeUnion(IDNotProvenWholeByProvider)

func idNotProvenWholeUnion(byProvider map[string]map[string]struct{}) map[string]struct{} {
	out := map[string]struct{}{}
	for _, types := range byProvider {
		for t := range types {
			out[t] = struct{}{}
		}
	}
	return out
}
