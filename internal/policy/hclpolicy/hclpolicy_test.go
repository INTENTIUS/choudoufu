// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

// Every expected result below comes from HashiCorp's public documentation
// of the .policy.hcl format, or, where the documentation is silent or
// contradicts itself, from GitHub issue #2478. Each test names its source.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/policy"
)

const (
	docExamples     = "https://developer.hashicorp.com/terraform/policy/write/examples"
	docResource     = "https://developer.hashicorp.com/terraform/policy/reference/policy/resource-policy"
	docLocals       = "https://developer.hashicorp.com/terraform/policy/reference/policy/locals"
	docPolicyBlock  = "https://developer.hashicorp.com/terraform/policy/reference/policy/policy"
	docPolicyIndex  = "https://developer.hashicorp.com/terraform/policy/reference/policy"
	docInput        = "https://developer.hashicorp.com/terraform/policy/reference/policy/input"
	docGetResources = "https://developer.hashicorp.com/terraform/policy/reference/functions/getresources"
	docFunctions    = "https://developer.hashicorp.com/terraform/policy/reference/functions"
	issue2478       = "https://github.com/INTENTIUS/choudoufu/issues/2478"
	issue2496       = "https://github.com/INTENTIUS/choudoufu/issues/2496"
)

// rc builds one resource_changes entry of a show -json document.
type rc struct {
	address      string
	typ          string
	module       string
	mode         string
	provider     string
	actions      []string
	before       any
	after        any
	afterUnknown any
	// afterSensitive is after_sensitive, which marks values sensitive.
	afterSensitive any
}

func planJSON(t *testing.T, changes ...rc) []byte {
	t.Helper()
	var list []any
	for _, c := range changes {
		mode := c.mode
		if mode == "" {
			mode = "managed"
		}
		provider := c.provider
		if provider == "" {
			provider = "registry.opentofu.org/hashicorp/" + strings.SplitN(c.typ, "_", 2)[0]
		}
		entry := map[string]any{
			"address":       c.address,
			"mode":          mode,
			"type":          c.typ,
			"name":          "x",
			"provider_name": provider,
			"change": map[string]any{
				"actions":         c.actions,
				"before":          c.before,
				"after":           c.after,
				"after_unknown":   c.afterUnknown,
				"after_sensitive": c.afterSensitive,
			},
		}
		if c.module != "" {
			entry["module_address"] = c.module
		}
		list = append(list, entry)
	}
	b, err := json.Marshal(map[string]any{"format_version": "1.2", "resource_changes": list})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// run evaluates the given files (name to content) against the plan.
func run(t *testing.T, files map[string]string, plan []byte) (*policy.Result, error) {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for _, name := range sortedKeys(files) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(files[name]), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	doc, err := policy.DecodePlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	return New().Evaluate(context.Background(), &policy.Input{Dir: dir, Files: paths, PlanJSON: plan, Plan: doc})
}

func mustRun(t *testing.T, src string, plan []byte) *policy.Result {
	t.Helper()
	res, err := run(t, map[string]string{"p.policy.hcl": src}, plan)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	return res
}

func mustFail(t *testing.T, src string, plan []byte, want string) {
	t.Helper()
	_, err := run(t, map[string]string{"p.policy.hcl": src}, plan)
	if err == nil {
		t.Fatalf("expected an error naming %q, got none", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected an error naming %q, got: %s", want, err)
	}
}

func counts(t *testing.T, res *policy.Result, denials, warnings int) {
	t.Helper()
	if len(res.Denials) != denials || len(res.Warnings) != warnings {
		t.Fatalf("got %d denials and %d warnings, want %d and %d\ndenials: %+v\nwarnings: %+v",
			len(res.Denials), len(res.Warnings), denials, warnings, res.Denials, res.Warnings)
	}
}

const awsProviders = `
policy {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0.0, < 7.0.0"
    }
  }
}
`

func create(addr, typ string, after map[string]any) rc {
	return rc{address: addr, typ: typ, actions: []string{"create"}, after: after}
}

// --- The published examples ------------------------------------------------

// Source: docExamples, "Ensure Azure managed disks have encryption settings".
// The page's test file marks "pass" as passing and "fail" as
// expect_failure; the policy is mandatory_overridable, which issue 2478
// says denies like mandatory.
const azureDiskPolicy = `
policy {
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = ">= 4.0.0, < 5.0.0"
    }
  }
}

input "require_encryption" {
  type        = bool
  description = "Whether to require encryption on managed disks"
  default     = true
}

resource_policy "azurerm_managed_disk" "require_encryption" {
  enforcement_level = "mandatory_overridable"

  enforce {
    condition     = !input.require_encryption || attrs.encryption_settings_collection[0].enabled == true
    error_message = "The managed disk must have encryption settings enabled."
  }
}
`

func TestExampleAzureDiskEncryption(t *testing.T) {
	disk := func(enabled bool) map[string]any {
		return map[string]any{
			"name": "test-disk", "location": "East US", "resource_group_name": "test-rg",
			"storage_account_type": "Standard_LRS", "create_option": "Empty", "disk_size_gb": 10,
			"encryption_settings_collection": []any{map[string]any{"enabled": enabled}},
		}
	}
	// Source: docExamples, test "azurerm_managed_disk.pass" passes.
	counts(t, mustRun(t, azureDiskPolicy, planJSON(t, create("azurerm_managed_disk.pass", "azurerm_managed_disk", disk(true)))), 0, 0)

	// Source: docExamples, test "azurerm_managed_disk.fail" has expect_failure.
	res := mustRun(t, azureDiskPolicy, planJSON(t, create("azurerm_managed_disk.fail", "azurerm_managed_disk", disk(false))))
	counts(t, res, 1, 0)
	d := res.Denials[0]
	if d.Resource != "azurerm_managed_disk.fail" || d.Message != "The managed disk must have encryption settings enabled." {
		t.Fatalf("unexpected denial %+v", d)
	}
	if !strings.Contains(d.Rule, `resource_policy "azurerm_managed_disk" "require_encryption"`) || !strings.Contains(d.Rule, "p.policy.hcl") {
		t.Fatalf("rule %q does not name the file and policy", d.Rule)
	}

	// Source: docExamples, test "pass_no_requirement" passes when
	// require_encryption is false. choudoufu sets inputs only from their
	// defaults (a choice recorded in the report), so the input's default is
	// changed here instead of being set from outside.
	noReq := strings.Replace(azureDiskPolicy, "default     = true", "default     = false", 1)
	counts(t, mustRun(t, noReq, planJSON(t, create("azurerm_managed_disk.pass_no_requirement", "azurerm_managed_disk", disk(false)))), 0, 0)
}

// Source: docExamples, "Validate CloudTrail S3 bucket ACL".
const cloudTrailPolicy = awsProviders + `
resource_policy "aws_cloudtrail" "must_be_private" {
  enforcement_level = "mandatory_overridable"

  locals {
    s3_bucket_acl = core::getresources("aws_s3_bucket_acl", {
      bucket = attrs.s3_bucket_name
    })
  }

  enforce {
    condition     = core::length(local.s3_bucket_acl) > 0 && local.s3_bucket_acl[0].acl == "private"
    error_message = "CloudTrail S3 bucket must have a private ACL."
  }
}
`

func TestExampleCloudTrailS3ACL(t *testing.T) {
	plan := planJSON(t,
		create("aws_s3_bucket_acl.pass", "aws_s3_bucket_acl", map[string]any{"bucket": "cloudtrail-logs-private", "acl": "private"}),
		create("aws_cloudtrail.pass", "aws_cloudtrail", map[string]any{"name": "secure-trail", "s3_bucket_name": "cloudtrail-logs-private", "enable_logging": true}),
		create("aws_s3_bucket_acl.fail", "aws_s3_bucket_acl", map[string]any{"bucket": "cloudtrail-logs-public", "acl": "public-read"}),
		create("aws_cloudtrail.fail", "aws_cloudtrail", map[string]any{"name": "insecure-trail", "s3_bucket_name": "cloudtrail-logs-public", "enable_logging": true}),
	)
	// Source: docExamples, test "aws_cloudtrail.pass" passes and
	// "aws_cloudtrail.fail" has expect_failure.
	res := mustRun(t, cloudTrailPolicy, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Resource != "aws_cloudtrail.fail" || res.Denials[0].Message != "CloudTrail S3 bucket must have a private ACL." {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// Source: docGetResources, "Check resource relationships": with no
	// matching ACL the length is 0 and the condition is false. The && does
	// not go on to index the empty list.
	lonely := planJSON(t, create("aws_cloudtrail.alone", "aws_cloudtrail", map[string]any{"name": "t", "s3_bucket_name": "nowhere"}))
	counts(t, mustRun(t, cloudTrailPolicy, lonely), 1, 0)
}

// Source: docExamples, "Multiple policies with core functions and plugins",
// first file, azure_nic_nsg.policy.hcl.
const nicPolicy = `
policy {
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = ">= 4.0.0, < 5.0.0"
    }
  }
}

resource_policy "azurerm_network_interface" "require_nsg_association" {
  locals {
    associations = core::getresources("azurerm_network_interface_security_group_association", {network_interface_id = attrs.id})
  }

  enforce {
    condition     = core::length(local.associations) > 0
    error_message = "The Network Interface ${attrs.name} must be associated with a Network Security Group."
  }
}
`

func TestExampleNICAssociation(t *testing.T) {
	passID := "/subscriptions/sub1/resourceGroups/rg1/providers/Microsoft.Network/networkInterfaces/web-nic-01"
	plan := planJSON(t,
		create("azurerm_network_interface.pass", "azurerm_network_interface", map[string]any{"name": "web-nic-01", "id": passID}),
		create("azurerm_network_interface_security_group_association.nic_link", "azurerm_network_interface_security_group_association",
			map[string]any{"network_interface_id": passID, "network_security_group_id": "/subscriptions/sub1/resourceGroups/rg1/providers/Microsoft.Network/networkSecurityGroups/web-nsg"}),
		create("azurerm_network_interface.fail", "azurerm_network_interface", map[string]any{"name": "rogue-nic-02", "id": "/subscriptions/sub1/resourceGroups/rg1/providers/Microsoft.Network/networkInterfaces/rogue-nic-02"}),
	)
	// Source: docExamples, test "pass" passes and "fail" has expect_failure.
	res := mustRun(t, nicPolicy, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Resource != "azurerm_network_interface.fail" ||
		res.Denials[0].Message != "The Network Interface rogue-nic-02 must be associated with a Network Security Group." {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}
}

// Source: docExamples, "Prevent EBS volume downsizing".
const downsizePolicy = awsProviders + `
resource_policy "aws_ebs_volume" "prevent_downsize" {
  operations = ["update"]

  enforce {
    condition     = attrs.size >= prior_attrs.size
    error_message = "EBS volume size cannot be reduced from ${prior_attrs.size}GB to ${attrs.size}GB. Downsizing volumes can cause data loss."
  }
}
`

func TestExampleEBSDownsize(t *testing.T) {
	vol := func(size int) map[string]any {
		return map[string]any{"availability_zone": "us-east-1a", "size": size, "encrypted": true}
	}
	update := func(addr string, from, to int) rc {
		return rc{address: addr, typ: "aws_ebs_volume", actions: []string{"update"}, before: vol(from), after: vol(to)}
	}
	// Source: docExamples, tests pass_increase and pass_same_size pass,
	// fail_decrease has expect_failure.
	res := mustRun(t, downsizePolicy, planJSON(t,
		update("aws_ebs_volume.pass_increase", 50, 100),
		update("aws_ebs_volume.pass_same_size", 50, 50),
		update("aws_ebs_volume.fail_decrease", 100, 50),
	))
	counts(t, res, 1, 0)
	want := "EBS volume size cannot be reduced from 100GB to 50GB. Downsizing volumes can cause data loss."
	if res.Denials[0].Resource != "aws_ebs_volume.fail_decrease" || res.Denials[0].Message != want {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}

	// Source: docResource, "operations": the policy runs only for the
	// operations listed, so a create is not evaluated.
	counts(t, mustRun(t, downsizePolicy, planJSON(t, create("aws_ebs_volume.new", "aws_ebs_volume", vol(1)))), 0, 0)
}

// The remaining published examples use constructs outside the first
// version's supported set (issue2478); each is an error that names it.
func TestExamplesOutsideTheSupportedSet(t *testing.T) {
	plan := planJSON(t)
	// Source: docExamples, "Encrypt EBS volumes" calls core::getdatasource.
	mustFail(t, awsProviders+`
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
`, plan, "core::getdatasource")

	// Source: docExamples, "Verify module sources and versions".
	mustFail(t, awsProviders+`
module_policy "aws_vpc" "registry_check" {
  enforcement_level = "advisory"

  enforce {
    condition     = core::startswith(meta.source, "app.terraform.io/my-org/")
    error_message = "The VPC module should be sourced from the internal private registry (app.terraform.io/my-org/)."
  }
}
`, plan, "module_policy")

	// Source: docExamples, "Ensure only the official AWS provider is used".
	mustFail(t, awsProviders+`
provider_policy "aws" "official_source" {
  enforce {
    condition     = meta.source == "registry.terraform.io/hashicorp/aws"
    error_message = "Only the official HashiCorp AWS provider is permitted."
  }
}
`, plan, "provider_policy")

	// Source: docExamples, "Multiple policies with core functions and
	// plugins", second file, which declares plugins.
	mustFail(t, `
policy {
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = ">= 4.0.0, < 5.0.0"
    }
  }
  plugins {
    network = {
      source = "../plugins/bin/cidr_utils"
    }
  }
}

resource_policy "azurerm_subnet" "no_cidr_overlap" {
  locals {
    reserved_cidrs = ["10.0.0.0/24", "10.0.1.0/24"]
  }

  enforce {
    condition     = !plugin::network::cidr_overlaps(attrs.address_prefixes[0], local.reserved_cidrs)
    error_message = "Subnet CIDR ${attrs.address_prefixes[0]} overlaps with reserved ranges."
  }
}
`, plan, "plugins")
}

// --- operations ------------------------------------------------------------

const encryptedPolicy = awsProviders + `
resource_policy "aws_ebs_volume" "encryption_required" {
  enforcement_level = "mandatory"

  enforce {
    condition     = attrs.encrypted == true
    error_message = "All EBS volumes must be encrypted."
  }
}
`

func TestDefaultOperations(t *testing.T) {
	bad := map[string]any{"encrypted": false}
	// Source: docResource, "operations": the default is create, update and
	// no-op for policies that do not reference prior_attrs (issue2478 takes
	// this page over the overview's "create and update").
	plan := planJSON(t,
		create("aws_ebs_volume.c", "aws_ebs_volume", bad),
		rc{address: "aws_ebs_volume.u", typ: "aws_ebs_volume", actions: []string{"update"}, before: bad, after: bad},
		rc{address: "aws_ebs_volume.n", typ: "aws_ebs_volume", actions: []string{"no-op"}, before: bad, after: bad},
		rc{address: "aws_ebs_volume.d", typ: "aws_ebs_volume", actions: []string{"delete"}, before: bad},
	)
	res := mustRun(t, encryptedPolicy, plan)
	counts(t, res, 3, 0)
	got := map[string]bool{}
	for _, d := range res.Denials {
		got[d.Resource] = true
	}
	if !got["aws_ebs_volume.c"] || !got["aws_ebs_volume.u"] || !got["aws_ebs_volume.n"] || got["aws_ebs_volume.d"] {
		t.Fatalf("wrong resources denied: %+v", res.Denials)
	}

	// Source: docResource, "Default behavior": operations = ["create",
	// "update"] skips pre-existing unchanged resources.
	touched := strings.Replace(encryptedPolicy, `enforcement_level = "mandatory"`, `enforcement_level = "mandatory"
  operations = ["create", "update"]`, 1)
	counts(t, mustRun(t, touched, plan), 2, 0)

	// Source: docResource, "Default behavior": an explicitly empty
	// operations list evaluates create, update and no-op. (Report: read as
	// the default set, since delete cannot join create and no-op.)
	empty := strings.Replace(encryptedPolicy, `enforcement_level = "mandatory"`, `operations = []`, 1)
	counts(t, mustRun(t, empty, plan), 3, 0)
}

func TestReplaceIsDeleteAndCreate(t *testing.T) {
	// Source: docResource, "Operation constraints": plans to replace
	// resources are evaluated as two separate operations, delete and create.
	src := awsProviders + `
resource_policy "aws_ebs_volume" "on_create" {
  enforce {
    condition     = meta.operation != "create"
    error_message = "create seen"
  }
}

resource_policy "aws_ebs_volume" "on_delete" {
  operations = ["delete"]
  enforce {
    condition     = prior_attrs.size == 0 && meta.operation != "delete"
    error_message = "delete seen"
  }
}
`
	for _, actions := range [][]string{{"delete", "create"}, {"create", "delete"}} {
		plan := planJSON(t, rc{address: "aws_ebs_volume.r", typ: "aws_ebs_volume", actions: actions,
			before: map[string]any{"size": 10}, after: map[string]any{"size": 20}})
		res := mustRun(t, src, plan)
		counts(t, res, 2, 0)
		msgs := res.Denials[0].Message + "|" + res.Denials[1].Message
		if !strings.Contains(msgs, "create seen") || !strings.Contains(msgs, "delete seen") {
			t.Fatalf("replace %v: %+v", actions, res.Denials)
		}
	}
}

func TestDeleteAttrsAreNull(t *testing.T) {
	// Source: docResource, the attrs and prior_attrs table: on delete attrs
	// is all null and prior_attrs holds the values before removal.
	src := awsProviders + `
resource_policy "aws_s3_bucket" "keep" {
  operations = ["delete"]
  enforce {
    condition     = attrs.bucket == null && prior_attrs.bucket != "logs"
    error_message = "the logs bucket must not be deleted"
  }
}
`
	plan := planJSON(t, rc{address: "aws_s3_bucket.l", typ: "aws_s3_bucket", actions: []string{"delete"}, before: map[string]any{"bucket": "logs"}})
	res := mustRun(t, src, plan)
	counts(t, res, 1, 0)
}

func TestOperationConstraints(t *testing.T) {
	plan := planJSON(t)
	// Source: docResource, "Operation constraints": delete cannot be combined
	// with create or no-op.
	mustFail(t, awsProviders+`
resource_policy "aws_s3_bucket" "x" {
  operations = ["delete", "create"]
  enforce { condition = true }
}
`, plan, "combines delete")

	// Source: docResource, "operations": a policy that references
	// prior_attrs must set operations.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  enforce { condition = attrs.size >= prior_attrs.size }
}
`, plan, "must set operations")

	// Source: docResource, "Default behavior": such a policy cannot use
	// operations = [] either.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  operations = []
  enforce { condition = attrs.size >= prior_attrs.size }
}
`, plan, "must set operations")

	// Source: docResource, "Operation constraints": prior_attrs cannot be
	// used with create or no-op.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  operations = ["update", "no-op"]
  enforce { condition = attrs.size >= prior_attrs.size }
}
`, plan, "prior_attrs")

	// Source: docResource, "operations": the four operation names.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  operations = ["read"]
  enforce { condition = true }
}
`, plan, `"read"`)
}

// --- enforcement levels ----------------------------------------------------

func TestEnforcementLevels(t *testing.T) {
	plan := planJSON(t, create("aws_ebs_volume.v", "aws_ebs_volume", map[string]any{"encrypted": false}))
	// Source: docResource, "enforcement_level": the default is mandatory,
	// which stops the operation.
	counts(t, mustRun(t, strings.Replace(encryptedPolicy, `enforcement_level = "mandatory"`, ``, 1), plan), 1, 0)
	// Source: docResource, "enforcement_level": advisory prints a warning.
	counts(t, mustRun(t, strings.Replace(encryptedPolicy, `"mandatory"`, `"advisory"`, 1), plan), 0, 1)
	// Source: issue2478: mandatory_overridable denies like mandatory.
	counts(t, mustRun(t, strings.Replace(encryptedPolicy, `"mandatory"`, `"mandatory_overridable"`, 1), plan), 1, 0)
	// Source: docResource, "enforcement_level": only three values exist.
	mustFail(t, strings.Replace(encryptedPolicy, `"mandatory"`, `"strict"`, 1), plan, `"strict"`)
}

func TestMultipleEnforceBlocks(t *testing.T) {
	// Source: docResource, "Multiple enforce blocks" and "enforce": if any
	// condition fails the policy fails with the corresponding messages.
	src := awsProviders + `
resource_policy "aws_s3_bucket" "security_requirements" {
  enforcement_level = "mandatory"

  enforce {
    condition     = attrs.versioning[0].enabled == true
    error_message = "S3 bucket versioning must be enabled."
  }

  enforce {
    condition     = attrs.server_side_encryption_configuration != null
    error_message = "S3 bucket must have server-side encryption configured."
  }

  enforce {
    condition     = attrs.acl != "public-read" && attrs.acl != "public-read-write"
    error_message = "S3 bucket must not have public ACL."
  }
}
`
	plan := planJSON(t, create("aws_s3_bucket.b", "aws_s3_bucket", map[string]any{
		"versioning": []any{map[string]any{"enabled": true}}, "server_side_encryption_configuration": nil, "acl": "public-read",
	}))
	res := mustRun(t, src, plan)
	counts(t, res, 2, 0)
	if res.Denials[0].Message != "S3 bucket must have server-side encryption configured." || res.Denials[1].Message != "S3 bucket must not have public ACL." {
		t.Fatalf("unexpected denials %+v", res.Denials)
	}
}

// --- values not known until apply ------------------------------------------

func TestUnknownCountsAsFailedAtItsLevel(t *testing.T) {
	src := awsProviders + `
resource_policy "aws_ebs_volume" "approved_kms_key" {
  enforcement_level = "mandatory"
  enforce {
    condition     = attrs.kms_key_id == "approved"
    error_message = "EBS volume must use the approved KMS key"
  }
}
`
	plan := planJSON(t, rc{address: "aws_ebs_volume.v", typ: "aws_ebs_volume", actions: []string{"create"},
		after: map[string]any{"encrypted": true}, afterUnknown: map[string]any{"kms_key_id": true}})
	// Source: issue2478: an unknown condition counts as failed at its own
	// level, naming the attribute. mandatory refuses.
	res := mustRun(t, src, plan)
	counts(t, res, 1, 0)
	if !strings.Contains(res.Denials[0].Message, "attrs.kms_key_id") || !strings.Contains(res.Denials[0].Message, "EBS volume must use the approved KMS key") {
		t.Fatalf("denial does not name the attribute: %+v", res.Denials[0])
	}
	// Source: issue2478: advisory warns.
	res = mustRun(t, strings.Replace(src, `"mandatory"`, `"advisory"`, 1), plan)
	counts(t, res, 0, 1)
	if !strings.Contains(res.Warnings[0].Message, "attrs.kms_key_id") {
		t.Fatalf("warning does not name the attribute: %+v", res.Warnings[0])
	}
}

func TestUnknownThroughGetResourcesNamesTheAttribute(t *testing.T) {
	// Source: issue2478 (unknown counts as failed, naming the attribute)
	// with the NIC example from docExamples: a new NIC's id is not known at
	// plan time, so the association lookup cannot be decided.
	plan := planJSON(t, rc{address: "azurerm_network_interface.new", typ: "azurerm_network_interface", actions: []string{"create"},
		after: map[string]any{"name": "nic"}, afterUnknown: map[string]any{"id": true}},
		create("azurerm_network_interface_security_group_association.a", "azurerm_network_interface_security_group_association",
			map[string]any{"network_interface_id": "something-else"}))
	res := mustRun(t, nicPolicy, plan)
	counts(t, res, 1, 0)
	if !strings.Contains(res.Denials[0].Message, "attrs.id") {
		t.Fatalf("denial does not name attrs.id: %+v", res.Denials[0])
	}
}

func TestUnknownFilterCountsAsFailed(t *testing.T) {
	// Source: docResource, "filter" narrows which resources a policy applies
	// to; issue2478 counts an unknown at plan time as failed at its level.
	src := awsProviders + `
resource_policy "aws_instance" "testing" {
  filter = attrs.tags.env == "testing"
  enforce {
    condition = attrs.instance_type == "t3.micro"
  }
}
`
	plan := planJSON(t,
		rc{address: "aws_instance.u", typ: "aws_instance", actions: []string{"create"},
			after: map[string]any{"instance_type": "m5.large"}, afterUnknown: map[string]any{"tags": true}},
		create("aws_instance.prod", "aws_instance", map[string]any{"instance_type": "m5.large", "tags": map[string]any{"env": "prod"}}),
		create("aws_instance.test", "aws_instance", map[string]any{"instance_type": "t3.micro", "tags": map[string]any{"env": "testing"}}),
	)
	res := mustRun(t, src, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Resource != "aws_instance.u" || !strings.Contains(res.Denials[0].Message, "attrs.tags") {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}
}

// --- locals ----------------------------------------------------------------

func TestLocals(t *testing.T) {
	// Source: docLocals, "Referencing locals".
	src := awsProviders + `
locals {
  max_size = 100
}

resource_policy "aws_ebs_volume" "size_check" {
  enforce {
    condition     = attrs.size <= local.max_size
    error_message = "EBS volume size must not exceed ${local.max_size} GB."
  }
}
`
	res := mustRun(t, src, planJSON(t,
		create("aws_ebs_volume.ok", "aws_ebs_volume", map[string]any{"size": 100}),
		create("aws_ebs_volume.big", "aws_ebs_volume", map[string]any{"size": 101})))
	counts(t, res, 1, 0)
	if res.Denials[0].Message != "EBS volume size must not exceed 100 GB." {
		t.Fatalf("unexpected message %q", res.Denials[0].Message)
	}

	// Source: docLocals, "Combining top-level and policy-scoped locals",
	// with core::contains replaced by == since core::contains is outside the
	// supported set.
	combined := awsProviders + `
locals {
  production_az = "us-east-1a"
  staging_az    = "us-west-2a"
}

resource_policy "aws_instance" "environment_region_check" {
  locals {
    is_production = attrs.tags.environment == "production"
    allowed_az    = local.is_production ? local.production_az : local.staging_az
  }

  enforce {
    condition     = attrs.availability_zone == local.allowed_az
    error_message = "Instance in ${attrs.tags.environment} must be in ${local.allowed_az}"
  }
}
`
	res = mustRun(t, combined, planJSON(t,
		create("aws_instance.p", "aws_instance", map[string]any{"availability_zone": "us-east-1a", "tags": map[string]any{"environment": "production"}}),
		create("aws_instance.s", "aws_instance", map[string]any{"availability_zone": "us-east-1a", "tags": map[string]any{"environment": "staging"}})))
	counts(t, res, 1, 0)
	if res.Denials[0].Message != "Instance in staging must be in us-west-2a" {
		t.Fatalf("unexpected message %q", res.Denials[0].Message)
	}
}

func TestNestedLocalReusingTopLevelNameIsAnError(t *testing.T) {
	// Source: docLocals says a policy-scoped local with the same name as a
	// top-level one is an error; docResource says it overrides. issue2478
	// makes it an error.
	mustFail(t, awsProviders+`
locals {
  limit = 1
}
resource_policy "aws_ebs_volume" "x" {
  locals {
    limit = 2
  }
  enforce { condition = attrs.size <= local.limit }
}
`, planJSON(t), `"limit"`)
}

func TestLocalsBlockRules(t *testing.T) {
	plan := planJSON(t)
	// Source: docResource, "locals": only one locals block per
	// resource_policy.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  locals {
    a = 1
  }
  locals {
    b = 2
  }
  enforce { condition = true }
}
`, plan, "only one locals block")
	// Source: docLocals, "Policy-scoped locals": they are only available to
	// the policy containing them.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  locals {
    a = 1
  }
  enforce { condition = true }
}
resource_policy "aws_ebs_volume" "y" {
  enforce { condition = local.a == 1 }
}
`, plan, `local "a" is not defined`)
	// Source: docLocals, "Top-level locals": defined outside any policy
	// block. A top-level local cannot see attrs.
	mustFail(t, awsProviders+`
locals {
  a = attrs.size
}
resource_policy "aws_ebs_volume" "x" {
  enforce { condition = true }
}
`, plan, "attrs is available only inside a resource_policy")
	// Locals that depend on each other in a loop cannot be evaluated.
	// Source: issue2478 (fail closed with an error naming the construct).
	mustFail(t, awsProviders+`
locals {
  a = local.b
  b = local.a
}
resource_policy "aws_ebs_volume" "x" {
  enforce { condition = true }
}
`, plan, "refers to itself")
}

func TestEachFileIsEvaluatedSeparately(t *testing.T) {
	// Source: docPolicyIndex: Terraform policy evaluates each policy file in
	// a directory separately, so one file's locals are not visible in
	// another.
	files := map[string]string{
		"a.policy.hcl": awsProviders + `
locals {
  max_size = 10
}
resource_policy "aws_ebs_volume" "a" {
  enforce { condition = attrs.size <= local.max_size }
}
`,
		"b.policy.hcl": awsProviders + `
resource_policy "aws_ebs_volume" "b" {
  enforce { condition = attrs.size <= local.max_size }
}
`,
	}
	_, err := run(t, files, planJSON(t))
	if err == nil || !strings.Contains(err.Error(), "b.policy.hcl") || !strings.Contains(err.Error(), `local "max_size" is not defined`) {
		t.Fatalf("expected b.policy.hcl to fail on local.max_size, got %v", err)
	}

	// The same policy name may appear in two files.
	files = map[string]string{
		"a.policy.hcl": encryptedPolicy,
		"b.policy.hcl": encryptedPolicy,
	}
	res, err := run(t, files, planJSON(t, create("aws_ebs_volume.v", "aws_ebs_volume", map[string]any{"encrypted": false})))
	if err != nil {
		t.Fatal(err)
	}
	counts(t, res, 2, 0)
	if res.Denials[0].Rule == res.Denials[1].Rule {
		t.Fatalf("rules from two files should differ: %q", res.Denials[0].Rule)
	}
}

// --- inputs ----------------------------------------------------------------

func TestInputs(t *testing.T) {
	plan := planJSON(t, create("aws_instance.i", "aws_instance", map[string]any{"tags": map[string]any{"environment": "prod"}}))
	// Source: docInput, "String input with default value".
	src := awsProviders + `
input "environment" {
  type        = string
  description = "The deployment environment"
  default     = "dev"
}

resource_policy "aws_instance" "env_tag_check" {
  enforce {
    condition     = attrs.tags.environment == input.environment
    error_message = "Instance must be tagged with environment: ${input.environment}"
  }
}
`
	res := mustRun(t, src, plan)
	counts(t, res, 1, 0)
	if res.Denials[0].Message != "Instance must be tagged with environment: dev" {
		t.Fatalf("unexpected message %q", res.Denials[0].Message)
	}
	// Source: docInput, "default": with no default and nullable false,
	// Terraform policy errors.
	mustFail(t, strings.Replace(src, `default     = "dev"`, ``, 1), plan, `input "environment"`)
	// Source: docInput, "type": required.
	mustFail(t, strings.Replace(src, `type        = string`, ``, 1), plan, "needs a type")
	// Source: docInput, "Complex object input" (the object type and
	// default; core::alltrue and core::keys are outside the supported set).
	obj := awsProviders + `
input "tagging_requirements" {
  type = object({
    required_tags = list(string)
    environment   = string
  })
  default = {
    required_tags = ["owner", "project"]
    environment   = "dev"
  }
}

resource_policy "aws_instance" "tag_compliance" {
  enforce {
    condition = core::length(input.tagging_requirements.required_tags) == 2 && input.tagging_requirements.environment == "dev"
  }
}
`
	counts(t, mustRun(t, obj, plan), 0, 0)
}

// --- the policy block ------------------------------------------------------

func TestPolicyBlock(t *testing.T) {
	plan := planJSON(t)
	body := `
resource_policy "aws_ebs_volume" "x" {
  enforce { condition = true }
}
`
	// Source: docPolicyBlock: a policy block with required_providers is
	// required in any file that contains resource policies.
	mustFail(t, body, plan, "needs a policy block")
	mustFail(t, "policy {\n}\n"+body, plan, "required_providers")
	// Source: docPolicyBlock, "Require minimum Terraform version":
	// terraform_config is outside the supported set (issue2478).
	mustFail(t, `
policy {
  required_providers {
    aws = { source = "hashicorp/aws" }
  }
  terraform_config {
    required_version = ">= 1.16.0"
  }
}
`+body, plan, "terraform_config")
	// Source: docPolicyBlock, "Provider source": required.
	mustFail(t, `
policy {
  required_providers {
    aws = { version = ">= 6.0.0" }
  }
}
`+body, plan, "needs a source")
	// A file holding nothing to evaluate fails closed (issue2478).
	mustFail(t, awsProviders, plan, "no resource_policy")
}

// --- functions and references ---------------------------------------------

func TestUnsupportedFunctionsAndReferences(t *testing.T) {
	plan := planJSON(t)
	// Source: docResource, "Use wildcard to match multiple resource types"
	// calls core::keys, which docFunctions lists under collection functions.
	keysPolicy := awsProviders + `
resource_policy "aws_*" "require_tags" {
  enforcement_level = "mandatory_overridable"

  enforce {
    condition     = attrs.tags != null && core::length(core::keys(attrs.tags)) > 0
    error_message = "All AWS resources must have at least one tag."
  }
}
`
	counts(t, mustRun(t, keysPolicy, planJSON(t,
		create("aws_instance.tagged", "aws_instance", map[string]any{"tags": map[string]any{"a": "1"}}),
		create("aws_instance.bare", "aws_instance", map[string]any{"tags": map[string]any{}}))), 1, 0)
	// Source: docLocals, "Policy-scoped locals for complex logic" calls
	// length without the core:: namespace; docFunctions lists library
	// functions under core::, so the bare name is an error naming it.
	mustFail(t, awsProviders+`
resource_policy "aws_cloudtrail" "s3_bucket_private" {
  locals {
    s3_bucket_acl = core::getresources("aws_s3_bucket_acl", {
      bucket = attrs.s3_bucket_name
    })
    is_private = length(local.s3_bucket_acl) > 0 && local.s3_bucket_acl[0].acl == "private"
  }
  enforce {
    condition     = local.is_private
    error_message = "S3 bucket associated with CloudTrail must be private"
  }
}
`, plan, `"length"`)
	// Unsupported references, blocks and arguments name themselves
	// (issue2478).
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  enforce { condition = data.foo.bar }
}
`, plan, `"data"`)
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  description = "nope"
  enforce { condition = true }
}
`, plan, `"description"`)
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  enforce {
    condition = true
    severity  = "high"
  }
}
`, plan, `"severity"`)
	mustFail(t, awsProviders+`
check "x" {
}
`, plan, `"check"`)
	// Source: docResource, "Policy label": unique within the file.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  enforce { condition = true }
}
resource_policy "aws_s3_bucket" "x" {
  enforce { condition = true }
}
`, plan, `"x" is already used`)
	// Source: docResource, "condition": required.
	mustFail(t, awsProviders+`
resource_policy "aws_ebs_volume" "x" {
  enforce {
    error_message = "m"
  }
}
`, plan, "needs a condition")
}

func TestGetResources(t *testing.T) {
	plan := planJSON(t,
		create("aws_instance.a", "aws_instance", map[string]any{"availability_zone": "us-east-1a", "tags": map[string]any{"environment": "production", "team": "x"}}),
		create("aws_instance.b", "aws_instance", map[string]any{"availability_zone": "us-east-1a", "tags": map[string]any{"environment": "staging"}}),
		create("aws_instance.c", "aws_instance", map[string]any{"availability_zone": "us-east-1b", "tags": map[string]any{"environment": "production"}}),
		rc{address: "aws_instance.gone", typ: "aws_instance", actions: []string{"delete"}, before: map[string]any{"availability_zone": "us-east-1a", "tags": map[string]any{"environment": "production"}}},
		create("aws_s3_bucket.one", "aws_s3_bucket", map[string]any{"bucket": "my-specific-bucket"}),
		create("aws_s3_bucket.two", "aws_s3_bucket", map[string]any{"bucket": "other"}),
	)
	// Source: docGetResources, "Filter by multiple attributes": the filter
	// matches on availability_zone and on the environment tag; one instance
	// (aws_instance.a) qualifies here. The deleted instance no longer exists
	// after the run.
	src := awsProviders + `
locals {
  tagged_instances = core::getresources("aws_instance", {
    availability_zone = "us-east-1a"
    tags = {
      environment = "production"
    }
  })
}

resource_policy "aws_instance" "production_instance_check" {
  filter = attrs.tags.environment == "production"

  enforce {
    condition     = core::length(local.tagged_instances) <= 0
    error_message = "count ${core::length(local.tagged_instances)}"
  }
}
`
	res := mustRun(t, src, plan)
	// Two production instances are evaluated (a and c); each sees one match.
	counts(t, res, 2, 0)
	for _, d := range res.Denials {
		if d.Message != "count 1" {
			t.Fatalf("unexpected message %q", d.Message)
		}
	}

	// Source: docGetResources, "Retrieve all resources of a type": an empty
	// filter returns every resource of the type.
	all := awsProviders + `
locals {
  all_s3_buckets = core::getresources("aws_s3_bucket", {})
}

resource_policy "aws_instance" "check_bucket_count" {
  enforce {
    condition     = core::length(local.all_s3_buckets) <= 1
    error_message = "Too many S3 buckets. Maximum allowed: 1, current: ${core::length(local.all_s3_buckets)}"
  }
}
`
	res = mustRun(t, all, plan)
	counts(t, res, 3, 0)
	if res.Denials[0].Message != "Too many S3 buckets. Maximum allowed: 1, current: 2" {
		t.Fatalf("unexpected message %q", res.Denials[0].Message)
	}

	// Source: docGetResources, "Filter resources by attribute".
	byName := awsProviders + `
locals {
  specific_bucket = core::getresources("aws_s3_bucket", {
    bucket = "my-specific-bucket"
  })
}

resource_policy "aws_s3_bucket" "check_bucket_exists" {
  enforce {
    condition     = core::length(local.specific_bucket) > 0
    error_message = "Required S3 bucket 'my-specific-bucket' not found in configuration."
  }
}
`
	counts(t, mustRun(t, byName, plan), 0, 0)
}

func TestGetResourcesCoverageWarning(t *testing.T) {
	// Source: docResource, "Warning for incomplete coverage": a policy that
	// calls core::getresources and leaves no-op out of operations loads
	// with a warning.
	src := strings.Replace(nicPolicy, `"require_nsg_association" {`, `"require_nsg_association" {
  operations = ["create", "update"]`, 1)
	res := mustRun(t, src, planJSON(t))
	counts(t, res, 0, 1)
	if !strings.Contains(res.Warnings[0].Message, "no-op") {
		t.Fatalf("unexpected warning %+v", res.Warnings[0])
	}
	// Source: same section: no warning with the default operations, and
	// none for calls in file-level locals.
	counts(t, mustRun(t, nicPolicy, planJSON(t)), 0, 0)
	fileLevel := awsProviders + `
locals {
  all = core::getresources("aws_s3_bucket", {})
}
resource_policy "aws_s3_bucket" "x" {
  operations = ["create"]
  enforce { condition = core::length(local.all) < 100 }
}
`
	counts(t, mustRun(t, fileLevel, planJSON(t)), 0, 0)
}

// --- matching and meta -----------------------------------------------------

func TestWildcardAndMeta(t *testing.T) {
	// Source: docResource, "Resource type": * matches all or part of the
	// resource name; "meta object attributes" gives module_path ("." for
	// the root), operation, provider_type and type.
	src := awsProviders + `
resource_policy "aws_*" "show_meta" {
  enforce {
    condition     = false
    error_message = "${meta.module_path}|${meta.operation}|${meta.provider_type}|${meta.type}|${meta.tfe_stack.stack_name == null}|${core::length(meta.tfe_workspace.tags)}"
  }
}
`
	plan := planJSON(t,
		create("aws_instance.root", "aws_instance", map[string]any{}),
		rc{address: "module.my-module.aws_s3_bucket.b", module: "module.my-module", typ: "aws_s3_bucket", actions: []string{"no-op"}, before: map[string]any{}, after: map[string]any{}},
		create("google_compute_instance.g", "google_compute_instance", map[string]any{}),
		rc{address: "data.aws_ami.a", mode: "data", typ: "aws_ami", actions: []string{"read"}, after: map[string]any{}},
	)
	res := mustRun(t, src, plan)
	counts(t, res, 2, 0)
	want := map[string]string{
		"aws_instance.root":                ".|create|aws|aws_instance|true|0",
		"module.my-module.aws_s3_bucket.b": "my-module|no-op|aws|aws_s3_bucket|true|0",
	}
	for _, d := range res.Denials {
		if want[d.Resource] != d.Message {
			t.Fatalf("%s: got %q, want %q", d.Resource, d.Message, want[d.Resource])
		}
	}
	for _, c := range []struct {
		pattern, typ string
		want         bool
	}{
		{"*", "aws_instance", true},
		{"aws_*", "aws_instance", true},
		{"aws_*", "google_compute_instance", false},
		{"*_instance", "aws_instance", true},
		{"aws_*_policy", "aws_iam_role_policy", true},
		{"aws_*_policy", "aws_iam_role", false},
		{"aws_instance", "aws_instance", true},
		{"aws_instance", "aws_instances", false},
	} {
		if got := matchType(c.pattern, c.typ); got != c.want {
			t.Errorf("matchType(%q, %q) = %v, want %v", c.pattern, c.typ, got, c.want)
		}
	}
}

func TestFilter(t *testing.T) {
	// Source: docResource, "Enforce instance type in testing environment".
	src := awsProviders + `
resource_policy "aws_instance" "testing" {
  operations        = ["create", "update"]
  enforcement_level = "mandatory"
  filter            = attrs.tags.env == "testing"

  enforce {
    condition     = attrs.instance_type == "t3.micro"
    error_message = "Only t3.micro instances are allowed in testing environments."
  }
}
`
	res := mustRun(t, src, planJSON(t,
		create("aws_instance.t1", "aws_instance", map[string]any{"instance_type": "m5.large", "tags": map[string]any{"env": "testing"}}),
		create("aws_instance.t2", "aws_instance", map[string]any{"instance_type": "t3.micro", "tags": map[string]any{"env": "testing"}}),
		create("aws_instance.p", "aws_instance", map[string]any{"instance_type": "m5.large", "tags": map[string]any{"env": "prod"}}),
	))
	counts(t, res, 1, 0)
	if res.Denials[0].Resource != "aws_instance.t1" {
		t.Fatalf("unexpected denial %+v", res.Denials[0])
	}
}

func TestInfoMessage(t *testing.T) {
	// Source: docResource, "Complete configuration example" and
	// "info_message": an informational message displayed whether the policy
	// passes or fails. choudoufu's result has denials and warnings only, so
	// on a failure the info_message follows the error_message, and on a
	// pass it is a warning starting "info: " (a choice recorded on
	// issue2496).
	src := awsProviders + `
resource_policy "aws_instance" "testing" {
  operations        = ["create", "update"]
  enforcement_level = "mandatory"
  filter            = attrs.tags.env == "testing"

  locals {
    allowed_type = "t3.micro"
  }

  enforce {
    condition     = attrs.instance_type == local.allowed_type
    error_message = "Only ${local.allowed_type} instances are allowed in testing environments."
    info_message  = "Checking instance type: ${attrs.instance_type}"
  }

  enforce {
    condition     = attrs.monitoring == true
    error_message = "Monitoring must be enabled for all instances."
  }
}
`
	res := mustRun(t, src, planJSON(t,
		create("aws_instance.t", "aws_instance", map[string]any{"instance_type": "m5.large", "monitoring": true, "tags": map[string]any{"env": "testing"}})))
	counts(t, res, 1, 0)
	want := "Only t3.micro instances are allowed in testing environments. (Checking instance type: m5.large)"
	if res.Denials[0].Message != want {
		t.Fatalf("got %q, want %q", res.Denials[0].Message, want)
	}

	// The same enforce block passing still shows its info_message.
	res = mustRun(t, src, planJSON(t,
		create("aws_instance.t", "aws_instance", map[string]any{"instance_type": "t3.micro", "monitoring": true, "tags": map[string]any{"env": "testing"}})))
	counts(t, res, 0, 1)
	if res.Warnings[0].Message != "info: Checking instance type: t3.micro" || res.Warnings[0].Resource != "aws_instance.t" {
		t.Fatalf("unexpected warning %+v", res.Warnings[0])
	}
}

// --- failing closed --------------------------------------------------------

func TestFailsClosed(t *testing.T) {
	// Source: issue2478, "Fail closed": a file that does not parse or an
	// evaluation error refuses the operation.
	mustFail(t, awsProviders+`resource_policy "aws_ebs_volume" "x" {`, planJSON(t), "p.policy.hcl")

	// Source: docPolicyIndex, "Nullability": reading through a null value is
	// an evaluation error.
	mustFail(t, awsProviders+`
resource_policy "aws_instance" "x" {
  enforce { condition = attrs.tags.env == "x" }
}
`, planJSON(t, create("aws_instance.i", "aws_instance", map[string]any{"tags": nil})), "null")

	// A condition that is not a boolean is an error (docResource,
	// "condition": a boolean expression).
	mustFail(t, awsProviders+`
resource_policy "aws_instance" "x" {
  enforce { condition = attrs.name }
}
`, planJSON(t, create("aws_instance.i", "aws_instance", map[string]any{"name": "web"})), "true or false")

	// A plan action the documentation does not describe (forget) is an
	// error for a policy that matches it (issue2478, fail closed).
	mustFail(t, encryptedPolicy, planJSON(t, rc{address: "aws_ebs_volume.f", typ: "aws_ebs_volume", actions: []string{"forget"}, before: map[string]any{}}), "forget")

	// An interrupted evaluation returns the context's error.
	dir := t.TempDir()
	p := filepath.Join(dir, "p.policy.hcl")
	if err := os.WriteFile(p, []byte(encryptedPolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	plan := planJSON(t, create("aws_ebs_volume.v", "aws_ebs_volume", map[string]any{"encrypted": true}))
	if _, err := New().Evaluate(ctx, &policy.Input{Dir: dir, Files: []string{p}, PlanJSON: plan}); err == nil {
		t.Fatal("expected an error from a cancelled context")
	}
}

func TestLength(t *testing.T) {
	// Source: docFunctions, core::length: the number of elements in a list,
	// map, or string.
	src := awsProviders + `
resource_policy "aws_instance" "x" {
  enforce {
    condition = core::length(attrs.name) == 3 && core::length(attrs.tags) == 2 && core::length(attrs.list) == 1 && core::length({}) == 0
  }
}
`
	counts(t, mustRun(t, src, planJSON(t, create("aws_instance.i", "aws_instance",
		map[string]any{"name": "web", "tags": map[string]any{"a": "1", "b": "2"}, "list": []any{1}}))), 0, 0)
}

func TestName(t *testing.T) {
	if New().Name() != "policy.hcl" {
		t.Fatalf("unexpected name %q", New().Name())
	}
}
