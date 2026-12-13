// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"

	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
)

// GitHub issue #2463: the not-proven-id table is keyed by provider, and AWS
// is the one provider with a table. Each family below names one type whose
// documented import is composite and one plain type. An AWS type the table
// names is refused from a log as before; an AWS type it does not name is
// proven; every type of a provider with no table is accepted and reported
// with id_proof "none".
var idProofCases = []struct {
	family, typeName, id string
	want                 pkgidentity.IDProof
}{
	{"aws", "aws_cloudwatch_log_stream", "/app:s1", pkgidentity.IDProofRefused},
	{"aws", "aws_s3_bucket", "acme-logs", pkgidentity.IDProofProven},
	{"google", "google_project_iam_member", "example-project roles/viewer allUsers", pkgidentity.IDProofNone},
	{"google", "google_storage_bucket", "acme-logs", pkgidentity.IDProofNone},
	{"azure", "azurerm_role_assignment", "/subscriptions/00000000-0000-0000-0000-000000000000/providers/Microsoft.Authorization/roleAssignments/00000000-0000-0000-0000-000000000000|00000000-0000-0000-0000-000000000000", pkgidentity.IDProofNone},
	{"azure", "azurerm_resource_group", "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/acme", pkgidentity.IDProofNone},
	{"kubernetes", "kubernetes_config_map", "default/acme", pkgidentity.IDProofNone},
	{"kubernetes", "kubernetes_namespace", "acme", pkgidentity.IDProofNone},
	{"cloudflare", "cloudflare_dns_record", "00000000000000000000000000000000/00000000000000000000000000000001", pkgidentity.IDProofNone},
	{"cloudflare", "cloudflare_zone", "00000000000000000000000000000000", pkgidentity.IDProofNone},
}

func idProofPairs(t *testing.T, from string) []Pair {
	t.Helper()
	var b strings.Builder
	b.WriteString(`{"pairs":"v1"}` + "\n")
	for _, c := range idProofCases {
		b.WriteString(`{"address":"` + c.typeName + `.x","id":` + jsonString(c.id) + `,"from":"` + from + `"}` + "\n")
	}
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return pf.Pairs
}

func TestLoggedIDProofPerProviderFamily(t *testing.T) {
	if len(pkgidentity.IDNotProvenWholeByProvider) != 1 {
		t.Fatalf("IDNotProvenWholeByProvider has tables for %d providers; this test pins AWS as the only one", len(pkgidentity.IDNotProvenWholeByProvider))
	}
	for i, p := range idProofPairs(t, "log:ci.log:7") {
		c := idProofCases[i]
		got := loggedIDProof(p, c.typeName)
		if got != c.want {
			t.Errorf("%s (%s): id_proof %q, want %q", c.typeName, c.family, got, c.want)
		}
		refused := unprovenLoggedID(p, c.typeName) != ""
		if refused != (c.want == pkgidentity.IDProofRefused) {
			t.Errorf("%s (%s): refused from a log = %v, want %v", c.typeName, c.family, refused, !refused)
		}
	}
	// A hand line is the person's decision: no table is consulted and no
	// id_proof is reported.
	for i, p := range idProofPairs(t, "hand") {
		c := idProofCases[i]
		if got := loggedIDProof(p, c.typeName); got != "" {
			t.Errorf("%s by hand: id_proof %q, want none reported", c.typeName, got)
		}
		if why := unprovenLoggedID(p, c.typeName); why != "" {
			t.Errorf("%s by hand: refused: %s", c.typeName, why)
		}
	}
}

// The gate refuses the AWS composite type from a log before reading
// anything, exactly as before the table was keyed by provider.
func TestPairOneRefusesALoggedAWSCompositeID(t *testing.T) {
	p := idProofPairs(t, "log:ci.log:7")[0]
	res := &PairResult{Pair: p, TypeName: idProofCases[0].typeName}
	if h := pairOne(context.Background(), PairsRequest{}, nil, res, DeclaredCheck{Verdict: Declared}); h != nil {
		t.Fatalf("pairOne held %s", p.Address)
	}
	if res.Status != StatusRefused || !strings.Contains(res.Reason, "nothing proves that for aws_cloudwatch_log_stream it is the whole id") {
		t.Errorf("status %s, reason %q; want the logged-id refusal", res.Status, res.Reason)
	}
}

// The -ids document carries the same value on each entry, and leaves it off
// a hand line's entry.
func TestIDsDocumentCarriesIDProof(t *testing.T) {
	var results []PairResult
	for i, p := range idProofPairs(t, "show-json:show.json") {
		results = append(results, PairResult{Pair: p, TypeName: idProofCases[i].typeName, Status: StatusVerified})
	}
	hand := idProofPairs(t, "hand")[0]
	results = append(results, PairResult{Pair: hand, TypeName: idProofCases[0].typeName, Status: StatusVerified})

	doc := (&PairsRatification{Results: results}).Document(false, nil)
	for i, c := range idProofCases {
		if got := doc.Entries[i].IDProof; got != string(c.want) {
			t.Errorf("%s entry: id_proof %q, want %q", c.typeName, got, c.want)
		}
	}
	if got := doc.Entries[len(idProofCases)].IDProof; got != "" {
		t.Errorf("hand entry: id_proof %q, want it omitted", got)
	}
}
