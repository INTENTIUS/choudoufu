// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import "sort"

// This file completes GitHub issue #110's first acceptance criterion: every
// hard refusal in the live path, not four of the five passes.
//
// Projection was the one left out, and the omission was written down as a
// fact - commit c26bfcde2 said "stamping and discovery are the other two"
// when internal/live/check's own UncheckedLayers returns three. An audit
// counted twenty-six diagnostics here with no registry at all, which made
// AllRefusals smaller than its doc comment claimed and left the criterion
// unmet while every test passed.
//
// Projection is the stage that turns what discovery bound into prior state:
// it imports or reads each live object through the provider, hydrates
// record-backed effects from the record store, and encodes the result. Its
// refusals are mostly about that machinery failing rather than about the
// configuration being outside the subset, which is why they read differently
// from lint's or identity's. They are still refusals a user sees and has to
// act on, and until now none of them could be looked up.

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

	// Warning marks an entry whose diagnostic is a warning, which does not
	// stop the run. tools/limits-gen reads it through [IsWarning] so the
	// generated table does not rank a warning as a blocker.
	Warning bool
}

// IsWarning reports whether the registered refusal with this summary is a
// warning rather than an error.
func IsWarning(summary string) bool {
	for _, r := range refusals {
		if r.Summary == summary {
			return r.Warning
		}
	}
	return false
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
		Summary: SummaryAdmissionRefusedTheWrite,
		What:    "An admission policy on the records cluster refused a record write the API server's own authorizer allows, and this fork does not know which policy it is. Every record this run writes meets the same policy, so the run stops rather than leaving half an estate recorded (GitHub issue #1448).",
	},
	{
		Summary: "Argument values could not be recorded",
		What:    "An apply could not classify or store the argument values a provider's read never gives back (GitHub issue #275) - no provider access, a failing read, or a store that refused the write. Nothing in the live system changed; the arguments involved will be proposed for update again on the next plan.",
	},
	{
		Summary: "Cannot decode a persisted record",
		What:    "A record read from the record store could not be decoded into the type it describes - a record written by a different version of this tool, or one edited by hand.",
	},
	{
		Summary: "Cannot encode a deposed object",
		What:    "GitHub issue #361's crash-window recovery read a deposed object discovery matched against this estate's record, but the result could not be encoded against the provider's schema for its type; the deposed object is left recorded but not folded into this plan.",
	},
	{
		Summary: "Cannot encode a projected object",
		What:    "A live object read from the cloud could not be encoded against the provider's schema for its type.",
	},
	{
		Summary: "Cannot clear the destroyed estate's remaining records",
		What:    "GitHub issue #1883: a destroy of the whole estate removes the records its plan never read (an address a moved block, an orphan destroy or live-mv -from-estate left behind), and listing the store or removing one of them failed. A warning: the records are left in place and a later destroy removes them.",
	},
	{
		Summary: "Cannot confirm the destroy removed every record",
		What:    "GitHub issue #1355: after a destroy of the whole estate, listing or reading the record store back to confirm no record-backed instance survived failed. Nothing is known to be wrong, but the destroy is not reported complete until the check succeeds.",
	},
	{
		Summary: "Cannot import for projection",
		What:    "The provider refused the import this projection needed to read a resource's current state.",
	},
	{
		Summary: "Cannot list the record store",
		What:    "The record store could not be listed, so record-backed resources whose configuration block was removed cannot be found.",
	},
	{
		Summary: "Cannot merge the address annotation into this annotations value",
		What:    "GitHub issue #1639's address annotation (NodeResolver.stampedAddressAnnotation) found a Kubernetes metadata.annotations value, on a typed metadata block or inside a kubernetes_manifest, it does not know how to add the choudoufu.intentius.io/tofu-address annotation into - a value that is neither a map nor an object, or one holding a non-string element - so it left the annotations exactly as evaluated. The tofu-estate label beside it is still written; only the address annotation is missing.",
	},
	{
		Summary: "Cannot set the address annotation on an unresolved annotations value",
		What:    "GitHub issue #1639's address annotation found a Kubernetes metadata.annotations value that is not yet known at plan time, so it could not add the choudoufu.intentius.io/tofu-address annotation and left the annotations exactly as evaluated. The tofu-estate label beside it is still written.",
	},
	{
		Summary: SummaryARMBodyNotMergeable,
		What:    "GitHub issue #1120's ARM branch of the node-path stamp found an azapi_resource body, or a body.tags, it cannot add the ownership markers into - a body that is marked as a whole while the configuration sets no top-level tags (with them set, GitHub issue #2207, the marker goes there), a body that is not an object, or a tags entry that is not a string - so it left the configuration value as evaluated and wrote no marker.",
		Warning: true,
	},
	{
		Summary: "Cannot merge ownership markers into this labels value",
		What:    "GitHub issue #1061's label branch of the node-path stamp (NodeResolver.stampedMetadata) found a Kubernetes metadata.labels value it does not know how to add the tofu-estate marker into - a non-map value, or a map holding a non-string element - so it left the resource's configuration value exactly as evaluated. The Kubernetes sibling of \"Cannot merge ownership markers into this tags value\".",
	},
	{
		Summary: "Cannot merge ownership markers into this manifest value",
		What:    "GitHub issue #1079's manifest branch of the node-path stamp (NodeResolver.stampedManifest) found a kubernetes_manifest value it does not know how to add the tofu-estate label into - a manifest that is not an object constructor, one with no metadata object, or a metadata.labels that is neither an object nor a map of strings - so it left the resource's configuration value exactly as evaluated. The manifest sibling of \"Cannot merge ownership markers into this labels value\".",
	},
	{
		Summary: "Cannot merge ownership markers into this metadata block",
		What:    "GitHub issue #1061's label branch found a Kubernetes metadata block that is not exactly one object with a labels attribute - the shape every label-surface schema requires - so it left the resource's configuration value exactly as evaluated.",
	},
	{
		Summary: SummaryGoogleLabelDefaultsUnread,
		What:    "GitHub issue #1119: a hashicorp/google provider block's default_labels key set or add_terraform_attribution_label is not known statically, so the projection could not rebuild terraform_labels after the read, which the provider empties on a prior re-derived without the local state file. Each labelled resource through that provider shows terraform_labels as a change on such a plan. A default label whose key is written out and whose value comes from another resource or a data source is read: only the keys are needed.",
		Warning: true,
	},
	{
		Summary: "Cannot merge ownership markers into this tags value",
		What:    "GitHub issue #388's node-path stamp (NodeResolver.AdjustConfigValue) found a tags argument it does not know how to add the two ownership markers into - a non-map value, a map of something other than strings, or a map holding a non-string element - so it left the resource's configuration value exactly as evaluated.",
	},
	{
		Summary: "Cannot persist a record",
		What:    "Writing a record for an effect back to the record store failed.",
	},
	{
		Summary: SummaryRecordStoreWriteFailed,
		What:    "GitHub issue #1287: a migration could not write the record for an instance whose only ownership carrier is that record, so nothing claims the live object and the next plan would propose creating a second copy of it. The migration is incomplete and has to be run again.",
	},
	{
		Summary: "Cannot read a parent's identity from the projection",
		What:    "A resource whose identity is derived from its parent's could not read that parent, because the parent is not in this projection.",
	},
	{
		Summary: "Cannot read a persisted record",
		What:    "The record store could not be read.",
	},
	{
		Summary: "Cannot read a recorded deposed object",
		What:    "GitHub issue #361's crash-window recovery could not read, live, a deposed object discovery matched against this estate's record - the provider errored. The deposed object is left recorded but not folded into this plan; a later run tries again.",
	},
	{
		Summary: "Cannot read for projection",
		What:    "The provider refused the read this projection needed to fill in a resource's current state.",
	},
	{
		Summary: SummaryFieldManagerUnresolved,
		What:    "GitHub issue #1191: a field-granular Kubernetes resource (kubernetes_labels, kubernetes_annotations, kubernetes_env, the *_v1_data types, kubernetes_node_taint) declares a field_manager whose value is not known until apply. Under a live block the field manager is the ownership marker for a resource that owns fields rather than an object, so the plan stops rather than write under a name it cannot check. Remove the argument and the run writes under choudoufu:<estate>.",
	},
	{
		Summary: "Cannot set ownership markers on a marked configuration value",
		What:    "GitHub issue #388's node-path stamp found a resource instance's whole evaluated configuration value marked as sensitive, a shape ordinary block evaluation does not produce, and declined to unmark it rather than guess; the resource's ownership markers were left for the HCL-level stamp (or an operator) to write.",
	},
	{
		Summary: "Cannot set ownership markers on a marked manifest value",
		What:    "GitHub issue #1079's manifest branch found a kubernetes_manifest metadata object marked as a whole (sensitive, or otherwise) and will not unmark it to write the tofu-estate label; the configuration value is left as evaluated. The manifest sibling of \"Cannot set ownership markers on a marked metadata block\".",
	},
	{
		Summary: "Cannot set ownership markers on a marked metadata block",
		What:    "GitHub issue #1061's label branch found a Kubernetes metadata block marked as a whole (sensitive, or otherwise) and will not unmark it to write the tofu-estate label; the configuration value is left as evaluated. The Kubernetes sibling of \"Cannot set ownership markers on a marked configuration value\".",
	},
	{
		Summary: "Cannot set ownership markers on an unresolved manifest value",
		What:    "GitHub issue #1079's manifest branch found a kubernetes_manifest manifest, metadata or metadata.labels value that is not yet known at plan time, so the tofu-estate label could not be added at the node; the configuration value is left as evaluated. The manifest sibling of \"Cannot set ownership markers on an unresolved labels value\".",
	},
	{
		Summary: "Cannot set ownership markers on an unresolved labels value",
		What:    "GitHub issue #1061's label branch found a Kubernetes metadata.labels value that is not yet known at plan time, so the tofu-estate label could not be added at the node; the configuration value is left as evaluated. The Kubernetes sibling of \"Cannot set ownership markers on an unresolved tags value\".",
	},
	{
		Summary: "Cannot set ownership markers on an unresolved metadata block",
		What:    "GitHub issue #1061's label branch found a Kubernetes metadata block that is not yet known at plan time, so the tofu-estate label could not be added at the node; the configuration value is left as evaluated.",
	},
	{
		Summary: "Cannot set ownership markers on an unresolved tags value",
		What:    "GitHub issue #388's node-path stamp found a resource's tags argument not yet known at plan time, so it could not merge the two ownership markers into it; the resource's configuration value is used unchanged.",
	},
	{
		Summary: SummaryARMTagsBodyUnknown,
		What:    "GitHub issue #1120: an azapi_resource whose body is not known at plan time and whose top-level tags argument is unset or not known, so the stamp cannot tell whether its tags go in body.tags or in the top-level tags argument. azapi refuses both and ignores the top-level argument when body carries tags, so the stamp refuses rather than guess. A known top-level tags argument settles it (GitHub issue #2142's Azure audit): azapi sends that, or refuses a body that also carries tags.",
	},
	{
		Summary: "Could not write the discovery hint",
		What:    "Guided discovery's plan-cost hint could not be written to the estate's record store, so the next run pays a full estate sweep instead of a narrowed one.",
	},
	{
		Summary: "Workspaces share this estate's records",
		What:    "GitHub issue #2221: two or more workspaces (an Atmos stack per workspace is the usual way) have applied to the same estate. Workspaces are ignored under live resource markers, so they read and write the same records and the same marked resources. This is a warning naming both; give each environment its own estate name if they are meant to be separate.",
	},
	{
		Summary: "Could not write the local state file",
		What:    "GitHub issue #685's local state file could not be written (default: choudoufu-cache.tfstate under the data dir; CHOUDOUFU_STATE_CACHE overrides the path, the value off disables), so the next plan rebuilds prior state from live reads instead of starting from the file. This costs API calls and not correctness: an entry in the file is a candidate verified against the tag index, and ownership is never read from it, so an absent file is the same as a stale one.",
	},
	{
		Summary: "Cyclic parent-derived identities",
		What:    "Two or more resources derive their identities from each other, directly or transitively, so none of them can be built first.",
	},
	{
		Summary: "Empty import identity",
		What:    "A resource resolved to an import identity with no content, which no provider can import.",
	},
	{
		Summary: SummaryIdentityUnresolvedNoAddress,
		What:    "The static evaluator could not resolve an instance's identity, the plan-node seam found no record, marker entry or evaluated identity for it either, and a live object this block may already have created cannot be bound back to it: on Kubernetes, the sweep found an object of the type carrying the estate label and no address annotation (one an older build made, or one migrated from stock state before live-import stamped it) or one whose annotation names this block and did not bind to it (GitHub issue #1737), or could not list every kind the type can declare. A create there would flap against the orphan sweep, so the refusal stands instead of planning one (GitHub issues #1539, #1641). Where the sweep listed every kind and found no such object, the create is planned, and the object it makes carries the annotation the next sweep binds.",
	},
	{
		Summary: "Ignoring an additional imported object",
		What:    "An import returned more than one object where one was expected; the extra objects are dropped and this says so rather than choosing silently.",
	},
	{
		Summary: SummaryRemovedWithoutIdentity,
		What:    "A projection's ReadResource came back with a null object and one error, terraform-plugin-framework's \"Missing Resource Identity After Read\": the provider's own Read removed the object (it does not exist) and the framework then complained that the removed object had no identity. Treated as an ordinary absence, the same as a null read result. The same complaint over a non-null object stays a failure. Reached by an import-by-ID of a framework resource with an identity schema, hashicorp/kubernetes 3.3.0's kubernetes_namespace_v1 the founding case.",
	},
	{
		Summary: "Import reported absence as an error",
		What:    "The provider's ImportResourceState call for a resource failed with a diagnostic shaped like a generic not-found response (terraform-plugin-sdk's retry.NotFoundError default message, or the raw AWS ResourceNotFoundException code) rather than an empty ImportedResources list. Treated as an ordinary absence, the same as an empty list or a null read result, not a provider failure.",
	},
	{
		Summary: SummaryListedNotImportable,
		What:    "GitHub issue #596: the provider's own list call returned a live object carrying this estate's tofu-estate marker and a tofu-address marker naming a declared instance, and the provider then answered that nothing exists at the identity that same listing served for it. The two answers contradict each other, so the plan refuses rather than propose creating a duplicate of the object it just listed. A list-served identity is used as the discriminator precisely because a tagging-API sighting is not proof of existence - deleted objects linger in the tag index - so an instance whose only sighting was the tag index still takes the ordinary ABSENT path and a genuine rebuild is never blocked.",
	},
	{
		Summary: "Live resource marked for another address",
		What:    "A live object at the identity a declared instance names carries this estate's marker under a different resource address, or under no address at all, so it is another instance's object (or a malformed marker) and is not projected. On a declared Azure resource read at the id its own block computes this is an error instead, under \"Live object marked for another owner at the declared id would be overwritten\", because the create it would leave standing is a PUT over that object (GitHub issue #2135).",
	},
	{
		Summary: "Live resource outside this estate",
		What:    "A live object bound by discovery carries an estate marker other than this run's, so it belongs to a different estate and is not projected. On a declared Azure resource read at the id its own block computes this is an error instead, under \"Live object marked for another owner at the declared id would be overwritten\", because the create it would leave standing is a PUT over that object (GitHub issue #2135).",
	},
	{
		Summary: SummaryVerifiedNotImportable,
		What:    "GitHub issue #1043: this same run's own estate-wide tag sweep found a live object carrying this estate's tofu-estate marker and a tofu-address marker naming a declared instance whose identity comes out of configuration (a derived/concrete identity, never a provider list call), and reading that instance back by its own identity then reported that nothing exists there. The two answers come from this same run and contradict each other, so the plan refuses rather than propose creating a duplicate of the object its own tag sweep just saw. [ReasonListedNotImportable]'s sibling for the population that guard's own doc comment names as deliberately uncovered.",
	},
	{
		Summary: "No configuration to project",
		What:    "Projection was given no configuration. A caller error, not a configuration one.",
	},
	{
		Summary: "No identity resolutions to project",
		What:    "Projection was given no identity resolutions to build from. A caller error, not a configuration one.",
	},
	{
		Summary: "No provider access",
		What:    "Projection was given no configured provider handle to read live state with. A caller error, not a configuration one.",
	},
	{
		Summary: "No provider for a deposed object",
		What:    "GitHub issue #361's crash-window recovery matched a deposed object against this estate's record, but neither the record nor the current resource block names a provider to read it through. The deposed object is left recorded but unread.",
	},
	{
		Summary: "No provider for an undeclared resource",
		What:    "An owned-but-undeclared resource was found whose provider this run has no handle for, so its current state cannot be read. Reported as a warning: the sweep still knows the resource exists.",
	},
	{
		Summary: SummaryUntaggableUnrecorded,
		What:    "GitHub issue #2141: an apply created or updated a resource whose type has no marker surface (an untaggable AWS or Azure type, so the record is the only thing that remembers the estate owns it), and no identity record could be written for it - the record store cannot hold that type's identity in full, or the identity is an attribute the provider marks sensitive - and no earlier record holds one. Names the type and every such address. A warning: the resource exists, but if its block is later removed no plan will find it to destroy and it is left running outside every estate. Destroy it with tofu destroy -target before removing the block, or remove it by hand afterwards. Taggable types reaching the same branch are only logged, because their marker still decides ownership.",
		Warning: true,
	},
	{
		Summary: "No source for this instance's identity",
		What:    "GitHub issue #388's plan-node seam ([NodeResolver], ruling 4/#365) found no record, no live marker, and no identity this run could derive from the instance's own evaluated configuration. Refused by default, because nothing here can tell a genuinely new instance apart from a real one this run simply cannot see yet; strict { no_source_create = \"create\" } selects stock's own behavior (plan a create) instead.",
	},
	{
		Summary: "No state returned by the provider",
		What:    "A provider read or import returned no object at all, so there is nothing to project for that resource.",
	},
	{
		Summary: SummaryMarkerConflict,
		What:    "GitHub issue #451's node-path stamp (NodeResolver.AdjustConfigValue) found a resource instance's own configuration already declaring a tofu-estate or tofu-address tag that names a different estate or address than this run resolved. A plan never overwrites a marker naming another estate or address: fix the tag, or - for an address conflict - run live-mv. Ports internal/live/stamp's own SummaryMarkerConflict refusal (stamp/summaries.go) to the node path, with matched text.",
	},
	{
		Summary: SummaryMarkerNotStored,
		What:    "GitHub issue #1192: the object the provider returned after ApplyResourceChange does not carry a marker this run sent, so something between the write and the stored object discarded or rewrote it - a Kubernetes admission policy or controller enforcing a label scheme, an AWS Organizations tag policy, an Azure Policy assignment with a modify or append effect on tags, or AKS copying a cluster's tags over those of an existing resource it is given. A create is reported as a warning, because the object was really added and the next plan reads it as a resource outside the estate and says so. An update that lost tofu-estate is an error, because its whole content was the marker, nothing it wrote lasted, and every later run would otherwise repeat it and report a change that did not happen. Permit tofu-estate wherever labels or tags are governed, or set markers = record for the type. No live read is issued: the value judged is the one the provider already returned.",
	},
	{
		Summary: SummaryMarkerNotWritten,
		What:    "GitHub issue #1084: the instance's type cannot carry tags in the call that creates it (live/registry.json: tagging.tag_on_create false - a Route 53 hosted zone, say), so the node writer withheld this fork's ownership markers from the create and the live path wrote them onto the created object immediately after, through the Resource Groups Tagging API's TagResources, and that write failed. The object exists, unmarked, and is named by ARN and id; the diagnostic prints the aws resourcegroupstaggingapi tag-resources command that marks it, which is the same operation this run attempted. The instance is not reported complete.",
	},
	{
		Summary: SummaryNoPostCreateWrite,
		What:    "GitHub issue #1742: the instance's provider family says its create call cannot carry the ownership marker, so the node writer would withhold it from the create, and the family's answers name nothing that would write it afterwards - its surface's post-create write is never-needed or unanswered, or the family carries the block address outside the marker map such a write sets. An error at plan, before anything is created, naming the instance and the answer that disagrees: creating the object would leave it carrying no marker naming the estate, and nothing is created silently. No AWS or Kubernetes type reaches it; it guards a family whose answers disagree.",
	},
	{
		Summary: SummaryFieldManagerNotCarried,
		What:    "GitHub issue #1191: the estate name cannot be written as a server-side-apply field manager name - choudoufu:<estate> is over the API server's 128 characters - so the node-path stamp refuses to mark a field-granular Kubernetes resource with it. Rename the estate.",
	},
	{
		Summary: "Ownership marker is not a legal label value",
		What:    "GitHub issue #1061: the estate name cannot be written as a Kubernetes label value - over 63 characters, or ending in a hyphen, both legal estate names - so the node-path stamp refuses to mark a Kubernetes resource with it rather than write a label the API server rejects. Rename the estate, or keep the resource out of a Kubernetes estate. See live/MARKERS.md, \"Kubernetes: one label\".",
	},
	{
		Summary: SummaryARMTypeNotStamped,
		What:    "GitHub issue #1120: an azapi_resource whose ARM type and API version are not known to take tags (the taggability table generated from azapi's type data says it does not, or does not know it and the configuration sets no top-level tags of its own: GitHub issue #2207), so the stamp writes no marker rather than one Azure would refuse.",
		Warning: true,
	},
	{
		Summary: SummaryARMDefaultTagsUnknown,
		What:    "GitHub issue #2147: an azapi_resource that sets no tags of its own, of a type azapi gives its provider's default_tags, under a provider block whose default_tags this run cannot read before it starts (or that is not a map of strings). azapi sends the default tags only when the resource's tags is null, so a marker written alone would replace them; the stamp writes no marker instead.",
		Warning: true,
	},
	{
		Summary: "Parent-derived identity with no formula",
		What:    "A resource's identity is meant to be derived from its parent's, and the identity table carries no formula saying how.",
	},
	{
		Summary: "Persisted record does not match the current schema",
		What:    "A record in the record store was written against a different schema for its type than the installed provider now offers.",
	},
	{
		Summary: "Provider produced an invalid object",
		What:    "A provider returned an object that does not conform to its own declared schema.",
	},
	{
		Summary: "Provider unavailable",
		What:    "The provider configuration a resource needs could not be started or configured.",
	},
	{
		Summary: "Record store write conflict",
		What:    "Two runs wrote the same record concurrently, so this run's write was rejected rather than overwriting the other's.",
	},
	{
		Summary: "Cannot record a located identity",
		What:    "An applied resource whose live object carries no ownership marker had no identity that could be written to the record store, so no later run could find it again and the next plan would propose creating a second one.",
	},
	{
		Summary: "Cannot read a located record",
		What:    "The record saying which live object a markerless resource owns could not be read: the store failed, the payload did not decode, or it names a different resource address. Reading on would bind the instance to another object's identity.",
	},
	{
		Summary: SummaryUnrecordedMarkerless,
		What:    "The maintainer's ruling of 2026-10-20: a declared instance of a type with no marker surface was read live at the identity its configuration computes, and the estate's record store holds no record of it, so nothing says this estate made the object. It is left out of the prior state and the plan proposes the create, as stock does for an object its state does not hold. A destroy that left the object in place (a google_project_service with disable_on_destroy unset) and a lost record store both end here. AWS types are unaffected: their untaggable types are attachments owned through their tagged parents. Restoring the record store, live-import from a state file, or policy { declared_untagged = \"adopt\" } admits the object.",
		Warning: true,
	},
	{
		Summary: SummaryStaleRecord,
		What:    "GitHub issue #364 unit B's universal record-first read found an object through the estate's record store, but the object's own tofu-address marker does not confirm it - it names a different address, or (for a taggable type) there is no address marker at all. The record is treated as absent rather than as a claim to defend: the instance falls back to marker discovery or static derivation, exactly as if no record existed for it. Always a warning; the plan that follows is correct either way.",
	},
	{
		Summary: "Record-backed instance with no record store",
		What:    "An effect resource that keeps its whole state in a record was projected against an estate with no record store at all - possible only with no live block, since GitHub issue #364 every live block implies one - so there is nowhere to read its prior state from.",
	},
	{
		Summary: SummaryLocatedNoStore,
		What:    "A resource whose live object can carry no ownership marker was projected against an estate with no record store at all - possible only with no live block, since GitHub issue #364 every live block implies one - so nothing can say which live object it is. Adding a live block is the fix, not declaring a record_store: one with no record_store block of its own already gets an implied local store.",
	},
	{
		Summary: SummaryLocatedIdentityNotRecorded,
		What:    "A migration (liveimport's Approve) read the identity of an untaggable, unlistable resource but could not write it into the estate's record store: a write conflict with a different identity already there, or a store failure. The instance stays findable only by hand until this is resolved; nothing in the live system changed.",
	},
	{
		Summary: SummaryManifestRemovalUndetectable,
		What:    "A label or an annotation this estate's own record says a kubernetes_manifest block declared is gone from the configuration and still on the live object, but this run will not propose removing it (GitHub issue #1211). Either the safety rail could not be consulted - no cluster client was supplied, the cluster would not answer, the block's field_manager name is not statically resolvable, or the live object carries no metadata.managedFields - or it answered that another field manager owns the key now, in which case server-side apply would decline the removal anyway. Everything the configuration does declare is still compared against the live object.",
	},
	{
		Summary: SummaryProvisionedUnreadable,
		What:    "An estate's provisioner record - the one bit saying a create-time provisioner failed on a live object (GitHub issue #353) - exists but could not be used: the store failed, the payload did not decode, or it names a different resource address. Reading on would report a half-provisioned object as healthy and never run the provisioner again.",
	},
	{
		Summary: SummarySecretsCapacityExceeded,
		What:    "Under strict { secrets = \"ssm\" }, the estate's records would reference more SecureString parameters of one tier than an AWS account holds per region (10,000 standard, 100,000 advanced). Refused before the first parameter or record is written, since a run that reached the ceiling partway would commit some secrets and not others (GitHub issue #1515, #1309's arithmetic).",
	},
	{
		Summary: SummarySecretsCapacityNear,
		Warning: true,
		What:    "Under strict { secrets = \"ssm\" }, the estate's records will reference at least nine tenths of a tier's per-account, per-region parameter ceiling. A warning, not a refusal: whether they fit depends on the account's other parameters, which the run does not read (GitHub issue #1515).",
	},
	{
		Summary: SummarySecretsCapacityUncounted,
		Warning: true,
		What:    "Under strict { secrets = \"ssm\" }, the post-plan count of the SSM parameters the estate will reference could not be made (a record could not be read or decoded, or a planned value could not be). The store's own check still runs before the first parameter is written, on the parameters the run can see (GitHub issue #2393).",
	},
	{
		Summary: SummarySecretsAdvancedTier,
		Warning: true,
		What:    "Under strict { secrets = \"ssm\" }, a single secret value over 4 KB (a PEM private key, usually) is kept in SSM's advanced tier, at $0.05 per parameter-month. Announced on every run that reads or writes it, naming the instance and the parameter (GitHub issue #1515, ruling 3).",
	},
	{
		Summary: SummarySecretsContractWaived,
		Warning: true,
		What:    "Under strict { secrets = \"ssm\" }, the ssm block's allow_insecure waives one of the first-contact assertions (customer_managed_key, parameter_access), and the run proceeded without it. Announced by the run that writes, with what the waiver costs (GitHub issue #2393).",
	},
	{
		Summary: SummaryResidueUnreadable,
		What:    "An estate's residue record - the argument values an earlier apply sent that the provider's read never gives back (GitHub issue #275) - exists but could not be used: the store failed, the payload did not decode, or it names a different resource address. The plan continues from what the provider returned, so those arguments are proposed for update again.",
	},
	{
		Summary: "Resolved instance missing from the configuration",
		What:    "Projection was handed a resolution for an address the configuration does not declare. The resolutions and the configuration came from different runs; a bug in whatever assembled them.",
	},
	{
		Summary: "Resource type has no classic Importer",
		What:    "A resource type projection needed to read back has no ImportResourceState implementation at all - a fixed property of the provider's own code (GitHub issue #331), not a transient failure. Admitted for naming and reference purposes only; refused here rather than risk proposing a create for an object this run cannot verify.",
	},
	{
		Summary: SummaryEstateBoundaryRefusedTheWrite,
		What:    "live/kubernetes/estate-boundary.yaml refused a record write because this run's identity holds no \"use\" grant on its estate. The refusal carries the estate-grant.yaml line that fixes it. It is raised when the store is opened, so a plan stops as well as an apply (GitHub issue #1448).",
	},
	{
		Summary: "The destroy left record-backed instances behind",
		What:    "GitHub issue #1355: a destroy of the whole estate finished, and the record store still holds a record-backed instance's record that the destroy's plan never listed. For a record-backed resource the record is the instance, so it was not destroyed, and the run fails rather than report a complete destroy.",
	},
	{
		Summary: "The record store contradicts itself about a record",
		What:    "Listing the record store names a key, and reading that same key for this plan came back with no record there. Prior state cannot be built from two answers that disagree, and an instance quietly missing from prior state is an instance a destroy never proposes and never reports. GitHub issue #1355.",
	},
	{
		Summary: SummaryNameHeld,
		What:    "GitHub issue #1546: a declared built-in Kubernetes object (a type whose schema carries metadata.labels) was read on the cluster at the namespace and name its block declares, and it carries no tofu-estate label. Under declared_untagged's default the plan would propose creating it, which the API server refuses with 409 AlreadyExists while the unlabelled object holds the name, so the run stops instead. policy { declared_untagged = \"adopt\" } adopts the object, and writing tofu-estate=<estate> onto it does the same by hand. An absent object never triggers this; nor does a *_default_* type such as kubernetes_default_service_account, whose create adopts the existing object; kubernetes_manifest is left to the server's own dry run, and AWS types are unaffected. The same refusal stops a declared markerless instance with no record whose provider family says a create at a held identity collides (the 2026-10-20 ruling): the google family says so for a type whose create Google refuses with 409 alreadyExists at a held name, such as google_compute_firewall, and for a labelless type whose create the provider source does not show either way.",
	},
	{
		Summary: SummaryMovedRecordsAmbiguous,
		What:    "A declared markerless instance with no record at its own address, under the 2026-10-20 ruling, is owned when exactly one address its honoured moved blocks lead from holds a record: a stock moved block does not re-key the record store, so after a rename the record sits at the old address. When more than one such address holds a record, nothing says which is this instance's, so the plan stops and names the instance and every recorded moved-from address rather than picking one or planning a create. Removing the stale records, or using live-mv, which moves a record to its new address, clears it.",
	},
	{
		Summary: SummaryOverwriteAtKey,
		What:    "GitHub issue #1120, ruled on #1122: a declared Azure resource (azurerm, or azapi_resource) was read at the ARM id its block declares, and it carries no tofu-estate tag. Under declared_untagged's default the plan would propose creating it, and an ARM create is a PUT, which updates an object already at that id instead of failing; the run stops instead, before anything is applied. Both providers read the id before their PUT and fail the apply when an object is there, azapi_resource always and azurerm for most types unless its features block sets skip_import_check_on_create_and_allow_overwriting_existing_resources, so the refusal is usually earlier than an apply-time error and, under azurerm with that flag or a type that skips the read, the only guard against a silent takeover (GitHub issue #2133); the message says which applies to the resource's provider. It holds under declared_untagged = \"refuse\" (the default), \"keep\" and \"report\": unlike #1546's refusal, keep and report do not soften it, since those verbs leave the same create standing, and lint's policy-overwrite-at-key refuses them before any plan. \"adopt\" and \"converge\" never reach it, because they admit the object first and the plan writes this estate's markers onto it. policy { declared_untagged = \"adopt\" } adopts the object, and writing the tofu-estate and tofu-address tags onto it does the same by hand. An azapi_resource whose ARM type takes no tags at its API version (Microsoft.Authorization/roleAssignments, for one) carries no marker and none is looked for: a record in the estate's record store binding it admits it, and without one the message names that record as the missing carrier and offers adopt and live-import -approve, which write it, never tags. An absent object never triggers this; an object carrying another estate's marker, or this estate's for another address, is refused under its own summary, \"Live object marked for another owner at the declared id would be overwritten\" (GitHub issue #2135); AWS and Kubernetes types are unaffected.",
	},
	{
		Summary: SummaryOverwriteMarkedAtKey,
		What:    "GitHub issue #2135, ruled 2026-10-20, widening #1120's refusal: a declared Azure resource (azurerm, or azapi_resource) was read at the ARM id its block declares, and it carries an ownership marker that is not this block's - another estate's tofu-estate, or this estate's with a tofu-address naming another instance or none that can be read. On AWS and Kubernetes those are the \"Live resource outside this estate\" and \"Live resource marked for another address\" warnings, beside a plan proposing the create; on Azure that create is a PUT that would write this block's markers over the object, so the run stops instead, under every policy verb, before anything is applied. The message names the marker found (estate and address) and the usual causes of a marker no choudoufu run wrote: AKS copying a cluster's tags over those of the existing route table, public IP or virtual network it is given, and an Azure Policy modify effect. Remedies: strict { markers \"record\" } for the type, which holds its identity in the record store so the copied tags decide nothing; keeping the resource out of the estate or out of the cluster's resource groups; a moved block or live-mv for a real move; live-mv -from-estate or live-import -approve to take another estate's object over deliberately. An object carrying this exact block's marker is admitted, and an absent object never triggers this.",
	},
	{
		Summary: "Unsupported resource type for the provider",
		What:    "A resource's type is not one the configured provider serves.",
	},
	{
		Summary: SummaryRemovalProviderNotConfigured,
		What:    "GitHub issue #1729: a resource this estate owns has no resource block left, and the provider the run would read it through does not serve its type, usually because the provider and its resources were removed in one edit. The refusal names the address, the type and the provider the record store holds it under; adding that provider's configuration back lets the removal be planned. A skip would drop the removal silently.",
	},
	// GitHub issue #1371: the cross-estate output read (estateoutputs.go).
	{
		Summary: SummaryEstateOutputsDenied,
		What:    "A data \"terraform_estate_outputs\" block declares that this estate reads another estate's recorded root outputs, and the record store refused the read by policy. The refusal names the other estate and the grant to add (for an s3 store, render-policy.sh's --reads-outputs-of; for a kubernetes store, a Role granting get on the other estate's output Secrets by name in its namespace).",
	},
	{
		Summary: SummaryEstateOutputsUndeclared,
		What:    "A data \"terraform_estate_outputs\" block reads another estate's outputs through a record_store \"kubernetes\" block that declares no reads_outputs_of block for that estate. Each estate's records are in a namespace of their own, and another estate's is opened only when the configuration names it, so the read is not attempted. The refusal gives the block to add.",
	},
	{
		Summary: SummaryEstateOutputsUnreadable,
		What:    "Another estate's recorded outputs could not be read for a reason other than a missing grant: the record store is not open, its KMS key refused or cannot be used, a record would not decode, or the estate name is outside the marker grammar.",
	},
	{
		Summary: SummaryEstateOutputNotRecorded,
		What:    "A data \"terraform_estate_outputs\" block names an output the other estate has no record of: it has not applied since declaring it, it declares no such output, or the output is sensitive or not wholly known, neither of which is ever recorded.",
	},
	{
		Summary: SummaryEstateOutputsSelf,
		What:    "A data \"terraform_estate_outputs\" block names the estate the configuration itself is.",
	},
	{
		Summary: SummaryEstateOutputsAsOf,
		What:    "A warning on every successful cross-estate output read: the values are a copy as of the other estate's last apply, with the time it recorded them.",
		Warning: true,
	},
	{
		Summary: SummaryEstateOutputNotInPlan,
		What:    "plan -estate-outputs-from handed another estate's plan, and a data \"terraform_estate_outputs\" block names an output that plan does not carry (#2051).",
	},
	{
		Summary: SummaryEstateOutputUnknownInPlan,
		What:    "plan -estate-outputs-from handed another estate's plan, and an output read from it is only known after that estate applies; the plan is never made on an unknown or a placeholder (#2051).",
	},
	{
		Summary: SummaryEstateOutputSensitiveInPlan,
		What:    "plan -estate-outputs-from handed another estate's plan, and an output read from it is sensitive, which never crosses to another estate (#2051).",
	},
	{
		Summary: SummaryEstateOutputsFromPlan,
		What:    "A warning on every cross-estate output read answered from another estate's plan rather than its record, which its saved plan's apply checks against the record (#2051).",
		Warning: true,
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
