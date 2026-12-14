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

// The observability folder of the Google walk: a log bucket configuration
// over the project's _Default bucket, a notification channel and an alert
// policy, whose names the Monitoring API gives.
const gwObservabilityConfig = `
provider "google" {
  project = "example-project"
}

variable "project" {
  default = "example-project"
}

resource "google_logging_project_bucket_config" "default" {
  project        = var.project
  location       = "global"
  bucket_id      = "_Default"
  retention_days = 30
}

resource "google_monitoring_alert_policy" "rejected_ssh" {
  display_name = "app rejected ssh"
  combiner     = "OR"
}

resource "google_monitoring_notification_channel" "alerts" {
  display_name = "app alerts"
  type         = "pubsub"
}
`

func gwDisplayed(listedType, native, displayName string) adoption.Node {
	n := gwNode(listedType, "global", native)
	n.Attrs["displayName"] = displayName
	return n
}

func gwPolicy(number, displayName string) adoption.Node {
	return gwDisplayed("monitoring.googleapis.com/AlertPolicy", "//monitoring.googleapis.com/projects/"+gwNumber+"/alertPolicies/"+number, displayName)
}

// gwObservability is the walk's listing with the project's two log buckets,
// a sink, one channel and the given alert policies, every one named by the
// project's number as Cloud Asset names them.
func gwObservability(policies ...adoption.Node) func([]adoption.Node) []adoption.Node {
	return func(nodes []adoption.Node) []adoption.Node {
		nodes = append(nodes,
			gwDisplayed("logging.googleapis.com/LogBucket", "//logging.googleapis.com/projects/"+gwNumber+"/locations/global/buckets/_Default", "_Default"),
			gwDisplayed("logging.googleapis.com/LogBucket", "//logging.googleapis.com/projects/"+gwNumber+"/locations/global/buckets/_Required", "_Required"),
			gwDisplayed("logging.googleapis.com/LogSink", "//logging.googleapis.com/projects/"+gwNumber+"/sinks/app-errors", "app-errors"),
			// A channel with the policy's display name is a row of another
			// listed type, and never the policy's candidate.
			gwDisplayed("monitoring.googleapis.com/NotificationChannel", "//monitoring.googleapis.com/projects/"+gwNumber+"/notificationChannels/222", "app rejected ssh"),
			gwDisplayed("monitoring.googleapis.com/NotificationChannel", "//monitoring.googleapis.com/projects/"+gwNumber+"/notificationChannels/333", "app alerts"),
		)
		return append(nodes, policies...)
	}
}

// The bucket configuration's import id renders from its project, location
// and bucket_id; the listing names the bucket by the project's number,
// spelled as the project's id, so it pairs on that bucket with the import
// id its importer reads.
func TestPairingGoogleUnlisted_logBucketConfigPairsOnItsParts(t *testing.T) {
	got := gwOutcomes(runGW(t, gwObservabilityConfig, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"))), nil).Report)
	o := got["google_logging_project_bucket_config.default"]
	want := "projects/" + gwProject + "/locations/global/buckets/_Default"
	if o.status != "paired" || o.id != want || !strings.HasSuffix(o.node, "/buckets/_Default") {
		t.Errorf("bucket config: %+v, want paired on _Default as %s", o, want)
	}
}

// One listed alert policy has the block's display name: it pairs, with the
// listed name spelled with the project's id as its import id.
func TestPairingGoogleUnlisted_alertPolicyPairsOnItsDisplayName(t *testing.T) {
	got := gwOutcomes(runGW(t, gwObservabilityConfig, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"), gwPolicy("444", "app other"))), nil).Report)
	o := got["google_monitoring_alert_policy.rejected_ssh"]
	want := "projects/" + gwProject + "/alertPolicies/111"
	if o.status != "paired" || o.id != want {
		t.Errorf("alert policy: %+v, want paired as %s", o, want)
	}
}

// Two listed alert policies share the display name: neither is picked, and
// both are named as candidates.
func TestPairingGoogleUnlisted_twoPoliciesOfOneDisplayNameAreAsked(t *testing.T) {
	res := runGW(t, gwObservabilityConfig, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"), gwPolicy("555", "app rejected ssh"))), nil)
	got := gwOutcomes(res.Report)
	if o := got["google_monitoring_alert_policy.rejected_ssh"]; o.status != "ambiguous" {
		t.Fatalf("alert policy: %+v, want ambiguous", o)
	}
	for _, e := range res.Report.Ambiguous {
		if e.Address != "google_monitoring_alert_policy.rejected_ssh" {
			continue
		}
		if len(e.Candidates) != 2 {
			t.Errorf("candidates: %+v, want the two policies", e.Candidates)
		}
		for _, c := range e.Candidates {
			if !strings.Contains(c.Node, "alertPolicies") {
				t.Errorf("candidate %+v is not an alert policy", c)
			}
		}
	}
}

// A block that names another project is matched with no policy of this
// project, whatever its display name.
func TestPairingGoogleUnlisted_alertPolicyInAnotherProjectIsNoMatch(t *testing.T) {
	cfg := strings.Replace(gwObservabilityConfig, `display_name = "app rejected ssh"`, "project      = \"other-project\"\n  display_name = \"app rejected ssh\"", 1)
	got := gwOutcomes(runGW(t, cfg, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"))), nil).Report)
	if o := got["google_monitoring_alert_policy.rejected_ssh"]; o.status == "paired" {
		t.Errorf("alert policy in another project: %+v, want no pair", o)
	}
}

// A notification channel's row carries its display name and no type, so
// it is matched on neither and stays unpaired.
func TestPairingGoogleUnlisted_channelIsNotPairedOnDisplayNameAlone(t *testing.T) {
	got := gwOutcomes(runGW(t, gwObservabilityConfig, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"))), nil).Report)
	if o := got["google_monitoring_notification_channel.alerts"]; o.status == "paired" {
		t.Errorf("channel: %+v, want unpaired", o)
	}
}
