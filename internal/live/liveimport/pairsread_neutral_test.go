// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"reflect"
	"testing"
)

// The log reader knows no provider: a line names an address and the
// state's id, whoever serves the type. A type with no id attribute logs no
// [id=...] and gives no pair.
func TestReadPairsFromLog_anyProvider(t *testing.T) {
	log := `
2026-12-01T10:00:00Z kubernetes_namespace_v1.app: Refreshing state... [id=app]
2026-12-01T10:00:01Z helm_release.ingress: Refreshing state... [id=ingress-nginx]
2026-12-01T10:00:01Z kubernetes_manifest.crd: Refreshing state...
azurerm_resource_group.main: Creation complete after 2s [id=/subscriptions/0000/resourceGroups/rg-app]
module.pubsub.google_pubsub_topic.jobs["a"]: Modifications complete after 1s [id=projects/p-1/topics/jobs-a]
`
	r, err := ReadPairsFile("ci.log", []byte(log))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range r.Pairs {
		got[p.Address] = p.ID
	}
	want := map[string]string{
		"kubernetes_namespace_v1.app":                 "app",
		"helm_release.ingress":                        "ingress-nginx",
		"azurerm_resource_group.main":                 "/subscriptions/0000/resourceGroups/rg-app",
		`module.pubsub.google_pubsub_topic.jobs["a"]`: "projects/p-1/topics/jobs-a",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pairs = %v, want %v", got, want)
	}
}
