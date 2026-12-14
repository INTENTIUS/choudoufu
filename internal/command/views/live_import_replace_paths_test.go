// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"fmt"
	"strings"
	"testing"
)

// The text view names each replace's forcing arguments under the plan: a
// proven one as never read from the cloud, any other with its reason, and
// the planned change a value known only after the apply follows from.
func TestWriteLiveImportPlan_namesReplacePaths(t *testing.T) {
	const unknown = "the planned value is known only after the apply"
	var b strings.Builder
	writeLiveImportPlan(&b, "The root's plan", LiveImportIDsPlan{Ran: true, Replace: 2,
		Replaces: []string{"example_cluster.main", "example_provider.oidc"},
		UnreadReplacePaths: []LiveImportIDsReplacePaths{
			{Address: "example_cluster.main", Paths: []LiveImportIDsReplacePath{{Path: "access[0].bootstrap", Proven: true}}},
			{Address: "example_provider.oidc", Paths: []LiveImportIDsReplacePath{{Path: "url", Reason: unknown, FollowsFrom: []string{"example_cluster.main"}}}},
		}})
	want := "  " + fmt.Sprintf(LiveImportReplacePathsLine, 2) + ":\n" +
		"    example_cluster.main\n      access[0].bootstrap: proven, the provider never reads this argument from the cloud\n" +
		"    example_provider.oidc\n      url: " + unknown + "\n        follows from example_cluster.main\n"
	if !strings.Contains(b.String(), want) {
		t.Errorf("text lacks\n%s\nin\n%s", want, b.String())
	}

	b.Reset()
	writeLiveImportPlan(&b, "The root's plan", LiveImportIDsPlan{Ran: true})
	if strings.Contains(b.String(), "force each") {
		t.Errorf("a plan with no replace names forcing arguments:\n%s", b.String())
	}
}
