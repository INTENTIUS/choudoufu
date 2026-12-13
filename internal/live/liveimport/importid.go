// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"strings"

	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
	"github.com/intentius/choudoufu/pkg/kubesweep"
	"github.com/intentius/choudoufu/pkg/registry"
)

// How a listed index node becomes the id its Terraform type imports by. It
// is one function for live-import -adopt and for pairing (-pair-out, GitHub
// issue #2445), so the two can never translate one node differently. It
// calls no cloud itself: on aws the translation is the registry's Cloud
// Control identifier rule, and the one read it may ask for, a Cloud Control
// GetResource for a type whose list model lacks the property the id is
// built from, goes through the caller's [ModelSource].

// ModelSource reads one listed object's Cloud Control model: the read-only
// GetResource for cfnType and identifier, in region. It returns the
// resource's properties.
type ModelSource func(ctx context.Context, region, cfnType, identifier string) (map[string]any, error)

// NodeImportIDInput is what [NodeImportID] translates.
type NodeImportIDInput struct {
	// Substrate and ScopeID are the node id's first two segments
	// ([nodeSubstrate]): aws, azure, gcp or kubernetes, and the account,
	// subscription, project or cluster.
	Substrate string
	ScopeID   string
	// TFType is the Terraform type the node is imported as, and CFNType its
	// Cloud Control type on aws (the node's listed type).
	TFType  string
	CFNType string
	// Manifest is whether TFType's schema is the manifest surface
	// (markers.ManifestSurface), the one Kubernetes type that imports by
	// apiVersion and kind as well as namespace and name.
	Manifest bool
	Node     *adoption.Node
}

// NodeImportID is the Terraform import id of in.Node, or why there is none.
// models may be nil; a type whose translation needs the object's Cloud
// Control model is then refused, as -adopt refuses it.
func NodeImportID(ctx context.Context, in NodeImportIDInput, roster *registry.Roster, models ModelSource) (string, string) {
	node := in.Node
	native := node.NativeID
	if native == "" {
		return "", fmt.Sprintf("The index node %s carries no native id to import it by.", node.ID)
	}
	switch in.Substrate {
	case "aws":
		if roster == nil {
			r, err := registry.Embedded()
			if err != nil {
				return "", fmt.Sprintf("No registry roster: %s.", err)
			}
			roster = r
		}
		tr, reason := pkgidentity.CloudControlTranslation(in.TFType, in.CFNType, roster.PrimaryIdentifier(in.CFNType))
		if tr == nil {
			return "", fmt.Sprintf("There is no translation from %s's Cloud Control identifier to %s's import id: %s.", in.CFNType, in.TFType, reason)
		}
		if tr.NeedsAccount() {
			tr = tr.WithAccount(in.ScopeID)
		}
		props := node.Attrs
		if tr.WantsModel(native, props) {
			if models == nil {
				return "", fmt.Sprintf("%s's import id needs the %s property of the object's Cloud Control model, which the index node does not carry.", in.TFType, tr.ModelProperty())
			}
			model, err := models(ctx, node.Location, in.CFNType, native)
			if err != nil {
				return "", fmt.Sprintf("%s's import id needs the %s property of the object's Cloud Control model, and reading the model failed: %s.", in.TFType, tr.ModelProperty(), err)
			}
			props = model
		}
		id, ok := tr.Translate(native, props)
		if !ok {
			return "", fmt.Sprintf("The Cloud Control identifier %q does not translate to %s.", native, tr.Describe())
		}
		return id, ""
	case "gcp":
		id, ok := pkgidentity.GoogleAssetImportID(in.TFType, native)
		if !ok && in.Manifest {
			// A type with no Asset row, joined to this asset because its
			// name is the import id the configuration renders: the
			// asset's path is the id.
			if _, rowed := pkgidentity.GoogleAssetImports[in.TFType]; !rowed {
				if rest, cut := strings.CutPrefix(native, "//"); cut {
					if _, path, found := strings.Cut(rest, "/"); found {
						return path, ""
					}
				}
			}
		}
		if !ok {
			return "", fmt.Sprintf("The Asset name %q does not give a %s import id: the type has no Asset row, or the name has another service or shape.", native, in.TFType)
		}
		return id, ""
	case "azure":
		// The import id the lister emitted, in the provider's spelling (a
		// role assignment's roleAssignments where the table spells
		// RoleAssignments); else the ARM id as the inventory returned it,
		// never a lowercased copy.
		if id := listedImportID(node); id != "" {
			return id, ""
		}
		return native, ""
	case "kubernetes":
		if in.Manifest {
			apiVersion, kind := splitKubernetesListedType(node.ListedType)
			ns, name, found := strings.Cut(native, "/")
			if !found {
				ns, name = "", native
			}
			return kubesweep.ManifestImportID(apiVersion, kind, ns, name), ""
		}
		return native, ""
	case "cloudflare":
		// The lister emits the import id per kind; a kind whose id needs
		// what only the configuration says (an Access application is zone-
		// or account-scoped by the block that made it) carries none, and
		// pairing renders it from the matching block.
		if id := listedImportID(node); id != "" {
			return id, ""
		}
		return "", fmt.Sprintf("The listing carries no import id for %s %s; its import id renders from the configuration of a block that matches it.", node.ListedType, native)
	}
	return "", fmt.Sprintf("choudoufu does not adopt from substrate %q.", in.Substrate)
}
