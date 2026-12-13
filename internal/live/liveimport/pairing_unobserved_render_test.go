// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
)

// The rounds listing with the kinds a lister cannot list on its own (a
// route needs its route table, a permission its function, a queue policy
// has no list action) tried and not observed, as a real listing reports
// them.
func roundsVersionUnobserved(t *testing.T) *adoption.IndexVersion {
	t.Helper()
	v := roundsVersion(t)
	for _, k := range []string{"AWS::EC2::Route", "AWS::Lambda::Permission", "AWS::SNS::TopicPolicy", "AWS::SQS::QueuePolicy"} {
		v.Coverage = append(v.Coverage, adoption.CoverageEntry{ListedType: k, Location: "us-east-1", Verdict: "unsupported-kind", Detail: "no list action"})
	}
	return v
}

// A block whose kind the listing tried and did not observe still pairs on
// the import id its configuration renders, confirmed by the provider's
// read, and that id wins over a logged id of another grammar. Only a block
// whose id does not render is cannot_tell.
func TestPairing_anUnobservedKindPairsFromConfiguration(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": roundsConfig + `
resource "aws_sqs_queue_policy" "from_topic" {
  queue_url = "https://sqs.us-east-1.amazonaws.com/` + pairAccount + `/orders-worker"
  policy    = "{}"
}

resource "aws_sqs_queue_policy" "unrendered" {
  queue_url = data.terraform_remote_state.other.outputs.queue_url
  policy    = "{}"
}
`})
	queueURL := "https://sqs.us-east-1.amazonaws.com/" + pairAccount + "/orders-worker"
	cloud := roundsCloudObjects()
	cloud.objects["aws_sqs_queue_policy/"+queueURL] = map[string]string{"id": queueURL, "queue_url": queueURL}
	schemas := roundsSchemas()
	schemas["aws_sqs_queue_policy"] = providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":        {Type: cty.String, Computed: true},
		"queue_url": {Type: cty.String, Required: true},
		"policy":    {Type: cty.String, Required: true},
	}}}
	p := cloud.provider()
	p.GetProviderSchemaResponse.ResourceTypes = schemas
	// A setup log names the policy by an id of another grammar.
	existing := []byte(`{"pairs":"v1"}
{"address":"aws_sqs_queue_policy.from_topic","id":"orders-worker-policy","from":"log:setup.log:7"}
`)
	var calls []string
	res, diags := PairDeclared(context.Background(), PairingRequest{
		Config: cfg, Estate: testEstate, Index: roundsVersionUnobserved(t),
		IndexScope: "cloud/aws/" + pairAccount + "/x", IndexName: "v.json", RootAccount: pairAccount,
		Providers: pairingProviders, Models: roundsModels(&calls), Schemas: schemas,
		DataResults: map[string]cty.Value{
			"data.aws_caller_identity.me": cty.ObjectVal(map[string]cty.Value{"account_id": cty.StringVal(pairAccount)}),
		},
		Live: &fakeProviders{provider: p}, PairsPath: "pairs.jsonl", Existing: existing,
	})
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	rep := res.Report
	paired := pairedOf(rep)
	data := "acme-data-" + pairAccount
	for address, want := range map[string]string{
		`aws_sqs_queue_policy.from_topic`:             queueURL,
		`aws_s3_bucket_versioning.data`:               data,
		`aws_s3_bucket_public_access_block.logs["a"]`: "acme-logs-a",
	} {
		if got := paired[address].ID; got != want {
			t.Errorf("%s paired %q, want %q from configuration:\n%s", address, got, want, reportText(t, rep))
		}
	}
	overruled := false
	for _, o := range rep.Overruled {
		overruled = overruled || (o.Address == "aws_sqs_queue_policy.from_topic" && o.ID == "orders-worker-policy")
	}
	if !overruled {
		t.Errorf("the logged id of another grammar is not overruled: %+v", rep.Overruled)
	}
	if !strings.Contains(string(res.File), queueURL) || strings.Contains(string(res.File), "orders-worker-policy") {
		t.Errorf("the pairs file does not carry the configuration's id alone:\n%s", res.File)
	}
	cannot := map[string]bool{}
	for _, c := range rep.CannotTell {
		cannot[c.Address] = true
	}
	if len(cannot) != 1 || !cannot["aws_sqs_queue_policy.unrendered"] {
		t.Errorf("cannot_tell = %+v, want aws_sqs_queue_policy.unrendered alone", rep.CannotTell)
	}
}
