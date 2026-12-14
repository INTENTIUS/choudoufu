// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"strings"
	"testing"
)

// gwMembersConfig adds to the walk's configuration a member granting the
// reader account use of the worker account (two paired parents: the account
// it is on by name, the member by email), and a project member that reads
// the reader account through the local keyed by account.
const gwMembersConfig = gwConfig + `
resource "google_service_account_iam_member" "act_as" {
  service_account_id = google_service_account.this["worker"].name
  role               = "roles/iam.serviceAccountUser"
  member             = local.member["reader"]
}

resource "google_project_iam_member" "reader_logs" {
  project = "example-project"
  role    = "roles/logging.logWriter"
  member  = local.member["reader"]
}
`

// A member on one account for another renders once both accounts are read,
// pairs by the provider's read, and names both as its parents; a member
// that reads the second account through a keyed local names that account
// alone, never the first one listed.
func TestPairingGoogleWalk_aMemberOfTwoAccountsNamesBoth(t *testing.T) {
	email := func(k string) string { return "app-" + k + "-1a2b@" + gwProject + ".iam.gserviceaccount.com" }
	actAs := "projects/" + gwProject + "/serviceAccounts/" + email("worker") + " roles/iam.serviceAccountUser serviceAccount:" + email("reader")
	readerLogs := gwProject + " roles/logging.logWriter serviceAccount:" + email("reader")
	cloud := gwCloud()
	cloud.objects["google_service_account_iam_member/"+actAs] = map[string]string{"id": actAs}
	cloud.objects["google_project_iam_member/"+readerLogs] = map[string]string{"id": readerLogs}

	got := gwOutcomes(runGW(t, gwMembersConfig, gwListing(t, nil), cloud).Report)
	worker, reader := `google_service_account.this["worker"]`, `google_service_account.this["reader"]`

	o := got["google_service_account_iam_member.act_as"]
	if o.status != "paired" || o.id != actAs || !strings.Contains(o.on, "beside paired "+reader+" and "+worker) {
		t.Errorf("act_as: %+v, want paired on %q beside both accounts", o, actAs)
	}
	o = got["google_project_iam_member.reader_logs"]
	if o.status != "paired" || o.id != readerLogs || !strings.Contains(o.on, "beside paired "+reader+";") {
		t.Errorf("reader_logs: %+v, want paired on %q beside the reader account alone", o, readerLogs)
	}
	o = got["google_project_iam_member.logs"]
	if !strings.Contains(o.on, "beside paired "+worker+";") {
		t.Errorf("logs: %+v, want paired beside the worker account alone", o)
	}
}
