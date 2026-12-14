// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// A listing that still holds deleted objects: Cloud Asset lists an alert
// policy for days after it is deleted, so several listed policies share a
// block's display name and only some of them exist. Each candidate is read
// through the provider by its import id before the block settles
// ambiguous, and the ones the provider finds no object for are dropped.

const ambPolicy = "google_monitoring_alert_policy.rejected_ssh"

func ambPolicyID(number string) string {
	return "projects/" + gwProject + "/alertPolicies/" + number
}

// ambCloud is gwCloud with the notification channel and the given alert
// policies live.
func ambCloud(live ...string) *roundsCloud {
	c := gwCloud()
	c.objects["google_monitoring_notification_channel/"+gwChannelID] = map[string]string{"id": gwChannelID, "display_name": "app alerts", "type": "pubsub"}
	for _, n := range live {
		c.objects["google_monitoring_alert_policy/"+ambPolicyID(n)] = map[string]string{"id": ambPolicyID(n), "display_name": "app rejected ssh"}
	}
	return c
}

// ambListing lists a policy named "app rejected ssh" for each number.
func ambListing(t *testing.T, numbers ...string) *adoption.IndexVersion {
	t.Helper()
	var policies []adoption.Node
	for _, n := range numbers {
		policies = append(policies, gwPolicy(n, "app rejected ssh"))
	}
	return gwListing(t, gwObservability(policies...))
}

func ambEntry(rep views.LiveImportPairingReport, group []views.LiveImportPairingInstance) (views.LiveImportPairingInstance, bool) {
	for _, e := range group {
		if e.Address == ambPolicy {
			return e, true
		}
	}
	return views.LiveImportPairingInstance{}, false
}

func ambCandidateIDs(e views.LiveImportPairingInstance) []string {
	var ids []string
	for _, c := range e.Candidates {
		ids = append(ids, c.ID)
	}
	sort.Strings(ids)
	return ids
}

func ambPolicyReads(c *roundsCloud) int {
	n := 0
	for _, r := range c.reads {
		if strings.HasPrefix(r, "google_monitoring_alert_policy/") {
			n++
		}
	}
	return n
}

// Four listed policies of the block's display name, three of them gone:
// the one the provider finds pairs, its pair says three others were gone,
// and the report says so once.
func TestPairingCandidates_threeGoneOfFourPairsTheLiveOne(t *testing.T) {
	cloud := ambCloud("444")
	res := runGW(t, gwObservabilityConfig, ambListing(t, "111", "222", "333", "444"), cloud)
	o := gwOutcomes(res.Report)[ambPolicy]
	if o.status != "paired" || o.id != ambPolicyID("444") {
		t.Fatalf("alert policy: %+v, want paired as %s", o, ambPolicyID("444"))
	}
	if !strings.HasPrefix(o.on, "its display_name; 3 other listed objects that match are gone") {
		t.Errorf("pair's on: %q, want it to say it matched on its display_name and 3 others are gone", o.on)
	}
	if got := ambPolicyReads(cloud); got != 4 {
		t.Errorf("alert policy reads: %d (%v), want each candidate read once, the pair's read reused", got, cloud.reads)
	}
	notes := 0
	for _, n := range res.Report.Notes {
		if strings.Contains(n, "3 listed objects are gone: the listing still held them") {
			notes++
		}
	}
	if notes != 1 {
		t.Errorf("notes: %q, want one note that 3 listed objects are gone", res.Report.Notes)
	}
	gone := 0
	for _, u := range res.Report.Unclaimed {
		if strings.Contains(u.Node, "alertPolicies") && strings.Contains(u.Reason, "found no object") {
			gone++
		}
	}
	if gone != 3 {
		t.Errorf("unclaimed: %+v, want the 3 gone policies said to be gone", res.Report.Unclaimed)
	}
}

// Two of four live: ambiguous, naming the two live ones alone, each with
// its import id and the line that would pair it.
func TestPairingCandidates_twoLiveStayAmbiguousWithTheirIDs(t *testing.T) {
	res := runGW(t, gwObservabilityConfig, ambListing(t, "111", "222", "333", "444"), ambCloud("222", "444"))
	e, ok := ambEntry(res.Report, res.Report.Ambiguous)
	if !ok {
		t.Fatalf("alert policy is not ambiguous: %+v", gwOutcomes(res.Report)[ambPolicy])
	}
	want := []string{ambPolicyID("222"), ambPolicyID("444")}
	if got := ambCandidateIDs(e); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("candidates: %v, want %v", got, want)
	}
	for _, c := range e.Candidates {
		if c.ID == "" || !strings.Contains(c.Line, c.ID) {
			t.Errorf("candidate %+v: want its import id and its line", c)
		}
	}
	if !strings.HasPrefix(e.Reason, "2 listed objects match its display_name") || !strings.Contains(e.Reason, "2 other listed objects that matched are gone") || !strings.HasSuffix(e.Reason, keepLine) {
		t.Errorf("reason: %q, want the 2 live ones counted and the 2 gone ones said", e.Reason)
	}
}

// Every candidate gone: the block is unmatched, with no candidate named.
func TestPairingCandidates_allGoneIsUnmatched(t *testing.T) {
	res := runGW(t, gwObservabilityConfig, ambListing(t, "111", "222"), ambCloud())
	e, ok := ambEntry(res.Report, res.Report.Unmatched)
	if !ok {
		t.Fatalf("alert policy is not unmatched: %+v", gwOutcomes(res.Report)[ambPolicy])
	}
	if len(e.Candidates) != 0 || !strings.Contains(e.Reason, "2 listed objects match its display_name, and each is gone") {
		t.Errorf("unmatched: %+v, want no candidate and the reason that each is gone", e)
	}
}

// A read that fails for another reason than a missing object keeps its
// candidate, and the reason says the read failed.
func TestPairingCandidates_failedReadKeepsTheCandidate(t *testing.T) {
	cloud := ambCloud("111")
	res := runGWWith(t, gwObservabilityConfig, ambListing(t, "111", "222", "333"), cloud, func(p *tofu.MockProvider) {
		read := p.ReadResourceFn
		p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
			if r.PriorState.GetAttr("id").AsString() == ambPolicyID("222") {
				var diags tfdiags.Diagnostics
				return providers.ReadResourceResponse{Diagnostics: diags.Append(fmt.Errorf("permission denied"))}
			}
			return read(r)
		}
	})
	e, ok := ambEntry(res.Report, res.Report.Ambiguous)
	if !ok {
		t.Fatalf("alert policy is not ambiguous: %+v", gwOutcomes(res.Report)[ambPolicy])
	}
	want := []string{ambPolicyID("111"), ambPolicyID("222")}
	if got := ambCandidateIDs(e); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("candidates: %v, want %v", got, want)
	}
	if !strings.Contains(e.Reason, `reading "`+ambPolicyID("222")+`"`) || !strings.Contains(e.Reason, "permission denied") || !strings.Contains(e.Reason, "1 other listed object that matched is gone") {
		t.Errorf("reason: %q, want the failed read named with its error and the gone one said", e.Reason)
	}
}

// More candidates than the bound: none is read, and the block is ambiguous
// on its listing as without a provider, with the count.
func TestPairingCandidates_overTheBoundIsNotRead(t *testing.T) {
	var numbers []string
	for i := 0; i <= maxCandidateReads; i++ {
		numbers = append(numbers, fmt.Sprint(100+i))
	}
	cloud := ambCloud("100")
	res := runGW(t, gwObservabilityConfig, ambListing(t, numbers...), cloud)
	e, ok := ambEntry(res.Report, res.Report.Ambiguous)
	if !ok {
		t.Fatalf("alert policy is not ambiguous: %+v", gwOutcomes(res.Report)[ambPolicy])
	}
	if len(e.Candidates) != maxCandidateReads+1 {
		t.Errorf("candidates: %d, want all %d", len(e.Candidates), maxCandidateReads+1)
	}
	if got := ambPolicyReads(cloud); got != 0 {
		t.Errorf("alert policy reads: %v, want none", cloud.reads)
	}
	if !strings.Contains(e.Reason, fmt.Sprintf("at most %d listed candidates of one block, and %d are listed here", maxCandidateReads, maxCandidateReads+1)) {
		t.Errorf("reason: %q, want the bound and the count", e.Reason)
	}
}

// No provider to read with: ambiguous on the listing, as before.
func TestPairingCandidates_noProviderIsAsBefore(t *testing.T) {
	res := runGW(t, gwObservabilityConfig, ambListing(t, "111", "222"), nil)
	e, ok := ambEntry(res.Report, res.Report.Ambiguous)
	if !ok || len(e.Candidates) != 2 || e.Reason != "2 listed objects match its display_name, and one to one or nothing gives no pair. Keep the right one's line." {
		t.Errorf("alert policy: %+v, want ambiguous on both, with the listing's reason", e)
	}
}
