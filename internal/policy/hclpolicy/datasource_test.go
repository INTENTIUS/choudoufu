// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

// core::getdatasource in a plan check (GitHub issue #2497). The policies are
// the examples on the function's reference page (docGetDataSource); the
// reader stands in for the provider the command layer reads through. Where
// the page is silent the expected result is the fail-closed choice recorded
// on issue2497.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/lang/marks"
	"github.com/intentius/choudoufu/internal/policy"
)

// fakeReader answers every call with result, or err, and records the
// requests it was given.
type fakeReader struct {
	result cty.Value
	err    error
	block  bool // wait for the context to end
	got    []DataSourceRequest
}

func (r *fakeReader) ReadDataSource(ctx context.Context, req DataSourceRequest) (cty.Value, error) {
	r.got = append(r.got, req)
	if r.block {
		<-ctx.Done()
		return cty.NilVal, ctx.Err()
	}
	return r.result, r.err
}

// runWith evaluates one policy file with core::getdatasource answered by r.
func runWith(t *testing.T, ctx context.Context, r DataSourceReader, src string, plan []byte) (*policy.Result, error) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "p.policy.hcl")
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := policy.DecodePlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	return NewWithDataSources(r).Evaluate(ctx, &policy.Input{Dir: dir, Files: []string{p}, PlanJSON: plan, Plan: doc})
}

// Source: docGetDataSource, "Retrieve a Lambda function by name".
const lambdaExample = `
locals {
  function = core::getdatasource("aws_lambda_function", {
    function_name = "example-function"
  })
}

resource_policy "aws_lambda_permission" "function_exists" {
  enforce {
    condition     = local.function != null
    error_message = "Lambda function 'example-function' must exist before creating permissions."
  }
}
`

// Source: docGetDataSource, "Retrieve an AMI by filter".
const amiExample = `
locals {
  amazon_linux_ami = core::getdatasource("aws_ami", {
    most_recent = true
    owners      = ["amazon"]
    filter      = [
      {
        name   = "name"
        values = ["amzn2-ami-hvm-*-x86_64-gp2"]
      },
      {
        name   = "virtualization-type"
        values = ["hvm"]
      }
    ]
  })
}

resource_policy "aws_instance" "approved_ami" {
  enforce {
    condition     = attrs.ami == local.amazon_linux_ami.id
    error_message = "Instance must use the approved Amazon Linux 2 AMI: ${local.amazon_linux_ami.id}"
  }
}
`

// Source: docGetDataSource, "Use with conditional logic".
const kmsTryExample = `
locals {
  # Try to retrieve a KMS key
  kms_key = core::try(
    core::getdatasource("aws_kms_key", {
      key_id = "alias/my-key"
    }),
    null
  )
  has_kms_key = local.kms_key != null
}

resource_policy "aws_ebs_volume" "encryption_check" {
  enforce {
    condition     = attrs.encrypted == true
    error_message = "EBS volumes must be encrypted."
  }

  enforce {
    condition     = !local.has_kms_key || attrs.kms_key_id == local.kms_key.id
    error_message = "EBS volumes must use the organization's KMS key when available."
  }
}
`

func TestGetDataSourceRunsWithAReader(t *testing.T) {
	// Source: docGetDataSource: "Terraform policy passes the data source
	// configuration to the provider, and returns a matching data source
	// object." The reader gets the type, the configuration as written,
	// and the provider the policy block's required_providers names for
	// the type's prefix.
	r := &fakeReader{result: cty.ObjectVal(map[string]cty.Value{
		"function_name": cty.StringVal("example-function"),
		"arn":           cty.StringVal("arn:aws:lambda:us-east-1:123456789012:function:example-function"),
	})}
	plan := planJSON(t,
		create("aws_lambda_permission.a", "aws_lambda_permission", map[string]any{"statement_id": "a"}),
		create("aws_lambda_permission.b", "aws_lambda_permission", map[string]any{"statement_id": "b"}),
	)
	res, err := runWith(t, context.Background(), r, awsProviders+lambdaExample, plan)
	if err != nil {
		t.Fatalf("%s: unexpected error: %s", docGetDataSource, err)
	}
	counts(t, res, 0, 0)
	// A file-level local is evaluated once, so two matched resources read
	// once.
	if len(r.got) != 1 {
		t.Fatalf("reads = %d, want 1", len(r.got))
	}
	got := r.got[0]
	if got.Type != "aws_lambda_function" || got.ProviderName != "aws" || got.ProviderSource != "hashicorp/aws" {
		t.Fatalf("request = %+v", got)
	}
	want := cty.ObjectVal(map[string]cty.Value{"function_name": cty.StringVal("example-function")})
	if !got.Config.RawEquals(want) {
		t.Fatalf("config = %#v, want %#v", got.Config, want)
	}
}

func TestGetDataSourceNestedBlocksAndDenial(t *testing.T) {
	// Source: docGetDataSource, "Nested block arguments": a set nested
	// block is a list of objects in the config. "Retrieve an AMI by
	// filter": an instance whose ami differs from the data source's id
	// fails the policy, and the message quotes the id.
	r := &fakeReader{result: cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("ami-0123")})}
	plan := planJSON(t,
		create("aws_instance.good", "aws_instance", map[string]any{"ami": "ami-0123"}),
		create("aws_instance.bad", "aws_instance", map[string]any{"ami": "ami-9999"}),
	)
	res, err := runWith(t, context.Background(), r, awsProviders+amiExample, plan)
	if err != nil {
		t.Fatalf("%s: unexpected error: %s", docGetDataSource, err)
	}
	counts(t, res, 1, 0)
	if res.Denials[0].Resource != "aws_instance.bad" || res.Denials[0].Message != "Instance must use the approved Amazon Linux 2 AMI: ami-0123" {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}
	filter := r.got[0].Config.GetAttr("filter")
	if !filter.Type().IsTupleType() || filter.LengthInt() != 2 || filter.Index(cty.NumberIntVal(1)).GetAttr("name").AsString() != "virtualization-type" {
		t.Fatalf("filter = %#v", filter)
	}
}

func TestGetDataSourceFailedReadFailsTheCheck(t *testing.T) {
	// issue2497, "a read that fails or times out fails the check". The
	// page's conditional example wraps the call in core::try with a null
	// fallback; a failed read still fails the check, since the
	// documentation does not say which failures mean "no such data
	// source" and a fallback would let a policy pass on an error (fail
	// closed).
	plan := planJSON(t, create("aws_ebs_volume.v", "aws_ebs_volume", map[string]any{"encrypted": true, "kms_key_id": "k"}))
	r := &fakeReader{err: errors.New("AccessDeniedException: not authorized")}
	_, err := runWith(t, context.Background(), r, awsProviders+kmsTryExample, plan)
	if err == nil || !strings.Contains(err.Error(), `core::getdatasource("aws_kms_key")`) || !strings.Contains(err.Error(), "AccessDeniedException") {
		t.Fatalf("%s: expected the read's error, got %v", issue2497, err)
	}

	// The same policy with a read that succeeds: the key's id matches.
	r = &fakeReader{result: cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("k")})}
	res, err := runWith(t, context.Background(), r, awsProviders+kmsTryExample, plan)
	if err != nil {
		t.Fatalf("%s: unexpected error: %s", docGetDataSource, err)
	}
	counts(t, res, 0, 0)

	// A read still running when the time limit ends fails the check.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = runWith(t, ctx, &fakeReader{block: true}, awsProviders+lambdaExample,
		planJSON(t, create("aws_lambda_permission.a", "aws_lambda_permission", map[string]any{})))
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected the context's error, got %v", err)
	}

	// A read that returns no object fails the check.
	_, err = runWith(t, context.Background(), &fakeReader{result: cty.NullVal(cty.DynamicPseudoType)}, awsProviders+lambdaExample,
		planJSON(t, create("aws_lambda_permission.a", "aws_lambda_permission", map[string]any{})))
	if err == nil || !strings.Contains(err.Error(), "did not return a known object") {
		t.Fatalf("expected a refusal of the empty result, got %v", err)
	}
}

func TestGetDataSourceNeedsTheProviderInRequiredProviders(t *testing.T) {
	// Source: docPolicyBlock (required_providers names the providers a
	// policy uses). A type whose provider the policy block does not name
	// cannot be read by any provider the policy chose; it is an error
	// (issue2497, fail closed).
	src := `
policy {
  required_providers {
    google = {
      source = "hashicorp/google"
    }
  }
}
` + lambdaExample
	r := &fakeReader{result: cty.EmptyObjectVal}
	_, err := runWith(t, context.Background(), r, src, planJSON(t, create("aws_lambda_permission.a", "aws_lambda_permission", map[string]any{})))
	if err == nil || !strings.Contains(err.Error(), `required_providers has no "aws" entry`) {
		t.Fatalf("expected a refusal naming aws, got %v", err)
	}
	if len(r.got) != 0 {
		t.Fatalf("the reader was called: %+v", r.got)
	}
}

func TestGetDataSourceUnknownConfigCountsAsFailed(t *testing.T) {
	// A configuration built from a value the plan does not know is not
	// read; the condition that needs the result counts as failed, as any
	// other unknown condition does (docPolicyIndex, attributes known after
	// apply; issue2478).
	src := awsProviders + `
resource_policy "aws_ebs_volume" "key_exists" {
  locals {
    key = core::getdatasource("aws_kms_key", { key_id = attrs.kms_key_id })
  }
  enforce {
    condition     = local.key.enabled == true
    error_message = "the key must be enabled"
  }
}
`
	plan := planJSON(t, rc{
		address: "aws_ebs_volume.v", typ: "aws_ebs_volume", actions: []string{"create"},
		after: map[string]any{}, afterUnknown: map[string]any{"kms_key_id": true},
	})
	r := &fakeReader{result: cty.ObjectVal(map[string]cty.Value{"enabled": cty.True})}
	res, err := runWith(t, context.Background(), r, src, plan)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	counts(t, res, 1, 0)
	if !strings.Contains(res.Denials[0].Message, "cannot be decided") {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}
	if len(r.got) != 0 {
		t.Fatalf("the reader was called with an unknown configuration: %+v", r.got)
	}
}

func TestGetDataSourceKeepsSensitiveMarks(t *testing.T) {
	// A value the reader marks sensitive (the provider's schema says so)
	// stays sensitive to core::issensitive. Source: docFunctions,
	// core::issensitive; issue2497, sensitive values a data source returns.
	src := awsProviders + `
locals {
  secret = core::getdatasource("aws_secretsmanager_secret_version", { secret_id = "db" })
}
resource_policy "aws_instance" "x" {
  enforce {
    condition     = core::issensitive(local.secret.secret_string) && !core::issensitive(local.secret.arn)
    error_message = "marks were lost"
  }
}
`
	r := &fakeReader{result: cty.ObjectVal(map[string]cty.Value{
		"secret_string": cty.StringVal("hunter2").Mark(marks.Sensitive),
		"arn":           cty.StringVal("arn:secret"),
	})}
	res, err := runWith(t, context.Background(), r, src, planJSON(t, create("aws_instance.i", "aws_instance", map[string]any{})))
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	counts(t, res, 0, 0)
}

func TestGetDataSourceRefusedWithoutAReader(t *testing.T) {
	// issue2497: without the flag, and in policy-check, the function is
	// refused by name, and the message names the flag. Source:
	// docGetDataSource, "Retrieve a Lambda function by name".
	_, err := run(t, map[string]string{"p.policy.hcl": awsProviders + lambdaExample}, planJSON(t))
	if err == nil || !strings.Contains(err.Error(), `"core::getdatasource" is refused`) || !strings.Contains(err.Error(), "-policy-data-sources") {
		t.Fatalf("%s: expected a refusal naming the function and the flag, got %v", issue2497, err)
	}
}
