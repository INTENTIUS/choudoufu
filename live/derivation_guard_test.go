// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package residue

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/live/override"
)

// This file makes the project's most-repeated standing rule mechanical.
//
// The rule is "this is a generator; all work must be derived, and hand-wiring
// a named resource type is cheating". It has been violated and caught twice by
// adversarial reading and never once by CI, because until now it lived only in
// prose - in an agent brief and in whatever an orchestrator
// remembered to paste into a brief. Prose is re-read by whoever happens to
// read it, and this repository keeps discovering its prose was stale.
//
// What the rule cannot be, and why
// --------------------------------
//
// "Could the generic pass have derived this?" is not decidable by a test; it
// is the open problem the whole project is working on. So this guard does not
// try to judge whether a literal is justified. It makes the SURFACE explicit
// and bounded: every place a concrete aws_* type name appears in hand-written
// Go is registered here with a reason and an exact count, so adding one is a
// visible line in a diff next to a question, and removing one is a line that
// must also be claimed.
//
// The buckets were measured before the rule was written, not after. Over
// internal/live, tools, live, cmd and internal/command at 6da372bfd2 there are
// 7004 string literals that are exactly a provider type name:
//
//	3680  in _test.go files          - fixtures; a test naming a type is the test
//	2778  in *_generated.go files    - the generated tables; the whole product
//	 425  package-level table data   - hand tables, each already carrying prose
//	 125  inside a function body     - the decision positions, and the debt
//
// The prior this was written against guessed that the shape to catch was a
// literal in a `switch` or an `if`. Measured, there are ZERO of either. Every
// one of the 125 in-function literals is an index, and 119 of them are one
// idiom: `g.byType["aws_..."]` in tools/estate-gen, meaning "wire this
// argument to the cohort's own instance of this exact type". That idiom is
// what commit 4251066763 deleted from overrides_cohort_ecs_eks.go when
// siblingRef learned the plural <base>_arns shape generically - the canonical
// example of the rule this file exists to hold. The Code count below is
// therefore the number that carries the rule, and estate-gen holds 123 of it.
//
// Comments are deliberately not scanned. The walk is over the AST, so
// `// e.g. "aws_route"` in a doc comment is invisible here, which is correct:
// a comment is not control flow, and eight files carry exactly that.
//
// Known bound: a type name assembled at runtime evades this guard.
// TestNoTypeNameIsAssembledFromLiterals closes the literal half of that route;
// `"aws_" + someVariable` remains invisible and is exactly right, because
// every one of the seven sites doing that today is the generic derivation
// itself building a candidate name.

// typeLiteralSurface is one registered place a concrete provider type name is
// spelled out in hand-written Go, with the reason and the exact census.
type typeLiteralSurface struct {
	// Reason says why a derived value cannot stand here. It is the
	// ciExcludedPackages contract: a standing decision, not a parking space.
	Reason string

	// Data is the count of literals in package-level composite literals -
	// hand tables. A table of types with prose per entry is the sanctioned
	// form; tools/row-gen's identityAttrEvidence is its best specimen.
	Data int

	// Code is the count of literals inside a function body. These are the
	// decision positions - a lookup, a branch, a comparison keyed on one
	// named type - and this is the number the standing rule is about. It
	// should fall over time and each fall should be claimed.
	Code int
}

// estateGenCohortReason is shared by the 33 per-cohort override files. They
// are one mechanism, not 33 decisions, so they carry one reason.
//
// estate-gen renders the e2e cohort fixtures. Its typeOverrides tables are
// keyed by type by construction, and every entry already carries a Reasons
// string quoting the `terraform validate` error the override silences - the
// sanctioned form. The Code half is the debt: `g.byType["aws_..."]` reaches
// past the generic pass to name a sibling directly, and each one is a
// candidate for the treatment 4251066763 gave capacity_provider_arns.
const estateGenCohortReason = "estate-gen per-cohort typeOverrides: Data entries are the keyed override table, each carrying its own " +
	"Reasons string quoting the provider validation error it silences. Code entries are `g.byType[\"aws_...\"]` sibling " +
	"lookups that reach past the generic pass; each is derivation debt of the exact shape commit 4251066763 retired for " +
	"aws_ecs_daemon.capacity_provider_arns."

// typeLiteralSurfaces is the registry. Both directions are enforced: a file
// with literals and no entry fails, and an entry whose file is gone, whose
// literals are gone, or whose counts have moved in either direction fails too.
//
// Counts were produced by this file's own walk at 6da372bfd2, not copied from
// anywhere. To change one, say in the commit message which literal moved and
// why. A rising Code count is the thing this guard exists to make somebody
// argue for.
var typeLiteralSurfaces = map[string]typeLiteralSurface{
	// ---- product path -------------------------------------------------
	"internal/live/cone/cone.go": {
		Reason: "coManagedPairs (issue #1956): the cone plan's co-managed type-pair table, the research's own handling for " +
			"a type whose live state a second type also writes (inline versus separate rules: security group rules, " +
			"route table routes, role inline policies, Kubernetes labels). No provider schema says two types write " +
			"one object's state, so the pairs are hand-verified provider facts; a pair the table lacks is a cone that " +
			"misses a dependent the config graph does not show, and the guard's share limit is what bounds that.",
		Data: 32, Code: 0,
	},
	"internal/live/projection/scopedlisting.go": {
		Reason: "scopedListSpecs (issue #2232): the state cache's third vouch arm, one listing per parent scope compared " +
			"value by value against the cache. aws_route53_record is the one entry. Two facts in it no schema states: " +
			"which listed attributes the provider's read does not set from the live object (name is the FQDN on the " +
			"list side and the declared spelling on the read side; id, allow_overwrite and timeouts are never read), " +
			"and that an alias record names another resource's DNS name the zone listing does not vouch for. Both were " +
			"read from hashicorp/aws 6.59.0's record.go and record_list.go (resourceRecordFlatten is shared by the read " +
			"and the list). A type with no row reads exactly as before, so a missing row costs requests, never answers.",
		Data: 1, Code: 0,
	},
	"pkg/gcpsweep/typelist.go": {
		Reason: "typeLists and NotCovered (INTENTIUS/choudoufu#2264): the per-type GCP list for each labelled " +
			"server-assigned google type, so two creates of one object are both seen. Every other covered type is " +
			"derived in servicelist.go from pkg/identity's GoogleAssetImports Asset name (its parent collection is " +
			"the list call) and a per-host Services row, and that file names no type. These ten cannot take that " +
			"rule: google_vertex_ai_dataset, google_vertex_ai_tensorboard, google_service_directory_namespace and " +
			"google_recaptcha_enterprise_key have no GoogleAssetImports row (tools/gcp-row-gen records why in " +
			"importids_generated_google.go); google_transcoder_job and google_active_directory_domain have Asset " +
			"\"{{name}}\", which has no parent collection to list; google_vertex_ai_index, _index_endpoint, " +
			"_reasoning_engine and google_document_ai_schema are on regional hosts ({{region}}-aiplatform, " +
			"{{location}}-documentai) that a Services Root cannot spell, and adding their hosts would also move the " +
			"covered set off the list plunge shares (testdata/covered-types.txt). Each row is the provider's own " +
			"create collection and the API reference's list field, read at hashicorp/google 8.6.0. NotCovered's one " +
			"row is the server-assigned type with no list it can scope at plan time (its parent agent); " +
			"google_assured_workloads_workload left it for handwrittenlist.go in INTENTIUS/choudoufu#2274. " +
			"Code is 0: Covered and CoveredTypes are keyed lookups.",
		Data: 11, Code: 0,
	},
	"pkg/gcpsweep/handwrittenlist.go": {
		Reason: "handwrittenLists (INTENTIUS/choudoufu#2274, paired with INTENTIUS/plunge#19's gcplist/handwritten.go, " +
			"which lists the same three): the covered types servicelist.go's rule cannot derive because pkg/identity " +
			"holds no GoogleAssetImports row for them. google_sql_database_instance and google_container_cluster have " +
			"ratified Components rows and no Asset template; google_assured_workloads_workload has no row because " +
			"its documented Asset name //assuredworkloads.googleapis.com/{WORKLOAD} carries none of its import " +
			"format's parts (importids_generated_google.go records that). A row would not be enough either: what each " +
			"entry carries is a fact of its own list API that no committed artifact states, read from the API " +
			"reference and the Asset names page - Cloud SQL's Asset host is cloudsql.googleapis.com while its list " +
			"is at sqladmin, GKE is listed at locations/- and names each cluster from its own location field, and " +
			"Assured Workloads lists under the organization its required argument names. Code is 0: " +
			"HandwrittenImportID is a keyed lookup.",
		Data: 3, Code: 0,
	},
	"internal/live/discovery/directread.go": {
		Reason: "directReadTypes (issue #1046): the narrow, hand-verified registry of ServerAssigned types whose live " +
			"ARN a service mints deterministically from configuration's own arguments alone, so a targeted Import+Read " +
			"can settle a tag-index-lagged instance no listed object or estate-wide tag index can currently reach. " +
			"aws_iam_policy is the one entry: its own identity/table_generated.go row already says its ARN 'embeds the " +
			"name argument and, when path is set, that too', which is a fact about IAM's own ARN-minting behaviour, " +
			"not something a provider schema states as composable - the same class of hand-verified provider fact " +
			"internal/live/identity/parent.go's parentReadRemovable and internal/live/identity/docimportid.go's " +
			"VariadicTrailingImportIDTypes already carry a row each for. aws_iam_role was deliberately left out after " +
			"checking it: its own table row already reaches ClassConcrete through Components when `name` is present, " +
			"and reaches ClassNeedsDiscovery only when `name` is entirely absent (ServerAssignedIfAbsent) - in which " +
			"case configuration states no name to compose a candidate ARN from at all, so a row for it would be inert. " +
			"Growing this map past one entry is the same per-type provider-ARN verification, never a blanket " +
			"'ServerAssigned + Reason mentions ARN' string match, which the file's own comment on directReadTypes " +
			"explains is exactly the kind of guess this package refuses to make.",
		Data: 1, Code: 0,
	},
	"internal/live/discovery/discovery.go": {
		Reason: "iamServiceLinkedRoleSibling names the one pair, aws_iam_role and aws_iam_service_linked_role (issue #302). " +
			"IAM has no ListServiceLinkedRoles operation, so aws_iam_role's own native list call returns every " +
			"service-linked role too, right alongside the ordinary ones. This pair's ratified identity does not carry the " +
			"same ImportSyntax or IdentityAttrs the way defaultAdopterSiblings' three prefix-derived pairs do (aws_iam_role " +
			"imports by bare role name; aws_iam_service_linked_role's documented import ID is the role's ARN), so no " +
			"prefix-plus-table derivation covers it generically the way defaultAdopterSiblings covers #305's family. " +
			"tagging.go's iamRoleEntry already hand-curates the identical fact one join stage earlier, for the ARN-shape " +
			"leg rather than this native-list leg. Issue #394 added a second reader of the same one fact " +
			"(typeNeedsResourceObjectToRecompose, which asks the sweep-partition question 'is typeName either side of " +
			"this pair' from outside iamServiceLinkedRoleSibling) and moved both literals from a local const inside " +
			"the function to the two package-level consts iamRoleTypeName/iamServiceLinkedRoleTypeName so the second " +
			"reader could name the pair by identifier rather than retyping it - Code fell to 0 and Data rose to 2 " +
			"with no new literal surface. gauntlet:record-located-destroy (corpus-rds-complete-postgres's day2_remove " +
			"unit) added a second such pair the identical way: rdsClusterInstanceSibling names aws_db_instance and " +
			"aws_rds_cluster_instance, via the two package-level consts awsDBInstanceTypeName/" +
			"awsRDSClusterInstanceTypeName, for the same reason - live/mapping.json joins both to one CFN type " +
			"(AWS::RDS::DBInstance, an Aurora cluster member IS an RDS DB instance in AWS's own model, not a distinct " +
			"resource kind, so RDS has one DescribeDBInstances call covering both), and the pair fails " +
			"sameRatifiedIdentity for real (aws_db_instance reads ['identifier']; aws_rds_cluster_instance reads " +
			"['id','identifier']), so it needs the same hand-verified pair, not a generic derivation, exactly as " +
			"iamServiceLinkedRoleSibling's own pair does. Measured against live/mapping.json (2026-08-25): 21 CFN " +
			"types map more than one admitted TF type (46 types total, most of them aws_alb_*/aws_lb_* naming " +
			"aliases already excluded from this shape elsewhere) - each remaining pair needs its own " +
			"sameRatifiedIdentity verification before it could fold in here too, which is why this stays a " +
			"hand-verified pair-by-pair registry rather than a blanket same-CFN-type rule. Data rose to 4, Code " +
			"stayed 0.",
		Data: 4, Code: 0,
	},
	"internal/live/discovery/tagging.go": {
		Reason: "taggingAPITypeCoverage (issue #1144): where the Resource Groups Tagging API's search index holds a " +
			"type's objects, per type and per caller region. Three rows, one per IAM type #1134 measured against a " +
			"live account at scale 50 - aws_iam_role returned 0 in every region while iam:ListRoleTags showed 550 of " +
			"550 tagged; aws_iam_policy and aws_iam_instance_profile returned 500 each in us-east-1 and 0 in " +
			"us-east-2, IAM being global and indexing there. Each row carries its own Evidence string naming that " +
			"measurement, which is the sanctioned form. " +
			"Not derivable, and the two candidate derivations are both worse than the table. Deriving it from the " +
			"service prefix is what the file did BEFORE this issue, and #1134 is the measurement showing the prefix " +
			"is right for one of the three types and wrong for two; deriving it from live/floci-capabilities.json " +
			"would derive AWS's behaviour from an emulator, backwards on its face and the exact substitution " +
			"lex00/floci#205 (#1152) was filed about. No provider schema, no CloudFormation registry row and no " +
			"scraped doc states which regions GetResources indexes a service in - it is an operational property of " +
			"one AWS service, observable only by asking it. The remaining aws_iam_ types nobody has asked stay on " +
			"the prefix DEFAULT in taggingAPIServiceCoverage, which is a prefix and adds no literal here; a fourth " +
			"row appears only when a fourth type has been measured. " +
			"Code is 0 and must stay 0: every consumer goes through taggingAPICoverageFor, which is keyed lookup, " +
			"not a branch on a named type. " +
			"iamRoleEntry's own aws_iam_role/aws_iam_service_linked_role pair in arnJoinTable is a separate fact " +
			"one join stage earlier and names its types through discovery.go's package-level consts, which is why " +
			"it is counted there and not here.",
		Data: 3, Code: 0,
	},
	"internal/live/foreign/classify.go": {
		Reason: "foreign-resource matchTable: which argument makes a live resource the one a declared block means. Each entry's " +
			"justification is an AWS uniqueness guarantee (ELBv2 names unique per account/region, an SNS ARN built out of its " +
			"name), which no provider schema states, so it cannot be read off one.",
		Data: 10, Code: 0,
	},
	"internal/live/foreign/relation.go": {
		Reason: "foreign-resource relationTable (GitHub issue #2444): the server-assigned types matched through a bound " +
			"neighbour, each with the type it references, and for the route table the joining association type and the " +
			"data source its relation is read through at plan time. That a VPC has at most one attached internet gateway, " +
			"and that a route table is the one explicitly associated with a subnet (which the provider's route table data " +
			"source keyed by subnet_id answers, and the managed route table's listing does not carry), are EC2 facts no " +
			"provider schema states. aws_kms_key and aws_lb_listener stay out by ruling. " +
			"Code is 0: every consumer reads the rule, never a type name.",
		Data: 6, Code: 0,
	},
	"internal/live/harness/assumptions.go": {
		Reason: "SanctionedCredentialExclusions: the types with no admission route at all, because their identity IS " +
			"credential material and a marker goes in a tag rather than in the secret. Four at the start, shrunk to " +
			"two by the 2026-08-23 ruling (#365 ruling 5), which moved aws_iam_access_key and aws_iot_certificate to " +
			"internal/live/identity/located.go's toggle-gated exclusion below - they are admitted by default now, " +
			"through a route this ratchet's own check does not read, so its \"none of them is admitted\" claim would " +
			"be false for them. Grown back to three by issue #431's provider-wide credentialMaterial sweep " +
			"(tools/credential-sweep), which added aws_wafv2_api_key: not a fresh ruling on the maintainer's part but " +
			"a measurement that the code (LocatedType's sensitiveIdentityAttr check) already refused it unconditionally " +
			"with no ledger entry naming it. A ruling - or a measurement standing in the maintainer's place for a fact " +
			"the code already enforces - is the one thing that cannot be derived from a schema, and the assumption " +
			"exists precisely to fail when the veto set drifts away from what it names. Naming them here is the " +
			"check, not the hand-wiring. Exported (issue #418) so tools/readiness-gen can read it directly.",
		Data: 3, Code: 0,
	},
	"tools/azurerm-id-gen/dataplane.go": {
		Reason: "dataPlaneSpecs (issue #2206): the 19 azurerm 5.10.0 types whose id is a data-plane URL, keyed by type because " +
			"no id type states such an id's grammar (five hand-written ID() shapes, none a Segments() list). Each derived entry " +
			"is held at generation time to the string literals of the id type's ID(), to the names the resource's code uses " +
			"for the host, and to the id type its ARM-id argument's validator or Parse call names; a mismatch refuses the type. " +
			"Each refused entry carries its reason, which is the artifact's, not a gap in the table.",
		Data: 19, Code: 0,
	},
	"internal/live/identity/azure_resourcegroup.go": {
		Reason: "foreignResourceGroupWarnings (issue #1122): the Azure fence ruling defines an estate as the resource " +
			"groups it declares, so the warning has to recognise the block that declares a group. azurerm_resource_group " +
			"is that block by definition, not a cohort standing in for a schema property: no provider schema says " +
			"'this type is the scope other types live in', and the azapi spelling of the same thing is recognised by " +
			"its ARM type, Microsoft.Resources/resourceGroups, read from configuration. The second spelling is the " +
			"data source of the same name, read when a resource's group comes from data.azurerm_resource_group.",
		Data: 1, Code: 0,
	},
	"internal/command/live_plan_dataplane.go": {
		Reason: "keyVaultObjectTypes (issue #2205): the three Key Vault data-plane types (key, secret, certificate) the " +
			"plan's data-plane sweep lists at a vault's own URL, because Resource Graph does not index a vault's objects. " +
			"No provider schema says an azurerm type is a data-plane object inside another resource, so the set is a " +
			"hand-verified provider fact; the three in-function literals pick the collection for each type.",
		Data: 3, Code: 3,
	},
	"internal/live/discovery/dataplane.go": {
		Reason: "DataPlaneKind (issue #2205): maps each Key Vault collection (keys, secrets, certificates) to the azurerm " +
			"type its objects hold, and back, so the data-plane leg can file a listed object as the type configuration " +
			"declares. The collection-to-type pairing is a fact of Key Vault's data plane that no azurerm schema states.",
		Data: 0, Code: 6,
	},
	"pkg/identity/azure_recordcarried.go": {
		Reason: "AzureRecordCarriedTypes (maintainer ruling of 2026-10-23 on #2201, items 2 and 8; built by #2203): the 37 " +
			"azurerm parent-id settings objects admitted as record-carried BY DECLARATION, because each stores its " +
			"parent's ARM id as its own and has no tags argument, so no marker can name it. A declaration, not a " +
			"derivation: moving a type in or out of the list is a ruling.",
		Data: 37, Code: 0,
	},
	"pkg/identity/cloudflare_recordcarried.go": {
		Reason: "CloudflareRecordCarriedTypes (the approved Cloudflare identity row table): the 19 types of the Cloudflare " +
			"cold-start estate, admitted as record-carried BY DECLARATION with the import string the cloudflare v5 " +
			"provider accepts. Cloudflare serves no resource identity schema and none of the types has a tags map, so no " +
			"schema states the grammar; each was checked against the ids the estate's run paired. Moving a type in or " +
			"out, or changing a grammar, is a ruling.",
		Data: 19, Code: 0,
	},
	"pkg/identity/azure_serverminted.go": {
		Reason: "AzureServerMintedTypes (issue #2205, ruling of 2026-10-23 on #2201 item 4): the 17 azurerm types whose id " +
			"the server mints, held by hand because no committed artifact says per type which ids the server supplies; " +
			"the classification is #2147's trace of azurerm 5.10.0's Create functions. " +
			"TestAzureServerMintedRosterIsServed holds the roster to the committed schema-side facts. ReadByName marks the " +
			"three Key Vault members whose same-named azurerm data source, read with the block's name and vault, sets its id " +
			"to the versioned id the resource imports by (key_vault_secret_data_source.go's d.SetId at azurerm 5.10.0, and " +
			"the key's and certificate's alike); cold pairing reads it for an unmarked object.",
		Data: 17, Code: 0,
	},
	"tools/azurerm-id-gen/composite.go": {
		Reason: "composite and association id rules (issue #2204, ruling of 2026-10-23 on #2201): the 31 azurerm types whose " +
			"id joins two linked objects' ids with \"|\" (or is the subnet's own id), keyed by type because the pairing " +
			"and part order are read from each resource's Create at the pin. Each rule is checked against the importer, " +
			"the id types and the schema at generation time, and a failed check refuses the type with its reason.",
		Data: 31, Code: 0,
	},
	"pkg/identity/docimportid.go": {
		Reason: "VariadicTrailingImportIDTypes: aws_security_group_rule alone, the one type today whose documented " +
			"import grammar (\"SOURCE[_SOURCE]*\") ends in a variadic tail AND whose provider-side importer has " +
			"been verified, from hashicorp/terraform-provider-aws's own resourceSecurityGroupRuleImport source " +
			"(GitHub issue #384), to classify each trailing token by its own content rather than by position - a " +
			"fact about the provider's IMPORT FUNCTION that no schema and no scraped documentation states, so " +
			"neither resolveDocumentedImportID's schema-only view nor tools/row-gen's doc-only view can derive it. " +
			"variadicTrailingGroup, the only reader, is keyed generically off Component.SoleElement (reach: the " +
			"SoleElement population, one row today, `grep -c \"SoleElement: true\"` in table_generated.go) and " +
			"refuses any type not in this map regardless of shape; growing the map past this one entry is a " +
			"per-type provider-source verification, not a schema-derivable count.",
		Data: 1, Code: 0,
	},
	"internal/live/identity/located.go": {
		Reason: "strictSecretsLocatedExclusion: aws_iam_access_key and aws_iot_certificate, the maintainer's 2026-08-23 " +
			"ruling (the foundation-order ruling (#388), ruling 5) moving them off the four-type unconditional " +
			"veto this file carried before (live/HARNESS.md's credential-exclusions-are-sanctioned ratchet, a " +
			"three-entry set as of issue #431) onto the " +
			"same strict { secrets } toggle a RECORD_BACKED type's SecretMaterial already uses: stored by default, " +
			"refused under strict.Refuse. Kept a named list rather than a schema-derived one on purpose - the " +
			"2026-08-22 census this ruling cites (issue #365 population 2) measured against the real provider that " +
			"no schema fact tells a type whose secret a Read restores from one whose secret a Read loses forever, so " +
			"a generic identity.CredentialMaterial gate here would refuse types that need no refusing. A ruling is " +
			"the one thing that cannot be derived.",
		Data: 2, Code: 0,
	},
	"pkg/identity/parent.go": {
		Reason: "parentReadRemovable, parentListRecovered and foldParentTypes: hand-curated maps whose growth rule is written " +
			"into their own doc comments as \"one provider-behavior verification at a time\". The fact recorded is what a " +
			"live GetBucketPolicy- or GetRolePolicy-style read means when it finds nothing, which is provider behaviour " +
			"and not schema.",
		Data: 5, Code: 0,
	},
	"pkg/identity/cloudcontrol_hand.go": {
		Reason: "ccHands (issue #2286, moved from plunge's ccid_hand.go, plunge#15/#19/#31): the multi-part Cloud Control " +
			"identifiers whose Terraform import id is not the parts joined by the type's Components (aws_eip's " +
			"PublicIp|AllocationId imports by the allocation id alone, aws_ecs_service cuts names out of two ARNs). " +
			"Keyed by CloudFormation type, each naming its Terraform type; the build is the provider's own importer " +
			"grammar read against the registry's primary identifier order, which no schema states. A type missing " +
			"here falls back to the generic Components join, and CloudControlTranslation refuses where that does not fit.",
		Data: 10, Code: 0,
	},
	"pkg/identity/cloudcontrol_single.go": {
		Reason: "ccSinglePropRows, ccSingleBuilds and ccSingleUncovered (issue #2286, moved from plunge's ccid_single.go, " +
			"plunge#28): the single-part Cloud Control identifiers that are not the Terraform id, found by plunge#28's " +
			"audit comparing every covered type's CloudFormation primary identifier against its import id row. Which " +
			"model property holds the id (Id where the listing gives an ARN, an ARN where it gives a name), and which " +
			"ids need an account the model lacks, are provider importer facts no schema carries. Every type not listed " +
			"takes the identifier as the id, repaired by shape; the tables are rows only and no function branches on a type.",
		Data: 82, Code: 0,
	},
	"internal/live/lint/receipt_leaf.go": {
		Reason: "receiptType: live/RECEIPTS.md defines a receipt AS an aws_ssm_parameter under /tofu-receipts/. This is a " +
			"protocol constant this fork authored, not a claim about a provider type, and changing it changes the protocol.",
		Data: 1, Code: 0,
	},
	"internal/live/liveimport/generated_name.go": {
		Reason: "generatedForms (cold-start walk 3): how each hashicorp/random output appears inside a name (random_id's hex " +
			"is 2*byte_length hex digits after its prefix) and the import id the provider accepts for what appears " +
			"(random_id imports by b64_url, so hex 3a7a8ef5 imports as OnqO9Q). random_password (item J) imports by " +
			"its value, which generated_value.go reads back out of the paired argument that holds it. The provider's schema types every " +
			"output as a string and states neither fact; both are its registry docs for 3.9.0, the version " +
			"live/logical-schemas.json measures. Which reference is a generated value is derived, not listed: a managed " +
			"resource whose row is RecordBacked. A type or attribute with no row here still fits any non-empty text and " +
			"derives no import.",
		Data: 6, Code: 0,
	},
	"internal/live/importfill/importfill.go": {
		Reason: "fills (cold-start item J): which hashicorp/random arguments an import cannot carry and how the imported " +
			"value shows them. random_password and random_string import by the value alone and come back with every " +
			"other argument at its default (provider 3.7.2 ImportState), so special = false in configuration plans a " +
			"replacement of the value just imported. The value shows the setting (no special character in it), and " +
			"the provider's schema states neither the import's defaults nor what each argument means for the value. " +
			"random_id and random_uuid carry everything but keepers. A type with no row is left as its import set it.",
		Data: 4, Code: 0,
	},
	"internal/live/liveimport/pairing_properties.go": {
		Reason: "azurePropertyJoins (cold-start Azure walk): azurerm parses a role assignment's id with a hand parser, so " +
			"live/azurerm-ids.json, which the ARM type join is generated from, maps it to no ARM type, and its name is a " +
			"GUID azurerm generates, so no id renders from configuration. The row names the Resource Graph table its " +
			"objects are rows of and the arguments matched with a row's properties (scope, principalId, roleDefinitionId); " +
			"neither the provider schema nor the id table states that join. The match itself is generic over the row. " +
			"azurerm_role_definition joins the same way: a custom role definition is a row of that table and its name a " +
			"GUID azurerm generates, so the block is matched on its role name, assignable scopes and GUID. Its import id " +
			"is rendered from the id table's generated composite row, " +
			"`{scope}/providers/Microsoft.Authorization/roleDefinitions/{roleDefinitionId}|{scope}`, with the GUID " +
			"the paired row answers; the row names the attributes a paired row answers.",
		Data: 2, Code: 0,
	},
	"internal/live/liveimport/google_property_joins.go": {
		Reason: "googlePropertyJoins (cold-start Google walk): an alert policy's name is a number the Monitoring API gives " +
			"it, so its import id never renders from configuration. The row names the Cloud Asset type its policies are " +
			"listed as and the argument matched with a row's property (display_name against displayName); neither the " +
			"provider schema nor the asset names page states that join. The match itself is the generic property join " +
			"azurePropertyJoins uses, one row or none, more asked. google_monitoring_notification_channel joins the same " +
			"way; its row carries no type, so the entry names type for -ids to compare with the object read.",
		Data: 2, Code: 0,
	},
	"internal/live/liveimport/siblingowned.go": {
		Reason: "siblingWriters: which attachment-type instances write an aws_iam_role's managed_policy_arns and " +
			"inline_policy and an aws_iam_policy's attachment_count, so live-import's drift check can forgive a live " +
			"value that is exactly what the state's own siblings wrote after a stock apply recorded the parent. No " +
			"provider schema says one type's instance changes another type's computed attribute; the rows are the " +
			"provider's own documentation for those parent attributes, the same class of co-written fact " +
			"internal/live/cone/cone.go's coManagedPairs carries, but keyed to the attribute each writer moves, " +
			"which that table does not record. The two parent types are package-level consts beside it. A writer " +
			"missing here leaves its parent reported as drifted, which is the behaviour before the table.",
		Data: 7, Code: 0,
	},
	"internal/live/servicetags/iam.go": {
		Reason: "IAMRoutes (GitHub issues #1131, #1125 and #1477): which IAM tag-read operation answers for which resource type, " +
			"for the types an enumeration leg reaches and can never tag-read. Six entries, and the two halves of each are " +
			"held to different standards on purpose. WHICH types belong here is NOT hand data and is not trusted here: " +
			"internal/live/servicetags's TestIAMRoutesMatchTheDerivedSet recomputes the membership on every run from " +
			"live/mapping.json, live/registry.json and live/survey-full.json and fails if the table and the derivation " +
			"disagree in either direction, so a provider or artifact bump moves the table rather than leaving it stale. " +
			"It has one arm per enumeration leg and they are pairwise disjoint. The Cloud Control arm (#1131, aws_iam_instance_profile " +
			"and aws_iam_virtual_mfa_device): mapped and list-handler-input-free, CFN tagging.taggable false, provider " +
			"taggable true - #1129's SweepGapMarkerUnreadable condition restated from the artifacts. The native arm " +
			"(#1125, aws_iam_policy, aws_iam_role and aws_iam_user): provider taggable true AND list_resource true, so " +
			"internal/live/discovery's scanType is the leg that sees them, in the one service " +
			"discovery.TaggingAPIUnservedType names, so #266's tag-index join cannot supply what the list call dropped. " +
			"What is genuinely hand data is the other half: WHICH IAM operation reads an object of that type's tags and " +
			"which input field its identifier goes in. iam:ListInstanceProfileTags takes InstanceProfileName, " +
			"iam:ListMFADeviceTags takes SerialNumber - and for a virtual MFA device that serial number IS the ARN the " +
			"import identity already carries - iam:ListPolicyTags takes PolicyArn, iam:ListRoleTags takes RoleName and " +
			"iam:ListUserTags takes UserName. Facts about IAM's own API surface stated in AWS's API reference and in no " +
			"schema this repository holds. So is the fact that makes the native arm a gap at all, and IAM states that one " +
			"too, per operation: ListRoles documents \"this operation does not return the following attributes, even " +
			"though they are an attribute of the returned object: PermissionsBoundary, RoleLastUsed, Tags\", ListUsers " +
			"the same for PermissionsBoundary and Tags, and ListPolicies \"this operation does not return tags, even " +
			"though they are an attribute of the returned object\". live/registry.json records the CFN read handler's " +
			"permissions (iam:GetInstanceProfile) and nothing about a tag-read operation; the scraped provider docs " +
			"describe import IDs, not service operations. The op table cannot be widened by a rule, only by reading " +
			"another service's reference the same way, which is what makes each new service a decision rather than a sweep. " +
			"The service-list arm (#1477, aws_iam_service_linked_role): provider taggable true, list_resource false, and the " +
			"embedded roster's EnumerationSource false, so neither leg above ever sees it and the package's own IAMListRoutes " +
			"(list.go, below) is what enumerates it; its hand half is iam:ListRoleTags/RoleName again, with the name coming " +
			"from the listing rather than from the ARN the type imports by.",
		Data: 6, Code: 0,
	},
	"internal/live/servicetags/list.go": {
		Reason: "IAMListRoutes (GitHub issue #1477): which IAM LIST operation enumerates which resource type, for a type no " +
			"other enumeration leg reaches - no provider list resource, no Cloud Control list handler, and a service the " +
			"tag index does not hold. One entry. WHICH types belong here is NOT hand data: internal/live/servicetags's " +
			"TestIAMListRoutesMatchTheDerivedSet recomputes the membership from live/survey-full.json (taggable, no list " +
			"resource) and the embedded roster (EnumerationSource false) on every run and fails in both directions. What is " +
			"hand data is which IAM operation lists the type and which input narrows it: iam:ListRoles with " +
			"PathPrefix=/aws-service-role/, the path AWS's CreateServiceLinkedRole reference says every service-linked role " +
			"is created under and CreateRole may not use. No schema this repository holds records either fact; " +
			"live/registry.json says only that AWS::IAM::ServiceLinkedRole has no list handler.",
		Data: 1, Code: 0,
	},
	"live/residue.go": {
		Reason: "EmulatorBlocked (#26): which floci gap blocks which type, read off the e2e harnesses rather than " +
			"any artifact. Its own doc comment already says it is hand data. Shrinks as the emulator improves.",
		Data: 4, Code: 0,
	},
	"tools/row-gen/identityattr.go": {
		Reason: "identityAttrEvidence: the hand half of row-gen's criterion 3, every entry carrying the evidence actually " +
			"inspected. Already held exact by row-gen's own ratchet, which fails on both stale entries and undocumented " +
			"exceptions - this file is the same contract one level up.",
		Data: 8, Code: 0,
	},
	"tools/gcp-row-gen/handwritten.go": {
		Reason: "importerRulings (#2145 item 1): the 11 hand-written google importers that are custom code with no " +
			"ParseImportId regex (logging sinks and exclusions, organization policy, usage export bucket, project bucket " +
			"config), each read by hand for whether it accepts and keeps the id the create sets, which createread.go reads " +
			"at code level. What a strings.Split or a package regex in custom code accepts is not something the reader " +
			"evaluates, so it cannot be derived; each entry carries the fingerprint of the importer code it was read " +
			"against, and the generator refuses an entry whose code, create id or importer kind has moved, or that a " +
			"ParseImportId importer no longer needs.",
		Data: 11, Code: 0,
	},
	"tools/gcp-row-gen/assetnames.go": {
		Reason: "documentedAssets: the 20 labelled google types whose provider source at 8.6.0 states no Cloud Asset " +
			"Inventory name (handwritten, no cai_asset_name_format), each mapped by hand to the asset type Google's asset " +
			"names page lists for it, with a Basis field saying what the mapping rests on. Nothing in the provider source " +
			"names the asset type, so it cannot be derived; the host half is checked against the type's api_service_name, " +
			"and the derivation refuses an entry the page does not list or a type that no longer needs one. " +
			"22 -> 20 for #2145: the two instance templates left, because their labels map only labels the VMs " +
			"made from them (TypeFacts.LabelsPropagate), so they are not labelled types and the derivation refused them. " +
			"20 -> 21: google_project_service, a type with no labels whose enabled services the inventory lists as " +
			"serviceusage.googleapis.com/Service under the project's number; its importer is custom code that splits the " +
			"id on \"/\", so the entry also carries the import form read by hand and the importer fingerprint it was read " +
			"against, which the derivation holds it to.",
		Data: 21, Code: 0,
	},
	"tools/gcp-row-gen/importids.go": {
		Reason: "listedUnlabelled: google types with no labels given an Asset row from the Asset name their provider " +
			"source states, as a labelled type is. Which unlabelled types to give rows to is a choice of scope, not a " +
			"reading of the source: the row lets a listing pair a declared block with its object, and a type is added " +
			"when a listing needs it. The row itself is derived as every other. 1 -> 3: google_monitoring_alert_policy and " +
			"google_monitoring_notification_channel, whose objects the inventory lists under the project's number, for the " +
			"display-name join.",
		Data: 3, Code: 0,
	},

	"tools/survey-gen/untaggable_render.go": {
		Reason: "nonAWSAdmittedUntaggable (issue #326): a named ledger, not hand-wiring in the sense this file exists to " +
			"catch - it is the exact escape hatch contributing/LIVE-TABLES.md and tools/row-gen/annotations.json's own doc " +
			"comment describe, for a ruling that genuinely cannot be derived from live/survey-full.json. That artifact is " +
			"CloudFormation-registry-backed and by construction carries only the AWS provider's roster, so it has no row, " +
			"and never will, for a type belonging to a different provider entirely. kubernetes_cluster_role_binding, " +
			"kubernetes_config_map, kubernetes_namespace and kubernetes_storage_class are the first four admitted types " +
			"to cross that line; each entry's taggability was verified directly against the real, current " +
			"hashicorp/kubernetes provider schema (markers.Taggable/TagSurface reading - see tools/row-gen/annotations.json's " +
			"own rulings for these four types, which record the same finding) rather than derived from the AWS survey. " +
			"Retires the same way those four rulings' own Exit fields say: once there is a non-AWS analogue of " +
			"live/survey-full.json this derivation can read instead.",
		Data: 4, Code: 0,
	},
	"tools/floci-capability-gen/tagging.go": {
		Reason: "taggingRecipes: nine hand-verified probes of floci's tagging index. Each is a literal sequence of `aws` CLI " +
			"calls for one service - a create, a native tag read-back, a cleanup - which is an experiment against an emulator " +
			"and not something any provider artifact describes. Data and Code counts pair one to one: each recipe names its " +
			"type in the struct and again in the closure's own result. Rose from seven to nine for issue #881: " +
			"aws_iam_instance_profile and aws_iam_policy are the two types issue #1134 measured real AWS as indexing in " +
			"us-east-1 while floci indexes neither (lex00/floci#205, tracked as #1152), and a live probe is the only thing " +
			"that can say so per image digest - no provider artifact records what an emulator answers.",
		Data: 9, Code: 9,
	},
	"tools/wo-sweep/main.go": {
		Reason: "the two proven write-only instances (aws_s3_object.content, aws_iam_access_key.secret) probed raw so the " +
			"sweep's report can state whether its own derived buckets catch them. Naming them is the control in the " +
			"experiment; deriving them would make the check circular.",
		Data: 0, Code: 2,
	},
	"tools/row-gen/notimportable.go": {
		Reason: "notImportableExempt: aws_acm_certificate_validation, the one type issue #331's importable=false veto must not " +
			"act on. classify.go's 2026-08-17 ruling already admits it on the nameability axis (identity.Derivable resolves " +
			"certificate_arn from configuration, no Importer ever in that path); the importability gap is new evidence on a " +
			"different axis and reversing the ruling over it is the maintainer's call, not a mechanical veto tied to this fix.",
		Data: 1, Code: 0,
	},
	"tools/importer-probe/main.go": {
		Reason: "controlTypes: four types with a documented Import section (issue #331), probed alongside the " +
			"identity_schema_wire_only bucket - itself read at runtime from live/identity-sources.json, not hand-listed " +
			"here - to prove the discriminator reports HAS_IMPORTER for something known to have one. Same shape as " +
			"tools/wo-sweep's own positive control, immediately above: naming the control is the experiment, deriving it " +
			"would make the check circular.",
		Data: 4, Code: 0,
	},
	"tools/readiness-gen/build.go": {
		Reason: "noLocatedIdentityAttrTypes: three MarkerlessTypes members - aws_apigatewayv2_routing_rule, " +
			"aws_network_interface_permission, aws_notifications_event_rule - measured 2026-08-29 (issue #430) " +
			"against a live hashicorp/aws 6.59.0 pull to export no top-level string \"id\" at all, which " +
			"identity.LocatedType's bare-id fallback needs and this generator's other two static proxies " +
			"(identity.NotImportable, identity.IDNotProvenWholeTypes) cannot see. Same shape as this file's own " +
			"harness.SanctionedCredentialExclusions entry: a live-schema fact readiness-gen's committed inputs " +
			"cannot derive, named rather than guessed at. Plus, since issue #1600: kubernetesAwaitingRuling's four " +
			"names (kubernetes_cluster_role_binding, kubernetes_config_map, kubernetes_namespace, " +
			"kubernetes_storage_class) - every admitted Kubernetes-provider type today, none of which this " +
			"generator's AWS-only inputs (live/survey-full.json) carry a row for. It is not a taggability answer " +
			"this fork could compute and chose not to; it is a maintainer ruling still pending (the decision " +
			"package on #1600) over which of the four tiers this substrate's own label-surface marker maps to. " +
			"The ledger shrinks only as a ruling resolves a member into a real tier.",
		Data: 7, Code: 0,
	},

	// ---- the cohort roster --------------------------------------------
	"internal/live/cohorts/cohorts.go": {
		Reason: "the verification cohorts' pinned rosters (issue #699). Every literal is Data: 31 package-level " +
			"Cohort values, each naming the -types roster tools/estate-gen renders for that cohort and the " +
			"supporting types the render adds. Code is 0 and structurally has to stay 0 - the package holds no " +
			"branch, lookup or comparison keyed on a type name, only sorted lists and accessors over them. " +
			"These 711 literals are not new hand-wiring: they are the fixture inventory that until #699 lived in " +
			"31 committed live/e2e/estates/*/*.tf files, where this guard could not see them because it parses " +
			"Go. Deleting the trees moved the same names into Go source and this registry counts them for the " +
			"first time, which is why typeLiteralDataTotal jumps 454 -> 1165 in one step with Code unchanged. " +
			"They cannot be derived: the rosters are deliberately PINNED rather than recomputed from the " +
			"admission table, because a cohort whose roster followed admission growth would gain a resource " +
			"block as a side effect of ratifying a type in some other batch - the s3 cohort did exactly that " +
			"once, and a newly-mapped aws_s3control_multi_region_access_point walked into the acceptance tier " +
			"on a generator defect. Growing a cohort is an edit here, judged by an acceptance run. The Supporting " +
			"half is measured rather than chosen, and " +
			"tools/estate-gen's TestGeneratedCohortsMatchTheRecordedRoster holds all 711 to what the generator " +
			"actually renders, in both directions.",
		Data: 711, Code: 0,
	},

	// ---- estate-gen shared machinery ----------------------------------
	"tools/estate-gen/gen.go": {
		Reason: "iamRoleRefExpr and planCohort's `supporting[\"aws_iam_role\"]`: every cohort gets one shared IAM role donor, " +
			"because a required *_role_arn argument names another resource's ARN rather than its identity-table argument. " +
			"This is the one cross-cohort wire in the generic pass and it is Code, so it is visible here.",
		Data: 0, Code: 2,
	},
	"tools/estate-gen/overrides.go": {
		Reason: "the cross-cohort typeOverrides table plus six shared sibling-ref helpers (eksClusterNameRef, " +
			"cognitoUserPoolIDRef and friends). The helpers exist so the same `g.byType` lookup is spelled once rather than " +
			"per cohort; they are still Code, and each is a candidate for the generic treatment 4251066763 applied.",
		Data: 4, Code: 8,
	},

	// ---- estate-gen per-cohort overrides ------------------------------
	"tools/estate-gen/overrides_cohort_ai_location.go":          {Reason: estateGenCohortReason, Data: 21, Code: 1},
	"tools/estate-gen/overrides_cohort_apigateway.go":           {Reason: estateGenCohortReason, Data: 24, Code: 22},
	"tools/estate-gen/overrides_cohort_compute_platforms.go":    {Reason: estateGenCohortReason, Data: 13, Code: 0},
	"tools/estate-gen/overrides_cohort_connect_euc.go":          {Reason: estateGenCohortReason, Data: 11, Code: 1},
	"tools/estate-gen/overrides_cohort_data.go":                 {Reason: estateGenCohortReason, Data: 9, Code: 3},
	"tools/estate-gen/overrides_cohort_data_movement.go":        {Reason: estateGenCohortReason, Data: 22, Code: 8},
	"tools/estate-gen/overrides_cohort_databases.go":            {Reason: estateGenCohortReason, Data: 18, Code: 6},
	"tools/estate-gen/overrides_cohort_devtools.go":             {Reason: estateGenCohortReason, Data: 13, Code: 2},
	"tools/estate-gen/overrides_cohort_dynamodb_elasticache.go": {Reason: estateGenCohortReason, Data: 4, Code: 0},
	"tools/estate-gen/overrides_cohort_ec2_core.go":             {Reason: estateGenCohortReason, Data: 7, Code: 1},
	"tools/estate-gen/overrides_cohort_ec2_networking.go":       {Reason: estateGenCohortReason, Data: 12, Code: 0},
	"tools/estate-gen/overrides_cohort_ecs_eks.go":              {Reason: estateGenCohortReason, Data: 15, Code: 2},
	"tools/estate-gen/overrides_cohort_governance.go":           {Reason: estateGenCohortReason, Data: 13, Code: 1},
	"tools/estate-gen/overrides_cohort_iam_ecr.go":              {Reason: estateGenCohortReason, Data: 4, Code: 1},
	"tools/estate-gen/overrides_cohort_identity.go":             {Reason: estateGenCohortReason, Data: 19, Code: 3},
	"tools/estate-gen/overrides_cohort_iot.go":                  {Reason: estateGenCohortReason, Data: 4, Code: 0},
	"tools/estate-gen/overrides_cohort_lambda.go":               {Reason: estateGenCohortReason, Data: 4, Code: 0},
	"tools/estate-gen/overrides_cohort_media.go":                {Reason: estateGenCohortReason, Data: 2, Code: 0},
	"tools/estate-gen/overrides_cohort_messaging.go":            {Reason: estateGenCohortReason, Data: 8, Code: 4},
	"tools/estate-gen/overrides_cohort_networking_advanced.go":  {Reason: estateGenCohortReason, Data: 30, Code: 23},
	"tools/estate-gen/overrides_cohort_observability.go":        {Reason: estateGenCohortReason, Data: 21, Code: 5},
	"tools/estate-gen/overrides_cohort_rds.go":                  {Reason: estateGenCohortReason, Data: 10, Code: 5},
	"tools/estate-gen/overrides_cohort_remainder.go":            {Reason: estateGenCohortReason, Data: 9, Code: 1},
	"tools/estate-gen/overrides_cohort_route53_cloudfront.go":   {Reason: estateGenCohortReason, Data: 18, Code: 0},
	"tools/estate-gen/overrides_cohort_sagemaker.go":            {Reason: estateGenCohortReason, Data: 14, Code: 4},
	"tools/estate-gen/overrides_cohort_security.go":             {Reason: estateGenCohortReason, Data: 32, Code: 12},
	"tools/estate-gen/overrides_cohort_storage.go":              {Reason: estateGenCohortReason, Data: 13, Code: 1},
	"tools/estate-gen/overrides_cohort_stragglers.go":           {Reason: estateGenCohortReason, Data: 9, Code: 0},
	"tools/estate-gen/overrides_cohort_streaming.go":            {Reason: estateGenCohortReason, Data: 12, Code: 4},
}

const (
	// typeLiteralDataTotal and typeLiteralCodeTotal are the registry's sums,
	// pinned so that moving a count from one file to another - which every
	// per-file check passes individually - still has to be claimed.
	// 425 -> 424 on 2026-08-17: survey-gen's summaryOverrides lost its
	// aws_eip row when the "list + content match" token was renamed and the
	// eip's Path cell was corrected to marker, which is what actually binds
	// it. One literal deleted, none moved.
	// 424 -> 423, same day: survey-gen's opsExcluded lost
	// aws_acm_certificate_validation when the maintainer withdrew the
	// waiter exclusion. One literal deleted, none moved.
	// 423 -> 421 data, 125 -> 124 code, on 2026-08-18 (issue #136): deleted
	// the orphaned aws_lambda_layer_version override
	// (tools/estate-gen/overrides_cohort_lambda.go) - that type was
	// retracted from admission entirely by issue #249 (identity.MarkerlessTypes),
	// not merely unfixtured, so the override had nothing left to apply to.
	// Two Data literals (the map key and its NeedsSupporting: []string{"aws_s3_bucket"}
	// entry) and one Code-classed g.byType["aws_s3_bucket"] lookup inside
	// the deleted Apply closure, all deleted, none moved.
	// 421 -> 426 data, 124 -> 126 code, same day: apigateway's aws_lb was
	// missing both subnets and subnet_mapping (neither schema-Required),
	// so terraform validate refused it with "one of `subnet_mapping,subnets`
	// must be specified" - the same ExactlyOneOf-shaped gap this file's
	// header measured (live/import-grammar.json already extracts it as
	// aws_lb's own exclusive_groups entry, which estate-gen does not yet
	// consume generically). Two new typeOverridesApigateway entries
	// (aws_lb, aws_api_gateway_vpc_link) added five Data literals (two map
	// keys, three inside aws_api_gateway_vpc_link's
	// NeedsSupporting: []string{"aws_lb","aws_subnet","aws_vpc"}) and two
	// Code-classed g.byType[...] sibling lookups (aws_lb's Apply reads
	// "aws_subnet", aws_api_gateway_vpc_link's Apply reads "aws_lb").
	// 126 -> 128 code, 2026-08-19 (issue #302): internal/live/discovery/
	// discovery.go's new iamServiceLinkedRoleSibling names the one
	// aws_iam_role/aws_iam_service_linked_role pair as a function-body
	// const, because that pair's ratified identity does not match the way
	// defaultAdopterSiblings' three prefix-derived pairs do and so cannot
	// be derived the same way. Two Code literals, no Data, nothing moved.
	// 426 -> 430 data, 2026-08-19 (issue #331 follow-up): new
	// tools/importer-probe/main.go's controlTypes, four fixed positive
	// controls (aws_iam_role, aws_s3_bucket, aws_iam_role_policy_attachment,
	// aws_security_group) proving the tool's Importer discriminator reports
	// HAS_IMPORTER for something known to have one. The tool's actual
	// subject - the identity_schema_wire_only bucket - is read from
	// live/identity-sources.json at runtime rather than hand-listed, so
	// this file gains only the control set, same shape as tools/wo-sweep's
	// own two-literal control immediately above it in the registry. Four
	// Data literals added, no Code, nothing moved.
	// 430 -> 431 data, 2026-08-20 (issue #331's derived fix): new
	// tools/row-gen/notimportable.go's notImportableExempt, one entry -
	// aws_acm_certificate_validation, the type the new importable=false veto
	// must not act on because classify.go already rules it admitted on a
	// different axis (nameability). One Data literal added, no Code, nothing
	// moved.
	// 431 -> 435 data, 2026-08-20 (issue #326, merged after #331): new
	// tools/survey-gen/untaggable_render.go's nonAWSAdmittedUntaggable, a
	// named ledger ruling taggability for the first four non-AWS admitted
	// types (the Kubernetes provider's kubernetes_cluster_role_binding,
	// kubernetes_config_map, kubernetes_namespace, kubernetes_storage_class)
	// live/survey-full.json structurally has no row for and never will.
	// Four Data literals added, no Code, nothing moved.
	// 435 -> 437 data, 2026-08-22 (issue #365 population 2): new
	// internal/live/identity/located.go's sanctionedCredentialExclusion, two
	// entries - aws_iam_access_key, aws_iot_certificate, the markerless
	// subset of the maintainer's four sanctioned credential exclusions,
	// honored on the located route now that its general credential veto was
	// narrowed to the identity attributes it actually records. Two Data
	// literals added, no Code, nothing moved.
	// 437 -> 435 data, 2026-08-23 (issue #365 ruling 5): the same two
	// literals stay in internal/live/identity/located.go (renamed
	// sanctionedCredentialExclusion -> strictSecretsLocatedExclusion, same
	// two names, so that file's own count is unchanged), but
	// internal/live/harness/assumptions.go's SanctionedCredentialExclusions
	// drops the two literal type names it carried for them - they moved off
	// that unconditional, admission-table-wide ratchet onto a
	// strict{secrets}-gated one, so the harness ratchet's own four-entry
	// list shrinks to two. Two Data literals removed, no Code, nothing
	// else moved.
	// 435 -> 436 data, 2026-08-23 (issue #384): new
	// internal/live/identity/docimportid.go's VariadicTrailingImportIDTypes,
	// one entry - aws_security_group_rule, the ratified allowlist recording
	// that this type's provider-side importer is verified, from the
	// provider's own source, to classify its documented import grammar's
	// variadic trailing tokens by content rather than by position. One
	// Data literal added, no Code, nothing moved.
	// 436 -> 438 data, 128 -> 126 code, 2026-08-23 (issue #394): internal/live/discovery/
	// discovery.go's iamServiceLinkedRoleSibling loses its two-literal
	// function-body const; iamRoleTypeName and iamServiceLinkedRoleTypeName
	// carry the same pair as package-level consts instead, so
	// typeNeedsResourceObjectToRecompose (issue #394's sweep-partition
	// helper, which needs to ask "is typeName either side of this pair"
	// from outside iamServiceLinkedRoleSibling) can name it by identifier
	// rather than retyping the two literals a second time. Two literals
	// moved from Code to Data, none added or deleted.
	// 438 -> 440 data, 2026-08-25 (gauntlet:record-located-destroy,
	// corpus-rds-complete-postgres's day2_remove unit): internal/live/discovery/
	// discovery.go gains a second overlapping-list-call companion pair,
	// rdsClusterInstanceSibling (aws_db_instance / aws_rds_cluster_instance,
	// the same shape iamServiceLinkedRoleSibling's own pair is), named via
	// two new package-level consts, awsDBInstanceTypeName and
	// awsRDSClusterInstanceTypeName, following the identical Data-not-Code
	// precedent the entry above already set. Two Data literals added, no
	// Code, nothing moved.
	// 440 -> 443 data, 126 -> 127 code, 2026-08-29 (issue #432): two
	// fixture bugs found triaging the acceptance cohorts, each fixed with a
	// new typeOverrides entry rather than a hand-edit, following this
	// file's own "regenerate, never hand-edit" rule.
	// tools/estate-gen/overrides_cohort_identity.go gained one entry -
	// aws_iam_saml_provider, whose saml_metadata_document the generic
	// pass's 11-character placeholder failed the provider's own
	// 1000-character minimum against. One Data literal (the map key), no
	// Code, no NeedsSupporting.
	// tools/estate-gen/overrides_cohort_storage.go gained one entry -
	// aws_fsx_lustre_file_system, whose import_path was wired to a bare
	// sibling reference with no "s3://" prefix (seedFromExample drops the
	// literal template text around a doc example's interpolated
	// reference). Fixed with a NeedsSupporting: []string{"aws_s3_bucket"}
	// entry plus a g.byType["aws_s3_bucket"] sibling lookup in its Apply
	// closure - the same shape this log's apigateway entry above already
	// used for aws_api_gateway_vpc_link's aws_lb lookup, and the same
	// class of debt commit 4251066763 generically retired for the plural
	// <base>_arns shape; a generic fix here would mean teaching
	// seedFromExample to keep a doc example's literal template text around
	// an interpolated reference, which is broader than one type and out of
	// #432's scope. Two Data literals (the map key and the NeedsSupporting
	// entry), one Code literal, nothing moved.
	// 443 -> 444 data, 2026-08-28 (issue #431): internal/live/harness/
	// assumptions.go's sanctionedCredentialExclusions gains aws_wafv2_api_key,
	// measured by issue #431's provider-wide credentialMaterial sweep
	// (tools/credential-sweep) as already unconditionally refused by
	// LocatedType's sensitiveIdentityAttr check, with no ledger entry naming
	// it - a third type with no admission route at all, not a fourth kind of
	// veto. One Data literal added, no Code, nothing moved.
	// 444 -> 447 data, 2026-08-29 (issue #430): new tools/readiness-gen/build.go's
	// noLocatedIdentityAttrTypes, three entries - aws_apigatewayv2_routing_rule,
	// aws_network_interface_permission, aws_notifications_event_rule - found by
	// issue #430's full re-evaluation of the 159-type MarkerlessTypes population
	// against a live hashicorp/aws 6.59.0 pull (CHOUDOUFU_LIVE_SCHEMAS=1's
	// TestLocatedTypePopulation): three types classify's static locatedApprox
	// proxy called in-contract that identity.LocatedType itself already refuses,
	// because none of the three exports a top-level string "id" and
	// identity.LocatedIdentityPlanFor's bare-id fallback has nothing to read.
	// The same live-schema-fact-classify-cannot-derive shape as this file's own
	// harness.SanctionedCredentialExclusions entry. Three Data literals added,
	// no Code, nothing moved.
	// 447 -> 452 data, 127 -> 129 code, 2026-08-30 (issue #554): three
	// fixture bugs found triaging estate-gen's own output against
	// terraform validate + a real floci apply. overrides_cohort_devtools.go
	// gains one entry - aws_codeartifact_domain_permissions_policy, whose
	// policy_document the schema leaves Optional even though the provider
	// requires it - one Data literal (the map key), no Code.
	// overrides_cohort_ecs_eks.go gains three entries: aws_dynamodb_table
	// (found regenerating this cohort, unrelated to the ecs_eks fix itself:
	// a pre-existing seedFromExample gap drops a repeated block's second
	// and third elements, so this table's own doc-example
	// GameTitle/TopScore attribute blocks - both referenced by its
	// range_key and global_secondary_index - never landed; reconstructed
	// in full since an override suppresses seedFromExample for its whole
	// type - one Data literal, the map key, no Code), aws_ecs_task_definition
	// (a NeedsSupporting resource for aws_ecs_service's own missing
	// task_definition - one Data literal, the map key, no Code), and
	// aws_ecs_service (wired to the new supporting resource via a
	// g.byType["aws_ecs_task_definition"] lookup inside its own Apply -
	// two Data literals, the map key and the NeedsSupporting entry naming
	// aws_ecs_task_definition, one Code literal for the lookup).
	// overrides_cohort_identity.go gains no new entry, but
	// aws_cognito_identity_pool_roles_attachment's existing Apply gains one
	// g.byType["aws_cognito_identity_pool"] sibling lookup, replacing a
	// hardcoded fake identity_pool_id the generic pass's own siblingRef
	// would have resolved correctly if the override had not been shadowing
	// it - one Code literal, no Data. Five Data literals added (1 devtools +
	// 4 ecs-eks), two Code literals added (1 ecs-eks + 1 identity), nothing
	// moved or removed.
	// 454 -> 1165 data, code unchanged at 129, on 2026-09-06 (issue #699):
	// internal/live/cohorts/cohorts.go registered for the first time, with
	// all 711 of its literals in Data and none in Code. Nothing moved and
	// nothing was added by hand - the same 711 type names were already in
	// the tree, in the 31 committed live/e2e/estates/*/*.tf cohort files
	// that this guard never saw because it parses Go. #699 deleted those
	// trees (the cohorts render at run time now) and kept their rosters in
	// Go, so the names became visible here. Read Code, not Data, for the
	// signal this file exists to carry: Code is the standing rule's number
	// and it did not move.
	// 1165 -> 1166 data, code unchanged at 129, on 2026-09-11 (issue
	// #1046): internal/live/discovery/directread.go registered for the
	// first time, one Data literal ("aws_iam_policy" as directReadTypes'
	// sole map key) and no Code literal - the fallback dispatches on the
	// map, never on a name compared inline.
	// 1166 -> 1168 data, 129 -> 131 code, on 2026-09-15 (issue #881):
	// tools/floci-capability-gen/tagging.go's taggingRecipes gains probes for
	// aws_iam_instance_profile and aws_iam_policy - two names in the struct
	// literals and the same two again in their closures' results, which is
	// why Data and Code move together by the same two. Code moving is the
	// number that is supposed to hurt, so: these are not a dispatch on a
	// name. They are the experiment itself. Issue #1134 measured real AWS
	// indexing both types through GetResources in us-east-1 while floci
	// indexes neither (lex00/floci#205, tracked as #1152), and the only way
	// to state that per image digest is to create one tagged object of each
	// type with its own service API and see whether the index echoes it. No
	// provider artifact records what an emulator answers.
	// 1168 -> 1170 data, code unchanged at 131, on 2026-09-16 (issue
	// #1131): internal/live/servicetags/iam.go registered for the first
	// time, two Data literals (aws_iam_instance_profile and
	// aws_iam_virtual_mfa_device, the two keys of IAMRoutes) and no Code
	// literal - the leg dispatches on the map and never compares a name
	// inline. Code is the number that is supposed to hurt and it did not
	// move. The MEMBERSHIP of those two keys is not hand data either:
	// internal/live/servicetags's TestIAMRoutesMatchTheDerivedSet
	// recomputes it from live/mapping.json, live/registry.json and
	// live/survey-full.json on every run and fails in both directions.
	// What is hand data is which IAM operation reads each type's tags and
	// which input field takes the identifier, which AWS states in its API
	// reference and no artifact here holds.
	// 1170 -> 1173 data, code unchanged at 131, on 2026-09-17 (issue
	// #1125): the same file's IAMRoutes gains aws_iam_policy, aws_iam_role
	// and aws_iam_user. Code did not move again, and for the same reason:
	// the leg still dispatches on the map and internal/live/discovery's
	// scanType calls serviceTagRead with no type name anywhere in its
	// control flow. Membership is still not hand data -
	// TestIAMRoutesMatchTheDerivedSet gains a second arm for these three
	// (provider taggable AND list_resource, in the one service the tagging
	// index does not serve) and derives exactly them. The hand half grows
	// by three operation/input-field pairs: iam:ListPolicyTags/PolicyArn,
	// iam:ListRoleTags/RoleName, iam:ListUserTags/UserName. They are
	// wired here rather than three files over because the Cloud Control
	// leg never sees these types at all: each has a native provider list
	// resource, so scanType enumerates them, and IAM's own list operations
	// document dropping tags ("this operation does not return the
	// following attributes, even though they are an attribute of the
	// returned object: ... Tags" - ListRoles, botocore 1.43.70).
	// 1176 -> 1178 data, code unchanged at 131, on 2026-09-21 (issue
	// #1477): internal/live/servicetags/iam.go's IAMRoutes gains
	// aws_iam_service_linked_role (one more table literal) and the same
	// package's new list.go registers for the first time with one table
	// literal, IAMListRoutes' sole key. Code did not move: the new
	// discovery leg (internal/live/discovery/servicelist.go) dispatches
	// on Request.ServiceList's route table and names no type anywhere in
	// its control flow, and neither does the sweep-routing change in
	// nativeSweepReaches. Membership of both keys is derived -
	// TestIAMRoutesMatchTheDerivedSet gains a third arm and
	// TestIAMListRoutesMatchTheDerivedSet is that arm alone - from the
	// survey's taggable and list_resource signals and the roster's
	// EnumerationSource. The hand half is one operation/input pair,
	// iam:ListRoles/PathPrefix, and the reserved path it names.
	// 1178 -> 1182 data, code unchanged at 131, on 2026-09-26 (issue #1600):
	// tools/readiness-gen/build.go's new kubernetesAwaitingRuling registers
	// four table literals, the whole current roster of admitted
	// Kubernetes-provider types. Code did not move: classifyNonAWS branches
	// on the map, not on any type name in its own control flow. Membership
	// is not derivable from this generator's other committed inputs
	// (live/survey-full.json is AWS-only) and is not a taggability answer
	// this fork could compute either way - it is a maintainer ruling still
	// open on #1600 over which tier the Kubernetes label surface maps to.
	// 1182 -> 1180 data, code unchanged at 131, on 2026-10-03 (issue #696):
	// survey-gen's path taxonomy and live/SURVEY.md were retired, and with
	// them the two hand ledgers that only fed that taxonomy -
	// tools/survey-gen/classify.go's opsExcluded (aws_iam_access_key) and
	// tools/survey-gen/render.go's summaryOverrides
	// (aws_iam_role_policy_attachment). Both registry entries went too. Two
	// Data literals deleted, none moved.
	// 1180 -> 1212 data, code unchanged, on 2026-10-13 (issue #1956): the
	// cone plan's co-managed type-pair table, sixteen pairs of hand-verified
	// provider facts no schema states (internal/live/cone/cone.go).
	// 1212 -> 1219 data, code unchanged, on 2026-10-17: live-import's
	// siblingWriters table (internal/live/liveimport/siblingowned.go), five
	// IAM attachment types that write a parent's computed attributes plus
	// the two parent types, aws_iam_role and aws_iam_policy. Seven new Data
	// literals, none moved.
	// 1219 -> 1241 data, code unchanged, on 2026-10-20 (#2139 item 7
	// follow-up): gcp-row-gen's documentedAssets, the 22 labelled google
	// types whose provider source states no Asset name, each mapped by hand
	// to the asset type Google's asset names page lists for it. 22 new Data
	// literals, none moved.
	// 1241 -> 1239 data, code unchanged, on 2026-10-20 (#2145): the two
	// instance templates leave documentedAssets, since their labels map only
	// labels the VMs made from them and they are no longer labelled types.
	// Two Data literals removed, none moved.
	// 1239 -> 1250 data, code unchanged, on 2026-10-20 (#2145 item 1):
	// gcp-row-gen's importerRulings, 11 hand-read custom importers. 11 new
	// Data literals, none moved.
	// 1250 -> 1251 data, code unchanged, merging the Azure lane (issue #1122,
	// 2026-10-19): the
	// Azure fence's foreign-resource-group warning names
	// azurerm_resource_group once, as a package-level const, because the
	// ruling defines an estate as the groups it declares
	// (internal/live/identity/azure_resourcegroup.go).
	// 1251 -> 1270 data, code unchanged, on 2026-10-24 (#2206):
	// tools/azurerm-id-gen/dataplane.go's dataPlaneSpecs, the 19 data-plane
	// URL types, 19 new Data literals, none moved.
	// 1270 -> 1358 data and 131 -> 140 code on 2026-10-23: five files the
	// Azure lane added were never registered: internal/command/live_plan_dataplane.go
	// (3 / 3), internal/live/discovery/dataplane.go (0 / 6),
	// internal/live/identity/azure_recordcarried.go (37 / 0),
	// internal/live/identity/azure_serverminted.go (17 / 0) and
	// tools/azurerm-id-gen/composite.go (31 / 0). 88 new Data and 9 new Code
	// literals, none moved.
	// 1358 -> 1359 data, code unchanged, on 2026-10-24 (#2232):
	// internal/live/projection/scopedlisting.go's scopedListSpecs row for
	// aws_route53_record, one new Data literal, none moved.
	// 1359 -> 1371 data, code unchanged, on 2026-10-25 (#2264):
	// pkg/gcpsweep/typelist.go (12 / 0), the ten hand-listed
	// server-assigned GCP types and NotCovered's two, never registered when
	// the file landed. 12 new Data literals, none moved.
	// 1371 -> 1373 data, code unchanged, on 2026-10-26 (#2274):
	// pkg/gcpsweep/handwrittenlist.go (3 / 0), Cloud SQL, GKE
	// clusters and Assured Workloads listed per type, never registered when
	// the file landed; google_assured_workloads_workload moved there out of
	// typelist.go's NotCovered (12 -> 11). 2 new Data literals, 1 moved.
	// 1373 -> 1465 data, code unchanged, on 2026-10-26 (#2286):
	// pkg/identity/cloudcontrol_hand.go (10 / 0) and
	// cloudcontrol_single.go (82 / 0), plunge's Cloud Control id tables
	// moved into pkg/identity and never registered when they landed. The
	// single-part property rows were built inside a func literal (73 read
	// as in-function); they are now the package-level ccSinglePropRows,
	// table rows either way. adopt.go's one kubernetes_manifest comparison
	// (#2287) became markers.ManifestSurface on the schema, so Code stays.
	// 92 new Data literals, none moved.
	// 1465 -> 1467 data, code unchanged (#2444):
	// internal/live/foreign/relation.go's relationTable (2 / 0), the
	// internet gateway row and the VPC it references. The route table row
	// (3 more) landed and came out again in the same issue: its listing
	// carries no associations to read. 2 new Data literals, none moved.
	// 1467 -> 1471 data, code unchanged (#2444):
	// internal/live/foreign/relation.go's relationTable (2 -> 6 / 0), the
	// route table row back with a plan-time read: the type itself, the
	// association type that joins it to a subnet, the subnet type, and the
	// route table data source read by the subnet's live id. 4 new Data
	// literals, none moved.
	// 1471 -> 1476 data, code unchanged (cold-start walk 3): "random" joined
	// providerTypeLiteral, and internal/live/liveimport/generated_name.go's
	// generatedForms (5 / 0) is the one hand-written file it reaches: the
	// five hashicorp/random types whose output a name can hold. 5 new Data
	// literals, none moved.
	// 1476 -> 1481 data, code unchanged (cold-start item J): random_password
	// joined generatedForms (6 / 0), and internal/live/importfill/importfill.go
	// (4 / 0) is the random types whose import leaves arguments at their
	// defaults. 5 new Data literals, none moved.
	// 1481 -> 1482 data, code unchanged (cold-start Azure walk):
	// internal/live/liveimport/pairing_properties.go's azurePropertyJoins
	// (1 / 0), the role assignment's join to its Resource Graph rows.
	// 1482 -> 1501 data, code unchanged (cold-start Cloudflare): cloudflare
	// joined providerTypeLiteral, and pkg/identity/cloudflare_recordcarried.go
	// (19 / 0), the approved Cloudflare identity row table, is the one
	// hand-written file it reaches. 19 new Data literals, none moved.
	// 1501 -> 1503 data, code unchanged (cold-start Google asset rows):
	// tools/gcp-row-gen/assetnames.go's documentedAssets gains
	// google_project_service (21 / 0), and tools/gcp-row-gen/importids.go's
	// listedUnlabelled names google_logging_metric (1 / 0). 2 new Data
	// literals, none moved.
	// 1503 -> 1504 data, code unchanged (cold-start Azure role
	// definitions): azurePropertyJoins gains azurerm_role_definition
	// (2 / 0), joined to its authorization table rows. 1 new Data literal,
	// none moved.
	// 1504 -> 1508 data, code unchanged (cold-start Google observability):
	// listedUnlabelled gains google_monitoring_alert_policy and
	// google_monitoring_notification_channel (3 / 0), and
	// internal/live/liveimport/google_property_joins.go (2 / 0) joins both
	// to their listed rows on their display names. 4 new Data literals,
	// none moved.
	typeLiteralDataTotal = 1508
	typeLiteralCodeTotal = 140

	// typeLiteralSweepFloor is the anti-tamper leg, in the spirit of
	// identity_golden_pin_test.go's identityGoldenSweepFloor and
	// admission_coverage_test.go's universeFloor.
	//
	// Every count above can be satisfied by sweeping less: drop a root,
	// tighten the file filter, widen what counts as "generated", and the
	// registry empties one reasonable-looking edit at a time. This is the
	// number of Go files the walk must visit, and it is not allowed to fall.
	// It is far enough below the current count that deleting files is not an
	// event, and far enough above zero that a broken walk is.
	typeLiteralSweepFloor = 400
)

// generatedTypeLiteralFiles pins the escape hatch itself.
//
// A file carrying "Code generated ... DO NOT EDIT" in its first 20 lines is
// exempt from the registry, which is correct - the generated tables ARE the
// derived product - but it is also the cheapest way to smuggle hand-wiring
// past this guard. So the exempt set is exact rather than a rule: a fourth
// generated file, or a hand-written one that grows the header, fails here.
var generatedTypeLiteralFiles = []string{
	"pkg/identity/contentmatch_generated.go",
	"pkg/identity/discoverablefallback_generated.go",
	"pkg/identity/docimportid_generated.go",
	"pkg/identity/idnotwhole_generated.go",
	"pkg/identity/importids_generated_google.go",             // tools/gcp-row-gen
	"pkg/identity/identityimports_generated_google.go",       // tools/gcp-row-gen
	"internal/live/substrate/google_unrecorded_generated.go", // tools/gcp-row-gen
	"internal/live/lint/logical_type_generated.go",           // tools/row-gen -emit; reached once "random" joined providerTypeLiteral
	"pkg/identity/markerless_generated.go",
	"pkg/identity/notimportable_generated.go",
	"pkg/identity/table_generated.go",
	"pkg/identity/table_generated_google.go", // tools/gcp-row-gen
}

// providerTypeLiteral matches a string literal that is exactly a provider
// resource type name. The whole-literal anchor is deliberate: "aws_" on its
// own is a prefix test and "aws_%s" is a template, and both are the generic
// derivation rather than a named type.
//
// The prefix list is wider than the tree needs today, and that is the point.
// Every literal the registry above accounts for is an aws_ one, because the
// live path is AWS-only so far; a guard hard-coded to aws_ would then be
// silent through the whole of a second provider's onboarding, which is the
// "check narrower than the thing it guards" shape this repository has now
// found four times.
//
// The list is measured, not assumed, and the measurement corrected a first
// draft that also carried "oci". At 6da372bfd2 the seven prefixes here add
// exactly zero literals to the census - the only non-aws type names in the
// tree are two "google_compute_instance" mentions in upstream's jsonplan and
// jsonstate doc COMMENTS, which the AST walk does not see. "oci" was
// different: internal/command/cliconfig spells "oci_default_credentials" and
// "oci_mirror", which are upstream CLI-config BLOCK names and not resource
// types at all. A prefix goes on this list once it has been checked against
// the tree, not because a provider exists.
//
// "random" joined the list with internal/live/liveimport/generated_name.go,
// the first hand-written Go to spell a hashicorp/random type; it was checked
// against the tree then and added no other literal.
var providerTypeLiteral = regexp.MustCompile(`^(aws|cloudflare|google|azurerm|azuread|alicloud|kubernetes|helm|random)_[a-z0-9]+(_[a-z0-9]+)*$`)

var generatedHeader = regexp.MustCompile(`Code generated .* DO NOT EDIT`)

// typeLiteralCensus is one file's counts.
type typeLiteralCensus struct {
	Data, Code int
	// Sample is a literal from the file, so a failure names something the
	// reader can grep for rather than only a number.
	Sample string
	Line   int
}

// TestEveryTypeLiteralSurfaceIsRegistered is the forward direction: a
// concrete provider type spelled out in hand-written Go must be registered.
func TestEveryTypeLiteralSurfaceIsRegistered(t *testing.T) {
	census, files := walkTypeLiterals(t)

	if files < typeLiteralSweepFloor {
		t.Errorf("the walk visited %d Go files, below the floor of %d.\n"+
			"Every count in typeLiteralSurfaces can be satisfied by sweeping less, so this is the leg that is not allowed to move.\n"+
			"If the tree genuinely shrank, lower the floor in its own commit that says so - not in the commit that shrank it.",
			files, typeLiteralSweepFloor)
	}
	if len(census) == 0 {
		t.Fatal("found no provider type literals anywhere; the walk is broken, not the tree")
	}

	for _, file := range sortedCensusKeys(census) {
		got := census[file]
		want, registered := typeLiteralSurfaces[file]
		if !registered {
			t.Errorf("%s:%d spells out the provider type %q (%d in tables, %d inside function bodies), and typeLiteralSurfaces does not mention the file.\n"+
				"A named resource type in hand-written Go is hand-wiring until somebody says otherwise: it buys the cohort in front of you and nothing in the ~1700-type tail.\n"+
				"If the derivation can be fixed a layer up, fix it there. If it genuinely cannot, add the file here with the reason and the counts - the reason is the deliverable, not the entry.",
				file, got.Line, got.Sample, got.Data, got.Code)
			continue
		}
		if got.Data != want.Data || got.Code != want.Code {
			t.Errorf("%s: registered as %d table / %d in-function literals, walk finds %d / %d.\n%s\n"+
				"Registered reason: %s",
				file, want.Data, want.Code, got.Data, got.Code,
				typeLiteralAdvice(want.Data, want.Code, got.Data, got.Code), want.Reason)
		}
	}

	var data, code int
	for _, s := range typeLiteralSurfaces {
		data += s.Data
		code += s.Code
	}
	if data != typeLiteralDataTotal || code != typeLiteralCodeTotal {
		t.Errorf("typeLiteralSurfaces sums to %d table / %d in-function literals, pinned at %d / %d.\n"+
			"The totals are pinned separately from the per-file counts so that moving hand-wiring between files, which every per-file check passes, still has to be claimed.",
			data, code, typeLiteralDataTotal, typeLiteralCodeTotal)
	}
}

// typeLiteralAdvice says which direction of movement is the alarming one.
// They are not symmetric: Code rising is the standing rule being broken, and
// Code falling is the campaign working and should be banked, not absorbed.
func typeLiteralAdvice(wantData, wantCode, gotData, gotCode int) string {
	switch {
	case gotCode > wantCode:
		return "IN-FUNCTION LITERALS ROSE. That is a named type reached for inside control flow, which is the shape this guard exists to catch:\n" +
			"it buys the estate in front of you and nothing in the long tail an unfamiliar user's configuration lands in.\n" +
			"Before re-pinning, check whether the fix belongs a layer up - commit 4251066763 deleted exactly one of these by teaching\n" +
			"siblingRef the plural <base>_arns shape, and that one fix wired 12 further arguments across 7 cohorts for free."
	case gotCode < wantCode:
		return "In-function literals fell, which is the campaign working. Re-pin and say in the commit message which derivation now covers it."
	case gotData > wantData:
		return "The hand table grew. That is the sanctioned form, but it is still a type this fork describes by hand: make sure the new entry\n" +
			"carries its own prose reason next to it, the way row-gen's identityAttrEvidence does."
	default:
		return "The hand table shrank. If a derivation replaced the entry, say which; if the file was merely reorganised, re-pin."
	}
}

// TestTypeLiteralSurfacesAreReal is the reverse direction. An allowlist that
// outlives its subject passes forever, which is the failure
// live/flociimage_test.go was written to make impossible for floci pins.
func TestTypeLiteralSurfacesAreReal(t *testing.T) {
	census, _ := walkTypeLiterals(t)
	root := repoRoot(t)

	for _, file := range sortedSurfaceKeys(typeLiteralSurfaces) {
		entry := typeLiteralSurfaces[file]
		if strings.TrimSpace(entry.Reason) == "" {
			t.Errorf("typeLiteralSurfaces registers %s with no reason.\n"+
				"A bare list is the thing this file replaces: the entry has to say why a derived value cannot stand there.", file)
		}
		if _, err := os.Stat(filepath.Join(root, file)); err != nil {
			t.Errorf("typeLiteralSurfaces registers %s, which does not exist: %v\n"+
				"Delete the entry. A registered exception naming a file that is gone reads as a live one.", file, err)
			continue
		}
		if _, present := census[file]; !present {
			t.Errorf("typeLiteralSurfaces registers %s (%d table / %d in-function), but the file spells out no provider type at all.\n"+
				"Either the derivation caught up and the entry should go - which is a result worth saying out loud - or the walk stopped seeing the file, which is worse.",
				file, entry.Data, entry.Code)
		}
	}
}

// TestNoTypeNameIsAssembledFromLiterals closes the cheap evasion.
//
// providerTypeLiteral anchors on the whole literal, so `"aws_ecs_" +
// "capacity_provider"` would slip past every check above. Measured at
// 6da372bfd2 there are seven `"aws_" + x` concatenations in the tree and all
// seven concatenate with a VARIABLE - they are the generic pass building a
// candidate name out of a service and a base, which is the derivation itself.
// Concatenating two literals is a different act and there are none, so the
// pin is zero.
//
// The first version of this check asked whether the LEFT operand started with
// "aws_", and an audit defeated it in one byte: `"aws" + "_ecs_capacity_provider"`
// is the same act with the split moved one character earlier, and neither
// operand matches providerTypeLiteral either, so it was invisible to every leg
// of this file. `fmt.Sprintf("aws_%s", "ecs_capacity_provider")` was invisible
// for the same reason - the check looked at the spelling of the pieces rather
// than at the value they make.
//
// So the check now FOLDS the expression and tests the result. Anything whose
// value is knowable from literals alone - a concatenation chain of any depth,
// or a Sprintf whose format and arguments are all literals - is compared
// against providerTypeLiteral exactly as a whole literal would be. A variable
// anywhere in the expression makes it unfoldable, which is still correct and
// still the stated bound: those are the generic pass building a candidate name.
func TestNoTypeNameIsAssembledFromLiterals(t *testing.T) {
	var found []string

	forEachHandWrittenGoFile(t, func(rel string, f *ast.File, fset *token.FileSet) {
		ast.Inspect(f, func(n ast.Node) bool {
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			// A bare literal is the registry's business, not this test's.
			if _, isLit := e.(*ast.BasicLit); isLit {
				return true
			}
			v, folded := foldStringExpr(e)
			if !folded || !providerTypeLiteral.MatchString(v) {
				return true
			}
			found = append(found, fmt.Sprintf("%s:%d: assembles %q", rel, fset.Position(e.Pos()).Line, v))
			// Do not descend: an inner sub-expression of the same fold would
			// be reported twice, and the outermost one names the whole act.
			return false
		})
	})

	if len(found) != 0 {
		sort.Strings(found)
		t.Errorf("a provider type name is assembled from literals at:\n  %s\n"+
			"Spelling `\"aws_ecs_\" + \"capacity_provider\"`, `\"aws\" + \"_ecs_capacity_provider\"` or "+
			"`fmt.Sprintf(\"aws_%%s\", \"ecs_capacity_provider\")` hides the type from typeLiteralSurfaces while doing exactly "+
			"what a whole literal would do. Write it as one literal and register it, or - better - derive it.",
			strings.Join(found, "\n  "))
	}
}

// foldStringExpr evaluates a string expression whose value is knowable from
// literals alone, and reports whether it could.
//
// It handles the two shapes that have actually been used to hide a type name:
// a `+` chain, and fmt.Sprintf with an all-literal format and argument list.
// Anything else - a variable, a function call, a const identifier - is
// unfoldable, which is the deliberate bound: a name built out of a variable is
// the generic derivation this whole project is trying to write more of.
func foldStringExpr(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		return stringLit(x)
	case *ast.ParenExpr:
		return foldStringExpr(x.X)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		l, lok := foldStringExpr(x.X)
		r, rok := foldStringExpr(x.Y)
		if !lok || !rok {
			return "", false
		}
		return l + r, true
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Sprintf" {
			return "", false
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "fmt" {
			return "", false
		}
		if len(x.Args) == 0 || x.Ellipsis.IsValid() {
			return "", false
		}
		format, ok := foldStringExpr(x.Args[0])
		if !ok {
			return "", false
		}
		args := make([]any, 0, len(x.Args)-1)
		for _, a := range x.Args[1:] {
			v, ok := foldStringExpr(a)
			if !ok {
				return "", false
			}
			args = append(args, v)
		}
		out := fmt.Sprintf(format, args...)
		// A wrong verb count renders %!s(MISSING) or %!(EXTRA ...), which
		// cannot match providerTypeLiteral anyway; returning it is harmless
		// and avoids pretending the fold failed.
		return out, true
	default:
		return "", false
	}
}

// TestGeneratedTypeLiteralExemptionIsExact pins the escape hatch.
//
// The registry exempts any file whose header says it is generated. That is
// the right exemption and it is also the cheapest way around this guard, so
// the exempt set is enumerated rather than trusted to a rule.
func TestGeneratedTypeLiteralExemptionIsExact(t *testing.T) {
	root := repoRoot(t)
	want := map[string]bool{}
	for _, f := range generatedTypeLiteralFiles {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Errorf("generatedTypeLiteralFiles names %s, which does not exist: %v\n"+
				"If a generator stopped emitting it, drop the entry; the pin has to describe the tree.", f, err)
			continue
		}
		want[f] = true
	}

	got := map[string]bool{}
	for _, r := range typeLiteralRoots() {
		walkGo(t, root, r, func(rel, abs string) {
			if !isGeneratedGoFile(abs) || !fileHasProviderTypeLiteral(abs) {
				return
			}
			got[rel] = true
		})
	}

	for f := range got {
		if !want[f] {
			t.Errorf("%s carries a \"Code generated ... DO NOT EDIT\" header and spells out provider type names, and generatedTypeLiteralFiles does not list it.\n"+
				"The generated exemption is how hand-wiring would hide from typeLiteralSurfaces. If this really is a generator's output, add it here and name the generator.", f)
		}
	}
	for f := range want {
		if !got[f] {
			t.Errorf("generatedTypeLiteralFiles names %s, but it no longer reads as generated or no longer holds a provider type literal.\n"+
				"A pin describing nothing passes forever.", f)
		}
	}
}

// walkTypeLiterals produces the per-file census and the number of Go files
// visited. Hand-written files only: generated output and _test.go fixtures
// are not the subject.
func walkTypeLiterals(t *testing.T) (map[string]typeLiteralCensus, int) {
	t.Helper()
	out := map[string]typeLiteralCensus{}
	files := 0

	forEachHandWrittenGoFile(t, func(rel string, f *ast.File, fset *token.FileSet) {
		files++
		if strings.HasPrefix(rel, overrideRegistryDir) {
			// Counted by TestOverrideTypeLiteralsAreTheRegistry instead.
			return
		}
		c := out[rel]
		parents := parentMap(f)
		ast.Inspect(f, func(n ast.Node) bool {
			bl, ok := n.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return true
			}
			v, err := strconv.Unquote(bl.Value)
			if err != nil || !providerTypeLiteral.MatchString(v) {
				return true
			}
			if inFunctionBody(parents, bl) {
				c.Code++
			} else {
				c.Data++
			}
			if c.Sample == "" {
				c.Sample = v
				c.Line = fset.Position(bl.Pos()).Line
			}
			return true
		})
		if c.Data+c.Code > 0 {
			out[rel] = c
		}
	})
	return out, files
}

// overrideRegistryDir holds the provider behaviour overrides (GitHub issue
// #2309). Each one is a hand-written fact about one named resource type by
// definition: it stands in for one upstream bug on that type, and the reason
// it cannot be derived is the upstream issue each row must cite. So the
// directory is not registered file by file in typeLiteralSurfaces, which
// would put a shared edit in every parallel override unit. Its literals are
// held to the registry instead: [TestOverrideTypeLiteralsAreTheRegistry].
const overrideRegistryDir = "internal/live/override/"

// TestOverrideTypeLiteralsAreTheRegistry is the override directory's form of
// this guard: outside tests, the only provider type literals are the Type of
// a registered override, one per override, and each override cites the
// upstream issue it stands in for (override.TestRegistryIsComplete). A type
// named anywhere else in the package - inside control flow, in a helper - is
// hand-wiring this guard catches.
func TestOverrideTypeLiteralsAreTheRegistry(t *testing.T) {
	registered := map[string]int{}
	for _, o := range override.All() {
		registered[o.Type]++
	}
	found := map[string]int{}
	forEachHandWrittenGoFile(t, func(rel string, f *ast.File, fset *token.FileSet) {
		if !strings.HasPrefix(rel, overrideRegistryDir) || strings.HasSuffix(rel, "_test.go") {
			return
		}
		parents := parentMap(f)
		ast.Inspect(f, func(n ast.Node) bool {
			bl, ok := n.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return true
			}
			v, err := strconv.Unquote(bl.Value)
			if err != nil || !providerTypeLiteral.MatchString(v) {
				return true
			}
			if inFunctionBody(parents, bl) {
				t.Errorf("%s:%d names %q inside a function body; an override names its type only in its registry entry", rel, fset.Position(bl.Pos()).Line, v)
			}
			found[v]++
			return true
		})
	})
	if len(registered) == 0 {
		t.Fatal("no overrides registered; the walk or the registry is broken")
	}
	for typ, n := range found {
		if registered[typ] != n {
			t.Errorf("%s names %q %d times outside tests and %d registered overrides act on it", overrideRegistryDir, typ, n, registered[typ])
		}
	}
	for typ, n := range registered {
		if found[typ] != n {
			t.Errorf("%d registered overrides act on %q and the walk finds %d literals for it", n, typ, found[typ])
		}
	}
}

// typeLiteralRoots is the same "what this fork owns" list ci_coverage_test.go
// walks for test packages. Sharing it is the point: a root added to CI is a
// root this guard covers, with no second list to forget.
func typeLiteralRoots() []string {
	return append(append([]string{}, forkOwnedRoots...), forkOwnedMixedRoots...)
}

// forEachHandWrittenGoFile parses every non-test, non-generated Go file under
// the fork-owned roots. testdata trees are skipped for ci_coverage_test.go's
// reason: their .go files are fixtures the toolchain never builds.
func forEachHandWrittenGoFile(t *testing.T, fn func(rel string, f *ast.File, fset *token.FileSet)) {
	t.Helper()
	root := repoRoot(t)
	for _, r := range typeLiteralRoots() {
		walkGo(t, root, r, func(rel, abs string) {
			if strings.HasSuffix(rel, "_test.go") || isGeneratedGoFile(abs) {
				return
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, abs, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Errorf("parsing %s: %v", rel, err)
				return
			}
			fn(rel, f, fset)
		})
	}
}

// walkGo calls fn for every .go file under repoRoot/relRoot, with rel spelled
// relative to the repository root.
func walkGo(t *testing.T, repoRoot, relRoot string, fn func(rel, abs string)) {
	t.Helper()
	dir := filepath.Join(repoRoot, relRoot)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Fatalf("fork-owned root %s does not exist; the list this guard shares with ci_coverage_test.go is stale", relRoot)
	}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil {
			return relErr
		}
		fn(filepath.ToSlash(rel), path)
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", relRoot, err)
	}
}

// isGeneratedGoFile reads the conventional header, and only within the first
// 20 lines. The window matters: tools/row-gen/emit.go holds the header text
// as a const at line 87 because it WRITES it, and tools/merge-guard mentions
// it in prose. A whole-file substring match would exempt all three.
func isGeneratedGoFile(abs string) bool {
	data, err := os.ReadFile(abs)
	if err != nil {
		return false
	}
	lines := strings.SplitN(string(data), "\n", 21)
	if len(lines) > 20 {
		lines = lines[:20]
	}
	return generatedHeader.MatchString(strings.Join(lines, "\n"))
}

func fileHasProviderTypeLiteral(abs string) bool {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, abs, nil, parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		bl, ok := n.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return true
		}
		if v, err := strconv.Unquote(bl.Value); err == nil && providerTypeLiteral.MatchString(v) {
			found = true
		}
		return true
	})
	return found
}

// parentMap records each node's parent so a literal's syntactic context can
// be walked upwards.
func parentMap(f *ast.File) map[ast.Node]ast.Node {
	parents := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return true
		}
		if len(stack) > 0 {
			parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
	return parents
}

// inFunctionBody reports whether a node sits inside a FuncDecl or FuncLit -
// the decision positions. A package-level composite literal is a hand table;
// the same literal inside a closure is a lookup, a branch or a comparison,
// and that is the distinction the standing rule turns on.
func inFunctionBody(parents map[ast.Node]ast.Node, n ast.Node) bool {
	cur := n
	for {
		p, ok := parents[cur]
		if !ok {
			return false
		}
		switch p.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return true
		}
		cur = p
	}
}

func stringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(bl.Value)
	if err != nil {
		return "", false
	}
	return v, true
}

func sortedCensusKeys(m map[string]typeLiteralCensus) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedSurfaceKeys(m map[string]typeLiteralSurface) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
