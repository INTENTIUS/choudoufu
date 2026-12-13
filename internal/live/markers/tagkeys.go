// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package markers

import "sort"

// TagKeys is every tag or label key this fork writes as an ownership
// marker, sorted: tofu-estate, tofu-address and its continuations, and
// tofu-slot. It is [markerTagKeys], the list the keyspace check holds every
// surface to, so a key added there is a key every reader of this one
// removes or reports.
//
// The Kubernetes address annotation ([AddressAnnotation]) is not a tag key
// and is not in it.
func TagKeys() []string {
	keys := markerTagKeys()
	sort.Strings(keys)
	return keys
}
