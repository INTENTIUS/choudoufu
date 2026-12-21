// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

// .policytest.hcl files. The policy and test files are taken from
// HashiCorp's public documentation, and each expected result comes from the
// page that states it, or, where the documentation is silent, from the
// fail-closed choices recorded on GitHub issue #2496.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	docTests      = "https://developer.hashicorp.com/terraform/policy/write/tests"
	docTestRef    = "https://developer.hashicorp.com/terraform/policy/reference/test"
	docTestBlock  = "https://developer.hashicorp.com/terraform/policy/reference/test/policytest"
	docTestRes    = "https://developer.hashicorp.com/terraform/policy/reference/test/resource"
	docTestProv   = "https://developer.hashicorp.com/terraform/policy/reference/test/provider"
	docTestModule = "https://developer.hashicorp.com/terraform/policy/reference/test/module"
	docTestData   = "https://developer.hashicorp.com/terraform/policy/reference/test/data"
	docTestInputs = "https://developer.hashicorp.com/terraform/policy/reference/test/inputs"
	docTestLocals = "https://developer.hashicorp.com/terraform/policy/reference/test/locals"
	docCLITest    = "https://developer.hashicorp.com/terraform/policy/reference/cli/test"
)

// testTree writes files (relative path to content) under a temporary
// directory and returns it.
func testTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runTest runs tests/<name> in dir, testing every policy under
// dir/policies when the file names no targets.
func runTest(t *testing.T, dir, name string) TestFileResult {
	t.Helper()
	var policies []string
	_ = filepath.WalkDir(filepath.Join(dir, "policies"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, PolicySuffix) {
			policies = append(policies, path)
		}
		return nil
	})
	display := func(p string) string {
		if rel, err := filepath.Rel(dir, p); err == nil {
			return filepath.ToSlash(rel)
		}
		return p
	}
	return RunTestFile(context.Background(), filepath.Join(dir, "tests", name), policies, display)
}

// wantCases checks every case's outcome: name to whether it passed.
func wantCases(t *testing.T, source string, r TestFileResult, want map[string]bool) {
	t.Helper()
	if r.Err != nil {
		t.Fatalf("%s: unexpected error: %s", source, r.Err)
	}
	got := map[string]bool{}
	for _, c := range r.Cases {
		got[c.Name] = c.Passed()
	}
	if len(got) != len(want) {
		t.Fatalf("%s: got cases %v, want %v", source, got, want)
	}
	for name, pass := range want {
		p, ok := got[name]
		if !ok || p != pass {
			t.Fatalf("%s: case %s: got passed=%v (present %v), want %v; all: %+v", source, name, p, ok, pass, r.Cases)
		}
	}
}

func wantErr(t *testing.T, source string, r TestFileResult, want string) {
	t.Helper()
	if r.Err == nil || !strings.Contains(r.Err.Error(), want) {
		t.Fatalf("%s: expected an error containing %q, got %v (cases %+v)", source, want, r.Err, r.Cases)
	}
	if r.Passed() {
		t.Fatalf("%s: a file that errors must not pass", source)
	}
}

// Source: docExamples, "Ensure Azure managed disks have encryption
// settings": policy and test file. The page's run passes all three cases.
const azureDiskTest = `
policytest {
  targets = ["../policies/azure_disk_encryption.policy.hcl"]
}

inputs {
  require_encryption = true
}

resource "azurerm_managed_disk" "pass" {
  attrs = {
    name                 = "test-disk"
    location             = "East US"
    resource_group_name  = "test-rg"
    storage_account_type = "Standard_LRS"
    create_option        = "Empty"
    disk_size_gb         = 10
    encryption_settings_collection = [
      {
        enabled = true
      }
    ]
  }
}

resource "azurerm_managed_disk" "fail" {
  expect_failure = true

  attrs = {
    name                 = "test-disk-unencrypted"
    location             = "East US"
    resource_group_name  = "test-rg"
    storage_account_type = "Standard_LRS"
    create_option        = "Empty"
    disk_size_gb         = 10
    encryption_settings_collection = [
      {
        enabled = false
      }
    ]
  }
}

resource "azurerm_managed_disk" "pass_no_requirement" {
  inputs {
    require_encryption = false
  }

  attrs = {
    name                 = "test-disk-optional"
    location             = "East US"
    resource_group_name  = "test-rg"
    storage_account_type = "Standard_LRS"
    create_option        = "Empty"
    disk_size_gb         = 10
    encryption_settings_collection = [
      {
        enabled = false
      }
    ]
  }
}
`

func TestPolicyTestAzureDiskExample(t *testing.T) {
	dir := testTree(t, map[string]string{
		"policies/azure_disk_encryption.policy.hcl": azureDiskPolicy,
		"tests/azure_disk.policytest.hcl":           azureDiskTest,
	})
	wantCases(t, docExamples, runTest(t, dir, "azure_disk.policytest.hcl"), map[string]bool{
		"resource.azurerm_managed_disk.pass":                true,
		"resource.azurerm_managed_disk.fail":                true,
		"resource.azurerm_managed_disk.pass_no_requirement": true,
	})

	// The same file with the expectation of "fail" removed: the mock fails
	// the policy, so the case fails (docTestRes, "expect_failure").
	broken := strings.Replace(azureDiskTest, "expect_failure = true\n", "", 1)
	dir = testTree(t, map[string]string{
		"policies/azure_disk_encryption.policy.hcl": azureDiskPolicy,
		"tests/azure_disk.policytest.hcl":           broken,
	})
	r := runTest(t, dir, "azure_disk.policytest.hcl")
	wantCases(t, docTestRes, r, map[string]bool{
		"resource.azurerm_managed_disk.pass":                true,
		"resource.azurerm_managed_disk.fail":                false,
		"resource.azurerm_managed_disk.pass_no_requirement": true,
	})
	for _, c := range r.Cases {
		if c.Name == "resource.azurerm_managed_disk.fail" && (len(c.Failures) != 1 || c.Failures[0].Message != "The managed disk must have encryption settings enabled.") {
			t.Fatalf("unexpected failures %+v", c.Failures)
		}
	}
}

// Source: docExamples, "Validate CloudTrail S3 bucket ACL": skip, and a
// mock referring to another's attribute; core::getresources sees skipped
// mocks.
const cloudTrailTest = `
policytest {
  targets = ["../policies/cloudtrail_s3_acl.policy.hcl"]
}

resource "aws_s3_bucket_acl" "pass" {
  skip = true

  attrs = {
    bucket = "cloudtrail-logs-private"
    acl    = "private"
  }
}

resource "aws_cloudtrail" "pass" {
  attrs = {
    name           = "secure-trail"
    s3_bucket_name = aws_s3_bucket_acl.pass.bucket
    enable_logging = true
  }
}

resource "aws_s3_bucket_acl" "fail" {
  skip = true

  attrs = {
    bucket = "cloudtrail-logs-public"
    acl    = "public-read"
  }
}

resource "aws_cloudtrail" "fail" {
  expect_failure = true

  attrs = {
    name           = "insecure-trail"
    s3_bucket_name = aws_s3_bucket_acl.fail.bucket
    enable_logging = true
  }
}
`

func TestPolicyTestCloudTrailExample(t *testing.T) {
	dir := testTree(t, map[string]string{
		"policies/cloudtrail_s3_acl.policy.hcl": cloudTrailPolicy,
		"tests/cloudtrail.policytest.hcl":       cloudTrailTest,
	})
	wantCases(t, docExamples, runTest(t, dir, "cloudtrail.policytest.hcl"), map[string]bool{
		"resource.aws_cloudtrail.pass": true,
		"resource.aws_cloudtrail.fail": true,
	})
}

// Source: docExamples, "Multiple policies with core functions and plugins",
// first test file. The association mock matches no policy and is not
// listed in the page's output.
const nicTest = `
policytest {
  targets = ["../policies/azure_nic_nsg.policy.hcl"]
}

resource "azurerm_network_interface" "pass" {
  attrs = {
    name = "web-nic-01"
    id   = "/subscriptions/sub1/resourceGroups/rg1/providers/Microsoft.Network/networkInterfaces/web-nic-01"
  }
}

resource "azurerm_network_interface_security_group_association" "nic_link" {
  attrs = {
    network_interface_id      = azurerm_network_interface.pass.id
    network_security_group_id = "/subscriptions/sub1/resourceGroups/rg1/providers/Microsoft.Network/networkSecurityGroups/web-nsg"
  }
}

resource "azurerm_network_interface" "fail" {
  expect_failure = true

  attrs = {
    name = "rogue-nic-02"
    id   = "/subscriptions/sub1/resourceGroups/rg1/providers/Microsoft.Network/networkInterfaces/rogue-nic-02"
  }
}
`

func TestPolicyTestNICExample(t *testing.T) {
	dir := testTree(t, map[string]string{
		"policies/azure_nic_nsg.policy.hcl":  nicPolicy,
		"tests/azure_nic_nsg.policytest.hcl": nicTest,
	})
	wantCases(t, docExamples, runTest(t, dir, "azure_nic_nsg.policytest.hcl"), map[string]bool{
		"resource.azurerm_network_interface.pass": true,
		"resource.azurerm_network_interface.fail": true,
	})
}

// Source: docExamples, "Prevent EBS volume downsizing": attrs with
// prior_attrs is an update.
const downsizeTest = `
policytest {
  targets = ["../policies/prevent_downsize.policy.hcl"]
}

resource "aws_ebs_volume" "pass_increase" {
  prior_attrs = {
    availability_zone = "us-east-1a"
    size              = 50
    encrypted         = true
  }

  attrs = {
    availability_zone = "us-east-1a"
    size              = 100
    encrypted         = true
  }
}

resource "aws_ebs_volume" "pass_same_size" {
  prior_attrs = {
    availability_zone = "us-east-1a"
    size              = 50
    encrypted         = true
  }

  attrs = {
    availability_zone = "us-east-1a"
    size              = 50
    encrypted         = true
  }
}

resource "aws_ebs_volume" "fail_decrease" {
  expect_failure = true

  prior_attrs = {
    availability_zone = "us-east-1a"
    size              = 100
    encrypted         = true
  }

  attrs = {
    availability_zone = "us-east-1a"
    size              = 50
    encrypted         = true
  }
}
`

func TestPolicyTestDownsizeExample(t *testing.T) {
	dir := testTree(t, map[string]string{
		"policies/prevent_downsize.policy.hcl":  downsizePolicy,
		"tests/prevent_downsize.policytest.hcl": downsizeTest,
	})
	wantCases(t, docExamples, runTest(t, dir, "prevent_downsize.policytest.hcl"), map[string]bool{
		"resource.aws_ebs_volume.pass_increase":  true,
		"resource.aws_ebs_volume.pass_same_size": true,
		"resource.aws_ebs_volume.fail_decrease":  true,
	})
}

// Source: docExamples, "Verify module sources and versions": the mocks are
// matched to the policy by their first label, and the policy is advisory:
// an advisory failure still fails the mock, as the page's fail_version and
// fail_source cases expect.
const moduleValidationPolicy = `
policy {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0.0, < 7.0.0"
    }
  }
}

module_policy "aws_vpc" "registry_check" {
  enforcement_level = "advisory"

  enforce {
    condition     = core::startswith(meta.source, "app.terraform.io/my-org/")
    error_message = "The VPC module should be sourced from the internal private registry (app.terraform.io/my-org/)."
  }

  enforce {
    condition     = core::semverconstraint(meta.version, ">= 2.0.0")
    error_message = "The VPC module should be version 2.0.0 or higher for latest features and security fixes."
  }
}
`

const moduleValidationTest = `
policytest {
  targets = ["../policies/module_validation.policy.hcl"]
}

module "aws_vpc" "pass" {
  meta = {
    source  = "app.terraform.io/my-org/vpc/aws"
    version = "2.1.0"
  }

  attrs = {
    enable_flow_log = true
  }
}

module "aws_vpc" "fail_version" {
  expect_failure = true

  meta = {
    source  = "app.terraform.io/my-org/vpc/aws"
    version = "1.9.0"
  }

  attrs = {
    enable_flow_log = true
  }
}

module "aws_vpc" "fail_source" {
  expect_failure = true

  meta = {
    source  = "terraform-aws-modules/vpc/aws"
    version = "2.1.0"
  }

  attrs = {
    enable_flow_log = true
  }
}
`

func TestPolicyTestModuleExample(t *testing.T) {
	dir := testTree(t, map[string]string{
		"policies/module_validation.policy.hcl":  moduleValidationPolicy,
		"tests/module_validation.policytest.hcl": moduleValidationTest,
	})
	wantCases(t, docExamples, runTest(t, dir, "module_validation.policytest.hcl"), map[string]bool{
		"module.aws_vpc.pass":         true,
		"module.aws_vpc.fail_version": true,
		"module.aws_vpc.fail_source":  true,
	})
}

// Source: docExamples, "Ensure only the official AWS provider is used". The
// page's run passes "pass", whose meta.source is "hashicorp/aws": a
// two-part source in a mock is read as registry.terraform.io/hashicorp/aws.
const providerExamplePolicy = awsProviders + `
provider_policy "aws" "official_source" {
  enforce {
    condition     = meta.source == "registry.terraform.io/hashicorp/aws"
    error_message = "Only the official HashiCorp AWS provider is permitted."
  }
}
`

const providerExampleTest = `
policytest {
  targets = ["../policies/aws_provider.policy.hcl"]
}

provider "aws" "pass" {
  meta = {
    source = "hashicorp/aws"
  }

  attrs = {
    region = "us-east-1"
  }
}

provider "aws" "fail" {
  expect_failure = true

  meta = {
    source = "untrusted-registry.com/fake/aws"
  }

  attrs = {
    region = "us-east-1"
  }
}
`

func TestPolicyTestProviderExample(t *testing.T) {
	dir := testTree(t, map[string]string{
		"policies/aws_provider.policy.hcl":         providerExamplePolicy,
		"tests/provider_validation.policytest.hcl": providerExampleTest,
	})
	wantCases(t, docExamples, runTest(t, dir, "provider_validation.policytest.hcl"), map[string]bool{
		"provider.aws.pass": true,
		"provider.aws.fail": true,
	})
}

// Source: docExamples, "Encrypt EBS volumes": the policy and the test file
// as the page prints them. The page's run passes all three cases.
const ebsExamplePolicy = `
policy {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0.0, < 7.0.0"
    }
  }
}

locals {
  approved_kms_key = core::getdatasource("aws_kms_key", {
    key_id = "alias/approved-ebs-key"
  })
}

resource_policy "aws_ebs_volume" "ebs_encrypted" {
  enforce {
    condition     = attrs.encrypted == true
    error_message = "EBS volume is not encrypted"
  }
}

resource_policy "aws_ebs_volume" "approved_kms_key" {
  filter = attrs.encrypted == true

  enforce {
    condition     = attrs.kms_key_id == local.approved_kms_key.id
    error_message = "EBS volume must use the approved KMS key: ${local.approved_kms_key.id}"
  }
}
`

const ebsExampleTest = `
policytest {
  targets = ["../policies/encrypted_ebs.policy.hcl"]
}

data "aws_kms_key" "approved" {
  attrs = {
    key_id = "alias/approved-ebs-key"
    id     = "arn:aws:kms:us-east-1:123456789012:key/12345678-1234-1234-1234-123456789012"
    arn    = "arn:aws:kms:us-east-1:123456789012:key/12345678-1234-1234-1234-123456789012"
  }
}

resource "aws_ebs_volume" "pass" {
  attrs = {
    availability_zone = "us-east-1a"
    size              = 10
    encrypted         = true
    kms_key_id        = data.aws_kms_key.approved.id
  }
}

resource "aws_ebs_volume" "fail_not_encrypted" {
  expect_failure = true

  attrs = {
    availability_zone = "us-east-1a"
    size              = 10
    encrypted         = false
  }
}

resource "aws_ebs_volume" "fail_wrong_key" {
  expect_failure = true

  attrs = {
    availability_zone = "us-east-1a"
    size              = 10
    encrypted         = true
    kms_key_id        = "arn:aws:kms:us-east-1:123456789012:key/wrong-key-id"
  }
}
`

func TestPolicyTestGetDataSourceExample(t *testing.T) {
	// Source: docExamples, "Encrypt EBS volumes": "It also shows how to use
	// core::getdatasource() to retrieve data sources and the data test
	// block to mock them", and its run reports each case as pass. No flag
	// is needed: the data block answers the call (issue2497).
	dir := testTree(t, map[string]string{
		"policies/encrypted_ebs.policy.hcl":  ebsExamplePolicy,
		"tests/encrypted_ebs.policytest.hcl": ebsExampleTest,
	})
	r := runTest(t, dir, "encrypted_ebs.policytest.hcl")
	wantCases(t, docExamples, r, map[string]bool{
		"resource.aws_ebs_volume.pass":               true,
		"resource.aws_ebs_volume.fail_not_encrypted": true,
		"resource.aws_ebs_volume.fail_wrong_key":     true,
	})
	// fail_wrong_key fails the second policy, whose message quotes the
	// key the data block supplies.
	for _, c := range r.Cases {
		if c.Name != "resource.aws_ebs_volume.fail_wrong_key" {
			continue
		}
		want := "EBS volume must use the approved KMS key: arn:aws:kms:us-east-1:123456789012:key/12345678-1234-1234-1234-123456789012"
		if len(c.Failures) != 1 || c.Failures[0].Message != want {
			t.Fatalf("fail_wrong_key failures = %+v, want one with %q", c.Failures, want)
		}
	}
}

func TestPolicyTestGetDataSourceMatching(t *testing.T) {
	// Source: docTestData, "attrs": "Include the arguments that the policy
	// passes to core::getdatasource() in attrs so that Terraform policy can
	// match the call to the mock." docTestRef, Note: policies "that request
	// resources or data sources that have no data configured" are an
	// error, "even if the expect_failure or skip attributes are set to
	// true".
	noMatch := strings.Replace(ebsExampleTest, `key_id = "alias/approved-ebs-key"`, `key_id = "alias/other-key"`, 1)
	dir := testTree(t, map[string]string{
		"policies/encrypted_ebs.policy.hcl":  ebsExamplePolicy,
		"tests/encrypted_ebs.policytest.hcl": noMatch,
	})
	wantErr(t, docTestRef, runTest(t, dir, "encrypted_ebs.policytest.hcl"), `no data block of type aws_kms_key`)

	// A data block of another type does not answer the call. Source:
	// docTestData, "The first block label specifies the data source type
	// that core::getdatasource() uses to find a matching mock."
	otherType := strings.Replace(ebsExampleTest, `data "aws_kms_key" "approved"`, `data "aws_kms_alias" "approved"`, 1)
	otherType = strings.ReplaceAll(otherType, "data.aws_kms_key.approved.id", "data.aws_kms_alias.approved.id")
	dir = testTree(t, map[string]string{
		"policies/encrypted_ebs.policy.hcl":  ebsExamplePolicy,
		"tests/encrypted_ebs.policytest.hcl": otherType,
	})
	wantErr(t, docTestData, runTest(t, dir, "encrypted_ebs.policytest.hcl"), `no data block of type aws_kms_key`)

	// Two data blocks that both match are an error: docGetDataSource,
	// "Since this function returns a single data source, you must include
	// configuration as needed to specify a single data source." Which one
	// to return is not documented, so the run fails (issue2497, fail
	// closed).
	twice := ebsExampleTest + `
data "aws_kms_key" "also_approved" {
  attrs = {
    key_id = "alias/approved-ebs-key"
    id     = "arn:aws:kms:us-east-1:123456789012:key/other"
  }
}
`
	dir = testTree(t, map[string]string{
		"policies/encrypted_ebs.policy.hcl":  ebsExamplePolicy,
		"tests/encrypted_ebs.policytest.hcl": twice,
	})
	wantErr(t, docGetDataSource, runTest(t, dir, "encrypted_ebs.policytest.hcl"), "data.aws_kms_key.also_approved, data.aws_kms_key.approved")

	// core::getdatasource in the test file itself is an error: a data
	// block is how a test supplies a data source (docTestData), and a test
	// file reaches no provider (issue2497).
	inTest := strings.Replace(ebsExampleTest, "kms_key_id        = data.aws_kms_key.approved.id",
		`kms_key_id        = core::getdatasource("aws_kms_key", { key_id = "alias/approved-ebs-key" }).id`, 1)
	dir = testTree(t, map[string]string{
		"policies/encrypted_ebs.policy.hcl":  ebsExamplePolicy,
		"tests/encrypted_ebs.policytest.hcl": inTest,
	})
	wantErr(t, docTestData, runTest(t, dir, "encrypted_ebs.policytest.hcl"), `"core::getdatasource" is not available in a .policytest.hcl file`)
}

func TestPolicyTestOperations(t *testing.T) {
	policies := map[string]string{
		// Source: docExamples, "Prevent EBS volume downsizing", and
		// docResource's delete-only form of operations.
		"policies/p.policy.hcl": awsProviders + `
resource_policy "aws_s3_bucket" "no_delete" {
  operations = ["delete"]
  enforce {
    condition     = false
    error_message = "buckets are not deleted"
  }
}

resource_policy "aws_cloudtrail" "logging" {
  operations = ["no-op"]
  enforce {
    condition     = attrs.enable_logging == true
    error_message = "logging must stay on"
  }
}
`,
		// Source: docTestRes, "Test delete operation" and "Test no-op
		// operation": meta.operation selects the operation; prior_attrs
		// alone is a delete; no-op is never inferred.
		"tests/ops.policytest.hcl": `
resource "aws_s3_bucket" "delete_test" {
  expect_failure = true
  meta = {
    operation = "delete"
  }

  prior_attrs = {
    id = null
  }
}

resource "aws_s3_bucket" "inferred_delete" {
  expect_failure = true
  prior_attrs = {
    bucket = "b"
  }
}

resource "aws_s3_bucket" "created" {
  attrs = {
    bucket = "b"
  }
}

resource "aws_cloudtrail" "existing_trail" {
  meta = {
    operation = "no-op"
  }

  attrs = {
    name           = "existing-trail"
    s3_bucket_name = "my-cloudtrail-bucket"
    enable_logging = true
  }
}

resource "aws_cloudtrail" "existing_trail_no_logging" {
  expect_failure = true

  meta = {
    operation = "no-op"
  }

  attrs = {
    name           = "trail-without-logging"
    s3_bucket_name = "my-cloudtrail-bucket"
    enable_logging = false
  }
}

resource "aws_cloudtrail" "new_trail_no_logging" {
  attrs = {
    name           = "trail-without-logging"
    enable_logging = false
  }
}
`,
	}
	dir := testTree(t, policies)
	// "created" and "new_trail_no_logging" are creates, which neither
	// policy evaluates, so they are not cases.
	wantCases(t, docTestRes, runTest(t, dir, "ops.policytest.hcl"), map[string]bool{
		"resource.aws_s3_bucket.delete_test":                true,
		"resource.aws_s3_bucket.inferred_delete":            true,
		"resource.aws_cloudtrail.existing_trail":            true,
		"resource.aws_cloudtrail.existing_trail_no_logging": true,
	})
}

func TestPolicyTestInputsLocalsAndData(t *testing.T) {
	// Source: docTestInputs, "Override inputs per test case", with a
	// policy reading max_volume_size; docTestLocals, "Common test data";
	// docTestData, "Mock AMI data source for instance testing".
	dir := testTree(t, map[string]string{
		"policies/p.policy.hcl": awsProviders + `
input "max_volume_size" {
  type = number
}

input "approved_ami" {
  type    = string
  default = "ami-12345678"
}

resource_policy "aws_ebs_volume" "size" {
  enforce {
    condition     = attrs.size <= input.max_volume_size
    error_message = "too big"
  }
}

resource_policy "aws_instance" "ami" {
  enforce {
    condition     = attrs.ami == input.approved_ami
    error_message = "unapproved AMI"
  }
}
`,
		"tests/t.policytest.hcl": `
inputs {
  max_volume_size = 100
}

locals {
  test_az = "us-east-1a"
}

data "aws_ami" "approved_ubuntu" {
  attrs = {
    id           = "ami-12345678"
    name         = "ubuntu-22.04-approved"
    architecture = "x86_64"
  }
}

resource "aws_ebs_volume" "within_limit" {
  attrs = {
    availability_zone = local.test_az
    size              = 50
  }
}

resource "aws_ebs_volume" "custom_limit" {
  inputs {
    max_volume_size = 200
  }

  attrs = {
    availability_zone = local.test_az
    size              = 150
  }
}

resource "aws_ebs_volume" "over_limit" {
  expect_failure = true
  attrs = {
    availability_zone = local.test_az
    size              = 150
  }
}

resource "aws_instance" "web" {
  attrs = {
    ami           = data.aws_ami.approved_ubuntu.id
    instance_type = "t3.micro"
  }
}
`,
	})
	wantCases(t, docTestInputs, runTest(t, dir, "t.policytest.hcl"), map[string]bool{
		"resource.aws_ebs_volume.within_limit": true,
		"resource.aws_ebs_volume.custom_limit": true,
		"resource.aws_ebs_volume.over_limit":   true,
		"resource.aws_instance.web":            true,
	})

	// Source: docCLITest, "Setting input values": an input nothing sets is
	// an error.
	dir = testTree(t, map[string]string{
		"policies/p.policy.hcl": awsProviders + `
input "max_volume_size" {
  type = number
}
resource_policy "aws_ebs_volume" "size" {
  enforce { condition = attrs.size <= input.max_volume_size }
}
`,
		"tests/t.policytest.hcl": `
resource "aws_ebs_volume" "v" {
  attrs = { size = 1 }
}
`,
	})
	wantErr(t, docCLITest, runTest(t, dir, "t.policytest.hcl"), `input "max_volume_size"`)
}

func TestPolicyTestProviderMocks(t *testing.T) {
	// Source: docTestProv, "Test provider configuration" and "Test
	// aliased providers"; the policy is docProviderPolicy's "Filter by
	// provider alias".
	dir := testTree(t, map[string]string{
		"policies/p.policy.hcl": awsProviders + `
provider_policy "aws" "region_check" {
  enforce {
    condition     = attrs.region == "us-east-1"
    error_message = "All AWS resources must be deployed in the us-east-1 region."
  }
}

provider_policy "aws" "secondary_region_check" {
  filter = meta.alias != null && meta.alias == "secondary"

  enforce {
    condition     = meta.version != null && core::semverconstraint(meta.version, ">= 5.0.0")
    error_message = "The secondary AWS provider must be version 5 or later."
  }
}
`,
		"tests/t.policytest.hcl": `
provider "aws" "correct_region" {
  meta = {
    source  = "registry.terraform.io/hashicorp/aws"
    version = "5.0.0"
  }

  attrs = {
    region = "us-east-1"
  }
}

provider "aws" "wrong_region" {
  expect_failure = true

  meta = {
    source  = "registry.terraform.io/hashicorp/aws"
    version = "5.0.0"
  }

  attrs = {
    region = "eu-west-1"
  }
}

provider "aws" "old_secondary" {
  expect_failure = true

  meta = {
    source  = "registry.terraform.io/hashicorp/aws"
    version = "4.0.0"
    alias   = "secondary"
  }

  attrs = {
    region = "us-east-1"
  }
}
`,
	})
	wantCases(t, docTestProv, runTest(t, dir, "t.policytest.hcl"), map[string]bool{
		"provider.aws.correct_region": true,
		"provider.aws.wrong_region":   true,
		"provider.aws.old_secondary":  true,
	})
}

func TestPolicyTestTargets(t *testing.T) {
	policy := encryptedPolicy
	test := `
policytest {
  targets = ["../policies"]
}

resource "aws_ebs_volume" "encrypted" {
  attrs = {
    availability_zone = "us-east-1a"
    size              = 10
    encrypted         = true
  }
}

resource "aws_ebs_volume" "unencrypted" {
  expect_failure = true

  attrs = {
    availability_zone = "us-east-1a"
    size              = 10
    encrypted         = false
  }
}
`
	// Source: docTestBlock, "Test all policies in a directory".
	dir := testTree(t, map[string]string{"policies/sub/e.policy.hcl": policy, "tests/t.policytest.hcl": test})
	wantCases(t, docTestBlock, runTest(t, dir, "t.policytest.hcl"), map[string]bool{
		"resource.aws_ebs_volume.encrypted":   true,
		"resource.aws_ebs_volume.unencrypted": true,
	})

	// Source: docTestBlock, "Omit targets to use command-line path".
	noTargets := strings.Replace(test, "policytest {\n  targets = [\"../policies\"]\n}\n", "", 1)
	dir = testTree(t, map[string]string{"policies/e.policy.hcl": policy, "tests/t.policytest.hcl": noTargets})
	wantCases(t, docTestBlock, runTest(t, dir, "t.policytest.hcl"), map[string]bool{
		"resource.aws_ebs_volume.encrypted":   true,
		"resource.aws_ebs_volume.unencrypted": true,
	})

	// Source: docTestBlock, "targets": a target that matches no policy is
	// an error.
	dir = testTree(t, map[string]string{"policies/e.policy.hcl": policy, "tests/t.policytest.hcl": strings.Replace(test, `"../policies"`, `"../nowhere"`, 1)})
	wantErr(t, docTestBlock, runTest(t, dir, "t.policytest.hcl"), `target "../nowhere"`)
}

func TestPolicyTestFailsClosed(t *testing.T) {
	policy := map[string]string{"policies/e.policy.hcl": encryptedPolicy}
	run := func(test string) TestFileResult {
		files := map[string]string{"tests/t.policytest.hcl": test}
		for k, v := range policy {
			files[k] = v
		}
		return runTest(t, testTree(t, files), "t.policytest.hcl")
	}
	// Source: docTestBlock: plugins are compiled binaries; choudoufu runs
	// none, and refuses the block by name (issue2496). terraform_config
	// is refused as it is in a policy block (issue2478).
	wantErr(t, docTestBlock, run(`
policytest {
  plugins {
    example = {
      source = "../plugins/example"
    }
  }
}
`), "plugins")
	wantErr(t, docTestBlock, run(`
policytest {
  terraform_config {
    required_version = ">= 1.16.0"
  }
}
`), "terraform_config")
	// Source: docTestRef, test block attributes: data blocks take attrs
	// only.
	wantErr(t, docTestRef, run(`
data "aws_ami" "a" {
  expect_failure = true
  attrs = { id = "x" }
}
`), `"expect_failure" is not supported in a data block`)
	// Source: docTestRes: one of attrs and prior_attrs must be present and
	// non-empty. docCLITest says such a case is skipped; choudoufu fails
	// closed with an error (issue2496).
	wantErr(t, docTestRes, run(`
resource "aws_ebs_volume" "empty" {
  attrs = {}
}
`), "needs attrs or prior_attrs")
	// Source: docTestRes: valid operations are create, update, delete and
	// no-op.
	wantErr(t, docTestRes, run(`
resource "aws_ebs_volume" "v" {
  meta = { operation = "replace" }
  attrs = { encrypted = true }
}
`), `meta.operation "replace"`)
	// Source: docTestRes, meta table: these are the meta values a resource
	// mock sets.
	wantErr(t, docTestRes, run(`
resource "aws_ebs_volume" "v" {
  meta = { region = "x" }
  attrs = { encrypted = true }
}
`), `meta argument "region"`)
	// A reference to a mock that is not in the file is an error.
	wantErr(t, docTestRes, run(`
resource "aws_ebs_volume" "v" {
  attrs = { encrypted = aws_kms_key.k.enabled }
}
`), "aws_kms_key.k is not defined")
	// Source: docTestInputs: an inputs block sets inputs the policies
	// declare; one they do not declare is an error (issue2496).
	wantErr(t, docTestInputs, run(`
inputs {
  nothing = 1
}
resource "aws_ebs_volume" "v" {
  attrs = { encrypted = true }
}
`), `input "nothing" is not declared`)
	// An expectation of failure that no policy meets fails the case.
	r := run(`
resource "aws_s3_bucket" "b" {
  expect_failure = true
  attrs = { bucket = "x" }
}
`)
	wantCases(t, docTestRes, r, map[string]bool{"resource.aws_s3_bucket.b": false})
}
