// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package configs

import (
	"fmt"
	"math/big"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Live represents a module's live configuration: a "live" block inside a
// "terraform" block, or the [LiveSidecarFilename] sidecar file, whose whole
// body is the same content the block would carry. Its presence is what puts a
// run into live mode: no backend, no lock, and no AUTHORITATIVE state file.
//
// The fork's original name for this mode described a run by what it does
// not keep, which was never true: a live run writes a local state file, and
// what it gives up is the state file's authority. #1172 (2026-09-17) kept
// that name as internal vocabulary; the maintainer reversed the ruling on
// 2026-09-19 (issue #1374) and the name left the whole tree: identifiers
// are live* (liveRunner, LiveRun, LiveUnowned), log channels are live/...:,
// fixtures are live-e2e and tofu-live-<x>. live/retired_vocabulary_test.go
// keeps it out, and live/no_state_absence_claims_test.go still catches the
// false claim the old name invited.
//
// The ruling (maintainer, 2026-08-30; issue #685; pinned by
// live/stale_state_ruling_test.go): the state file loses its authority,
// not its existence. The local state file is written by default to
// choudoufu-cache.tfstate under the data dir; ownership is never read from
// it, live wins any disagreement, and it changes the cost of a plan, never
// its answer - a guard proves a fresh, a stale and a missing file
// plan byte-identically. No comment, refusal text or test may treat the
// file's absence as the product.
//
// It is deliberately a configuration block and not a command-line flag.
// Whether a team's infrastructure treats a state file as the record of
// ownership is a property of the configuration, checked in and reviewed
// with it; a flag would mean a run that forgot it silently fell back to
// trusting the file as that record, which is exactly the failure this
// mode exists to remove. Removing the file's authority is the point;
// removing the file was the over-rotation #685 unwound.
//
// A "backend" or "cloud" block alongside it is kept and ignored for state,
// with a warning (GitHub issue #2213, superseding the #1170 refusal): a
// live-mode module keeps its cache locally (choudoufu-cache.tfstate) and its
// records in record_store, so no state is read through the block. The block
// is kept as [Module.IgnoredBackend], where an apply publishes an
// outputs-only state document for terraform_remote_state readers, live-import
// reads the old state, and, with no record_store block, the record store is
// derived from it (GitHub issue #2293). See Module.ignoreStateStoreUnderLive.
// Terragrunt and Atmos write one beside the live block on every run, which
// is why it is not refused.
type Live struct {
	// Estate is the name of the estate this configuration owns, as it appears
	// in the tofu-estate marker described by live/MARKERS.md. It is
	// optional: when it is not set, the estate name is derived from the
	// tofu-estate tags the configuration already stamps, then from the
	// backend block's state key, then from the root's path in the repository
	// (GitHub issue #2293); a configuration that stamps several is told to
	// name one here.
	//
	// The value must be a literal string. An estate name assembled from a
	// variable would mean the identity of the thing that owns live resources
	// depends on how a run was invoked, and ownership records that move with
	// the invocation are not ownership records.
	Estate string

	// EstateSet distinguishes an absent estate argument from one set to the
	// empty string, so that the second can be an error rather than silently
	// meaning "derive it".
	EstateSet bool

	// EstateRange is where the "estate" argument was written, the zero value
	// when the block does not set it. It is recorded so that a diagnostic
	// about the estate can point at the argument that named it rather than at
	// the whole block, which is what DeclRange gives.
	EstateRange hcl.Range

	// EstateFromRun records that Estate was named for this run by the
	// command line (-estate on plan and apply) rather than written in the
	// configuration. It is set only on a root whose live block or sidecar
	// declares no estate, so that one directory run as several instances
	// gives each instance its own name. See [Live.NameEstateForRun].
	EstateFromRun bool

	// Reads is issue #732's toggle on the selective read pass: "selective"
	// (the default, also what an absent argument means) lets a run serve
	// vouched, unchanged instances from the state cache where the rulings
	// allow it; "full" makes every plan pay every read regardless of
	// flags, the estate-level opt-out the maintainer ruled must exist.
	// The empty string is "not set". CHOUDOUFU_READS overrides per run.
	Reads string

	// ReadsRange is where the "reads" argument was written, for
	// diagnostics; the zero value when the block does not set it.
	ReadsRange hcl.Range

	// DeclRange is the "live" block's own header, which is what a diagnostic
	// about the block as a whole points at - a backend beside it, or a
	// live-mode refusal that has no more specific argument to name. For a
	// live configuration read from the sidecar file it is the start of that
	// file, so the same diagnostics point at the file instead.
	DeclRange hcl.Range

	// Sidecar records that this live configuration was read from the
	// [LiveSidecarFilename] sidecar file rather than from a live block inside
	// a terraform block. The two sources are equivalent everywhere else; the
	// field exists so that a module carrying both can be told exactly which
	// two places disagree, rather than getting the duplicate-block error
	// meant for two live blocks in .tf files.
	Sidecar bool

	// Policy is the optional nested "policy" block: one verb per ownership
	// quadrant (declared-in-source x carries-the-tag), plus the tag those
	// quadrants read and the delete quadrant's safety rails. Nil when the
	// live block sets no policy block at all, which must mean today's fixed
	// behavior (issue #67's "existing estates change nothing").
	//
	// This struct is the raw decode only - the literal string an author
	// wrote for each attribute, or its zero value with the matching *Set
	// flag false when they left it out. It deliberately knows nothing about
	// which verbs are valid for which quadrant: that is
	// internal/live/policy's ValidVerbs matrix, enforced at lint time by
	// internal/live/lint, the same layering every other semantic rule about
	// this fork's configuration follows (compare Estate above, whose own
	// grammar is checked by internal/live/discovery.ValidEstateName rather
	// than here).
	Policy *LivePolicy

	// RecordStore is the nested "record_store" block: where GitHub issue
	// #73's record-backed logical types (null_resource, terraform_data,
	// time_*, non-sensitive random_*) persist their micro-state, and where
	// issue #364's per-instance record will live.
	//
	// It is NEVER nil for a decoded live configuration. A live block that
	// declares no record_store block gets the implied local one
	// ([impliedRecordStore]): HANDOFF.md's "compatible out of the box" says
	// "a local record store is implied when none is declared, the way stock
	// implies local state", so declaring an estate is the whole setup step
	// and the record rung is available to every estate from its first run.
	// [LiveRecordStore.Implied] tells the two apart for a diagnostic that
	// needs to point at something the author actually wrote.
	//
	// A configuration with no live block at all still has no record store,
	// because a nil *Live has no fields: there is no estate, so there is
	// nothing to imply a store for. That is the case every reader must keep
	// treating as "no record store", and it is the only one left.
	//
	// See [LiveRecordStore].
	RecordStore *LiveRecordStore

	// Composed is set only on the Live a composed root runs under (GitHub
	// issue #2059, [NewComposedLive]): the module calls whose directories
	// carry a live block. It is empty for every decoded live block.
	Composed []ComposedEstate

	// Joint marks a composed root that choudoufu wrote itself to join the
	// per-unit invocations of a Terragrunt or Atmos run (GitHub issue
	// #2213). Its module calls carry the arguments the tool gave each unit
	// (inputs, vars, tfvars), which a hand-written composed root may not.
	Joint bool

	// Strict is the optional nested "strict" block: GitHub issue #365's
	// profile toggles, each one of the principles this fork exists for
	// turned into a setting whose default is today's behavior. Nil when the
	// live block sets no strict block at all, which must mean exactly what
	// a configuration written before the block existed got - the same
	// "absent means absent" contract Policy and RecordStore already follow,
	// and the thing that makes HANDOFF.md's "compatible out of the box"
	// true by construction rather than by review.
	//
	// Like [Live.Policy], this is the raw decode only: the literal string
	// an author wrote, with no opinion on whether it means anything. That
	// judgement needs internal/live/strict's vocabulary and belongs to
	// internal/live/lint.
	Strict *LiveStrict

	// Retry is the optional nested "retry" block: how many attempts a cloud
	// call gets before the run gives up, and which of the SDK's two retry
	// modes it spends them under. Nil when the live block declares no retry
	// block, which must mean exactly what a configuration written before the
	// block existed got - the aws-sdk-go-v2 defaults - for the same
	// "absent means absent" reason Policy, RecordStore and Strict have.
	//
	// Why this is configuration at all, rather than a constant someone picks
	// once: the SDK's default is three attempts, and three is not enough for
	// an estate that writes thousands of records. A real scale-50
	// certification against AWS failed test_apply on nothing but
	// "exceeded maximum number of attempts, 3 ... ThrottlingException"
	// while its plan was empty, and the scale-128 run that followed cleared
	// only because AWS_RETRY_MODE and AWS_MAX_ATTEMPTS were exported by hand
	// from outside the tool - a fix that is invisible in the configuration
	// and absent from the recorded evidence (#1196, #1148).
	//
	// Like [Live.Policy] and [Live.Strict], this is the raw decode only.
	// Which mode spellings mean anything, and what bounds an attempt count
	// has, is internal/live/retry's vocabulary, checked at lint time by
	// internal/live/lint.
	Retry *LiveRetry

	// RecordStoreNote says why a backend block beside this live block did
	// not become its record store (GitHub issue #2293): the backend has no
	// record store counterpart, or it sets what the store needs only through
	// -backend-config. Empty when there was no backend block or it was used.
	RecordStoreNote string
}

// LiveRetry is the "retry" block nested inside a live block. See
// [Live.Retry].
type LiveRetry struct {
	// MaxAttempts is the literal number an author wrote for the
	// "max_attempts" argument: the total number of tries a cloud call gets,
	// the first one included, which is how aws-sdk-go-v2 counts them.
	//
	// MaxAttemptsSet distinguishes an omitted argument, which resolves to
	// the SDK's own default and therefore to today's behavior, from one
	// written out. Whether the number is in range is internal/live/retry's
	// judgement, not this package's.
	MaxAttempts      int
	MaxAttemptsSet   bool
	MaxAttemptsRange hcl.Range

	// Mode is the literal string an author wrote for the "mode" argument -
	// "standard", "adaptive", or whatever they typed, valid or not.
	// Validity is internal/live/retry's vocabulary, checked at lint time,
	// for the same reason [LiveStrict]'s spellings are checked there.
	Mode      string
	ModeSet   bool
	ModeRange hcl.Range

	// DeclRange is the "retry" block's own header, which is what a
	// diagnostic about the block as a whole points at.
	DeclRange hcl.Range
}

// LiveStrict is the "strict" block nested inside a live block. See
// [Live.Strict].
type LiveStrict struct {
	// MarkerRepair is the literal string an author wrote for the
	// "marker_repair" argument - "repair", "never", or whatever they typed,
	// valid or not. Validity is internal/live/strict's vocabulary, checked
	// at lint time by internal/live/lint.checkLiveStrict, for the same
	// reason [LivePolicy]'s quadrant verbs are checked there: this package
	// does not depend on that one.
	//
	// MarkerRepairSet distinguishes an omitted argument, which resolves to
	// internal/live/strict.DefaultMarkerRepair and therefore to today's
	// behavior, from one written out.
	MarkerRepair      string
	MarkerRepairSet   bool
	MarkerRepairRange hcl.Range

	// Secrets is the literal string an author wrote for the "secrets"
	// argument - "store", "refuse", or whatever they typed, valid or not.
	// Read the same way [LiveStrict.MarkerRepair] is, by the same decoder,
	// and judged the same place: internal/live/strict says what the
	// spellings mean and internal/live/lint refuses the ones that mean
	// nothing.
	//
	// SecretsSet distinguishes an omitted argument, which resolves to
	// internal/live/strict.DefaultSecrets, from one written out. The two
	// must behave identically for the default spelling - GitHub issue #101's
	// standing lesson - and the flag exists so that a reader can tell the
	// difference for a diagnostic's Subject range without changing the
	// verdict.
	Secrets      string
	SecretsSet   bool
	SecretsRange hcl.Range

	// NoSourceCreate is the literal string an author wrote for the
	// "no_source_create" argument - "refuse", "create", or whatever they
	// typed, valid or not. GitHub issue #365's ruling-4 toggle
	// (the foundation-order ruling (#388)): a no-source instance (no
	// record, no marker, and an identity nothing - neither the static
	// evaluator nor #388's plan-node seam - can derive) refuses by default;
	// this selects stock's own behavior of planning a create instead. Read
	// the same way [LiveStrict.Secrets] is, by the same decoder;
	// internal/live/strict says what the spellings mean.
	//
	// NoSourceCreateSet distinguishes an omitted argument, which resolves
	// to internal/live/strict.DefaultNoSourceCreate, from one written out,
	// the same reason [LiveStrict.SecretsSet] exists.
	NoSourceCreate      string
	NoSourceCreateSet   bool
	NoSourceCreateRange hcl.Range

	// ProviderChange is the literal string an author wrote for the
	// "provider_change" argument - "refuse", "recreate", or whatever they
	// typed, valid or not. GitHub issue #906's toggle (maintainer ruling,
	// 2026-09-06): a resource block that has moved to a different provider
	// configuration, while a live object in the one it left still carries
	// this estate's marker for its address, refuses by default; this
	// selects stock OpenTofu's own behavior of planning the create under
	// the new configuration and leaving the old one's object where it is.
	// Read the same way [LiveStrict.NoSourceCreate] is, by the same
	// decoder; internal/live/strict says what the spellings mean.
	//
	// ProviderChangeSet distinguishes an omitted argument, which resolves
	// to internal/live/strict.DefaultProviderChange, from one written out,
	// the same reason [LiveStrict.SecretsSet] exists.
	ProviderChange      string
	ProviderChangeSet   bool
	ProviderChangeRange hcl.Range

	// SSM is the optional nested "ssm" block: where the secret values go
	// under `strict { secrets = "ssm" }`, GitHub issue #1515's ruling 2.
	// Nil when the strict block declares no such block, which for any
	// other secrets setting is the only correct shape - a block naming a
	// KMS key for an estate that keeps its secrets in its records
	// configures nothing, and internal/live/lint refuses it rather than
	// leaving an operator to believe their key is in the write path.
	//
	// A nested block rather than three more `strict` arguments because the
	// three belong together and to one setting: they mean nothing under
	// "store" or "refuse", and a flat kms_key_id beside marker_repair
	// would read as an estate-wide key rather than as this setting's.
	//
	// Like every other field here this is the raw decode, with no opinion
	// on whether the key ARN is well formed, whether the path is a legal
	// parameter hierarchy, or whether the record store this pairs with is
	// the S3 one. Those judgements need internal/live/strict's vocabulary
	// and the rest of the live block, and belong to internal/live/lint.
	SSM *LiveStrictSSM

	// MarkersRecord is the optional nested `markers "record"` block: which
	// resources hold their identity in the estate's record store instead of
	// in an ownership marker tag, HANDOFF.md's "per-type or per-address
	// markers = record, for tag budgets and tag policies, trading IAM
	// governability for a record-held identity". Nil when the strict block
	// declares no such block, which must mean today's behavior - every
	// taggable resource is marked.
	//
	// It is a LABELED block rather than an attribute because HANDOFF's
	// phrasing is shorthand for what is really a selection with two lists,
	// and because the label leaves room for the inverse selection
	// (`markers "tag"`) without a grammar change.
	//
	// Like every other field here this is the raw decode: two literal lists
	// of strings, with no opinion on whether the type names exist or the
	// addresses parse. That judgement needs internal/addrs' target grammar
	// and the provider's schemas, and belongs to internal/live/lint - the
	// same layering [Live.Estate] already has, whose grammar is checked by
	// internal/live/discovery.ValidEstateName rather than here.
	MarkersRecord *LiveStrictMarkers

	// DeclRange is the "strict" block's own header.
	DeclRange hcl.Range
}

// LiveStrictSSM is the "ssm" block nested inside a strict block: the
// customer managed KMS key and the parameter path that
// `strict { secrets = "ssm" }` writes its SecureString parameters under.
// See [LiveStrict.SSM] and GitHub issue #1515.
type LiveStrictSSM struct {
	// KMSKeyID is the customer managed KMS key the parameters are
	// encrypted under: a key ID, an ARN or an alias, whichever spelling
	// SSM's KeyId argument takes. Required by internal/live/lint, and
	// required rather than defaulted because the default SSM key,
	// alias/aws/ssm, is readable by every principal in the account that
	// holds ssm:GetParameter - which would leave the values no better
	// protected than the bucket they came out of, while looking like they
	// were. #1515 settles that the default key is refused at first
	// contact too, so the refusal is in two places on purpose.
	KMSKeyID      string
	KMSKeyIDSet   bool
	KMSKeyIDRange hcl.Range

	// Path is the parameter hierarchy the estate's secrets live under, as
	// an absolute SSM path. Optional; empty means the caller's own default,
	// derived from the estate name the way the S3 store derives its key
	// prefix from it.
	Path      string
	PathSet   bool
	PathRange hcl.Range

	// Region overrides the AWS region the SSM client talks to. Optional;
	// empty means the region the record store itself uses, and failing
	// that the ordinary AWS SDK default-config chain - the same deferral
	// [LiveRecordStore.Region] makes.
	//
	// It is a separate argument rather than always following the bucket
	// because a bucket is global and a parameter is regional: an estate
	// whose bucket is in one region may well want its parameters beside
	// the resources they belong to, and the 10,000-parameter ceiling is
	// per region, so the choice has a capacity consequence an operator may
	// need to make deliberately.
	Region      string
	RegionSet   bool
	RegionRange hcl.Range

	// AllowInsecure waives assertions of the first-contact SSM contract by
	// name, the way a record_store's allow_insecure waives the bucket's
	// (GitHub issue #2393, unit S2). Valid names are
	// [StrictSSMInsecureSettings]; a name outside it is a decode error. An
	// AWS managed key is refused whatever this names.
	AllowInsecure      []string
	AllowInsecureSet   bool
	AllowInsecureRange hcl.Range

	// DeclRange is the "ssm" block's own header, which is what a
	// diagnostic about the block as a whole points at.
	DeclRange hcl.Range
}

// LiveStrictMarkers is a `markers "<kind>"` block nested inside a strict
// block. See [LiveStrict.MarkersRecord].
type LiveStrictMarkers struct {
	// Kind is the block's label. "record" is the only one this fork knows
	// today; decodeStrictBlock refuses anything else, so nothing else
	// reaches this field.
	Kind      string
	KindRange hcl.Range

	// Types names resource types whose every instance this selection
	// covers, in the same literal-list-of-strings shape
	// [LivePolicyScope.Types] uses and read by the same decode helper.
	Types      []string
	TypesSet   bool
	TypesRange hcl.Range

	// Addresses names individual resources this selection covers, in the
	// `-target` grammar (internal/addrs' ParseTargetStr): module-qualified
	// or not, whole-resource, with no wildcards. Parsed by
	// internal/live/lint rather than here.
	Addresses      []string
	AddressesSet   bool
	AddressesRange hcl.Range

	// DeclRange is the "markers" block's own header.
	DeclRange hcl.Range
}

// LiveRecordStore is the "record_store" block nested inside a live block. Its
// label picks the backend ("local", "s3", "kubernetes", "azurerm" or "gcs"), the same
// labeled-block-names-the-implementation shape a stock "backend" block uses,
// per issue #73's "phrased in familiar backend-like terms" ruling. See
// [Live.RecordStore].
type LiveRecordStore struct {
	// Type is the block's label: "local", "s3", "kubernetes", "azurerm" or
	// "gcs". Validated against exactly those five spellings in decodeRecordStoreBlock;
	// nothing else reaches this field. "ssm" is refused there by name
	// (GitHub issue #1346).
	Type      string
	TypeRange hcl.Range

	// Path is the "local" backend's directory, relative to the module
	// directory. Optional; empty means the caller's own default (a
	// ".tofu-records" directory beside the module, mirroring plain local
	// state's default filename). Literal string, relative, and confined to
	// the module directory: see validateRecordStorePath.
	Path      string
	PathSet   bool
	PathRange hcl.Range

	// Bucket is the "s3" or "gcs" backend's bucket name. Required for both;
	// unused by the local one.
	Bucket      string
	BucketSet   bool
	BucketRange hcl.Range

	// KeyPrefix overrides the "s3" backend's default key
	// namespace, which the caller derives from the estate name. Optional.
	// When set, it must stay disjoint from the receipts namespace
	// (live/RECEIPTS.md's "/tofu-receipts/<estate>/<effect>"): a key_prefix
	// whose first "/"-delimited segment is literally "tofu-receipts" is a
	// decode error, so a record can never be written where a receipt's own
	// namespace lives. See validateRecordStoreKeyPrefix.
	KeyPrefix      string
	KeyPrefixSet   bool
	KeyPrefixRange hcl.Range

	// Region overrides the "s3" backend's AWS region. Optional;
	// empty defers to the ordinary AWS SDK default-config chain (environment,
	// shared config, IMDS), the same as every other AWS client this fork
	// builds when a caller names no region.
	Region      string
	RegionSet   bool
	RegionRange hcl.Range

	// BucketOwner is the AWS account that must own the bucket: twelve
	// digits, or empty for "do not check". When set, every S3 request the
	// record store makes carries ExpectedBucketOwner, and S3 itself refuses
	// the request if the bucket belongs to any other account.
	//
	// A bucket name is global and a name that is free can be taken by
	// anyone. Without this, a bucket of the right NAME in someone else's
	// account is a bucket this estate will happily write its records to,
	// and the records hold secret material (GitHub issue #1381). The
	// account is not a secret and pinning it costs nothing, so an estate
	// whose bucket name is published anywhere should set it.
	//
	// It is the other half of the policy's aws:ResourceAccount condition
	// (examples/record-store-bucket/iam/render-policy.sh --account). Either
	// half alone leaves a gap: the policy protects a role that carries it,
	// this protects a run whose credentials come from somewhere else.
	BucketOwner      string
	BucketOwnerSet   bool
	BucketOwnerRange hcl.Range

	// AllowInsecure is the waiver for the store's contract (GitHub issue
	// #1340): the names, out of RecordStoreInsecureSettingsFor(Type), of the
	// assertions this estate proceeds without. It is for a store an operator
	// has reason to run differently, and for an identity that cannot read
	// what the assertion is about to check it - the same refusal from the
	// caller's side, so the same answer.
	//
	// Both remote backends take it, with their own names: "s3" waives the
	// bucket contract's three settings (#1339), "kubernetes" waives the
	// cluster contract's four (#1393). It is one argument and not two
	// because it is one idea, and because a name that belongs to the other
	// backend is refused rather than ignored.
	//
	// A list and not a boolean, on purpose. A single flag set once in CI and
	// never revisited is a gate that protects nothing, which this
	// repository learned the expensive way (#1102). A list waives only what
	// it names, so waiving one assertion leaves the other two asserting,
	// and the configuration itself records which risk was accepted. The
	// other half of keeping it honest is not here: every run that proceeds
	// under a waiver says so, every time - see internal/command.
	AllowInsecure      []string
	AllowInsecureSet   bool
	AllowInsecureRange hcl.Range

	// Namespace is the "kubernetes" backend's Kubernetes namespace: where
	// this estate's record Secrets live. Optional; empty means the default
	// [internal/live/projection.KubernetesRecordNamespace] derives from the
	// estate name.
	//
	// It is the read isolation boundary and not a tidiness choice. RBAC
	// cannot condition on a label and admission never sees a get or a list
	// (live/kubernetes/estate-boundary.yaml says so about itself), so
	// anything that may read Secrets in this namespace reads every record in
	// it. The store does not create it: who may create a namespace is a
	// cluster-admin decision, and a store that made one on the way past
	// would decide it. An absent namespace is refused by name, with the
	// kubectl line that creates it.
	Namespace      string
	NamespaceSet   bool
	NamespaceRange hcl.Range

	// Kubernetes is the "kubernetes" backend's connection block: the same
	// arguments the stock kubernetes backend and the hashicorp/kubernetes
	// provider take, decoded here and turned into a client by
	// internal/live/projection through pkg/kubesweep's own loader,
	// which is the one copy of that precedence this fork keeps.
	Kubernetes LiveRecordStoreKubernetes

	// GCS is the "gcs" backend's connection arguments, named and read the
	// way stock's gcs backend names and reads them.
	GCS LiveRecordStoreGCS

	// ReadsOutputsOf is the "kubernetes" backend's declared cross-estate
	// output reads: one `reads_outputs_of "<estate>"` block per other estate
	// whose recorded root outputs this estate reads through a data
	// "terraform_estate_outputs" block (GitHub issue #1371's reader, on
	// Kubernetes). Empty means this estate reads no other estate's outputs,
	// and a data block that names one is refused by name.
	//
	// It is a declaration on the store because on Kubernetes the store is
	// where the boundary is. Each estate's records live in a namespace of
	// their own by default, and a namespace is the read isolation (see
	// Namespace above), so another estate's outputs are only reachable by
	// opening its namespace, which this run does only for an estate named
	// here. On "s3" the same declaration is the bucket policy's
	// (render-policy.sh --reads-outputs-of), and the block is refused there.
	ReadsOutputsOf []LiveRecordStoreOutputRead

	// AzureRM is the "azurerm" backend's connection arguments: the stock
	// azurerm state backend's own (internal/backend/remote-state/azure), so
	// an operator who has written that backend block writes this one. The
	// Azure epic, GitHub issue #1120, ruled on #1122.
	AzureRM LiveRecordStoreAzureRM

	// OutputReadsDeclared is true for a store kind that keeps each estate's
	// records apart, so that another estate's outputs are read only where a
	// ReadsOutputsOf block declares them, and an undeclared read is refused.
	// Set by decodeRecordStoreKubernetes, the one place the kind's own
	// properties are decoded, so a reader asks this rather than naming a
	// backend.
	OutputReadsDeclared bool

	// DeclRange is the "record_store" block's own header, or - for the
	// implied store - the live block's own header, since that is the
	// nearest thing the author wrote.
	DeclRange hcl.Range

	// Implied is true for the store [impliedRecordStore] fills in when the
	// live block declares no record_store block of its own.
	//
	// Nothing about where a record GOES may branch on this. An implied
	// local store and one written out as `record_store "local" {}` are the
	// same store, holding the same records under the same keys in the same
	// directory, and internal/live/lint's implied_record_store_test.go
	// asserts that by value. That is the whole point of implying it: a
	// reader deciding differently would make the default a third behavior
	// rather than the default one.
	//
	// What it is for is the question "did the author ASK for a store", which
	// is a different question and has exactly two readers today:
	//
	//   - internal/live/lint's strict-markers check, which refuses
	//     `markers "record"` without a declared store. That block is an
	//     author giving UP an available marker for a record, and naming
	//     where the record goes stays part of turning it on.
	//   - internal/command's liveApplyGuidedDiscovery, which leaves
	//     guided discovery - an opt-in cost optimization that was reached
	//     by declaring a store - opt-in.
	//
	// It is also what a diagnostic reads to say "your live block has the
	// implied local record store" rather than pointing at a block the author
	// never wrote, and what a test reads to assert which of the two it got.
	Implied bool
	// Derived is true for the store taken from the module's backend block
	// when the live block declares no record_store (GitHub issue #2293, see
	// [deriveRecordStore]). DeclRange is then the backend block's header.
	// Implied stays false: the author wrote the bucket down, in the backend
	// block, so the readers [Implied] lists treat it as a declared store.
	Derived bool

	// SecretsInSSM and SecretsSSM are the live block's strict block, as far
	// as the record store needs it: whether it sets secrets = "ssm", and its
	// nested ssm block. GitHub issue #1515. They are copied here by
	// [linkStrictSecrets], never decoded from the record_store block,
	// because every opener of the record store is handed this struct and
	// not the strict block, and a store opened without the setting would
	// write every secret into the bucket in clear while the configuration
	// said otherwise. SecretsSSM may be nil while SecretsInSSM is true;
	// internal/live/lint refuses that, and the store refuses to open.
	SecretsInSSM bool
	SecretsSSM   *LiveStrictSSM
}

// linkStrictSecrets copies what the record store needs from l's strict
// block onto its record store. It runs after decoding and again after a
// store is derived from the backend block, since either may set
// l.RecordStore. The literal is the setting's spelling, which
// internal/live/strict owns; this compares, it does not judge.
func linkStrictSecrets(l *Live) {
	if l == nil || l.RecordStore == nil || l.Strict == nil {
		return
	}
	l.RecordStore.SecretsInSSM = l.Strict.SecretsSet && l.Strict.Secrets == "ssm"
	l.RecordStore.SecretsSSM = nil
	if l.RecordStore.SecretsInSSM {
		l.RecordStore.SecretsSSM = l.Strict.SSM
	}
}

// LiveRecordStoreKubernetes is the "kubernetes" record store's connection
// arguments. Every name here is the stock kubernetes backend's own
// (internal/backend/remote-state/kubernetes) and the hashicorp/kubernetes
// provider's, so an operator who has written either writes this one.
//
// Nothing here is interpreted by this package. internal/live/projection maps
// it onto [pkg/kubesweep.Attrs] and that package's RestConfig
// applies the precedence - in_cluster_config first, then a kubeconfig named
// by config_path, config_paths or the KUBE_* and KUBECONFIG environment
// variables, then host, token and the TLS arguments over the top. That loader
// already existed for the sweep, so this store adds no second copy of it.
type LiveRecordStoreKubernetes struct {
	Host                  string
	Token                 string
	Insecure              bool
	InCluster             bool
	ConfigPath            string
	ConfigPaths           []string
	ConfigContext         string
	ConfigContextAuthInfo string
	ConfigContextCluster  string
	ClientCertificate     string
	ClientKey             string
	ClusterCACertificate  string

	// Exec is the block's nested "exec" block: a credential plugin speaking
	// the client.authentication.k8s.io ExecCredential protocol, which is how
	// every EKS root authenticates (#1114). Nil when none is declared.
	Exec *LiveRecordStoreExec

	// ControlPlane is the block's nested `control_plane "<provider>"` block:
	// which managed control plane (EKS, GKE, AKS) the cluster runs on and
	// how that provider names it (GitHub issue #1524). The cluster contract
	// reads encryption at rest from the provider's own API through it,
	// because on a managed control plane the API server is not a Pod the
	// cluster can see. Nil when none is declared.
	ControlPlane *LiveRecordStoreControlPlane
}

// LiveRecordStoreAzureRM is the "azurerm" record store's connection
// arguments. Every name is the stock azurerm backend's, and nothing here is
// interpreted by this package: internal/live/projection resolves the ARM_*
// environment defaults stock's schema declares and hands the result to
// stock's own auth package, so the authentication precedence is stock's.
//
// Three of stock's arguments are not taken. "key" names one state blob and
// a record store writes many under its own key namespace; "snapshot" and
// "timeout_seconds" tune a single-blob state write. "endpoint" and
// "msi_endpoint" are deprecated no-ops in stock. "customer_provided_key"
// and "encryption_scope" are not taken this round: a key every read must
// carry is a second secret the store would have to hold, and that is a
// ruling, not a default.
type LiveRecordStoreAzureRM struct {
	StorageAccountName string
	ContainerName      string
	ResourceGroupName  string
	SubscriptionID     string
	TenantID           string
	Environment        string
	MetadataHost       string

	AccessKey string
	SASToken  string

	ClientID                  string
	ClientIDFilePath          string
	ClientSecret              string
	ClientSecretFilePath      string
	ClientCertificate         string
	ClientCertificatePassword string
	ClientCertificatePath     string

	OIDCToken              string
	OIDCTokenFilePath      string
	OIDCRequestURL         string
	OIDCRequestToken       string
	ADOServiceConnectionID string

	// The booleans are pointers so an unset one falls back to stock's ARM_*
	// environment default rather than to false: use_cli in particular is
	// true by default in stock.
	UseAzureADAuth         *bool
	UseCLI                 *bool
	UseMSI                 *bool
	UseOIDC                *bool
	UseAKSWorkloadIdentity *bool
}

// recordStoreAzureRMStrings maps each string argument of the "azurerm"
// backend to its field. Every one belongs to that backend alone and is a
// decode error on any other, the way "bucket" is on a local store.
func recordStoreAzureRMStrings(a *LiveRecordStoreAzureRM) []struct {
	name string
	val  *string
} {
	return []struct {
		name string
		val  *string
	}{
		{"storage_account_name", &a.StorageAccountName},
		{"container_name", &a.ContainerName},
		{"resource_group_name", &a.ResourceGroupName},
		{"subscription_id", &a.SubscriptionID},
		{"tenant_id", &a.TenantID},
		{"environment", &a.Environment},
		{"metadata_host", &a.MetadataHost},
		{"access_key", &a.AccessKey},
		{"sas_token", &a.SASToken},
		{"client_id", &a.ClientID},
		{"client_id_file_path", &a.ClientIDFilePath},
		{"client_secret", &a.ClientSecret},
		{"client_secret_file_path", &a.ClientSecretFilePath},
		{"client_certificate", &a.ClientCertificate},
		{"client_certificate_password", &a.ClientCertificatePassword},
		{"client_certificate_path", &a.ClientCertificatePath},
		{"oidc_token", &a.OIDCToken},
		{"oidc_token_file_path", &a.OIDCTokenFilePath},
		{"oidc_request_url", &a.OIDCRequestURL},
		{"oidc_request_token", &a.OIDCRequestToken},
		{"ado_service_connection_id", &a.ADOServiceConnectionID},
	}
}

func recordStoreAzureRMBools(a *LiveRecordStoreAzureRM) []struct {
	name string
	val  **bool
} {
	return []struct {
		name string
		val  **bool
	}{
		{"use_azuread_auth", &a.UseAzureADAuth},
		{"use_cli", &a.UseCLI},
		{"use_msi", &a.UseMSI},
		{"use_oidc", &a.UseOIDC},
		{"use_aks_workload_identity", &a.UseAKSWorkloadIdentity},
	}
}

// RecordStoreAzureRMSettings is every argument that belongs to the "azurerm"
// backend alone.
var RecordStoreAzureRMSettings = func() []string {
	var names []string
	for _, f := range recordStoreAzureRMStrings(&LiveRecordStoreAzureRM{}) {
		names = append(names, f.name)
	}
	for _, f := range recordStoreAzureRMBools(&LiveRecordStoreAzureRM{}) {
		names = append(names, f.name)
	}
	return names
}()

// LiveRecordStoreGCS is the "gcs" record store's connection and encryption
// arguments. Every name here is the stock gcs backend's own
// (internal/backend/remote-state/gcs), and internal/live/projection builds
// the client from them in stock's order: an access token, then credentials,
// then the GOOGLE_* environment variables, then Application Default
// Credentials, with impersonation over whichever applies. Stock's package is
// not changed for this and cannot be imported from projection (it reaches
// internal/backend/local, which imports projection), so projection keeps its
// own copy of that order and a test there holds it to stock's schema.
//
// Empty means unset, and an unset argument takes the environment variable
// stock's schema reads for it.
type LiveRecordStoreGCS struct {
	Credentials                        string
	AccessToken                        string
	ImpersonateServiceAccount          string
	ImpersonateServiceAccountDelegates []string
	EncryptionKey                      string
	KMSEncryptionKey                   string
	StorageCustomEndpoint              string
	UniverseDomain                     string
}

// LiveRecordStoreOutputRead is one `reads_outputs_of "<estate>"` block
// nested in a record_store "kubernetes" block:
//
//	reads_outputs_of "network" {}                                    # tofu-records-network
//	reads_outputs_of "network" { namespace = "platform-records" }    # a shared or renamed namespace
//
// The label is the other estate's name, as the data
// "terraform_estate_outputs" block's estate argument spells it. Namespace is
// where that estate keeps its records; empty means the default
// [internal/live/projection.KubernetesRecordNamespace] derives from the
// other estate's name, which is where that estate's own record_store block
// puts them unless it says otherwise.
//
// The read it declares is read-only: the store opened on the other
// namespace answers Get and nothing else, and the grant it needs is get on
// the other estate's output Secrets, which a refusal names.
type LiveRecordStoreOutputRead struct {
	Estate       string
	Namespace    string
	NamespaceSet bool

	DeclRange hcl.Range
}

// LiveRecordStoreControlPlane is the `control_plane` block nested in a
// record_store "kubernetes" block. Its label is the provider, one of
// [RecordStoreControlPlaneProviders]; which arguments it takes depends on
// the label, and an argument another provider owns is refused rather than
// ignored:
//
//	control_plane "eks" { name = "prod", region = "us-east-1" }
//	control_plane "gke" { name = "prod", project = "acme", location = "europe-west1" }
//	control_plane "aks" { name = "prod", resource_group = "rg", subscription_id = "..." }
type LiveRecordStoreControlPlane struct {
	Provider       string
	Name           string
	Region         string
	Project        string
	Location       string
	ResourceGroup  string
	SubscriptionID string

	DeclRange hcl.Range
}

// LiveRecordStoreExec is the "exec" block nested in a record_store
// "kubernetes" block.
type LiveRecordStoreExec struct {
	APIVersion string
	Command    string
	Args       []string
	Env        map[string]string

	DeclRange hcl.Range
}

// impliedRecordStore is the record store a live block that declares no
// record_store block of its own gets: the "local" backend with no path, which
// [internal/live/projection.NewRecordStore] resolves to a ".tofu-records"
// directory beside the module - the same default an author gets by writing
// `record_store "local" {}` out longhand, and the same shape stock's implied
// local state has (a file beside the module, no configuration required).
//
// HANDOFF.md, "The default, and the principles": "A configuration that works
// on stock OpenTofu works here with a live block added and nothing else. That
// means a local record store is implied when none is declared, the way stock
// implies local state". Before this, a live block with no record_store left
// [Live.RecordStore] nil and every record-backed construct - the
// RECORD_ADMITTED logical types, record-located identities, provisioner taint
// - refused by name, telling the author to declare a block. That refusal was
// the setup step this principle removes.
//
// declRange is the live block's own header (or the sidecar file's start), so
// a diagnostic about the implied store points at the live block that implied
// it. See [LiveRecordStore.Implied].
func impliedRecordStore(declRange hcl.Range) *LiveRecordStore {
	return &LiveRecordStore{
		Type:      "local",
		TypeRange: declRange,
		DeclRange: declRange,
		Implied:   true,
	}
}

// LivePolicy is the "policy" block nested inside a live block. See [Live.Policy].
type LivePolicy struct {
	// DeclaredTagged, DeclaredUntagged, UndeclaredTagged and
	// UndeclaredUntagged are the four quadrant verbs, named for their
	// policy-block attribute: "declared_tagged" and so on. Each is the
	// literal string an author wrote - "converge", "delete", or whatever
	// they typed, valid or not; a typo is caught by
	// internal/live/lint.checkLivePolicy, not here, because deciding
	// validity needs the per-quadrant matrix and this package does not
	// depend on it. The matching *Set field distinguishes an omitted
	// attribute (which resolves to today's fixed behavior for that
	// quadrant) from one written out.
	DeclaredTagged      string
	DeclaredTaggedSet   bool
	DeclaredTaggedRange hcl.Range

	DeclaredUntagged      string
	DeclaredUntaggedSet   bool
	DeclaredUntaggedRange hcl.Range

	UndeclaredTagged      string
	UndeclaredTaggedSet   bool
	UndeclaredTaggedRange hcl.Range

	UndeclaredUntagged      string
	UndeclaredUntaggedSet   bool
	UndeclaredUntaggedRange hcl.Range

	// TagKey and TagValue name the tag every quadrant's "tagged" half is
	// read against. Both are optional; omitted, they default to the estate
	// marker (internal/live/policy.Build fills in markers.TagEstate and
	// this estate's name), which is the reading every quadrant had before
	// this block existed. A configuration sets them to use a preservation
	// tag distinct from the estate marker instead - issue #67's "one
	// semantic question for the maintainer to confirm".
	TagKey      string
	TagKeySet   bool
	TagKeyRange hcl.Range

	TagValue      string
	TagValueSet   bool
	TagValueRange hcl.Range

	// Scope narrows a delete-quadrant verb's reach. Nil when the policy
	// block sets no scope block. internal/live/lint refuses a quadrant
	// explicitly assigned "delete" with no scope block at all - "an
	// unscoped account-wide purge is a lint refusal, not a default" per
	// issue #67 - so a Policy that later carries a delete verb and a nil
	// Scope can only happen if that check was skipped.
	Scope *LivePolicyScope

	// Threshold is the delete quadrant's first-run guard: a policy whose
	// delete quadrant would touch more resources than this refuses to
	// apply. Parsed and validated as a non-negative literal integer here;
	// enforcing it against an actual roster is the behavioral half's job
	// (issue #67, "First-run protection"), not this package's.
	Threshold      int
	ThresholdSet   bool
	ThresholdRange hcl.Range

	// DeclRange is the "policy" block's own header.
	DeclRange hcl.Range
}

// LivePolicyScope is the "scope" block nested inside a policy block. See
// [LivePolicy.Scope].
type LivePolicyScope struct {
	// Services, Types and Regions each narrow what a delete-quadrant verb
	// may reach: provider service namespaces, resource type names, and
	// regions, respectively. Every one is optional and any combination may
	// be set; an empty list is indistinguishable from an absent attribute,
	// because in both cases nothing was named to narrow by, so
	// internal/live/lint requires at least one of the three to be
	// non-empty in a scope block that accompanies a delete quadrant.
	Services []string
	Types    []string
	Regions  []string

	// DeclRange is the "scope" block's own header.
	DeclRange hcl.Range
}

var livePolicyScopeSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "services"},
		{Name: "types"},
		{Name: "regions"},
	},
}

var livePolicySchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "declared_tagged"},
		{Name: "declared_untagged"},
		{Name: "undeclared_tagged"},
		{Name: "undeclared_untagged"},
		{Name: "tag_key"},
		{Name: "tag_value"},
		{Name: "threshold"},
	},
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "scope"},
	},
}

var liveBlockSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "estate"},
		{Name: "reads"},
		// "snapshots" and "snapshot_path" are tombstones: the observational
		// snapshot subsystem they configured was removed by issue #109, and
		// the two names stay in the schema solely so that a configuration
		// still carrying either gets the specific removal error
		// decodeLiveBlock authors (pointing at the argument, naming what
		// replaced it) instead of HCL's generic "Unsupported argument".
		{Name: "snapshots"},
		{Name: "snapshot_path"},
	},
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "policy"},
		{Type: "record_store", LabelNames: []string{"type"}},
		{Type: "strict"},
		{Type: "retry"},
	},
}

var liveRetrySchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "max_attempts"},
		{Name: "mode"},
	},
}

var liveStrictSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "marker_repair"},
		{Name: "secrets"},
		{Name: "no_source_create"},
		{Name: "provider_change"},
	},
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "markers", LabelNames: []string{"kind"}},
		{Type: "ssm"},
	},
}

var liveStrictSSMSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "kms_key_id"},
		{Name: "path"},
		{Name: "region"},
		{Name: "allow_insecure"},
	},
}

var liveStrictMarkersSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "types"},
		{Name: "addresses"},
	},
}

var recordStoreBlockSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "path"},
		{Name: "bucket"},
		{Name: "key_prefix"},
		{Name: "region"},
		{Name: "bucket_owner"},
		{Name: "allow_insecure"},

		// The "kubernetes" backend's connection arguments, spelled the way
		// the stock kubernetes backend and the hashicorp/kubernetes provider
		// spell them, per issue #73's "phrased in familiar backend-like
		// terms" ruling. See [RecordStoreKubernetesSettings].
		{Name: "namespace"},
		{Name: "host"},
		{Name: "token"},
		{Name: "insecure"},
		{Name: "in_cluster_config"},
		{Name: "config_path"},
		{Name: "config_paths"},
		{Name: "config_context"},
		{Name: "config_context_auth_info"},
		{Name: "config_context_cluster"},
		{Name: "client_certificate"},
		{Name: "client_key"},
		{Name: "cluster_ca_certificate"},

		// The "azurerm" backend's connection arguments, spelled as the
		// stock azurerm backend spells them. See [RecordStoreAzureRMSettings].
		{Name: "storage_account_name"},
		{Name: "container_name"},
		{Name: "resource_group_name"},
		{Name: "subscription_id"},
		{Name: "tenant_id"},
		{Name: "environment"},
		{Name: "metadata_host"},
		{Name: "access_key"},
		{Name: "sas_token"},
		{Name: "client_id"},
		{Name: "client_id_file_path"},
		{Name: "client_secret"},
		{Name: "client_secret_file_path"},
		// client_certificate is in the list above already: the kubernetes
		// backend and the azurerm backend both take one, and it means a
		// different thing on each.
		{Name: "client_certificate_password"},
		{Name: "client_certificate_path"},
		{Name: "oidc_token"},
		{Name: "oidc_token_file_path"},
		{Name: "oidc_request_url"},
		{Name: "oidc_request_token"},
		{Name: "ado_service_connection_id"},
		{Name: "use_azuread_auth"},
		{Name: "use_cli"},
		{Name: "use_msi"},
		{Name: "use_oidc"},
		{Name: "use_aks_workload_identity"},

		// The "gcs" backend's arguments, spelled the way stock's gcs backend
		// spells them. See [RecordStoreGCSSettings]. "prefix" is stock's
		// too, and is in the schema only to be refused by name: see
		// decodeRecordStoreGCS.
		{Name: "prefix"},
		{Name: "credentials"},
		{Name: "access_token"},
		{Name: "impersonate_service_account"},
		{Name: "impersonate_service_account_delegates"},
		{Name: "encryption_key"},
		{Name: "kms_encryption_key"},
		{Name: "storage_custom_endpoint"},
		{Name: "universe_domain"},
	},
	Blocks: []hcl.BlockHeaderSchema{
		{Type: "exec"},
		{Type: "control_plane", LabelNames: []string{"provider"}},
		{Type: "reads_outputs_of", LabelNames: []string{"estate"}},
	},
}

var recordStoreOutputReadBlockSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "namespace"},
	},
}

var recordStoreControlPlaneBlockSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "name"},
		{Name: "region"},
		{Name: "project"},
		{Name: "location"},
		{Name: "resource_group"},
		{Name: "subscription_id"},
	},
}

// RecordStoreControlPlaneProviders is every label a record_store
// "kubernetes" block's control_plane block takes, in the order the docs list
// them. pkg/staterecord spells the same three as
// ControlPlaneProviders.
var RecordStoreControlPlaneProviders = []string{"eks", "gke", "aks"}

// recordStoreControlPlaneArgs is, per provider, which control_plane
// arguments it requires and which it accepts besides. Anything else is
// another provider's and is refused by name.
var recordStoreControlPlaneArgs = map[string]struct{ required, optional []string }{
	// region may be left out: the EKS endpoint's own host carries it, and
	// failing that the AWS SDK's ordinary region chain does.
	"eks": {required: []string{"name"}, optional: []string{"region"}},
	"gke": {required: []string{"name", "project", "location"}},
	"aks": {required: []string{"name", "resource_group", "subscription_id"}},
}

var recordStoreExecBlockSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "api_version"},
		{Name: "command"},
		{Name: "args"},
		{Name: "env"},
	},
}

// RecordStoreKubernetesSettings is every argument that belongs to the
// "kubernetes" backend alone: the cluster's namespace and the connection
// block the stock backend and the provider both declare. Naming one on a
// "local" or "s3" store is a decode error, the same way "bucket" on a local
// one is.
var RecordStoreKubernetesSettings = []string{
	"namespace", "host", "token", "insecure", "in_cluster_config",
	"config_path", "config_paths", "config_context",
	"config_context_auth_info", "config_context_cluster",
	"client_certificate", "client_key", "cluster_ca_certificate",
}

// RecordStoreGCSSettings is every argument that belongs to the "gcs" backend
// alone, each the stock gcs backend's argument of the same name. "bucket" is
// not here because "s3" takes it too, and "prefix" is not here because no
// record store takes it: every store says "key_prefix".
var RecordStoreGCSSettings = []string{
	"credentials", "access_token", "impersonate_service_account",
	"impersonate_service_account_delegates", "encryption_key",
	"kms_encryption_key", "storage_custom_endpoint", "universe_domain",
}

// RecordStoreGCSInsecureSettings is every name the "gcs" backend's
// "allow_insecure" argument accepts: the five things the GCS bucket contract
// asserts. Pinned to [pkg/staterecord.GCSSettings] by the same test
// as the other two lists.
var RecordStoreGCSInsecureSettings = []string{"object_versioning", "noncurrent_lifecycle", "public_access_prevention", "uniform_bucket_level_access", "list_isolation"}

// RecordStoreInsecureSettings is every name the "s3" backend's
// "allow_insecure" argument accepts: the three settings the bucket contract
// asserts (GitHub issue #1339). internal/live/projection pins this list to
// [pkg/staterecord.BucketSettings] by test, so a fourth assertion
// cannot be added there without being waivable here, or the other way round.
var RecordStoreInsecureSettings = []string{"versioning", "lifecycle", "public_access_block"}

// RecordStoreClusterInsecureSettings is every name the "kubernetes" backend's
// "allow_insecure" argument accepts: the four properties the cluster contract
// asserts (GitHub issue #1393), and ahead of them the one it asserts about
// this block's own "insecure" argument (#1448). Pinned to
// [pkg/staterecord.ClusterSettings] by the same test, for the same
// reason.
var RecordStoreClusterInsecureSettings = []string{"tls_verification", "namespace_access", "read_isolation", "encryption_at_rest", "estate_boundary"}

// RecordStoreAzureRMInsecureSettings is every name the "azurerm" backend's
// "allow_insecure" argument accepts: the three storage account settings its
// contract asserts (the Azure epic, #1120). Pinned to
// [pkg/staterecord.AzureSettings] by the same test as the others.
var RecordStoreAzureRMInsecureSettings = []string{"blob_versioning", "lifecycle_management", "public_access"}

// RecordStoreInsecureSettingsFor is the names "allow_insecure" accepts on a
// store of this type, and nil for a store with no contract to waive. The
// "local" backend is that store: a directory has no versioning, no namespace
// and no admission policy, so there is nothing a waiver could name.
func RecordStoreInsecureSettingsFor(storeType string) []string {
	switch storeType {
	case "s3":
		return RecordStoreInsecureSettings
	case "kubernetes":
		return RecordStoreClusterInsecureSettings
	case "azurerm":
		return RecordStoreAzureRMInsecureSettings
	case "gcs":
		return RecordStoreGCSInsecureSettings
	}
	return nil
}

func decodeLiveBlock(block *hcl.Block) (*Live, hcl.Diagnostics) {
	return decodeLiveBody(block.Body, block.DefRange)
}

// decodeLiveBody decodes a live configuration from its body, which is either
// a live block's body (declRange being the block header) or the whole body of
// the sidecar file (declRange being the start of that file). Every rule is
// shared: the sidecar is a second place to write the same content, not a
// second dialect, so the estate grammar, the snapshot tombstones and the
// nested blocks all behave identically in both.
func decodeLiveBody(body hcl.Body, declRange hcl.Range) (*Live, hcl.Diagnostics) {
	s := &Live{
		DeclRange: declRange,
	}

	content, diags := body.Content(liveBlockSchema)

	if attr, exists := content.Attributes["estate"]; exists {
		s.EstateRange = attr.Range
		val, valDiags := attr.Expr.Value(nil)
		diags = append(diags, valDiags...)
		switch {
		case valDiags.HasErrors():
			// attr.Expr.Value(nil) fails for anything that is not a constant,
			// which is the rule this argument wants; the diagnostics it
			// produces already name the variable or function involved.
		case val.IsNull() || !val.IsWhollyKnown() || val.Type() != cty.String:
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid estate name",
				Detail:   "The \"estate\" argument names the estate this configuration owns and must be a literal string.",
				Subject:  attr.Expr.Range().Ptr(),
			})
		case val.AsString() == "":
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Empty estate name",
				Detail:   "The \"estate\" argument was set to an empty string. Give the estate a name, or omit the argument entirely to derive the name from the tofu-estate tags this configuration stamps.",
				Subject:  attr.Expr.Range().Ptr(),
			})
		default:
			s.Estate = val.AsString()
			s.EstateSet = true
		}
	}

	if attr, exists := content.Attributes["reads"]; exists {
		s.ReadsRange = attr.Range
		val, valDiags := attr.Expr.Value(nil)
		diags = append(diags, valDiags...)
		switch {
		case valDiags.HasErrors():
			// Constant-expression rule, same as "estate" above.
		case val.IsNull() || !val.IsWhollyKnown() || val.Type() != cty.String:
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid reads setting",
				Detail:   "The \"reads\" argument must be the literal string \"selective\" or \"full\".",
				Subject:  attr.Expr.Range().Ptr(),
			})
		case val.AsString() != "selective" && val.AsString() != "full":
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid reads setting",
				Detail: fmt.Sprintf(
					"The \"reads\" argument was set to %q. It accepts \"selective\" (the default: a run may serve vouched, unchanged instances from the local state file where the rulings allow) or \"full\" (every plan pays every read, regardless of flags).",
					val.AsString()),
				Subject: attr.Expr.Range().Ptr(),
			})
		default:
			s.Reads = val.AsString()
		}
	}

	// The two snapshot arguments are refused with a removal error rather
	// than decoded: issue #109 removed observational snapshots outright.
	// The live system is authoritative and readable at any time, so a
	// stored snapshot was a stale copy of what every run re-derives; the
	// one load-bearing piece (guided discovery's plan-cost hint) moved into
	// the record_store. The error is authored here, at decode time, so an
	// operator upgrading across the removal reads what happened and what to
	// do, not a generic unsupported-argument message.
	for name, was := range map[string]string{
		"snapshots":     "turned on the observational snapshot's git-branch carrier",
		"snapshot_path": "named the observational snapshot's file",
	} {
		attr, exists := content.Attributes[name]
		if !exists {
			continue
		}
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Observational snapshots were removed",
			Detail: fmt.Sprintf(
				"The %q argument %s, and this build no longer writes observational snapshots at all: the live system is authoritative and readable at any time, so a stored snapshot was a stale copy of what every run re-derives. Remove the argument. Guided discovery's plan-cost hint, the one thing the snapshot fed, now lives in the record_store - a live block with a record_store block keeps that speed-up with nothing else to configure.",
				name, was,
			),
			Subject: attr.Range.Ptr(),
		})
	}

	var policyBlocks, recordStoreBlocks, strictBlocks, retryBlocks []*hcl.Block
	for _, block := range content.Blocks {
		switch block.Type {
		case "policy":
			policyBlocks = append(policyBlocks, block)
		case "record_store":
			recordStoreBlocks = append(recordStoreBlocks, block)
		case "strict":
			strictBlocks = append(strictBlocks, block)
		case "retry":
			retryBlocks = append(retryBlocks, block)
		}
	}

	switch len(policyBlocks) {
	case 0:
		// No policy block: Policy stays nil, which internal/live/policy.Build
		// reads as "every quadrant defaults to today's fixed behavior" -
		// issue #67's "existing estates change nothing".
	case 1:
		policy, policyDiags := decodePolicyBlock(policyBlocks[0])
		diags = append(diags, policyDiags...)
		s.Policy = policy
	default:
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate policy block",
			Detail:   "A live block may have at most one policy block.",
			Subject:  policyBlocks[1].DefRange.Ptr(),
		})
		policy, policyDiags := decodePolicyBlock(policyBlocks[0])
		diags = append(diags, policyDiags...)
		s.Policy = policy
	}

	switch len(recordStoreBlocks) {
	case 0:
		// No record_store block: the local one is IMPLIED (issue #364).
		// Everything downstream reads cfg.Module.Live.RecordStore and
		// treats nil as "no store" - internal/live/lint's
		// recordStoreConfiguredIn, internal/live/identity's copy of it,
		// internal/command's three NewRecordStore call sites - so filling
		// it in here is the whole change: a live block with nothing but an
		// estate name now admits the record-backed constructs and writes
		// its records to ".tofu-records" beside the module, the way stock
		// writes terraform.tfstate beside the module. See
		// [impliedRecordStore].
		s.RecordStore = impliedRecordStore(declRange)
	case 1:
		rs, rsDiags := decodeRecordStoreBlock(recordStoreBlocks[0], s.Estate)
		diags = append(diags, rsDiags...)
		s.RecordStore = rs
	default:
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate record_store block",
			Detail:   "A live block may have at most one record_store block.",
			Subject:  recordStoreBlocks[1].DefRange.Ptr(),
		})
		rs, rsDiags := decodeRecordStoreBlock(recordStoreBlocks[0], s.Estate)
		diags = append(diags, rsDiags...)
		s.RecordStore = rs
	}

	switch len(strictBlocks) {
	case 0:
		// No strict block: Strict stays nil, which every reader must take
		// as "today's behavior", the same contract Policy and RecordStore
		// have above. See [Live.Strict].
	case 1:
		st, stDiags := decodeStrictBlock(strictBlocks[0])
		diags = append(diags, stDiags...)
		s.Strict = st
	default:
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate strict block",
			Detail:   "A live block may have at most one strict block.",
			Subject:  strictBlocks[1].DefRange.Ptr(),
		})
		st, stDiags := decodeStrictBlock(strictBlocks[0])
		diags = append(diags, stDiags...)
		s.Strict = st
	}
	linkStrictSecrets(s)

	switch len(retryBlocks) {
	case 0:
		// No retry block: Retry stays nil, which internal/live/retry.Build
		// reads as "the aws-sdk-go-v2 defaults", and therefore as today's
		// behavior. Same contract as Policy and Strict above.
	case 1:
		rt, rtDiags := decodeRetryBlock(retryBlocks[0])
		diags = append(diags, rtDiags...)
		s.Retry = rt
	default:
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate retry block",
			Detail:   "A live block may have at most one retry block.",
			Subject:  retryBlocks[1].DefRange.Ptr(),
		})
		rt, rtDiags := decodeRetryBlock(retryBlocks[0])
		diags = append(diags, rtDiags...)
		s.Retry = rt
	}

	return s, diags
}

// decodeRetryBlock decodes a live block's nested "retry" block. See
// [LiveRetry].
//
// Like [decodeStrictBlock] this records what was written and judges none of
// it: an out-of-range attempt count and an invented mode spelling both decode
// cleanly here and are refused by internal/live/lint, which can name the
// vocabulary because it may depend on internal/live/retry.
func decodeRetryBlock(block *hcl.Block) (*LiveRetry, hcl.Diagnostics) {
	rt := &LiveRetry{DeclRange: block.DefRange}

	content, diags := block.Body.Content(liveRetrySchema)

	if attr, exists := content.Attributes["max_attempts"]; exists {
		rt.MaxAttemptsRange = attr.Range
		val, valDiags := decodeLiteralInt(attr, "max_attempts")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			rt.MaxAttempts = val
			rt.MaxAttemptsSet = true
		}
	}

	if attr, exists := content.Attributes["mode"]; exists {
		rt.ModeRange = attr.Range
		val, valDiags := decodeLiteralString(attr, "mode")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			rt.Mode = val
			rt.ModeSet = true
		}
	}

	return rt, diags
}

// decodeLiteralInt reads attr as a required-literal whole-number argument,
// the same literal-only rule [decodeLiteralString] applies to strings: the
// expression must not be built from a variable or a function call, and the
// value must be a known, non-null, integral number. label names the argument
// in the diagnostics this produces.
//
// It refuses a fractional number here rather than truncating, because
// "max_attempts = 2.5" is a typo in every case and silently reading it as 2
// would be the kind of quiet reinterpretation this fork refuses everywhere
// else.
func decodeLiteralInt(attr *hcl.Attribute, label string) (int, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	val, valDiags := attr.Expr.Value(nil)
	diags = append(diags, valDiags...)
	if valDiags.HasErrors() {
		return 0, diags
	}
	if val.IsNull() || !val.IsWhollyKnown() || val.Type() != cty.Number {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid %s", label),
			Detail:   fmt.Sprintf("The %q argument must be a literal whole number.", label),
			Subject:  attr.Expr.Range().Ptr(),
		})
		return 0, diags
	}
	bf := val.AsBigFloat()
	n, acc := bf.Int64()
	if acc != big.Exact {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid %s", label),
			Detail:   fmt.Sprintf("The %q argument must be a literal whole number.", label),
			Subject:  attr.Expr.Range().Ptr(),
		})
		return 0, diags
	}
	return int(n), diags
}

// decodeStrictBlock decodes a live block's nested "strict" block: GitHub
// issue #365's profile toggles. See [LiveStrict].
func decodeStrictBlock(block *hcl.Block) (*LiveStrict, hcl.Diagnostics) {
	st := &LiveStrict{DeclRange: block.DefRange}

	content, diags := block.Body.Content(liveStrictSchema)

	for _, f := range []struct {
		name string
		val  *string
		set  *bool
		rng  *hcl.Range
	}{
		{"marker_repair", &st.MarkerRepair, &st.MarkerRepairSet, &st.MarkerRepairRange},
		{"secrets", &st.Secrets, &st.SecretsSet, &st.SecretsRange},
		{"no_source_create", &st.NoSourceCreate, &st.NoSourceCreateSet, &st.NoSourceCreateRange},
		{"provider_change", &st.ProviderChange, &st.ProviderChangeSet, &st.ProviderChangeRange},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		*f.rng = attr.Range
		val, valDiags := decodeLiteralString(attr, f.name)
		diags = append(diags, valDiags...)
		if valDiags.HasErrors() {
			continue
		}
		*f.val = val
		*f.set = true
	}

	// The markers blocks are collected by LABEL rather than counted, because
	// "record" is one of a family: the inverse selection this grammar leaves
	// room for is `markers "tag"`, and a configuration carrying both must be
	// two blocks rather than a duplicate. Two blocks with the SAME label are
	// the duplicate, and get the same diagnostic the policy and record_store
	// blocks give for theirs.
	// The ssm block is counted rather than collected by label: it has no
	// label, and unlike markers it names no family a second block could
	// belong to. Two of them are the duplicate, and get the diagnostic
	// every other duplicate nested block in this file gives.
	var ssmBlocks []*hcl.Block
	for _, block := range content.Blocks {
		if block.Type == "ssm" {
			ssmBlocks = append(ssmBlocks, block)
		}
	}
	if len(ssmBlocks) > 1 {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate ssm block",
			Detail:   "A strict block may have at most one ssm block. Put the key, the path and the region in the one block.",
			Subject:  ssmBlocks[1].DefRange.Ptr(),
		})
	}
	if len(ssmBlocks) > 0 {
		sm, smDiags := decodeStrictSSMBlock(ssmBlocks[0])
		diags = append(diags, smDiags...)
		st.SSM = sm
	}

	seen := make(map[string]*hcl.Block, len(content.Blocks))
	for _, block := range content.Blocks {
		if block.Type != "markers" {
			continue
		}
		label := block.Labels[0]
		if label != string(strictMarkersRecord) {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid markers selection",
				Detail: fmt.Sprintf(
					"markers %q names a marker carrier this fork does not know. The only one is %q, which means the selected resources hold their identity in the estate's record store instead of in an ownership marker tag.",
					label, strictMarkersRecord,
				),
				Subject: block.LabelRanges[0].Ptr(),
			})
			continue
		}
		if first, dup := seen[label]; dup {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Duplicate markers block",
				Detail:   fmt.Sprintf("A strict block may have at most one markers %q block. Put every type and address in the one block.", label),
				Subject:  block.DefRange.Ptr(),
			})
			_ = first
			continue
		}
		seen[label] = block

		m, mDiags := decodeStrictMarkersBlock(block)
		diags = append(diags, mDiags...)
		st.MarkersRecord = m
	}

	return st, diags
}

// strictMarkersRecord is the one markers-block label this fork knows. It is
// a literal here and in internal/live/strict, which is the package that says
// what it MEANS; this one only has to recognize the spelling, the same
// division decodeRecordStoreBlock's three backend names already have.
const strictMarkersRecord = "record"

// decodeStrictSSMBlock decodes a strict block's nested "ssm" block: the
// three literal strings that say where `strict { secrets = "ssm" }` puts a
// secret value. See [LiveStrictSSM].
//
// Like [decodeStrictBlock] it records what was written and judges none of
// it. That an omitted kms_key_id is a refusal, and that this block means
// nothing beside any secrets setting but "ssm", are both
// internal/live/lint's, for the same reason the strict block's own
// spellings are checked there: this package does not depend on that one,
// and a decode error cannot say "but your record_store is local" because
// the record_store block may not have been decoded yet.
func decodeStrictSSMBlock(block *hcl.Block) (*LiveStrictSSM, hcl.Diagnostics) {
	sm := &LiveStrictSSM{DeclRange: block.DefRange}

	content, diags := block.Body.Content(liveStrictSSMSchema)

	for _, f := range []struct {
		name string
		val  *string
		set  *bool
		rng  *hcl.Range
	}{
		{"kms_key_id", &sm.KMSKeyID, &sm.KMSKeyIDSet, &sm.KMSKeyIDRange},
		{"path", &sm.Path, &sm.PathSet, &sm.PathRange},
		{"region", &sm.Region, &sm.RegionSet, &sm.RegionRange},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		*f.rng = attr.Range
		val, valDiags := decodeLiteralString(attr, f.name)
		diags = append(diags, valDiags...)
		if valDiags.HasErrors() {
			continue
		}
		*f.val = val
		*f.set = true
	}

	if attr, exists := content.Attributes["allow_insecure"]; exists {
		sm.AllowInsecureRange = attr.Range
		vals, valDiags := decodeLiteralStringList(attr, "allow_insecure")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			ok := true
			seen := map[string]bool{}
			for _, name := range vals {
				switch {
				case !slices.Contains(StrictSSMInsecureSettings, name):
					// Refused, never ignored, for the record_store waiver's
					// reason: a typo that waived nothing still reads as a
					// waiver to whoever reviews the configuration.
					ok = false
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Invalid ssm allow_insecure",
						Detail: fmt.Sprintf(
							"The \"allow_insecure\" argument names %q, which is not something the ssm block's first-contact contract asserts. Valid names are %s. Each one waives exactly one assertion and leaves the other in force, and an AWS managed key such as alias/aws/ssm is refused whatever this names.",
							name, strings.Join(quoteEach(StrictSSMInsecureSettings), ", "),
						),
						Subject: attr.Expr.Range().Ptr(),
					})
				case seen[name]:
					ok = false
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Invalid ssm allow_insecure",
						Detail:   fmt.Sprintf("The \"allow_insecure\" argument names %q more than once.", name),
						Subject:  attr.Expr.Range().Ptr(),
					})
				}
				seen[name] = true
			}
			if ok {
				sm.AllowInsecure = vals
				sm.AllowInsecureSet = true
			}
		}
	}

	return sm, diags
}

// StrictSSMInsecureSettings is every name the ssm block's "allow_insecure"
// argument accepts: the two things the first-contact SSM contract asserts.
// internal/command pins it to [pkg/staterecord.SSMSettings] by test, beside
// the record stores' lists.
var StrictSSMInsecureSettings = []string{"customer_managed_key", "parameter_access"}

// decodeStrictMarkersBlock decodes one `markers "<kind>"` block: the two
// literal lists that say which resources it covers. See [LiveStrictMarkers].
func decodeStrictMarkersBlock(block *hcl.Block) (*LiveStrictMarkers, hcl.Diagnostics) {
	m := &LiveStrictMarkers{
		Kind:      block.Labels[0],
		KindRange: block.LabelRanges[0],
		DeclRange: block.DefRange,
	}

	content, diags := block.Body.Content(liveStrictMarkersSchema)

	for _, f := range []struct {
		name string
		val  *[]string
		set  *bool
		rng  *hcl.Range
	}{
		{"types", &m.Types, &m.TypesSet, &m.TypesRange},
		{"addresses", &m.Addresses, &m.AddressesSet, &m.AddressesRange},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		*f.rng = attr.Range
		*f.set = true
		list, listDiags := decodeLiteralStringList(attr, f.name)
		diags = append(diags, listDiags...)
		*f.val = list
	}

	return m, diags
}

// SummaryRecordStoreRetired is the refusal for a record_store backend that
// used to exist. GitHub issue #1346.
const SummaryRecordStoreRetired = "Retired record_store backend"

// recordStoreRetiredDetail says what happened to the Parameter Store record
// store, why, and what to declare instead.
//
// Two things in it are deliberate. It says "as a record store", every time:
// what was retired is Parameter Store holding RECORDS, and a reader who
// takes away "SSM is removed" has been misinformed. And it points at what
// SSM is for here: secret values, under strict { secrets = "ssm" } (#1515,
// built in #2393), with the records themselves still in a bucket.
//
// There is no migration, and the message says so with the reason. No estate
// was on this backend when it was retired.
func recordStoreRetiredDetail(label string) string {
	return fmt.Sprintf("record_store %q is retired: AWS Systems Manager Parameter Store is no longer supported as a record store. "+
		"Standard parameters cap at 10,000 per account and region, a quota that is your account's and is shared with everything else in it, and going past it means putting parameters on the advanced tier, where each one is billed monthly. "+
		"It also has no general conditional write, only create-if-absent, where the record store's consistency rests on every write being conditional.\n\n"+
		"Declare record_store \"s3\" with a bucket instead. examples/record-store-bucket stands a correct bucket up with \"just up\", \"choudoufu live-bucket\" says whether an existing one is correct, and its iam directory renders the policy an estate's role needs.\n\n"+
		"Records already in Parameter Store are not migrated, and no migration command exists, because no estate was on this backend when it was retired. "+
		"This is about where records are kept and says nothing against SSM for secret values: strict { secrets = \"ssm\" } keeps those out of the bucket, in SSM, under a customer managed key, with the records in record_store \"s3\" (#1515). strict { secrets = \"refuse\" } keeps none at all.",
		label)
}

// decodeRecordStoreBlock decodes a live block's nested "record_store" block:
// which backend (the block's label) and that backend's own arguments. See
// [LiveRecordStore].
//
// estate is the name the surrounding live block gives this estate, or "" when
// it names none and the name is derived from the tofu-estate tags instead.
// Only [validateRecordStoreKeyPrefix] reads it, and only to decide whether a
// key_prefix under "tofu-records/" is this estate's own namespace or another
// one's (GitHub issue #1381).
func decodeRecordStoreBlock(block *hcl.Block, estate string) (*LiveRecordStore, hcl.Diagnostics) {
	rs := &LiveRecordStore{DeclRange: block.DefRange}

	label := block.Labels[0]
	switch label {
	case "local", "s3", "kubernetes", "azurerm", "gcs":
		rs.Type = label
		rs.TypeRange = block.LabelRanges[0]
	case "ssm":
		// Refused by name and not as an unknown backend, because this one
		// was the documented team default until GitHub issue #1346 and a
		// configuration that still names it deserves to be told what
		// happened and where to go. The body is not decoded: a retired
		// backend's arguments are not worth a second diagnostic.
		//
		// "ssm" alone. "ssm-tier" used to be listed here too and it was
		// never a backend label at any release - "tier" was an ARGUMENT of
		// record_store "ssm" (git grep '"ssm-tier"' v0.17.0 is empty). A
		// label nobody could have written told a reader that it once
		// existed, so it goes to the unknown-backend message like any other
		// name this fork does not know. GitHub issue #1383.
		return rs, hcl.Diagnostics{&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  SummaryRecordStoreRetired,
			Detail:   recordStoreRetiredDetail(label),
			Subject:  block.LabelRanges[0].Ptr(),
		}}
	default:
		return rs, hcl.Diagnostics{&hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid record_store backend",
			Detail:   fmt.Sprintf("record_store %q names a backend this fork does not know. Valid backends are \"local\" (the solo/dev default), \"s3\" (a bucket, for anything more than one operator shares), \"kubernetes\" (Secrets in a cluster namespace, for an estate that runs on Kubernetes and wants no AWS account), \"azurerm\" (blobs in an Azure Storage container) and \"gcs\" (a Google Cloud Storage bucket).", label),
			Subject:  block.LabelRanges[0].Ptr(),
		}}
	}

	content, diags := block.Body.Content(recordStoreBlockSchema)

	if attr, exists := content.Attributes["path"]; exists {
		rs.PathRange = attr.Range
		val, valDiags := decodeLiteralString(attr, "path")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			if val == "" {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Empty record_store path",
					Detail:   "The \"path\" argument was set to an empty string. Give it a path, or omit the argument entirely to use the default local record directory.",
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else if detail := validateRecordStorePath(val); detail != "" {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid record_store path",
					Detail:   detail,
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else {
				rs.Path = val
				rs.PathSet = true
			}
		}
	}

	if attr, exists := content.Attributes["bucket"]; exists {
		rs.BucketRange = attr.Range
		val, valDiags := decodeLiteralString(attr, "bucket")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			if val == "" {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Empty record_store bucket",
					Detail:   fmt.Sprintf("The \"bucket\" argument was set to an empty string. The %s record store backend needs a real bucket name.", rs.Type),
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else {
				rs.Bucket = val
				rs.BucketSet = true
			}
		}
	}
	if rs.Type == "s3" && !rs.BucketSet {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Missing record_store bucket",
			Detail:   "record_store \"s3\" requires a \"bucket\" argument naming the S3 bucket to store records in, the same way a stock \"s3\" backend block does.",
			Subject:  block.DefRange.Ptr(),
		})
	}
	if rs.Type == "gcs" && !rs.BucketSet && content.Attributes["bucket"] == nil {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Missing record_store bucket",
			Detail:   "record_store \"gcs\" requires a \"bucket\" argument naming the Google Cloud Storage bucket to store records in, the same way a stock \"gcs\" backend block does.",
			Subject:  block.DefRange.Ptr(),
		})
	}

	if attr, exists := content.Attributes["key_prefix"]; exists {
		rs.KeyPrefixRange = attr.Range
		val, valDiags := decodeLiteralString(attr, "key_prefix")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			if detail := validateRecordStoreKeyPrefix(val, estate); detail != "" {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid record_store key_prefix",
					Detail:   detail,
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else {
				rs.KeyPrefix = val
				rs.KeyPrefixSet = true
			}
		}
	}
	if rs.Type == "local" && rs.KeyPrefixSet {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid argument for the local record store",
			Detail:   "The \"key_prefix\" argument selects a namespace within a remote store and has no meaning for record_store \"local\", which already scopes every key to its own directory. Use \"path\" instead, or remove \"key_prefix\".",
			Subject:  rs.KeyPrefixRange.Ptr(),
		})
	}

	if attr, exists := content.Attributes["region"]; exists {
		rs.RegionRange = attr.Range
		val, valDiags := decodeLiteralString(attr, "region")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			if val == "" {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Empty record_store region",
					Detail:   "The \"region\" argument was set to an empty string. Give it a region, or omit the argument entirely to use the AWS SDK's own default-config chain.",
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else {
				rs.Region = val
				rs.RegionSet = true
			}
		}
	}
	if rs.Type != "s3" && rs.RegionSet {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid argument for the %s record store", rs.Type),
			Detail:   fmt.Sprintf("The \"region\" argument selects an AWS region and has no meaning for record_store %q, which never talks to AWS. Remove it.", rs.Type),
			Subject:  rs.RegionRange.Ptr(),
		})
	}

	if attr, exists := content.Attributes["bucket_owner"]; exists {
		rs.BucketOwnerRange = attr.Range
		val, valDiags := decodeLiteralString(attr, "bucket_owner")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			if !validAWSAccountID(val) {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid record_store bucket_owner",
					Detail:   fmt.Sprintf("The \"bucket_owner\" argument was set to %q. It must be an AWS account ID: exactly twelve digits, with no dashes and no ARN around them. It is the account that must own the bucket, and every S3 request this estate makes carries it.", val),
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else {
				rs.BucketOwner = val
				rs.BucketOwnerSet = true
			}
		}
	}
	if rs.Type != "s3" && (rs.BucketOwnerSet || !rs.BucketOwnerRange.Empty()) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid argument for the %s record store", rs.Type),
			Detail:   fmt.Sprintf("The \"bucket_owner\" argument names the AWS account that must own the bucket and has no meaning for record_store %q, which never talks to AWS. Remove it.", rs.Type),
			Subject:  rs.BucketOwnerRange.Ptr(),
		})
	}

	if attr, exists := content.Attributes["allow_insecure"]; exists {
		rs.AllowInsecureRange = attr.Range
		valid := RecordStoreInsecureSettingsFor(rs.Type)
		vals, valDiags := decodeLiteralStringList(attr, "allow_insecure")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() && valid != nil {
			ok := true
			seen := map[string]bool{}
			for _, name := range vals {
				switch {
				case !slices.Contains(valid, name):
					// Refused, never ignored: a typo that silently waived
					// nothing would still READ as a waiver to whoever reviews
					// the configuration, and a name this build does not know
					// may be an assertion a newer build makes.
					ok = false
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Invalid record_store allow_insecure",
						Detail: fmt.Sprintf(
							"The \"allow_insecure\" argument names %q, which is not something record_store %q asserts. Valid names are %s. Each one waives exactly one assertion and leaves the others in force.",
							name, rs.Type, strings.Join(quoteEach(valid), ", "),
						),
						Subject: attr.Expr.Range().Ptr(),
					})
				case seen[name]:
					ok = false
					diags = append(diags, &hcl.Diagnostic{
						Severity: hcl.DiagError,
						Summary:  "Invalid record_store allow_insecure",
						Detail:   fmt.Sprintf("The \"allow_insecure\" argument names %q more than once.", name),
						Subject:  attr.Expr.Range().Ptr(),
					})
				}
				seen[name] = true
			}
			if ok {
				rs.AllowInsecure = vals
				rs.AllowInsecureSet = true
			}
		}
	}
	if RecordStoreInsecureSettingsFor(rs.Type) == nil && (rs.AllowInsecureSet || !rs.AllowInsecureRange.Empty()) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid argument for the %s record store", rs.Type),
			Detail:   fmt.Sprintf("The \"allow_insecure\" argument waives assertions a store makes about where it keeps its records, and record_store %q asserts nothing: a directory has no versioning, no namespace and no admission policy. Remove it.", rs.Type),
			Subject:  rs.AllowInsecureRange.Ptr(),
		})
	}

	diags = append(diags, decodeRecordStoreKubernetes(rs, content)...)
	diags = append(diags, decodeRecordStoreAzureRM(rs, content, block)...)
	diags = append(diags, decodeRecordStoreGCS(rs, content)...)

	return rs, diags
}

// decodeRecordStoreKubernetes decodes the "kubernetes" backend's namespace and
// connection arguments, and refuses each of them on a backend that has no use
// for one - the same rule "bucket" and "region" already follow from the other
// direction.
func decodeRecordStoreKubernetes(rs *LiveRecordStore, content *hcl.BodyContent) hcl.Diagnostics {
	var diags hcl.Diagnostics

	if rs.Type != "kubernetes" {
		for _, name := range RecordStoreKubernetesSettings {
			attr, exists := content.Attributes[name]
			if !exists || recordStoreSharedArgument(rs.Type, name) {
				continue
			}
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid argument for the %s record store", rs.Type),
				Detail:   fmt.Sprintf("The %q argument says how to reach a Kubernetes cluster and has no meaning for record_store %q. Remove it, or declare record_store \"kubernetes\".", name, rs.Type),
				Subject:  attr.Expr.Range().Ptr(),
			})
		}
		for _, blk := range content.Blocks.OfType("exec") {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid block for the %s record store", rs.Type),
				Detail:   fmt.Sprintf("An \"exec\" block names a Kubernetes credential plugin and has no meaning for record_store %q. Remove it, or declare record_store \"kubernetes\".", rs.Type),
				Subject:  blk.DefRange.Ptr(),
			})
		}
		for _, blk := range content.Blocks.OfType("control_plane") {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid block for the %s record store", rs.Type),
				Detail:   fmt.Sprintf("A \"control_plane\" block names the managed Kubernetes control plane a cluster runs on and has no meaning for record_store %q. Remove it, or declare record_store \"kubernetes\".", rs.Type),
				Subject:  blk.DefRange.Ptr(),
			})
		}
		for _, blk := range content.Blocks.OfType("reads_outputs_of") {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid block for the %s record store", rs.Type),
				Detail:   recordStoreOutputReadElsewhere(rs.Type, blk.Labels[0]),
				Subject:  blk.DefRange.Ptr(),
			})
		}
		return diags
	}

	// Each estate's records are in a namespace of their own, so another
	// estate's outputs are read only where reads_outputs_of declares them.
	rs.OutputReadsDeclared = true

	if attr, exists := content.Attributes["path"]; exists {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid argument for the kubernetes record store",
			Detail:   "The \"path\" argument names a local directory and has no meaning for record_store \"kubernetes\", whose records are Secrets in a cluster. Use \"namespace\" to say which Kubernetes namespace they live in.",
			Subject:  attr.Expr.Range().Ptr(),
		})
	}
	if rs.BucketSet || content.Attributes["bucket"] != nil {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid argument for the kubernetes record store",
			Detail:   "The \"bucket\" argument names an S3 bucket and has no meaning for record_store \"kubernetes\", whose records are Secrets in a cluster namespace. Remove it.",
			Subject:  rs.BucketRange.Ptr(),
		})
	}

	strs := []struct {
		name string
		val  *string
		rng  *hcl.Range
		set  *bool
	}{
		{"namespace", &rs.Namespace, &rs.NamespaceRange, &rs.NamespaceSet},
		{"host", &rs.Kubernetes.Host, nil, nil},
		{"token", &rs.Kubernetes.Token, nil, nil},
		{"config_path", &rs.Kubernetes.ConfigPath, nil, nil},
		{"config_context", &rs.Kubernetes.ConfigContext, nil, nil},
		{"config_context_auth_info", &rs.Kubernetes.ConfigContextAuthInfo, nil, nil},
		{"config_context_cluster", &rs.Kubernetes.ConfigContextCluster, nil, nil},
		{"client_certificate", &rs.Kubernetes.ClientCertificate, nil, nil},
		{"client_key", &rs.Kubernetes.ClientKey, nil, nil},
		{"cluster_ca_certificate", &rs.Kubernetes.ClusterCACertificate, nil, nil},
	}
	for _, f := range strs {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		if f.rng != nil {
			*f.rng = attr.Range
		}
		val, valDiags := decodeLiteralString(attr, f.name)
		diags = append(diags, valDiags...)
		if valDiags.HasErrors() {
			continue
		}
		if val == "" {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Empty record_store %s", f.name),
				Detail:   fmt.Sprintf("The %q argument was set to an empty string. Give it a value, or omit the argument entirely.", f.name),
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		if f.name == "namespace" {
			if errs := validation.IsDNS1123Label(val); len(errs) > 0 {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid record_store namespace",
					Detail: fmt.Sprintf(
						"The \"namespace\" argument was set to %q, which is not a Kubernetes namespace name: %s.",
						val, strings.Join(errs, "; "),
					),
					Subject: attr.Expr.Range().Ptr(),
				})
				continue
			}
		}
		*f.val = val
		if f.set != nil {
			*f.set = true
		}
	}

	if attr, exists := content.Attributes["config_paths"]; exists {
		vals, valDiags := decodeLiteralStringList(attr, "config_paths")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			rs.Kubernetes.ConfigPaths = vals
		}
	}

	for _, f := range []struct {
		name string
		val  *bool
	}{
		{"insecure", &rs.Kubernetes.Insecure},
		{"in_cluster_config", &rs.Kubernetes.InCluster},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		val, valDiags := decodeLiteralBool(attr, f.name)
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			*f.val = val
		}
	}

	execBlocks := content.Blocks.OfType("exec")
	if len(execBlocks) > 1 {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate exec block",
			Detail:   "A record_store \"kubernetes\" block may have at most one exec block.",
			Subject:  execBlocks[1].DefRange.Ptr(),
		})
	}
	if len(execBlocks) > 0 {
		exec, execDiags := decodeRecordStoreExecBlock(execBlocks[0])
		diags = append(diags, execDiags...)
		if !execDiags.HasErrors() {
			rs.Kubernetes.Exec = exec
		}
	}

	cpBlocks := content.Blocks.OfType("control_plane")
	if len(cpBlocks) > 1 {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate control_plane block",
			Detail:   "A record_store \"kubernetes\" block may have at most one control_plane block: its records are in one cluster, and that cluster runs on one control plane.",
			Subject:  cpBlocks[1].DefRange.Ptr(),
		})
	}
	if len(cpBlocks) > 0 {
		cp, cpDiags := decodeRecordStoreControlPlaneBlock(cpBlocks[0])
		diags = append(diags, cpDiags...)
		if !cpDiags.HasErrors() {
			rs.Kubernetes.ControlPlane = cp
		}
	}

	seenReads := map[string]hcl.Range{}
	for _, blk := range content.Blocks.OfType("reads_outputs_of") {
		read, readDiags := decodeRecordStoreOutputReadBlock(blk)
		diags = append(diags, readDiags...)
		if readDiags.HasErrors() {
			continue
		}
		if prev, dup := seenReads[read.Estate]; dup {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Duplicate reads_outputs_of block",
				Detail:   fmt.Sprintf("Estate %q's outputs are already declared as read at %s. One estate keeps its records in one namespace, so one block says where.", read.Estate, prev),
				Subject:  blk.DefRange.Ptr(),
			})
			continue
		}
		seenReads[read.Estate] = blk.DefRange
		rs.ReadsOutputsOf = append(rs.ReadsOutputsOf, *read)
	}

	return diags
}

// recordStoreSharedArgument reports whether name is an argument storeType
// takes as its own although another backend takes one of the same name:
// client_certificate is both the kubernetes backend's PEM certificate and the
// azurerm backend's PKCS#12 one. The other backend's refusal loop skips it,
// and storeType's own decoder reads it.
func recordStoreSharedArgument(storeType, name string) bool {
	return name == "client_certificate" && (storeType == "kubernetes" || storeType == "azurerm")
}

var (
	azureStorageAccountPattern = regexp.MustCompile(`^[0-9a-z]{3,24}$`)
	azureContainerPattern      = regexp.MustCompile(`^[0-9a-z][0-9a-z-]{1,61}[0-9a-z]$`)
)

// azureStorageNameProblem is stock's checkAccountAndContainerNames
// (internal/backend/remote-state/azure/backend.go), which stock runs before
// building a URL from the two names, applied here at load time so the
// argument is named. "" for a name that passes, or for any other argument.
func azureStorageNameProblem(arg, val string) string {
	switch arg {
	case "storage_account_name":
		if !azureStorageAccountPattern.MatchString(val) {
			return fmt.Sprintf("The \"storage_account_name\" argument was set to %q. Azure requires a storage account name of 3-24 lowercase letters and digits.", val)
		}
	case "container_name":
		if !azureContainerPattern.MatchString(val) || strings.Contains(val, "--") {
			return fmt.Sprintf("The \"container_name\" argument was set to %q. Azure requires a container name of 3-63 lowercase letters, digits and hyphens, starting and ending with a letter or digit, with no two hyphens in a row.", val)
		}
	}
	return ""
}

// decodeRecordStoreAzureRM decodes the "azurerm" backend's connection
// arguments, refuses each on a backend that has no use for one, and refuses
// the other backends' location arguments on this one. The Azure epic, GitHub
// issue #1120.
//
// storage_account_name and container_name are required, as stock requires
// them. resource_group_name is required too where stock makes it optional:
// stock needs it only to list an access key, and this store needs it on every
// first contact, because the opening checks read the account's settings
// through Azure Resource Manager, which addresses an account by its group.
func decodeRecordStoreAzureRM(rs *LiveRecordStore, content *hcl.BodyContent, block *hcl.Block) hcl.Diagnostics {
	var diags hcl.Diagnostics

	if rs.Type != "azurerm" {
		for _, name := range RecordStoreAzureRMSettings {
			attr, exists := content.Attributes[name]
			if !exists || recordStoreSharedArgument(rs.Type, name) {
				continue
			}
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid argument for the %s record store", rs.Type),
				Detail:   fmt.Sprintf("The %q argument says how to reach an Azure Storage container and has no meaning for record_store %q. Remove it, or declare record_store \"azurerm\".", name, rs.Type),
				Subject:  attr.Expr.Range().Ptr(),
			})
		}
		return diags
	}

	for _, name := range []string{"path", "bucket"} {
		if attr, exists := content.Attributes[name]; exists {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid argument for the azurerm record store",
				Detail:   fmt.Sprintf("The %q argument has no meaning for record_store \"azurerm\", whose records are blobs in the container named by storage_account_name and container_name. Remove it.", name),
				Subject:  attr.Expr.Range().Ptr(),
			})
		}
	}

	a := &rs.AzureRM
	for _, f := range recordStoreAzureRMStrings(a) {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		val, valDiags := decodeLiteralString(attr, f.name)
		diags = append(diags, valDiags...)
		if valDiags.HasErrors() {
			continue
		}
		if val == "" {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Empty record_store %s", f.name),
				Detail:   fmt.Sprintf("The %q argument was set to an empty string. Give it a value, or omit the argument entirely.", f.name),
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		if detail := azureStorageNameProblem(f.name, val); detail != "" {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid record_store %s", f.name),
				Detail:   detail,
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		*f.val = val
	}
	for _, f := range recordStoreAzureRMBools(a) {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		val, valDiags := decodeLiteralBool(attr, f.name)
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			v := val
			*f.val = &v
		}
	}

	for _, req := range []struct {
		name string
		val  string
		why  string
	}{
		{"storage_account_name", a.StorageAccountName, "the storage account the container is in"},
		{"container_name", a.ContainerName, "the container the records are blobs in"},
		{"resource_group_name", a.ResourceGroupName, "the storage account's resource group, which the opening checks read the account's versioning, lifecycle and public access settings through"},
	} {
		if req.val == "" && content.Attributes[req.name] == nil {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Missing record_store %s", req.name),
				Detail:   fmt.Sprintf("record_store \"azurerm\" requires a %q argument naming %s.", req.name, req.why),
				Subject:  block.DefRange.Ptr(),
			})
		}
	}
	return diags
}

// decodeRecordStoreGCS decodes the "gcs" backend's own arguments, and refuses
// each of them on a backend that has no use for one.
//
// "prefix" is refused on every store, by name. It is stock gcs's argument for
// where state goes in the bucket, and an operator moving a backend block over
// will write it; every record store calls that "key_prefix", and a second
// name for one thing on one store is a second set of rules to keep in step.
func decodeRecordStoreGCS(rs *LiveRecordStore, content *hcl.BodyContent) hcl.Diagnostics {
	var diags hcl.Diagnostics

	if attr, exists := content.Attributes["prefix"]; exists {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Unsupported record_store argument \"prefix\"",
			Detail:   fmt.Sprintf("record_store %q does not take \"prefix\". Stock's gcs backend uses that name for where state goes in the bucket; every record store calls it \"key_prefix\", with the same rules. Rename the argument to \"key_prefix\".", rs.Type),
			Subject:  attr.NameRange.Ptr(),
		})
	}

	if rs.Type != "gcs" {
		for _, name := range RecordStoreGCSSettings {
			attr, exists := content.Attributes[name]
			if !exists {
				continue
			}
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid argument for the %s record store", rs.Type),
				Detail:   fmt.Sprintf("The %q argument is one of stock's gcs backend arguments and has no meaning for record_store %q. Remove it, or declare record_store \"gcs\".", name, rs.Type),
				Subject:  attr.Expr.Range().Ptr(),
			})
		}
		return diags
	}

	if attr, exists := content.Attributes["path"]; exists {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid argument for the gcs record store",
			Detail:   "The \"path\" argument names a local directory and has no meaning for record_store \"gcs\", whose records are objects in a bucket. Use \"key_prefix\" to say where in the bucket they go.",
			Subject:  attr.Expr.Range().Ptr(),
		})
	}

	for _, f := range []struct {
		name string
		val  *string
	}{
		{"credentials", &rs.GCS.Credentials},
		{"access_token", &rs.GCS.AccessToken},
		{"impersonate_service_account", &rs.GCS.ImpersonateServiceAccount},
		{"encryption_key", &rs.GCS.EncryptionKey},
		{"kms_encryption_key", &rs.GCS.KMSEncryptionKey},
		{"storage_custom_endpoint", &rs.GCS.StorageCustomEndpoint},
		{"universe_domain", &rs.GCS.UniverseDomain},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		val, valDiags := decodeLiteralString(attr, f.name)
		diags = append(diags, valDiags...)
		if valDiags.HasErrors() {
			continue
		}
		if val == "" {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Empty record_store %s", f.name),
				Detail:   fmt.Sprintf("The %q argument was set to an empty string. Give it a value, or omit the argument entirely.", f.name),
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		*f.val = val
	}

	if attr, exists := content.Attributes["impersonate_service_account_delegates"]; exists {
		vals, valDiags := decodeLiteralStringList(attr, "impersonate_service_account_delegates")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			rs.GCS.ImpersonateServiceAccountDelegates = vals
		}
	}

	if rs.GCS.EncryptionKey != "" && rs.GCS.KMSEncryptionKey != "" {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Conflicting record_store encryption keys",
			Detail:   "record_store \"gcs\" takes a customer-supplied \"encryption_key\" or a Cloud KMS \"kms_encryption_key\", not both, as stock's gcs backend does.",
			Subject:  content.Attributes["kms_encryption_key"].Expr.Range().Ptr(),
		})
	}

	return diags
}

// recordStoreOutputReadElsewhere is the refusal detail for a
// reads_outputs_of block on a store that is not "kubernetes": where that
// store declares the same read instead.
func recordStoreOutputReadElsewhere(storeType, other string) string {
	switch storeType {
	case "gcs":
		return fmt.Sprintf("A \"reads_outputs_of\" block declares where another estate's records namespace is in a Kubernetes cluster, and has no meaning for record_store \"gcs\": every estate sharing the bucket reads through the same store, and the read of estate %q's outputs is a grant on that estate's tofu-outputs/ prefix in the bucket's IAM policy instead. Remove the block.", other)
	case "s3":
		return fmt.Sprintf("A \"reads_outputs_of\" block declares where another estate's records namespace is in a Kubernetes cluster, and has no meaning for record_store \"s3\": every estate sharing the bucket reads through the same store, and the read of estate %q's outputs is declared in this estate's bucket policy instead (examples/record-store-bucket/iam/render-policy.sh <this estate> <bucket> --reads-outputs-of %s). Remove the block.", other, other)
	case "azurerm":
		return fmt.Sprintf("A \"reads_outputs_of\" block declares where another estate's records namespace is in a Kubernetes cluster, and has no meaning for record_store \"azurerm\": every estate sharing the container reads through the same store, and the read of estate %q's outputs is granted by a role assignment on the container whose condition admits blobs tagged tofu-estate=%q (live/azure/record-store-abac.condition, examples/record-store-azurerm/CONTRACT.md). Remove the block.", other, other)
	default:
		return fmt.Sprintf("A \"reads_outputs_of\" block declares where another estate's records namespace is in a Kubernetes cluster, and has no meaning for record_store %q, whose records are a directory this run's user already reads. Remove the block.", storeType)
	}
}

// decodeRecordStoreOutputReadBlock decodes one `reads_outputs_of "<estate>"`
// block. Both the label and the namespace are literals, for the reason every
// record_store argument is: they name where records are before any plan
// exists to evaluate an expression in.
func decodeRecordStoreOutputReadBlock(block *hcl.Block) (*LiveRecordStoreOutputRead, hcl.Diagnostics) {
	read := &LiveRecordStoreOutputRead{Estate: block.Labels[0], DeclRange: block.DefRange}
	content, diags := block.Body.Content(recordStoreOutputReadBlockSchema)

	// The other estate's name becomes the tofu-estate label value the store
	// opened on its namespace checks every record against, so it has to be
	// one. The marker grammar itself is checked where the name is read
	// (projection.ReadEstateOutputs), the same place the data block's own
	// estate argument is.
	if errs := validation.IsValidLabelValue(read.Estate); read.Estate == "" || len(errs) > 0 {
		why := "it is empty"
		if len(errs) > 0 {
			why = strings.Join(errs, "; ")
		}
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Invalid reads_outputs_of estate",
			Detail:   fmt.Sprintf("reads_outputs_of %q does not name an estate whose records a Kubernetes store could hold: every record Secret carries its estate as the tofu-estate label, and %s.", read.Estate, why),
			Subject:  block.LabelRanges[0].Ptr(),
		})
	}

	if attr, exists := content.Attributes["namespace"]; exists {
		val, valDiags := decodeLiteralString(attr, "namespace")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			if errs := validation.IsDNS1123Label(val); len(errs) > 0 {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid reads_outputs_of namespace",
					Detail:   fmt.Sprintf("The \"namespace\" argument was set to %q, which is not a Kubernetes namespace name: %s. Omit it to read from estate %q's default records namespace.", val, strings.Join(errs, "; "), read.Estate),
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else {
				read.Namespace = val
				read.NamespaceSet = true
			}
		}
	}
	return read, diags
}

// decodeRecordStoreControlPlaneBlock decodes a `control_plane "<provider>"`
// block (GitHub issue #1524). Every argument is a literal string, because it
// names a cluster before any plan exists to evaluate an expression in.
func decodeRecordStoreControlPlaneBlock(block *hcl.Block) (*LiveRecordStoreControlPlane, hcl.Diagnostics) {
	cp := &LiveRecordStoreControlPlane{Provider: block.Labels[0], DeclRange: block.DefRange}
	content, diags := block.Body.Content(recordStoreControlPlaneBlockSchema)

	args, known := recordStoreControlPlaneArgs[cp.Provider]
	if !known {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Unknown control_plane provider",
			Detail: fmt.Sprintf("control_plane %q names no managed control plane this fork can ask. Valid providers are %s; on any other cluster leave the block out, and encryption at rest is read off the API server's own Pod where the cluster shows one.",
				cp.Provider, `"`+strings.Join(RecordStoreControlPlaneProviders, `", "`)+`"`),
			Subject: block.LabelRanges[0].Ptr(),
		})
		return nil, diags
	}
	accepted := map[string]bool{}
	for _, n := range args.required {
		accepted[n] = true
	}
	for _, n := range args.optional {
		accepted[n] = true
	}

	fields := map[string]*string{
		"name":            &cp.Name,
		"region":          &cp.Region,
		"project":         &cp.Project,
		"location":        &cp.Location,
		"resource_group":  &cp.ResourceGroup,
		"subscription_id": &cp.SubscriptionID,
	}
	for _, as := range recordStoreControlPlaneBlockSchema.Attributes {
		attr, exists := content.Attributes[as.Name]
		if !exists {
			continue
		}
		if !accepted[as.Name] {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid argument for this control_plane",
				Detail:   fmt.Sprintf("The %q argument has no meaning for control_plane %q, which takes %s.", as.Name, cp.Provider, strings.Join(append(append([]string{}, args.required...), args.optional...), ", ")),
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		val, valDiags := decodeLiteralString(attr, as.Name)
		diags = append(diags, valDiags...)
		if valDiags.HasErrors() {
			continue
		}
		if val == "" {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Empty control_plane %s", as.Name),
				Detail:   fmt.Sprintf("The %q argument was set to an empty string. Give it a value, or omit the argument entirely.", as.Name),
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		*fields[as.Name] = val
	}
	for _, n := range args.required {
		if _, exists := content.Attributes[n]; !exists {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Missing control_plane %s", n),
				Detail:   fmt.Sprintf("control_plane %q requires a %q argument: it is how that provider's API names the cluster.", cp.Provider, n),
				Subject:  block.DefRange.Ptr(),
			})
		}
	}
	return cp, diags
}

func decodeRecordStoreExecBlock(block *hcl.Block) (*LiveRecordStoreExec, hcl.Diagnostics) {
	exec := &LiveRecordStoreExec{DeclRange: block.DefRange}
	content, diags := block.Body.Content(recordStoreExecBlockSchema)

	for _, f := range []struct {
		name     string
		val      *string
		required bool
	}{
		{"api_version", &exec.APIVersion, true},
		{"command", &exec.Command, true},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			if f.required {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  fmt.Sprintf("Missing exec %s", f.name),
					Detail:   fmt.Sprintf("An \"exec\" block requires an %q argument, the same way the kubernetes provider's own exec block does.", f.name),
					Subject:  block.DefRange.Ptr(),
				})
			}
			continue
		}
		val, valDiags := decodeLiteralString(attr, f.name)
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			*f.val = val
		}
	}

	if attr, exists := content.Attributes["args"]; exists {
		vals, valDiags := decodeLiteralStringList(attr, "args")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			exec.Args = vals
		}
	}
	if attr, exists := content.Attributes["env"]; exists {
		env, valDiags := decodeLiteralStringMap(attr, "env")
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			exec.Env = env
		}
	}

	return exec, diags
}

// decodeLiteralBool is [decodeLiteralString]'s rule for a boolean argument.
func decodeLiteralBool(attr *hcl.Attribute, label string) (bool, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	val, valDiags := attr.Expr.Value(nil)
	diags = append(diags, valDiags...)
	if valDiags.HasErrors() {
		return false, diags
	}
	if val.IsNull() || !val.IsWhollyKnown() || val.Type() != cty.Bool {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid %s", label),
			Detail:   fmt.Sprintf("The %q argument must be a literal true or false.", label),
			Subject:  attr.Expr.Range().Ptr(),
		})
		return false, diags
	}
	return val.True(), diags
}

// decodeLiteralStringMap is [decodeLiteralString]'s rule for a map of strings.
func decodeLiteralStringMap(attr *hcl.Attribute, label string) (map[string]string, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	val, valDiags := attr.Expr.Value(nil)
	diags = append(diags, valDiags...)
	if valDiags.HasErrors() {
		return nil, diags
	}
	ty := val.Type()
	if val.IsNull() || !val.IsWhollyKnown() || !(ty.IsObjectType() || ty.IsMapType()) {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid %s", label),
			Detail:   fmt.Sprintf("The %q argument must be a literal map of strings.", label),
			Subject:  attr.Expr.Range().Ptr(),
		})
		return nil, diags
	}
	out := map[string]string{}
	for it := val.ElementIterator(); it.Next(); {
		k, v := it.Element()
		if v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid %s", label),
				Detail:   fmt.Sprintf("Every value of the %q argument must be a literal string.", label),
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		out[k.AsString()] = v.AsString()
	}
	return out, diags
}

// validAWSAccountID reports whether s is an AWS account ID: exactly twelve
// decimal digits. Leading zeroes are real account IDs, so this is a string
// check and never a number one.
func validAWSAccountID(s string) bool {
	if len(s) != 12 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// quoteEach renders a vocabulary for a diagnostic: every value in double
// quotes, so a reader can tell the spelling apart from the prose around it.
func quoteEach(vals []string) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = fmt.Sprintf("%q", v)
	}
	return out
}

// decodePolicyBlock decodes a live block's nested "policy" block: the four
// quadrant verbs, the optional tag_key/tag_value, the optional nested scope
// block, and the optional threshold. See [LivePolicy].
func decodePolicyBlock(block *hcl.Block) (*LivePolicy, hcl.Diagnostics) {
	p := &LivePolicy{DeclRange: block.DefRange}

	content, diags := block.Body.Content(livePolicySchema)

	for _, f := range []struct {
		name  string
		label string
		val   *string
		set   *bool
		rng   *hcl.Range
	}{
		{"declared_tagged", "declared_tagged", &p.DeclaredTagged, &p.DeclaredTaggedSet, &p.DeclaredTaggedRange},
		{"declared_untagged", "declared_untagged", &p.DeclaredUntagged, &p.DeclaredUntaggedSet, &p.DeclaredUntaggedRange},
		{"undeclared_tagged", "undeclared_tagged", &p.UndeclaredTagged, &p.UndeclaredTaggedSet, &p.UndeclaredTaggedRange},
		{"undeclared_untagged", "undeclared_untagged", &p.UndeclaredUntagged, &p.UndeclaredUntaggedSet, &p.UndeclaredUntaggedRange},
		{"tag_key", "tag_key", &p.TagKey, &p.TagKeySet, &p.TagKeyRange},
		{"tag_value", "tag_value", &p.TagValue, &p.TagValueSet, &p.TagValueRange},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		*f.rng = attr.Range
		val, valDiags := decodeLiteralString(attr, f.label)
		diags = append(diags, valDiags...)
		if !valDiags.HasErrors() {
			*f.val = val
			*f.set = true
		}
	}

	if attr, exists := content.Attributes["threshold"]; exists {
		p.ThresholdRange = attr.Range
		val, valDiags := attr.Expr.Value(nil)
		diags = append(diags, valDiags...)
		switch {
		case valDiags.HasErrors():
			// attr.Expr.Value(nil) already names the variable or function
			// that makes this non-literal.
		case val.IsNull() || !val.IsWhollyKnown() || val.Type() != cty.Number:
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Invalid threshold",
				Detail:   "The \"threshold\" argument is the delete quadrant's first-run guard and must be a literal number.",
				Subject:  attr.Expr.Range().Ptr(),
			})
		default:
			n, acc := val.AsBigFloat().Int64()
			if acc != big.Exact || n < 0 {
				diags = append(diags, &hcl.Diagnostic{
					Severity: hcl.DiagError,
					Summary:  "Invalid threshold",
					Detail:   "The \"threshold\" argument must be a non-negative whole number: it exists to be raised deliberately once a delete quadrant's roster has been reviewed, not to be fractional or negative.",
					Subject:  attr.Expr.Range().Ptr(),
				})
			} else {
				p.Threshold = int(n)
				p.ThresholdSet = true
			}
		}
	}

	switch len(content.Blocks) {
	case 0:
		// No scope block: Scope stays nil. internal/live/lint refuses this
		// when a quadrant is explicitly assigned "delete".
	case 1:
		scope, scopeDiags := decodePolicyScopeBlock(content.Blocks[0])
		diags = append(diags, scopeDiags...)
		p.Scope = scope
	default:
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  "Duplicate scope block",
			Detail:   "A policy block may have at most one scope block.",
			Subject:  content.Blocks[1].DefRange.Ptr(),
		})
		scope, scopeDiags := decodePolicyScopeBlock(content.Blocks[0])
		diags = append(diags, scopeDiags...)
		p.Scope = scope
	}

	return p, diags
}

// decodePolicyScopeBlock decodes a policy block's nested "scope" block: the
// services, types and regions lists that narrow a delete-quadrant verb's
// reach. See [LivePolicyScope].
func decodePolicyScopeBlock(block *hcl.Block) (*LivePolicyScope, hcl.Diagnostics) {
	s := &LivePolicyScope{DeclRange: block.DefRange}

	content, diags := block.Body.Content(livePolicyScopeSchema)

	for _, f := range []struct {
		name string
		val  *[]string
	}{
		{"services", &s.Services},
		{"types", &s.Types},
		{"regions", &s.Regions},
	} {
		attr, exists := content.Attributes[f.name]
		if !exists {
			continue
		}
		list, listDiags := decodeLiteralStringList(attr, f.name)
		diags = append(diags, listDiags...)
		*f.val = list
	}

	return s, diags
}

// decodeLiteralString reads attr as a required-literal-string argument,
// exactly the rule [decodeLiveBlock] applies to "estate":
// the value must be a literal (no variables or functions) and a string. label
// names the argument in the diagnostics this produces.
func decodeLiteralString(attr *hcl.Attribute, label string) (string, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	val, valDiags := attr.Expr.Value(nil)
	diags = append(diags, valDiags...)
	if valDiags.HasErrors() {
		// attr.Expr.Value(nil) already names the variable or function that
		// makes this non-literal.
		return "", diags
	}
	if val.IsNull() || !val.IsWhollyKnown() || val.Type() != cty.String {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid %s", label),
			Detail:   fmt.Sprintf("The %q argument must be a literal string.", label),
			Subject:  attr.Expr.Range().Ptr(),
		})
		return "", diags
	}
	return val.AsString(), diags
}

// decodeLiteralStringList reads attr as a required-literal list-of-strings
// argument, the same literal-only rule as [decodeLiteralString] extended to a
// list: every element must be a known, non-null string, and the list itself
// must not be built from a variable or function call. label names the
// argument in the diagnostics this produces.
func decodeLiteralStringList(attr *hcl.Attribute, label string) ([]string, hcl.Diagnostics) {
	var diags hcl.Diagnostics
	val, valDiags := attr.Expr.Value(nil)
	diags = append(diags, valDiags...)
	if valDiags.HasErrors() {
		return nil, diags
	}
	if val.IsNull() || !val.IsWhollyKnown() {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid %s", label),
			Detail:   fmt.Sprintf("The %q argument must be a literal list of strings.", label),
			Subject:  attr.Expr.Range().Ptr(),
		})
		return nil, diags
	}
	ty := val.Type()
	if !ty.IsTupleType() && !ty.IsListType() && !ty.IsSetType() {
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Invalid %s", label),
			Detail:   fmt.Sprintf("The %q argument must be a literal list of strings.", label),
			Subject:  attr.Expr.Range().Ptr(),
		})
		return nil, diags
	}
	var out []string
	for it := val.ElementIterator(); it.Next(); {
		_, ev := it.Element()
		if ev.IsNull() || !ev.IsKnown() || ev.Type() != cty.String {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  fmt.Sprintf("Invalid %s", label),
				Detail:   fmt.Sprintf("Every element of the %q argument must be a literal string.", label),
				Subject:  attr.Expr.Range().Ptr(),
			})
			continue
		}
		out = append(out, ev.AsString())
	}
	return out, diags
}

// validateRecordStorePath returns the reason a record_store "local" path may
// not be used, or "" when it is fine.
//
// Everything the local store is allowed to do to the filesystem has to be
// judged as "what may this tool write over", and the answer is: a directory
// inside the module directory, that the operator named, that is not
// somebody's record of their infrastructure. These rules were first written
// for the (since-removed, issue #109) snapshot_path argument after an audit
// used the unchecked version to destroy a real terraform.tfstate and to
// write through "../../" into a sibling project; they survive here because
// the local record directory has exactly the same reach to constrain.
//
// The rules are all lexical, because the value is required to be a literal
// string: no filesystem is consulted here, and a configuration that would do
// something destructive is refused when it is read rather than when it is
// run.
func validateRecordStorePath(raw string) string {
	// Windows separators are normalized so that one set of rules covers both
	// spellings; a configuration is meant to be portable, and "..\\victim" is
	// the same request as "../victim".
	norm := strings.ReplaceAll(raw, "\\", "/")

	if strings.HasPrefix(norm, "/") || (len(norm) >= 2 && norm[1] == ':') {
		return "The \"path\" argument must be a relative path inside the module directory. It was given an absolute path, which would let the record store write anywhere on the machine running OpenTofu; the record store is not worth that reach."
	}

	cleaned := path.Clean(norm)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "The \"path\" argument must stay inside the module directory, and this path leaves it. A record directory that can be aimed at a sibling project is a way to overwrite that project's files from this configuration."
	}
	if cleaned == "." || cleaned == "" {
		return "The \"path\" argument names a directory to write records into, and this path names the module directory itself."
	}

	base := path.Base(cleaned)
	lower := strings.ToLower(base)
	if strings.HasPrefix(lower, "terraform.tfstate") || strings.HasSuffix(lower, ".tfstate") {
		return "The \"path\" argument must not name a state file. A record store holds effect records, not state; giving it a state file's name invites a later reader - a person, a script, a different tool - to treat it as the authoritative record this configuration exists to not have. It would also overwrite a real state file that happened to be there."
	}
	if first, _, _ := strings.Cut(cleaned, "/"); first == ".terraform" {
		return "The \"path\" argument must not write inside the .terraform directory. That directory is OpenTofu's own working data, including the record of which backend a directory was initialized against, and a record store does not get to overwrite it."
	}

	return ""
}

// validateRecordStoreKeyPrefix returns the reason a record_store "s3"
// key_prefix may not be used, or "" when it is fine.
//
// The rule that matters: five literal segments beside the records'
// own must stay unreachable from an override. The receipts pattern
// (live/RECEIPTS.md) owns "tofu-receipts/<estate>/<effect>"; guided
// discovery's hint (issue #109) owns "tofu-hints/<estate>" in the same
// store - see internal/live/projection's hintNamespaceRoot, which still
// backs a live namespace today. "tofu-located", "tofu-residue" and
// "tofu-provisioned" are GitHub issues #270, #275 and #353's three
// per-instance namespaces as they existed before issue #364's envelope
// collapse folded all three (plus the record-backed namespace itself) into
// one per-instance envelope under "tofu-records/<estate>" - see
// internal/live/projection.RecordKeyPrefix and that package's own record.go
// package comment for the current shape. Nothing in internal/live/projection
// still defines a Go identifier for any of those three; they are refused
// here purely as retired literal segments, so that a store carrying old
// bytes under them (or an operator's key_prefix override colliding with one
// by name) can never be read back in as today's records. "tofu-outputs"
// (issue #349, internal/live/projection's rootOutputNamespaceRoot) is the
// sixth and is not retired - it holds the value each root-level output
// block settled on at the last apply, per-estate rather than per-instance,
// and stays its own namespace after the collapse for record.go's own stated
// reason (an output names no live object at all, so folding it into the
// per-instance envelope would buy nothing).
//
// The stakes differ across the six. A record landing in the receipts
// namespace could collide with a receipt. A record prefix equal to the hint
// namespace would make orphan discovery's listing of the record namespace
// see the hint key and try to read it as a resource record. A record prefix
// equal to any of the three retired per-instance namespaces is the worst of
// the six, because a record key with no configuration behind it is proposed
// for destruction, and a key from any of those three names either a live
// cloud object the record was never authority over (located, residue) or a
// note that a shell command failed against one (provisioned) - never
// something whose absence of configuration means "destroy this". An output
// value collision is the same failure turned up a notch: an output names no
// live object whatsoever, so a key of theirs read as a record would propose
// destroying something that never existed.
//
// Namespace safety is disjoint-by-construction for the default (the
// caller's own key prefix is always rooted at "tofu-records/<estate>" - see
// internal/live/projection.RecordKeyPrefix), but an operator-supplied
// override is checked here at the segment level, the same "/"-delimited
// hierarchy S3 key prefixes already use: a
// key_prefix whose first segment is exactly "tofu-receipts", "tofu-hints",
// "tofu-located", "tofu-residue", "tofu-provisioned" or "tofu-outputs" is
// refused, whether or not it carries a leading or trailing slash.
//
// The records' own root, "tofu-records", is the seventh and is not reserved:
// "tofu-records/<this estate>" is the default written out by hand and is no
// mistake at all. What it may not name is ANOTHER estate's records. Estate A
// with key_prefix = "tofu-records/b" writes its records to exactly the keys
// estate b writes its own to, because recordStoreKeyPrefix uses the override
// verbatim while b uses RecordKeyPrefix("b"), and the two strings are equal.
// Each run then reads the other one's inventory as its own, and a record with
// no configuration behind it is proposed for destruction. GitHub issue #1381
// measured that this was accepted. estate is the name the live block gives, or
// "" when it gives none; see [decodeRecordStoreBlock].
//
// A leading slash is refused in its own right as well, after all of those, so
// that the argument is named here rather than at the first run's first write.
func validateRecordStoreKeyPrefix(raw, estate string) string {
	norm := strings.Trim(raw, "/")
	if norm == "" {
		return "The \"key_prefix\" argument was set to an empty (or all-slashes) string. Give it a real prefix, or omit the argument entirely to use the default derived from the estate name."
	}
	first, rest, _ := strings.Cut(norm, "/")
	if first == "tofu-records" {
		// The whole root. Every estate's records live one segment under it,
		// so this estate would write into, and list, all of them.
		if rest == "" {
			return "The \"key_prefix\" argument was set to the \"tofu-records\" root itself. Every estate's records live one segment under that root, so this estate would write into and list all of them, and a record with no configuration behind it is proposed for destruction. Name this estate's own namespace (\"tofu-records/<this estate>\"), or omit the argument entirely to get it by default."
		}
		owner, _, _ := strings.Cut(rest, "/")
		switch {
		case estate == "":
			return fmt.Sprintf("The \"key_prefix\" argument was set to %q, which is inside the namespace the records of the estate named %q live in, and this configuration does not say which estate it owns, so nothing here can tell whether that is this estate or another one. Set the \"estate\" argument to the name this configuration owns, or give \"key_prefix\" a prefix outside \"tofu-records/\".", raw, owner)
		case owner != estate:
			return fmt.Sprintf("The \"key_prefix\" argument was set to %q, and the estate this configuration owns is %q. That prefix is the namespace estate %q writes its own records to, so both estates would write to one set of keys and each would read the other's records as its own inventory - and a record with no configuration behind it is proposed for destruction. Name this estate (\"tofu-records/%s\"), or give \"key_prefix\" a prefix outside \"tofu-records/\".", raw, estate, owner, estate)
		}
	}
	if first == "tofu-receipts" {
		return "The \"key_prefix\" argument must not begin with the \"tofu-receipts\" segment: that namespace belongs to the receipts pattern (live/RECEIPTS.md), and a record store's keys must stay disjoint from it so a record can never be mistaken for, or collide with, a receipt."
	}
	if first == "tofu-hints" {
		return "The \"key_prefix\" argument must not begin with the \"tofu-hints\" segment: that namespace belongs to guided discovery's hint, which lives beside the records in the same store, and a record's keys must stay disjoint from it so the listing that finds removed record-backed resources can never mistake the hint for one of them."
	}
	if first == "tofu-located" {
		return "The \"key_prefix\" argument must not begin with the \"tofu-located\" segment: that namespace holds the identities of live objects that have nowhere to carry an ownership marker (GitHub issue #270), and it is the one namespace whose keys must never be enumerable as records. A record key is read as the estate's inventory - a key with no configuration behind it is proposed for destruction - while a located key is only an answer to \"which object is this\". Overlapping the two would let a stale located key drive a cloud deletion."
	}
	if first == "tofu-residue" {
		return "The \"key_prefix\" argument must not begin with the \"tofu-residue\" segment: that namespace holds the argument values a provider's read never gives back (GitHub issue #275), for live objects the estate owns and the records have no authority over. It must stay unenumerable for the same reason \"tofu-located\" must - a record key with no configuration behind it is proposed for destruction, and a residue key is only a note about what was last sent to an object that exists."
	}
	if first == "tofu-outputs" {
		return "The \"key_prefix\" argument must not begin with the \"tofu-outputs\" segment: that namespace holds the value each root-level output block settled on at the last apply, which a live plan diffs against instead of calling every output new (GitHub issue #349). It must stay unenumerable for \"tofu-located\"'s reason - a record key with no configuration behind it is proposed for destruction, and an output value names no live object at all."
	}
	if first == "tofu-provisioned" {
		return "The \"key_prefix\" argument must not begin with the \"tofu-provisioned\" segment: that namespace holds the one bit saying a create-time provisioner failed on a live object (GitHub issue #353). It must stay unenumerable for \"tofu-located\"'s reason - a record key with no configuration behind it is proposed for destruction, and a provisioner note is only a record that a command failed against an object that exists."
	}
	// Last, so a prefix that both carries a slash and names one of the six
	// reserved namespaces still gets the reserved namespace's reason, which
	// is the more dangerous of the two.
	//
	// pkg/staterecord's validateKeyPrefix refuses a leading slash
	// at the store, for issue #688's reasons. It only sees the key the store
	// builds, though, so a key_prefix with a leading slash passed this
	// validator, survived the whole of config loading, and then failed every
	// run with an error naming a record key nobody wrote and never the
	// argument that caused it. The trim above is for the segment checks and
	// does not reach the value that is kept. GitHub issue #1383.
	if strings.HasPrefix(raw, "/") {
		return "The \"key_prefix\" argument must not begin with \"/\". Keys in a record store are store-relative: the store prepends its own configured prefix, and a leading slash here becomes an empty first segment in every object key the estate writes. Remove the leading slash (\"tofu-records/my-estate\", not \"/tofu-records/my-estate\")."
	}
	return ""
}
