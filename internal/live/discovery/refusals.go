// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package discovery

import (
	"sort"

	"github.com/intentius/choudoufu/pkg/azsweep"
)

// This file is GitHub issue #110 applied to section D of #101's inventory,
// the discovery pass. See internal/live/stamp/refusals.go for why a pass no
// corpus run can measure is the one most worth writing down.
//
// The first version of this registry held two entries and claimed they were
// "the whole of this pass's own refusal surface". An adversarial audit
// counted twenty-one. The two it had were the two built as hcl.Diagnostic
// literals; everything else reaches the user through tfdiags.Sourceless or
// through [problemSummaries], and the scanner meant to enforce the registry
// could see neither - so it reported that everything was registered because
// it could see almost nothing. internal/live/refusalscan is strict now, and
// this is what it found.
//
// Three groups, and they fail for different reasons:
//
//   - Caller errors. A discovery request missing its estate name, its
//     configuration or its provider handle. A user never causes one; they
//     are here because they are diagnostics, and a registry that held only
//     the interesting ones would be a curated list rather than a complete
//     one.
//   - Marker trouble. An address that will not fit a tag, two addresses
//     escaping to one marker value, a marker that does not parse. These are
//     the pass's own subject matter.
//   - Problems, from [problemSummaries]. Fourteen findings about what was
//     listed in the cloud: a resource with no identity, a type that cannot be
//     listed, a slot exhausted. Several are warnings. They are refusals in
//     the sense that matters here - a user sees them and has to act - and
//     they carry the same documentation obligation.

// Refusal is one thing this package can refuse, keyed by the Summary its
// diagnostic carries.
type Refusal struct {
	// Summary is the hcl.Diagnostic Summary, and this refusal's identity.
	Summary string

	// What is a one-line description of the situation that triggers it.
	What string

	// Doc overrides where it is documented. Empty means the generated
	// entry under its own Summary; see identity.Refusal.Doc.
	Doc string
}

// DocsRef is where a user is sent to read about this refusal.
func (r Refusal) DocsRef() string {
	if r.Doc != "" {
		return r.Doc
	}
	return `live/LIMITATIONS.md, "` + r.Summary + `"`
}

// refusals is the registry. Keep it sorted by Summary.
var refusals = []Refusal{
	{
		Summary: "Address too long to carry an ownership marker",
		What:    "A resource instance's address, escaped for a tag value, is longer than the tofu-address tag and its continuations can hold, so no live object can carry it.",
		Doc:     `live/LIMITATIONS.md, "overlong-address"`,
	},
	{
		Summary: "Annotated with a live Helm release, not in its manifest",
		What:    "The Kubernetes sweep found an object carrying the estate's label and Helm's meta.helm.sh/release-name annotation, naming a release that still exists, whose manifest does not list it (GitHub issue #1738 item 4, ruled 2026-09-30). The release's latest record and its last deployed one are read metadata-first and decoded the way Helm's storage driver wrote them, and the object is matched on kind, namespace (the release's, for a document that gives none) and name. Unmatched, it is not the release's, so it is not reported as controller-held; it is not proposed for destroy either, so a wrong match can only ever raise this warning. A chart that dropped the object under helm.sh/resource-policy: keep, or a copy of a Helm object's YAML applied by hand, leaves it in this state. A record that cannot be read or decoded holds the object instead. A warning: the plan is unchanged by it.",
	},
	{
		Summary: "Azure Resource Graph throttled the sweep",
		What:    "The Azure leg of the estate sweep (GitHub issue #1120) queries Azure Resource Graph once per subscription the estate's resources resolve to, and Resource Graph answered one of those queries 429 past the waits its Retry-After and x-ms-user-quota-resets-after headers allow (four waits, none longer than a minute). What the estate marks in that subscription is unknown, and a plan made without it would propose no removal there however many blocks were deleted, so the plan is refused, naming the subscription; plan again once the caller's Resource Graph quota has recovered.",
	},
	{
		Summary: "Azure subscription not covered by any provider block",
		What:    "The Azure leg of the estate sweep (GitHub issue #1120) queries every subscription the estate's resources resolve to, with the credential of the azurerm or azapi provider block that names it. A declared resource's ARM id names a subscription no provider block of the configuration names, so no credential was set to query it. A warning naming the subscription, and an incomplete sweep rather than an empty one: a resource the estate marks there whose block was deleted is not proposed for removal. Adding a provider block (an alias will do) whose subscription_id is that subscription covers it.",
	},
	{
		Summary: "Azure subscription not readable by the sweep",
		What:    "The Azure leg of the estate sweep (GitHub issue #1120) asked Azure Resource Graph about one subscription the estate's resources resolve to, and the credential cannot read it: no role assignment grants read on it, it does not exist, or it belongs to a tenant the token was not issued for (Resource Graph's NoValidSubscriptionsInQueryRequest, ARM's AuthorizationFailed, SubscriptionNotFound, InvalidSubscriptionId, InvalidAuthenticationTokenTenant, or any 403). One query per subscription is what makes this visible: asked about several at once, Resource Graph leaves an unreadable one out without saying so. A warning naming the subscription and the credential, and an incomplete sweep rather than an empty one: a resource the estate marks there whose block was deleted is not proposed for removal until a run can read it.",
	},
	{
		Summary: "Azure sweep unavailable",
		What:    "The Azure leg of the estate sweep (GitHub issue #1120) could not query one subscription for a reason none of the other Azure summaries names: no Resource Graph client could be built from an azurerm or azapi provider block (it names no credential the sweep can use, or sets a connection argument from a sensitive value), the provider block names no subscription, Resource Graph answered an error it does not classify, or a page after the first failed, in which case the pages already read are discarded rather than used. A warning, and an incomplete sweep rather than an empty one: a resource the estate marks there whose block was deleted is not proposed for removal until a run can read it.",
	},
	{
		Summary: "Cannot list the record store",
		What:    "The record-orphan-read leg (issue #364 ruling item 1) could not list the estate's record store to find untaggable resources whose configuration block was removed - an unreachable store, or a permissions problem underneath it.",
	},
	{
		Summary: "Cloud Control identifier could not be composed",
		What:    "A live resource was listed, but the primary identifier Cloud Control needs to describe it could not be assembled from what the list returned.",
	},
	{
		Summary: "Content match found more than one live candidate",
		What:    "A declared instance of a type with no tags argument (issue #272) has more than one live object carrying the same value its own identity-bearing argument names, so content match cannot tell which one is this instance's. Binding either would risk adopting the other's resource, so none was bound.",
	},
	{
		Summary: "Cross-type marker on an undeclared type",
		What:    "The estate-wide sweep found a live resource of a type this configuration declares no instance of, carrying this estate's ownership marker for an address of another type - ordinarily a tag AWS copied from a marked resource onto a dependent object it created for it. A warning: nothing in the run binds it, destroys it or retags it.",
	},
	{
		Summary: "Delete accepted, object not gone",
		What:    "An apply deleted a Kubernetes object and the API server accepted the delete without finishing it (GitHub issue #1184): a finalizer turns DELETE into a request, so the server sets metadata.deletionTimestamp, answers success, and the object stays until the controller that owns the finalizer removes it. A provider delete that does not wait then prints \"Destruction complete\" and the run counts the object destroyed, exactly as stock does, and both lines are left as they are. After the apply, for each kind the run deleted anything of, the estate's objects of that kind are listed once by the tofu-estate label, and every object this run deleted that is still there with a deletionTimestamp is named in this one warning with its finalizers. A warning, never an error: the exit code is the apply's. A terminating object keeps its label, so the next plan proposes destroying it again until it is gone. A run that deleted no Kubernetes object asks the cluster nothing. It is raised after an apply that finished without errors, never by a plan, and only for Kubernetes: no other API reports an accepted, unfinished delete in a listing this fork already makes.",
	},
	{
		Summary: "Direct read could not settle a tag-index-lagged instance",
		What:    "A declared instance of a type whose live ARN can be composed from configuration alone (issue #1046) went unbound while the estate's tag index held no marker for its address and this run listed unreadable objects of its type. A targeted direct read at the composed identity either could not be attempted or found a live object that does not carry this estate's marker for this address, so this run refuses rather than propose a create the provider would reject.",
	},
	{
		Summary: "Failed to list a resource type",
		What:    "Listing one resource type failed - most often a permission the run does not have, or a service not available in the region. Discovery continues with the types it could list, so an estate spanning that type is only partly seen.",
	},
	{
		Summary: "Incomplete sweep for undeclared resources",
		What:    "The estate-wide sweep could not cover every admitted type, so an owned-but-undeclared resource may exist that this run did not find. A removal plan built on it is not a complete reconciliation. When the cause is the run's own credential - Cloud Control answered AccessDeniedException for a type's list handler - every such type, across every provider configuration the run sweeps through, is reported in one warning naming the count, the first five types and the IAM action pattern to grant, with every denied type, its provider configuration and its action in the log at TF_LOG=WARN (GitHub issues #1052, #1513); a listing that failed for any other reason keeps its own warning.",
	},
	{
		Summary: "Indistinguishable instances without per-instance markers",
		What:    "Several live resources carry one address marker for a count-expanded or for_each-expanded block, with no tofu-slot marker to tell them apart, so which instance is which cannot be decided.",
	},
	{
		Summary: "Invalid estate name",
		What:    "The estate name does not match the tofu-estate marker grammar (a lowercase letter, then letters, digits or hyphens, at most 128 characters).",
	},
	{
		Summary: SummaryFieldOwnedByEstate,
		What:    "GitHub issue #1191: a field-granular Kubernetes block (kubernetes_labels, kubernetes_annotations, kubernetes_env, the *_v1_data types, kubernetes_node_taint) plans to write a field another estate's field manager, choudoufu:<other>, owns on the live object. A warning: the API server refuses the apply with a conflict naming that manager, and this names the estate before the apply does.",
	},
	{
		Summary: SummaryFieldOwnersUnavailable,
		What:    "GitHub issue #1191: the object a field-granular Kubernetes block patches could not be read back for its metadata.managedFields, so whether the write meets another estate's fields is unknown. A coverage gap: the plan stands and the API server answers at apply.",
	},
	{
		Summary: SummaryFieldGranularTargetMissing,
		What:    "GitHub issue #1885, ruled 2026-10-04: a field-granular Kubernetes block (kubernetes_labels, kubernetes_annotations, kubernetes_env, the *_v1_data types, kubernetes_node_taint) patches an object that does not exist - deleted, typically by the estate that owned it. Stock keeps the block in its state and plans no change, because the provider's read answers a missing object with a warning and leaves state as it was; with no state the block would plan a create the apply refuses. The plan stops after it is made, naming the block and the object: recreate the object or remove the block. A block whose object the same plan creates (a whole-object resource of the same root, or one whose name is not known until apply) is an ordinary create and is not refused; a destroy plan is not refused, and destroys nothing for the block.",
	},
	{
		Summary: SummaryFieldForceAcrossEstates,
		What:    "GitHub issue #1191 and #1106 section 3: a field-granular Kubernetes block sets force = true and plans to write a field another estate's field manager, choudoufu:<other>, owns. Forcing would move the field across the estate boundary with a flag, so the plan stops with nothing applied, naming the owning estate. Force against a manager that is not an estate's keeps its ordinary meaning.",
	},
	{
		Summary: "Kubernetes API server rejected the planned object",
		What:    "The plan proposes to create or update a kubernetes_manifest object and the API server, asked to write exactly that object with dryRun=All (GitHub issue #1081, item 3), refused it: the kind's schema, the server's own validation, or an admission policy such as live/kubernetes/estate-boundary.yaml said no, in the words quoted. Nothing was written. The plan exits non-zero and nothing is applied, since the apply would fail at this object with the same answer after writing whatever came before it. live-check is offline and does not raise it; a built-in type's block is not submitted (the mapping from its schema shape to the API object is the provider's own), so this covers the manifest shape only.",
	},
	{
		Summary: SummaryFieldGranularOrphanUnclassified,
		What:    "GitHub issue #1863: this estate's field manager, choudoufu:<estate>, owns fields on an object no block of the configuration names, and the fields are not exactly one field-granular type's (they are none of the six types' fields, two types' fields, or env in more than one container). A removal is an apply under that manager, and one planned for the wrong type would release the wrong fields, so nothing is proposed and the objects are named.",
	},
	{
		Summary: SummaryFieldGranularOrphansPending,
		What:    "GitHub issue #1863: this estate's field manager owns fields no configured block names, and a field-granular block's object cannot be named yet (its name or kind is unknown until apply), so any of those fields may be that block's. No removal is proposed this run; the next plan in which every such block's object is known proposes it.",
	},
	{
		Summary: SummaryFieldSharedWithStock,
		What:    "GitHub issue #1863: a field-granular Kubernetes block plans a create over fields stock's default field manager, Terraform, already owns on the object, and this estate's records hold no evidence the block was migrated from a stock state file. The fields are not taken over: the apply shares them with Terraform. Running live-import -approve against the stock state file records the migration, and the next plan hands the fields over.",
	},
	{
		Summary: SummaryFieldHandoverFailed,
		What:    "GitHub issue #1863: a planned update hands a field-granular Kubernetes instance's fields from stock's default field manager, Terraform, to this estate's, choudoufu:<estate>, and moving the ownership on the live object before the apply failed (the object could not be read or patched). A warning: the apply goes ahead, the estate's write then shares the fields with Terraform as it did before the hand-over existed, and where a value differs the API server's conflict names Terraform.",
	},
	{
		Summary: SummaryFieldGranularSameObject,
		What:    "GitHub issue #1191: two field-granular Kubernetes blocks of one estate plan to patch one object. Both write under the estate's one field manager, choudoufu:<estate>, and server-side apply removes the fields a manager's next apply leaves out, so each apply would erase the other's writes. The plan stops with nothing applied.",
	},
	{
		Summary: "Kubernetes dry run unavailable",
		What:    "A planned kubernetes_manifest create or update could not be dry-run against the API server: the server could not be reached, answered with a server-side failure, or the planned manifest holds values not known until apply. Reported as a warning; the plan stands on the provider's own validation and the apply is the next thing that asks the server.",
	},
	{
		Summary: "Kubernetes kind could not be verified",
		What:    "A kubernetes_manifest block names an apiVersion and kind, the cluster answered API discovery for the sweep, but the one request asking whether it serves that exact group-version failed. Reported as a warning and the block stands: a cluster that cannot answer is never grounds to refuse a block, and the provider asks the same question when it plans it.",
	},
	{
		Summary: "Kubernetes kind not served by the cluster",
		What:    "A kubernetes_manifest block names an apiVersion and kind the cluster does not serve - the CustomResourceDefinition is not installed, or is served at another version (GitHub issue #1079's fourth ruling). Refused by name at the plan's first cluster contact, naming the block, the kind, the apiVersion and the CRD that would have to be installed, ahead of the provider's own error when it asks the cluster for a schema it has not got. live-check, which is offline, cannot ask the cluster and does not raise it.",
	},
	{
		Summary: "Kubernetes sweep denied",
		What:    "The Kubernetes leg of the estate sweep (GitHub issue #1065) could list the cluster, but its list call was refused by RBAC for one or more kinds - the identity running this estate lacks `list` on that kind (GitHub issue #1582), the Kubernetes counterpart of AWS's AccessDeniedException grouping under \"Incomplete sweep for undeclared resources\". Reported once for the whole run, naming the count of denied kinds, the first five and the verb, resource and scope (cluster-wide or one namespace) the server's own message named for each, with every denied kind logged the same way at TF_LOG=WARN. The plan still runs; a resource of a denied kind that this estate owns but no longer declares is not proposed for removal until the grant is fixed and a run can list it. A list call that fails for any other reason stays a LIST_FAILED sweep gap with no warning of its own, exactly as before this ruling.",
	},
	{
		Summary: "Kubernetes sweep unavailable",
		What:    "The Kubernetes leg of the estate sweep (GitHub issue #1065) could not list the cluster: API discovery failed, or no client could be built from the provider block's connection arguments. The warning says which of four things happened (GitHub issue #1114), because on EKS they are not the same problem and used to read alike: the provider configuration supplies no credential at all and the cluster refused an anonymous request; the exec credential plugin - `aws eks get-token`, or aws-iam-authenticator - did not produce a credential, so the cluster was never asked; the cluster answered and would not authenticate the credential it was given, which is the access entry rather than the plugin; or the cluster did not answer at all. The plan still runs, with no Kubernetes object owned by this estate listed, so an object whose block was deleted is not proposed for removal until a run can list it. Reported as a warning; every affected type is a sweep gap in the report.",
	},
	{
		Summary: "Listed resource matched more than one tagged resource",
		What:    "A live resource was listed with no ownership marker of its own, and its identifier matched more than one resource in the estate's tag index whose marker names this very type. Attaching either one's tags would risk adopting the other's resource, so none was attached.",
	},
	{
		Summary: "Listed resource with no readable name",
		What:    "A live resource of a type this fork recognises by its account-unique name was listed with no readable name at the property the CloudFormation schema says carries it, so it cannot be compared against the configuration - and the type has no tags argument to fall back on.",
	},
	{
		Summary: "Listed resource with no identity",
		What:    "A live resource carries this estate's markers but the listing returned nothing that identifies it, so it cannot be bound to a configuration address.",
	},
	{
		Summary: "Listed resource with no tags",
		What:    "A live resource was listed with no tags at all where markers were expected, so ownership cannot be read from it.",
	},
	{
		Summary: "Live resource displaced from the address it is marked for",
		What:    "A live resource carries this estate's marker for an address the configuration still declares, but the identity that address resolves to names a different live resource - so two resources answer to one address. Nothing is proposed for it on that address's behalf; a human says which is which. An object at an identity nothing declares is not read at all; one at the identity another declared instance computes (a renumbered count list's leftover) is read there by that instance and judged by its own markers, and the warning names that instance. An Azure object at a declared instance's ARM id gets this warning only when that instance's read does not refuse it under \"Live object marked for another owner at the declared id would be overwritten\" (GitHub issue #2135), as when a -refresh=false plan serves the instance from the local state file: one diagnostic for one object (GitHub issue #2140).",
	},
	{
		Summary: "Located identity record unreadable",
		What:    "A type with no tags argument and no list route of any kind can only be found again through the estate's record store, and reading its stored identity for one declared instance failed - a corrupt record, an unreachable store, or a record format this build does not understand.",
	},
	{
		Summary: "Microsoft.ResourceGraph not registered",
		What:    "The Azure leg of the estate sweep (GitHub issue #1120) queries Azure Resource Graph once per subscription the estate's resources resolve to, and one of those subscriptions has not registered the Microsoft.ResourceGraph resource provider (ARM's MissingSubscriptionRegistration and the other codes azure-sdk-for-go's registration policy acts on). The fix is registering it (az provider register --namespace Microsoft.ResourceGraph), never a retry or a grant. Refused by name, naming the subscription: a sweep that skipped it would read as one with nothing to remove there however many blocks were deleted.",
	},
	{
		Summary: "Malformed ownership marker",
		What:    "A live resource carries a tofu-address or tofu-estate tag whose value is not in the marker grammar - hand-edited, truncated, or written by something other than this tool.",
	},
	{
		Summary: "Malformed slot marker",
		What:    "A live resource's tofu-slot tag is not a slot value this run can read.",
	},
	{
		Summary: "Marked resource abandoned by a provider configuration change",
		What:    "The same situation the refusal above names, under `strict { provider_change = \"recreate\" }`: the operator has said in the configuration that the old provider configuration's object is to be left behind. A warning, and the only notice there will ever be - the object stays live, keeps this estate's markers, and no plan will propose anything for it.",
		Doc:     `live/LIMITATIONS.md, "strict-provider-change"`,
	},
	{
		Summary: "Marked resource outside its address's provider configuration",
		What:    "A live resource carries this estate's marker for an address the configuration declares under a provider configuration that never listed it, and only passes that address does not belong to found it - a region or account change that left the old region's object behind. Proceeding would create a second live resource carrying one address's marker, so the plan refuses instead.",
	},
	{
		Summary: "No configured provider serves a removed resource's type",
		What:    "A resource block was removed, and the record its instance left names a type that no provider configuration in this run has a schema for - the provider's own block was removed along with it, in a root with several providers (GitHub issue #1721). No pass can read or destroy the object, so its removal cannot be planned. Adding that provider's configuration back lets the plan destroy it.",
	},
	{
		Summary: "No AWS account ID from the provider",
		What:    "The account this run is against could not be resolved, so identities embedding the account cannot be computed and marker discovery has to stand in for them.",
	},
	{
		Summary: "No configuration to discover against",
		What:    "Discovery was given no configuration to match markers against. A caller error, not a configuration one.",
	},
	{
		Summary: "No provider access",
		What:    "Discovery was given no configured provider handle to list live resources with. A caller error, not a configuration one.",
	},
	{
		Summary: "No slot left to mint",
		What:    "Every slot value for a fungible set is taken, so a new instance has nothing to be marked with.",
	},
	{
		Summary: "One marker value for two declared addresses",
		What:    "Two declared instances escape to the same tofu-address value, so a marker cannot say which of them a live object belongs to. Binding either would be a guess.",
	},
	{
		Summary: "Owned resource of a type the sweep cannot cover",
		What:    "A live resource carries this estate's ownership marker, the configuration no longer declares it, and its type is outside the sweep's universe - admitted by the provider's identity schema rather than by the generated admission table. It is not planned for destruction and no later run will propose one.",
	},
	{
		Summary: "Partial slot markers on a count set",
		What:    "Some instances of a count-expanded resource carry tofu-slot markers and some do not, so the set cannot be read either as slotted or as positional.",
	},
	{
		Summary: "Removed resource's provider configuration is gone",
		What:    "A resource block was removed, and the record its instance left (the record-orphan-read leg, issue #364) names the provider configuration that managed it, which no pass of this run reads through - an alias renamed or removed in a root with several configurations of one provider (GitHub issue #1721). Its removal is read only through that configuration, because reading the identity through another region or account could reach a different object of the same name. Declaring the configuration again lets the plan destroy it.",
	},
	{
		Summary: "Removed resource's record has no import ID to destroy it by",
		What:    "INTENTIUS/choudoufu#2139 item 3: a resource block was removed, and the record its instance left holds the identity as its identity schema's attributes with no import ID. No import ID composes from them (the type's identity-table row, or the import formats the provider source at the pin states, need a part the record does not carry), and the type's importer at the pin takes no identity object either, or needs an attribute the record lacks (#2145 item 4), so there is nothing to read or destroy the object by. The plan refuses, naming the type, rather than drop the record and leave the object live. Importing the object to a declared block, or destroying it by hand and deleting the record, clears it.",
	},
	{
		Summary: "Resolved resource missing from the configuration",
		What:    "Discovery was asked to find a resource the configuration it was given does not declare. The resolutions and the configuration came from different runs; a bug in whatever assembled them, not in the configuration.",
	},
	{
		Summary: "Tagged resource's ARN could not be joined to a resource type",
		What:    "A resource carrying this estate's markers was found by tag, but its ARN does not map to a resource type this run knows, so nothing further can be read about it.",
	},
	{
		Summary: SummaryUnclassifiedProblem,
		What:    "Discovery reported a problem whose kind this package has no summary for. A gap in this package rather than anything the configuration did; the kind is named in the detail.",
	},
	{
		Summary: "Unbound instance with unreadable live markers of its type",
		What:    "A declared instance bound to nothing, so the plan proposes creating it, while the run listed live resources of its type whose ownership markers it could not read. One of them may be this instance's own resource, in which case applying creates a duplicate carrying the same marker instead of adopting it.",
	},
	{
		Summary: "Unique name matched more than one resource",
		What:    "A resource type recognised by a name AWS documents as unique per account and region turned out not to match one thing: either several live resources carry the declared name, or several declared instances state it. Binding on either would be a guess, so nothing was bound.",
	},
	{
		Summary: "Unlistable marker-discovered type",
		What:    "A type that can only be found by its ownership marker has no listing this run can perform, so resources of that type cannot be discovered at all.",
	},
	{
		Summary: "Unscoped account reconciliation refused",
		What:    "Account reconciliation was asked to run with no scope narrowing what it may reach. Refused here as well as at lint time, so a caller that skipped lint does not get an account-wide purge.",
		Doc:     `live/LIMITATIONS.md, "policy-scope"`,
	},
	{
		Summary: "Two live resources claiming one address",
		What:    "Two live resources carry the same tofu-address marker (on Kubernetes, the same address annotation, where neither object is at the namespace and name the configuration names), so both claim one configuration address. Binding either would be a guess, and on Kubernetes destroying both as orphans would take the object the block still needs (GitHub issue #1641).",
	},
	{
		Summary: SummaryGCPSweepIncomplete,
		What:    "GitHub issue #1119: the GCP leg could not search one project for the estate's label: the Cloud Asset API is not enabled there, the credential lacks cloudasset.assets.searchAllResources, a page failed part way, or no project is known. A gap in coverage, never a wrong plan.",
	},
	{
		Summary: SummaryGCPTypeListIncomplete,
		What:    "INTENTIUS/choudoufu#2264: a declared google type is listed through its own service so that two objects claiming one address are both seen, and this run could not make that list: a scope the configuration cannot name, or a list call that failed (a disabled service, a missing permission). Its declared instances are bound from the Cloud Asset Inventory index instead, which can lag a create, so a second object from a concurrent apply may not be reported as a collision until a later plan. The plan itself stands; this is a gap in coverage. To clear it, write the instance's project and location (and any parent, such as a crypto key's key_ring) as literals in its block or the provider block, enable the type's service in each project the estate names, and grant the principal the type's list permission (live/gcp/COMPATIBILITY.md lists them).",
	},
	{
		Summary: SummaryGCPAddressCollision,
		What:    "GitHub issue #1121's address ruling: two declared google instances whose tofu-address label values are equal, or two blocks whose block parts are, are refused by name, since the label is matched and never decoded and a collision would bind one block's object to the other. At 130 bits a part it does not happen in practice.",
	},
	{
		Summary: SummaryGCPOrphanUnaddressed,
		What:    "GitHub issue #1119: a GCP resource carries the estate's tofu-estate label and a tofu-address label the configuration does not declare. A GCP address label is matched, never decoded, so it is reported and never planned for removal here; a deleted block's record is what proposes the removal.",
	},
	{
		Summary: "Two live resources claiming one slot",
		What:    "Two live resources carry the same tofu-slot marker within one fungible set.",
	},
}

// Refusals returns every refusal this package can produce, sorted by Summary.
func Refusals() []Refusal {
	out := make([]Refusal, len(refusals))
	copy(out, refusals)
	sort.Slice(out, func(i, j int) bool { return out[i].Summary < out[j].Summary })
	return out
}

// LookupRefusal returns the registry entry for a diagnostic Summary.
func LookupRefusal(summary string) (Refusal, bool) {
	for _, r := range refusals {
		if r.Summary == summary {
			return r, true
		}
	}
	return Refusal{}, false
}

// SeverityForRefusal is the severity of the diagnostic this package raises
// under one registry Summary, so that a report about refusals can tell a
// blocker from a note.
//
// [Refusal] itself carries no severity field, and adding one would have
// meant hand-writing sixteen answers next to sixteen entries with nothing
// checking them against the code. This reads them off instead: a Summary
// that belongs to a [ProblemKind] answers with that kind's own
// [ProblemKind.Severity], which is the switch [problemDiag] uses to build
// the diagnostic. It is the same call, not a parallel copy of it -
// problemDiag and sweepGapDiag both route their severity through this
// function, so a wrong answer here is a wrong diagnostic rather than a
// wrong document.
//
// Everything else is an error: the caller errors (a request with no estate
// name, no configuration or no provider handle) and the marker-trouble
// refusals (an address too long to carry, two addresses escaping to one
// value) all stop the run. TestEveryRegisteredRefusalHasAStatedSeverity is
// what keeps that from being an assumption - a Summary added to the registry
// that is neither a problem kind's nor the sweep gap's has to be accounted
// for there before it can silently render as a blocker.
func SeverityForRefusal(summary string) Severity {
	if kind, ok := problemKindForSummary(summary); ok {
		return kind.Severity()
	}
	if summary == SummaryIncompleteSweep || summary == SummaryGCPSweepIncomplete || summary == SummaryGCPTypeListIncomplete || summary == SummaryGCPOrphanUnaddressed || summary == SummaryKubernetesSweepUnavailable || summary == SummaryKubernetesSweepDenied || summary == SummaryKubernetesKindUnverified || summary == SummaryKubernetesDryRunUnavailable || summary == SummaryKubernetesDeleteHeld || summary == SummaryHelmNotInManifest || summary == SummaryFieldOwnedByEstate || summary == SummaryFieldOwnersUnavailable || summary == SummaryFieldGranularOrphanUnclassified || summary == SummaryFieldGranularOrphansPending || summary == SummaryFieldHandoverFailed || summary == SummaryFieldSharedWithStock || resourceGraphIncomplete(summary) {
		// A gap in coverage, never a wrong plan: the run in front of the
		// operator is correct and simply did not see everything. The held
		// delete (GitHub issue #1184) is the same severity for a different
		// reason: the apply did what it was asked, and what is reported is
		// the cluster not having finished.
		return SeverityWarning
	}
	return SeverityError
}

// resourceGraphIncomplete reports whether summary is one of the Azure leg's
// incomplete-sweep warnings (GitHub issue #1120): a subscription the
// credential cannot read, one no provider block covers, or a query that
// failed in a way azsweep does not name. An unregistered
// Microsoft.ResourceGraph and a query throttled past its retries are
// refusals, and are absent here.
func resourceGraphIncomplete(summary string) bool {
	switch summary {
	case resourceGraphSummaries[azsweep.SummarySubscriptionUnreadable],
		resourceGraphSummaries[azsweep.SummarySubscriptionUncovered],
		resourceGraphSummaries[azsweep.SummarySweepUnavailable]:
		return true
	}
	return false
}

// problemKindForSummary is [problemSummaries] read backwards. The map is
// injective - TestProblemSummariesAreDistinct - so the reverse lookup is
// well defined rather than dependent on Go's map order.
func problemKindForSummary(summary string) (ProblemKind, bool) {
	for kind, s := range problemSummaries {
		if s == summary {
			return kind, true
		}
	}
	return "", false
}
