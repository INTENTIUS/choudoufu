// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package kubesweep

import (
	"context"
	"fmt"
	"slices"
)

// TypeVersioner names the apiVersion the cluster serves a typed provider
// resource's kind at, so a caller holding only the provider type and the
// object's namespace and name can build an [ObjectRef] for it. *Client is
// one.
type TypeVersioner interface {
	TypeAPIVersion(ctx context.Context, typeName string) (string, error)
}

var _ TypeVersioner = (*Client)(nil)

// TypeAPIVersion implements [TypeVersioner]: the apiVersion [Client.Kinds]
// lists typeName's kind at, the same join by group and kind the sweep
// makes. A kind served under more than one group (Event in the core group
// and in events.k8s.io) answers with the first in [Client.Kinds]' order;
// those groups serve the same stored objects, and metadata reads the same
// at every version. Answers are remembered per type for the client's life;
// an error is not.
func (c *Client) TypeAPIVersion(ctx context.Context, typeName string) (string, error) {
	c.versionsMu.Lock()
	v, ok := c.versions[typeName]
	c.versionsMu.Unlock()
	if ok {
		return v, nil
	}
	kinds, _, err := c.kinds(ctx, []string{typeName}, "")
	if err != nil {
		return "", err
	}
	for _, k := range kinds {
		if !k.Manifest && slices.Contains(k.TypeNames, typeName) {
			c.versionsMu.Lock()
			if c.versions == nil {
				c.versions = map[string]string{}
			}
			c.versions[typeName] = k.APIVersion
			c.versionsMu.Unlock()
			return k.APIVersion, nil
		}
	}
	return "", fmt.Errorf("the cluster serves no kind that %s manages", typeName)
}
