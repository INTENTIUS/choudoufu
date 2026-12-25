// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import "strings"

// Stage is one step of the gauntlet. The registry below is the only place a
// stage is described: live/GAUNTLET.md, the site's progress pages and the
// artifact schema are all rendered from it, and TestRenderedDocsAreCurrent
// fails when they drift.
//
// Every stage is a comparison against stock OpenTofu. "Proves" says what a
// pass means, "Oracle" says what stock's answer to the same question is and
// how it is compared, and "Break" says how a script demonstrates that its
// check is load-bearing (BREAK=1 must make the stage fail). A stage with
// Status "planned" is declared so the docs name it, but no estate is held to
// it: it does not count toward "clear" until its Status is flipped to
// "active".
//
// Headline is a second, independent axis: whether an active stage counts
// toward the two headline bars (core/all estates clear) and toward what
// `next` selects as work. Every stage that gates the bars carries
// Headline: true. A stage whose own Proves text says it is "tested and
// shown per estate; not part of the headline bars" (currently "strict")
// carries Headline: false: flipping its Status to active starts it running
// and being reported per estate, without moving either bar and without
// `next` ever picking it as the unit to fix (#482 - before this field
// existed, isClear and NextUnits keyed strictly off Status, so flipping such
// a stage active would have silently widened what the bars gate on, far
// past what the stage's own docs claim). For a headline stage, flipping
// Status to active is still the deliberate change that lowers the bars
// until estates catch up.
//
// Tier1Gated is a third, independent axis (#999): whether a headline
// stage's activation evidence is a tier-1 fixture (live/behaviors.json,
// #522's ruling) rather than one hand-written section per estate. #491 and
// #643 retired the sweep model that used to supply those sections, so an
// estate with no section for such a stage is not evidence the estate
// fails it - it is evidence the estate has never been asked to run it.
// isClearAgainst (artifact.go) treats a "not_run" verdict on a
// Tier1Gated stage as neutral rather than as a miss: an estate that never
// exercises it stays clear. A genuine "fail" still fails it, and a genuine
// per-estate "pass" - reference-ec2-vpc's day2_crash, a survivor of the
// retired sweep model - still counts, exactly as it would for any other
// headline stage. This is the maintainer's ruling on #999 (option 2 over
// "tier-1 stages never gate clear" - chosen specifically so a real,
// already-recorded pass like that one keeps counting instead of being
// discarded). Every other headline stage (Tier1Gated: false) is unaffected:
// a "not_run" on it still breaks clear, exactly as it always has.
type Stage struct {
	ID         string `json:"id"`
	Order      int    `json:"order"`
	Title      string `json:"title"`
	Status     string `json:"status"`      // "active" or "planned"
	Headline   bool   `json:"headline"`    // counts toward the two bars and toward `next`, once active
	Tier1Gated bool   `json:"tier1_gated"` // "not_run" is neutral for `clear`, not a miss; "fail" still fails it (#999)
	Proves     string `json:"proves"`
	Oracle     string `json:"oracle"`
	Break      string `json:"break"`
	// Substrates says how the stage reads on a substrate other than the
	// floci emulator (#1067), keyed by substrate name (SubstrateKind,
	// SubstrateFlociEKS, SubstrateFlociAz). A
	// stage absent from the map applies there exactly as written. A note
	// beginning "n/a: " means the stage cannot be run on that substrate:
	// Rebuild (artifact.go) records it as VerdictNA for every estate on
	// that substrate, neutral for clear, and the reason renders beside the
	// stage rather than the stage being skipped silently. Any other note is
	// that substrate's own oracle, rendered under the stage's Oracle line.
	Substrates map[string]string `json:"substrates,omitempty"`
}

// NotApplicable reports whether the stage cannot run on substrate, and why.
func (s Stage) NotApplicable(substrate string) (reason string, na bool) {
	note, ok := s.Substrates[substrate]
	if !ok || !strings.HasPrefix(note, naPrefix) {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(note, naPrefix)), true
}

// naPrefix marks a Substrates note as "this stage does not apply here".
const naPrefix = "n/a:"

const (
	StatusActive  = "active"
	StatusPlanned = "planned"
)

// Stages is the gauntlet, in order.
func Stages() []Stage { return stagesSource() }

// stagesSource is where [Stages] reads the registry. A test swaps it to
// exercise a mechanism no registered stage uses today: since #1641 no
// stage is n/a on kind, and the n/a rules still have to hold for the next
// one that is.
var stagesSource = registeredStages

func registeredStages() []Stage {
	stages := []Stage{
		{
			ID: "cold_deploy", Order: 1, Title: "Cold deploy", Status: StatusActive, Headline: true,
			Proves:     "The estate is real and buildable: the stock binary applies the unmodified configuration against the emulator, with no live block and no choudoufu involved. This is also the source of genuinely unmarked infrastructure for the next stage. A configuration that stock itself cannot plan in one pass may declare a pre-apply (`pre_apply` in the manifest, #1173): the named addresses are applied with `-target` first, identically on every side, and the verdict line says how many and where they are declared while the run reports the list itself for the runner to check address by address.",
			Oracle:     "This stage is the stock run. Its state file and its cloud are the baseline every later stage is compared to. A failure here is stock failing, not choudoufu, and is recorded as such. A declared pre-apply is performed by the stock oracle too, from the same list - a crossing where one side got a targeted first apply and the other did not would not be comparing like with like.",
			Break:      "Not applicable; this stage has nothing of choudoufu's to break.",
			Substrates: map[string]string{SubstrateKind: "Stock applies the unmodified configuration against the kind cluster the script created for this run; the cluster's objects, read with kubectl, are the baseline."},
		},
		{
			ID: "migrate", Order: 2, Title: "Migrate", Status: StatusActive, Headline: true,
			Proves:     "`choudoufu live-import -approve` against the stock state file binds every instance: each state entry becomes a marker on the resource, a record, or an identity derived from the declaration, and the summary line reports zero skipped.",
			Oracle:     "The stock state file's instance list. Every address in it must be accounted for by name.",
			Break:      "Remove one instance from the expected count; the assertion on the summary line must fail.",
			Substrates: map[string]string{SubstrateKind: "The stock state file names each object by namespace and name, and a bound object carries the tofu-estate label the way a bound AWS resource carries its two tags; zero skipped means every entry was stamped or recorded."},
		},
		{
			ID: "test_plan", Order: 3, Title: "Replan from nothing", Status: StatusActive, Headline: true,
			Proves:     "With the state file deleted, `choudoufu live-plan` is empty, and a representative set of rendered identities equals what the AWS CLI reports for the same objects. An empty plan alone is not enough: a wrong identity can converge.",
			Oracle:     "Stock `plan` on the migrated state is also empty. Identity strings are compared by value against the CLI, which is the same answer stock's state would hold.",
			Break:      "Corrupt one expected identity string; stage 3 must fail on that string and nothing else.",
			Substrates: map[string]string{SubstrateKind: "Identities are NAMESPACE/NAME, compared by value with what kubectl reports."},
		},
		{
			ID: "test_apply", Order: 4, Title: "No-op apply", Status: StatusActive, Headline: true,
			Proves:     "Applying the empty plan changes nothing: the estate's tagged-object count before and after is identical.",
			Oracle:     "Stock `apply` of an empty plan is a no-op by definition; the object count is the comparison.",
			Break:      "Expect a different count; the assertion must fail.",
			Substrates: map[string]string{SubstrateKind: "The count is `kubectl get <kind> -A -l tofu-estate=<estate>` summed over the estate's kinds."},
		},
		{
			ID: "drift_reconverge", Order: 5, Title: "Drift and reconverge", Status: StatusActive, Headline: true,
			Proves:     "One live object is mutated out of band through the AWS CLI; the next plan proposes fixing exactly that object and nothing else, and apply reconverges it.",
			Oracle:     "Stock `plan` after the same mutation, with marker tags normalised out of both plans, proposes the same change.",
			Break:      "Mutate a second object as well; the single-object assertion must fail.",
			Substrates: map[string]string{SubstrateKind: "The mutation is a kubectl label or patch, never through the tool."},
		},
		{
			ID: "day2_rename", Order: 6, Title: "Rename", Status: StatusActive, Headline: true,
			Proves:     "Renaming a resource through a `moved` block and through `choudoufu live-mv` both produce zero churn: no destroy, no create, the marker rewritten in place.",
			Oracle:     "Stock with the same `moved` block plans zero churn. The two plans, normalised, are identical.",
			Break:      "Rename without the `moved` block; the plan must show a destroy and a create.",
			Substrates: map[string]string{SubstrateKind: "The moved-block half only: live-mv also has a Kubernetes leg since #1639, not exercised by this stage. A bare rename without a moved block plans the same one in-place change to the address annotation, since the block name is not part of the object's identity, so the Break control is a rename of the object's own metadata.name instead, which is a genuine identity change and must plan a destroy and a create."},
		},
		{
			ID: "day2_remove", Order: 7, Title: "Remove a block", Status: StatusActive, Headline: true,
			Proves:     "Deleting a resource block destroys the object under the default policy, in an order the cloud accepts, including blocks for untaggable children whose parents stay.",
			Oracle:     "Stock with the same block removed plans the same destroys in a working order.",
			Break:      "Keep the block; no destroy may be proposed.",
			Substrates: map[string]string{SubstrateKind: "kubectl confirms the object is gone. When the object's address annotation names an instance the configuration no longer declares, of a type that manages its kind, the sweep destroys it at that address, as stock destroys the state orphan (#1996). With no annotation, one naming an instance still declared, or one another orphan also carries, it plans the removal at `<type>.orphan_<namespace>_<name>` (`kubernetes_manifest.orphan_<kind>_<namespace>_<name>` for a manifest kind), under the versioned type once no block declares the kind; a controller's copies, which the sweep excludes, are never proposed."},
		},
		{
			ID: "day2_count", Order: 8, Title: "Change count", Status: StatusActive, Headline: true,
			Proves:     "Scaling a `count` block down and back up destroys and creates only the instances stock would, and every surviving instance keeps its identity.",
			Oracle:     "Stock's plan for the same count change, normalised.",
			Break:      "Expect a different instance to be destroyed; the assertion must fail.",
			Substrates: map[string]string{SubstrateKind: "The instance that leaves the count is found by its label and planned at the sweep's orphan address, since the label carries no index; kubectl confirms it is the same object stock destroys and that the survivor is untouched. The instance that comes back is created at its declared address."},
		},
		{
			ID: "day2_replace", Order: 9, Title: "Replace with create_before_destroy", Status: StatusActive, Headline: true,
			Proves:     "A forced replacement under `create_before_destroy` creates the new object, destroys the old one, and the next plan is empty with no marker collision.",
			Oracle:     "Stock's replace of the same resource leaves the same single object.",
			Break:      "Skip the destroy half; the next plan must report a collision rather than proposing nothing.",
			Substrates: map[string]string{SubstrateKind: "A Kubernetes name is unique within its namespace, so the replacement create_before_destroy exists for here is a rename: a content-hashed name such as `cfg-${sha}` changes, and the Deployment reading the object rolls onto the new one before the old one goes. The old object carries the block's address annotation, the sweep binds it to the block (#1640), and the plan is the replace stock plans (`must be replaced`, create first). At `-parallelism=1` the apply log shows the new object's create complete before the old object's destroy starts, kubectl confirms only the new object remains, and the next plan is empty. A replacement that keeps its name is destroy-then-create on either tool and is not what this stage measures (#1541). The Break control recreates the old object, carrying the block's annotation, after the apply: the next plan must propose destroying it rather than nothing."},
		},
		{
			ID: "day2_crash", Order: 10, Title: "Crash mid-apply", Status: StatusActive, Headline: true, Tier1Gated: true,
			Proves:     "A replace interrupted after the create and before the destroy is recovered by the next plan without a human: the old object is destroyed, the new one is bound.",
			Oracle:     "Stock records the old object as deposed and destroys it on the next apply; the outcome after one more apply must be the same.",
			Break:      "Interrupt and then assert nothing is proposed; the assertion must fail.",
			Substrates: map[string]string{SubstrateKind: "The emulator's window exists here too, and this stage interrupts it (#1768, after #1683). A create_before_destroy rename (day2_replace, #1541) creates the new object, carrying the block's address annotation, before destroying the old one; the engine's own interrupt at -parallelism=1 kills the apply the instant the new object's create commits, leaving both objects annotated with one address and the record holding the old one as the address's deposed object. The oracle is the outcome, not the plan's wording: stock plans a deposed-object destroy, while with the same configuration the rerun here plans the old object's destroy at its orphan address, because the new object is at the declared, listed key. What must agree is the end state after one more apply, the one stock's replace leaves: exactly the new object, the old one gone, the record's deposed entry cleared, and an empty replan. Both paths are run: the same configuration (the orphan destroy), and a name read from another block's attribute (#1539's shape), where only the deposed record settles which claimant is the old object (#1683) and the plan reads stock's deposed-object destroy. Both use kubernetes_config_map, whose record renders an identity; a kubernetes_config_map_v1 record does not, and that shape still ends in the two-claimant collision. The Break line covers both windows. The stage also interrupts an apply that creates several objects: a real SIGTERM lands between one object's create committing and the next object's ever being dispatched, and the next plan must propose exactly the remainder, binding the object already created by its tofu-estate label and its namespace and name rather than creating it a second time or sweeping it as an orphan. The oracle is stock's own plan on the oracle cluster from the same position, reached by applying the first object alone. A cross-estate live-mv re-keys no record (internal/live/mv/mv.go returns before propagateModuleRename for a cross-estate move, because the record it would move lives in the estate being left). On a metadata-block object it is one governed write with no window of its own; on a kubernetes_manifest object it is two requests, the label patch and then the ownership hand-off (#1704), and reference-k8s-platform-app kills a move between them with the e2e build's TOFU_E2E_LIVE_MV_INTERRUPT and requires the plain rerun to finish the hand-off (#1858, #1883). A same-estate rename is no longer write-free (#1639): on a metadata-block object it rewrites the address annotation in one provider write, which has no window of its own, but on a kubernetes_manifest object it is two requests, the merge patch and then the ownership hand-off (#1704), and a kill between them is a window this stage does not interrupt either; its rerun does not recover it today (#1764)."},
		},
		{
			ID: "day2_teardown", Order: 11, Title: "Teardown", Status: StatusActive, Headline: true, Tier1Gated: true,
			Proves:     "`choudoufu apply -destroy` removes every object the estate owns in one apply, in an order the cloud accepts, and leaves nothing marked.",
			Oracle:     "Stock `apply -destroy` on the same estate leaves the same empty account.",
			Break:      "Leave one resource; the assertion that the estate is empty must fail.",
			Substrates: map[string]string{SubstrateKind: "An empty cluster is `kubectl get <kind> -A -l tofu-estate=<estate>` returning nothing for every kind."},
		},
		{
			ID: "plan_approval", Order: 12, Title: "Plan, review, apply", Status: StatusActive, Headline: true,
			Proves:     "`plan -out` followed by `apply <planfile>` applies when the world has not moved and refuses, naming the mismatch, when it has.",
			Oracle:     "Stock's planfile applies in the unchanged case; in the changed case choudoufu is stricter than stock by design, and the refusal is asserted, not compared.",
			Break:      "Apply the planfile after a mutation and expect success; the run must refuse.",
			Substrates: map[string]string{SubstrateKind: "The out-of-band move is a kubectl label."},
		},
		{
			ID: "greenfield", Order: 13, Title: "Greenfield apply", Status: StatusActive, Headline: true,
			Proves:     "Applying the same configuration from an empty account with choudoufu directly, no migration, produces the same objects stock's cold deploy produced, plus markers.",
			Oracle:     "The cloud after stock's cold deploy, compared object by object with marker tags normalised out.",
			Break:      "Drop one resource from the expected inventory; the comparison must fail.",
			Substrates: map[string]string{SubstrateKind: "Compared against the inventory recorded from stock's cold deploy earlier in the same run, object by object, with the label and the server-set fields normalised out; one cluster hosts both, in sequence."},
		},
		{
			ID: "strict", Order: 14, Title: "Strict profile", Status: StatusActive, Headline: false,
			Proves: "With every strict toggle on, the estate is refused for exactly the things the toggles name (secrets stored, markers unrepaired, and so on) with the documented message, and for nothing else. Tested and shown per estate; not part of the headline bars.",
			Oracle: "No stock equivalent. The toggle documentation is the oracle, and each toggle's fixture is the comparison.",
			Break:  "Turn a toggle off; its refusal must disappear and no other may appear.",
		},
		{
			// #1098, ruled 2026-10-03: active and not headline, like
			// strict, and "local state" means BOTH local artifacts - the
			// record store and the #685 state cache - which is the actual
			// fresh-clone case. day2_crash (#805) is the adjacent question,
			// an interruption mid-write; this one is a clean loss of local
			// state afterwards.
			ID: "no_local_state", Order: 15, Title: "Plan with no local state", Status: StatusActive, Headline: false,
			Proves: "After the estate is applied and its plan is empty, deleting BOTH the local record store and the local state file - a fresh clone or a new machine, with only the account left - still yields a plan that finds every declared object by its own marker or a stamped parent: nothing created, destroyed or replaced. The verdict line reports that plan's API call count beside the same estate's plan served from the local state file, because the ratio between them is the claim. Tested and shown per estate; not part of the headline bars.",
			Oracle: "Stock has no plan in this position: with its state file gone it needs one import block per object. The oracle is the estate's own plan served from the local state file, taken just before the deletion, which must be empty, and the declared configuration - every declared address must resolve to the existing object.",
			Break:  "Delete one taggable object's marker before the plan; the object is then not found and the plan proposes creating it, which the stage must fail.",
		},
		{
			// #2145 item 6: planned and not headline (option 1, 2026-10-21),
			// because only reference-gcp runs it. Planned keeps every other
			// estate out of it while reference-gcp's verdict is still
			// recorded. It runs last, after strict, in a scratch estate of
			// its own, so it can never decide a headline verdict (the ninth
			// GCP run's failure of it, at its old place after day2_replace,
			// took four headline stages down with it).
			ID: "day2_endpoints", Order: 16, Title: "Endpoints with an unset optional identity field", Status: StatusPlanned, Headline: false,
			Proves: "A network endpoint whose identity names an optional field the block leaves unset (#2145 item 6: a global or regional internet NEG endpoint with only ip_address or only fqdn) is created, replans empty with and without the local state file, is bound by its record, and is destroyed on removal exactly as stock destroys it. Run by reference-gcp only, last and in a scratch estate of its own (its own roots, record store and network), so it never touches the estate the headline stages measure; not part of the headline bars.",
			Oracle: "Stock's own import of each endpoint on the oracle with the import id choudoufu renders, the unset field an empty segment (project/neg/ip//port), followed by stock's empty plan; and stock's create and removal of the same scratch blocks, compared by count.",
			Break:  "Hand stock the import id with the empty segment collapsed, the rendering before item 6; the import must fail and the stage with it.",
		},
		{
			// Planned and not headline, for day2_endpoints' reasons: only
			// reference-gcp runs it, last and in a scratch estate of its own,
			// so a gap in the store or in the emulator's storage can never
			// decide a headline verdict. Every other GCP stage keeps its
			// records in record_store "local", so before this stage the
			// lane's green runs never exercised the store the GCS contract
			// page documents.
			ID: "record_store_gcs", Order: 17, Title: "Records in a GCS bucket", Status: StatusPlanned, Headline: false,
			Proves: "record_store \"gcs\" works against a Cloud Storage endpoint: a migration writes every record to the bucket and nothing local, an apply adds a record, the replan and the plan with the local state file deleted are empty on the bucket's records alone, two applies racing to create one record land exactly one and refuse the other with the store's write conflict (the create-only ifGenerationMatch=0 write), and removing every block destroys what the records claim. Run by reference-gcp only, last and in a scratch estate of its own; not part of the headline bars.",
			Oracle: "Stock's own state for the migration's source (stock creates the scratch shape first), the bucket's objects read with the JSON API behind the tool's back, and an empty plan with no local state; the race has no stock equivalent, and its oracle is the store's documented contract: one conditional create lands and the other answers 412.",
			Break:  "Delete one unlabelled object's record from the bucket before the plan with the local state file deleted; that plan must then not be empty, and the stage must fail.",
		},
	}
	for i := range stages {
		for substrate, notes := range map[string]map[string]string{SubstrateFlociEKS: flociEKSNotes, SubstrateFlociGCP: flociGCPNotes} {
			note, ok := notes[stages[i].ID]
			if !ok {
				continue
			}
			if stages[i].Substrates == nil {
				stages[i].Substrates = map[string]string{}
			}
			stages[i].Substrates[substrate] = note
		}
	}
	for i := range stages {
		note, ok := flociAzNotes[stages[i].ID]
		if !ok {
			continue
		}
		if stages[i].Substrates == nil {
			stages[i].Substrates = map[string]string{}
		}
		stages[i].Substrates[SubstrateFlociAz] = note
	}
	return stages
}

// flociAzNotes is how each stage reads on SubstrateFlociAz (#1120,
// live/ADDING-A-PLATFORM.md requirement 14): an azure-lane estate run
// against lex00/floci-az. Kept beside the registry, as flociEKSNotes is, so
// they read as one account of one substrate; TestEveryStageHasAFlociAzNote
// holds that no stage is left without one.
//
// No stage is n/a here. Every stage's question has an Azure answer; where
// floci-az cannot give it today (no stage assigns the fence's Policy
// definitions, which gauntlet_floci_az_up has floci-az evaluate since #2140:
// live/FLOCI.md, Azure) the note says so and the stage fails by name until
// that changes, rather than reading a neutral n/a that would leave the
// lane's bar clear over a gap. Written before any reference-azure run,
// re-read against the fork at 30000b0, and again at dfa33ca, which serves
// the sweep's query as sent (lex00/floci-az#11); the maintainer's next run
// measures them. day2_replace, day2_crash, strict and no_local_state were
// written for reference-azure after the 2026-10-21 run at 31639780dd
// cleared every other stage, with the lane's records moved to
// record_store "azurerm" (the maintainer's ruling that day); not yet run.
var flociAzNotes = map[string]string{
	"cold_deploy":      "Stock applies the unmodified configuration against floci-az, started from live/floci-az-image with the ARM_* environment aimed at it (gauntlet_floci_az_up in live/e2e/lib/gauntlet.sh); ARM reads of what it created are the baseline. floci-az keeps tags on storage accounts and answers their PATCH since 30000b0 (live/FLOCI.md, Azure); not yet run.",
	"migrate":          "live-import writes tofu-estate and tofu-address as ARM tags: azurerm's tags argument, or azapi's top-level tags (body.tags when the configuration already puts tags there). Zero skipped means every state entry was tagged or recorded. An azurerm type on the identity-schema route takes its subscription from the provider block.",
	"test_plan":        "Identities are ARM resource ids, compared by value with what an ARM GET of the same object returns, case-insensitively, because ARM ids are. The plan's sweep is one Resource Graph query per subscription, which floci-az runs as sent since dfa33ca (union, mv-expand and bag_keys, lex00/floci-az#11); at 30000b0 it answered 400 InvalidQuery, which the plan reported as the \"Azure sweep unavailable\" incomplete-sweep warning. That warning now means a new gap, and the verdict quotes it.",
	"test_apply":       "The count is the estate's taggable resources whose tofu-estate tag names it, read with an ARM GET of each declared id, the tag key and value compared case-insensitively. Resource Graph would answer it in one query, which floci-az serves since dfa33ca; the count stays the per-id GETs, which need nothing of the sweep.",
	"drift_reconverge": "The mutation is an ARM GET and a PUT of the body read back, made out of band with gauntlet_arm_set_tag, never through the tool. Not a PATCH, which floci-az served on Microsoft.Network only from e1def56 (lex00/floci-az#18); real ARM accepts both.",
	"day2_rename":      "A rename rewrites the tofu-address tag; the ARM id does not change, so the moved block plans one in-place tag update and no replace, as stock's plans none.",
	"day2_remove":      "ARM confirms the object is gone with a 404 on its id. A resource group's delete takes its children with it; the order the cloud accepts is the one the configuration's dependency graph gives. A removed block's object of a type that takes tags is found only by its marker through the Resource Graph sweep, which floci-az serves since dfa33ca (lex00/floci-az#11), so the plan is expected to propose its destroy there; an untaggable one is found through its record and needs no sweep. A plan that still warns \"Azure sweep unavailable\" fails the stage with the warning named, and the run goes on.",
	"day2_count":       "Each instance is its own ARM id. The instance that leaves the count is found by its marker through the Resource Graph sweep, as a removed block's is, which floci-az serves since dfa33ca (lex00/floci-az#11), so the scale-down is expected to destroy exactly that instance there; the one that comes back is created at its id.",
	"day2_replace":     "A name is unique within its parent, so a create_before_destroy replacement is one whose name changes, as on kind. The old object's record, in the record store, binds it to the block: for a type that takes tags its tofu-address confirms the record, and an untaggable one (an azapi role assignment) has the record alone. So the plan is stock's replace, create first; at -parallelism=1 each new object's create completes before its old object's deposed destroy starts, as stock's apply of the same rename shows on the oracle container; ARM answers 404 for the old id, the record names the new object, and the next plan is empty. The Break control recreates the old object carrying the block's marker: on the Resource Graph leg an object at an id the configuration no longer computes, which the record does not name, is reported as a displaced marker and never destroyed, so the plan must carry that warning or propose a change, never be silent.",
	"day2_crash":       "Each interrupt is the engine's hook at -parallelism=1. An apply creating two resources is killed the instant the first create commits: a resource that takes tags carries both from its create PUT, and one that takes none (an azapi role assignment) is bound by the record its apply step wrote before the interrupt (#1944), so the next plan binds it at its declared id and proposes exactly the remainder, stock's plan from the same position on the oracle container. Where an estate also interrupts the create_before_destroy rename, as on kind, it is killed the instant the new object's create commits: both objects carry the block's tofu-address and the record holds the old one as deposed; the Resource Graph leg hands that deposed half to the projection (internal/live/discovery's verdictDeposed), so the next plan is stock's own deposed-object destroy, and one apply leaves stock's end state: the new object alone, the record's deposed entry cleared, an empty replan.",
	"day2_teardown":    "An empty estate is no resource carrying its tofu-estate tag in any resource group it owned, read through ARM.",
	"plan_approval":    "As on floci. Azure Policy, evaluated by ARM when the write arrives, is the server's own say over an approved plan. floci-az evaluates deny and denyAction since 30000b0 with FLOCI_AZ_SERVICES_POLICY_EVALUATE set, which gauntlet_floci_az_up sets as the smoke compose service does (#2140); the stage assigns no Policy definition, though (the fence's templates are an operator's to apply), so only the moved-world refusal is measured there.",
	"greenfield":       "Compared against the ARM reads recorded from stock's cold deploy earlier in the same run, resource by resource, with the two marker tags normalised out; one floci-az container hosts both, in sequence.",
	"strict":           "As on floci; the toggles are substrate-neutral. The scratch estate's record store is the lane's own, a blob container.",
	"no_local_state":   "Records live in the record store, record_store \"azurerm\" on floci-az blob storage, so the only local artifact is the local state file, and it is what is deleted; no local record directory exists to delete. Every taggable resource must then be found by its marker, read at its declared ARM id with the Resource Graph sweep (whose query floci-az serves since dfa33ca, lex00/floci-az#11) finding anything the configuration no longer declares, and every untaggable one through its record in the container, with nothing created, destroyed or replaced. The plan call counts are each estate's own reading, named in its verdict: requests floci-az served between two marks in its access log, or the providers' request lines under TF_LOG=DEBUG.",
	"day2_endpoints":   "Not run on this substrate; the stage is reference-gcp's (#2145 item 6).",
	"record_store_gcs": "Not run on this substrate; the stage is reference-gcp's, on floci-gcp's Cloud Storage.",
}

// flociGCPNotes is how each stage reads on SubstrateFlociGCP (#1119): a
// gcp-lane estate on the lex00/floci-gcp emulator, pinned in
// live/floci-gcp-image. Kept beside the registry for flociEKSNotes'
// reason, and held complete the same way (TestEveryStageHasAFlociGCPNote):
// a stage whose oracle is AWS-shaped is marked here rather than skipped.
// No stage is n/a on this substrate. Two emulator capabilities bear on
// several stages and are said once, on cold_deploy: labels coming back as
// written (lex00/floci-gcp#6) and the sweep's Cloud Asset search
// (lex00/floci-gcp#7). Both are served by the pinned image, so a stage
// that fails on either is a finding to file on the fork.
var flociGCPNotes = map[string]string{
	"cold_deploy":      "Stock applies the unmodified configuration against a floci-gcp emulator the script started for this run, with every hashicorp/google endpoint the configuration reaches pointed at it; the emulator's objects, read with its REST API, are the baseline. A second emulator holds the stock oracle. Two emulator capabilities bear on the stages below: labels coming back exactly as written (lex00/floci-gcp#6) and the sweep's Cloud Asset search (lex00/floci-gcp#7). The pinned image serves both; a stage that fails on either says so in its own verdict, and that is a floci-gcp finding to file on the fork.",
	"migrate":          "Each state entry of a type with a labels map is bound by a labels-only plan writing tofu-estate and the encoded tofu-address label (#1121); an entry of a type with no labels argument (network, subnetwork, firewall, service account) is skipped for that reason alone, as an untaggable AWS entry is, with its identity recorded in the record store. Every entry is stamped or skipped for having no labels argument, none fails, every identity is recorded, and the labels are read back with the REST API.",
	"test_plan":        "Identities are the resource names under projects/<project>/, compared with what the emulator's REST API reports for the same objects.",
	"test_apply":       "The count is the labelled types the estate declares (buckets, topics, disks, instances) filtered on tofu-estate=<estate> through the REST API. The declaration-carried skeleton carries no label and is never in it.",
	"drift_reconverge": "The mutation is a REST PATCH against the emulator, never through the tool. A label the configuration declares is the field mutated, since hashicorp/google reads back only the label keys its configuration names.",
	"day2_rename":      "The moved-block half; live-mv's GCP label rewrite (#2124) is not what this stage exercises. The block address is encoded in the tofu-address label, so the moved block plans one in-place change, that label rewritten, where stock plans zero churn. A bare rename without a moved block plans the same rewrite, since the block name is not part of the object's identity, so the Break control renames the object itself, which plans a destroy and a create.",
	"day2_remove":      "The REST API confirms the object is gone. A labelled object leaving the configuration is found by its label and its record; an unlabelled one (a firewall whose network stays) by its record alone, and it is destroyed at the address stock destroys.",
	"day2_count":       "The instance key is part of the encoded tofu-address label, so the instance that leaves the count is found at its own address, the one stock destroys; the REST API confirms the survivor is untouched.",
	"day2_replace":     "A name is unique in its project, so the replacement create_before_destroy is used for is one whose name changes, as on kind. The old and the new object carry the same tofu-address label between the create and the destroy, and the record's deposed entry is what says which one goes. At -parallelism=1 the apply log shows the new object's create complete before the old object's destroy starts, the REST API confirms only the new object remains, and the next plan is empty. The Break control recreates the old object carrying the block's labels: the next plan must not be empty.",
	"day2_crash":       "The stage interrupts an apply that creates two objects with the engine's own SIGTERM at -parallelism=1, between the first object's create committing and the second's being dispatched; the next plan must propose exactly the remainder, binding the object already created by its labels rather than creating it a second time. The oracle is stock's plan on the oracle emulator from the same position, reached by applying the first object alone. The create_before_destroy window (day2_replace) is not interrupted on this substrate yet.",
	"day2_teardown":    "An empty estate is no labelled object carrying tofu-estate=<estate> through the REST API, and the declaration-carried skeleton gone (404). The destroy count is compared with stock's destroy of the same estate on the oracle emulator. An object a destroy leaves in place by stock's own rules (a google_project_service with disable_on_destroy unset stays ENABLED) is compared with what stock's destroy left on the oracle.",
	"plan_approval":    "The out-of-band move is a REST PATCH on a value the configuration declares: a declared label or a firewall's source ranges. hashicorp/google's labels are non-authoritative, so a label the configuration does not name rides along in effective_labels and moves no plan, stock's or the tool's.",
	"greenfield":       "Compared against the inventory recorded from stock's cold deploy earlier in the same run, object by object, with labels and server-set fields normalised out; one emulator hosts both, in sequence.",
	"strict":           "As on floci; the toggles name a google type.",
	"day2_endpoints":   "Run by reference-gcp only, last, in a scratch estate of its own, on scratch global and regional internet NEGs, which a NEG and its endpoints carry no label for, so the record alone claims them. The pinned image (641e6e8) serves global and regional internet NEGs, which lex00/floci-gcp#26 added; on an image without them the stage fails at stock's own create on the oracle emulator, naming #26.",
	"record_store_gcs": "Run by reference-gcp only, last, against emulator A's Cloud Storage through record_store \"gcs\"'s storage_custom_endpoint: the bucket is made with the REST API to the contract's four settings, the records are listed with the JSON API, and the race is two applies of one estate on one bucket. The pinned image (641e6e8) serves every call the store makes, read from its source; no open floci-gcp issue is on the stage's path. lex00/floci-gcp#32 (an object request in a missing bucket answers \"Object not found\" where GCS says the bucket does not exist) is off it, since the stage never deletes its bucket mid-run.",
	"no_local_state":   "The labelled objects are found by their labels. A markerless object is claimed only by its record (option A, #2152), so with the record store gone the plan refuses each one at a held name by name and stops; with the record store put back and the local state file still gone the plan is empty. The request count is hashicorp/google's own, read from TF_LOG=debug's request blocks.",
}

// flociEKSNotes is how each stage reads on SubstrateFlociEKS (#1113): an
// AWS-lane estate whose configuration also manages the cluster its own
// aws_eks_cluster creates, run against floci's EKS real mode. Kept beside
// the registry rather than inside each literal so the fourteen notes read as
// one account of one substrate; TestEveryStageHasAFlociEKSNote holds that no
// stage is left without one. What k3s cannot stand in for is said once, on
// cold_deploy, and is the reason the estate's real-AWS live-cert cycle
// exists.
var flociEKSNotes = map[string]string{
	"cold_deploy":      "Stock applies the unmodified configuration against the emulator, and floci's EKS real mode starts a k3s container for each aws_eks_cluster. The configuration's own provider \"kubernetes\" block reaches that cluster exactly as written, with no delta repointing it, so every later stage measures the block under test. The AWS resources, and the cluster's objects read with kubectl inside the k3s container, are the baseline. k3s stands in for the control plane and nothing behind it: IRSA, EKS Pod Identity, the VPC CNI, EBS CSI volume claims, access-entry authorization and managed add-ons are not emulated, and are measured only by the estate's real-AWS live-cert cycle.",
	"migrate":          "One state file covers both legs: an AWS entry is bound as on floci, a Kubernetes entry as on kind, its tofu-estate label read with kubectl inside the k3s container. The provider block reads the cluster's endpoint and credential from the estate's own resources, so this stage also measures the provider-configuration fixpoint (#1113): a cluster leg reported unreachable while the cluster exists is a failure, never a skip.",
	"test_plan":        "AWS identities compare as on floci, Kubernetes identities as NAMESPACE/NAME against kubectl in the k3s container. The kubernetes provider is configured from the cluster this run reads live, so an empty plan is also evidence that the provider block was answered as written.",
	"test_apply":       "The count sums both legs: the AWS markers as on floci, plus `kubectl get <kind> -A -l tofu-estate=<estate>` inside the k3s container.",
	"drift_reconverge": "The mutation is made on either leg out of band: through the emulator's API on the AWS side, or as a kubectl label or patch inside the k3s container, never through the tool.",
	"day2_rename":      "Read on the leg the renamed block lives on, as that leg's own substrate reads it.",
	"day2_remove":      "The removed block's object is confirmed gone on its own leg: through the emulator's API for AWS, with kubectl in the k3s container for Kubernetes. Objects EKS itself writes (CoreDNS, kube-proxy, add-on Deployments) carry no tofu-estate label and are never proposed; one the configuration declares, such as aws-auth, is the operator's, as it is in stock.",
	"day2_count":       "Read on the leg the counted block lives on, as that leg's own substrate reads it.",
	"day2_replace":     "Read on the leg the replaced block lives on, as that leg's own substrate reads it.",
	"day2_crash":       "Read on the leg the interrupted object lives on, as that leg's own substrate reads it. An apply spanning both legs is interrupted at whichever create commits first.",
	"day2_teardown":    "Both legs end empty: the AWS listing as on floci, and kubectl in the k3s container returning nothing for every kind the estate declared. The cluster leg is destroyed before the cluster it lives on, the order the configuration's own dependency graph gives, so no load balancer or network interface outlives the cluster.",
	"plan_approval":    "As on floci; the saved plan carries both legs, and the apply of it configures the kubernetes provider from the same cluster the plan read.",
	"greenfield":       "Both legs are compared against stock's cold deploy: AWS objects as on floci, cluster objects as on kind. A greenfield plan starts with no cluster, so the kubernetes provider's sweep reads that leg as empty by construction, stock's order, and the apply configures the provider once the cluster exists.",
	"strict":           "As on floci; the toggles apply to both legs alike.",
	"day2_endpoints":   "Not run on this substrate; the stage is reference-gcp's (#2145 item 6).",
	"record_store_gcs": "Not run on this substrate; the stage is reference-gcp's.",
	"no_local_state":   "Both legs lose their local record store and local state file together. The AWS leg's objects are found by their markers as on floci; the cluster leg's by their tofu-estate label, through a kubernetes provider configured from the cluster this plan reads live, so the plan also shows the provider block needs nothing local.",
}

// ActiveStages is every stage whose Status is "active" - headline or not.
// This is what a crossing script actually runs and what the per-estate
// duration/verdict tables display; it says nothing about the two headline
// bars. For that, see HeadlineStages.
func ActiveStages() []Stage {
	var out []Stage
	for _, s := range Stages() {
		if s.Status == StatusActive {
			out = append(out, s)
		}
	}
	return out
}

// HeadlineStages is the subset of ActiveStages that counts toward the two
// headline bars (core/all estates clear) and toward what `next` selects as
// the unit to fix. isClear (artifact.go) and NextUnits (next.go) both key
// off this, not ActiveStages, so that flipping a non-headline stage's
// Status to active starts it running and being reported without moving
// either bar or ever being chosen as "next" work (#482).
func HeadlineStages() []Stage {
	var out []Stage
	for _, s := range ActiveStages() {
		if s.Headline {
			out = append(out, s)
		}
	}
	return out
}

// StageByID returns the stage with the given ID, or false.
func StageByID(id string) (Stage, bool) {
	for _, s := range Stages() {
		if s.ID == id {
			return s, true
		}
	}
	return Stage{}, false
}
