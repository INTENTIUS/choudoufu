// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

// Item J of the cold-start walk: a generated value read back out of the
// paired objects that hold it. The password is an SSM parameter's whole
// value; the random_id is the tail of a bucket name.

const recoveredConfig = `
resource "random_password" "signing" {
  length  = 12
  special = false
}

resource "aws_ssm_parameter" "signing" {
  name  = "/acme/signing"
  type  = "SecureString"
  value = random_password.signing.result
}

resource "random_id" "suffix" {
  byte_length = 4
}

resource "aws_s3_bucket" "uploads" {
  bucket = "acme-uploads-${random_id.suffix.hex}"
}
`

const recoveredSecret = "Zq7Rk2mW9xTb"

func recoveredCloud(value string) *idsCloud {
	cloud := &idsCloud{}
	cloud.put("aws_s3_bucket", liveBucket("acme-uploads-3a7a8ef5", nil))
	cloud.put("aws_ssm_parameter", cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("/acme/signing"), "name": cty.StringVal("/acme/signing"),
		"type": cty.StringVal("SecureString"), "value": cty.StringVal(value),
	}))
	// The provider's import sets the value and length, and special to its
	// default, whatever the configuration says.
	cloud.put("random_password", cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal(value), "result": cty.StringVal(value),
		"length": cty.NumberIntVal(int64(len(value))), "special": cty.True,
	}))
	cloud.put("random_id", cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("OnqO9Q"), "byte_length": cty.NumberIntVal(4)}))
	return cloud
}

func ratifyRecovered(t *testing.T, cloud *idsCloud) *PairsRatification {
	t.Helper()
	cfg := loadIDsConfig(t, map[string]string{"main.tf": recoveredConfig})
	pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+
		`{"address":"aws_ssm_parameter.signing","id":"/acme/signing","from":"hand"}`+"\n"+
		`{"address":"aws_s3_bucket.uploads","id":"acme-uploads-3a7a8ef5","from":"hand"}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	rat, diags := RatifyPairs(context.Background(), PairsRequest{
		Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: cloud.provider()}},
		Pairs:   pf, Plan: idsPlanner(cfg), Imports: true,
	})
	if diags.HasErrors() || rat == nil {
		t.Fatalf("RatifyPairs: %v", diags.Err())
	}
	return rat
}

func derivedFor(rat *PairsRatification, addr string) (GeneratedDerivation, bool) {
	for _, g := range rat.Derived {
		if g.Addr.String() == addr {
			return g, true
		}
	}
	return GeneratedDerivation{}, false
}

func TestRecovered_bothValuesAreReadBackAndImported(t *testing.T) {
	for _, env := range liveLogVariables {
		t.Setenv(env, "")
	}
	rat := ratifyRecovered(t, recoveredCloud(recoveredSecret))

	id, ok := derivedFor(rat, "random_id.suffix")
	if !ok || id.Error != "" || id.ID != "OnqO9Q" || id.Secret || id.FoundInText() != "aws_s3_bucket.uploads.bucket" {
		t.Errorf("random_id = %+v", id)
	}
	pw, ok := derivedFor(rat, "random_password.signing")
	if !ok || pw.Error != "" || pw.ID != recoveredSecret || !pw.Secret || pw.Variable != "import_random_password_signing" || pw.FoundInText() != "aws_ssm_parameter.signing.value" {
		t.Errorf("random_password = %+v", pw)
	}

	// The import's special = true is the configuration's false: the
	// password has no special character in it.
	if live := rat.reads["random_password.signing"]; live == cty.NilVal || !live.GetAttr("special").RawEquals(cty.False) {
		t.Errorf("random_password held as %#v, want special = false", live)
	}

	blocks, _ := rat.ImportBlocks()
	file := string(RenderImportBlocks("pairs.jsonl", blocks))
	for _, want := range []string{
		"to = random_password.signing\n  id = var.import_random_password_signing\n",
		"to = random_id.suffix\n  id = \"OnqO9Q\"\n",
		`variable "import_random_password_signing" {`,
		"The value of random_password.signing. It is in aws_ssm_parameter.signing.value.",
	} {
		if !strings.Contains(file, want) {
			t.Errorf("imports file lacks %q:\n%s", want, file)
		}
	}

	doc := rat.Document(false, nil)
	doc.LiveValues = LiveValuesView(rat.DerivedValues())
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"imports file": file, "report": string(raw)} {
		if strings.Contains(text, recoveredSecret) {
			t.Errorf("the %s holds the secret", name)
		}
	}
	for _, want := range []string{
		`{"address":"random_password.signing","found_in":{"address":"aws_ssm_parameter.signing","attribute":"value"},"secret":true,"import_id_variable":"import_random_password_signing"}`,
		`{"address":"random_id.suffix","found_in":{"address":"aws_s3_bucket.uploads","attribute":"bucket"},"secret":false,"import_id":"OnqO9Q"}`,
		`{"variable":"import_random_password_signing","address":"aws_ssm_parameter.signing","attribute":"value","read":"returned"}`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("report lacks %s:\n%s", want, raw)
		}
	}

	if g, ok := rat.DerivedVariable("import_random_password_signing"); !ok || g.ID != recoveredSecret {
		t.Errorf("DerivedVariable = %+v, %v", g, ok)
	}
}

func TestRecovered_noSecretWithALogSet(t *testing.T) {
	t.Setenv("TF_LOG", "trace")
	rat := ratifyRecovered(t, recoveredCloud(recoveredSecret))
	pw, _ := derivedFor(rat, "random_password.signing")
	if pw.ID != "" || pw.Variable != "" || !strings.Contains(pw.Error, "TF_LOG is set") {
		t.Errorf("random_password = %+v", pw)
	}
	for _, r := range rat.Results {
		if r.Pair.Addr.String() == "random_password.signing" {
			t.Errorf("a pair was made for it: %+v", r.Pair.From)
		}
	}
}

func TestRecovered_aValueThatDoesNotFitDerivesNothing(t *testing.T) {
	for _, env := range liveLogVariables {
		t.Setenv(env, "")
	}
	rat := ratifyRecovered(t, recoveredCloud("short"))
	pw, _ := derivedFor(rat, "random_password.signing")
	if pw.ID != "" || !strings.Contains(pw.Error, "does not fit <random_password.signing.result>") {
		t.Errorf("random_password = %+v", pw)
	}
}

// A log logs a generated value's id, and that id is not its value: a
// random_password logs id "none". An old pairs file holding such a line from
// a log or show -json gets no import block for it; the value is read back
// out of the resource that holds it exactly as with no log. A hand line is
// the person's decision and is not this test's business.
func TestRecovered_aLoggedGeneratedValueIsNeverAPair(t *testing.T) {
	for _, env := range liveLogVariables {
		t.Setenv(env, "")
	}
	for _, from := range []string{"log:ci.log:3", "show-json:show.json"} {
		t.Run(from, func(t *testing.T) {
			cfg := loadIDsConfig(t, map[string]string{"main.tf": recoveredConfig})
			pf, err := ParsePairs("pairs.jsonl", strings.NewReader(`{"pairs":"v1"}`+"\n"+
				`{"address":"aws_ssm_parameter.signing","id":"/acme/signing","from":"hand"}`+"\n"+
				`{"address":"aws_s3_bucket.uploads","id":"acme-uploads-3a7a8ef5","from":"hand"}`+"\n"+
				`{"address":"random_password.signing","id":"none","from":"`+from+`"}`+"\n"))
			if err != nil {
				t.Fatal(err)
			}
			rat, diags := RatifyPairs(context.Background(), PairsRequest{
				Request: Request{Estate: testEstate, Config: cfg, Providers: &fakeProviders{provider: recoveredCloud(recoveredSecret).provider()}},
				Pairs:   pf, Plan: idsPlanner(cfg), Imports: true,
			})
			if diags.HasErrors() || rat == nil {
				t.Fatalf("RatifyPairs: %v", diags.Err())
			}
			refused := false
			for _, r := range rat.Results {
				if r.Pair.Address == "random_password.signing" && r.Pair.ID == "none" {
					refused = r.Status == StatusRefused && strings.Contains(r.Reason, "value terraform generated")
				}
			}
			if !refused {
				t.Errorf("the logged random_password pair was not refused: %+v", rat.Results)
			}
			pw, ok := derivedFor(rat, "random_password.signing")
			if !ok || pw.Error != "" || pw.ID != recoveredSecret || pw.FoundInText() != "aws_ssm_parameter.signing.value" {
				t.Errorf("random_password is not recovered as with no log: %+v", pw)
			}
			blocks, _ := rat.ImportBlocks()
			file := string(RenderImportBlocks("pairs.jsonl", blocks))
			if strings.Contains(file, `id = "none"`) {
				t.Errorf("an import block takes the logged id:\n%s", file)
			}
			if !strings.Contains(file, "to = random_password.signing\n  id = var.import_random_password_signing\n") {
				t.Errorf("the recovered import block is missing:\n%s", file)
			}
		})
	}
}
