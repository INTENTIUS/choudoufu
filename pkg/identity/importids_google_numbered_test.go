// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package identity

import "testing"

// A row whose Asset names the project by number gives an import ID only
// once a caller has spelled that part as the project's id; a path-escaped
// part is read unescaped.
func TestGoogleAssetImportID_numberedProjectAndEscapedName(t *testing.T) {
	for _, c := range []struct {
		typ, asset, want string
		ok               bool
	}{
		{"google_project_service", "//serviceusage.googleapis.com/projects/example-project/services/iam.googleapis.com", "example-project/iam.googleapis.com", true},
		{"google_project_service", "//serviceusage.googleapis.com/projects/123456789012/services/iam.googleapis.com", "", false},
		{"google_logging_metric", "//logging.googleapis.com/projects/example-project/metrics/app%2Ferrors", "example-project app/errors", true},
		{"google_logging_metric", "//logging.googleapis.com/projects/123456789012/metrics/errors", "", false},
	} {
		got, ok := GoogleAssetImportID(c.typ, c.asset)
		if got != c.want || ok != c.ok {
			t.Errorf("GoogleAssetImportID(%s, %s) = %q, %v; want %q, %v", c.typ, c.asset, got, ok, c.want, c.ok)
		}
	}
	vals, ok := GoogleAssetImportValues("google_logging_metric", "//logging.googleapis.com/projects/example-project/metrics/app%2Ferrors")
	if !ok || vals["project"] != "example-project" || vals["name"] != "app/errors" {
		t.Errorf("GoogleAssetImportValues = %v, %v", vals, ok)
	}
}
