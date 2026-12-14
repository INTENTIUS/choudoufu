// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/addrs"
)

// The cold-start walk's shape: a for_each'd block names its namespace from
// another estate's published outputs through a local. Its id waits for the
// data source the local reads; a block that reads none waits for nothing.
func TestDataWaitReason_followsLocals(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
data "terraform_estate_outputs" "platform" {
  estate = "platform"
  names  = ["namespaces"]
}

locals {
  platform = data.terraform_estate_outputs.platform.values
  apps     = toset(["orders", "shipments"])
}

resource "kubernetes_role_binding_v1" "deployer" {
  for_each = local.apps
  metadata {
    name      = "deployer"
    namespace = local.platform.namespaces[each.key]
  }
}

resource "kubernetes_cluster_role_v1" "deployer" {
  metadata {
    name = "deployer"
  }
}
`})
	waits := map[string]string{"data.terraform_estate_outputs.platform": "Its import id waits for platform's output namespaces to be published."}
	bound := cfg.Module.ManagedResources["kubernetes_role_binding_v1.deployer"]
	if got := dataWaitReason(cfg, bound, waits); !strings.Contains(got, "waits for platform's output namespaces") {
		t.Errorf("role binding: reason = %q", got)
	}
	free := cfg.Module.ManagedResources["kubernetes_cluster_role_v1.deployer"]
	if got := dataWaitReason(cfg, free, waits); got != "" {
		t.Errorf("cluster role reads no output, reason = %q", got)
	}
	if got := dataSourcesReached(cfg.Module, bound); len(got) != 1 || got[0].Mode != addrs.DataResourceMode || got[0].Name != "platform" {
		t.Errorf("reached = %v", got)
	}
}
