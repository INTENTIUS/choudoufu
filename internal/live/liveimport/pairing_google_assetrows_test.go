// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"strings"
	"testing"

	"github.com/intentius/choudoufu/pkg/adoption"
)

const gwServiceConfig = `
provider "google" {
  project = "example-project"
}

resource "google_project_service" "this" {
  for_each = toset(["iam.googleapis.com", "run.googleapis.com"])

  service = each.key
}
`

// An enabled API is listed under the project's number, and the block names
// the project by its id (here, by leaving it to the provider). The listing's
// scope spells the number as the id, so the listed service's import id is
// "<project id>/<service>", and its parts (project and service) are the
// block's: it pairs on that asset. An API the project has not enabled has
// no row, and its kind is listed, so it reads unmatched.
func TestPairingGoogleAssetRows_aServiceListedByNumberPairsByID(t *testing.T) {
	got := gwOutcomes(runGW(t, gwServiceConfig, gwListing(t, nil), nil).Report)
	o := got[`google_project_service.this["iam.googleapis.com"]`]
	if o.status != "paired" || o.id != gwProject+"/iam.googleapis.com" || !strings.Contains(o.node, "/services/iam.googleapis.com") {
		t.Errorf("enabled API: %+v, want paired on its listed service as %s/iam.googleapis.com", o, gwProject)
	}
	if o := got[`google_project_service.this["run.googleapis.com"]`]; o.status != "unmatched" {
		t.Errorf("API not enabled: %+v, want unmatched", o)
	}
}

// A second project's service of the same name is no candidate: its part
// "project" is that project's number, which this listing spells as no id,
// so it gives no import id at all.
func TestPairingGoogleAssetRows_anotherProjectsServiceIsNoCandidate(t *testing.T) {
	v := gwListing(t, func(nodes []adoption.Node) []adoption.Node {
		return append(nodes, gwNode("serviceusage.googleapis.com/Service", "global", "//serviceusage.googleapis.com/projects/999999999999/services/iam.googleapis.com"))
	})
	got := gwOutcomes(runGW(t, gwServiceConfig, v, nil).Report)
	if o := got[`google_project_service.this["iam.googleapis.com"]`]; o.status != "paired" || o.id != gwProject+"/iam.googleapis.com" {
		t.Errorf("enabled API: %+v, want paired on this project's service", o)
	}
}

const gwMetricConfig = `
provider "google" {
  project = "example-project"
}

resource "google_logging_metric" "errors" {
  name   = "app/errors"
  filter = "severity>=ERROR"
}
`

// A log-based metric is listed under the project's number, with its name
// path-escaped; its import id is "<project> <name>", the name unescaped,
// and its parts are the block's.
func TestPairingGoogleAssetRows_aMetricListedByNumberPairs(t *testing.T) {
	v := gwListing(t, func(nodes []adoption.Node) []adoption.Node {
		return append(nodes, gwNode("logging.googleapis.com/LogMetric", "global", "//logging.googleapis.com/projects/"+gwNumber+"/metrics/app%2Ferrors"))
	})
	got := gwOutcomes(runGW(t, gwMetricConfig, v, nil).Report)
	if o := got["google_logging_metric.errors"]; o.status != "paired" || o.id != gwProject+" app/errors" {
		t.Errorf("metric: %+v, want paired as %q", o, gwProject+" app/errors")
	}
}
