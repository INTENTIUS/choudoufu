// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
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

// The bucket configuration's importer stores its project in another
// spelling than the create, so importing it plans a replacement: a listing
// never pairs it, and the reason is the importer ruling's own.
func TestPairingGoogleUnlisted_logBucketConfigIsNotPaired(t *testing.T) {
	got := gwOutcomes(runGW(t, gwObservabilityConfig, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"))), nil).Report)
	o := got["google_logging_project_bucket_config.default"]
	want := pkgidentity.GoogleImportRefused["google_logging_project_bucket_config"]
	if want == "" || o.status != "unmatched" || o.reason != want {
		t.Errorf("bucket config: %+v, want unmatched with the ruling's reason %q", o, want)
	}
}

// A type with no asset row whose service the listing holds objects of is
// told so, by those kinds: the listing's "*" coverage entry speaks of other
// kinds.
func TestPairingGoogleUnlisted_unrowedTypeNamesTheListedKinds(t *testing.T) {
	cfg := gwObservabilityConfig + `
resource "google_monitoring_uptime_check_config" "home" {
  display_name = "home"
  timeout      = "10s"
}
`
	got := gwOutcomes(runGW(t, cfg, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"))), nil).Report)
	o := got["google_monitoring_uptime_check_config.home"]
	if o.status != "cannot_tell" || !strings.Contains(o.reason, "The listing holds monitoring.googleapis.com objects") || strings.Contains(o.reason, "unsupported-kind") {
		t.Errorf("uptime check: %+v, want cannot_tell naming the listed monitoring kinds", o)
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

const gwChannelID = "projects/" + gwProject + "/notificationChannels/333"

// One listed channel has the block's display name: it pairs on it, and the
// pair says the listing holds no type for it.
func TestPairingGoogleUnlisted_channelPairsOnItsDisplayName(t *testing.T) {
	got := gwOutcomes(runGW(t, gwObservabilityConfig, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"))), nil).Report)
	o := got["google_monitoring_notification_channel.alerts"]
	if o.status != "paired" || o.id != gwChannelID || !strings.Contains(o.on, "the listing holds no type for it") {
		t.Errorf("channel: %+v, want paired as %s, saying the listing holds no type", o, gwChannelID)
	}
}

// Two listed channels share the display name: neither is picked.
func TestPairingGoogleUnlisted_twoChannelsOfOneDisplayNameAreAsked(t *testing.T) {
	second := gwDisplayed("monitoring.googleapis.com/NotificationChannel", "//monitoring.googleapis.com/projects/"+gwNumber+"/notificationChannels/666", "app alerts")
	res := runGW(t, gwObservabilityConfig, gwListing(t, gwObservability(gwPolicy("111", "app rejected ssh"), second)), nil)
	if o := gwOutcomes(res.Report)["google_monitoring_notification_channel.alerts"]; o.status != "ambiguous" {
		t.Fatalf("channel: %+v, want ambiguous", o)
	}
	for _, e := range res.Report.Ambiguous {
		if e.Address == "google_monitoring_notification_channel.alerts" && len(e.Candidates) != 2 {
			t.Errorf("candidates: %+v, want the two channels", e.Candidates)
		}
	}
}

// -ids compares the channel's type, which the listing does not carry, with
// the object the provider reads for the pair: the same type passes, and a
// channel of another type with the same display name is refused.
func TestPairingGoogleUnlisted_idsComparesTheChannelsType(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": gwObservabilityConfig})
	schemas := gwSchemas(cfg)
	addr := "google_monitoring_notification_channel.alerts"
	for _, tc := range []struct {
		readType string
		refused  bool
	}{{"pubsub", false}, {"email", true}} {
		pairs := `{"pairs":"v1"}` + "\n" + `{"address":` + strconv.Quote(addr) + `,"id":` + strconv.Quote(gwChannelID) + `,"from":"hand"}` + "\n"
		pf, err := ParsePairs("pairs.jsonl", strings.NewReader(pairs))
		if err != nil {
			t.Fatal(err)
		}
		cloud := &kubeCloud{schemas: schemas, live: map[string]bool{"google_monitoring_notification_channel/" + gwChannelID: true}}
		p := cloud.provider()
		readType := tc.readType
		p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
			return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
				TypeName: r.TypeName,
				State: cty.ObjectVal(map[string]cty.Value{
					"id": cty.StringVal(r.Target.ID), "display_name": cty.StringVal("app alerts"), "type": cty.StringVal(readType),
				}),
				Private: []byte(r.Target.ID),
			}}}
		}
		rat, diags := RatifyPairs(context.Background(), PairsRequest{
			Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: p}},
			Pairs:   pf,
			Plan:    googlePlanner(cfg, schemas),
			Schemas: schemas,
		})
		if diags.HasErrors() {
			t.Fatalf("RatifyPairs: %s", diags.Err())
		}
		got := resultFor(t, rat, addr)
		switch {
		case tc.refused && (got.Status != StatusRefused || !strings.Contains(got.Reason, `type = "email"`)):
			t.Errorf("read type %s: %s %q, want refused on its type", readType, got.Status, got.Reason)
		case !tc.refused && (got.Status == StatusRefused || !strings.Contains(got.Identity, `type "pubsub" matches`)):
			t.Errorf("read type %s: %s %q (identity %q), want its type compared and matching", readType, got.Status, got.Reason, got.Identity)
		}
	}
}
