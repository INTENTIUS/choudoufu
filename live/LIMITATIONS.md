# Limitations

This file is the limits wing's index. Every construct listed here has a
fixture directory under `live/e2e/limits/<name>/`, a minimal, self
contained configuration that loads and triggers exactly the behavior
described, and an assertion in `internal/live/lint/limits_test.go` that
pins that behavior today. Doc, fixture, and test are required to agree.
`TestLimitationsDocCoversDirs` fails if this file names a directory that does
not exist or omits one that does, `TestLimitsDirsMatchTable` fails if the test
table drifts from the directory tree, and `TestLimitsEnforced` /
`TestLimitsNotYetEnforced` fail if the lint rule that actually fires stops
matching what is written below. Nothing here is asserted from memory.

One enforced family is indexed elsewhere: the three receipt rules
(`RuleReceiptLeaf`, `RuleReceiptValue`, `RuleReceiptSecret`) are specified
alongside the pattern they guard in `live/RECEIPTS.md`, and have no
fixture directory here.

Two kinds of entry appear below.

- **Enforced today.** Lint (`internal/live/lint`) rejects the
  construct now, with the named rule constant.
- **Documented, not yet enforced.** The mode bans or bounds the construct,
  but no lint check exists yet (or the check lives in a different package,
  at a later phase of the run, than lint). The fixture directory loads
  clean today, and the test asserts zero issues on purpose, so that the day
  enforcement lands, the test fails loudly instead of the gap staying quiet.
  Only new enforcement is allowed to move an entry from this section to the
  one above.

The recurring justification, stated once here rather than in every entry
below, is that every banned feature exists to maintain or repair the store.
That is the test for edge cases.

Several entries below are phrased "in an estate whose root module declares
**no `record_store`**", which since choudoufu #364 names a configuration that
cannot exist. Every `live` block gets an implied local record store
(`internal/configs.impliedRecordStore`: `record_store "local"` with no path,
a `.tofu-records` directory beside the module, the way stock implies a local
state file), so declaring one is no longer a step anybody takes to reach
these constructs. Read that phrase as **no `live` block at all** wherever it
appears here: that is the one remaining configuration with no record store,
and it is what `choudoufu live-check` reads on a stock configuration nobody
has adopted. The limits-wing fixtures under `live/e2e/limits/` declare no
live block for exactly this reason, which is why they still refuse.

A third kind of entry lives further down, under "Every refusal, enumerated".
Those are generated from the registries that define the refusals rather than
written here, and they cover the refusals that never had a hand-written entry
at all. Read that section first if you are trying to find out why a
particular run was refused. Read this one if you are trying to find out
whether a construct is usable.

## Enforced today

The roster below is generated from `internal/live/lint`'s own rule table and
from the fixture tree, by `tools/limits-gen` (`just limits`). The entries
under it are hand-written and stay that way - what a construct is, why it is
banned, where to put it instead and how the refusal is enforced is prose
nobody should generate - but the index of them is not, so a rule that arrives
with no entry, or an entry whose fixture directory has been renamed out from
under it, fails the render instead of going unnoticed (GitHub issue #698).

<!-- limits-gen:begin lint-roster -->
| Rule | Summary | Severity | Documented at | Fixture |
|---|---|---|---|---|
| `arm-tag-limit` | Azure resource has no room for its ownership markers | warning | "arm-tag-limit" | `live/e2e/limits/arm-tag-limit/` |
| `aws-tag-count` | AWS resource has no room for its ownership markers | error | "aws-tag-count" | `live/e2e/limits/aws-tag-count/` |
| `child-live-config` | Live configuration in a child module is not consulted | error | "child-live-config" | `live/e2e/limits/child-live-config/` |
| `child-module` | This module call cannot be expanded under live resource markers | error | "child-module" | `live/e2e/limits/child-module/` |
| `count-index` | count.index is not available in resource arguments | error | "count-index-in-tag" | `live/e2e/limits/count-index-in-tag/` |
| `for-each-key` | for_each key is outside the marker character set | error | "foreach-invalid-key" | `live/e2e/limits/foreach-invalid-key/` |
| `gcp-estate-label` | Estate name is not a legal GCP label value | error | "gcp-estate-label" | `live/e2e/limits/gcp-estate-label/` |
| `gcp-label-count` | GCP resource has no room for its ownership markers | error | "gcp-label-count" | `live/e2e/limits/gcp-label-count/` |
| `gcp-multi-project` | GCP estate spans more than one project | warning | "gcp-multi-project" | `live/e2e/limits/gcp-multi-project/` |
| `generate-name` | Kubernetes object name is minted by the server | error | "generate-name" | `live/e2e/limits/generate-name/` |
| `ignore-changes` | Ownership markers would be ignored | error | "ignore-changes" | `live/e2e/limits/ignore-changes/` |
| `ignore-tags` | Provider ignore_tags hides the ownership markers | error | "ignore-tags" | `live/e2e/limits/ignore-tags/` |
| `logical-resource` | Logical resource is not admitted | error | "null-resource" / "terraform-data" / "local-file" / "random-password" / "time-sleep" | `live/e2e/limits/null-resource/`, `live/e2e/limits/terraform-data/`, `live/e2e/limits/local-file/`, `live/e2e/limits/random-password/`, `live/e2e/limits/time-sleep/` |
| `markerless-type` | Resource type has nowhere to write an ownership marker | error | "markerless-type" | `live/e2e/limits/markerless-type/` |
| `module-provider-block` | Provider block in a child module needs count, for_each, enabled or depends_on removed from its call chain | error | "module-provider-block" | `live/e2e/limits/module-provider-block/` |
| `module-providers` | Module provider mapping is not honoured | error | "module-providers" | `live/e2e/limits/module-providers/` |
| `moved-block` | moved blocks are not available under live resource markers | error | "moved-block" | `live/e2e/limits/moved-block/` |
| `overlong-address` | Resource address does not fit in a marker | error | "overlong-address" | `live/e2e/limits/overlong-address/` |
| `policy-overwrite-at-key` | Policy verb would let a create overwrite an unmarked object | error | "policy-overwrite-at-key" | `live/e2e/limits/policy-overwrite-at-key/` |
| `policy-scope` | Delete quadrant has no scope block | error | "policy-scope" | `live/e2e/limits/policy-scope/` |
| `policy-threshold` | Policy threshold is not a positive number | error | "policy-threshold" | `live/e2e/limits/policy-threshold/` |
| `policy-verb` | Policy verb is not valid for its quadrant | error | "policy-verb" | `live/e2e/limits/policy-verb/` |
| `provisioner` | Provisioners are not available under live resource markers | error | "local-exec" / "remote-exec" | `live/e2e/limits/local-exec/`, `live/e2e/limits/remote-exec/` |
| `receipt-leaf` | Nothing may reference a receipt's attributes | error | live/RECEIPTS.md, "Guard 4. The leaf rule" | none |
| `receipt-secret` | Receipt inputs reference secrets by pointer, never by value | error | live/RECEIPTS.md, "Secrets discipline" | none |
| `receipt-value` | A receipt's value is a hash or a constant, and its type is never SecureString | error | live/RECEIPTS.md, "Guard 2. Hash-only values, and never SecureString" | none |
| `retry` | Retry setting is not one this fork's schema defines | error | "retry" | `live/e2e/limits/retry/` |
| `state-backend` | State backends are not available under live resource markers | warning | "backend-block" / "cloud-block" | `live/e2e/limits/backend-block/`, `live/e2e/limits/cloud-block/` |
| `strict-marker-repair` | Marker repair setting is not one this build implements | error | "strict-marker-repair" | `live/e2e/limits/strict-marker-repair/` |
| `strict-markers` | Markers selection cannot be read as a selection | error | "strict-markers" | `live/e2e/limits/strict-markers/` |
| `strict-markers-unrecordable` | Markers selection reaches a type no record can identify | error | "strict-markers-unrecordable" | `live/e2e/limits/strict-markers-unrecordable/` |
| `strict-no-source-create` | No-source-create setting is not one this fork's schema defines | error | "strict-no-source-create" | `live/e2e/limits/strict-no-source-create/` |
| `strict-provider-change` | Provider-change setting is not one this fork's schema defines | error | "strict-provider-change" | `live/e2e/limits/strict-provider-change/` |
| `strict-secrets` | Secrets setting is not one this fork's schema defines | error | "strict-secrets" | `live/e2e/limits/strict-secrets/` |
| `strict-secrets-ssm` | Secrets in SSM is not configured as it has to be | error | "strict-secrets-ssm" | `live/e2e/limits/strict-secrets-ssm/` |
| `unadmitted-type` | Resource type is outside the live-markers subset | error | "unadmitted-type" | `live/e2e/limits/unadmitted-type/` |
| `undeclared-provider-alias` | Provider configuration is not declared | error | "undeclared-provider-alias" | `live/e2e/limits/undeclared-provider-alias/` |

**37 lint rules**, from `internal/live/lint`'s own rule table. The entries below this table are hand-written and stay that way - a rule's Construct / Why banned / Forwarding address / Enforcement treatment is prose nobody should generate - but the roster of them is not, so a rule added with no entry, or an entry whose fixture directory was renamed, fails `just limits` rather than sitting here unnoticed. **Fixture** is `live/e2e/limits/<heading>/` for each heading the rule cites in this document, checked to exist when this table was rendered; 34 of the 37 rules have one. The remaining 3 cite `live/RECEIPTS.md`, which specifies them alongside the pattern they guard and has no fixture directory here. **Documented at** drops this document's own filename, so a bare quoted heading is a section below. **Severity** is read the way "Every refusal, enumerated" reads it: `error` unless marked `warning`.
<!-- limits-gen:end lint-roster -->

### local-exec

**Construct.** `provisioner "local-exec"` on a resource, in an estate whose
root module declares **no `record_store`**.

**Not banned outright any more (GitHub issue #353).** Declare a
`record_store` in the `live` block and `local-exec`, `remote-exec` and
`file` all run exactly as they do under stock OpenTofu. The three are
admitted together because the predicate that admits them - "does this
instance have somewhere to carry a tainted bit" - has nothing in it that
could tell one provisioner type from another.

**Why the refusal still fires without one.** Stock keeps exactly one piece
of memory about a provisioner: when a create-time provisioner fails, the
resource's state object is marked tainted, and the next plan replaces it,
which re-runs the provisioner. A live-marker-tracked resource has no state
entry to hold that bit, and `internal/live/stamp` writes the ownership
markers *before* the create request goes out - so a marked live object says
nothing about whether its provisioner ran. Without somewhere to keep the
bit, a failed provisioner would leave a fully-marked, live, unprovisioned
object that every later plan reads back as healthy: a silent under-run. The
`record_store` is that somewhere (`tofu-provisioned/<estate>`, one bit per
instance, point-lookup only and never enumerated - see
`internal/live/projection/provisioned.go`).

Note what is *not* stored: nothing about the provisioner's content. Stock
has no memory of what the command was and never re-runs a provisioner
because its command changed, so neither does this. Changing a
`local-exec`'s `command` between runs produces an empty plan, exactly as it
does under stock.

The destroy-time case (`when = destroy`) needs no storage at all and is
admitted by the same gate for a different reason: stock only runs a
destroy-time provisioner when it is also calling the provider's delete,
strictly before it, so on failure the delete never happens and the live
object survives *with its marker intact*. The marker's continued existence
already is the "still needs destroying" signal, and the next plan
re-proposes the destroy and re-runs the provisioner.

**Forwarding address** (when no `record_store` is wanted). The lifecycle
layer. Run it in Ops/CI, outside the plan/apply cycle, where a real
execution log can say whether it happened.

**Enforcement.** `RuleProvisioner`, `internal/live/lint/lint.go`
(`checkProvisioners`), which returns early when a `record_store` is
declared. Fixture at `live/e2e/limits/local-exec/`, which declares no `live`
block and is therefore still refused. The admitted half is exercised by
`TestProvisionerAdmittedWithARecordStore`
(`internal/live/lint/provisioner_test.go`) and end to end by
`live/e2e/provisioner-taint/run.sh`.

### remote-exec

**Construct.** `provisioner "remote-exec"` plus the `connection` block that
configures it, in an estate whose root module declares **no
`record_store`**.

**Why refused.** Identical to `local-exec` above, and admitted by the same
declaration - the previous wording here ("same as local-exec, no stored
record") was true only while there was no store to put a record in. The
connection block only exists to reach a provisioner, so it is rejected in
its own right rather than tolerated once the provisioner using it is gone,
and it is admitted alongside them for the same reason.

**Forwarding address.** The lifecycle layer, Ops/CI, same as local-exec.

**Enforcement.** `RuleProvisioner` (fires twice, once for the provisioner
and once for the connection block). Fixture at
`live/e2e/limits/remote-exec/`, which declares no `live` block and is
therefore still refused.

#### Logical resources: a three-way classification (GitHub issue #73)

`internal/live/lint`'s per-type table (`ClassifyLogicalType`, over the
generated `logical_type_generated.go`) replaces the old family-prefix-only
refusal with a policy-grade classification, one of three.

The table is derived, not written. `tools/row-gen -logical-schemas` reads
every managed resource type of the five logical providers plus the built-in
one straight from their `GetProviderSchema` responses into
`live/logical-schemas.json`, and `-emit` classifies from it: a live
(non-deprecated) sensitive attribute anywhere in a store-only provider's type
means SECRET_REFUSED, none means RECORD_ADMITTED. The same rule over the same
artifact derives `internal/live/identity`'s `RecordBacked` rows, so lint's
RECORD_ADMITTED set and identity's `RecordBacked` set are the same set by
construction. They were once maintained separately and diverged - identity
held records for four `random_*` types lint refused outright, so a
configuration with a `record_store` was told its type could never work.

- **RECORD_ADMITTED** - `null_resource`, `terraform_data`, `time_static`,
  `time_offset`, `time_rotating`, `time_sleep`, `random_id`, `random_pet`,
  `random_shuffle`, `random_integer`, `random_string`, `random_uuid`,
  `random_uuid4` and `random_uuid7`. No attribute of any of them is marked
  sensitive by its provider, measured over every attribute of every block
  including nested ones (see `logical_type_generated.go` for the per-type
  evidence). **Conditionally admitted as of #73's projection
  work:** admitted for any configuration with a `live` block, since #364
  gives one that declares no `record_store` an implied local store; refused
  only where there is no `live` block at all. The record store's key
  namespace is the "no persisted micro-state" limit closing, not a
  reinterpretation of what these types are. A `record_store` block backs
  the type's whole identity with a persisted record instead of a cloud
  observation (`pkg/staterecord`, local and S3 backends). See
  the site's reference page (https://intentius.io/choudoufu/docs/use/reference/)
  for the `record_store` block's config surface. Without
  a store, the refusal Detail names this class and cites #73 exactly as it
  always has.
- **SECRET_REFUSED** - `random_password`, `random_bytes`, the `tls_`
  family (`tls_private_key`, `tls_self_signed_cert`,
  `tls_locally_signed_cert`, `tls_cert_request`, and any future `tls_`
  addition by default), and `local_sensitive_file`. Each generates, or
  requires as an argument, secret material, so the persisted micro-state
  record holding its whole prior state would hold that material too.

  That is a measurement, and since GitHub issue #365 slice 3 what a run does
  about it is the strict block's `secrets` setting. Under the default,
  `"store"`, such a type is admitted wherever a `live` block is present, on
  the estate's record store like any other record-backed type and with no
  `record_store` block needed
  - as its `StoredClass`, which is the class it would carry if nothing in its
  schema were sensitive - and the record holds the value the way a stock
  OpenTofu state file holds it. Under `"refuse"` it is refused exactly as it
  always was, at lint, at `internal/live/identity`'s resolver, and at a
  migration's record seed. See "strict-secrets".

  A member reached by the `tls_` FAMILY DEFAULT rather than by a measured row
  is refused under both settings, and that is a rule about measurement rather
  than about secrets: nothing has read such a type's schema, so nothing can
  say what a record would hold.
  `local_sensitive_file` is a derived row like every other since #314; it
  used to carry a hand-written exact-match verdict in `ClassifyLogicalType`
  because `hashicorp/local` contributed no rows at all, and the derivation
  now reaches it from the schema directly - `content` and `content_base64`
  are `(String, Sensitive)` and neither is deprecated.
- **EXTERNAL_ADMITTED** - `local_file`, and nothing else today. Admitted
  under a `record_store` exactly as RECORD_ADMITTED is, resolving through
  the same record-backed projection path, and separated from it by one
  thing: the record holds the resource's prior state but does not bound
  what it AFFECTS. `hashicorp/local` is the one measured provider whose
  `store_only` is false, because its resources write a real file onto the
  machine that ran apply, and an argument of the resource's own
  (`filename`) names that file. So two instances at distinct addresses hold
  two distinct records and can still collide on one path - measured under
  stock OpenTofu, `count = 4` with a filename built from `count.index % 2`
  never converges - and lint's `count.index` walk keeps running over this
  type's arguments where a RECORD_ADMITTED type's walk is skipped.
  `TestLocalFileKeepsItsCountIndexCheck` pins that, unchanged, across the
  admission.

  Worth knowing before assuming the `filename` is an identity: it is not an
  import identity, because `hashicorp/local` 2.9.0 implements no import for
  `local_file` at all (`tofu import local_file.f <path>` answers "Resource
  Import Not Implemented"), which is why the record is the only carrier
  that can bring an instance's prior state back and why the rendered
  identity for this class is deliberately empty.

  This is the one admitted class whose record holds an attribute the
  provider marks sensitive: `local_file.content` is `(String, Sensitive)`,
  and the SECRET_REFUSED rule above cannot reach it because that rule reads
  `store_only` providers and `hashicorp/local` is not one. The record
  carries that value, and since 2026-08-20 it also carries the FACT that it
  was sensitive - `recordPayload.SensitiveAttrs`, encoded the way a state
  file encodes `sensitive_attributes`. That is not extra secret material,
  it is an attribute path; what it buys is that a replan's "before" side is
  marked the same way its "after" side is. `live-plan` runs with
  SkipRefresh, so the record's own marks are the only marks the before side
  ever has, and without them every migrated estate holding such an attribute
  proposed a sensitivity-only in-place update forever, annotated by
  OpenTofu's own renderer with "The value is unchanged".
- **OTHER_REFUSED** - now reached only by a logical-family member released
  since the last `-logical-schemas` run. It is the safe default for a type
  the derivation has never measured, not a verdict, and re-running
  `-logical-schemas` is what resolves it. `local_file` was its last named
  holder and left in #314.

### null-resource

**Construct.** `null_resource` with a `triggers` map.

**Why banned (without a record store).** A `null_resource` has no existence
outside the record kept of it, and `triggers` is state used to decide when
to re-run something attached to it. That record is the store.
Logical-resource family, per "Banned, and why".

**Admitted with a record store.** Classified `RECORD_ADMITTED` (see above):
once the `live` block configures a `record_store`, `null_resource` runs
through the stock provider lifecycle against prior state hydrated from and
persisted to the store (`internal/live/projection`'s hydration and
write-back). No new syntax at the resource block itself, just the same
`null_resource` block that used to be refused now plans and applies.

**Forwarding address (no record store).** The receipts pattern. A
declared, leaf resource whose value is a hash of inputs, read back to
decide whether an effect needs to re-run, without any of `null_resource`'s
implicit re-trigger machinery. Documented in `live/RECEIPTS.md`.

**Enforcement.** `RuleLogicalResource`, classified `RECORD_ADMITTED`
(`internal/live/lint/logical_type.go`, `ClassifyLogicalType`), gated on
`record_store` being absent. Fixture at `live/e2e/limits/null-resource/`
(no `live` block, so no store, still refused). The admitted path is exercised by
`live/e2e/record-store/`.

### terraform-data

**Construct.** `terraform_data`.

**Why banned (without a record store).** The same logical-resource story as
`null_resource`: its `id` and `output` are minted once and remembered, not
observed from anything live. Logical-resource family. It shares no
type-name prefix with `null_resource` or any other logical type, so before
this table it was missing from the admission code's prefix list entirely
(GitHub issue #73's audit finding) and fell through to the generic "not in
the v0 admission table" refusal (`unadmitted-type`) instead of this one. It
is admitted to `internal/live/lint/logical_type.go`'s per-type table by
exact type name rather than by a shared prefix, which is what closes that
gap.

**Admitted with a record store.** Same as `null_resource`: classified
`RECORD_ADMITTED`, and once a `record_store` is configured it runs through
the stock provider lifecycle with prior state hydrated from and persisted
to the store. `triggers_replace` is graph-internal plumbing either way -
see `live/RECEIPTS.md`'s boundary section for why it stays out of the
receipts pattern even once `terraform_data` itself is admitted.

**Forwarding address (no record store).** Same as `null_resource`: the
receipts pattern.

**Enforcement.** `RuleLogicalResource`, classified `RECORD_ADMITTED`
(`internal/live/lint/logical_type.go`, `ClassifyLogicalType`), gated on
`record_store` being absent. Fixture at `live/e2e/limits/terraform-data/`
(no `live` block, so no store, still refused). The admitted path is exercised by
`live/e2e/record-store/`.

### local-file

**Construct.** `local_file`.

**Why it was banned, and what changed.** This section used to say "the
file's content is generated once and stored in state, and there is no live
system to read it back from on the next run." The second half was never
true - the local filesystem is holding it, and `hashicorp/local`'s own
refresh reads it back - and saying it to an author's face is what issue
#314 finally cost. The real obstacle was that neither of lint's two
verdicts fitted: RECORD_ADMITTED would have silenced a real safety check,
and OTHER_REFUSED said something false.

**Admitted with a record store.** Classified `EXTERNAL_ADMITTED` (see the
class list above), so once a `record_store` is configured it runs through
the stock provider lifecycle with prior state hydrated from and persisted
to the store, the same as `null_resource`. The record is genuinely the only
carrier available: `hashicorp/local` 2.9.0 implements no import for this
type, so nothing can reconstruct an instance from the file it wrote.

What the store does NOT do is make two instances interchangeable. The
`filename` argument names a real file, so `count.index` stays refused
inside this resource's arguments where a RECORD_ADMITTED type's walk is
skipped - a configuration stock OpenTofu itself never converges.

**Forwarding address (no record store).** A build artifact. Render it as a
build step (CI, a Makefile, a chant task) that produces the file on disk
before OpenTofu runs, not as a resource OpenTofu tracks.

**Enforcement.** `RuleLogicalResource`, classified `EXTERNAL_ADMITTED` (see
above. See `internal/live/lint/logical_type.go`, `ClassifyLogicalType`),
gated on `record_store` being absent. Fixture at
`live/e2e/limits/local-file/` (no `live` block, so no store, still refused).

### local-sensitive-file

**Construct.** `local_sensitive_file`.

**Construct, restated since GitHub issue #365 slice 3.** This is a
*setting*, not a ban. hashicorp/local's own docs mark this resource's
content-carrying arguments sensitive - "The arguments accepted by this
resource are marked as sensitive," and its schema marks `content` and
`content_base64` `(String, Sensitive)`, neither deprecated, unlike
`local_file`'s sole sensitive field - so the persisted micro-state record
holding this type's whole object value would hold that content. Stock
OpenTofu's state file holds it too, which is why the default is to keep it:
under `strict { secrets = "store" }` this type is admitted wherever a `live`
block is present, exactly as `local_file` is. Under
`strict { secrets = "refuse" }` it is refused, and that refusal is what this
entry's fixture exercises. See "strict-secrets".

**Why bounded at all.** The record store is not a secret manager. It is
namespaced per estate and under IAM, and the value is held in clear with its
sensitivity marks beside it - the same posture a stock state file has, and
no better. An estate that must not hold secret material at all is what the
setting is for.

**Forwarding address.** Add a `live` block - that alone is the whole step,
since the implied local store is enough - or, if the estate should hold no
secret material, set `strict { secrets = "refuse" }` and take the
secret-store Op: generate and store the secret in a secret manager outside
OpenTofu's model, and have configuration reference it by ARN/path, never by
value. A `record_store` block chooses where the records go, not whether the
type is admitted.

**Enforcement.** `RuleLogicalResource`, classified `SECRET_REFUSED` with a
`StoredClass` of `EXTERNAL_ADMITTED` (`internal/live/lint/logical_type.go`,
`ClassifyLogicalType` and `admitsUnder`), and the same question re-asked at
the layer that acts by `internal/live/identity`'s resolver, against
`TypeIdentity.SecretMaterial`. Fixture at
`live/e2e/limits/local-sensitive-file/`, which declares no `live` block at
all and so has no store under either setting, and is refused under both.

### random-password

**Construct.** `random_password`.

**Construct, restated since GitHub issue #365 slice 3.** This is a
*setting*, not a ban. The generated value only exists because something
remembered it, and no live system can regenerate it - a random value has no
live twin. What remembers it on stock OpenTofu is the state file, in clear;
what remembers it here is the estate's record store, which is where this
fork keeps everything a state file would. So under
`strict { secrets = "store" }`, the default, `random_password` is admitted
wherever a `live` block is present, exactly like its `RECORD_ADMITTED`
neighbours and with no `record_store` block needed; under
`strict { secrets = "refuse" }` it is refused, which is
what this entry's fixture exercises. The same applies to `random_bytes` and
the whole `tls_*` family. See "strict-secrets".

The previous wording said this type was "refused permanently, with no
record-store forwarding address ... because configuring a `record_store`
does nothing for this type, by design". That was the reading slice 3
retracted: it refused a configuration stock OpenTofu runs, which is
`HANDOFF.md`'s first difference row.

**Why bounded at all.** The record store is not a secret manager - see
"local-sensitive-file" just above for the same paragraph.

**Forwarding address.** Add a `live` block - the implied local store is
enough, and no `record_store` block is needed - or set
`strict { secrets = "refuse" }` and take the secret-store Op: generate and
store the secret in a secret manager (outside OpenTofu's model entirely),
and have configuration reference it by ARN/path, never by value.

**Enforcement.** `RuleLogicalResource`, classified `SECRET_REFUSED` with a
`StoredClass` of `RECORD_ADMITTED` (`internal/live/lint/logical_type.go`,
`ClassifyLogicalType` and `admitsUnder`), and the same question re-asked at
the layer that acts by `internal/live/identity`'s resolver, against
`TypeIdentity.SecretMaterial`. Fixture at
`live/e2e/limits/random-password/`, which declares no `live` block at all and
so has no store under either setting, and is refused under both.

**The same problem returns, permanently, wherever ANY `random_*` resource's
generated attribute is built into a sibling's identity.** This is not the
`random_password` case above by another name; it is the same architectural
fact reached through a second door. `random_pet`, `random_id`,
`random_shuffle`, `random_integer` and the rest of the `random_*` family are
`RECORD_ADMITTED` (see "Logical resources: a three-way classification"
above) because none of them generates secret material - configured with a
`record_store`, they run through the stock provider lifecycle just fine on
their own. But a value one of them generates still only exists because it
was generated once and remembered; nothing in the live cloud can be read
back to reproduce it. Ordinarily that is fine, because nothing downstream
needs to reproduce it. It stops being fine the moment another resource's
identity-bearing argument is BUILT from that value - `bucket =
"${random_pet.suffix.id}-image-layers"` is a real example, not a
constructed one (`k8s-io/infra/aws/terraform/registry-sandbox-k8s-io-image-layers`,
`s3-origin.tf`) - because then the sibling's own cloud identity depends on a
value a fresh run cannot regenerate, exactly `random_password`'s problem,
now on the consuming resource rather than the generating one.

**Where it surfaces.** Not a new refusal: the identity pass already refuses
this, because a `random_*` type carries no identity-bearing attribute for a
reference to resolve against. The sibling resource's identity argument (here,
`aws_s3_bucket.bucket`'s `bucket` attribute) is refused as "Not an identity
attribute" at its own site, and every resource whose identity is built from
*that* resource's then cascades to "Unresolvable identity" - the same
one-raise-site cascade #178's "unresolvable identity" scoping traced for
every other root cause on this rule. registry-sandbox-k8s-io-image-layers is
the worked example: 1 site raises "Not an identity attribute" directly on
`random_pet.bucket.id`'s use in the bucket name, and 11 more cascade from it
as "Unresolvable identity" - the estate's whole language-blocked count, net
of its unrelated `logical-resource` and `state-backend` findings.

**Forwarding address.** None, and none is coming: the fix is in the
configuration, not in this fork. Generate the value once, outside OpenTofu's
model (a secret-store Op, a fixed literal chosen by a human, or a value
compiled into the pipeline that provisions the estate), and have the
sibling's identity argument reference that fixed value instead of a
`random_*` resource's attribute. `random_*` resources remain fully usable
for what they were before this ever mattered - a suffix on a scratch
resource nothing else's identity depends on - which is why the type stays
`RECORD_ADMITTED` rather than moving to `SECRET_REFUSED`: the limitation is
in how the VALUE is used, not in the type itself.

**Enforcement.** No dedicated rule - the identity pass's ordinary "Not an
identity attribute" / "Unresolvable identity" refusals
(`internal/live/identity`), permanent for the same reason `random_password`
above is permanent. See "Not an identity attribute" and "Unresolvable
identity" in "Every refusal, enumerated" for the catalog entries.

### time-sleep

**Construct.** `time_sleep`.

**Why banned (without a record store).** A `time_*` resource's entire value
is "did this already happen, and when", a question only a stored record
answers. Logical-resource family.

**Admitted with a record store.** Classified `RECORD_ADMITTED` (see above):
`time_sleep` and the rest of the `time_*` family (`time_static`,
`time_offset`, `time_rotating`) run through the stock provider lifecycle
once a `record_store` is configured, the timestamp persisted to and read
back from the store rather than a state file.

**Forwarding address (no record store).** Scheduling in the lifecycle
layer. Sequence the delay in Ops/CI (a wait step, a dependency on an
external readiness check), not as a resource in the graph.

**Enforcement.** `RuleLogicalResource`, classified `RECORD_ADMITTED`
(`internal/live/lint/logical_type.go`, `ClassifyLogicalType`), gated on
`record_store` being absent. Fixture at `live/e2e/limits/time-sleep/`
(no `live` block, so no store, still refused). The admitted path is exercised by
`live/e2e/record-store/`.

### moved-block

**Construct.** A `moved` block whose endpoints describe a move an ownership
marker cannot follow. Most `moved` blocks are not this: they are carried, and
reported by nobody.

**What is carried.** A `moved` block relocates a state entry so that the object
recorded at the old address is planned as the resource declared at the new one.
Here that record is the resource's own `tofu-address` tag, so the same
statement reads as "a live resource carrying the old address is the object the
new address names". `internal/live/discovery` indexes the live resource's
marker under both addresses, the instance binds to the address that declares it
now, and the ordinary tags diff rewrites the tag to the new address in place.
Nothing needs deleting and no separate command is involved. That is what makes
the `moved` blocks published modules ship permanently work: `terraform-aws-modules`
writes them under a `Migrations: vX -> vY` header, and a consumer of a pinned
module cannot delete upstream source. Once the tag has been rewritten the block
is simply a no-op on every later run, because the old address matches nothing.

Resource renames, root-to-module refactors, cross-module moves, module renames,
chains of two or more statements, and destinations expanded with `count` - a
resource's own, or (issue #330) a module call's - all carry. The resource case
matters more than it sounds: `count = var.create ? 1 : 0` is how every
`terraform-aws-modules` resource is written, so it is what most shipped `moved`
blocks land on.

**Why the rest are banned.** Two shapes cannot be aliased safely, and the
danger is one-directional - a block admitted but not aliased leaves the live
resource reading as an orphan at the old address (the plan proposes destroying
it) while the new address reads as absent (the plan proposes creating it), which
is one cloud object and two wrong beliefs:

- The address it moves *from* is still declared. Nothing is vacated, so the live
  resource stays bound to the old address and the destination is created fresh -
  the opposite assignment to stock's, over two objects a later change could tell
  apart. Stock refuses this too, as "Moved object still exists".
- The two endpoints name different resource types. A marker names the type of
  the resource it is written on, so an alias across types could never match.

An endpoint passing through a `count`-expanded *module* instance used to be a
third banned shape, `internal/live/moved`'s own refusal and not shared with
`choudoufu live-mv`. Issue #317 found that `live-mv`'s copy of this reasoning
was citing a premise issue #195 had already retired for a plain scalar module
`count` (see "child-module" below), and admitted the rename once lint's own
`RuleChildModule` has already proven the step static - but left `moved`'s
copy for a separate read, since its mechanism (structural statement matching)
differs from a two-address rename. Issue #330 did that read: `Honourable` is
not downstream of a separate command step the way `live-mv`'s check is, it
*is* one of lint's own rules (`RuleMovedBlock`, `checkMovedBlocks`), invoked
from the same `checkConfig` walk that runs `RuleChildModule`
(`checkChildModules`) over the same module immediately before it. Both are
fatal and both feed the one `[]Issue` slice every gated caller inspects
together, so a module call unsafe enough to matter - non-static count, or a
count.index leak into its own arguments - never produces a clean lint result
regardless of what `Honourable` decides, and a moved block through a module
that *is* safe was refused for nothing. Admitted since #330.

**Forwarding address.** `choudoufu live-mv <old-address> <new-address>`, the
marker rewrite that plays the same role by editing the live resource's
`tofu-address` tag directly (`live/MARKERS.md`, "The rename rule").

**Enforcement.** `RuleMovedBlock`, `internal/live/lint/lint.go`
(`checkMovedBlocks`), over the predicate in `internal/live/moved`
(`Honourable`) that `internal/live/discovery` builds its alias index from - one
predicate, so lint cannot admit a shape discovery does not alias. Fixture at
`live/e2e/limits/moved-block/`.

### child-module

**Construct.** A `module` block, at any depth, expanded with a `count` that
is not statically evaluable or whose own arguments read `count.index` in a
shape that cannot be proven to render a distinct value per instance, or
expanded with `for_each` whose keys cannot be enumerated from configuration
alone. A static module call, a statically-evaluable `count` module call
whose own arguments read `count.index` only in a provably injective shape
(a bare `count.index`, a template, an arithmetic offset), and a `for_each`
module call whose keys *can* be enumerated, are not this limitation: see
below.

**Why banned.** `for_each` on a module block is refused only when this pass
cannot compute its keys before anything is read from the cloud: an instance
key becomes part of every address inside the module, and an address that is
not knowable yet cannot become part of a marker yet either, the same reason
a resource's own non-static `for_each` is refused (by identity resolution,
not lint; see below). `count` on a module block is refused in two narrower
cases (issue #195, which reversed the earlier unconditional ban): a count
expression this pass cannot statically evaluate, and a statically-evaluable
count whose own arguments read `count.index` in a shape this pass cannot
prove injective - the same hazard `RuleCountIndex` guards a resource's own
body against (issue #192, see `count-index-in-tag` below), applied to a
module call's arguments instead, but without the value-level rendering
`count-index-in-tag` can also consult: a module call's own arguments are
never rendered against real instance values, so an index into a sibling's
collection is refused here even where the values would in fact differ. A
plain, static integer count that never leaks an unprovable `count.index`
use into the call's own arguments is not positionally fragile:
`module.name[i]` is exactly as stable an address as `resource.name[i]`, and
shrinking count only ever retires the highest index, never renumbers a
survivor, which is why that shape is admitted rather than refused
permanently.

**A static module call is admitted.** As of issue #59, phase 2 ("59b"), the
five packages downstream of lint (`identity`, `discovery`, `stamp`,
`projection`, `mv` - traverse `cfg.Children` recursively, and a resource
inside a static module binds by its module-qualified address
(`module.a.module.b.aws_x.y`) exactly as soundly as a root resource binds by
its own. `RuleChildModule` reports nothing for a module call that sets
neither `count` nor `for_each`. A `provider` block declared inside that
module is a separate question, policed by `RuleModuleProviderBlock` (see
the `module-provider-block` entry under "Documented, not yet enforced"):
since issue #201 it is admitted and honoured, not refused, when (as here)
no call in the chain reaching it uses `count`, `for_each`, `enabled` or
`depends_on`.

Calling one module *source* more than once - `./impl` once per domain, the
ordinary way a configuration is factored - is admitted too, and until issue
#280 that admission was wrong in a way nothing here reported. Seven calls of
one source are parsed once, because the HCL parser caches a file by its
name, so all seven reached one syntax tree; the stamping pass wrote a
literal `tofu-address` into it once per call and the last call's address was
the one all seven live objects carried. The apply reported success and the
next run was a hard "Two live resources claiming one address". Each call now
gets its own copy of the nodes stamping mutates
(`internal/live/stamp/sharedbody.go`), and a body two resources somehow
still share is refused rather than stamped. Crossed against an emulator at
`live/e2e/repeated-module/`.

**A statically-evaluable `count` module call with no unprovable `count.index`
use is admitted.** As of issue #195, a module call's `count` is evaluated
the same way a resource's own `count` is: a literal, or an expression built
from variables, locals, `path` and `terraform` values. When the expression
is statically evaluable and every `count.index` read in the call's own
arguments is provably injective - a bare `count.index`, a template, an
arithmetic offset - `RuleChildModule` reports nothing, and the five
packages traverse each instance - `module.app[0].aws_x.y` binds exactly as
soundly as `module.app.aws_x.y` does. A `count` this pass cannot evaluate
at all is refused as non-static; a statically-evaluable `count` whose own
arguments read `count.index` in an unprovable shape - typically an index
into a sibling resource's own count-expanded collection - is refused,
worded like a resource's own `count.index`-into-identity refusal.

**A statically-keyed `for_each` module call is admitted.** As of issue #59,
phase 3 ("59c"), a module call's `for_each` is evaluated the same way a
resource's own `for_each` is: a literal collection, or one built from
variables, locals, `path` and `terraform` values. When every key is
knowable that way, `RuleChildModule` reports nothing, and the five packages
traverse each instance - `module.app["prod"].aws_x.y` binds exactly as
soundly as `module.app.aws_x.y` does. Two further, separate rules apply to
a module call this one admits, mirroring the rules a resource's own
`for_each` is already held to: `RuleForEachKey` rejects an individual key
that cannot survive the trip through a `tofu-address` marker (a `.` or a
`:`, or anything outside the AWS tag-value character set), and
`RuleOverlongAddress` rejects an expanded instance whose escaped address
does not fit in a 256-character tag value. A `for_each` this pass cannot
evaluate at all, meaning a reference to a resource, a data source, or
anything else outside the static scope, is refused by `RuleChildModule` itself,
worded like a resource's own non-static `for_each` refusal.

**Forwarding address.** For a non-statically-evaluable `count`, or a
`for_each` module whose keys are not statically knowable: move the
module's resources into the root module, or give the module an estate of
its own, with its own directory, its own `live` block, and its own
`estate` name. Two estates are two independent runs, which is the
separation an expanded child module is standing in for. (Two estates can
also be applied in one run, when a root with no live block of its own calls
each estate's directory as a module; see "A composed run" under Behavioral
limits.) Rewriting the
`count` or `for_each` expression to a literal or a value derived from
variables, locals, `path` or `terraform` is the other way out, the same as
it is for a resource's own `count` or `for_each`. For a statically-
evaluable `count` whose own arguments read `count.index` in an unprovable
shape: replace `count.index` with a value that does not depend on the
instance's position, or move the collection lookup inside the module,
where it is checked against real values.

**Enforcement.** `RuleChildModule`, `internal/live/lint/child_module.go`
(`checkChildModules`, detail text chosen by `childModuleDetail`, which
reports nothing for a static call, a statically-evaluable `count` call with
no unprovable `count.index` use, or a statically-keyed `for_each` call).
The `count.index` check is `moduleCallHasCountIndex`, the module-call
analogue of
`checkCountIndex`'s own body walk. The `for_each` key evaluation itself is
`identity.ChildModuleKeys` (`internal/live/identity/modulepath.go`), shared
with `resolve.go`'s own module walk so that lint's admission verdict and
identity resolution's traversal never disagree about which keys a module
call expands to. Fixture at `live/e2e/limits/child-module/`, which is a
tree rather than a single file and needs `choudoufu get` before the rule
can be reached, since an uninstalled module block is refused while the
configuration is still being loaded, earlier than any marker code runs.
The fixture carries five module calls: a static call ("network",
admitted), a statically-keyed `for_each` call ("keyed-static", admitted), a
statically-evaluable `count` call with no `count.index` leak ("counted",
admitted), a statically-evaluable `count` call whose own arguments do read
`count.index` ("counted-leaking", refused for the leak), and a `for_each`
call whose keys reference another resource ("keyed", refused as
non-static), so one load proves all three admitted forms pass clean while
the two refused forms each fail for their own named reason.

### backend-block

**Construct.** `terraform { backend "..." { } }`.

**Why a warning, not a refusal.** A backend configures where authoritative
state is stored and locked. Under markers the live system is that store, and
concurrent writes to a record are settled by conditional write - so the
block is simply not read: no file under `internal/live` consults
`mod.Backend`, and `internal/command/live_plan.go`'s design note explains why
avoiding the backend, rather than stubbing it, is what makes "no state was
read or written" structural. GitHub issue #214 demoted this from a fatal
finding once the corpus showed it was the sole thing blocking every estate on
the onboarding ladder's upper rungs, and leaving the block in place carries
no risk to *this* run: it configures nothing this run touches.

**Beside a `live` block.** A `backend` block next to a `live` block is
accepted and ignored with a warning ("Backend configuration ignored under live
resource markers"), not refused (GitHub issue #2213, which supersedes the
refusal ruled on #1170). That covers Terragrunt's `remote_state`/`generate`
`backend.tf` and Atmos's `backend.tf.json`, which are rewritten on every run
and so cannot be deleted. `Module.ignoreStateStoreUnderLive`
(`internal/configs/module.go`) drops the block after primary and override
files are merged, so no later reader sees it. A composed root's own backend
block is ignored the same way, with the warning raised on `init` from
`liveBackendGuard`. With a live block there is no backend, so `init
-reconfigure` (Atmos passes it by default) is accepted as a no-op with a
one-line warning; `init -migrate-state` (and `-force-copy`) is still refused,
since moving a previous backend's state into a directory with no state is the
leak the refusal exists for. This lint warning therefore fires only on a module
with no `live` block, and on a child module.

The ignored block is not wasted: an apply publishes the estate's outputs to
the location it names, so `terraform_remote_state` and Atmos
`!terraform.state` keep reading the estate (GitHub issue #2213;
`live/OUTPUTS.md`, "Outputs published to the backend"). `Module.IgnoredBackend`
keeps the dropped block for that. A backend configured only by `init
-backend-config` flags (a bare `backend "s3" {}`) is not known to the apply, so
nothing is published and the apply warns. A composed root publishes nothing.

With no `record_store` block, an ignored `s3`, `gcs` or `azurerm` backend is
also where the records go, under `tofu-records/<estate>/`, and `live-import`
reads the old state through it, so a migration needs no `state pull` and the
block should never be deleted (GitHub issue #2293; [`STORAGE.md`](STORAGE.md)).

**Enforcement.** `RuleStateBackend`, `internal/live/lint/lint.go`
(`checkStateBackends`), warning severity (`Rule.Severity`,
`internal/live/lint/issue.go`). Fixture at `live/e2e/limits/backend-block/`.

### cloud-block

**Construct.** `terraform { cloud { } }`.

**Why a warning, not a refusal.** A remote state backend under another name,
with remote locking attached. The same story as `backend-block` by a
different syntax, including the demotion: GitHub issue #214.

**Forwarding address.** The same story as `backend-block`, again: beside a
`live` block the `cloud` block is ignored with a warning, not refused (GitHub
issue #2213), and it can stay. It names no bucket, so the records need a
`record_store` block.

**Enforcement.** `RuleStateBackend`, the same rule as `backend-block`, same
warning severity. The two fixtures exist separately because they are two
distinct HCL forms of one rule, and each should be provably caught on its
own. Fixture at `live/e2e/limits/cloud-block/`.

### unadmitted-type

**Construct.** `aws_acm_certificate_validation`, a resource type outside the
v0 admission table.

**Why bounded.** "The admission rule". A type participates only if its
identity is recoverable from the live system with no memory, by one of the
routes the readiness tiers name (`live/readiness.json`, tiers A to C; tier
D is the excluded-by-design set), and the tables that record
admission
(`internal/live/identity`'s `table_generated.go`, which lint, the sweep
and identity resolution all read; lint derives its list from it at load
since #809) are generated by `tools/row-gen -emit` and carry
a `DO NOT EDIT` header. A type is not added to them by hand.
`aws_nat_gateway` held this fixture's place until the EC2 networking
ratification batch (issue #65) admitted it, and `aws_cloudwatch_event_rule`
until the omitted-bus fallback vocabulary (`Component.Default`, the #175
reversal) let its batch land. `aws_iam_access_key` held it after those and
moved to the `markerless-type` entry below when that rule landed: it is on
the derived markerless roster, so the refusal an operator now sees for it
names the mechanism rather than the table. `aws_acm_certificate_validation`
is what is left, and as of 2026-08-17 it is here for the ordinary reason
rather than a special one. It used to be described as stable - out by
ruling, so no ratification batch would ever retire it. The maintainer
withdrew that ruling: the resource gates whether the certificate is usable,
so an estate does care about it, and "waiter" was a statement about what
the resource means rather than about what can name it. Classified from its
own schema its identity is supplied by its declaration (`admission:
"schema"` in `live/survey.json`), because the provider's identity schema
for it requires exactly `certificate_arn`, a required argument pointing at
the taggable, admitted `aws_acm_certificate`.
So this example is admission debt like the rest of the entry, and a future
ratification batch is expected to retire it.

Two kinds of type hit this rule, and the error message used to make no
distinction. Most out-of-table types are simply not wired yet - a scoping
boundary, not a ban. `aws_nat_gateway` was exactly this case until issue
#65's EC2 networking batch reached it, `aws_cloudwatch_event_rule` until
the #175 batch built the `Component` vocabulary its omitted-bus identity
needed, and most of the survey's remaining unadmitted rows still are. The
other kind is out by rule with no wiring batch ever coming, and that half
now has a refusal of its own wherever the reason is derivable: see
`markerless-type` below, which claims every type the markerless roster
vetoes, `aws_iam_access_key` among them. What is left under this heading is
one surveyed top type nobody has ratified a row for yet -
`aws_acm_certificate_validation`, whose hand exclusion was withdrawn on
2026-08-17 and whose identity the provider's schemas show its own
declaration supplies.
`aws_iam_access_key`'s own forwarding is unchanged
by the move: it becomes a lifecycle-layer Op writing to the secret store,
referenced by ARN or pointer, never by value, the same forwarding
`random_password` gets. What cannot be read back there is the resource's
own contents, never the marker, and that is the distinction which took
`aws_secretsmanager_secret_version` off this list on 2026-08-16.
`aws_secretsmanager_secret_version` was a third until 2026-08-16, when the
maintainer withdrew the exclusion: the ownership marker goes into a tag,
never into the secret, so the credential rationale never applied to it. It
is ordinary admission debt now, refused like every other untaggable type
whose identity carries a server-minted component (#233).
The full account was in `live/SURVEY.md`'s "The one the rule excludes",
retired under #696 (git history keeps it).

**Forwarding address.** For types not yet covered: the readiness tiers
(`live/readiness.json`, which says per type what recovers its identity and
what stands between it and admission) and the generated admission table, which grows as
ratified identity rows are added. Note that provider resource identity
schemas are already plumbed and load-bearing (issue #22): `admitted()`
consults the provider's own schema, and the configuration's naming signal,
*before* this rule refuses anything. Both are conditional, so a
configuration change **can** admit a type that reached this refusal. The
schema fallback runs only when the caller supplied provider schemas
(`admitted()` returns false immediately with none, which is what
`CheckContext` passes). And the naming signal flips a refusal to an
admission when every block of the type sets its identity argument
explicitly. A `*_prefix` argument used in place of the name itself is the
usual reason a type lands here. For the one
type the rule excludes: the lifecycle layer, tier D in
`live/readiness.json`.

**Enforcement.** `RuleUnadmittedType`, `internal/live/lint/lint.go`
(`checkManagedResources`). Fixture at `live/e2e/limits/unadmitted-type/`.

### markerless-type

**Construct.** `aws_emr_instance_group`, or any other resource type on
`internal/live/identity`'s `MarkerlessTypes` roster.

**Why bounded.** Ownership under this fork is two tags on the live object
(`live/MARKERS.md`), and every way a run finds a live object again reads
them off it. A type on this roster fails that twice over: the provider
mints its identity at create time, so no run can compute what the object
will be called, and the type carries no `tags` argument, so the marker that
is the only handle left has nowhere to be written. Applying one would
create a resource the configuration can never see again, and every later
plan would propose creating another.

The roster is derived, not maintained. `tools/row-gen` computes it on every
run from `live/survey-full.json`'s taggability signal and the same
server-assignment verdict that decides admission, and emits it into
`internal/live/identity/markerless_generated.go` alongside
`MarkerlessReason`, the one sentence covering the whole set. The refusal
carries that sentence verbatim rather than a copy, so a type joining or
leaving the roster cannot leave the message describing it wrongly.

This is the distinction the `unadmitted-type` entry above could not make.
That rule closes by asking a reader with a documented import ID to open an
issue naming it - a reasonable request for a type no ratification batch has
reached, and a round trip to be told no for a type the derivation has
already refused on evidence. This rule offers no next step, because there
is none: no configuration edit changes it, and no batch reaches it.

Three of the five credential types the project excludes by standing ruling
(`aws_iam_access_key`, `aws_iot_certificate`, `aws_wafv2_api_key`) are also
on this roster and report through this rule. Every reason is true of them;
the roster's is the one the code can derive, and the credential ruling
stands behind it unchanged. `aws_wafv2_api_key` differs from the other two
in what the ruling settles: `aws_iam_access_key` and `aws_iot_certificate`
are admitted by default through the record-located route
(`strict-secrets` below), while `aws_wafv2_api_key` has no route at all -
its own `id` is the secret, so there is nothing non-sensitive left to
record. Issue #431's provider-wide sweep (`tools/credential-sweep`,
`live/credential-sweep.json`) is what confirmed it is the only markerless
type in that shape.

**Forwarding address.** None for the type as written. Where the same cloud
object can be expressed by a taggable parent resource - a policy or
attachment folded into the thing it attaches to - that parent is admitted
in the ordinary way and carries the marker for both. The untaggable
parent-read roster later in this document (the `untaggable-parent-read`
span) is where to check whether a given type has such a parent.

**Enforcement.** `RuleMarkerlessType`, `internal/live/lint/lint.go`
(`checkManagedResources`), consulted ahead of `RuleUnadmittedType` and
ahead of `admitted()`'s provider-identity-schema fallback - a retracted
type would otherwise be re-admitted from its identity schema with
plan-and-create-only support, which is the one outcome worse than refusing
it. Fixture at `live/e2e/limits/markerless-type/`.

### count-index-in-tag

**Construct.** `count.index` used to *select* something, in an argument that
helps build a resource's live identity. The original motivating case was a
tag (`tags = { Name = "vpc-${count.index}" }`), and that shape is no longer
refused: see "What is safe" below.

**Why banned.** `count.index` in an identity-bearing property is refused
when two instances would render the same value for it, because a live
marker is then written twice onto one cloud object and the two config
addresses become indistinguishable - `live-mv` and every other operation
can act on the wrong resource. It is *not* banned for being an index: a
value built injectively from `count.index` names the same instance on every
run, and is admitted. See "What is safe" below, which is most of this
section.

This anchor kept its name after the rule was narrowed to only the arguments
that could plausibly carry identity (GitHub issue #187): a tag is the
easiest case to picture, but for the great majority of AWS resource types no
tag ever feeds import identity at all, so `count.index` in an ordinary tag,
description, or other non-identity property is no longer refused. What is
still refused is `count.index` in one of the specific arguments a type's own
identity is built from - see "Scope" below.

**What is safe, and why.** GitHub issue #217 reopened this class after a
narrowing landed that enumerated *unsafe* shapes - an index expression's key
position, four named accessor functions, a conditional's own condition -
and treated everything else as safe by default, `*hclsyntax.BinaryOpExpr`
included. `100 + (count.index % 3)` fell straight through: at `count = 5`,
indices 0 and 3 both render `rule_number = 100`, so two distinct config
addresses resolved to the identical live identity - a wrong marker written
onto a real cloud resource, not merely an unrefined refusal. The rule was
inverted in response: it now enumerates the shapes it can *prove* injective
and refuses everything else, a node type it has never seen included.

A shape is safe only if the value it renders is guaranteed distinct for
every index at every `count`, and unchanged for any index that survives a
scale-down. Because OpenTofu always retires the highest `count` index
first, the second half follows for free from the first: a scalar function
of the index that is injective at every `count` cannot change for a
surviving lower index just because a higher one disappeared. The shapes
proved safe:

- The bare index, `count.index` itself.
- A string template with the index interpolated among literal text
  (`"name-${count.index}"`). Decimal rendering of a non-negative integer is
  injective, and concatenating that around a fixed prefix and suffix stays
  injective.
- Addition or subtraction where exactly one operand reads the index (itself
  safely) and the other does not reference it at all - `100 + count.index`,
  `var.base - count.index`. For any value fixed across the resource's
  instances, `x -> x+c` and `x -> c-x` are both injective, regardless of
  what `c` is, including zero. `count.index - count.index` - both operands
  reading the index - is refused: nothing proves that combination stays
  injective, and the degenerate case is identically zero for every
  instance.
- Multiplication where exactly one operand reads the index (itself safely)
  and the other statically evaluates, with no variables at all, to a known
  *nonzero* number - `2 * count.index`. `x -> c*x` is injective only for
  `c != 0`; `count.index * var.n` is refused because this is a syntax-only
  check with no evaluation context for `var.n`, so a zero value can never be
  ruled out, and `count.index * 0` is refused because the constant is known
  and known to be zero.
- A conditional whose own condition does not read the index, with both
  results independently safe or index-free. Every instance takes the same
  branch, so the whole expression reduces to that branch's own proof.

Nesting is walked recursively: an injective operation wrapping a
non-injective one is still refused, because safety is decided over the
whole expression, not at the outermost node.

**The second question, which is the one that usually decides.** The shape
analysis above proves things about an expression over *all* the integers.
That is far more than is needed: what matters is only the indices this
resource's `count` actually produces. So a shape it cannot prove is asked a
second and strictly stronger question, in
`internal/live/lint/count_index_domain.go`:

> An expression that reads `count.index` is admitted exactly when the
> values it actually renders - one per index in the resource's real index
> range - are all known, pure, of one type, and pairwise distinct.

This is not a wider list of blessed shapes. It is the absence of a list:
nothing in that file names `format`, `element`, `modulo`, or any other
operation, and the shapes it admits are whatever the operators and
functions in the expression turn out to do when the values are rendered and
compared. Every entry in the "Refused" list above is refused only when it
actually collides:

- `var.availability_zones[count.index]` over a list of three different
  zones is **admitted**; the same expression over a list that repeats an
  entry within the index range is refused. Indexing a collection was never
  wrong in itself - it is wrong when the collection repeats.
- `format("web-%d", count.index)` is **admitted**, and so is
  `element(local.subnets, count.index)` over distinct subnets.
- `count.index % 3` is **admitted at `count = 3`**, where the modulus is
  the identity map and no two instances can collide, and refused at
  `count = 5`, which is exactly the case that reopened this class.
  Injectivity is a property of a function *on a domain*, and the domain is
  knowable here.
- `min(count.index, 5)` is admitted up to `count = 6` and refused at
  `count = 7`, which is precisely where it stops being injective.

The check falls back to the shape analysis above - which refuses by default
- in every case where it cannot see the real answer, and each of these is a
refusal rather than an assumption:

- The `count` expression is not statically evaluable, so the index range is
  unknown. An unset input variable puts a configuration here.
- The expression reaches outside `var`, `local`, `path`, `terraform` and
  `tofu`. This is what keeps `aws_subnet.this[count.index].id` and
  `element(data.aws_x.y.*.id, count.index)` refused: the collection is a
  managed resource or a data source, so nothing about it is knowable before
  the plan, and the index being static is neither sufficient nor what is
  checked.
- Any rendered value comes back unknown, sensitive, or null. Evaluation
  goes through the same purity gate `internal/live/identity` uses, so an
  impure function such as `uuid()` or `timestamp()` renders unknown and is
  refused rather than looking distinct by accident.
- The rendered values do not all share one type. A heterogeneous tuple
  (`["100", 100][count.index]`) yields a string at one index and a number
  at another; the two are not structurally equal, but both render to the
  marker `100`, so inequality would be the wrong evidence.
- The `count` exceeds 8192 (`countIndexDomainMax`). A cost bound, not a
  correctness one. It was 256 while the distinctness check compared every
  pair of rendered values, which made the work grow as the square of the
  count; duplicates are now found by hash bucket, one look per value, with
  `RawEquals` still the only thing deciding equality. What remains is the
  rendering itself, one static evaluation per index, which is linear and
  unavoidable. terralith-gen's own estate is what moved it: it declares
  `count = 2 * scale`, so every size from scale 129 up was refused by a rule
  that plans the same estate happily at 128 (issue #1076).

**Inside a module the caller expands.** The values are rendered once per
module *instance*, not once for the module. A module called with `for_each`
or `count` gets a different set of `var.*` answers per instance - that is
what `each.key` in a call argument means - and the module tree's own
variables closure cannot supply them: `internal/configs` freezes one closure
per call at load time, before any instance of anything exists, so it answers
every `var.*` with no repetition data at all. Reading `each.key` in a call
argument therefore used to make every expression downstream of it
unprovable, and this rule refused a shape stock OpenTofu plans without a
word (GitHub issue #580):

```hcl
module "pod" {
  source   = "./pod"
  for_each = toset(["pod-a", "pod-b"])
  prefix   = "${local.name_prefix}-${each.key}"
}

# ./pod
resource "aws_iam_role" "team" {
  count = var.pod_size
  name  = "${var.prefix}-team-${format("%04d", count.index)}-role"
}
```

`internal/live/lint/module_instance_eval.go` rebuilds the closure per
instance, the way `internal/live/identity` already did one layer down, so
the eight names above are rendered and compared as
`tl-pod-a-team-0000-role` through `tl-pod-b-team-0003-role`. Two things
this does *not* change:

- The comparison is still within one module instance. Two *different*
  module instances rendering one identity - a call that passes every
  instance the same prefix - is a collision between two whole identities
  rather than between two indices of one `count`, and
  `internal/live/identity`'s own collision check is what refuses it. Both
  passes see the same estate; only the message differs.
- A module instance whose values cannot be rendered refuses the whole
  resource, rather than generalising from the instances that could. The
  frozen closure is the fallback wherever the per-instance evaluators
  cannot be built at all - a static call chain, a key set this pass cannot
  enumerate, more than 64 module instances (`lintModuleInstanceMax`), or a
  combined index range over 1024 (`lintModuleRenderMax`) - so the worst
  case of every bound here is the verdict this rule gave before per-instance
  evaluation existed, never a new one.

Scale-down stability comes free here for the same reason it does above:
OpenTofu retires the highest index first, and every value is rendered from
the index alone against a configuration that is otherwise fixed, so a
surviving index renders after a scale-down what it rendered before. What
this does not promise - and the shape analysis never promised either - is
stability across an edit to the configuration itself. Deleting a middle
element of `var.availability_zones` renumbers every index above it, so
`aws_x.r[1]`'s identity moves onto the object `aws_x.r[2]` used to name.

The ownership check catches that, and what it does about it is refuse. A
live object carrying this estate's `tofu-estate` marker and a `tofu-address`
naming a different instance is left out of the prior state, with the
resource's own refusal (`Live resource marked for another address`) naming
both addresses. It is not adopted, and no plan rewrites one instance's
address marker onto another instance's object. From there `live-mv`, or a
`moved` block, is how a human says which object is which - and both are
honoured: a `moved` block's old address is one of the markers the check
accepts, precisely so a pending move is not mistaken for a renumbering.

The displaced object is reported too, which is the other half of the same
question and a different pass's job. The object that used to be `aws_x.r[1]`
still carries `aws_x.r[1]` in its own marker, and the ownership check above
never sees it: that check reads the one object the configuration's identity
fetched, which after the renumbering is a different object entirely.
Discovery is the pass that lists what the cloud holds, so it is the only one
holding both halves - the marker on the object, and the identity the
configuration computes for the address that marker names. When those two
disagree it says so, as `Live resource displaced from the address it is
marked for`.

That finding is a warning and it proposes nothing for the address the
marker names. The resource is not changed or destroyed as that address's
object; it stays in the account until you say which resource is which, with
`live-mv` or a `moved` block. Whether it is read depends on where it sits:
at an identity nothing declares it is not read at all, and at the identity
another declared instance computes (`aws_x.r[2]`'s leftover sitting where
`aws_x.r[1]` now points) it is read there by that instance and judged by its
own markers, and the warning names that instance. On Azure an object at a
declared instance's ARM id gets no displaced warning: that instance's read
refuses it as `Live object marked for another owner at the declared id
would be overwritten` (#2135), one diagnostic for one object. The comparison
behind it is inexact - the identity a configuration computes and the identity a
provider attaches to a listed object are two different things that usually,
not always, spell the same string - so it is built to report only on
positive evidence and to stay silent wherever it cannot compare like with
like. Costing a line of output rather than a destroy is what pays for that.
Silent there does not mean confirmed: a sighting that no comparison could
run on vouches for nothing (#2137). An `aws_ecs_service` listed by the
Tagging API carries no identity object, and its identity has three parts, so
nothing compares it with the configuration's. Before #2137 such a sighting
counted as the address's own object, and a renamed service's leftover let
whatever sat at the new name in without its tags being read. Now the object
at the declared identity is read and judged by its own markers, and on a
`-refresh=false` plan the address is not served from the local state file on
that sighting's word.

A module call's arguments are deliberately excluded from this second
question and keep the shape analysis alone. Proving a call's own arguments
distinct per instance would not prove what matters there: the identities of
every resource inside the module, built from those arguments in ways the
call site cannot see.

**Forwarding address.** `for_each`. Key the resource by a stable string
instead of a positional index.

**Scope.** Whether an argument is in scope is read from the same table
`internal/live/identity` uses to resolve identity from configuration, not
asserted independently:

- A logical, record-backed type (`null_resource`, `terraform_data`, and the
  `random_*`/`time_*` families this fork admits) has no argument-derived
  identity at all - its whole existence is a persisted record addressed by
  the resource's own instance address - so nothing in its body is in scope.
- A server-assigned type (most AWS resources whose ID the provider mints at
  create time - `aws_instance`, `aws_vpc`, `aws_security_group`, and
  hundreds more) is matched to the live object by its `tofu-address` marker
  alone; identity resolution never reads a single configuration argument for
  such a type, so nothing in its body is in scope either.
- Otherwise, the type's own import-identity components name exactly which
  top-level arguments are in scope (for `aws_network_acl_rule`:
  `network_acl_id`, `rule_number`, `protocol`, `egress`). A nested block can
  never be in scope this way, because import identity is never built from
  one.
- A type this fork has no identity data for gets no narrowing: every
  argument stays in scope, the conservative default for a type nobody has
  reviewed.

**Deliberate carve-out.** The `tofu-address` marker tag value (see
`live/MARKERS.md`) is exempt from this rule.
`markerKeysExemptFromCountIndex` in `count_index.go` allows `count.index`
there and there alone, because a count instance's canonical address
permanently includes its instance index. That is the marker doing its
specified job rather than leaking into an identity-bearing property.
`tofu-slot` is deliberately not among the exempted keys.

**Enforcement.** `RuleCountIndex`, `internal/live/lint/count_index.go`
(`checkCountIndex`, `countIndexScopeForType`, `analyzeCountIndexSafety`),
`internal/live/lint/count_index_domain.go`
(`countIndexDomainFor`, `countIndexDomain.verdict`) and
`internal/live/lint/module_instance_eval.go`
(`moduleInstanceEvaluators`). Within an
argument in scope for the resource's type, `analyzeCountIndexSafety`
recurses over the whole expression and refuses anything it cannot prove
injective, a node type with no case in that function included; what it
refuses is then rendered once per index and admitted if the values are
distinct. The count
expression itself and the other meta-argument positions are out of scope by
construction, for every type (see `internal/live/lint/doc.go`, "Scope of
the count.index rule"). Fixture at `live/e2e/limits/count-index-in-tag/`;
`internal/live/lint/testdata/count-index-nonlinear` pins the modulo,
integer-division, min/max, unprovable-multiplier, both-operands,
truncating-function and bare-comparison shapes, and
`internal/live/lint/testdata/count-index-pure-scalar` pins their admitted
mirrors. `internal/live/lint/testdata/count-index-module-foreach*` pins the
module-boundary cases of GitHub issue #580: the admitted one, the two that
still refuse (a within-instance collision, and a prefix built from a managed
resource's attribute), the control that differs from each of those by
exactly the obstacle it is named for, and the two whose collision is between
module instances and is refused by `internal/live/identity` instead. `TestCountIndexAdmittedShapesRenderDistinctIdentities` is the test
that makes this safe to widen: it resolves every fixture through
`internal/live/identity` and asserts that everything the rule admits has
pairwise-distinct import IDs and everything it refuses actually collides -
asking the resolver, never the analyzer, which is the check that was
missing when `100 + (count.index % 3)` shipped as safe.

### foreach-invalid-key

**Construct.** A `for_each` key containing one of six characters
(`markerkey.Excluded`: `"`, `\`, `$`, `%`, `[`, `]`) that collide with a
rule outside this fork's own control, e.g. `"a%b"`.

**Why banned.** A `for_each` instance key becomes part of the resource's
`tofu-address` marker, which is written as an AWS resource tag. Before
issue #210, the marker's own escaping could only carry characters AWS
itself allows in a tag value, so anything else - `"a (b)"`, say - was
refused outright, which issue #210 identified as a defect in this fork's
charset rather than a real limitation: stock OpenTofu accepts any string as
a `for_each` key. `markerkey.Encode` now carries almost every printable
character into a marker reversibly, as an `Introducer`-led hex escape, the
same move issue #178 made for `.` and `:` (below) applied to the rest of
the printable range.

What #210 leaves refused is a narrower set of six characters that collide
with a *different*, unrelated escaping rule this package does not own:
`"`, `\` and every non-printable rune are backslash- or `\u`-escaped by
`addrs`' `toHCLQuotedString` when OpenTofu itself renders the "declared"
side of an address comparison, before this package's own escaping ever
runs; `[` and `]` are the delimiters `internal/live/markers`' scanning uses
to find an instance key's boundaries inside a full address string; and `$`
and `%` are doubled by that same `toHCLQuotedString` function when
immediately followed by `{`, a transformation with no per-rune inverse -
#210 refuses both unconditionally rather than only in that one shape, since
the escaping has no way to tell the two cases apart at the point it runs.
None of the six was ever admitted before #210 either, so this is where the
boundary now sits, not a new restriction.

Before issue #178, `.` and `:` were banned here too, alongside everything
truly outside the AWS set: `live/MARKERS.md`'s escaping rule used `.` to
separate an escaped address's segments and `:` to introduce an instance key,
and a key carrying either character raw collided with that rule. Both are
AWS-legal in a tag value, which is what made this class of key dangerous
rather than merely invalid: it passed lint, stamped a marker, and applied
cleanly, and only the *next* run found the wedge (a `:` key read back as a
malformed marker, and a `.` key made `discovery.UnescapeAddress` refuse on
deletion), with no in-band way out. Issue #178 closed the gap instead of
leaving it excluded: `internal/live/markers` now escapes a key's own `.`,
`:` and `@` before it ever reaches an address - doubling `@`, then
substituting `.` and `:` for two-character sequences that cannot collide
with the address's own separators - and reverses the substitution on read,
so both characters are admitted.

**Forwarding address.** Drop the six excluded characters from the key, or
substitute an equivalent that does not collide with the address-rendering
or address-scanning rules they conflict with. An empty key is also
rejected, since an escaped address cannot end in a bare separator.

**Enforcement.** `RuleForEachKey`, `internal/live/lint/foreach_key.go`
(`checkForEachKeys`), which delegates the rune check to
`markerkey.InvalidRune`/`markerkey.Excluded`. For every `for_each`
expression it can evaluate statically, it rejects any key containing one of
the six excluded characters, or the empty string. The same bound is
enforced a second time in `internal/live/identity` (`checkedForEachKeys` in
`foreach_key.go`, which delegates the rune check back to lint), so a
configuration that reaches identity resolution without passing lint still
cannot mint a marker nothing can read back. Fixture at
`live/e2e/limits/foreach-invalid-key/`, which demonstrates the still-refused
`"%"` case; `internal/live/lint/testdata/foreach-key-clean/main.tf` and
`internal/live/lint/testdata/foreach-key/main.tf` pin the much wider
admission issue #210 opened and the exact six-character residue,
respectively.

### generate-name

**Construct.** A Kubernetes resource whose `metadata` block sets
`generate_name`, handing the object's name to the API server to mint at
create time with the value as a prefix.

**Why banned.** A Kubernetes object is identified by its namespace and
name read from the metadata block (the object-metadata admission rule,
issue #1064), and its ownership marker carries the estate alone
(`live/MARKERS.md`, "Kubernetes: one label"): the name authored in the
configuration is the join key back to the block that declares it. A name
the server mints is unknowable before the create. That is exactly the
server-assigned shape that on AWS needs the configuration address written
onto the object, and #1016's ruling refuses to bring that shape back for
Kubernetes rather than paper over it with a label the API server cannot
carry.

**Forwarding address.** Set `metadata.name`. A name that has to be unique
per environment can be composed from variables or locals the way any other
client-named identity is.

**Enforcement.** `RuleGenerateName`, `internal/live/lint/generate_name.go`
(`checkGenerateName`). Syntactic: a nested block named `metadata` carrying
an attribute named `generate_name`, on any resource, with no provider
schema needed, since no provider but Kubernetes' has that block. Fixture at
`live/e2e/limits/generate-name/`.

### overlong-address

**Construct.** A resource whose escaped `tofu-address` would exceed 1024
characters (an absurdly long resource label, `for_each` key, or nesting of
both).

**Why bounded.** AWS caps a single tag value at 256 Unicode characters, a
hard limit stated directly in `live/MARKERS.md`. Since issue #71, an
address that does not fit one tag is split across up to four ordered tags -
`tofu-address`, `tofu-address-2`, `tofu-address-3`, `tofu-address-4` - and
concatenated back into one value on read, so the enforced budget is
`MaxContinuations x MaxTagValue` = 4 x 256 = 1024 characters, not 256. Past
that wider budget, the same rule as before still applies: "An address that
does not fit is a lint-time error, not a truncation. Silently truncating an
ownership key is worse than refusing to admit the resource."

**Forwarding address.** Shorten the resource address, with a shorter label
or a shorter instance key.

**Enforcement.** `RuleOverlongAddress`, `internal/live/lint/overlong_address.go`
(`checkOverlongAddresses`). It escapes each instance address exactly as the
stamped marker would be escaped (per `live/MARKERS.md`, `[` becomes `:`
and `]` and `"` are dropped) and rejects anything past the 1024-character
budget. A plain resource is measured directly, a `for_each` resource is
measured once per statically evaluable key under the same boundary as
`foreach-invalid-key`, and a `count` resource is measured at its highest
index when the count is statically evaluable. Fixture at
`live/e2e/limits/overlong-address/`.

### arm-tag-limit

**Construct.** An `azurerm` or `azapi` resource whose tags, once this run
adds its ownership markers, come to more than the resource takes, or one of
whose marker tags breaks a rule azurerm or ARM applies to a tag. The stamp
adds `tofu-estate` and `tofu-address`, one continuation tag for each 256
characters of address past the first, and `tofu-slot` on a `count` block.
A configuration stock creates with 14 tags on a Cosmos DB account, or 49 on
a resource group, fails its create only because of the markers.

**Why bounded.** Azure caps the tags on one resource, and the cap is not
the same everywhere. The rule takes the lowest of the limits that apply and
names each with its source:

- azurerm's own validation of the type's `tags` argument, read from the
  provider's schema at the pin (`internal/live/armtypes`,
  `azurerm_tags_generated.json`): 50 for `commonschema.Tags()`, 15 for
  `azurerm_key_vault_secret` (`commonschema.TagsWithMaximumElements(15)`),
  lowercase-only keys for `azurerm_data_share_account`, a 128-character key
  for `azurerm_storage_account`;
- the ARM type's documented maximum, from the `tags` description in the
  type data azapi embeds (`taglimits_generated.txt`, 38 ARM types at azapi
  2.13.0, among them Cosmos DB and storage accounts at 15 and API
  Management at 10). An azapi resource's ARM type and API version are its
  `type` argument; an azurerm type's ARM type is read off its id template
  in `live/azurerm-ids.json`, and its API version off the go-azure-sdk
  package of its id parser (`azurerm_armtypes_generated.txt`, #2147). A
  type that documents a count at some versions only is measured at that
  version; an azurerm type whose id parser names no version (a commonids
  type, such as `azurerm_storage_account`) at the lowest count any version
  documents;
- ARM's default of 50 tags, 512-character keys and 256-character values
  (go-azure-helpers' `tags.Validate`, and Azure's documented limits)
  otherwise.

Each marker key is checked under the spelling the stamp writes, which is
the configuration's own when it already sets one (`Tofu-Estate`), and each
address chunk is measured in bytes, which is what azurerm and ARM count,
while the continuation split counts characters.

A warning, not a refusal. Azure refuses the write that carries the markers
with its own error and nothing is created wrongly: the create or update
fails, or for a type azurerm tags after its create
(`azurerm_app_service_managed_certificate`, `azurerm_subscription`) the
object is created and the marker write that follows fails, naming the
object. The warning names the cause before an apply does.

**Forwarding address.** Free room in the block's own tags, or keep the
resource's identity in the record store instead of a marker
(`strict { markers "record" }`, "strict-markers").

**Enforcement.** `RuleARMTagLimit`, `internal/live/lint/arm_tag_limit.go`
(`checkARMTagLimit`), severity warning. It reads what configuration alone
states: a `tags` argument (or an azapi `body.tags`, read from an object
constructor or from a `body` evaluated whole) whose keys do not evaluate is
skipped, and a key whose value is unknown is counted, since the key takes a slot whatever its value. With provider
schemas it counts only a type whose schema carries the `arm-tags` surface,
so the three azurerm types whose `tags` is a list of strings are never
counted. Fixture at `live/e2e/limits/arm-tag-limit/`, which a schemaless
lint run also refuses as `unadmitted-type` (no azurerm type has a row in the
admission table).

### ignore-changes

**Construct.** `lifecycle { ignore_changes = all }`, or an `ignore_changes`
entry covering the whole `tags` argument or one of the ownership markers
inside it. On Kubernetes (GitHub issue #1645): the same two shapes over
`metadata[0].labels` (or, for a `kubernetes_manifest` object,
`manifest.metadata.labels`), the map the `tofu-estate` label lives in, or
over the `tofu-estate` key itself; and since GitHub issue #1740 the same
shapes over `metadata[0].annotations` (`manifest.metadata.annotations`) or
its `choudoufu.intentius.io/tofu-address` key, where the object's block
address rides (#1639). Paths are compared step by step, not as text, so
`metadata[0]["labels"]`, `manifest["metadata"]` and
`metadata[0].labels.tofu-estate` are the paths their other spellings are.

**Why banned.** This is the quietest failure the live path had, and it is
worse than a refusal. The stamp pass writes `tofu-estate` and `tofu-address`
into the resource's `tags`, the plan renders that as an in-place update, and
the core then throws the change away, because the configuration asked for
tags to be ignored. Nothing warns. The resource is applied unmarked, the next
run's discovery cannot find it, and every run after that proposes creating a
duplicate of something that already exists.

`ignore_changes = [tags]` is a common idiom, and it is usually added for
exactly the reason that makes it dangerous here: something outside Terraform
writes tags on this resource. Under live markers, this tool is that something.

On Kubernetes the failure is the same one, on the label carrier: no
`tags` argument exists for a Kubernetes type to name, so before #1645 the
schema check sent every one of them home unchecked, and an `ignore_changes`
over the labels map threw away the `tofu-estate` write exactly as an
AWS one throws away `tags`, leaving a migrated or newly created object
unowned from the next run on. Ignoring the address annotation throws away
the rewrite a `moved` block's rename depends on, and the #1640 sweep binds
an object to its block by that annotation.

**Forwarding address.** Ignore the individual keys rather than the argument:
`ignore_changes = [tags["Owner"]]`, or on Kubernetes
`ignore_changes = [metadata[0].labels["some-other-key"]]` or
`ignore_changes = [metadata[0].annotations["example.com/owner"]]`. A
non-marker key is not refused, because ignoring a tag, label or annotation
this tool does not write changes nothing about ownership.

**What is not refused.** `tags_all` is the provider's computed union of `tags`
and the provider-level `default_tags`. Ignoring it does not stop the markers
being written into `tags`, so the update still happens and the rule leaves it
alone.

**Enforcement.** `RuleIgnoreChanges`, `internal/live/lint/ignore_changes.go`
(`checkIgnoreChanges` for AWS tags, `checkIgnoreChangesLabel` for the two
Kubernetes carriers). Fixture at `live/e2e/limits/ignore-changes/`, whose
fourth resource is the admitted single-key form, pinned by
`TestIgnoreChangesAdmitsAForeignTagKey`, since `TestLimitsEnforced` alone
would pass just as happily if all four were refused. The Kubernetes carriers
are covered separately, by fixture-free table tests in
`internal/live/lint/ignore_changes_label_test.go`
(`TestIgnoreChangesLabelSurface*`, `TestIgnoreChangesManifestSurface*`)
and `internal/live/lint/ignore_changes_steps_test.go`
(`TestIgnoreChangesMarkerPathSteps`, the annotation and index-syntax rows).

### ignore-tags

**Construct.** An aws provider block whose `ignore_tags` names an ownership
marker key in `keys`, or a prefix of one in `key_prefixes`:

```hcl
provider "aws" {
  ignore_tags {
    key_prefixes = ["tofu-"]
  }
}
```

**Why banned.** `ignore_changes = [tags]` drops the markers from the writes
(ignore-changes); `ignore_tags` drops them from the reads. From the provider's
source (hashicorp/aws v6.70.0, the transparent tagging interceptors in
`internal/provider/sdkv2/tags_interceptor.go` and
`internal/provider/framework/tags_interceptor.go`): on create the tags sent
are `default_tags` merged with the resource's `tags`, with only `aws:` system
tags removed, so the markers are sent and the object is created marked. Every
read then strips ignored keys from `tags` and `tags_all`, and the planned
`tags_all` is computed with them stripped, so an update never sends them
again. The object carries its markers, the provider never shows them, and a
marker repair through the provider cannot reach them. A live run reading
ownership through that provider finds the object unmarked.

A floci run against hashicorp/aws 6.70.0 (choudoufu#2290) confirmed each step
and found one more consequence. Config `tags` keeps the markers while the
refreshed state does not, so every plan shows a standing `tags` diff on the
object (`+ "tofu-address"`, `+ "tofu-estate"`, exit code 2 under
`-detailed-exitcode`), right after the create and again after any apply. An
apply reports the change and writes nothing back. With `ignore_tags` covering
the markers, an estate shows a tags diff on every plan and never plans clean.

**What is matched.** A `keys` entry equal to `tofu-estate`, `tofu-address`,
`tofu-address-2` to `tofu-address-4`, or `tofu-slot`; a `key_prefixes` entry
that one of those keys starts with. `tofu-` and `to` match; `tofu-x` does not.
A value that cannot be read from configuration alone is skipped.

**Forwarding address.** Remove the marker keys from `keys`, or narrow
`key_prefixes` so none is the start of a marker key. Ignoring other keys is
fine.

**Enforcement.** `RuleIgnoreTags`, `internal/live/lint/ignore_tags.go`
(`checkIgnoreTags`), one refusal per provider block. It names no resource, so
`-target` and `-exclude` do not narrow it. Fixture at
`live/e2e/limits/ignore-tags/`.

### module-providers

**Construct.** A module call whose `providers` mapping names an aliased
provider configuration:

```hcl
module "useast1" {
  source    = "./vpc"
  providers = { aws = aws.useast1 }
}
```

**Why banned.** Live mode does not read a module call's `providers` mapping.
The provider cache in `internal/command/live_plan.go` keys on the provider
and its alias alone, omitting the module, and the provider configuration is
read from the root module unconditionally. So that module's resources are
planned and applied against the root's default `aws` configuration instead -
a different account, or a different region.

That is not a difference a plan shows you. The resources are read, written
and swept somewhere other than where the configuration asked, discovery
lists in the wrong place so the estate reads as missing rather than
unreachable, and under the `undeclared_untagged = "delete"` quadrant the
blast radius is considerably worse than a bad plan. Refusing is the honest
answer until the mapping is honoured. Silence is not one of the options.

**Forwarding address.** Configure the whole estate against one provider
configuration, or split it into one configuration per account or region and
run them separately. Aliases themselves work. A resource's own `provider =`
argument is honoured, and `live-plan` carries the alias correctly. It is the
module-call mapping that is not read.

**The other form, and the worse one.** `providers = { aws.primary = aws }`
is the standard `configuration_aliases` form: the alias is on the child side,
and the module's resources write `provider = aws.primary`. Live mode resolves
that address against the *root* module, which declares no `aws.primary`, so
the provider is configured from the environment alone and none of the root
`aws` block's settings reach it. That is refused too, unless the root does
declare a matching aliased block for it to resolve against.

**What is not refused.** `providers = { aws = aws }`, mapping to the default
configuration, describes exactly what live mode already does, so it is
admitted. So is `{ myaws = aws }`, where only the child's local name differs.

**Enforcement.** `RuleModuleProviders`,
`internal/live/lint/module_providers_mapping.go`
(`checkModuleProviderMapping`). Fixture at
`live/e2e/limits/module-providers/`, carrying all three forms. The admitted
default mapping is pinned by `TestModuleProvidersAdmitsTheDefaultMapping`,
since `TestLimitsEnforced` would pass just as happily if every call were
refused.
This is distinct from `module-provider-block` (see "Documented, not yet
enforced" below), which polices provider *blocks* declared inside a child
module (GitHub issue #70): a module can declare no provider block of its
own and still be called with a mapping.

### undeclared-provider-alias

**Construct.** A root resource whose `provider` argument names an alias no
root provider block declares:

```hcl
resource "aws_s3_bucket" "stray" {
  provider = aws.nope
  bucket   = "example"
}
```

**Why banned.** Stock OpenTofu refuses this configuration in the graph
("Provider configuration not present"). Live mode resolves the address much
earlier, during marker discovery, and the lookup miss used to fall through
to an empty provider configuration: the provider was configured from the
environment alone, with nothing from the configuration reaching it and no
diagnostic saying so. The real AWS provider accepts an empty configuration
and reads the environment, so the run simply proceeded, reading, writing
and sweeping against whatever account and region the environment happened to
name. Established by running it (GitHub issue #123): discovery had already
scanned types through other providers before the stray address was even
looked up.

**Forwarding address.** Declare the provider block the alias names -
`provider "aws" { alias = "nope" ... }` - or drop the resource's `provider`
argument to use the default configuration. Aliases that resolve to a
declared root provider block work, and `live-plan` carries them correctly.

**What is not refused.** A resource with no `provider` argument, or one
naming an unaliased provider. An absent root provider block for the
*default* configuration stays legal: that is the documented way a provider
takes everything from the environment, and refusing it would refuse
configurations that work today.

**Enforcement.** `RuleUndeclaredProviderAlias`,
`internal/live/lint/undeclared_provider_alias.go`
(`checkUndeclaredProviderAlias`). Fixture at
`live/e2e/limits/undeclared-provider-alias/`. The admitted twin, an alias a
root provider block does declare, is pinned by `TestCheck`'s
`undeclared-provider-alias-declared` case. `providerConfigValue` in
`internal/command/live_plan.go` backstops the same miss with a hard error
rather than an empty body, for any provider address lint did not see. The
child-module routes into that fallback are `module-providers`' subject.

### child-live-config

**Construct.** A live configuration (a `live` block or an
`estate.chdf.hcl` sidecar file) declared inside a child module:

```
module "vendored" { source = "./mod" }   # ./mod carries estate.chdf.hcl
```

**Why banned.** Live mode reads the root module's live configuration only.
A child module's own was decoded and then read by nobody, so its resources
were silently absorbed into the calling estate, and the module's declared
estate boundary reinterpreted with nothing said, the same misattribution
class `module-providers` and `undeclared-provider-alias` refuse one level
down. Found by the wave-3 adversarial audit of the sidecar work (#72): the
sidecar exists precisely so a module repository can check the file in,
which made the silent case likely rather than exotic.

**Forwarding address.** Declare the live configuration at the root, and remove
it from the module. A module that should be its own estate is a root
module of its own run.

**What is not refused.** A child module with no live configuration of its
own, the ordinary case, and the root's own block or sidecar. Both forms
present in one module is a separate, earlier error from the decoder.

**Enforcement.** `RuleChildLiveConfig`,
`internal/live/lint/child_live_config.go` (`checkChildLiveConfig`).
Fixture at `live/e2e/limits/child-live-config/`.

### policy-verb

**Construct.** A `policy` block inside a `live` block assigning a verb to an
ownership quadrant that verb is not allowed in, such as `declared_tagged =
"delete"`.

**Why bounded.** The ownership matrix (GitHub issue #67) crosses two
questions, does the configuration declare this resource and does it carry
this estate's marker, and each of the four answers admits a different set
of safe verbs. `internal/live/policy`'s `ValidVerbs` is that matrix.
Declared and tagged is the ordinary converge path. A delete there would turn
an edit to a resource block into a destroy of the live object it names.
Assigning a verb the matrix does not allow is refused rather than clamped,
because clamping would run a policy the author did not write while reporting
success.

**Forwarding address.** Pick a verb the quadrant allows. The refusal lists
them. If the intent was to remove resources the configuration still declares,
delete the blocks instead, which is the ordinary destroy path, and it leaves
a plan to review.

**Enforcement.** `RulePolicyVerb`, `internal/live/lint/policy.go`
(`checkLivePolicy`). Fixture at `live/e2e/limits/policy-verb/`. An omitted
quadrant is not checked: it resolves to `internal/live/policy.DefaultVerb`,
which is valid for its quadrant by construction, so existing estates that
write no policy block change nothing.

### policy-scope

**Construct.** `undeclared_untagged = "delete"` in a `policy` block with no
`scope` block, or with a `scope` block naming no service, type or region.

**Why bounded.** That one quadrant is the only one whose delete reaches
resources this configuration has never named *and* which carry no marker of
this estate's. It is account reconciliation with aws-nuke semantics, and
unscoped it is an account-wide purge. An empty `scope` block does not
satisfy the requirement either, because it narrows nothing and would
otherwise be a way to acknowledge the rail without accepting it. The other
delete quadrant, `undeclared_tagged`, needs no scope and is not checked:
those resources already carry this estate's ownership marker, so the marker
is the scope, and it is the ordinary orphan sweep `DefaultVerb` assigns
there anyway.

**Forwarding address.** Add a `scope` block naming at least one service,
type or region the purge may reach.

**Enforcement.** `RulePolicyScope`, `internal/live/lint/policy.go`
(`checkLivePolicy`, `scopeIsSet`). Fixture at
`live/e2e/limits/policy-scope/`.

### policy-threshold

**Construct.** A `policy` block whose `threshold` argument is zero.

**Why bounded.** The threshold is the delete quadrant's first-run guard: a
run proposing more deletions than it allows stops and asks. It exists to be
raised deliberately, once the roster it would remove has been reviewed. Zero
expresses neither a reviewed roster nor a guard.

Zero is the only value that reaches this rule. A negative or fractional
threshold is refused a stage earlier, by the decoder
(`internal/configs/live.go`, "Invalid threshold"), which leaves `ThresholdSet`
false so lint never sees it. Zero decodes cleanly because it is an ordinary
non-negative whole number, which is why the refusal has to be here.

**Forwarding address.** Set a positive whole number, or omit the argument
and take the default.

**Enforcement.** `RulePolicyThreshold`, `internal/live/lint/policy.go`
(`checkLivePolicy`). Fixture at `live/e2e/limits/policy-threshold/`.

### policy-overwrite-at-key

**Construct.** `declared_untagged = "keep"` or `declared_untagged = "report"`
in a `policy` block, in a configuration that declares an `azurerm` or `azapi`
resource.

**Why bounded.** Both verbs are quieter refusals: a declared object found at
its identity without this estate's `tofu-estate` marker stays out of the
estate, and the plan still proposes the resource's create. On Kubernetes the
API server answers that create with 409 AlreadyExists, which is why the verbs
stay accepted there (GitHub issue #1546). An ARM create is a PUT, and a PUT
to an id that already exists updates the object there instead of failing, so
on Azure the same create takes the unmarked object over with nothing to say
it was ever this estate's (GitHub issue #1120, ruled on #1122). Which
families this applies to is read off `substrate.CreateOverwritesAtKey`, never
off a type name. The projection refuses such an object by name under every
verb that reaches it ("Unmarked live object at the declared id would be
overwritten"); this rule stops the configuration before any plan.

**Forwarding address.** Remove the assignment to keep the default,
`"refuse"`, which stops a plan that meets such an object; set `"adopt"` to
take such objects over with this estate's markers written in the plan; or
point the resource at a name nobody is using.

**Enforcement.** `RulePolicyOverwriteAtKey`, `internal/live/lint/policy.go`
(`checkPolicyOverwriteAtKey`). Fixture at
`live/e2e/limits/policy-overwrite-at-key/`.

### retry

**Construct.** A `retry { max_attempts = ... }` or `retry { mode = "..." }`
argument that cannot be resolved to a retry behaviour: an attempt count
outside the range, or a mode spelling this fork does not define.

**Why it is refused rather than resolved.** The two modes differ in what they
do when the cloud pushes back. `standard` spends a fixed attempt budget at a
fixed rate. `adaptive` slows its send rate against the service's own
throttling signal and speeds back up when it stops. A spelling that is neither
could plausibly be read as either, and resolving it to the default would run
the estate under precisely the setting its author was trying to change.

`max_attempts` is bounded at both ends for different reasons. Below 1 it means
never calling the cloud at all, because the first try is an attempt. Above the
ceiling it stops being a retry policy: every attempt past the first costs its
own backoff, so a very large budget spends wall-clock rather than succeeding,
and a call that cannot make progress should fail loudly instead of retrying
for an hour.

**Why the block exists at all.** aws-sdk-go-v2 defaults to three attempts, and
three is not enough for an estate that writes a record per resource. A
scale-50 certification against real AWS failed `test_apply` on nothing but

```
exceeded maximum number of attempts, 3 ... ThrottlingException: Rate exceeded
```

while the plan it was applying was empty — the estate was correct and the run
failed anyway. The scale-128 run that followed cleared only because
`AWS_RETRY_MODE=adaptive` and `AWS_MAX_ATTEMPTS=10` were exported by hand from
outside the tool, which is the right fix in the wrong place: invisible in the
configuration, and absent from the evidence the run recorded. GitHub issues
#1196 and #1148.

**What an omitted block means.** The aws-sdk-go-v2 defaults, which is exactly
what every configuration written before this block existed gets. Writing the
defaults out longhand is legitimate: it records an estate's retry behaviour
rather than inheriting it.

**Where it applies.** The record store's AWS clients, which is where the
attempt budget actually bites. When a record write does fail on throttling,
the error says how many attempts it was given, in which mode, and which of the
two moves applies: `mode = "adaptive"`, or a larger `max_attempts`. It was
measured against the Parameter Store record store, which is retired (#1346),
and it used to name that service's ceiling. No ceiling has been measured for
the bucket, so none is quoted.

### strict-marker-repair

**Construct.** A `strict` block inside a `live` block whose `marker_repair`
argument is anything other than `"repair"`. Three shapes reach it: a value
outside the vocabulary altogether; `"report"`, which the schema defines and
no build implements; and `"never"` in a `strict` block that carries no
`markers "record"` selection.

**Why bounded.** Marker repair is not a code path a flag can switch off,
which is the whole of it. Nothing in this fork writes a marker tag onto a
live object directly. `internal/live/stamp` rewrites the *configuration*,
injecting `tofu-estate` and `tofu-address` into a resource's `tags`
argument, and the repair of a drifted live tag is what follows from that on
its own: the provider's ordinary tags diff between what the configuration
now declares and what the object carries. `stamp` itself never overwrites a
marker — its `verify` is documented as never returning "overwrite", and a
configuration whose marker disagrees is a hard `Ownership marker conflict`
rather than a rewrite.

So suppressing the repair means suppressing that diff for the marker keys.
That is what `lifecycle { ignore_changes }` does, and it is refused (see
"ignore-changes") because a resource whose identity is only its marker,
created or updated with the marker write discarded, is the "created
unfindable" failure `HANDOFF.md`'s safety rule exists to prevent. Lifting
the refusal safely needs somewhere else for that identity to live, and that
is exactly what the per-type and per-address `markers = record` toggle
provides.

So `"never"` is implemented *with* such a selection and refused *without*
one. It is not two meanings for one setting: `"never"`'s whole observable
content is that `ignore_changes` over the marker tags stops being refused,
and it stops being refused per resource, only for the resources the
selection covers. An estate-wide `"never"` therefore meets its limit at the
first resource the selection does not reach, as an "ignore-changes" refusal
naming that resource, on the first run — so the boundary is not something an
operator has to read this page to find.

`"report"` has no mechanism at all and stays refused. Refusing rather than
accepting-and-ignoring is the deliberate half. A setting that decoded,
validated and then did nothing would report an estate as protected from this
tool while every plan carried on rewriting its markers. A refusal is loud
and reversible; a silent no-op about marker safety is neither.

**Forwarding address.** Omit the argument, or write `marker_repair =
"repair"`, which is the same run. If something outside this configuration
owns the tags on some of these resources, name those resources in a
`markers "record"` block in the same `strict` block and keep
`marker_repair = "never"`:

```hcl
terraform {
  live {
    estate = "prod"
    record_store "s3" { bucket = "my-records-bucket" }
    strict {
      marker_repair = "never"
      markers "record" {
        addresses = ["aws_instance.worker"]
      }
    }
  }
}
```

**Enforcement.** `RuleStrictMarkerRepair`, `internal/live/lint/strict.go`
(`checkLiveStrict`), against `internal/live/strict`'s vocabulary. Fixture at
`live/e2e/limits/strict-marker-repair/`. An omitted argument, and an absent
`strict` block, are not checked at all: both resolve to
`strict.DefaultMarkerRepair`, so every configuration written before the
block existed keeps behaving identically.

### strict-markers

**Construct.** A `strict { markers "record" { ... } }` selection this build
cannot read as a selection. Five shapes reach it:

- the block names neither a type nor an address;
- the `live` block declares no `record_store`;
- an `addresses` entry is not a resource address in the `-target` grammar;
- an `addresses` entry names one *instance* — `aws_instance.web[0]`,
  `module.net["a"].aws_subnet.this` — rather than a resource block;
- an `addresses` entry names a resource this configuration does not declare.

**Why bounded.** The selection withholds an ownership marker, so every way
it can be misread ends in the same place: a live object carrying no marker,
with no record saying which object it is. Nothing finds that object again,
and every plan after the first proposes creating another one, with clean
verdicts throughout.

The instance-key shape is the one worth reading twice, because the grammar
accepts writing it and this rule then refuses it. The selection's unit is
the resource *block*, not the instance, and that is a property of how a
marker is written rather than a simplification. `internal/live/stamp`
rewrites configuration: one HCL body serves every instance a `count` or
`for_each` expands to, and the `tofu-address` it injects into that body is a
template over `count.index` or `each.key`. There is no way to write a marker
for instance 1 and not for instance 0, so honouring a per-instance selection
would mean either unmarking the siblings — creating them unfindable — or
ignoring the selection and telling the operator their tags were spared when
they were not. Naming the whole resource is the honest form; splitting the
one instance you mean into a resource block of its own is the other.

An address naming nothing is refused rather than ignored for a quieter
reason: the failure is invisible. The resource the entry meant to name keeps
its marker, every run works, and the tag budget the operator was buying back
is still spent.

**Forwarding address.** Give the block a `types` list, an `addresses` list,
or both; add a `record_store` block; write each address as a whole resource,
module-qualified where it is inside a module call
(`module.server.aws_instance.instance`).

**Enforcement.** `RuleStrictMarkers`, `internal/live/lint/strict.go`
(`checkStrictMarkers`), against `internal/live/strict`'s `ParseSelection`.
Fixture at `live/e2e/limits/strict-markers/` (the missing `record_store`);
the other four shapes are in `internal/live/lint/testdata`.

### strict-markers-unrecordable

**Construct.** A `strict { markers "record" { ... } }` selection that reaches
a resource type whose identity the estate's record store cannot hold. Three
conditions, and failing any one of them is this refusal:

- the provider does not support importing the type;
- the type's documented import string is composite and nothing proves the
  exported `id` attribute is the whole of it;
- the one attribute a record would hold is one the provider marks sensitive.

**Why bounded.** `HANDOFF.md`'s safety rule, applied to the thing an
operator's choice is *not* allowed to override. `markers = record` skips one
of the four conditions the automatic record-located route
(`internal/live/identity`'s `LocatedType`) applies — the one that asks
whether the type has anywhere else to go, which is the only one an explicit
choice replaces. The three above stay, because each of them is a way to
write a *wrong* identity rather than a missing one, and a wrong identity is
invisible to every verdict-level check: the record is written, the apply
succeeds, and the failure arrives on the next run as an import of a fragment
or of nothing.

The second condition is the one most types fail. `internal/live/identity`'s
`IDNotProvenWholeTypes` is derived from the provider's own documentation
over every type in the scraped import grammar — the Import section's
separator, and the Attribute Reference's `id` bullet naming the same join
character — and membership means *unproven*, not disproven. Some members are
certainly whole; nothing at run time can tell which, so the whole set is
refused.

The third condition is narrower than the credential exclusion the automatic
route applies, and deliberately so. A selected type is already admitted by
its ratified row and already applied with every one of its attributes;
routing it through a record changes where "which object is this" comes from
and nothing else, so refusing the selection because some unrelated attribute
is sensitive would refuse a trade the selection does not make. What the
selection *does* newly write is the identity itself, into the record store,
in clear — so that is what is checked.

**Forwarding address.** Leave the resource its ownership marker: remove the
type from `types`, or the resource from `addresses`. For the second
condition there is no configuration edit that clears it; a provider release
that serves an identity schema for the type, or a documentation page that
names its import segments one token at a time, is what does.

**Enforcement.** `RuleStrictMarkersUnrecordable`,
`internal/live/lint/strict.go` (`checkStrictMarkers`), against
`internal/live/identity.SelectedLocatedRefusal`. Fixture at
`live/e2e/limits/strict-markers-unrecordable/`, which uses the one condition
readable with no provider schema. The other two are checked only where the
schemas are available to check them — a caller with none gets today's
behavior, with every marker written exactly as before, because
`internal/live/identity` and `internal/live/stamp` both decline to honour a
selection they cannot verify.

### strict-secrets

**Construct.** A `strict { secrets = "..." }` argument naming something
outside this fork's vocabulary. The three settings are:

```hcl
terraform {
  live {
    estate = "prod"
    record_store "s3" { bucket = "my-records-bucket" }
    strict {
      secrets = "refuse" # default "store"
    }
  }
}
```

`"store"`, the default, keeps the secret material a configuration generates
or sets the way stock OpenTofu keeps it: in the estate's record store rather
than in a state file, with its sensitivity travelling beside it. `"refuse"`
keeps none of it — a secret-generating logical type is refused outright, and
a sensitive settable argument is never recorded as residue. The refusal is
per argument, not per type: the same resource's ordinary arguments are still
recorded (GitHub issue #1873), so a `kubernetes_secret_v1`'s
`wait_for_service_account_token` converges while its `data` stays out.

`"ssm"` keeps what `"store"` keeps and puts the values in Parameter Store
instead (GitHub issues #1515 and #2393): the values at a record's sensitive
paths and the provider's private data go to SecureString parameters under a
customer managed key, and the record carries a reference. It is opt-in, like
`"refuse"`: the default stays `"store"`. The arrangement it needs is checked
first, by lint and at first contact (see "strict-secrets-ssm"), and
`CHOUDOUFU_STRICT_PIN=1` refuses it, because it keeps secret material.

**Why bounded.** The two settings are opposites, so a spelling that is
neither is a question this package cannot answer. `secrets = "none"` could
plausibly be read either way; resolving it to the default would run the
estate under the setting the author was trying to change, and resolving it
to `"refuse"` would refuse types they never asked to refuse. Saying so is
the only answer that is not a guess. Writing the default out by hand is
clean and means exactly what omitting it means.

**What no setting reaches.** A **write-only** attribute is never recorded,
under either setting. That is a protocol rule rather than a policy one: the
plugin protocol forbids a provider ever returning a write-only value, so a
recorded one could never be checked against the object it claims to
describe, and stock does not keep one either — it nulls them out before the
state is written. An effect **receipt**'s value is out of reach for a
different reason: a receipt is a published breadcrumb whose whole purpose is
that other tools can read it (`live/RECEIPTS.md`), which is the opposite of
a record store's IAM boundary, and stock has no equivalent of it to be
compatible with. See "receipt-secret".

A mark this fork cannot put back is out of reach too, and this one is a
mechanism limit rather than a rule. Everything in a residue record is stored
unmarked, and the sensitivity is reconstructed from the provider's schema
when the record is read — exact for a mark the schema itself produced and
for nothing else. So a value that picked up sensitivity from a
`sensitive = true` *variable* rather than from the schema stays out under
either setting, and the argument is proposed for update on every plan.

**What the setting does not reach yet, and why that is a bound rather than
an omission.** A **markerless type whose schema carries credential
material** stays refused under both settings. Such a type has no tags
argument, so its identity would live in the estate's record store
(`markerless-type`'s record-located route), and two measurements say the
secrets setting must not open that route:

- A located record holds the type's **identity and nothing else** — that is
  what separates it from a record-*backed* type, whose record holds the
  whole object. So `"store"`'s promise, "kept the way stock keeps it",
  is one this route cannot make for an attribute the provider's own read
  never returns: `aws_iam_access_key`'s `secret` is the measured case, and
  admitting the type would trade a loud refusal for a silent loss stock does
  not have. Residue is the mechanism that could carry such a value, and it
  is not a substitute: residue records an attribute only after the
  provider has proved, twice, at apply time, that it neither sources it from
  the remote nor re-derives it. Lint has to answer at the configuration,
  before any of that has happened.
- For at least one type **the recorded identity is itself the secret**
  (`aws_wafv2_api_key`, whose `id` is its `api_key`). Reading a marked value
  back for the record is refused rather than unmarked, so admitting that
  shape would stop the run at apply with the object already live — a plan
  refusal traded for an apply-time failure, which is the one trade the
  record-located mechanism is forbidden to make. Issue #431's provider-wide
  sweep confirmed this is the only markerless type in that shape and ledgered
  it in `tools/row-gen/rejected.json` alongside the two standing exclusions
  the paragraph above already names — a third type with no route at all
  under any secrets setting, not a fourth kind of bound.

The `markers "record"` selection reaches the second of these on its own and
is safe there for a reason that does not transfer: a selected type is
already admitted by its ratified row and already applied with every one of
its attributes, so the selection changes only where "which object is this"
comes from. See `strict-markers-unrecordable`.
`internal/live/identity`'s `TestTheSecretsSettingDoesNotReachTheLocatedCredentialVeto`
holds both halves.

This bound is not free, and saying what it costs is part of stating it: as
of 2026-08-22 the credential veto was the **sole** remaining wall for the
`corpus-alb-complete` gauntlet estate's `test_plan` stage, on one
`aws_cognito_user_pool_client`. The rule that would clear it already existed
and already shipped — `sensitiveIdentityAttr`, the same blanket narrowed to
exactly the attributes a record would hold, written for the selection route
in `markers "record"` — and applying it here would refuse the second shape
above while admitting the first.

**RESOLVED.** The narrowing landed as ruling 5 (`the foundation-order ruling (#388)`,
commit `2019d8dd73`): `LocatedType`'s credential condition is
`sensitiveIdentityAttr` unconditionally now, not the whole-schema
`credentialMaterial` sweep, so `aws_cognito_user_pool_client` clears it —
its recorded identity is `user_pool_id`/`id`, never `client_secret`.
Landing that alongside issues #329/#337's composite located payload (a
located record can hold a provider identity object or a documented
composed import-ID string, not only a bare `id`) and #309 step 2's
markerless-veto widening, in that order, is what let this type reach the
located route at all. `corpus-alb-complete` clears all 8 active stages as
of commit `bb30c9a03f` (`live/gauntlet.json`), `test_plan` included. See
`tools/row-gen/rejected.json`'s `aws_cognito_user_pool_client` entry and
`internal/live/projection/located_composed_test.go`
(`TestComposedLocatedRoundTripImportsTheDocumentedString`, issue #429) for
the measurement and the unit-level round trip. The per-type,
post-apply "does the sensitive attribute survive an import-and-read"
question the paragraph above still poses is about the OTHER shape —
whether the secrets *setting* should ever admit a type like
`aws_iam_access_key`, whose located record would still exclude the secret
itself — and stays open; it is not what blocked this one type.

**The complete list.** Issue #431 turned the credential exclusion class from
a set of precedents into a measurement: every attribute
`identity.CredentialMaterial` flags — Sensitive and not Deprecated,
anywhere in a type's schema, nested blocks and nested attribute objects
included — swept across every resource type hashicorp/aws 6.59.0 ships, not
only the two routes above that already consulted the predicate.
`tools/credential-sweep` is the tool and `live/credential-sweep.json` is the
full, re-runnable hit list (107 types at that release); five are excluded,
the other 102 are admitted, on the record-located route, or unadmitted for a
reason this predicate does not describe (untaggable with a server-minted
component, no documented import path, and so on — ordinary admission debt,
not a credential wall).

| Type | Excluded because | Route |
|---|---|---|
| `aws_appstream_directory_config` | client-supplied AD service-account password, no route at all | none, under any setting |
| `aws_ivs_playback_key_pair` | required, `ForceNew`, write-only public key material; no IVS read ever returns it | none, under any setting |
| `aws_wafv2_api_key` | the recorded identity is itself the secret (`id` is `api_key`) | none, under any setting |
| `aws_iam_access_key` | the secret half is returned once at create and never again | record-located, admitted by default; refused under `strict { secrets = "refuse" }` |
| `aws_iot_certificate` | same shape as `aws_iam_access_key`; also unreachable via `NotImportable` regardless | record-located, admitted by default; refused under `strict { secrets = "refuse" }` |

The first three are `tools/row-gen/rejected.json`'s hand veto ledger,
checked against `internal/live/identity.DefaultTable` by
`internal/live/harness`'s `credential-exclusions-are-sanctioned` assumption
(`live/HARNESS.md`); the last two are ruling 5
(`the foundation-order ruling (#388)`) and
`internal/live/identity/located.go`'s `strictSecretsLocatedExclusion`. No
sixth type qualifies: every other hit the sweep found either is admitted
with its identity independent of the flagged attribute (measured, not
asserted — `live/credential-sweep.json`'s `identity_uses_sensitive_attr` is
false for all 63 admitted hits), is already refused for an unrelated,
already-documented reason (a composite import ID, `NotImportable`), or is a
type no cohort has surveyed yet, credential-shaped or not. Once issue #418
builds `live/readiness.json`, tier D should consume this sweep's committed
hit list rather than re-deriving it.

**Forwarding address.** Correct the spelling, or remove the argument (which
means `"store"`).

**Enforcement.** `RuleStrictSecrets`, `internal/live/lint/strict.go`
(`checkStrictSecrets`), against `internal/live/strict`'s `SecretsValid`.
Fixture at `live/e2e/limits/strict-secrets/`; the two valid spellings and
the default written out are in `internal/live/lint/testdata`.

The *setting* itself is enforced in three places, and the third is not
covered by the other two. `internal/live/lint`'s `admitsUnder` is the gate a
configuration meets; `internal/live/identity`'s resolver asks the same
question again at the layer that acts, so a caller that skipped lint gets a
refusal rather than a record full of secrets. `choudoufu live-import` runs
neither - it loads the configuration for the estate name and the record store
and nothing else - so `internal/live/liveimport`'s `ratifyOne` is the only
thing standing between `"refuse"` and a stock state file's generated password
landing in the record store, and what that path writes is the instance's
whole prior object rather than an identity.

### strict-secrets-ssm

**Construct.** A live block that asks for `strict { secrets = "ssm" }`
without the arrangement that setting stands on, or that builds the
arrangement without asking for the setting.

The setting itself is accepted (GitHub issue #2393 built the write path
#1515 designed). This rule is everything around it: an arrangement that
could not work is refused by name at lint, before any parameter exists.
Five shapes, one rule:

```hcl
terraform {
  live {
    estate = "prod"
    record_store "s3" { bucket = "my-records-bucket" }
    strict {
      secrets = "ssm"
      ssm { kms_key_id = "arn:aws:kms:eu-west-1:111122223333:key/abc" }
    }
  }
}
```

That is the whole of what the setting needs. Each refusal is one piece of it
missing:

- `secrets = "ssm"` with **no `ssm` block**, so nothing names the key.
- An `ssm` block with **no `kms_key_id`**, or one that spells an **AWS
  managed key**, any `alias/aws/` name. This one is refused at lint as well
  as at first contact, because first contact is the first parameter write,
  after the apply has created what the plan proposed (GitHub issue #2393).
- `secrets = "ssm"` with **no `record_store`**, or one that is not `"s3"`.
- An **`ssm` block under any other secrets setting**, where it configures
  nothing.

**At first contact.** What lint cannot read, the first run that writes reads
from AWS, the way the bucket contract does (`pkg/staterecord/ssmcontract.go`):

- `customer_managed_key`: `kms:DescribeKey` reports `KeyManager` `CUSTOMER`,
  the key enabled, symmetric, for encrypt and decrypt.
- `parameter_access`: the role creates a SecureString probe parameter under
  the path with that key (`Overwrite` false, a name no write path uses),
  reads it back decrypted, and deletes it.

`allow_insecure` in the `ssm` block waives either by name, and nothing else:
a waived `customer_managed_key` lets a run proceed when `kms:DescribeKey` is
denied or the key is unusable, and a waived `parameter_access` lets it
proceed when the probe fails, at the cost of failing at the first secret
write or leaving superseded values behind. An AWS managed key is refused
whatever the waiver names: `alias/aws/ssm`, or any `alias/aws/` name, by its
spelling at lint and again before any call, and a key ID or customer alias that `DescribeKey`
reports as `KeyManager` `AWS`.

**Why the key is required rather than defaulted.** SSM has a default key,
`alias/aws/ssm`, and every principal in the account holding
`ssm:GetParameter` can decrypt a parameter written under it. That is no
narrower than the read on the bucket the values are being moved out of, so a
default would move the secrets and protect nothing while a configuration sat
there looking as though a key were in the write path. A customer managed key
is the arrangement, not an option within it: the second gate and the
revocation that does not go through IAM are the reason to pay for a second
service at all. The refusal is in two places on purpose: lint refuses the
missing key, and first contact refuses a key that turns out to be AWS
managed, which a key ID or an alias does not show.

**Why `record_store "s3"` and nothing else.** A secret value is written to a
parameter name no other write uses, with `Overwrite: false`, and then the
record's own conditional write commits the reference to it. That conditional
write is the only thing deciding which of two concurrent writers wins —
`PutParameter` cannot decide it, which is what retired the `record_store
"ssm"` backend (`"record-store-ssm-retired"`) and what GitHub issue #1244
warned about. A local directory and a Kubernetes Secret have no conditional
write to commit with, so under either of them the loser of a race keeps a
record naming a parameter the winner has already deleted, and that secret is
gone. The refusal is at the configuration rather than at the store because a
run that reached the store has already written parameters: same shape as the
capacity refusal, which fires before the first write rather than leaving a
half-written store behind.

**Why a block with no setting is refused rather than ignored.** It is the
reverse mistake and it fails silently. An operator who writes the block,
names their customer managed key and leaves `secrets` at its default has a
configuration that reads as though the key were protecting something.
Nothing would be encrypted under it — every value would go into the record
in clear, exactly as before — and the only evidence would be the absence of
parameters nobody was watching for.

**Forwarding address.** Add the missing piece the refusal names. To keep
secret values out of the record store with no second service,
`secrets = "refuse"` with the secret passed in by reference. See
"strict-secrets" and `live/SECRETS.md`.

### strict-secrets-refusal

**Construct.** A configuration that actually sets `strict { secrets =
"refuse" }`, naming a secret-generating logical type - not the invalid-value
shape `strict-secrets` above tests, which never reaches this behavior at
all.

```hcl
terraform {
  live {
    estate = "my-estate"
    strict {
      secrets = "refuse"
    }
  }
}

resource "random_password" "db" {
  length = 16
}
```

**Why bounded.** `random_password` is `SECRET_REFUSED`
(`hashicorp/random` 3.9.0 marks `bcrypt_hash` and `result` sensitive), and a
live block's implied local record store admits it under the default
`secrets` setting - the way stock OpenTofu's own state file holds
`random_password.result` in clear. `strict { secrets = "refuse" }` is the
one thing that refuses it: HANDOFF.md's "no secrets stored by the tool"
principle, turned into a setting that names itself, by value, in the
`Detail` an operator reads.

**Forwarding address.** Remove the `strict { secrets = "refuse" }`
argument to get the default, which stores the value the way stock does; or
generate and store the secret in a secret manager instead and have
configuration reference it by ARN or path, never by value.

**Enforcement.** `RuleLogicalResource`, `internal/live/lint/logical_type.go`
(`secretRefusedDetail`'s `!strict.StoresSecrets` branch), against
`internal/live/strict`'s `StoresSecrets`. Fixture at
`live/e2e/limits/strict-secrets-refusal/`.
`TestStrictSecretsRefusalToggleIsTheObstacle`
(`internal/live/lint/limits_test.go`) is this fixture's mutation check: the
identical resource, with the `strict` block removed, resolves clean under
the default - proving the toggle is the obstacle and nothing else is.

### strict-no-source-create

**Construct.** A `strict { no_source_create = "..." }` argument naming
something outside this fork's vocabulary. The two settings are:

```hcl
terraform {
  live {
    estate = "prod"
    strict {
      no_source_create = "create" # default "refuse"
    }
  }
}
```

`"refuse"`, the default, is what an instance with no record, no live
marker, and an identity nothing - neither the static evaluator nor GitHub
issue #388's plan-node seam - can derive from its own configuration gets
today: named, blocked, and told to run `choudoufu live-import` from the
stock state that already holds it. `"create"` selects stock OpenTofu's own
behavior for a resource with no prior state instead: plan a create.

**Why bounded.** GitHub issue #365, ruling 4
(`the foundation-order ruling (#388)`). The two settings are opposites
for the same reason `strict-secrets`'s are - a spelling that is neither is
a question this package cannot answer - and the default refuses rather
than creates because HANDOFF.md's safety rule outranks convenience here: a
no-source instance is indistinguishable, from where this toggle is read,
between "genuinely new" and "real, and this run simply cannot see it yet",
and creating a second copy of a real object is the "wrong marker" failure
the rule exists to prevent, wearing a create's clothes instead of a
marker's. Writing the default out by hand is clean and means exactly what
omitting it means.

**Forwarding address.** Correct the spelling, run `choudoufu live-import`
from the stock state that already holds the instance (which is what makes
`"refuse"` resolve on the next run, with no toggle needed), or set
`no_source_create = "create"` to accept stock's own risk for this instance.

**Enforcement.** `RuleStrictNoSourceCreate`, `internal/live/lint/strict.go`
(`checkStrictNoSourceCreate`), against `internal/live/strict`'s
`NoSourceCreateValid`. Fixture at
`live/e2e/limits/strict-no-source-create/`; the two valid spellings and the
default written out are in `internal/live/lint/testdata`.

The *setting* itself is read where GitHub issue #388's plan-node seam
resolver ([`internal/live/projection.NodeResolver`]) finds no record, no
marker, and no identity the table can derive from the instance's real,
evaluated configuration value:
`internal/live/projection/noderesolver.go`'s `NodeResolver.NoSourceCreate`
field, populated from this setting by the live-mode wiring that constructs
the resolver. `internal/live/lint`'s check above is the gate a
configuration meets before a plan ever runs; `NodeResolver` asks the same
question again at the layer that acts, so a caller that skipped lint still
gets the refusal rather than a silent duplicate create.

### strict-provider-change

**Construct.** A `strict { provider_change = "..." }` argument naming
something outside this fork's vocabulary. The two settings are:

```hcl
terraform {
  live {
    estate = "prod"
    strict {
      provider_change = "recreate" # default "refuse"
    }
  }
}
```

`"refuse"`, the default, is what a resource block that has moved to a
different provider configuration gets - repointed from `provider = aws.west`
to `provider = aws.east`, say - while a live object in the configuration it
left still carries this estate's marker for its address: the object is
named, with the provider configuration that found it and the one its address
now belongs to, and the plan stops. `"recreate"` selects stock OpenTofu's own
behavior instead: plan the create under the new configuration and leave the
old one's object where it is.

**Why bounded.** GitHub issue #906 (maintainer ruling, 2026-09-06). A region
or account change is a replace, and only half of it is expressible: a
resource address carries exactly one provider configuration in the plan
graph, taken from its own block, so the destroy of the object left behind
cannot be planned at that address at all. That leaves proceeding or refusing,
and the default refuses because proceeding leaves two live resources carrying
one address's marker - the state `MARKERS.md`'s ownership semantics forbid,
and the one `internal/live/discovery`'s own `crossProviderOrphanCollisions`
refuses a plan over once both objects exist. Refusing is that refusal one
step earlier, before the run manufactures the state rather than after.
Writing the default out by hand is clean and means exactly what omitting it
means.

**What `"recreate"` gives up, exactly.** The old provider configuration's
object stays live. It keeps this estate's `tofu-estate` and `tofu-address`
tags, and no plan will ever propose anything for it, because the sweep looks
where a provider configuration points and none points there for that address
any more. The run says so out loud - by name, with the object's identity and
its region - on every plan that sees it, and that warning is the only notice
there will ever be. Removing it is the operator's, by hand.

**Forwarding address.** Correct the spelling, destroy the old provider
configuration's object or strip its `tofu-estate` and `tofu-address` tags to
disown it, point the block back at a provider configuration that reaches it,
or set `provider_change = "recreate"` to accept stock's own outcome for this
resource.

**Enforcement.** `RuleStrictProviderChange`, `internal/live/lint/strict.go`
(`checkStrictProviderChange`), against `internal/live/strict`'s
`ProviderChangeValid`. Fixture at
`live/e2e/limits/strict-provider-change/`; the two valid spellings and the
default written out are in `internal/live/lint/testdata`.

The *setting* itself is read in `internal/live/discovery`'s cross-pass merge
(`Merge`, `internal/live/discovery/outofscope.go`), the first point in a
multi-provider-configuration run with every pass in view and therefore the
only one that can tell an object stranded by a repoint apart from an ordinary
account-global sighting of somebody else's declared resource. Under `"refuse"`
it raises `Marked resource outside its address's provider configuration`; under
`"recreate"` it raises `Marked resource abandoned by a provider configuration
change`, a warning, and the plan proceeds. `internal/live/lint`'s check above
is the gate a configuration meets before a plan ever runs; the merge asks the
same question again at the layer that acts, so a caller that skipped lint
still gets the refusal rather than a silent abandonment.

### gcp-multi-project

**Construct.** A configuration whose google blocks name more than one GCP
project between them: two `google` or `google-beta` provider blocks, aliases
included, with different `project` arguments, or a google resource whose own
`project` argument differs from its provider block's.

```hcl
provider "google" {
  project = "app"
}

provider "google" {
  alias   = "logs"
  project = "logs"
}
```

**Why a warning.** The fence is the project (GitHub issue #1121): an IAM
condition cannot match a label, so one estate is fenced by owning its
project through an ordinary project IAM binding. An estate spread over two
projects cannot be fenced as one. The plan is still correct, since the sweep
searches every project the configuration names, so this is a warning about
the fence and never a refusal. AWS and Kubernetes have no counterpart: their
fences match the marker itself, wherever the object lives.

**Forwarding address.** Point every google block at one project, or split the
configuration into one estate per project.

**What is read per instance.** On a `count` or `for_each` block whose
collection is known from configuration, a `project` written with
`count.index`, `each.key` or `each.value` is read once per instance. A
`project` written as another resource's argument, such as
`google_project.NAME.project_id`, is that argument when the other block's
configuration states it.

**What is not counted.** A `project` that cannot be known before apply: a
variable with no default, another resource's argument that its own block
does not state or that only apply fills, a data source or module output, a `count` or `for_each` collection that cannot be read, a
provider block with its own `for_each`, and a project named only in the
environment (`GOOGLE_PROJECT` and its siblings). The rule fails open on
these, the default every lint rule gives an unknown. When the warning does
fire on the projects it can read, it names each block it could not, so its
list of projects is not mistaken for the whole. A resource with no
`project` argument takes its provider block's, which is already counted.

**Enforcement.** `RuleGCPMultiProject`,
`internal/live/lint/gcp_multi_project.go` (`checkGCPMultiProject`), warning
severity, one warning for the whole configuration naming each project and the
blocks that name it. Fixture at `live/e2e/limits/gcp-multi-project/`.

### gcp-label-count

**Construct.** A google resource whose labels come to more than 64 once this
run adds its ownership markers:

```hcl
resource "google_storage_bucket" "crowded" {
  name     = "example"
  location = "EU"
  labels   = { for i in range(63) : "label-${i}" => "x" }
}
```

**Why banned.** GCP refuses more than 64 labels on one resource. The stamp
writes `tofu-estate` and `tofu-address` into the labels map in the create
call, and `tofu-slot` too on a count block. A configuration stock creates
with 62 to 64 labels would fail its create only because of the markers, so
it is refused by name before the plan rather than left to the API. AWS has
the same cap at 50 tags; see aws-tag-count.

**What is counted.** The union of the block's own `labels` keys, its
provider block's `default_labels` keys (a resource key overrides a default
of the same name, so it counts once), `goog-terraform-provisioned` unless
`add_terraform_attribution_label` is statically `false`, and the markers. A
key whose value is not known until apply is counted: the key takes a slot
whatever its value. A `merge()` call is the union of its arguments. Only a
map whose keys themselves cannot be read from configuration alone is
skipped. With provider schemas, a type whose labels map carries no marker,
an instance template's, is not counted.

**Forwarding address.** Remove labels until the block carries at most 62
before the markers (61 on a count block), or set
`add_terraform_attribution_label = false` on its provider to free one.

**Enforcement.** `RuleGCPLabelCount`,
`internal/live/lint/gcp_label_count.go` (`checkGCPLabelCount`), one refusal
per block, honouring `-target` and `-exclude`. Fixture at
`live/e2e/limits/gcp-label-count/`, which lint also refuses as
`unadmitted-type` without provider schemas.

### aws-tag-count

**Construct.** An aws resource whose tags and its provider's `default_tags`
come to more than 50 once this run adds its ownership markers:

```hcl
provider "aws" {
  default_tags {
    tags = { CostCenter = "platform", Environment = "prod", Team = "infra" }
  }
}

resource "aws_s3_bucket" "crowded" {
  bucket = "example"
  tags   = { for i in range(46) : "tag-${i}" => "x" }
}
```

**Why banned.** AWS refuses more than 50 user tags on one resource. The stamp
writes `tofu-estate` and `tofu-address`, one continuation tag for each further
256 characters of the address, and `tofu-slot` on a count block. Every
resource in the terraform-aws-modules collection is written with
`count = var.create ? 1 : 0`, so three markers is their ordinary case. A
configuration stock creates with 48 to 50 tags would fail its create only
because of the markers, so it is refused by name before the plan rather than
left to the API (GitHub issue #2131).

**What is counted.** The union of the block's own `tags` keys, the keys of
its provider block's `default_tags { tags }` (a resource key overrides a
default of the same name, so it counts once), and the markers. A key whose
value is not known until apply is counted: the key takes a slot whatever its
value. A `merge()` call is the union of its arguments. Only a map whose keys
cannot be read from configuration alone is skipped, so `tags = var.tags` with
no default is not counted. With provider schemas, a type whose tags map
carries no marker is not counted. `awscc` writes tags as a list and is not
counted.

**Forwarding address.** Remove tags until the block and `default_tags` carry
at most 48 together before the markers (47 on a count block), or move
cost-allocation keys the module repeats into `default_tags` so they count
once.

**Enforcement.** `RuleAWSTagCount`, `internal/live/lint/aws_tag_count.go`
(`checkAWSTagCount`), one refusal per block, honouring `-target` and
`-exclude`. Fixture at `live/e2e/limits/aws-tag-count/`.

### gcp-estate-label

**Construct.** A live block whose estate name is longer than 63 characters,
over any google resource that carries its marker as a label:

```hcl
terraform {
  live {
    estate = "a-name-that-the-estate-grammar-allows-but-a-gcp-label-cannot-hold"
  }
}

resource "google_storage_bucket" "named" {
  name     = "example"
  location = "EU"
}
```

**Why banned.** The estate grammar allows up to 128 characters, so the
name is legal on AWS. On GCP the `tofu-estate` marker is a label, and a
label value stops at 63 characters. The node stamp refuses every such
instance at plan, apply, live-import and live-mv
(`internal/live/projection/nodestamp_googlelabels.go`). This rule names the
same blocks before the plan, so live-check reports them too.

**What is read.** The root live block's own `estate` argument. With
provider schemas only a type whose labels map carries the marker is
refused, so an instance template, whose labels go to its VMs and are never
stamped, is not. An estate passed only as `-estate` on the command line is
not seen here; the stamp still refuses it at plan.

**Forwarding address.** Rename the estate to at most 63 characters, or keep
the google resources out of this estate.

**Enforcement.** `RuleGCPEstateLabel`,
`internal/live/lint/gcp_estate_label.go` (`checkGCPEstateLabel`), one
refusal per block, honouring `-target` and `-exclude`. Fixture at
`live/e2e/limits/gcp-estate-label/`, which lint also refuses as
`unadmitted-type` without provider schemas.

## The un-migration guard

This one is enforced today, like every entry above it, but it earns its own
heading rather than a `### <name>` one: those are reserved for the limits
wing (`TestLimitationsDocCoversDirs`, `TestLimitsDirsMatchTable` in
`internal/live/lint/limits_test.go` require one `live/e2e/limits/<name>/`
fixture per such heading), and this guard fires on a full plan against a
real, already-stamped prior state - not on a bare configuration load the way
a lint fixture does. It is also not in `internal/live/check`'s `AllRefusals`
catalog, so `tools/limits-gen` generates nothing for it either. Both are
true of the three receipt rules this file's own introduction points at
`live/RECEIPTS.md` for; the difference here is that this guard has no
sibling document of its own, so it lives here instead.

**Construct.** A state-backed plan - a configuration with no `live` block, or
one whose `live` block is not yet turned on - over an estate that
`"choudoufu live-import -approve"` has already stamped. The stamp writes
`tofu-estate` and `tofu-address` onto every taggable managed resource
(AWS: the `tags` map) and, on Kubernetes (GitHub issue #1649), the
`tofu-estate` label into `metadata.labels` (or `manifest.metadata.labels` for
a `kubernetes_manifest` object). The state file taken before the stamp has no
record of either, so a refresh reads them as drift and proposes removing
them - an in-place update, never a destroy or a replace.

**Why banned.** GitHub issue #613. The refusal reads
"Plan would remove this estate's ownership markers". This is the quietest
failure the live path had, and it is worse than a refusal. Nothing warns: the plan renders as
routine attribute drift, the apply throws the markers away, the next run's
discovery cannot find the resource, and every run after that proposes
creating a duplicate of something that already exists. The guard refuses
rather than warns for the same reason `internal/live/liveimport`'s
`notATagsOnlyPlan` refuses rather than warns: the damaging shape is
`apply -auto-approve`, where there is no prompt for a warning to appear
before and no operator watching the output. It does not change what the plan
computes or shows - the diff is rendered in full, call-identical to stock,
and only then refused, so the operator sees exactly the drift stock would
have shown them.

**What is not refused.** Only an in-place update. A `Delete` destroys the
resource, which is not a silent un-migration and is exactly what stock would
do; a replace drops the marker too, but because the configuration asked for a
new object, and refusing every replacement of a stamped resource would refuse
working configurations. An estate the stamp never reached (no `tofu-estate`
marker on the prior object) is not this guard's business either - nothing
here is being un-migrated.

**Forwarding address.** Run the configuration the way it was migrated, with
its `live` block present and turned on: `choudoufu plan` and `choudoufu
apply` then read the markers instead of proposing to remove them.

**`CHOUDOUFU_UNMIGRATE`, the escape hatch.** Set to the estate's name (or
several, comma-separated) when the removal is deliberate - reverting a
migration on purpose. It takes a name rather than an on/off value because an
on/off value set once in a CI environment would cover every estate that
directory ever migrates, including one migrated a year later by someone who
never saw the setting; a name covers only the estate the operator was
looking at. Naming an estate turns its refusal into a warning
("Removing this estate's ownership markers"); a sibling estate the variable
does not name in the same plan is still refused - approving one estate's
revert is not consent for another's. After the apply, nothing on those live
resources says which configuration owns them, and
`choudoufu live-import -state=PATH -estate=<name> -approve` would have to
stamp the estate again to bring it back.

**Enforcement.** `statefulMarkerGuard`,
`internal/command/live_unmigrate_guard.go`, installed only when the
configuration has no `live` block (under one, the projection supplies
markers on both sides of the comparison, so there is nothing to detect).
Detection itself is `internal/live/markerstrip`'s `Scan`, which reads
every marker surface a plan's changes carry - AWS tags or a Kubernetes
object's labels, off the provider schema via `internal/live/substrate` - and
reports only a `plans.Update` that drops a marker the prior object held.
`TestPlan_statefulPlanStrippingMarkersIsRefused` and
`TestApply_statefulApplyStrippingMarkersIsRefused` pin the AWS refusal (plan
and apply); `TestPlan_statefulPlanStrippingALabelIsRefused` pins the
Kubernetes one. `TestPlan_statefulMarkerStripApprovedByEnvVar` and
`TestPlan_statefulMarkerStripEnvVarNamingAnotherEstateStillRefuses` pin
`CHOUDOUFU_UNMIGRATE`. `TestApply_statefulDestroyOfAStampedResourceIsNotRefused`
and `TestPlan_statefulPlanOnAnUnstampedEstateIsNotRefused` /
`TestPlan_statefulPlanOnAnUnstampedLabelEstateIsNotRefused` pin the "what is
not refused" paragraph above, on both substrates. All in
`internal/command/live_unmigrate_guard_test.go` and
`internal/command/live_unmigrate_guard_labels_test.go`.

The same installed guard also carries a separate, unrelated warning (GitHub
issue #716) for a stock-mode plan building an estate from nothing whose
configured tags or labels already stamp ownership markers - a mid-migration
directory whose `live` block is not on yet looks identical to a legitimate
greenfield bootstrap from the plan alone, so that one warns rather than
refuses. See `stockCreateWarning` in the same file.

## Documented, not yet enforced

### duplicate-identity

**Construct.** Two resource blocks (of an admitted, client-named type) that
resolve to the same identity, such as two `aws_s3_bucket` blocks both
naming bucket `estate-shared`.

**Why bounded.** `live/MARKERS.md`, "Ownership semantics". Two live
resources claiming one address is a named error, never a guess. The
identity package enforces the analogous rule on the config side. Two config
blocks that would both bind to the same live object is an ambiguity to
name, not resolve.

**Forwarding address.** Give each resource a distinct client-assigned
identity (a distinct bucket name, role name, etc.). There is no automatic
resolution, by design. The whole point is that a human has to choose.

**Enforcement.** Resolve-time, not lint.
`internal/live/identity/resolve.go` (`checkCollisions`), not
`internal/live/lint`. This split is intentional and documented rather
than papered over. Lint has no notion of identity, only construct and type
type, so it cannot see two `bucket` attributes colliding. Identity
resolution runs later in the pipeline and is where that check belongs.
Fixture at `live/e2e/limits/duplicate-identity/`, asserted to produce
zero *lint* issues by `TestLimitsNotYetEnforced` (a parallel fixture at
`internal/live/identity/testdata/duplicate-identity/` already exercises
the resolve-time error itself).

### module-provider-block

**Construct.** A `provider` block declared inside a child module:

```hcl
# inside modules/vpc/main.tf
provider "aws" {
  region = "us-east-1"
}
```

**History.** GitHub issue #70 originally refused every in-module provider
block unconditionally: live mode read provider configurations from the root
module only, so the block was never consulted and the module's resources
were silently served by the root's own provider config instead - possibly a
different account or region than the block asked for, with nothing said
about it. That ruling was measured before it was made (0 of 740
module-source `.tf` files across the ten most-installed
terraform-aws-modules repositories declare an in-module provider block, and
upstream documents the shape as legacy), but the measurement missed a real
site the corpus later found using exactly this shape with none of `count`,
`for_each`, `enabled` or `depends_on` on the call reaching it -
`simpleinfra/terraform/shared/modules/gha-iam-user/main.tf:10`. Stock
OpenTofu accepts that shape (`internal/configs/provider_validation.go`'s
`validateProviderConfigs`, forked verbatim), so refusing it was a parity
gap, not a correct narrower rule. GitHub issue #201 narrowed
`RuleModuleProviderBlock` to match: a module-local provider block is refused
only when the call chain from root down to it passes through a call using
one of those four meta-arguments, mirroring upstream's own condition
exactly, and `internal/live/providerscope.Resolve` was taught to walk
straight to a module's own content-bearing provider block when the chain
does not block it - honouring the block instead of silently falling back to
root, which is what closes the original "nothing said about it" risk for
every shape this fork can still admit.

**Why this is not enforced today.** The one case the rule still refuses -
a blocked call chain reaching a content-bearing local provider block -
cannot be produced by any buildable OpenTofu configuration, in this fork or
in stock OpenTofu: `internal/configs.BuildConfig`'s own
`validateProviderConfigs` hard-errors on that exact combination before
`internal/live/lint` ever runs, at every entry point this fork has
(`internal/live/check.Load`, `internal/configs/configload`, and
`internal/live/lint`'s own `loadConfigDir`). `internal/configs/testdata/
config-diagnostics/nested-provider` is upstream's own fixture proving the
hard error. So `RuleModuleProviderBlock`'s refusal branch is unreachable
through the ordinary live path today and is kept only as defense in depth
for a future caller that builds a `*configs.Config` without going through
`BuildConfig`. This is why the fixture below is classified under
"documented, not yet enforced" rather than "enforced today": there is
nothing left for the rule to enforce that upstream itself does not already
forbid.

**What is admitted, and honoured.** A module-local provider block reached
by a call chain with none of `count`, `for_each`, `enabled` or
`depends_on` - the shape #70 originally refused - is legal, and live mode
now resolves a resource inside that module straight to the block, not to
the root configuration. Provider blocks in the root module, aliased or
not, and a child module declaring no provider block of its own (every
module in the original measured ecosystem), are unaffected either way.

**Forwarding address.** None needed for the admitted shape. For the
unreachable refused shape: move the provider configuration to the root
module and let the module receive it implicitly, or drop the meta-argument
from the call chain. A `providers` mapping on the module call remains
subject to the `module-providers` rule's admitted forms: an unaliased
mapping such as `providers = { aws = aws }` is admitted, an aliased one is
refused.

**Enforcement.** `RuleModuleProviderBlock`,
`internal/live/lint/module_provider_block.go`
(`checkModuleProviderBlocks`), gated by `moduleCallBlocksLocalProviders`
and `configuredProviderBlock`. Fixture at
`live/e2e/limits/module-provider-block/`, which today demonstrates the
admitted-and-honoured shape (`CheckContext()` reports nothing for it,
pinned by `TestLimitsNotYetEnforced`) rather than a refusal. The rule's own
logic - the meta-argument gate and the empty/configured-block split - is
pinned directly against synthetic input by
`internal/live/lint/module_provider_block_test.go`, since no loadable
configuration can drive the refusal branch through `CheckContext()` at
all. The admitted root-level twin, the same provider block declared at
root, is pinned by `TestCheck`'s `module-provider-root` case. This rule
replaced an interim `CheckModuleProviders` warning, since retired.

## Attribute-level residue (warned, never refused)

This section is a policy entry, not a refusal: nothing here stops a run.
It documents an accepted, permanent behavior and the warning that names it.
(No `### <dir>` heading, deliberately, because there is no lint rule and no limits
fixture, because there is nothing enforced. The tests live in
`internal/live/lint/residue_attribute_test.go` instead.)

**The behavior.** Some arguments of admitted, cloud-backed types can never
round-trip a live replan. Two schema-visible classes, sized against
hashicorp/aws 6.59.0 by `tools/wo-sweep` (originally run for GitHub issue
#126; the artifact is `live/wo-sweep.json`, regenerated by `just wo-sweep`
against whatever the admission table admits today, not the 846 types it
covered when #126 measured it):
<!-- limits-gen:begin residue-hard-count -->12 types / 23 attributes<!-- limits-gen:end residue-hard-count -->
are write-only (`aws_ssm_parameter.value_wo`,
`aws_db_instance.password_wo`, and the other `_wo` twins, the plugin
protocol forbids the provider ever returning their values), and
<!-- limits-gen:begin residue-soft-count -->60 types / 140 attributes<!-- limits-gen:end residue-soft-count -->
are sensitive and settable (`aws_db_instance.password`,
`aws_glue_connection`'s credentials, and their kin, whatever the cloud
would echo, the no-secrets rule keeps out of every ownership marker and
record). Either way nothing a later plan consults carries the configured
value back - no ownership marker holds it, no record is written for it, and
the local state file is no substitute, since a live plan comes out the
same with a fresh file, a stale one, or none at all (GitHub issue #685) - so
every live plan proposes sending it again, forever. That is the same
perpetual diff stock `terraform import` produces for these arguments
(measured for `content` in #105's closing comment): the plan is correct,
the apply converges, and the diff never goes away. Accepted behavior, per
attribute, by #126's ruling.

**The warning.** `lint.CheckResidueAttributes`
(`internal/live/lint/residue_attribute.go`) warns once per resource block
and attribute path when a configuration sets one of these arguments,
deriving the verdict from the live provider schema's own WriteOnly and
Sensitive flags at runtime, with no generated table, so a new provider
release's new `_wo` twin is covered the day it ships. It is a `tfdiags`
warning riding beside the subset check in every live entry point, not a
lint `Issue`: a lint issue is fatal unless its rule declares warning
severity, and a refusal was ruled out at both ends. A warning-severity lint
issue is advisory in the same way, under `live-plan`, plain `plan` and plain
`apply` alike (GitHub issue #1268). It cannot see the schema-invisible members at all, and
<!-- limits-gen:begin residue-soft-required-top-level -->8<!-- limits-gen:end residue-soft-required-top-level -->
of the sensitive attributes are unconditionally required, so refusing the
argument would refuse the type and undo its admission
(`aws_lightsail_database` without `master_password` is not a valid
configuration).

**What stays uncaught, by name.** `aws_s3_object.content` - the founding
example, produces NO warning. Its schema reads
optional/not-sensitive/not-write-only, indistinguishable from any ordinary
argument. That the provider's Read never fetches an object body is
provider behavior the schema carries no trace of. The same holds for the
`_wo_version` bookkeeping companions (plain optional numbers whose value
exists only in memory of the run) and for any other argument a provider
simply never reads back without marking. A schema-derived check has
nothing to hang these on, and no fuller extraction of the schema would
change that: the signal is absent at the source, not missed by the sweep.
`TestResidueAttributesCannotSeeS3ObjectContent` asserts the silence on
purpose, so the day the schema starts carrying a signal, the claim gets
rewritten rather than silently going stale.

**And that unwarned class now has somewhere to live.** The paragraph above
says a schema-derived check cannot see `aws_s3_object.content`, and that
remains true. GitHub issue #275 answered the other half: the signal is
absent from the schema, so it is taken from the PROVIDER instead. An estate
that declares a `record_store` gets a fifth namespace in it,
`tofu-residue/<estate>`, and each apply puts every applied object to its
provider twice - once with a prior carrying only the identity, once with
the applied object - and records exactly the arguments whose two answers
prove the provider does not manage them. The next cold replan fills those
back in and the perpetual diff stops. `aws_lambda_function.filename`,
`source_code_hash` and `publish` are the founding cases, and
`aws_route53_record.allow_overwrite` is the one
`live/e2e/corpus-crossing/run.sh` used to pin, first as a defect and then as a
before-and-after (that script was deleted under #2288). The value stored is what the APPLY produced and never
what the configuration declares, so editing the zip still plans; the record
never overwrites a value the provider gave, so real drift still plans; and
the write-only and sensitive classes above are excluded by name, because a
value the protocol forbids returning is not made returnable by writing it
down and a secret does not belong in a record. See
`internal/live/projection/residue.go`.

**Forwarding address.** An estate with no `record_store` keeps the behavior
this section describes: set these arguments knowingly and let the diff
stand, since it re-sends the same value and converges. An estate that
declares one keeps the write-only and sensitive halves of it, which no
mechanism here will ever carry. For secrets specifically, the better answer
is the one `live/RECEIPTS.md` documents: keep the secret in a secret
manager and reference it by pointer, so the perpetually re-proposed value
is at least not a literal in configuration.

**A provider's private state rides the same record.** One write-only
argument does round-trip, indirectly: hashicorp/aws's
`aws_transfer_host_key.host_key_body_wo` keeps a sha256 of the value in the
provider's private state and proposes a replacement whenever the private
holds no hash to compare with. A live plan rebuilds its prior through
import and read, which hands back an empty private, so before GitHub issue
#1239 that type was replaced on every apply. Searched offline in the
provider's own source on 2026-10-03, that is the only resource in
hashicorp/aws that writes private state of its own. The part of a private
that an import cannot rebuild (everything except SDKv2's timeout meta,
which configuration re-derives, and its `schema_version`) is now recorded
in the same residue envelope after an apply and at migration, and put back
on the next plan, so the replacement is proposed only when the configured
value changes, as stock does. It is recorded only under the default
`strict { secrets = "store" }`. Under `"refuse"` or `"ssm"` it is left out,
because an opaque private may hold secret material, and the type plans a
replacement on every run as it did before. A record whose captured
identity names a different object is not restored. See
`internal/live/projection/privatestate.go`.

## Every refusal, enumerated

Generated by `tools/limits-gen` from the registries that define what this
fork can refuse. Do not edit the two spans below by hand. Run `just limits`
instead.

Every count these spans state - the refusal total below the table, and the
lint-rule total and its fixture split further up - is written by the
generator from the same list it writes the rows from, so it is never
hand-maintained. What is not safe is a merge: the rows and the sentence are
different lines of one span, and git will take them from different sides
without a conflict, which is how this file once shipped saying 233 refusals
over 234 rows (#1228). `TestLimitationsCountsAgreeWithTheirRows` in `live/`
counts the rows and fails naming both numbers when a figure disagrees with
them. If it fires, re-run `just limits` rather than patching the number.

The sections above are hand-written and answer a design question: is this
construct usable at all, and what replaces it. This section answers an
operational one: a run was refused, what does the refusal mean. The two are
kept apart because they drift apart for different reasons. A construct's
treatment changes when a decision changes, and this list changes whenever
anybody adds a refusal anywhere.

Six registries feed it, one per stage of the live path plus the class this
fork does not author.

- `internal/live/lint` decides whether a construct is inside the subset at
  all. Most of its rules have a hand-written entry above and the table links
  to it. The three receipt rules are specified in `live/RECEIPTS.md`
  instead. Two of its rules do evaluate expressions, since the `for_each`-key
  and overlong-address budgets both need the keys, so "before anything is
  evaluated" would be too strong.
- `internal/live/identity` refuses a resource whose identity cannot be
  computed from the configuration alone. This is where most of a real
  migration's friction is, and until this section existed almost none of it
  was written down anywhere.
- `internal/live/stamp`, `internal/live/discovery` and
  `internal/live/projection` are the three stages that need a cloud: writing
  the markers, finding the live objects that carry them, and reading those
  objects back into prior state. Their refusals show a dash in the frequency
  columns because no corpus run can reach them, which is exactly why they
  are the ones to write down.
- `internal/live/passthrough` is the class this fork does not author.
  Identity resolution evaluates every `count`, every `for_each` and every
  identity-bearing argument through the static evaluator, and passes on
  whatever that evaluation says. Those diagnostics come from
  `internal/configs`, from the address parser, or from HCL itself. The
  single largest blocker measured anywhere in this repository is one of
  them, and so are two more of the top seven.

**What a pass-through refusal is telling you** is usually the same thing:
something in an identity, a `count` or a `for_each` cannot be worked out
from `var`, `local`, `path` and `terraform` alone. That is the binding rule
of this whole mode, and all three of the pass-through refusals that actually
fire in the corpus are instances of it. The wording varies because the step
that failed varies. A few in the list below are not about static
evaluability at all, such as a working directory the operating system
refused, and each says so in its own entry.

<!-- limits-gen:begin refusal-table -->
| Configs | Sites | Layer | Refusal | Severity | Raised by | Documented at |
|---|---|---|---|---|---|---|
| 117 | 6073 | dataread | Resolves at plan time via a data-source read | warning | `internal/live/dataread` | "Resolves at plan time via a data-source read" |
| 66 | 615 | lint | unadmitted-type | error | `internal/live/lint` | "unadmitted-type" |
| 66 | 295 | lint | logical-resource | error | `internal/live/lint` | "null-resource" / "terraform-data" / "local-file" / "random-password" / "time-sleep" |
| 38 | 60 | lint | markerless-type | error | `internal/live/lint` | "markerless-type" |
| 30 | 55 | stamp | Unmarked apply of a marker-only resource | error | `internal/live/stamp` | "Unmarked apply of a marker-only resource" |
| 24 | 85 | identity | Non-static identity argument | error | `internal/live/identity` | "Non-static identity argument" |
| 23 | 430 | identity | Unable to compute static value | error | `internal/configs` | "Unable to compute static value" |
| 22 | 208 | identity | Dynamic value in static context | error | `internal/configs` | "Dynamic value in static context" |
| 18 | 70 | identity | Non-static for_each expression | error | `internal/live/identity` | "Non-static for_each expression" |
| 16 | 88 | identity | Unresolvable identity | error | `internal/live/identity` | "Unresolvable identity" |
| 12 | 32 | identity | Identity not resolvable from configuration | error | `internal/live/identity` | "Identity not resolvable from configuration" |
| 11 | 55 | identity | Ambiguous list-valued identity argument | error | `internal/live/identity` | "Ambiguous list-valued identity argument" |
| 11 | 52 | identity | Non-static count expression | error | `internal/live/identity` | "Non-static count expression" |
| 6 | 16 | dataread | Data source not readable before resolution | error | `internal/live/dataread` | "Data source not readable before resolution" |
| 5 | 17 | lint | child-module | error | `internal/live/lint` | "child-module" |
| 5 | 8 | identity | Identity argument not set | error | `internal/live/identity` | "Identity argument not set" |
| 4 | 37 | lint | moved-block | error | `internal/live/lint` | "moved-block" |
| 4 | 5 | identity | Module output not supported in static context | error | `internal/configs` | "Module output not supported in static context" |
| 3 | 11 | lint | count-index | error | `internal/live/lint` | "count-index-in-tag" |
| 2 | 2 | identity | Null identity argument | error | `internal/live/identity` | "Null identity argument" |
| 2 | 2 | identity | Resource type outside the live-markers subset | error | `internal/live/identity` | "unadmitted-type" |
| 2 | 2 | lint | provisioner | error | `internal/live/lint` | "local-exec" / "remote-exec" |
| 1 | 10 | dataread | Data source provider not configurable | error | `internal/live/dataread` | "Data source provider not configurable" |
| 1 | 4 | identity | Invalid operand | error | `hcl` | "Invalid operand" |
| 1 | 2 | lint | module-providers | error | `internal/live/lint` | "module-providers" |
| 1 | 1 | identity | Sensitive count expression | error | `internal/live/identity` | "Sensitive count expression" |
| 1 | 1 | identity | Two resources with the same identity | error | `internal/live/identity` | "duplicate-identity" |
| 0 | 0 | dataread | Cross-stack outputs unavailable | error | `internal/live/dataread` | "Cross-stack outputs unavailable" |
| 0 | 0 | dataread | Cross-stack state unavailable | error | `internal/live/dataread` | "Cross-stack state unavailable" |
| 0 | 0 | dataread | Data source outside this run's -target scope | warning | `internal/live/dataread` | "Data source outside this run's -target scope" |
| 0 | 0 | dataread | Data source provider manages no live object here | error | `internal/live/dataread` | "Data source provider manages no live object here" |
| 0 | 0 | dataread | Data source read failed | error | `internal/live/dataread` | "Data source read failed" |
| - | - | discovery | Address too long to carry an ownership marker | error | `internal/live/discovery` | "overlong-address" |
| - | - | discovery | Annotated with a live Helm release, not in its manifest | warning | `internal/live/discovery` | "Annotated with a live Helm release, not in its manifest" |
| - | - | discovery | Azure Resource Graph throttled the sweep | error | `internal/live/discovery` | "Azure Resource Graph throttled the sweep" |
| - | - | discovery | Azure subscription not covered by any provider block | warning | `internal/live/discovery` | "Azure subscription not covered by any provider block" |
| - | - | discovery | Azure subscription not readable by the sweep | warning | `internal/live/discovery` | "Azure subscription not readable by the sweep" |
| - | - | discovery | Azure sweep unavailable | warning | `internal/live/discovery` | "Azure sweep unavailable" |
| - | - | discovery | Cannot list the record store | error | `internal/live/discovery` | "Cannot list the record store" |
| - | - | discovery | Cloud Control identifier could not be composed | error | `internal/live/discovery` | "Cloud Control identifier could not be composed" |
| - | - | discovery | Content match found more than one live candidate | error | `internal/live/discovery` | "Content match found more than one live candidate" |
| - | - | discovery | Cross-type marker on an undeclared type | warning | `internal/live/discovery` | "Cross-type marker on an undeclared type" |
| - | - | discovery | Delete accepted, object not gone | warning | `internal/live/discovery` | "Delete accepted, object not gone" |
| - | - | discovery | Direct read could not settle a tag-index-lagged instance | error | `internal/live/discovery` | "Direct read could not settle a tag-index-lagged instance" |
| - | - | discovery | Failed to list a resource type | error | `internal/live/discovery` | "Failed to list a resource type" |
| - | - | discovery | Field hand-over from Terraform failed | warning | `internal/live/discovery` | "Field hand-over from Terraform failed" |
| - | - | discovery | Field owned by another estate | warning | `internal/live/discovery` | "Field owned by another estate" |
| - | - | discovery | Field owners unavailable | warning | `internal/live/discovery` | "Field owners unavailable" |
| - | - | discovery | Field shared with the stock field manager | warning | `internal/live/discovery` | "Field shared with the stock field manager" |
| - | - | discovery | Field-granular removals deferred | warning | `internal/live/discovery` | "Field-granular removals deferred" |
| - | - | discovery | Fields owned by this estate's field manager not proposed for removal | warning | `internal/live/discovery` | "Fields owned by this estate's field manager not proposed for removal" |
| - | - | discovery | Force refused over another estate's field | error | `internal/live/discovery` | "Force refused over another estate's field" |
| - | - | discovery | GCP resource carries this estate's label and no declared address | warning | `internal/live/discovery` | "GCP resource carries this estate's label and no declared address" |
| - | - | discovery | GCP sweep incomplete | warning | `internal/live/discovery` | "GCP sweep incomplete" |
| - | - | discovery | GCP type list incomplete | warning | `internal/live/discovery` | "GCP type list incomplete" |
| - | - | discovery | Incomplete sweep for undeclared resources | warning | `internal/live/discovery` | "Incomplete sweep for undeclared resources" |
| - | - | discovery | Indistinguishable instances without per-instance markers | error | `internal/live/discovery` | "Indistinguishable instances without per-instance markers" |
| - | - | discovery | Invalid estate name | error | `internal/live/discovery` | "Invalid estate name" |
| - | - | discovery | Kubernetes API server rejected the planned object | error | `internal/live/discovery` | "Kubernetes API server rejected the planned object" |
| - | - | discovery | Kubernetes dry run unavailable | warning | `internal/live/discovery` | "Kubernetes dry run unavailable" |
| - | - | discovery | Kubernetes kind could not be verified | warning | `internal/live/discovery` | "Kubernetes kind could not be verified" |
| - | - | discovery | Kubernetes kind not served by the cluster | error | `internal/live/discovery` | "Kubernetes kind not served by the cluster" |
| - | - | discovery | Kubernetes sweep denied | warning | `internal/live/discovery` | "Kubernetes sweep denied" |
| - | - | discovery | Kubernetes sweep unavailable | warning | `internal/live/discovery` | "Kubernetes sweep unavailable" |
| - | - | discovery | Listed resource matched more than one tagged resource | error | `internal/live/discovery` | "Listed resource matched more than one tagged resource" |
| - | - | discovery | Listed resource with no identity | error | `internal/live/discovery` | "Listed resource with no identity" |
| - | - | discovery | Listed resource with no readable name | error | `internal/live/discovery` | "Listed resource with no readable name" |
| - | - | discovery | Listed resource with no tags | error | `internal/live/discovery` | "Listed resource with no tags" |
| - | - | discovery | Live resource displaced from the address it is marked for | warning | `internal/live/discovery` | "Live resource displaced from the address it is marked for" |
| - | - | discovery | Located identity record unreadable | error | `internal/live/discovery` | "Located identity record unreadable" |
| - | - | discovery | Malformed ownership marker | error | `internal/live/discovery` | "Malformed ownership marker" |
| - | - | discovery | Malformed slot marker | error | `internal/live/discovery` | "Malformed slot marker" |
| - | - | discovery | Marked resource abandoned by a provider configuration change | warning | `internal/live/discovery` | "strict-provider-change" |
| - | - | discovery | Marked resource outside its address's provider configuration | error | `internal/live/discovery` | "Marked resource outside its address's provider configuration" |
| - | - | discovery | Microsoft.ResourceGraph not registered | error | `internal/live/discovery` | "Microsoft.ResourceGraph not registered" |
| - | - | discovery | No AWS account ID from the provider | warning | `internal/live/discovery` | "No AWS account ID from the provider" |
| - | - | discovery | No configuration to discover against | error | `internal/live/discovery` | "No configuration to discover against" |
| - | - | discovery | No configured provider serves a removed resource's type | error | `internal/live/discovery` | "No configured provider serves a removed resource's type" |
| - | - | discovery | No provider access | error | `internal/live/discovery` | "No provider access" |
| - | - | discovery | No slot left to mint | error | `internal/live/discovery` | "No slot left to mint" |
| - | - | discovery | One marker value for two declared addresses | error | `internal/live/discovery` | "One marker value for two declared addresses" |
| - | - | discovery | Owned resource of a type the sweep cannot cover | warning | `internal/live/discovery` | "Owned resource of a type the sweep cannot cover" |
| - | - | discovery | Partial slot markers on a count set | error | `internal/live/discovery` | "Partial slot markers on a count set" |
| - | - | discovery | Patched object does not exist | error | `internal/live/discovery` | "Patched object does not exist" |
| - | - | discovery | Removed resource's provider configuration is gone | error | `internal/live/discovery` | "Removed resource's provider configuration is gone" |
| - | - | discovery | Removed resource's record has no import ID to destroy it by | error | `internal/live/discovery` | "Removed resource's record has no import ID to destroy it by" |
| - | - | discovery | Resolved resource missing from the configuration | error | `internal/live/discovery` | "Resolved resource missing from the configuration" |
| - | - | discovery | Tagged resource's ARN could not be joined to a resource type | warning | `internal/live/discovery` | "Tagged resource's ARN could not be joined to a resource type" |
| - | - | discovery | Two addresses encode to one GCP address label | error | `internal/live/discovery` | "Two addresses encode to one GCP address label" |
| - | - | discovery | Two field-granular blocks patch one object | error | `internal/live/discovery` | "Two field-granular blocks patch one object" |
| - | - | discovery | Two live resources claiming one address | error | `internal/live/discovery` | "Two live resources claiming one address" |
| - | - | discovery | Two live resources claiming one slot | error | `internal/live/discovery` | "Two live resources claiming one slot" |
| - | - | discovery | Unbound instance with unreadable live markers of its type | warning | `internal/live/discovery` | "Unbound instance with unreadable live markers of its type" |
| - | - | discovery | Unclassified discovery problem | error | `internal/live/discovery` | "Unclassified discovery problem" |
| - | - | discovery | Unique name matched more than one resource | error | `internal/live/discovery` | "Unique name matched more than one resource" |
| - | - | discovery | Unlistable marker-discovered type | error | `internal/live/discovery` | "Unlistable marker-discovered type" |
| - | - | discovery | Unscoped account reconciliation refused | error | `internal/live/discovery` | "policy-scope" |
| 0 | 0 | identity | Ambiguous attribute key | error | `hcl` | "Ambiguous attribute key" |
| 0 | 0 | identity | Attempt to get attribute from null value | error | `hcl` | "Attempt to get attribute from null value" |
| 0 | 0 | identity | Attempt to index null value | error | `hcl` | "Attempt to index null value" |
| 0 | 0 | identity | Call to unknown function | error | `hcl` | "Call to unknown function" |
| 0 | 0 | identity | Cannot evaluate traversal pattern | error | `hcl` | "Cannot evaluate traversal pattern" |
| 0 | 0 | identity | Circular for_each reference | error | `internal/live/identity` | "Circular for_each reference" |
| 0 | 0 | identity | Circular identity reference | error | `internal/live/identity` | "Circular identity reference" |
| 0 | 0 | identity | Circular reference | error | `internal/configs` | "Circular reference" |
| 0 | 0 | identity | Condition is null | error | `hcl` | "Condition is null" |
| 0 | 0 | identity | Configuration loaded without a static evaluator | error | `internal/live/identity` | "Configuration loaded without a static evaluator" |
| 0 | 0 | identity | Duplicate object key | error | `hcl` | "Duplicate object key" |
| 0 | 0 | identity | Empty per-element identity argument | error | `internal/live/identity` | "Empty per-element identity argument" |
| 0 | 0 | identity | Ephemeral value not allowed | error | `internal/configs` | "Ephemeral value not allowed" |
| 0 | 0 | identity | Error in function call | error | `hcl` | "Error in function call" |
| - | - | identity | Escaped identity argument not known before apply | error | `internal/live/identity` | "Escaped identity argument not known before apply" |
| 0 | 0 | identity | Expression not evaluable here | error | `internal/live/identity` | "Expression not evaluable here" |
| 0 | 0 | identity | Failed to get working directory | error | `internal/configs` | "Failed to get working directory" |
| 0 | 0 | identity | Function calls not allowed | error | `hcl` | "Function calls not allowed" |
| - | - | identity | Identity argument is not a plain reference | error | `internal/live/identity` | "Identity argument is not a plain reference" |
| - | - | identity | Identity argument is not the expected ARM id | error | `internal/live/identity` | "Identity argument is not the expected ARM id" |
| 0 | 0 | identity | Identity derived from a sensitive value | error | `internal/live/identity` | "Identity derived from a sensitive value" |
| 0 | 0 | identity | Identity derived from an impure function | error | `internal/live/identity` | "Identity derived from an impure function" |
| 0 | 0 | identity | Identity table and provider schema disagree | warning | `internal/live/identity` | "Identity table and provider schema disagree" |
| 0 | 0 | identity | Inconsistent conditional result types | error | `hcl` | "Inconsistent conditional result types" |
| 0 | 0 | identity | Incorrect condition type | error | `hcl` | "Incorrect condition type" |
| 0 | 0 | identity | Incorrect key type | error | `hcl` | "Incorrect key type" |
| 0 | 0 | identity | Invalid "path" attribute | error | `internal/configs` | "Invalid "path" attribute" |
| 0 | 0 | identity | Invalid "terraform" attribute | error | `internal/configs` | "Invalid "terraform" attribute" |
| 0 | 0 | identity | Invalid 'for' condition | error | `hcl` | "Invalid 'for' condition" |
| 0 | 0 | identity | Invalid attribute in static context | error | `internal/configs` | "Invalid attribute in static context" |
| 0 | 0 | identity | Invalid count | error | `internal/live/identity` | "Invalid count" |
| 0 | 0 | identity | Invalid default value for module argument | error | `internal/configs` | "Invalid default value for module argument" |
| 0 | 0 | identity | Invalid expanding argument value | error | `hcl` | "Invalid expanding argument value" |
| 0 | 0 | identity | Invalid for_each condition | error | `internal/live/identity` | "Invalid for_each condition" |
| 0 | 0 | identity | Invalid for_each key | error | `internal/live/identity` | "Invalid for_each key" |
| 0 | 0 | identity | Invalid for_each set | error | `internal/live/identity` | "Invalid for_each set" |
| 0 | 0 | identity | Invalid for_each value | error | `internal/live/identity` | "Invalid for_each value" |
| 0 | 0 | identity | Invalid function argument | error | `hcl` | "Invalid function argument" |
| 0 | 0 | identity | Invalid index | error | `hcl` | "Invalid index" |
| 0 | 0 | identity | Invalid index key | error | `internal/addrs` | "Invalid index key" |
| 0 | 0 | identity | Invalid nested splat expressions | error | `hcl` | "Invalid nested splat expressions" |
| 0 | 0 | identity | Invalid object key | error | `hcl` | "Invalid object key" |
| 0 | 0 | identity | Invalid path step | error | `hcl` | "Invalid path step" |
| 0 | 0 | identity | Invalid reference | error | `internal/addrs` | "Invalid reference" |
| 0 | 0 | identity | Invalid template interpolation value | error | `hcl` | "Invalid template interpolation value" |
| 0 | 0 | identity | Invalid value for input variable | error | `internal/configs` | "Invalid value for input variable" |
| 0 | 0 | identity | Iteration over non-iterable value | error | `hcl` | "Iteration over non-iterable value" |
| 0 | 0 | identity | Iteration over null value | error | `hcl` | "Iteration over null value" |
| 0 | 0 | identity | Missing map element | error | `hcl` | "Missing map element" |
| 0 | 0 | identity | No configuration to resolve | error | `internal/live/identity` | "No configuration to resolve" |
| 0 | 0 | identity | No configuration to scan | error | `internal/live/identity` | "No configuration to scan" |
| 0 | 0 | identity | Non-static lifecycle.enabled expression | error | `internal/live/identity` | "Non-static lifecycle.enabled expression" |
| 0 | 0 | identity | Non-string identity argument | error | `internal/live/identity` | "Non-string identity argument" |
| 0 | 0 | identity | Not an identity attribute | error | `internal/live/identity` | "Not an identity attribute" |
| 0 | 0 | identity | Not enough function arguments | error | `hcl` | "Not enough function arguments" |
| 0 | 0 | identity | Null condition | error | `hcl` | "Null condition" |
| 0 | 0 | identity | Null value as key | error | `hcl` | "Null value as key" |
| 0 | 0 | identity | Operation failed | error | `hcl` | "Operation failed" |
| 0 | 0 | identity | Per-element identity argument not resolvable | error | `internal/live/identity` | "Per-element identity argument not resolvable" |
| 0 | 0 | identity | Provider function in static context | error | `internal/configs` | "Provider function in static context" |
| 0 | 0 | identity | Reference to a module instance that does not exist | error | `internal/live/identity` | "Reference to a module instance that does not exist" |
| 0 | 0 | identity | Reference to a resource instance that does not exist | error | `internal/live/identity` | "Reference to a resource instance that does not exist" |
| 0 | 0 | identity | Reference to undeclared resource | error | `internal/live/identity` | "Reference to undeclared resource" |
| 0 | 0 | identity | Required variable not set | error | `internal/configs` | "Required variable not set" |
| 0 | 0 | identity | Reserved symbol name | error | `internal/addrs` | "Reserved symbol name" |
| - | - | identity | Resource in a resource group this estate does not declare | warning | `internal/live/identity` | live/MARKERS.md, "Granting an Azure estate" |
| 0 | 0 | identity | Resource type has no orphan recovery | warning | `internal/live/identity` | "Resource type has no orphan recovery" |
| - | - | identity | Rewritten identity argument not composable | error | `internal/live/identity` | "Rewritten identity argument not composable" |
| - | - | identity | Rewritten identity argument not known before apply | error | `internal/live/identity` | "Rewritten identity argument not known before apply" |
| 0 | 0 | identity | Secret-generating resource refused | error | `internal/live/identity` | "strict-secrets" |
| 0 | 0 | identity | Sensitive for_each expression | error | `internal/live/identity` | "Sensitive for_each expression" |
| 0 | 0 | identity | Sensitive lifecycle.enabled expression | error | `internal/live/identity` | "Sensitive lifecycle.enabled expression" |
| 0 | 0 | identity | Sensitive value not allowed | error | `internal/configs` | "Sensitive value not allowed" |
| 0 | 0 | identity | Splat of null value | error | `hcl` | "Splat of null value" |
| 0 | 0 | identity | Symbol library function in static context | error | `internal/configs` | "Symbol library function in static context" |
| 0 | 0 | identity | The identity table names something the provider does not have | error | `internal/live/identity` | "The identity table names something the provider does not have" |
| 0 | 0 | identity | Too many function arguments | error | `hcl` | "Too many function arguments" |
| 0 | 0 | identity | Unable to parse provider function | error | `internal/addrs` | "Unable to parse provider function" |
| 0 | 0 | identity | Unable to parse symbols function | error | `internal/addrs` | "Unable to parse symbols function" |
| 0 | 0 | identity | Unable to use variable in static context | error | `internal/configs` | "Unable to use variable in static context" |
| 0 | 0 | identity | Undefined local | error | `internal/configs` | "Undefined local" |
| 0 | 0 | identity | Undefined variable | error | `internal/configs` | "Undefined variable" |
| - | - | identity | Unknown identity escape | error | `internal/live/identity` | "Unknown identity escape" |
| 0 | 0 | identity | Unknown variable | error | `hcl` | "Unknown variable" |
| 0 | 0 | identity | Unsupported attribute | error | `hcl` | "Unsupported attribute" |
| 0 | 0 | identity | Unsupported each.value reference | error | `internal/live/identity` | "Unsupported each.value reference" |
| 0 | 0 | identity | Unusable data-source result | error | `internal/live/identity` | "Unusable data-source result" |
| 0 | 0 | identity | Variables not allowed | error | `hcl` | "Variables not allowed" |
| 0 | 0 | identity | for_each key cannot be recorded as a marker | error | `internal/live/identity` | live/MARKERS.md, "Ownership semantics" |
| 0 | 0 | identity | for_each over a resource that is not keyed | error | `internal/live/identity` | "for_each over a resource that is not keyed" |
| - | - | lint | arm-tag-limit | warning | `internal/live/lint` | "arm-tag-limit" |
| - | - | lint | aws-tag-count | error | `internal/live/lint` | "aws-tag-count" |
| 0 | 0 | lint | child-live-config | error | `internal/live/lint` | "child-live-config" |
| 0 | 0 | lint | for-each-key | error | `internal/live/lint` | "foreach-invalid-key" |
| - | - | lint | gcp-estate-label | error | `internal/live/lint` | "gcp-estate-label" |
| - | - | lint | gcp-label-count | error | `internal/live/lint` | "gcp-label-count" |
| - | - | lint | gcp-multi-project | warning | `internal/live/lint` | "gcp-multi-project" |
| 0 | 0 | lint | generate-name | error | `internal/live/lint` | "generate-name" |
| 0 | 0 | lint | ignore-changes | error | `internal/live/lint` | "ignore-changes" |
| - | - | lint | ignore-tags | error | `internal/live/lint` | "ignore-tags" |
| 0 | 0 | lint | module-provider-block | error | `internal/live/lint` | "module-provider-block" |
| 0 | 0 | lint | overlong-address | error | `internal/live/lint` | "overlong-address" |
| - | - | lint | policy-overwrite-at-key | error | `internal/live/lint` | "policy-overwrite-at-key" |
| 0 | 0 | lint | policy-scope | error | `internal/live/lint` | "policy-scope" |
| 0 | 0 | lint | policy-threshold | error | `internal/live/lint` | "policy-threshold" |
| 0 | 0 | lint | policy-verb | error | `internal/live/lint` | "policy-verb" |
| 0 | 0 | lint | receipt-leaf | error | `internal/live/lint` | live/RECEIPTS.md, "Guard 4. The leaf rule" |
| 0 | 0 | lint | receipt-secret | error | `internal/live/lint` | live/RECEIPTS.md, "Secrets discipline" |
| 0 | 0 | lint | receipt-value | error | `internal/live/lint` | live/RECEIPTS.md, "Guard 2. Hash-only values, and never SecureString" |
| 0 | 0 | lint | retry | error | `internal/live/lint` | "retry" |
| 0 | 0 | lint | state-backend | warning | `internal/live/lint` | "backend-block" / "cloud-block" |
| 0 | 0 | lint | strict-marker-repair | error | `internal/live/lint` | "strict-marker-repair" |
| 0 | 0 | lint | strict-markers | error | `internal/live/lint` | "strict-markers" |
| 0 | 0 | lint | strict-markers-unrecordable | error | `internal/live/lint` | "strict-markers-unrecordable" |
| 0 | 0 | lint | strict-no-source-create | error | `internal/live/lint` | "strict-no-source-create" |
| 0 | 0 | lint | strict-provider-change | error | `internal/live/lint` | "strict-provider-change" |
| 0 | 0 | lint | strict-secrets | error | `internal/live/lint` | "strict-secrets" |
| 0 | 0 | lint | strict-secrets-ssm | error | `internal/live/lint` | "strict-secrets-ssm" |
| 0 | 0 | lint | undeclared-provider-alias | error | `internal/live/lint` | "undeclared-provider-alias" |
| - | - | projection | A removed label or annotation cannot be removed | error | `internal/live/projection` | "A removed label or annotation cannot be removed" |
| - | - | projection | An admission policy refused this run's record write | error | `internal/live/projection` | "An admission policy refused this run's record write" |
| - | - | projection | An estate cannot read its own outputs this way | error | `internal/live/projection` | "An estate cannot read its own outputs this way" |
| - | - | projection | Another estate has not recorded this output | error | `internal/live/projection` | "Another estate has not recorded this output" |
| - | - | projection | Another estate's plan has no such output | error | `internal/live/projection` | "Another estate's plan has no such output" |
| - | - | projection | Another estate's planned output is known only after apply | error | `internal/live/projection` | "Another estate's planned output is known only after apply" |
| - | - | projection | Another estate's planned output is sensitive | error | `internal/live/projection` | "Another estate's planned output is sensitive" |
| - | - | projection | Argument values could not be recorded | error | `internal/live/projection` | "Argument values could not be recorded" |
| - | - | projection | Cannot clear the destroyed estate's remaining records | error | `internal/live/projection` | "Cannot clear the destroyed estate's remaining records" |
| - | - | projection | Cannot confirm the destroy removed every record | error | `internal/live/projection` | "Cannot confirm the destroy removed every record" |
| - | - | projection | Cannot decode a persisted record | error | `internal/live/projection` | "Cannot decode a persisted record" |
| - | - | projection | Cannot encode a deposed object | error | `internal/live/projection` | "Cannot encode a deposed object" |
| - | - | projection | Cannot encode a projected object | error | `internal/live/projection` | "Cannot encode a projected object" |
| - | - | projection | Cannot import for projection | error | `internal/live/projection` | "Cannot import for projection" |
| - | - | projection | Cannot list the record store | error | `internal/live/projection` | "Cannot list the record store" |
| - | - | projection | Cannot merge ownership markers into this azapi body value | warning | `internal/live/projection` | "Cannot merge ownership markers into this azapi body value" |
| - | - | projection | Cannot merge ownership markers into this labels value | error | `internal/live/projection` | "Cannot merge ownership markers into this labels value" |
| - | - | projection | Cannot merge ownership markers into this manifest value | error | `internal/live/projection` | "Cannot merge ownership markers into this manifest value" |
| - | - | projection | Cannot merge ownership markers into this metadata block | error | `internal/live/projection` | "Cannot merge ownership markers into this metadata block" |
| - | - | projection | Cannot merge ownership markers into this tags value | error | `internal/live/projection` | "Cannot merge ownership markers into this tags value" |
| - | - | projection | Cannot merge the address annotation into this annotations value | error | `internal/live/projection` | "Cannot merge the address annotation into this annotations value" |
| - | - | projection | Cannot persist a record | error | `internal/live/projection` | "Cannot persist a record" |
| - | - | projection | Cannot read a located record | error | `internal/live/projection` | "Cannot read a located record" |
| - | - | projection | Cannot read a parent's identity from the projection | error | `internal/live/projection` | "Cannot read a parent's identity from the projection" |
| - | - | projection | Cannot read a persisted record | error | `internal/live/projection` | "Cannot read a persisted record" |
| - | - | projection | Cannot read a recorded deposed object | error | `internal/live/projection` | "Cannot read a recorded deposed object" |
| - | - | projection | Cannot read another estate's outputs | error | `internal/live/projection` | "Cannot read another estate's outputs" |
| - | - | projection | Cannot read for projection | error | `internal/live/projection` | "Cannot read for projection" |
| - | - | projection | Cannot record a located identity | error | `internal/live/projection` | "Cannot record a located identity" |
| - | - | projection | Cannot set ownership markers on a marked configuration value | error | `internal/live/projection` | "Cannot set ownership markers on a marked configuration value" |
| - | - | projection | Cannot set ownership markers on a marked manifest value | error | `internal/live/projection` | "Cannot set ownership markers on a marked manifest value" |
| - | - | projection | Cannot set ownership markers on a marked metadata block | error | `internal/live/projection` | "Cannot set ownership markers on a marked metadata block" |
| - | - | projection | Cannot set ownership markers on an unresolved labels value | error | `internal/live/projection` | "Cannot set ownership markers on an unresolved labels value" |
| - | - | projection | Cannot set ownership markers on an unresolved manifest value | error | `internal/live/projection` | "Cannot set ownership markers on an unresolved manifest value" |
| - | - | projection | Cannot set ownership markers on an unresolved metadata block | error | `internal/live/projection` | "Cannot set ownership markers on an unresolved metadata block" |
| - | - | projection | Cannot set ownership markers on an unresolved tags value | error | `internal/live/projection` | "Cannot set ownership markers on an unresolved tags value" |
| - | - | projection | Cannot set the address annotation on an unresolved annotations value | error | `internal/live/projection` | "Cannot set the address annotation on an unresolved annotations value" |
| - | - | projection | Cannot set the field manager on an unresolved value | error | `internal/live/projection` | "Cannot set the field manager on an unresolved value" |
| - | - | projection | Cannot tell where an azapi resource carries its tags | error | `internal/live/projection` | "Cannot tell where an azapi resource carries its tags" |
| - | - | projection | Could not write the discovery hint | error | `internal/live/projection` | "Could not write the discovery hint" |
| - | - | projection | Could not write the local state file | error | `internal/live/projection` | "Could not write the local state file" |
| - | - | projection | Created object is not marked | error | `internal/live/projection` | "Created object is not marked" |
| - | - | projection | Cyclic parent-derived identities | error | `internal/live/projection` | "Cyclic parent-derived identities" |
| - | - | projection | Empty import identity | error | `internal/live/projection` | "Empty import identity" |
| - | - | projection | Identity not resolvable, and the marker carries no address | error | `internal/live/projection` | "Identity not resolvable, and the marker carries no address" |
| - | - | projection | Ignoring an additional imported object | error | `internal/live/projection` | "Ignoring an additional imported object" |
| - | - | projection | Import reported absence as an error | error | `internal/live/projection` | "Import reported absence as an error" |
| - | - | projection | Live object marked for another owner at the declared id would be overwritten | error | `internal/live/projection` | "Live object marked for another owner at the declared id would be overwritten" |
| - | - | projection | Live resource listed but not importable | error | `internal/live/projection` | "Live resource listed but not importable" |
| - | - | projection | Live resource marked for another address | error | `internal/live/projection` | "Live resource marked for another address" |
| - | - | projection | Live resource outside this estate | error | `internal/live/projection` | "Live resource outside this estate" |
| - | - | projection | Live resource verified but not importable | error | `internal/live/projection` | "Live resource verified but not importable" |
| - | - | projection | Located identity could not be recorded | error | `internal/live/projection` | "Located identity could not be recorded" |
| - | - | projection | No configuration to project | error | `internal/live/projection` | "No configuration to project" |
| - | - | projection | No configured provider serves a removed resource | error | `internal/live/projection` | "No configured provider serves a removed resource" |
| - | - | projection | No identity resolutions to project | error | `internal/live/projection` | "No identity resolutions to project" |
| - | - | projection | No provider access | error | `internal/live/projection` | "No provider access" |
| - | - | projection | No provider for a deposed object | error | `internal/live/projection` | "No provider for a deposed object" |
| - | - | projection | No provider for an undeclared resource | error | `internal/live/projection` | "No provider for an undeclared resource" |
| - | - | projection | No record kept for a resource with no ownership marker | warning | `internal/live/projection` | "No record kept for a resource with no ownership marker" |
| - | - | projection | No source for this instance's identity | error | `internal/live/projection` | "No source for this instance's identity" |
| - | - | projection | No state returned by the provider | error | `internal/live/projection` | "No state returned by the provider" |
| - | - | projection | Object would be created without its marker | error | `internal/live/projection` | "Object would be created without its marker" |
| - | - | projection | Ownership marker conflict | error | `internal/live/projection` | "Ownership marker conflict" |
| - | - | projection | Ownership marker is not a legal field manager name | error | `internal/live/projection` | "Ownership marker is not a legal field manager name" |
| - | - | projection | Ownership marker is not a legal label value | error | `internal/live/projection` | "Ownership marker is not a legal label value" |
| - | - | projection | Ownership marker was not stored | error | `internal/live/projection` | "Ownership marker was not stored" |
| - | - | projection | Ownership markers not set on an azapi resource type not known to take tags | warning | `internal/live/projection` | "Ownership markers not set on an azapi resource type not known to take tags" |
| - | - | projection | Ownership markers not set on an azapi resource whose provider default_tags are not known | warning | `internal/live/projection` | "Ownership markers not set on an azapi resource whose provider default_tags are not known" |
| - | - | projection | Parent-derived identity with no formula | error | `internal/live/projection` | "Parent-derived identity with no formula" |
| - | - | projection | Persisted record does not match the current schema | error | `internal/live/projection` | "Persisted record does not match the current schema" |
| - | - | projection | Provider default labels not known at plan time | warning | `internal/live/projection` | "Provider default labels not known at plan time" |
| - | - | projection | Provider produced an invalid object | error | `internal/live/projection` | "Provider produced an invalid object" |
| - | - | projection | Provider unavailable | error | `internal/live/projection` | "Provider unavailable" |
| - | - | projection | Provisioner record could not be read | error | `internal/live/projection` | "Provisioner record could not be read" |
| - | - | projection | Read reported absence as an identity error | error | `internal/live/projection` | "Read reported absence as an identity error" |
| - | - | projection | Record does not match the live marker | error | `internal/live/projection` | "Record does not match the live marker" |
| - | - | projection | Record store write conflict | error | `internal/live/projection` | "Record store write conflict" |
| - | - | projection | Record store write failed | error | `internal/live/projection` | "Record store write failed" |
| - | - | projection | Record-backed instance with no record store | error | `internal/live/projection` | "Record-backed instance with no record store" |
| - | - | projection | Record-located instance with no record store | error | `internal/live/projection` | "Record-located instance with no record store" |
| - | - | projection | Residue record could not be read | error | `internal/live/projection` | "Residue record could not be read" |
| - | - | projection | Resolved instance missing from the configuration | error | `internal/live/projection` | "Resolved instance missing from the configuration" |
| - | - | projection | Resource type has no classic Importer | error | `internal/live/projection` | "Resource type has no classic Importer" |
| - | - | projection | SSM secrets contract assertion waived | warning | `internal/live/projection` | "SSM secrets contract assertion waived" |
| - | - | projection | Secret parameters close to SSM's ceiling | warning | `internal/live/projection` | "Secret parameters close to SSM's ceiling" |
| - | - | projection | Secret parameters not counted from the plan | warning | `internal/live/projection` | "Secret parameters not counted from the plan" |
| - | - | projection | Secret value in SSM's advanced tier | warning | `internal/live/projection` | "Secret value in SSM's advanced tier" |
| - | - | projection | Several moved-from addresses hold a record | error | `internal/live/projection` | "Several moved-from addresses hold a record" |
| - | - | projection | The destroy left record-backed instances behind | error | `internal/live/projection` | "The destroy left record-backed instances behind" |
| - | - | projection | The estate boundary policy refused this run's record write | error | `internal/live/projection` | "The estate boundary policy refused this run's record write" |
| - | - | projection | The record store contradicts itself about a record | error | `internal/live/projection` | "The record store contradicts itself about a record" |
| - | - | projection | This estate does not declare that it reads another estate's outputs | error | `internal/live/projection` | "This estate does not declare that it reads another estate's outputs" |
| - | - | projection | This estate may not read another estate's outputs | error | `internal/live/projection` | "This estate may not read another estate's outputs" |
| - | - | projection | Too many secret parameters for SSM | error | `internal/live/projection` | "Too many secret parameters for SSM" |
| - | - | projection | Unlabelled live object holds the declared name | error | `internal/live/projection` | "Unlabelled live object holds the declared name" |
| - | - | projection | Unmarked live object at the declared id would be overwritten | error | `internal/live/projection` | "Unmarked live object at the declared id would be overwritten" |
| - | - | projection | Unrecorded live object at a declared identity | warning | `internal/live/projection` | "Unrecorded live object at a declared identity" |
| - | - | projection | Unsupported resource type for the provider | error | `internal/live/projection` | "Unsupported resource type for the provider" |
| - | - | projection | Values from another estate are as of its last apply | warning | `internal/live/projection` | "Values from another estate are as of its last apply" |
| - | - | projection | Values from another estate are as that estate's plan proposes them | warning | `internal/live/projection` | "Values from another estate are as that estate's plan proposes them" |
| - | - | projection | Workspaces share this estate's records | error | `internal/live/projection` | "Workspaces share this estate's records" |
| 0 | 0 | stamp | Ownership marker conflict | error | `internal/live/stamp` | "Ownership marker conflict" |
| 0 | 0 | stamp | Ownership markers not stamped | error | `internal/live/stamp` | "Ownership markers not stamped" |

**320 refusals**, from every registry the live path has: `internal/live/lint`'s rule table, and `internal/live/identity`'s, `internal/live/passthrough`'s, `internal/live/stamp`'s and `internal/live/discovery`'s. A refusal blocking nothing is not an error in this table - it is the interesting end of it, and a set assembled by watching output could never contain one. **Severity** is `error` (fatal, stops the run) unless marked `warning`. Five layers can declare `warning` today: a lint rule (GitHub issue #214's `state-backend`), an identity registry entry marked as a warning, a discovery refusal, whose severity is read from the same call the diagnostic is built from, a dataread refusal belonging to the root-output demand class, which costs one output its prior value rather than the run, and a projection registry entry marked as a warning (GitHub issue #1371's notice that a value read from another estate is as of its last apply). A `warning` does not stop the run - it says this run saw less than the whole picture, or found something outside its own coverage - so it is not a blocker and should not be ranked as one.

Counts are from `live/corpus-refusals.json`, over the corpus that artifact names. Read them as a ranking and not as a rate: the corpus leans on module `examples/`, which use variables, conditionals and `dynamic` blocks harder than an ordinary estate does. A dash means the refusal is in the registries but was not measured. Every `stamp` and `discovery` row shows one: those two passes need a cloud, so no corpus run reaches them.
<!-- limits-gen:end refusal-table -->

**The entries below** are the refusals with no hand-written treatment of
their own. Each heading is exactly what that refusal's `DocsRef` points at,
so a refusal in one of the registries always has somewhere to be read
about: `internal/live/check`'s `TestEveryRefusalDocsRefIsResolvable` fails
when one points at a heading nobody wrote.

Two limits on that, stated rather than left to be discovered. The
documentation for four refusals lives outside this file. Three
receipt rules in `live/RECEIPTS.md` and the marker character-set rule
in `live/MARKERS.md` - and the table's "Documented at" column says so. And
the guarantee is over the registries, not over the source: what keeps a new
diagnostic from escaping them is each package's own `refusalscan` test, not
this section.

(The headings here are `####` rather than `###` on purpose. `###` is
reserved for the limits wing's fixture directories, and
`TestLimitationsDocCoversDirs` requires one to exist for each.)

<!-- limits-gen:begin refusal-entries -->
#### Resolves at plan time via a data-source read

**What.** Not a refusal: live-check's finding for a data-source reference in an identity-bearing position that a live-plan resolves by reading the data source before resolution. No edit to the configuration is needed, but the read itself has not been performed - it can still fail at plan time.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked 117 configurations in the measured corpus, at 6073 sites.

#### Unmarked apply of a marker-only resource

**What.** Markers could not be written, on a resource whose instances can only ever be found by their ownership marker. It is the error form of the warning above - "Ownership markers not stamped" - because applying this one unmarked would create a live object no later run could recognise as this estate's. Fires at two seams that answer the identical question from the same schema predicate (markers.Taggable): as a plan-time error, before a plan is ever approved (internal/command's live_plan.go and live_mode.go - GitHub issue #950, the node-path equivalent of the HCL-rewriting stamp's own plan-time refusal, which issue #644/#944 retired with no replacement until #950 restored one), and as this same finding in the offline `choudoufu live-check` report (internal/live/check's NodeStampUnmarkedApply, issue #454's port), for a configuration nobody has planned yet. A needs-discovery instance whose estate record already holds an identity (issue #364) is exempt from the plan-time form, and so is one this run's -target/-exclude leaves out of the plan graph (issue #1203), since that block will not be applied at all. Since issue #1637 (ruled 2026-09-27) the plan-time form also steps aside when this run's record store is writable and the type's identity is one the apply can record: the apply writes that record, and later runs find the object by it. Writability is proved by a write (the store's sentinel is rewritten unchanged), so a store this run may only read, or no store at all, still refuses. The offline report has no store and still reports every site.

**Where.** The stamp pass, raised by `internal/live/stamp`.

**How often.** Blocked 30 configurations in the measured corpus, at 55 sites.

#### Non-static identity argument

**What.** An identity argument cannot be evaluated from configuration alone, including an impure call reached through a local or written in .tf.json.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 24 configurations in the measured corpus, at 85 sites.

#### Unable to compute static value

**What.** Something an identity argument, a count or a for_each depends on could not be computed. It is the trailing half of another refusal: the diagnostic before it names what actually failed, and this one names the chain that led there.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked 23 configurations in the measured corpus, at 430 sites.

#### Dynamic value in static context

**What.** An identity argument, a count or a for_each reads a value that only exists once something has been applied: another resource's attribute, or a data source. It is the catch-all of the static-context checks - a module output and a provider function each get their own refusal instead.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked 22 configurations in the measured corpus, at 208 sites.

#### Non-static for_each expression

**What.** A for_each expression cannot be resolved from configuration alone - computed from another resource's attributes, or reading a root that is not statically evaluable.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 18 configurations in the measured corpus, at 70 sites.

#### Unresolvable identity

**What.** An identity could not be built because a reference it depends on failed; the reference's own error explains why.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 16 configurations in the measured corpus, at 88 sites.

#### Identity not resolvable from configuration

**What.** An identity argument reads something resolution cannot follow: a value through a function or operator, an indexed or two-step traversal, an ephemeral resource, or a root it does not evaluate.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 12 configurations in the measured corpus, at 32 sites.

#### Ambiguous list-valued identity argument

**What.** A Component.SoleElement identity argument is a statically-written list or set construct with zero elements or more than one, or more than one of the alternation's candidate arguments genuinely carries a value at once; the AWS API, not the configuration's own list order, decides how more than one value composes, so this package will not guess which one to use.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 11 configurations in the measured corpus, at 55 sites.

#### Non-static count expression

**What.** A count expression evaluates to null, or to a value not knowable from configuration alone.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 11 configurations in the measured corpus, at 52 sites.

#### Data source not readable before resolution

**What.** A data source's value is needed to resolve an identity, a count or a for_each, but the data source depends on a managed resource, names one in depends_on, or has an argument that is not statically evaluable, so it cannot be read before the plan.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked 6 configurations in the measured corpus, at 16 sites.

#### Identity argument not set

**What.** The argument carrying this type's identity has no value - most often a *_prefix argument used in place of the name itself.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 5 configurations in the measured corpus, at 8 sites.

#### Module output not supported in static context

**What.** An identity argument, a count or a for_each reads a child module's output that cannot be read from configuration. An output is read through its own expression in the child, so one computed from the child's variables and locals resolves; this refuses where that expression reads something not statically knowable (a managed resource's attribute, an unread data source, a provider function), where the output is sensitive, where the reference names no single instance's output (a whole module, an unindexed repeated call, or an instance the call does not expand to), and where the module tree is not built yet (a module source, a backend, an encryption block).

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked 4 configurations in the measured corpus, at 5 sites.

#### Null identity argument

**What.** An identity argument evaluates to null.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 2 configurations in the measured corpus, at 2 sites.

#### Resource type outside the live-markers subset

**What.** The type is absent from the admission table, and neither the provider's identity schema nor the configuration's own arguments settle its identity.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 2 configurations in the measured corpus, at 2 sites.

**Full entry.** `live/LIMITATIONS.md`, "unadmitted-type" - hand-written, and the authority on this refusal.

#### Data source provider not configurable

**What.** A data source the phase must read belongs to a provider configuration that cannot be built before the plan: its provider block needs full evaluation, or the provider's own configure call refused - bad or missing credentials land here, quoted.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked 1 configuration in the measured corpus, at 10 sites.

#### Invalid operand

**What.** An operator inside a statically evaluated expression was given an operand of the wrong type - arithmetic on a string, for instance.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked 1 configuration in the measured corpus, at 4 sites.

#### Sensitive count expression

**What.** A count expression reads an ephemeral value; the instance keys it produces become marker values. A sensitive count is unmarked, as stock does, since keys 0..n-1 disclose nothing.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 1 configuration in the measured corpus, at 1 site.

#### Two resources with the same identity

**What.** Two resource blocks resolve to one identity, so one live object would have two owners.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked 1 configuration in the measured corpus, at 1 site.

**Full entry.** `live/LIMITATIONS.md`, "duplicate-identity" - hand-written, and the authority on this refusal.

#### Cross-stack outputs unavailable

**What.** A tfe_outputs value the phase must read has no auth surface available: no token argument, no TFE_TOKEN environment variable, and no credentials entry for its host in the CLI configuration (checked offline, at read time, before any read is attempted); or the read itself failed - workspace not found, no current state version, insufficient permissions - quoted from the provider.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked no configuration in the measured corpus.

#### Cross-stack state unavailable

**What.** A terraform_remote_state value the phase must read could not be read from its backend: the backend type is not one this binary links, the backend could not be configured or reached, no state exists for the named key or workspace, or the state snapshot could not be decoded (a newer format, or encryption this fork cannot open) - quoted from the backend at read time.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked no configuration in the measured corpus.

#### Data source outside this run's -target scope

**What.** A data source the phase would otherwise read is outside the set of resource blocks this run's -target or -exclude leaves in the plan graph. It is not read, and nothing is refused over it: the plan does not act on that block either.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked no configuration in the measured corpus.

#### Data source provider manages no live object here

**What.** A data source the phase must read belongs to a provider this configuration manages no live object through, so a pre-plan read of it would not be one more read of an API the projection already reads - and a provider reached only through its data sources may run a program on the machine running the plan (data "external"). For a source an identity needs, this refuses the run. For a source only a root output's value reaches, the read is skipped and the output shows its planned value as new; nothing else in the run is affected. The cross-stack sources - tfe_outputs, terraform_remote_state and, for a source an identity or a provider block needs, terraform_estate_outputs - are exempt: each reads another stack's recorded outputs and carries its own read-time refusals. A root output's prior value comes from this estate's own record, never from another estate's.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked no configuration in the measured corpus.

#### Data source read failed

**What.** The provider returned an error for a pre-resolution data-source read, quoted verbatim. Fatal for the run: resolution built on a missing value would plan to create things that exist.

**Where.** The dataread pass, raised by `internal/live/dataread`.

**How often.** Blocked no configuration in the measured corpus.

#### Address too long to carry an ownership marker

**What.** A resource instance's address, escaped for a tag value, is longer than the tofu-address tag and its continuations can hold, so no live object can carry it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

**Full entry.** `live/LIMITATIONS.md`, "overlong-address" - hand-written, and the authority on this refusal.

#### Annotated with a live Helm release, not in its manifest

**What.** The Kubernetes sweep found an object carrying the estate's label and Helm's meta.helm.sh/release-name annotation, naming a release that still exists, whose manifest does not list it (GitHub issue #1738 item 4, ruled 2026-09-30). The release's latest record and its last deployed one are read metadata-first and decoded the way Helm's storage driver wrote them, and the object is matched on kind, namespace (the release's, for a document that gives none) and name. Unmatched, it is not the release's, so it is not reported as controller-held; it is not proposed for destroy either, so a wrong match can only ever raise this warning. A chart that dropped the object under helm.sh/resource-policy: keep, or a copy of a Helm object's YAML applied by hand, leaves it in this state. A record that cannot be read or decoded holds the object instead. A warning: the plan is unchanged by it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Azure Resource Graph throttled the sweep

**What.** The Azure leg of the estate sweep (GitHub issue #1120) queries Azure Resource Graph once per subscription the estate's resources resolve to, and Resource Graph answered one of those queries 429 past the waits its Retry-After and x-ms-user-quota-resets-after headers allow (four waits, none longer than a minute). What the estate marks in that subscription is unknown, and a plan made without it would propose no removal there however many blocks were deleted, so the plan is refused, naming the subscription; plan again once the caller's Resource Graph quota has recovered.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Azure subscription not covered by any provider block

**What.** The Azure leg of the estate sweep (GitHub issue #1120) queries every subscription the estate's resources resolve to, with the credential of the azurerm or azapi provider block that names it. A declared resource's ARM id names a subscription no provider block of the configuration names, so no credential was set to query it. A warning naming the subscription, and an incomplete sweep rather than an empty one: a resource the estate marks there whose block was deleted is not proposed for removal. Adding a provider block (an alias will do) whose subscription_id is that subscription covers it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Azure subscription not readable by the sweep

**What.** The Azure leg of the estate sweep (GitHub issue #1120) asked Azure Resource Graph about one subscription the estate's resources resolve to, and the credential cannot read it: no role assignment grants read on it, it does not exist, or it belongs to a tenant the token was not issued for (Resource Graph's NoValidSubscriptionsInQueryRequest, ARM's AuthorizationFailed, SubscriptionNotFound, InvalidSubscriptionId, InvalidAuthenticationTokenTenant, or any 403). One query per subscription is what makes this visible: asked about several at once, Resource Graph leaves an unreadable one out without saying so. A warning naming the subscription and the credential, and an incomplete sweep rather than an empty one: a resource the estate marks there whose block was deleted is not proposed for removal until a run can read it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Azure sweep unavailable

**What.** The Azure leg of the estate sweep (GitHub issue #1120) could not query one subscription for a reason none of the other Azure summaries names: no Resource Graph client could be built from an azurerm or azapi provider block (it names no credential the sweep can use, or sets a connection argument from a sensitive value), the provider block names no subscription, Resource Graph answered an error it does not classify, or a page after the first failed, in which case the pages already read are discarded rather than used. A warning, and an incomplete sweep rather than an empty one: a resource the estate marks there whose block was deleted is not proposed for removal until a run can read it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot list the record store

**What.** The record-orphan-read leg (issue #364 ruling item 1) could not list the estate's record store to find untaggable resources whose configuration block was removed - an unreachable store, or a permissions problem underneath it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cloud Control identifier could not be composed

**What.** A live resource was listed, but the primary identifier Cloud Control needs to describe it could not be assembled from what the list returned.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Content match found more than one live candidate

**What.** A declared instance of a type with no tags argument (issue #272) has more than one live object carrying the same value its own identity-bearing argument names, so content match cannot tell which one is this instance's. Binding either would risk adopting the other's resource, so none was bound.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cross-type marker on an undeclared type

**What.** The estate-wide sweep found a live resource of a type this configuration declares no instance of, carrying this estate's ownership marker for an address of another type - ordinarily a tag AWS copied from a marked resource onto a dependent object it created for it. A warning: nothing in the run binds it, destroys it or retags it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Delete accepted, object not gone

**What.** An apply deleted a Kubernetes object and the API server accepted the delete without finishing it (GitHub issue #1184): a finalizer turns DELETE into a request, so the server sets metadata.deletionTimestamp, answers success, and the object stays until the controller that owns the finalizer removes it. A provider delete that does not wait then prints "Destruction complete" and the run counts the object destroyed, exactly as stock does, and both lines are left as they are. After the apply, for each kind the run deleted anything of, the estate's objects of that kind are listed once by the tofu-estate label, and every object this run deleted that is still there with a deletionTimestamp is named in this one warning with its finalizers. A warning, never an error: the exit code is the apply's. A terminating object keeps its label, so the next plan proposes destroying it again until it is gone. A run that deleted no Kubernetes object asks the cluster nothing. It is raised after an apply that finished without errors, never by a plan, and only for Kubernetes: no other API reports an accepted, unfinished delete in a listing this fork already makes.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Direct read could not settle a tag-index-lagged instance

**What.** A declared instance of a type whose live ARN can be composed from configuration alone (issue #1046) went unbound while the estate's tag index held no marker for its address and this run listed unreadable objects of its type. A targeted direct read at the composed identity either could not be attempted or found a live object that does not carry this estate's marker for this address, so this run refuses rather than propose a create the provider would reject.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Failed to list a resource type

**What.** Listing one resource type failed - most often a permission the run does not have, or a service not available in the region. Discovery continues with the types it could list, so an estate spanning that type is only partly seen.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Field hand-over from Terraform failed

**What.** GitHub issue #1863: a planned update hands a field-granular Kubernetes instance's fields from stock's default field manager, Terraform, to this estate's, choudoufu:<estate>, and moving the ownership on the live object before the apply failed (the object could not be read or patched). A warning: the apply goes ahead, the estate's write then shares the fields with Terraform as it did before the hand-over existed, and where a value differs the API server's conflict names Terraform.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Field owned by another estate

**What.** GitHub issue #1191: a field-granular Kubernetes block (kubernetes_labels, kubernetes_annotations, kubernetes_env, the *_v1_data types, kubernetes_node_taint) plans to write a field another estate's field manager, choudoufu:<other>, owns on the live object. A warning: the API server refuses the apply with a conflict naming that manager, and this names the estate before the apply does.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Field owners unavailable

**What.** GitHub issue #1191: the object a field-granular Kubernetes block patches could not be read back for its metadata.managedFields, so whether the write meets another estate's fields is unknown. A coverage gap: the plan stands and the API server answers at apply.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Field shared with the stock field manager

**What.** GitHub issue #1863: a field-granular Kubernetes block plans a create over fields stock's default field manager, Terraform, already owns on the object, and this estate's records hold no evidence the block was migrated from a stock state file. The fields are not taken over: the apply shares them with Terraform. Running live-import -approve against the stock state file records the migration, and the next plan hands the fields over.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Field-granular removals deferred

**What.** GitHub issue #1863: this estate's field manager owns fields no configured block names, and a field-granular block's object cannot be named yet (its name or kind is unknown until apply), so any of those fields may be that block's. No removal is proposed this run; the next plan in which every such block's object is known proposes it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Fields owned by this estate's field manager not proposed for removal

**What.** GitHub issue #1863: this estate's field manager, choudoufu:<estate>, owns fields on an object no block of the configuration names, and the fields are not exactly one field-granular type's (they are none of the six types' fields, two types' fields, or env in more than one container). A removal is an apply under that manager, and one planned for the wrong type would release the wrong fields, so nothing is proposed and the objects are named.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Force refused over another estate's field

**What.** GitHub issue #1191 and #1106 section 3: a field-granular Kubernetes block sets force = true and plans to write a field another estate's field manager, choudoufu:<other>, owns. Forcing would move the field across the estate boundary with a flag, so the plan stops with nothing applied, naming the owning estate. Force against a manager that is not an estate's keeps its ordinary meaning.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### GCP resource carries this estate's label and no declared address

**What.** GitHub issue #1119: a GCP resource carries the estate's tofu-estate label and a tofu-address label the configuration does not declare. A GCP address label is matched, never decoded, so it is reported and never planned for removal here; a deleted block's record is what proposes the removal.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### GCP sweep incomplete

**What.** GitHub issue #1119: the GCP leg could not search one project for the estate's label: the Cloud Asset API is not enabled there, the credential lacks cloudasset.assets.searchAllResources, a page failed part way, or no project is known. A gap in coverage, never a wrong plan.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### GCP type list incomplete

**What.** INTENTIUS/choudoufu#2264: a declared google type is listed through its own service so that two objects claiming one address are both seen, and this run could not make that list: a scope the configuration cannot name, or a list call that failed (a disabled service, a missing permission). Its declared instances are bound from the Cloud Asset Inventory index instead, which can lag a create, so a second object from a concurrent apply may not be reported as a collision until a later plan. The plan itself stands; this is a gap in coverage. To clear it, write the instance's project and location (and any parent, such as a crypto key's key_ring) as literals in its block or the provider block, enable the type's service in each project the estate names, and grant the principal the type's list permission (live/gcp/COMPATIBILITY.md lists them).

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Incomplete sweep for undeclared resources

**What.** The estate-wide sweep could not cover every admitted type, so an owned-but-undeclared resource may exist that this run did not find. A removal plan built on it is not a complete reconciliation. When the cause is the run's own credential - Cloud Control answered AccessDeniedException for a type's list handler - every such type, across every provider configuration the run sweeps through, is reported in one warning naming the count, the first five types and the IAM action pattern to grant, with every denied type, its provider configuration and its action in the log at TF_LOG=WARN (GitHub issues #1052, #1513); a listing that failed for any other reason keeps its own warning.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Indistinguishable instances without per-instance markers

**What.** Several live resources carry one address marker for a count-expanded or for_each-expanded block, with no tofu-slot marker to tell them apart, so which instance is which cannot be decided.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Invalid estate name

**What.** The estate name does not match the tofu-estate marker grammar (a lowercase letter, then letters, digits or hyphens, at most 128 characters).

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Kubernetes API server rejected the planned object

**What.** The plan proposes to create or update a kubernetes_manifest object and the API server, asked to write exactly that object with dryRun=All (GitHub issue #1081, item 3), refused it: the kind's schema, the server's own validation, or an admission policy such as live/kubernetes/estate-boundary.yaml said no, in the words quoted. Nothing was written. The plan exits non-zero and nothing is applied, since the apply would fail at this object with the same answer after writing whatever came before it. live-check is offline and does not raise it; a built-in type's block is not submitted (the mapping from its schema shape to the API object is the provider's own), so this covers the manifest shape only.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Kubernetes dry run unavailable

**What.** A planned kubernetes_manifest create or update could not be dry-run against the API server: the server could not be reached, answered with a server-side failure, or the planned manifest holds values not known until apply. Reported as a warning; the plan stands on the provider's own validation and the apply is the next thing that asks the server.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Kubernetes kind could not be verified

**What.** A kubernetes_manifest block names an apiVersion and kind, the cluster answered API discovery for the sweep, but the one request asking whether it serves that exact group-version failed. Reported as a warning and the block stands: a cluster that cannot answer is never grounds to refuse a block, and the provider asks the same question when it plans it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Kubernetes kind not served by the cluster

**What.** A kubernetes_manifest block names an apiVersion and kind the cluster does not serve - the CustomResourceDefinition is not installed, or is served at another version (GitHub issue #1079's fourth ruling). Refused by name at the plan's first cluster contact, naming the block, the kind, the apiVersion and the CRD that would have to be installed, ahead of the provider's own error when it asks the cluster for a schema it has not got. live-check, which is offline, cannot ask the cluster and does not raise it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Kubernetes sweep denied

**What.** The Kubernetes leg of the estate sweep (GitHub issue #1065) could list the cluster, but its list call was refused by RBAC for one or more kinds - the identity running this estate lacks `list` on that kind (GitHub issue #1582), the Kubernetes counterpart of AWS's AccessDeniedException grouping under "Incomplete sweep for undeclared resources". Reported once for the whole run, naming the count of denied kinds, the first five and the verb, resource and scope (cluster-wide or one namespace) the server's own message named for each, with every denied kind logged the same way at TF_LOG=WARN. The plan still runs; a resource of a denied kind that this estate owns but no longer declares is not proposed for removal until the grant is fixed and a run can list it. A list call that fails for any other reason stays a LIST_FAILED sweep gap with no warning of its own, exactly as before this ruling.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Kubernetes sweep unavailable

**What.** The Kubernetes leg of the estate sweep (GitHub issue #1065) could not list the cluster: API discovery failed, or no client could be built from the provider block's connection arguments. The warning says which of four things happened (GitHub issue #1114), because on EKS they are not the same problem and used to read alike: the provider configuration supplies no credential at all and the cluster refused an anonymous request; the exec credential plugin - `aws eks get-token`, or aws-iam-authenticator - did not produce a credential, so the cluster was never asked; the cluster answered and would not authenticate the credential it was given, which is the access entry rather than the plugin; or the cluster did not answer at all. The plan still runs, with no Kubernetes object owned by this estate listed, so an object whose block was deleted is not proposed for removal until a run can list it. Reported as a warning; every affected type is a sweep gap in the report.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Listed resource matched more than one tagged resource

**What.** A live resource was listed with no ownership marker of its own, and its identifier matched more than one resource in the estate's tag index whose marker names this very type. Attaching either one's tags would risk adopting the other's resource, so none was attached.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Listed resource with no identity

**What.** A live resource carries this estate's markers but the listing returned nothing that identifies it, so it cannot be bound to a configuration address.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Listed resource with no readable name

**What.** A live resource of a type this fork recognises by its account-unique name was listed with no readable name at the property the CloudFormation schema says carries it, so it cannot be compared against the configuration - and the type has no tags argument to fall back on.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Listed resource with no tags

**What.** A live resource was listed with no tags at all where markers were expected, so ownership cannot be read from it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Live resource displaced from the address it is marked for

**What.** A live resource carries this estate's marker for an address the configuration still declares, but the identity that address resolves to names a different live resource - so two resources answer to one address. Nothing is proposed for it on that address's behalf; a human says which is which. An object at an identity nothing declares is not read at all; one at the identity another declared instance computes (a renumbered count list's leftover) is read there by that instance and judged by its own markers, and the warning names that instance. An Azure object at a declared instance's ARM id gets this warning only when that instance's read does not refuse it under "Live object marked for another owner at the declared id would be overwritten" (GitHub issue #2135), as when a -refresh=false plan serves the instance from the local state file: one diagnostic for one object (GitHub issue #2140).

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Located identity record unreadable

**What.** A type with no tags argument and no list route of any kind can only be found again through the estate's record store, and reading its stored identity for one declared instance failed - a corrupt record, an unreachable store, or a record format this build does not understand.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Malformed ownership marker

**What.** A live resource carries a tofu-address or tofu-estate tag whose value is not in the marker grammar - hand-edited, truncated, or written by something other than this tool.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Malformed slot marker

**What.** A live resource's tofu-slot tag is not a slot value this run can read.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Marked resource abandoned by a provider configuration change

**What.** The same situation the refusal above names, under `strict { provider_change = "recreate" }`: the operator has said in the configuration that the old provider configuration's object is to be left behind. A warning, and the only notice there will ever be - the object stays live, keeps this estate's markers, and no plan will propose anything for it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

**Full entry.** `live/LIMITATIONS.md`, "strict-provider-change" - hand-written, and the authority on this refusal.

#### Marked resource outside its address's provider configuration

**What.** A live resource carries this estate's marker for an address the configuration declares under a provider configuration that never listed it, and only passes that address does not belong to found it - a region or account change that left the old region's object behind. Proceeding would create a second live resource carrying one address's marker, so the plan refuses instead.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Microsoft.ResourceGraph not registered

**What.** The Azure leg of the estate sweep (GitHub issue #1120) queries Azure Resource Graph once per subscription the estate's resources resolve to, and one of those subscriptions has not registered the Microsoft.ResourceGraph resource provider (ARM's MissingSubscriptionRegistration and the other codes azure-sdk-for-go's registration policy acts on). The fix is registering it (az provider register --namespace Microsoft.ResourceGraph), never a retry or a grant. Refused by name, naming the subscription: a sweep that skipped it would read as one with nothing to remove there however many blocks were deleted.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No AWS account ID from the provider

**What.** The account this run is against could not be resolved, so identities embedding the account cannot be computed and marker discovery has to stand in for them.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No configuration to discover against

**What.** Discovery was given no configuration to match markers against. A caller error, not a configuration one.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No configured provider serves a removed resource's type

**What.** A resource block was removed, and the record its instance left names a type that no provider configuration in this run has a schema for - the provider's own block was removed along with it, in a root with several providers (GitHub issue #1721). No pass can read or destroy the object, so its removal cannot be planned. Adding that provider's configuration back lets the plan destroy it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No provider access

**What.** Discovery was given no configured provider handle to list live resources with. A caller error, not a configuration one.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No slot left to mint

**What.** Every slot value for a fungible set is taken, so a new instance has nothing to be marked with.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### One marker value for two declared addresses

**What.** Two declared instances escape to the same tofu-address value, so a marker cannot say which of them a live object belongs to. Binding either would be a guess.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Owned resource of a type the sweep cannot cover

**What.** A live resource carries this estate's ownership marker, the configuration no longer declares it, and its type is outside the sweep's universe - admitted by the provider's identity schema rather than by the generated admission table. It is not planned for destruction and no later run will propose one.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Partial slot markers on a count set

**What.** Some instances of a count-expanded resource carry tofu-slot markers and some do not, so the set cannot be read either as slotted or as positional.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Patched object does not exist

**What.** GitHub issue #1885, ruled 2026-10-04: a field-granular Kubernetes block (kubernetes_labels, kubernetes_annotations, kubernetes_env, the *_v1_data types, kubernetes_node_taint) patches an object that does not exist - deleted, typically by the estate that owned it. Stock keeps the block in its state and plans no change, because the provider's read answers a missing object with a warning and leaves state as it was; with no state the block would plan a create the apply refuses. The plan stops after it is made, naming the block and the object: recreate the object or remove the block. A block whose object the same plan creates (a whole-object resource of the same root, or one whose name is not known until apply) is an ordinary create and is not refused; a destroy plan is not refused, and destroys nothing for the block.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Removed resource's provider configuration is gone

**What.** A resource block was removed, and the record its instance left (the record-orphan-read leg, issue #364) names the provider configuration that managed it, which no pass of this run reads through - an alias renamed or removed in a root with several configurations of one provider (GitHub issue #1721). Its removal is read only through that configuration, because reading the identity through another region or account could reach a different object of the same name. Declaring the configuration again lets the plan destroy it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Removed resource's record has no import ID to destroy it by

**What.** INTENTIUS/choudoufu#2139 item 3: a resource block was removed, and the record its instance left holds the identity as its identity schema's attributes with no import ID. No import ID composes from them (the type's identity-table row, or the import formats the provider source at the pin states, need a part the record does not carry), and the type's importer at the pin takes no identity object either, or needs an attribute the record lacks (#2145 item 4), so there is nothing to read or destroy the object by. The plan refuses, naming the type, rather than drop the record and leave the object live. Importing the object to a declared block, or destroying it by hand and deleting the record, clears it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Resolved resource missing from the configuration

**What.** Discovery was asked to find a resource the configuration it was given does not declare. The resolutions and the configuration came from different runs; a bug in whatever assembled them, not in the configuration.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Tagged resource's ARN could not be joined to a resource type

**What.** A resource carrying this estate's markers was found by tag, but its ARN does not map to a resource type this run knows, so nothing further can be read about it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Two addresses encode to one GCP address label

**What.** GitHub issue #1121's address ruling: two declared google instances whose tofu-address label values are equal, or two blocks whose block parts are, are refused by name, since the label is matched and never decoded and a collision would bind one block's object to the other. At 130 bits a part it does not happen in practice.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Two field-granular blocks patch one object

**What.** GitHub issue #1191: two field-granular Kubernetes blocks of one estate plan to patch one object. Both write under the estate's one field manager, choudoufu:<estate>, and server-side apply removes the fields a manager's next apply leaves out, so each apply would erase the other's writes. The plan stops with nothing applied.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Two live resources claiming one address

**What.** Two live resources carry the same tofu-address marker (on Kubernetes, the same address annotation, where neither object is at the namespace and name the configuration names), so both claim one configuration address. Binding either would be a guess, and on Kubernetes destroying both as orphans would take the object the block still needs (GitHub issue #1641).

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Two live resources claiming one slot

**What.** Two live resources carry the same tofu-slot marker within one fungible set.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unbound instance with unreadable live markers of its type

**What.** A declared instance bound to nothing, so the plan proposes creating it, while the run listed live resources of its type whose ownership markers it could not read. One of them may be this instance's own resource, in which case applying creates a duplicate carrying the same marker instead of adopting it.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unclassified discovery problem

**What.** Discovery reported a problem whose kind this package has no summary for. A gap in this package rather than anything the configuration did; the kind is named in the detail.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unique name matched more than one resource

**What.** A resource type recognised by a name AWS documents as unique per account and region turned out not to match one thing: either several live resources carry the declared name, or several declared instances state it. Binding on either would be a guess, so nothing was bound.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unlistable marker-discovered type

**What.** A type that can only be found by its ownership marker has no listing this run can perform, so resources of that type cannot be discovered at all.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unscoped account reconciliation refused

**What.** Account reconciliation was asked to run with no scope narrowing what it may reach. Refused here as well as at lint time, so a caller that skipped lint does not get an account-wide purge.

**Where.** The discovery pass, raised by `internal/live/discovery`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

**Full entry.** `live/LIMITATIONS.md`, "policy-scope" - hand-written, and the authority on this refusal.

#### Ambiguous attribute key

**What.** An object key in a statically evaluated expression is a bare name that could be either a variable reference or a literal string, so which was meant cannot be decided.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Attempt to get attribute from null value

**What.** An identity argument, a count or a for_each reads an attribute of something that evaluated to null.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Attempt to index null value

**What.** An identity argument, a count or a for_each indexes into something that evaluated to null.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Call to unknown function

**What.** A statically evaluated expression calls a function this run does not have. Static evaluation offers the pure standard library only; a provider-defined function needs a running provider.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Cannot evaluate traversal pattern

**What.** A traversal pattern - a reference with a wildcard step, meant for matching other references - reached evaluation, where only a concrete traversal has a value. New with the HCL fork OpenTofu v1.13.0 builds against.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Circular for_each reference

**What.** A resource's for_each depends on its own instances, directly or through another resource's for_each.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Circular identity reference

**What.** A resource's identity is composed, directly or transitively, from its own identity.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Circular reference

**What.** A local is defined, directly or transitively, in terms of itself. Only local-to-local cycles are detected here: the static scope pushes a frame when it resolves a local and not when it resolves a variable.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Condition is null

**What.** A conditional inside a statically evaluated expression has a null condition, so neither branch can be chosen.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Configuration loaded without a static evaluator

**What.** The configuration was not loaded through configs.Parser.LoadConfigDir or the configload package. A caller error, not a configuration one.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Duplicate object key

**What.** An object constructor in a statically evaluated expression sets the same key twice.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Empty per-element identity argument

**What.** A Component.PerElement identity argument is a collection with no elements at all; the provider's import identity for such a type is one segment per value, so an empty one names no object.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Ephemeral value not allowed

**What.** A module source or a backend argument resolves to an ephemeral value. It is raised while decoding those two expressions, not during identity resolution: an ephemeral value in an identity argument is refused by identity itself, under "Identity derived from a sensitive value".

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Error in function call

**What.** A function inside a statically evaluated expression returned an error - jsondecode over text that is not JSON, for instance.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Escaped identity argument not known before apply

**What.** An Azure data-plane URL id escapes an argument's value as azurerm does (url.PathEscape on an App Configuration key, url.QueryEscape on its label, #2206), and the value is not known until apply. The escape reads the value's text, so no formula can carry it; the instance is refused by name. Writing a literal resolves it.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Expression not evaluable here

**What.** Static evaluation of an identity argument panicked and was recovered; most often an expression inside a keyed module resolving, several layers down, back to the module call's own each.key or each.value.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Failed to get working directory

**What.** path.cwd could not be resolved because the operating system refused the working directory. An environment failure, not a configuration one.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Function calls not allowed

**What.** A function is called where the surrounding context permits none at all.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Identity argument is not a plain reference

**What.** An Azure data-plane URL id takes one segment of an ARM id argument (a Key Vault's name out of key_vault_id, #2206), and the argument is neither a literal ARM id nor a bare reference to a parent's id, so no segment can be taken from it.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Identity argument is not the expected ARM id

**What.** An Azure data-plane URL id takes one segment of an ARM id argument (a Key Vault's name out of key_vault_id, #2206), and the literal value has no such segment where the id type puts it. The instance is refused by name rather than given a host read from the wrong place.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Identity derived from a sensitive value

**What.** An identity argument reads a sensitive or ephemeral value. Import identities are written to logs and plan output, so neither can be part of one. When the value is not genuinely secret - tfe_outputs marking its whole result sensitive is the common case - the remedy is nonsensitive(...) around the specific value.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Identity derived from an impure function

**What.** An identity argument calls uuid(), timestamp() or bcrypt(), which return a different value on every evaluation.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Identity table and provider schema disagree

**What.** The identity table and the installed provider's schema differ about a type in a way that is not fatal; reported as a warning.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Inconsistent conditional result types

**What.** A conditional's two branches produce types that cannot be reconciled into one.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Incorrect condition type

**What.** A conditional's condition is not a boolean and cannot be converted to one - most often a string used where a bool was meant.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Incorrect key type

**What.** A map or object is indexed with a key of the wrong type.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid "path" attribute

**What.** path is read with an attribute other than cwd, module or root.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid "terraform" attribute

**What.** terraform is read with an attribute other than workspace, including the terraform.env removed in v0.12.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid 'for' condition

**What.** A for expression's if clause does not evaluate to a boolean.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid attribute in static context

**What.** terraform.applying is read where only configuration is available; it has a value during plan and apply, and none here.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid count

**What.** A count expression is not a whole non-negative number.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid default value for module argument

**What.** A variable's default does not fit its own type constraint, so no value for it can be produced.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid expanding argument value

**What.** A function call expands an argument with ... over something that is not a list or tuple.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid for_each condition

**What.** The if clause of a for_each comprehension over another resource's keys did not evaluate to a known boolean, even though it never reads the comprehension's value variable.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid for_each key

**What.** The key clause of a for_each comprehension over another resource's keys did not evaluate to a known string, even though it never reads the comprehension's value variable.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid for_each set

**What.** A for_each set's element type is not a string.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid for_each value

**What.** A for_each value is neither a map nor a set of strings.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid function argument

**What.** A function inside a statically evaluated expression was given an argument of the wrong type or an unacceptable value.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid index

**What.** A collection is indexed out of range, or with a key it does not have.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid index key

**What.** A reference indexes a resource or module with a key this fork's address parser cannot read - one that is not a literal string or whole number.

**Where.** Raised by `internal/addrs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid nested splat expressions

**What.** Two splat expressions are nested, which has no defined meaning.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid object key

**What.** An object constructor's key does not evaluate to a string and cannot be converted to one.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid path step

**What.** A traversal steps into a value in a way its type does not support.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid reference

**What.** A reference is not a shape this fork's address parser recognises at all - an operator, an index, or a traversal into something that has no attributes.

**Where.** Raised by `internal/addrs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid template interpolation value

**What.** A ${...} interpolation produces a value with no string form, such as a list or an object.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Invalid value for input variable

**What.** The value supplied for a variable does not convert to its declared type.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Iteration over non-iterable value

**What.** A for expression iterates over something that is not a collection.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Iteration over null value

**What.** A for expression iterates over null.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Missing map element

**What.** A map is indexed with a key it does not contain.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### No configuration to resolve

**What.** Resolution was handed an empty configuration. A caller error, not a configuration one.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### No configuration to scan

**What.** Signal collection was handed an empty configuration. A caller error, not a configuration one.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Non-static lifecycle.enabled expression

**What.** A lifecycle.enabled expression cannot be resolved from configuration alone.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Non-string identity argument

**What.** An identity argument evaluates to a value that is not a string.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Not an identity attribute

**What.** An identity argument reads an attribute of another resource that is not part of that resource's identity.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Not enough function arguments

**What.** A function inside a statically evaluated expression was called with too few arguments.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Null condition

**What.** A for expression's if clause evaluates to null.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Null value as key

**What.** A null is used as an object or map key.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Operation failed

**What.** An arithmetic or comparison operator inside a statically evaluated expression failed - division by zero, for instance.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Per-element identity argument not resolvable

**What.** A Component.PerElement identity argument is neither a list written in configuration, nor a variable or local holding one, nor a for_each element bound to one, so this package cannot say how many segments the identity has or what they are.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Provider function in static context

**What.** A statically evaluated expression calls a provider-defined function, which needs a configured provider this run has not started.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Reference to a module instance that does not exist

**What.** A reference names a module instance the configuration does not expand to.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Reference to a resource instance that does not exist

**What.** A reference names an instance key the target resource does not expand to, or omits one it requires.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Reference to undeclared resource

**What.** A reference, or a for_each parent, names a resource the module does not declare.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Required variable not set

**What.** A non-nullable variable with no default was given no value, so nothing depending on it can be evaluated.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Reserved symbol name

**What.** A reference uses a name this fork reserves for future use, so it cannot be read as a reference to anything that exists.

**Where.** Raised by `internal/addrs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Resource in a resource group this estate does not declare

**What.** On Azure an estate is the set of resource groups its configuration declares (GitHub issue #1122). A declared azurerm or azapi resource whose resource_group_name, resource_group_id or parent_id names a group no azurerm_resource_group or azapi Microsoft.Resources/resourceGroups block declares is outside the estate's role assignment and Policy guard. Reported as a warning, once per group.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

**Full entry.** `live/MARKERS.md`, "Granting an Azure estate" - hand-written, and the authority on this refusal.

#### Resource type has no orphan recovery

**What.** The type is admitted by the provider's identity schema rather than by the generated admission table, so it plans and applies but the estate-wide sweep will not list it: deleting its last block leaves the live resource with no run proposing to remove it. Reported as a warning. Not raised for a google type: the GCP pass removes a deleted block's objects from their records.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Rewritten identity argument not composable

**What.** A google identity argument the provider rewrites before it becomes part of the id (#2144) has a value the rewrite cannot use: an IAM parent matching none of the formats the provider's updater accepts, which is the updater's own error; an IAM parent's long form naming a project or location other than the one the resource sets, which the updater writes back over the argument so that every plan replaces it; a value whose last path segment is empty; or a row whose qualifier list the generator could not read. The instance is refused by name rather than given an id.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Rewritten identity argument not known before apply

**What.** A google identity argument the provider rewrites before it becomes part of the id (#2144) - an IAM parent it parses as a long or short name, a computed-name parent, or an argument whose last path segment ReplaceVarsForId keeps - is set from a value not known until apply. The rewrite reads the value's text, so no formula can carry it; the instance is refused by name. Writing the parent's name, or a literal, resolves it.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Secret-generating resource refused

**What.** A record-backed type whose schema carries secret material (identity.TypeIdentity.SecretMaterial) is named by a configuration whose live block sets strict { secrets = "refuse" }. The record holding such a type's whole prior state would hold the secret in clear, which that setting is the instruction not to do. internal/live/lint refuses the configuration first; this is the same question asked again at the layer that acts.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

**Full entry.** `live/LIMITATIONS.md`, "strict-secrets" - hand-written, and the authority on this refusal.

#### Sensitive for_each expression

**What.** A for_each expression reads a sensitive or ephemeral value; instance keys become marker values, which are written to the cloud.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Sensitive lifecycle.enabled expression

**What.** A lifecycle.enabled expression reads a sensitive or ephemeral value, so whether the resource exists is decided by something this run may not record.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Sensitive value not allowed

**What.** A module source or a backend argument resolves to a sensitive value. Same decoding step as the ephemeral case above, and not the one an identity argument goes through.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Splat of null value

**What.** A splat expression is applied to null.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Symbol library function in static context

**What.** An identity argument, a count or a for_each calls a function from an experimental symbol library (symbols::<library>::<function>). Stock static evaluation admits these; this fork refuses them by name until upstream stabilises symbol libraries (#1778).

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### The identity table names something the provider does not have

**What.** The identity table builds a type's identity from an argument the installed provider's schema has no such name for; usually provider-version skew.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Too many function arguments

**What.** A function inside a statically evaluated expression was called with too many arguments.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Unable to parse provider function

**What.** A provider:: function reference is not in the form the address parser accepts.

**Where.** Raised by `internal/addrs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Unable to parse symbols function

**What.** A symbols:: function reference is not in the form the address parser accepts.

**Where.** Raised by `internal/addrs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Unable to use variable in static context

**What.** A variable declared const = false is read where only configuration is available.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Undefined local

**What.** A reference names a local the module does not declare.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Undefined variable

**What.** A reference names a variable the module does not declare.

**Where.** Raised by `internal/configs` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Unknown identity escape

**What.** A component names an escape the identity package does not know (#2206). A table error, never raised for a generated row.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unknown variable

**What.** A reference names a symbol that reached evaluation with nothing bound to it - most often each or count read where this run does not supply repetition data.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Unsupported attribute

**What.** A statically evaluated expression reads an attribute the value does not have.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### Unsupported each.value reference

**What.** each.value is used as other than each.value.<attr> when for_each iterates over a resource.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Unusable data-source result

**What.** The data-read phase handed resolution a result it cannot index: not an absolute data resource instance address, or one resource's instances mixing key kinds. A caller error, not a configuration one.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### Variables not allowed

**What.** A reference appears where the surrounding context permits no variables at all.

**Where.** Raised by `hcl` and passed through: this is a diagnostic the live path shows without having written it. See the section preamble.

**How often.** Blocked no configuration in the measured corpus.

#### for_each key cannot be recorded as a marker

**What.** A for_each key contains a character the tofu-address marker cannot carry.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

**Full entry.** `live/MARKERS.md`, "Ownership semantics" - hand-written, and the authority on this refusal.

#### for_each over a resource that is not keyed

**What.** for_each iterates a resource that has no instance keys to iterate - one expanded with count, or one using neither count nor for_each.

**Where.** The identity pass, raised by `internal/live/identity`.

**How often.** Blocked no configuration in the measured corpus.

#### A removed label or annotation cannot be removed

**What.** A label or an annotation this estate's own record says a kubernetes_manifest block declared is gone from the configuration and still on the live object, but this run will not propose removing it (GitHub issue #1211). Either the safety rail could not be consulted - no cluster client was supplied, the cluster would not answer, the block's field_manager name is not statically resolvable, or the live object carries no metadata.managedFields - or it answered that another field manager owns the key now, in which case server-side apply would decline the removal anyway. Everything the configuration does declare is still compared against the live object.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### An admission policy refused this run's record write

**What.** An admission policy on the records cluster refused a record write the API server's own authorizer allows, and this fork does not know which policy it is. Every record this run writes meets the same policy, so the run stops rather than leaving half an estate recorded (GitHub issue #1448).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### An estate cannot read its own outputs this way

**What.** A data "terraform_estate_outputs" block names the estate the configuration itself is.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Another estate has not recorded this output

**What.** A data "terraform_estate_outputs" block names an output the other estate has no record of: it has not applied since declaring it, it declares no such output, or the output is sensitive or not wholly known, neither of which is ever recorded.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Another estate's plan has no such output

**What.** plan -estate-outputs-from handed another estate's plan, and a data "terraform_estate_outputs" block names an output that plan does not carry (#2051).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Another estate's planned output is known only after apply

**What.** plan -estate-outputs-from handed another estate's plan, and an output read from it is only known after that estate applies; the plan is never made on an unknown or a placeholder (#2051).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Another estate's planned output is sensitive

**What.** plan -estate-outputs-from handed another estate's plan, and an output read from it is sensitive, which never crosses to another estate (#2051).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Argument values could not be recorded

**What.** An apply could not classify or store the argument values a provider's read never gives back (GitHub issue #275) - no provider access, a failing read, or a store that refused the write. Nothing in the live system changed; the arguments involved will be proposed for update again on the next plan.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot clear the destroyed estate's remaining records

**What.** GitHub issue #1883: a destroy of the whole estate removes the records its plan never read (an address a moved block, an orphan destroy or live-mv -from-estate left behind), and listing the store or removing one of them failed. A warning: the records are left in place and a later destroy removes them.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot confirm the destroy removed every record

**What.** GitHub issue #1355: after a destroy of the whole estate, listing or reading the record store back to confirm no record-backed instance survived failed. Nothing is known to be wrong, but the destroy is not reported complete until the check succeeds.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot decode a persisted record

**What.** A record read from the record store could not be decoded into the type it describes - a record written by a different version of this tool, or one edited by hand.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot encode a deposed object

**What.** GitHub issue #361's crash-window recovery read a deposed object discovery matched against this estate's record, but the result could not be encoded against the provider's schema for its type; the deposed object is left recorded but not folded into this plan.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot encode a projected object

**What.** A live object read from the cloud could not be encoded against the provider's schema for its type.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot import for projection

**What.** The provider refused the import this projection needed to read a resource's current state.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot list the record store

**What.** The record store could not be listed, so record-backed resources whose configuration block was removed cannot be found.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot merge ownership markers into this azapi body value

**What.** GitHub issue #1120's ARM branch of the node-path stamp found an azapi_resource body, or a body.tags, it cannot add the ownership markers into - a body that is marked as a whole while the configuration sets no top-level tags (with them set, GitHub issue #2207, the marker goes there), a body that is not an object, or a tags entry that is not a string - so it left the configuration value as evaluated and wrote no marker.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot merge ownership markers into this labels value

**What.** GitHub issue #1061's label branch of the node-path stamp (NodeResolver.stampedMetadata) found a Kubernetes metadata.labels value it does not know how to add the tofu-estate marker into - a non-map value, or a map holding a non-string element - so it left the resource's configuration value exactly as evaluated. The Kubernetes sibling of "Cannot merge ownership markers into this tags value".

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot merge ownership markers into this manifest value

**What.** GitHub issue #1079's manifest branch of the node-path stamp (NodeResolver.stampedManifest) found a kubernetes_manifest value it does not know how to add the tofu-estate label into - a manifest that is not an object constructor, one with no metadata object, or a metadata.labels that is neither an object nor a map of strings - so it left the resource's configuration value exactly as evaluated. The manifest sibling of "Cannot merge ownership markers into this labels value".

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot merge ownership markers into this metadata block

**What.** GitHub issue #1061's label branch found a Kubernetes metadata block that is not exactly one object with a labels attribute - the shape every label-surface schema requires - so it left the resource's configuration value exactly as evaluated.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot merge ownership markers into this tags value

**What.** GitHub issue #388's node-path stamp (NodeResolver.AdjustConfigValue) found a tags argument it does not know how to add the two ownership markers into - a non-map value, a map of something other than strings, or a map holding a non-string element - so it left the resource's configuration value exactly as evaluated.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot merge the address annotation into this annotations value

**What.** GitHub issue #1639's address annotation (NodeResolver.stampedAddressAnnotation) found a Kubernetes metadata.annotations value, on a typed metadata block or inside a kubernetes_manifest, it does not know how to add the choudoufu.intentius.io/tofu-address annotation into - a value that is neither a map nor an object, or one holding a non-string element - so it left the annotations exactly as evaluated. The tofu-estate label beside it is still written; only the address annotation is missing.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot persist a record

**What.** Writing a record for an effect back to the record store failed.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot read a located record

**What.** The record saying which live object a markerless resource owns could not be read: the store failed, the payload did not decode, or it names a different resource address. Reading on would bind the instance to another object's identity.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot read a parent's identity from the projection

**What.** A resource whose identity is derived from its parent's could not read that parent, because the parent is not in this projection.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot read a persisted record

**What.** The record store could not be read.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot read a recorded deposed object

**What.** GitHub issue #361's crash-window recovery could not read, live, a deposed object discovery matched against this estate's record - the provider errored. The deposed object is left recorded but not folded into this plan; a later run tries again.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot read another estate's outputs

**What.** Another estate's recorded outputs could not be read for a reason other than a missing grant: the record store is not open, its KMS key refused or cannot be used, a record would not decode, or the estate name is outside the marker grammar.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot read for projection

**What.** The provider refused the read this projection needed to fill in a resource's current state.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot record a located identity

**What.** An applied resource whose live object carries no ownership marker had no identity that could be written to the record store, so no later run could find it again and the next plan would propose creating a second one.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set ownership markers on a marked configuration value

**What.** GitHub issue #388's node-path stamp found a resource instance's whole evaluated configuration value marked as sensitive, a shape ordinary block evaluation does not produce, and declined to unmark it rather than guess; the resource's ownership markers were left for the HCL-level stamp (or an operator) to write.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set ownership markers on a marked manifest value

**What.** GitHub issue #1079's manifest branch found a kubernetes_manifest metadata object marked as a whole (sensitive, or otherwise) and will not unmark it to write the tofu-estate label; the configuration value is left as evaluated. The manifest sibling of "Cannot set ownership markers on a marked metadata block".

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set ownership markers on a marked metadata block

**What.** GitHub issue #1061's label branch found a Kubernetes metadata block marked as a whole (sensitive, or otherwise) and will not unmark it to write the tofu-estate label; the configuration value is left as evaluated. The Kubernetes sibling of "Cannot set ownership markers on a marked configuration value".

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set ownership markers on an unresolved labels value

**What.** GitHub issue #1061's label branch found a Kubernetes metadata.labels value that is not yet known at plan time, so the tofu-estate label could not be added at the node; the configuration value is left as evaluated. The Kubernetes sibling of "Cannot set ownership markers on an unresolved tags value".

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set ownership markers on an unresolved manifest value

**What.** GitHub issue #1079's manifest branch found a kubernetes_manifest manifest, metadata or metadata.labels value that is not yet known at plan time, so the tofu-estate label could not be added at the node; the configuration value is left as evaluated. The manifest sibling of "Cannot set ownership markers on an unresolved labels value".

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set ownership markers on an unresolved metadata block

**What.** GitHub issue #1061's label branch found a Kubernetes metadata block that is not yet known at plan time, so the tofu-estate label could not be added at the node; the configuration value is left as evaluated.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set ownership markers on an unresolved tags value

**What.** GitHub issue #388's node-path stamp found a resource's tags argument not yet known at plan time, so it could not merge the two ownership markers into it; the resource's configuration value is used unchanged.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set the address annotation on an unresolved annotations value

**What.** GitHub issue #1639's address annotation found a Kubernetes metadata.annotations value that is not yet known at plan time, so it could not add the choudoufu.intentius.io/tofu-address annotation and left the annotations exactly as evaluated. The tofu-estate label beside it is still written.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot set the field manager on an unresolved value

**What.** GitHub issue #1191: a field-granular Kubernetes resource (kubernetes_labels, kubernetes_annotations, kubernetes_env, the *_v1_data types, kubernetes_node_taint) declares a field_manager whose value is not known until apply. Under a live block the field manager is the ownership marker for a resource that owns fields rather than an object, so the plan stops rather than write under a name it cannot check. Remove the argument and the run writes under choudoufu:<estate>.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cannot tell where an azapi resource carries its tags

**What.** GitHub issue #1120: an azapi_resource whose body is not known at plan time and whose top-level tags argument is unset or not known, so the stamp cannot tell whether its tags go in body.tags or in the top-level tags argument. azapi refuses both and ignores the top-level argument when body carries tags, so the stamp refuses rather than guess. A known top-level tags argument settles it (GitHub issue #2142's Azure audit): azapi sends that, or refuses a body that also carries tags.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Could not write the discovery hint

**What.** Guided discovery's plan-cost hint could not be written to the estate's record store, so the next run pays a full estate sweep instead of a narrowed one.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Could not write the local state file

**What.** GitHub issue #685's local state file could not be written (default: choudoufu-cache.tfstate under the data dir; CHOUDOUFU_STATE_CACHE overrides the path, the value off disables), so the next plan rebuilds prior state from live reads instead of starting from the file. This costs API calls and not correctness: an entry in the file is a candidate verified against the tag index, and ownership is never read from it, so an absent file is the same as a stale one.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Created object is not marked

**What.** GitHub issue #1084: the instance's type cannot carry tags in the call that creates it (live/registry.json: tagging.tag_on_create false - a Route 53 hosted zone, say), so the node writer withheld this fork's ownership markers from the create and the live path wrote them onto the created object immediately after, through the Resource Groups Tagging API's TagResources, and that write failed. The object exists, unmarked, and is named by ARN and id; the diagnostic prints the aws resourcegroupstaggingapi tag-resources command that marks it, which is the same operation this run attempted. The instance is not reported complete.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Cyclic parent-derived identities

**What.** Two or more resources derive their identities from each other, directly or transitively, so none of them can be built first.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Empty import identity

**What.** A resource resolved to an import identity with no content, which no provider can import.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Identity not resolvable, and the marker carries no address

**What.** The static evaluator could not resolve an instance's identity, the plan-node seam found no record, marker entry or evaluated identity for it either, and a live object this block may already have created cannot be bound back to it: on Kubernetes, the sweep found an object of the type carrying the estate label and no address annotation (one an older build made, or one migrated from stock state before live-import stamped it) or one whose annotation names this block and did not bind to it (GitHub issue #1737), or could not list every kind the type can declare. A create there would flap against the orphan sweep, so the refusal stands instead of planning one (GitHub issues #1539, #1641). Where the sweep listed every kind and found no such object, the create is planned, and the object it makes carries the annotation the next sweep binds.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ignoring an additional imported object

**What.** An import returned more than one object where one was expected; the extra objects are dropped and this says so rather than choosing silently.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Import reported absence as an error

**What.** The provider's ImportResourceState call for a resource failed with a diagnostic shaped like a generic not-found response (terraform-plugin-sdk's retry.NotFoundError default message, or the raw AWS ResourceNotFoundException code) rather than an empty ImportedResources list. Treated as an ordinary absence, the same as an empty list or a null read result, not a provider failure.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Live object marked for another owner at the declared id would be overwritten

**What.** GitHub issue #2135, ruled 2026-10-20, widening #1120's refusal: a declared Azure resource (azurerm, or azapi_resource) was read at the ARM id its block declares, and it carries an ownership marker that is not this block's - another estate's tofu-estate, or this estate's with a tofu-address naming another instance or none that can be read. On AWS and Kubernetes those are the "Live resource outside this estate" and "Live resource marked for another address" warnings, beside a plan proposing the create; on Azure that create is a PUT that would write this block's markers over the object, so the run stops instead, under every policy verb, before anything is applied. The message names the marker found (estate and address) and the usual causes of a marker no choudoufu run wrote: AKS copying a cluster's tags over those of the existing route table, public IP or virtual network it is given, and an Azure Policy modify effect. Remedies: strict { markers "record" } for the type, which holds its identity in the record store so the copied tags decide nothing; keeping the resource out of the estate or out of the cluster's resource groups; a moved block or live-mv for a real move; live-mv -from-estate or live-import -approve to take another estate's object over deliberately. An object carrying this exact block's marker is admitted, and an absent object never triggers this.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Live resource listed but not importable

**What.** GitHub issue #596: the provider's own list call returned a live object carrying this estate's tofu-estate marker and a tofu-address marker naming a declared instance, and the provider then answered that nothing exists at the identity that same listing served for it. The two answers contradict each other, so the plan refuses rather than propose creating a duplicate of the object it just listed. A list-served identity is used as the discriminator precisely because a tagging-API sighting is not proof of existence - deleted objects linger in the tag index - so an instance whose only sighting was the tag index still takes the ordinary ABSENT path and a genuine rebuild is never blocked.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Live resource marked for another address

**What.** A live object at the identity a declared instance names carries this estate's marker under a different resource address, or under no address at all, so it is another instance's object (or a malformed marker) and is not projected. On a declared Azure resource read at the id its own block computes this is an error instead, under "Live object marked for another owner at the declared id would be overwritten", because the create it would leave standing is a PUT over that object (GitHub issue #2135).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Live resource outside this estate

**What.** A live object bound by discovery carries an estate marker other than this run's, so it belongs to a different estate and is not projected. On a declared Azure resource read at the id its own block computes this is an error instead, under "Live object marked for another owner at the declared id would be overwritten", because the create it would leave standing is a PUT over that object (GitHub issue #2135).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Live resource verified but not importable

**What.** GitHub issue #1043: this same run's own estate-wide tag sweep found a live object carrying this estate's tofu-estate marker and a tofu-address marker naming a declared instance whose identity comes out of configuration (a derived/concrete identity, never a provider list call), and reading that instance back by its own identity then reported that nothing exists there. The two answers come from this same run and contradict each other, so the plan refuses rather than propose creating a duplicate of the object its own tag sweep just saw. [ReasonListedNotImportable]'s sibling for the population that guard's own doc comment names as deliberately uncovered.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Located identity could not be recorded

**What.** A migration (liveimport's Approve) read the identity of an untaggable, unlistable resource but could not write it into the estate's record store: a write conflict with a different identity already there, or a store failure. The instance stays findable only by hand until this is resolved; nothing in the live system changed.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No configuration to project

**What.** Projection was given no configuration. A caller error, not a configuration one.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No configured provider serves a removed resource

**What.** GitHub issue #1729: a resource this estate owns has no resource block left, and the provider the run would read it through does not serve its type, usually because the provider and its resources were removed in one edit. The refusal names the address, the type and the provider the record store holds it under; adding that provider's configuration back lets the removal be planned. A skip would drop the removal silently.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No identity resolutions to project

**What.** Projection was given no identity resolutions to build from. A caller error, not a configuration one.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No provider access

**What.** Projection was given no configured provider handle to read live state with. A caller error, not a configuration one.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No provider for a deposed object

**What.** GitHub issue #361's crash-window recovery matched a deposed object against this estate's record, but neither the record nor the current resource block names a provider to read it through. The deposed object is left recorded but unread.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No provider for an undeclared resource

**What.** An owned-but-undeclared resource was found whose provider this run has no handle for, so its current state cannot be read. Reported as a warning: the sweep still knows the resource exists.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No record kept for a resource with no ownership marker

**What.** GitHub issue #2141: an apply created or updated a resource whose type has no marker surface (an untaggable AWS or Azure type, so the record is the only thing that remembers the estate owns it), and no identity record could be written for it - the record store cannot hold that type's identity in full, or the identity is an attribute the provider marks sensitive - and no earlier record holds one. Names the type and every such address. A warning: the resource exists, but if its block is later removed no plan will find it to destroy and it is left running outside every estate. Destroy it with tofu destroy -target before removing the block, or remove it by hand afterwards. Taggable types reaching the same branch are only logged, because their marker still decides ownership.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No source for this instance's identity

**What.** GitHub issue #388's plan-node seam ([NodeResolver], ruling 4/#365) found no record, no live marker, and no identity this run could derive from the instance's own evaluated configuration. Refused by default, because nothing here can tell a genuinely new instance apart from a real one this run simply cannot see yet; strict { no_source_create = "create" } selects stock's own behavior (plan a create) instead.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### No state returned by the provider

**What.** A provider read or import returned no object at all, so there is nothing to project for that resource.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Object would be created without its marker

**What.** GitHub issue #1742: the instance's provider family says its create call cannot carry the ownership marker, so the node writer would withhold it from the create, and the family's answers name nothing that would write it afterwards - its surface's post-create write is never-needed or unanswered, or the family carries the block address outside the marker map such a write sets. An error at plan, before anything is created, naming the instance and the answer that disagrees: creating the object would leave it carrying no marker naming the estate, and nothing is created silently. No AWS or Kubernetes type reaches it; it guards a family whose answers disagree.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ownership marker conflict

**What.** GitHub issue #451's node-path stamp (NodeResolver.AdjustConfigValue) found a resource instance's own configuration already declaring a tofu-estate or tofu-address tag that names a different estate or address than this run resolved. A plan never overwrites a marker naming another estate or address: fix the tag, or - for an address conflict - run live-mv. Ports internal/live/stamp's own SummaryMarkerConflict refusal (stamp/summaries.go) to the node path, with matched text.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ownership marker is not a legal field manager name

**What.** GitHub issue #1191: the estate name cannot be written as a server-side-apply field manager name - choudoufu:<estate> is over the API server's 128 characters - so the node-path stamp refuses to mark a field-granular Kubernetes resource with it. Rename the estate.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ownership marker is not a legal label value

**What.** GitHub issue #1061: the estate name cannot be written as a Kubernetes label value - over 63 characters, or ending in a hyphen, both legal estate names - so the node-path stamp refuses to mark a Kubernetes resource with it rather than write a label the API server rejects. Rename the estate, or keep the resource out of a Kubernetes estate. See live/MARKERS.md, "Kubernetes: one label".

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ownership marker was not stored

**What.** GitHub issue #1192: the object the provider returned after ApplyResourceChange does not carry a marker this run sent, so something between the write and the stored object discarded or rewrote it - a Kubernetes admission policy or controller enforcing a label scheme, an AWS Organizations tag policy, an Azure Policy assignment with a modify or append effect on tags, or AKS copying a cluster's tags over those of an existing resource it is given. A create is reported as a warning, because the object was really added and the next plan reads it as a resource outside the estate and says so. An update that lost tofu-estate is an error, because its whole content was the marker, nothing it wrote lasted, and every later run would otherwise repeat it and report a change that did not happen. Permit tofu-estate wherever labels or tags are governed, or set markers = record for the type. No live read is issued: the value judged is the one the provider already returned.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ownership markers not set on an azapi resource type not known to take tags

**What.** GitHub issue #1120: an azapi_resource whose ARM type and API version are not known to take tags (the taggability table generated from azapi's type data says it does not, or does not know it and the configuration sets no top-level tags of its own: GitHub issue #2207), so the stamp writes no marker rather than one Azure would refuse.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ownership markers not set on an azapi resource whose provider default_tags are not known

**What.** GitHub issue #2147: an azapi_resource that sets no tags of its own, of a type azapi gives its provider's default_tags, under a provider block whose default_tags this run cannot read before it starts (or that is not a map of strings). azapi sends the default tags only when the resource's tags is null, so a marker written alone would replace them; the stamp writes no marker instead.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Parent-derived identity with no formula

**What.** A resource's identity is meant to be derived from its parent's, and the identity table carries no formula saying how.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Persisted record does not match the current schema

**What.** A record in the record store was written against a different schema for its type than the installed provider now offers.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Provider default labels not known at plan time

**What.** GitHub issue #1119: a hashicorp/google provider block's default_labels key set or add_terraform_attribution_label is not known statically, so the projection could not rebuild terraform_labels after the read, which the provider empties on a prior re-derived without the local state file. Each labelled resource through that provider shows terraform_labels as a change on such a plan. A default label whose key is written out and whose value comes from another resource or a data source is read: only the keys are needed.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Provider produced an invalid object

**What.** A provider returned an object that does not conform to its own declared schema.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Provider unavailable

**What.** The provider configuration a resource needs could not be started or configured.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Provisioner record could not be read

**What.** An estate's provisioner record - the one bit saying a create-time provisioner failed on a live object (GitHub issue #353) - exists but could not be used: the store failed, the payload did not decode, or it names a different resource address. Reading on would report a half-provisioned object as healthy and never run the provisioner again.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Read reported absence as an identity error

**What.** A projection's ReadResource came back with a null object and one error, terraform-plugin-framework's "Missing Resource Identity After Read": the provider's own Read removed the object (it does not exist) and the framework then complained that the removed object had no identity. Treated as an ordinary absence, the same as a null read result. The same complaint over a non-null object stays a failure. Reached by an import-by-ID of a framework resource with an identity schema, hashicorp/kubernetes 3.3.0's kubernetes_namespace_v1 the founding case.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Record does not match the live marker

**What.** GitHub issue #364 unit B's universal record-first read found an object through the estate's record store, but the object's own tofu-address marker does not confirm it - it names a different address, or (for a taggable type) there is no address marker at all. The record is treated as absent rather than as a claim to defend: the instance falls back to marker discovery or static derivation, exactly as if no record existed for it. Always a warning; the plan that follows is correct either way.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Record store write conflict

**What.** Two runs wrote the same record concurrently, so this run's write was rejected rather than overwriting the other's.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Record store write failed

**What.** GitHub issue #1287: a migration could not write the record for an instance whose only ownership carrier is that record, so nothing claims the live object and the next plan would propose creating a second copy of it. The migration is incomplete and has to be run again.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Record-backed instance with no record store

**What.** An effect resource that keeps its whole state in a record was projected against an estate with no record store at all - possible only with no live block, since GitHub issue #364 every live block implies one - so there is nowhere to read its prior state from.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Record-located instance with no record store

**What.** A resource whose live object can carry no ownership marker was projected against an estate with no record store at all - possible only with no live block, since GitHub issue #364 every live block implies one - so nothing can say which live object it is. Adding a live block is the fix, not declaring a record_store: one with no record_store block of its own already gets an implied local store.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Residue record could not be read

**What.** An estate's residue record - the argument values an earlier apply sent that the provider's read never gives back (GitHub issue #275) - exists but could not be used: the store failed, the payload did not decode, or it names a different resource address. The plan continues from what the provider returned, so those arguments are proposed for update again.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Resolved instance missing from the configuration

**What.** Projection was handed a resolution for an address the configuration does not declare. The resolutions and the configuration came from different runs; a bug in whatever assembled them.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Resource type has no classic Importer

**What.** A resource type projection needed to read back has no ImportResourceState implementation at all - a fixed property of the provider's own code (GitHub issue #331), not a transient failure. Admitted for naming and reference purposes only; refused here rather than risk proposing a create for an object this run cannot verify.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### SSM secrets contract assertion waived

**What.** Under strict { secrets = "ssm" }, the ssm block's allow_insecure waives one of the first-contact assertions (customer_managed_key, parameter_access), and the run proceeded without it. Announced by the run that writes, with what the waiver costs (GitHub issue #2393).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Secret parameters close to SSM's ceiling

**What.** Under strict { secrets = "ssm" }, the estate's records will reference at least nine tenths of a tier's per-account, per-region parameter ceiling. A warning, not a refusal: whether they fit depends on the account's other parameters, which the run does not read (GitHub issue #1515).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Secret parameters not counted from the plan

**What.** Under strict { secrets = "ssm" }, the post-plan count of the SSM parameters the estate will reference could not be made (a record could not be read or decoded, or a planned value could not be). The store's own check still runs before the first parameter is written, on the parameters the run can see (GitHub issue #2393).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Secret value in SSM's advanced tier

**What.** Under strict { secrets = "ssm" }, a single secret value over 4 KB (a PEM private key, usually) is kept in SSM's advanced tier, at $0.05 per parameter-month. Announced on every run that reads or writes it, naming the instance and the parameter (GitHub issue #1515, ruling 3).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Several moved-from addresses hold a record

**What.** A declared markerless instance with no record at its own address, under the 2026-10-20 ruling, is owned when exactly one address its honoured moved blocks lead from holds a record: a stock moved block does not re-key the record store, so after a rename the record sits at the old address. When more than one such address holds a record, nothing says which is this instance's, so the plan stops and names the instance and every recorded moved-from address rather than picking one or planning a create. Removing the stale records, or using live-mv, which moves a record to its new address, clears it.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### The destroy left record-backed instances behind

**What.** GitHub issue #1355: a destroy of the whole estate finished, and the record store still holds a record-backed instance's record that the destroy's plan never listed. For a record-backed resource the record is the instance, so it was not destroyed, and the run fails rather than report a complete destroy.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### The estate boundary policy refused this run's record write

**What.** live/kubernetes/estate-boundary.yaml refused a record write because this run's identity holds no "use" grant on its estate. The refusal carries the estate-grant.yaml line that fixes it. It is raised when the store is opened, so a plan stops as well as an apply (GitHub issue #1448).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### The record store contradicts itself about a record

**What.** Listing the record store names a key, and reading that same key for this plan came back with no record there. Prior state cannot be built from two answers that disagree, and an instance quietly missing from prior state is an instance a destroy never proposes and never reports. GitHub issue #1355.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### This estate does not declare that it reads another estate's outputs

**What.** A data "terraform_estate_outputs" block reads another estate's outputs through a record_store "kubernetes" block that declares no reads_outputs_of block for that estate. Each estate's records are in a namespace of their own, and another estate's is opened only when the configuration names it, so the read is not attempted. The refusal gives the block to add.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### This estate may not read another estate's outputs

**What.** A data "terraform_estate_outputs" block declares that this estate reads another estate's recorded root outputs, and the record store refused the read by policy. The refusal names the other estate and the grant to add (for an s3 store, render-policy.sh's --reads-outputs-of; for a kubernetes store, a Role granting get on the other estate's output Secrets by name in its namespace).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Too many secret parameters for SSM

**What.** Under strict { secrets = "ssm" }, the estate's records would reference more SecureString parameters of one tier than an AWS account holds per region (10,000 standard, 100,000 advanced). Refused before the first parameter or record is written, since a run that reached the ceiling partway would commit some secrets and not others (GitHub issue #1515, #1309's arithmetic).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unlabelled live object holds the declared name

**What.** GitHub issue #1546: a declared built-in Kubernetes object (a type whose schema carries metadata.labels) was read on the cluster at the namespace and name its block declares, and it carries no tofu-estate label. Under declared_untagged's default the plan would propose creating it, which the API server refuses with 409 AlreadyExists while the unlabelled object holds the name, so the run stops instead. policy { declared_untagged = "adopt" } adopts the object, and writing tofu-estate=<estate> onto it does the same by hand. An absent object never triggers this; nor does a *_default_* type such as kubernetes_default_service_account, whose create adopts the existing object; kubernetes_manifest is left to the server's own dry run, and AWS types are unaffected. The same refusal stops a declared markerless instance with no record whose provider family says a create at a held identity collides (the 2026-10-20 ruling): the google family says so for a type whose create Google refuses with 409 alreadyExists at a held name, such as google_compute_firewall, and for a labelless type whose create the provider source does not show either way.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unmarked live object at the declared id would be overwritten

**What.** GitHub issue #1120, ruled on #1122: a declared Azure resource (azurerm, or azapi_resource) was read at the ARM id its block declares, and it carries no tofu-estate tag. Under declared_untagged's default the plan would propose creating it, and an ARM create is a PUT, which updates an object already at that id instead of failing; the run stops instead, before anything is applied. Both providers read the id before their PUT and fail the apply when an object is there, azapi_resource always and azurerm for most types unless its features block sets skip_import_check_on_create_and_allow_overwriting_existing_resources, so the refusal is usually earlier than an apply-time error and, under azurerm with that flag or a type that skips the read, the only guard against a silent takeover (GitHub issue #2133); the message says which applies to the resource's provider. It holds under declared_untagged = "refuse" (the default), "keep" and "report": unlike #1546's refusal, keep and report do not soften it, since those verbs leave the same create standing, and lint's policy-overwrite-at-key refuses them before any plan. "adopt" and "converge" never reach it, because they admit the object first and the plan writes this estate's markers onto it. policy { declared_untagged = "adopt" } adopts the object, and writing the tofu-estate and tofu-address tags onto it does the same by hand. An azapi_resource whose ARM type takes no tags at its API version (Microsoft.Authorization/roleAssignments, for one) carries no marker and none is looked for: a record in the estate's record store binding it admits it, and without one the message names that record as the missing carrier and offers adopt and live-import -approve, which write it, never tags. An absent object never triggers this; an object carrying another estate's marker, or this estate's for another address, is refused under its own summary, "Live object marked for another owner at the declared id would be overwritten" (GitHub issue #2135); AWS and Kubernetes types are unaffected.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unrecorded live object at a declared identity

**What.** The maintainer's ruling of 2026-10-20: a declared instance of a type with no marker surface was read live at the identity its configuration computes, and the estate's record store holds no record of it, so nothing says this estate made the object. It is left out of the prior state and the plan proposes the create, as stock does for an object its state does not hold. A destroy that left the object in place (a google_project_service with disable_on_destroy unset) and a lost record store both end here. AWS types are unaffected: their untaggable types are attachments owned through their tagged parents. Restoring the record store, live-import from a state file, or policy { declared_untagged = "adopt" } admits the object.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Unsupported resource type for the provider

**What.** A resource's type is not one the configured provider serves.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Values from another estate are as of its last apply

**What.** A warning on every successful cross-estate output read: the values are a copy as of the other estate's last apply, with the time it recorded them.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Values from another estate are as that estate's plan proposes them

**What.** A warning on every cross-estate output read answered from another estate's plan rather than its record, which its saved plan's apply checks against the record (#2051).

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Workspaces share this estate's records

**What.** GitHub issue #2221: two or more workspaces (an Atmos stack per workspace is the usual way) have applied to the same estate. Workspaces are ignored under live resource markers, so they read and write the same records and the same marked resources. This is a warning naming both; give each environment its own estate name if they are meant to be separate.

**Where.** The projection pass, raised by `internal/live/projection`.

**How often.** Not measured: absent from the corpus artifact this was generated against.

#### Ownership marker conflict

**What.** The configuration already sets an ownership tag by hand, to a value other than the one this estate's markers require. Overwriting it would move ownership of a live resource without anyone saying so, so the run stops instead.

**Where.** The stamp pass, raised by `internal/live/stamp`.

**How often.** Blocked no configuration in the measured corpus.

#### Ownership markers not stamped

**What.** A resource's tags could not be given this estate's ownership markers - most often an untaggable type. Reported as a warning, because the resource is still identifiable from its configuration. Also the form a marker-only resource takes when this run could not read its type's schema at all: whether it can carry a marker is then unknown rather than known to be impossible, and an unknown is never reported as the error below. A third case is a type that HAS a settable tags map whose documented vocabulary an ownership marker cannot be spelled in - a key space the provider defines rather than the configuration, or a character set and length the escaped address does not fit. GCP's resource-manager tag bindings are the found example: keys must name TagKey objects that already exist, and on several types the field forces replacement when mutated. A type with no tag surface at all stays silent, because being identified by an argument instead of a marker is ordinary and hundreds of types are; a tag surface that exists and cannot be used is not, so it is said out loud.

**Where.** The stamp pass, raised by `internal/live/stamp`.

**How often.** Blocked no configuration in the measured corpus.

<!-- limits-gen:end refusal-entries -->

## Behavioral limits (runtime, not lint)

The entries above are lint matters. Each has a fixture directory and an
asserted rule. The limits below are runtime behaviors of the implemented
mode, documented here and asserted by the integration tests named in each.

**A Route 53 record is served from the local state file on its zone's
listing only in the plain case.** On `-refresh=false` (#2232) a record whose
zone listing holds exactly its identity with the values in the file is served
without a read. These read instead, every plan, and cost what they cost
before: an alias record; a record whose declared `name` is not the FQDN the
listing reports (a relative name, upper case, a trailing dot); a `zone_id`
written as `/hostedzone/Z...`; any zone whose listing failed or whose provider
predates the `aws_route53_record` list resource (hashicorp/aws 6.29.0). A zone
is listed whole, so one holding many records the estate does not declare pays
a page per 300 record sets for the listing.
(`internal/live/projection/scopedlisting.go`, `scopedlisting_test.go`.)

**`terraform_remote_state` is read from its own backend before resolution
needs it, with backend credentials assumed present.** #179 stage 3 gives it
the same eligibility and read pipeline stage 1 gives an ordinary provider
data source and stage 2 gives `tfe_outputs`: its own arguments (`backend`,
`config`, `workspace`) must be statically evaluable - the same rule any data
source's own arguments draw - and the maintainer's ruling on #181 treats the
backend's actual reachability and credentials as a fact about this run, not
about the configuration, exactly as stage 1 already treats the `aws`
provider block. A backend this binary does not link, one that cannot be
reached, a missing key or workspace, or a state snapshot this fork cannot
decode (a newer format, or encryption it cannot open) all refuse under
"Cross-stack state unavailable", quoted from the backend, never guessed at.
(`internal/live/dataread/read.go`, `reader.readSource`'s `RemoteState`
branch; `internal/builtin/providers/tf/provider.go`'s
`ReadDataSourceEncrypted` is the actual entry point a plain `ReadDataSource`
call has no room for, since it needs the resource's own address and this
run's encryption setup.)

**A foreign stack's remote state can go stale with no way to detect it.**
The read above is honest about what the backend holds right now, but
nothing in a state file marks that its own stack has moved off state
entirely. Once a producer estate adopts live markers itself, it stops
writing that state file - `terraform_remote_state` pointed at it then keeps
reading a snapshot frozen at migration time: real-looking values, silently
stale, the same wrong-marker shape #178 calls data loss, reached through a
foreign stack instead of a local one. This is not mechanically detectable
from this side of the read: a state file carries no "abandoned as of"
marker, and a live-markers estate has no reason to keep writing one just so
a consumer elsewhere can tell. The eventual native answer is an estate
publishing its own outputs into its `record_store` and cross-stack reads
pointed there instead of at a state file that may no longer be truthful;
that is its own design, filed when stage 3's experience says what it needs
(#179's design issue, "Staleness is the honest limitation"). For a producer
directory that still has its backend block (a hand-written one, Terragrunt's
generated `backend.tf`, Atmos's `backend.tf.json`), the staleness is closed
for outputs by #2213: each apply publishes the estate's recorded outputs there
as an outputs-only state document (`live/OUTPUTS.md`). Otherwise, the
forwarding address for a producer estate that has already adopted live
markers is the same one `terraform_remote_state` itself has always had for
any other cross-stack situation: pass the value across explicitly, or read
the producer's own live resource with a data source of its own type
filtered on its `tofu-estate`/`tofu-address` marker tags (`live/OUTPUTS.md`).

**Removal coverage is the admission table.** A resource block deleted from
the configuration is planned as a destroy because the estate-wide sweep
lists every type in the admission table for this estate's markers. A
resource carrying this estate's markers at a type *outside* the admission
table is not swept and its deletion is not planned. Adoption is a tag
write, so this is reachable by hand-stamping markers onto an unadmitted
type. The markers are the contract, and the admission table is the list of
types the contract is defined over. (The sweep half, a deleted block planned
as a destroy, is asserted in `internal/live/lifecycle/exactness_test.go`.
The unadmitted half holds by construction: `internal/live/discovery`
builds the sweep universe from `identity.AdmittedTypes()`.)

**A resource inside a keyed module gets its own address per instance, and a
hand-written marker there is still the operator's.** A module call that sets
`count` or `for_each` gives its several instances one HCL body for the
resource's `tags` argument, so no single *literal* `tofu-address` is correct
for all of them. Until issue #378, that ended the matter: such a resource
was left alone, and a plan's desired tag set for it therefore carried no
marker at all - which the ordinary tags diff renders as a DELETION of the
marker `live-import` had genuinely written.

#378 answered it by making the literal an interpolation: the configuration
rewrite wrote a template over `tofu.marker_module_prefix`, an evaluator
symbol this fork added to the language for that one reader, and each
instance of the call rendered its own address out of the one shared body.
That symbol, the lint rule reserving it, and the rewrite that wrote it are
all retired as of issue #644. The marker writer is now
`internal/live/projection`'s `NodeResolver.AdjustConfigValue`, called once
per concrete `addrs.AbsResourceInstance` with that instance's already
evaluated configuration value, so the address it writes is
`module.container_definition["fluent-bit"].aws_cloudwatch_log_group.this[0]`
escaped - a plain string it has in hand - with no template, no shared body
and no evaluator symbol anywhere in the path. Nesting, `count`'d calls and
`for_each`'d calls are all the same case to it, because the instance
address already carries every step of the path.

**A hand-written marker there is still the operator's.** A resource that
already writes `tofu-address` in its own `tags` is untouched: the node
writer verifies an existing marker against what this run resolved and
refuses on disagreement ("Ownership marker conflict") rather than
overwriting it, which is the same rule the configuration rewrite followed.
The `each.key`-threaded-through-a-variable idiom
(`live/e2e/estate-module-keyed/` is the fixture, crossed live against the
emulator by `internal/live/lifecycle/module_keyed_live_test.go`) keeps
working unchanged.

**A `count`'d module call needs no special case any more.** `count` on a
module block used to be answered differently from `for_each`, because the
configuration rewrite had to resolve the call's `count` itself before it
could know which instance a shared body was being written for: a `count` of
exactly 1 was stamped with that instance's key, a `count` of 0 was not
walked, and anything above 1 was keyed. None of that survives the seam
change - the plan walk has already expanded the call by the time
`AdjustConfigValue` is asked about an instance, so `module.sites[0]` and
`module.sites[1]` are simply two instances with two addresses.
`RuleChildModule` still refuses a module call whose own arguments read
`count.index` in a shape it cannot prove injective (see "child-module"
above), which is a separate rule about identity resolution and is
unaffected.

**A multi-configuration estate's adoption hint may name the wrong region.**
Marker discovery itself is per provider configuration. `liveDiscover`
runs one `discovery.Discover` pass per configuration among the estate's
managed resources and the ones its discovery-needing resources use, and
`discovery.Merge` combines them; `discovery.Request.ScopeProvider` narrows
each pass to the resolutions whose own resource block names that
configuration, so a pass never lists for - and so can never bind - a
resource belonging to another account or region. A CloudFront estate is the
ordinary case: WAFv2 web ACLs and ACM certificates for CloudFront must live
in one particular region while the rest of the estate does not, so AWS's own
guidance produces a default configuration plus an aliased one with
discovery-needing resources on both sides (issues #69 and #283).

What is still single is the *adoption hint*. Its `--region` and
`--endpoint-url` flags come from the first of the discovery-needing
resources' provider configurations in address order, or from the first pass's
when nothing needed discovery. For a foreign resource found under a
different provider configuration, that can be the wrong region. What is wrong
is the printed command rather than the plan, and splitting the hint by
provider needs a larger change to `internal/live/foreign`. Materializing
undeclared instances does not go through the hint: callers use the
per-address provider map instead, so an undeclared instance is created
through whichever configuration found it.
(`internal/command/live_plan.go`, `liveDiscover`'s second and third
return values; `liveDiscoveryPassProviders` for the pass set.
Multi-configuration behavior is pinned by `internal/live/discovery`'s
`TestAliasedProvidersAgainstFloci`, fixture at
`internal/live/discovery/testdata/alias-e2e/`, and at the command level by
`TestLivePlan_needsDiscoveryBindsThroughItsOwnProvider` and
`TestLivePlan_needsDiscoveryDoesNotBindAcrossProviders`.)

**An out-of-band change to a `kubernetes_manifest` label or annotation the
configuration declares churns the plan, where stock swallows it; one the
configuration has stopped declaring is never removed.** Both follow from the
same fact, and both are what a live run costs on this one type. The
provider's `computed_fields` argument (default `metadata.annotations` and
`metadata.labels`) tells it to take the LIVE object's value at those paths
unless the configuration differs from the PRIOR MANIFEST, which in a
state-backed run is what was last applied. choudoufu has no last-applied
value to offer: it builds the prior manifest fresh on every plan, from the
configuration, and GitHub issue #1177 is what that costs when it is done
naively - the comparison compares the configuration with itself, and no edit
to a label or an annotation could ever plan or apply at all.
`mirrorManifestComputedFields` gives the prior the live object's value for
every key the configuration declares, which makes the edit visible, and two
differences from stock follow from the same substitution. A declared key
changed or deleted with `kubectl` now reads as a difference and the plan
proposes writing the configuration back, where stock's `computed_fields`
takes the live value and says `No changes.` - that direction is deliberate
(it is what #1079's marker arm has always done for `tofu-estate`, and it is
what lets a saved plan's staleness check see an out-of-band `kubectl
label`), and "config edited" and "live drifted" are not distinguishable
without a last-applied value, so making the first visible necessarily makes
the second visible. A key REMOVED from the
configuration is the other direction, and #1211 closed it: it is absent
from the prior for the same reason it is absent from the configuration, so
nothing on the object or in the configuration can say it was ever
declared. The estate's own residue record says it - the label and
annotation keys each apply declared, beside the `wait_for_*` arguments
that member already held - and the removal set is `(recorded) \
(currently declared)`, intersected with the live object's
`metadata.managedFields` as a safety rail. The rail is not the source, and
that is measured rather than chosen: `computed_fields` makes the apply
resend every key the object already had, so server-side apply records this
estate as the writer of keys nobody declared, and one apply later
`managedFields` claims `kubernetes.io/metadata.name` with no co-owner to
filter on. A removal rule sourced there proposes deleting a label the API
server writes straight back. Degradation is toward silence rather than
churn: no record proposes removing nothing (the pre-#1211 answer), and a
stale record still says what was last declared, which is the wanted
semantic. A candidate the rail cannot confirm earns a warning naming the
key, not silence. A key the configuration does not declare is untouched in
every case, which is the half of `computed_fields` that matters most:
`kubernetes.io/metadata.name`,
`kubectl.kubernetes.io/last-applied-configuration`, `cert-manager.io/*` and
`meta.helm.sh/*` are the server's and stay the server's.
(`internal/live/projection/nodestamp_manifest.go`,
`mirrorManifestComputedFields`, and `manifestkeys.go`; pinned by
`TestMirrorManifestComputedFieldsFollowsTheLiveObject`,
`TestMirrorManifestComputedFieldsIsWhatMakesTheEditVisible`,
`TestMirrorManifestComputedFieldsLeavesForeignKeysAlone` and
`TestWriteBackRecordsTheDeclaredManifestKeys`, and end to end by the
`k8s-a-label-is-a-change` smoke scenario.)

**Untaggable types carry no ownership marker of their own.** <!-- survey-gen:begin untaggable-admitted -->
`aws_accessanalyzer_archive_rule`,
`aws_acmpca_certificate_authority_certificate`, `aws_acmpca_policy`,
`aws_alb_listener_certificate`, `aws_alb_target_group_attachment`,
`aws_amplify_backend_environment`, `aws_amplify_domain_association`,
`aws_api_gateway_base_path_mapping`,
`aws_api_gateway_documentation_version`, `aws_api_gateway_gateway_response`,
`aws_api_gateway_integration`, `aws_api_gateway_integration_response`,
`aws_api_gateway_method`, `aws_api_gateway_method_response`,
`aws_api_gateway_method_settings`, `aws_api_gateway_model`,
`aws_api_gateway_rest_api_policy`, `aws_api_gateway_usage_plan_key`,
`aws_app_cookie_stickiness_policy`, `aws_appautoscaling_policy`,
`aws_appflow_connector_profile`, `aws_apprunner_custom_domain_association`,
`aws_apprunner_default_auto_scaling_configuration_version`,
`aws_appstream_fleet_stack_association`, `aws_appstream_user`,
`aws_appstream_user_stack_association`, `aws_appsync_api_cache`,
`aws_appsync_domain_name`, `aws_appsync_domain_name_api_association`,
`aws_arczonalshift_autoshift_observer_notification_status`,
`aws_arczonalshift_zonal_autoshift_configuration`,
`aws_athena_prepared_statement`, `aws_auditmanager_account_registration`,
`aws_autoscaling_group`, `aws_autoscaling_lifecycle_hook`,
`aws_autoscaling_policy`, `aws_autoscaling_schedule`,
`aws_autoscaling_traffic_source_attachment`,
`aws_backup_restore_testing_selection`,
`aws_bedrock_model_invocation_logging_configuration`,
`aws_bedrockagentcore_resource_policy`,
`aws_bedrockagentcore_workload_identity`, `aws_cloudfront_cache_policy`,
`aws_cloudfront_monitoring_subscription`,
`aws_cloudfront_origin_request_policy`,
`aws_cloudfront_realtime_log_config`,
`aws_cloudfront_response_headers_policy`, `aws_cloudfrontkeyvaluestore_key`,
`aws_cloudwatch_dashboard`, `aws_cloudwatch_event_api_destination`,
`aws_cloudwatch_event_archive`, `aws_cloudwatch_event_connection`,
`aws_cloudwatch_event_endpoint`, `aws_cloudwatch_event_permission`,
`aws_cloudwatch_event_target`, `aws_cloudwatch_log_account_policy`,
`aws_cloudwatch_log_metric_filter`, `aws_cloudwatch_log_resource_policy`,
`aws_cloudwatch_log_stream`, `aws_cloudwatch_log_subscription_filter`,
`aws_cloudwatch_log_transformer`, `aws_cloudwatch_otel_enrichment`,
`aws_codeartifact_domain_permissions_policy`,
`aws_codeartifact_repository_permissions_policy`, `aws_codebuild_webhook`,
`aws_codecommit_approval_rule_template_association`,
`aws_codedeploy_deployment_config`,
`aws_cognito_identity_pool_provider_principal_tag`,
`aws_cognito_identity_pool_roles_attachment`,
`aws_cognito_identity_provider`, `aws_cognito_resource_server`,
`aws_cognito_risk_configuration`, `aws_cognito_user`,
`aws_cognito_user_group`, `aws_cognito_user_in_group`,
`aws_cognito_user_pool_domain`, `aws_cognito_user_pool_ui_customization`,
`aws_config_conformance_pack`, `aws_config_organization_conformance_pack`,
`aws_config_remediation_configuration`,
`aws_connect_lambda_function_association`,
`aws_connect_phone_number_contact_flow_association`,
`aws_connect_user_hierarchy_structure`, `aws_controltower_control`,
`aws_datapipeline_pipeline_definition`, `aws_datazone_asset_type`,
`aws_datazone_environment_blueprint_configuration`,
`aws_db_instance_role_association`, `aws_db_proxy_default_target_group`,
`aws_detective_member`, `aws_devopsguru_event_sources_config`,
`aws_devopsguru_resource_collection`, `aws_devopsguru_service_integration`,
`aws_directory_service_conditional_forwarder`,
`aws_directory_service_trust`, `aws_dynamodb_global_secondary_index`,
`aws_dynamodb_global_table`, `aws_dynamodb_kinesis_streaming_destination`,
`aws_dynamodb_resource_policy`, `aws_ebs_fast_snapshot_restore`,
`aws_ebs_snapshot_block_public_access`, `aws_ec2_allowed_images_settings`,
`aws_ec2_client_vpn_route`, `aws_ec2_local_gateway_route`,
`aws_ec2_managed_prefix_list_entry`,
`aws_ec2_transit_gateway_metering_policy_entry`,
`aws_ec2_transit_gateway_policy_table_association`,
`aws_ec2_transit_gateway_route`,
`aws_ec2_transit_gateway_route_table_association`,
`aws_ec2_transit_gateway_route_table_propagation`,
`aws_ecr_lifecycle_policy`, `aws_ecr_pull_through_cache_rule`,
`aws_ecr_pull_time_update_exclusion`,
`aws_ecr_repository_creation_template`, `aws_ecr_repository_policy`,
`aws_ecrpublic_repository_policy`, `aws_ecs_cluster_capacity_providers`,
`aws_efs_backup_policy`, `aws_efs_file_system_policy`,
`aws_efs_replication_configuration`, `aws_eks_access_policy_association`,
`aws_elasticache_user_group_association`, `aws_emr_security_configuration`,
`aws_emr_studio_session_mapping`, `aws_fis_target_account_configuration`,
`aws_fsx_s3_access_point_attachment`, `aws_glue_catalog_table`,
`aws_glue_catalog_table_optimizer`, `aws_glue_classifier`,
`aws_glue_data_catalog_encryption_settings`, `aws_glue_resource_policy`,
`aws_glue_security_configuration`, `aws_glue_user_defined_function`,
`aws_grafana_workspace_saml_configuration`, `aws_guardduty_member`,
`aws_guardduty_organization_admin_account`,
`aws_guardduty_organization_configuration`, `aws_iam_account_alias`,
`aws_iam_account_password_policy`, `aws_iam_group`, `aws_iam_group_policy`,
`aws_iam_group_policy_attachment`, `aws_iam_role_policies_exclusive`,
`aws_iam_role_policy`, `aws_iam_role_policy_attachment`,
`aws_iam_role_policy_attachments_exclusive`,
`aws_iam_user_group_membership`, `aws_iam_user_login_profile`,
`aws_iam_user_policy`, `aws_iam_user_policy_attachment`,
`aws_inspector2_delegated_admin_account`,
`aws_inspector2_member_association`, `aws_internet_gateway_attachment`,
`aws_iot_event_configurations`, `aws_iot_thing`,
`aws_iot_thing_group_membership`, `aws_kinesis_account_settings`,
`aws_kinesis_resource_policy`, `aws_kms_alias`,
`aws_lakeformation_data_cells_filter`, `aws_lakeformation_lf_tag`,
`aws_lakeformation_lf_tag_expression`,
`aws_lambda_function_event_invoke_config`,
`aws_lambda_function_scaling_config`, `aws_lambda_layer_version_permission`,
`aws_lambda_permission`, `aws_lambda_provisioned_concurrency_config`,
`aws_launch_configuration`, `aws_lb_listener_certificate`,
`aws_lb_target_group_attachment`, `aws_lb_trust_store_revocation`,
`aws_lexv2models_bot_locale`, `aws_licensemanager_association`,
`aws_lightsail_bucket_resource_access`, `aws_lightsail_domain_entry`,
`aws_lightsail_lb_attachment`, `aws_lightsail_lb_certificate`,
`aws_lightsail_lb_certificate_attachment`, `aws_lightsail_static_ip`,
`aws_location_tracker_association`,
`aws_macie2_classification_export_configuration`,
`aws_macie2_organization_admin_account`, `aws_msk_cluster_policy`,
`aws_msk_scram_secret_association`,
`aws_msk_single_scram_secret_association`, `aws_msk_topic`,
`aws_nat_gateway_eip_association`, `aws_network_acl_rule`,
`aws_network_interface_sg_attachment`,
`aws_networkfirewall_logging_configuration`,
`aws_networkmanager_attachment_routing_policy_label`,
`aws_networkmanager_core_network_policy_attachment`,
`aws_networkmanager_customer_gateway_association`,
`aws_networkmanager_link_association`,
`aws_networkmanager_prefix_list_association`,
`aws_networkmanager_transit_gateway_registration`,
`aws_notifications_channel_association`,
`aws_notifications_managed_notification_account_contact_association`,
`aws_notifications_managed_notification_additional_channel_association`,
`aws_notifications_notification_hub`,
`aws_notifications_organizational_unit_association`,
`aws_observabilityadmin_telemetry_enrichment`,
`aws_observabilityadmin_telemetry_evaluation`,
`aws_observabilityadmin_telemetry_evaluation_for_organization`,
`aws_opensearch_authorize_vpc_endpoint_access`,
`aws_opensearch_package_association`,
`aws_opensearchserverless_access_policy`,
`aws_opensearchserverless_lifecycle_policy`,
`aws_opensearchserverless_security_policy`,
`aws_organizations_delegated_administrator`,
`aws_organizations_policy_attachment`, `aws_paymentcryptography_key_alias`,
`aws_pinpointsmsvoicev2_event_destination`,
`aws_pinpointsmsvoicev2_resource_policy`,
`aws_prometheus_alert_manager_definition`,
`aws_prometheus_query_logging_configuration`,
`aws_prometheus_scraper_logging_configuration`,
`aws_quicksight_refresh_schedule`, `aws_ram_principal_association`,
`aws_ram_resource_association`, `aws_rds_cluster_role_association`,
`aws_redshift_endpoint_access`, `aws_redshift_endpoint_authorization`,
`aws_redshift_logging`, `aws_redshiftserverless_custom_domain_association`,
`aws_resourcegroups_resource`, `aws_route`, `aws_route53_cidr_collection`,
`aws_route53_cidr_location`, `aws_route53_hosted_zone_dnssec`,
`aws_route53_key_signing_key`, `aws_route53_record`,
`aws_route53_resolver_firewall_rule`,
`aws_route53_vpc_association_authorization`, `aws_route53_zone_association`,
`aws_route_table_association`, `aws_s3_account_public_access_block`,
`aws_s3_bucket_accelerate_configuration`,
`aws_s3_bucket_analytics_configuration`,
`aws_s3_bucket_intelligent_tiering_configuration`,
`aws_s3_bucket_inventory`, `aws_s3_bucket_lifecycle_configuration`,
`aws_s3_bucket_metric`, `aws_s3_bucket_object_lock_configuration`,
`aws_s3_bucket_policy`, `aws_s3_bucket_public_access_block`,
`aws_s3_bucket_replication_configuration`,
`aws_s3_bucket_request_payment_configuration`,
`aws_s3_bucket_server_side_encryption_configuration`,
`aws_s3_bucket_versioning`, `aws_s3control_bucket_lifecycle_configuration`,
`aws_s3control_bucket_policy`, `aws_s3control_multi_region_access_point`,
`aws_s3control_object_lambda_access_point`,
`aws_s3control_object_lambda_access_point_policy`,
`aws_s3files_file_system_policy`, `aws_s3tables_table_bucket_policy`,
`aws_s3vectors_vector_bucket_policy`,
`aws_sagemaker_model_package_group_policy`,
`aws_sagemaker_servicecatalog_portfolio_status`, `aws_scheduler_schedule`,
`aws_secretsmanager_secret_policy`, `aws_secretsmanager_secret_rotation`,
`aws_secretsmanager_tag`, `aws_security_group_rule`,
`aws_securityhub_configuration_policy_association`,
`aws_securityhub_member`, `aws_securityhub_organization_admin_account`,
`aws_securityhub_standards_control`,
`aws_securityhub_standards_control_association`,
`aws_service_discovery_instance`,
`aws_servicecatalog_budget_resource_association`,
`aws_servicecatalog_portfolio_share`,
`aws_servicecatalog_principal_portfolio_association`,
`aws_servicecatalog_product_portfolio_association`,
`aws_servicecatalog_tag_option_resource_association`,
`aws_servicecatalogappregistry_attribute_group_association`,
`aws_servicequotas_auto_management`, `aws_servicequotas_service_quota`,
`aws_ses_identity_policy`, `aws_ses_receipt_filter`, `aws_ses_receipt_rule`,
`aws_ses_receipt_rule_set`, `aws_ses_template`,
`aws_sesv2_account_vdm_attributes`, `aws_sesv2_email_identity_policy`,
`aws_sesv2_tenant_resource_association`,
`aws_shield_protection_health_check_association`,
`aws_signer_signing_profile_permission`, `aws_sns_topic_policy`,
`aws_spot_datafeed_subscription`, `aws_sqs_queue_policy`,
`aws_ssm_maintenance_window_target`, `aws_ssm_patch_group`,
`aws_ssm_resource_data_sync`, `aws_ssm_service_setting`,
`aws_ssoadmin_account_assignment`, `aws_ssoadmin_application_assignment`,
`aws_ssoadmin_customer_managed_policy_attachments_exclusive`,
`aws_ssoadmin_instance_access_control_attributes`,
`aws_ssoadmin_managed_policy_attachment`,
`aws_ssoadmin_managed_policy_attachments_exclusive`,
`aws_ssoadmin_permission_set_inline_policy`,
`aws_ssoadmin_permissions_boundary_attachment`, `aws_ssoadmin_region`,
`aws_synthetics_group_association`, `aws_transfer_access`,
`aws_transfer_web_app_customization`,
`aws_verifiedaccess_instance_logging_configuration`,
`aws_verifiedaccess_instance_trust_provider_attachment`,
`aws_volume_attachment`, `aws_vpc_block_public_access_options`,
`aws_vpc_dhcp_options_association`, `aws_vpc_endpoint_policy`,
`aws_vpc_endpoint_private_dns`, `aws_vpc_endpoint_route_table_association`,
`aws_vpc_endpoint_security_group_association`,
`aws_vpc_endpoint_subnet_association`, `aws_vpc_ipam_pool_cidr`,
`aws_vpc_route_server_propagation`, `aws_vpc_route_server_vpc_association`,
`aws_vpc_security_group_rules_exclusive`,
`aws_vpc_security_group_vpc_association`, `aws_vpclattice_auth_policy`,
`aws_vpclattice_resource_policy`, `aws_wafregional_web_acl_association`,
`aws_wafv2_web_acl_association`, `aws_wafv2_web_acl_logging_configuration`,
`aws_wafv2_web_acl_rule`, `aws_workmail_domain`,
`aws_workspacesweb_browser_settings_association`,
`aws_workspacesweb_data_protection_settings_association`,
`aws_workspacesweb_ip_access_settings_association`,
`aws_workspacesweb_network_settings_association`,
`aws_workspacesweb_session_logger_association`,
`aws_workspacesweb_trust_store_association`,
`aws_workspacesweb_user_access_logging_settings_association`,
`aws_workspacesweb_user_settings_association`, `aws_xray_encryption_config`,
`aws_xray_resource_policy`, `aws_xray_trace_segment_destination`,
`kubernetes_cluster_role_binding`, `kubernetes_config_map`,
`kubernetes_namespace` and `kubernetes_storage_class`<!-- survey-gen:end untaggable-admitted --> carry no tags argument - the AWS-shaped test this roster runs. For the AWS
types above that means no marker-based sweep has anything to search on:
their identity is built from their own configuration, which is a problem
the moment a resource block is removed rather than destroyed. With no
marker to search on and no configuration left to build the identity from,
deleting the resource block looks indistinguishable from the resource
never having existed. Issue #60 is the two ways this fork closes that gap
for them, and the residue left once both are applied.

The four Kubernetes types are a different case, not a genuinely markerless
one: `hashicorp/kubernetes` has no `tags` argument on any type, but these
four carry a settable `metadata.labels` map, this substrate's own marker
(`markers.LabelSurface`, issue #1016/#1061), and the ordinary Kubernetes
estate sweep already finds them by their `tofu-estate` label. They appear
in this roster only because "carries no `tags` argument" is the test it
runs, not because nothing marks them - see issue #1600's ruling (tier A
reads the substrate's own marker: tags on AWS, labels on Kubernetes).

**Some are swept via a parent read instead (issue #60).** An untaggable
type whose identity is composed from an admitted, taggable parent's own
identity, since a bucket policy's `bucket` is the same string as the bucket's
own identity, and the same holds for a role, a topic, a queue, a
route table or a hosted zone, does not need a marker of its own: reading
the parent tells the sweep the child's identity too, so the child's live
existence is one read away with no memory required. This is derived, not a
second hand list: `internal/live/identity`'s `ParentOf` reads the same
`Components` every identity resolution already reads, matched against
which admitted types are themselves taggable
(`live/survey-full.json`'s signal here, the provider's own schema at run
time), and `SingleParentComponent` narrows that to the case where nothing
besides the parent's value is needed, the "named-singleton child" the
identity table's own comments already name for `aws_s3_bucket_policy` and
`aws_sns_topic_policy`. <!-- survey-gen:begin untaggable-parent-read -->
| Type | Parent | Removed by this leg |
|---|---|---|
| `aws_acmpca_certificate_authority_certificate` | `aws_acmpca_certificate_authority` | no (report-only) |
| `aws_alb_listener_certificate` | `aws_alb_listener` | no (report-only) |
| `aws_alb_target_group_attachment` | `aws_alb_target_group` | no (report-only) |
| `aws_amplify_backend_environment` | `aws_amplify_app` | no (report-only) |
| `aws_amplify_domain_association` | `aws_amplify_app` | no (report-only) |
| `aws_api_gateway_base_path_mapping` | `aws_api_gateway_domain_name` | no (report-only) |
| `aws_api_gateway_documentation_version` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_gateway_response` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_integration` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_integration_response` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_method` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_method_response` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_method_settings` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_model` | `aws_api_gateway_domain_name` | no (report-only) |
| `aws_api_gateway_rest_api_policy` | `aws_api_gateway_rest_api` | no (report-only) |
| `aws_api_gateway_usage_plan_key` | `aws_api_gateway_usage_plan` | no (report-only) |
| `aws_apprunner_custom_domain_association` | `aws_apprunner_service` | no (report-only) |
| `aws_appsync_api_cache` | `aws_appsync_api` | no (report-only) |
| `aws_athena_prepared_statement` | `aws_athena_workgroup` | no (report-only) |
| `aws_cloudfront_monitoring_subscription` | `aws_cloudfront_distribution` | no (report-only) |
| `aws_cloudwatch_event_target` | `aws_cloudwatch_event_rule` | no (report-only) |
| `aws_cloudwatch_log_transformer` | `aws_cloudwatch_log_group` | no (report-only) |
| `aws_codeartifact_domain_permissions_policy` | `aws_codeartifact_domain` | no (report-only) |
| `aws_codeartifact_repository_permissions_policy` | `aws_codeartifact_repository` | no (report-only) |
| `aws_cognito_identity_pool_provider_principal_tag` | `aws_cognito_identity_pool` | no (report-only) |
| `aws_cognito_identity_pool_roles_attachment` | `aws_cognito_identity_pool` | no (report-only) |
| `aws_cognito_identity_provider` | `aws_cognito_user_pool` | no (report-only) |
| `aws_cognito_resource_server` | `aws_cognito_user_pool` | no (report-only) |
| `aws_cognito_risk_configuration` | `aws_cognito_user_pool` | no (report-only) |
| `aws_cognito_user` | `aws_cognito_user_pool` | no (report-only) |
| `aws_cognito_user_group` | `aws_cognito_user_pool` | no (report-only) |
| `aws_cognito_user_in_group` | `aws_cognito_user_pool` | no (report-only) |
| `aws_cognito_user_pool_ui_customization` | `aws_cognito_user_pool` | no (report-only) |
| `aws_connect_phone_number_contact_flow_association` | `aws_connect_phone_number` | no (report-only) |
| `aws_datapipeline_pipeline_definition` | `aws_datapipeline_pipeline` | no (report-only) |
| `aws_datazone_environment_blueprint_configuration` | `aws_datazone_domain` | no (report-only) |
| `aws_detective_member` | `aws_detective_graph` | no (report-only) |
| `aws_ec2_client_vpn_route` | `aws_ec2_client_vpn_endpoint` | no (report-only) |
| `aws_ec2_local_gateway_route` | `aws_ec2_local_gateway_route_table` | no (report-only) |
| `aws_ec2_managed_prefix_list_entry` | `aws_ec2_managed_prefix_list` | no (report-only) |
| `aws_ec2_transit_gateway_metering_policy_entry` | `aws_ec2_transit_gateway_metering_policy` | no (report-only) |
| `aws_ec2_transit_gateway_policy_table_association` | `aws_ec2_transit_gateway_policy_table` | no (report-only) |
| `aws_ec2_transit_gateway_route_table_association` | `aws_ec2_transit_gateway_route_table` | no (report-only) |
| `aws_ec2_transit_gateway_route_table_propagation` | `aws_ec2_transit_gateway_route_table` | no (report-only) |
| `aws_ecr_lifecycle_policy` | `aws_ecr_repository` | no (report-only) |
| `aws_ecr_repository_policy` | `aws_ecr_repository` | no (report-only) |
| `aws_ecrpublic_repository_policy` | `aws_ecrpublic_repository` | no (report-only) |
| `aws_efs_backup_policy` | `aws_efs_file_system` | no (report-only) |
| `aws_efs_file_system_policy` | `aws_efs_file_system` | no (report-only) |
| `aws_elasticache_user_group_association` | `aws_elasticache_user_group` | no (report-only) |
| `aws_emr_studio_session_mapping` | `aws_emr_studio` | no (report-only) |
| `aws_fis_target_account_configuration` | `aws_fis_experiment_template` | no (report-only) |
| `aws_glue_catalog_table` | `aws_glue_catalog` | no (report-only) |
| `aws_glue_catalog_table_optimizer` | `aws_glue_catalog` | no (report-only) |
| `aws_glue_data_catalog_encryption_settings` | `aws_glue_catalog` | no (report-only) |
| `aws_glue_user_defined_function` | `aws_glue_catalog` | no (report-only) |
| `aws_grafana_workspace_saml_configuration` | `aws_grafana_workspace` | no (report-only) |
| `aws_guardduty_member` | `aws_guardduty_detector` | no (report-only) |
| `aws_guardduty_organization_configuration` | `aws_guardduty_detector` | no (report-only) |
| `aws_iam_group_policy_attachment` | `aws_iam_policy` | no (report-only) |
| `aws_iam_role_policy` | `aws_iam_role` | yes |
| `aws_iam_role_policy_attachment` | `aws_iam_role` | no (report-only) |
| `aws_iam_user_group_membership` | `aws_iam_user` | no (report-only) |
| `aws_iam_user_login_profile` | `aws_iam_user` | no (report-only) |
| `aws_iam_user_policy` | `aws_iam_user` | no (report-only) |
| `aws_iam_user_policy_attachment` | `aws_iam_user` | no (report-only) |
| `aws_internet_gateway_attachment` | `aws_internet_gateway` | no (report-only) |
| `aws_lambda_function_event_invoke_config` | `aws_lambda_function` | no (report-only) |
| `aws_lambda_function_scaling_config` | `aws_lambda_function` | no (report-only) |
| `aws_lb_listener_certificate` | `aws_lb_listener` | no (report-only) |
| `aws_lb_target_group_attachment` | `aws_lb_target_group` | no (report-only) |
| `aws_lb_trust_store_revocation` | `aws_lb_trust_store` | no (report-only) |
| `aws_lexv2models_bot_locale` | `aws_lexv2models_bot` | no (report-only) |
| `aws_lightsail_lb_certificate` | `aws_lightsail_lb` | no (report-only) |
| `aws_location_tracker_association` | `aws_location_tracker` | no (report-only) |
| `aws_msk_cluster_policy` | `aws_msk_cluster` | no (report-only) |
| `aws_msk_scram_secret_association` | `aws_msk_cluster` | no (report-only) |
| `aws_msk_single_scram_secret_association` | `aws_msk_cluster` | no (report-only) |
| `aws_msk_topic` | `aws_msk_cluster` | no (report-only) |
| `aws_nat_gateway_eip_association` | `aws_nat_gateway` | no (report-only) |
| `aws_network_acl_rule` | `aws_network_acl` | no (report-only) |
| `aws_network_interface_sg_attachment` | `aws_network_interface` | no (report-only) |
| `aws_networkfirewall_logging_configuration` | `aws_networkfirewall_firewall` | no (report-only) |
| `aws_networkmanager_attachment_routing_policy_label` | `aws_networkmanager_core_network` | no (report-only) |
| `aws_networkmanager_core_network_policy_attachment` | `aws_networkmanager_core_network` | no (report-only) |
| `aws_networkmanager_customer_gateway_association` | `aws_networkmanager_global_network` | no (report-only) |
| `aws_networkmanager_link_association` | `aws_networkmanager_link` | no (report-only) |
| `aws_networkmanager_prefix_list_association` | `aws_networkmanager_core_network` | no (report-only) |
| `aws_networkmanager_transit_gateway_registration` | `aws_networkmanager_global_network` | no (report-only) |
| `aws_notifications_channel_association` | `aws_notifications_notification_configuration` | no (report-only) |
| `aws_notifications_organizational_unit_association` | `aws_notifications_notification_configuration` | no (report-only) |
| `aws_organizations_delegated_administrator` | `aws_organizations_account` | no (report-only) |
| `aws_organizations_policy_attachment` | `aws_organizations_policy` | no (report-only) |
| `aws_prometheus_alert_manager_definition` | `aws_prometheus_workspace` | no (report-only) |
| `aws_prometheus_query_logging_configuration` | `aws_prometheus_workspace` | no (report-only) |
| `aws_prometheus_scraper_logging_configuration` | `aws_prometheus_scraper` | no (report-only) |
| `aws_quicksight_refresh_schedule` | `aws_quicksight_data_set` | no (report-only) |
| `aws_ram_principal_association` | `aws_ram_resource_share` | no (report-only) |
| `aws_ram_resource_association` | `aws_ram_resource_share` | no (report-only) |
| `aws_resourcegroups_resource` | `aws_resourcegroups_group` | no (report-only) |
| `aws_route` | `aws_route_table` | no (report-only) |
| `aws_route53_record` | `aws_route53_zone` | no (report-only) |
| `aws_route53_resolver_firewall_rule` | `aws_route53_resolver_firewall_domain_list` | no (report-only) |
| `aws_route53_vpc_association_authorization` | `aws_route53_zone` | no (report-only) |
| `aws_route53_zone_association` | `aws_route53_zone` | no (report-only) |
| `aws_route_table_association` | `aws_route_table` | no (report-only) |
| `aws_s3_bucket_accelerate_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_analytics_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_intelligent_tiering_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_inventory` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_lifecycle_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_metric` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_object_lock_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_policy` | `aws_s3_bucket` | yes |
| `aws_s3_bucket_public_access_block` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_replication_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_request_payment_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_server_side_encryption_configuration` | `aws_s3_bucket` | no (report-only) |
| `aws_s3_bucket_versioning` | `aws_s3_bucket` | no (report-only) |
| `aws_s3control_bucket_lifecycle_configuration` | `aws_s3control_bucket` | no (report-only) |
| `aws_s3control_bucket_policy` | `aws_s3control_bucket` | no (report-only) |
| `aws_s3files_file_system_policy` | `aws_s3files_file_system` | no (report-only) |
| `aws_s3tables_table_bucket_policy` | `aws_s3tables_table_bucket` | no (report-only) |
| `aws_s3vectors_vector_bucket_policy` | `aws_s3vectors_vector_bucket` | no (report-only) |
| `aws_sagemaker_model_package_group_policy` | `aws_sagemaker_model_package_group` | no (report-only) |
| `aws_secretsmanager_secret_policy` | `aws_secretsmanager_secret` | no (report-only) |
| `aws_secretsmanager_secret_rotation` | `aws_secretsmanager_secret` | no (report-only) |
| `aws_secretsmanager_tag` | `aws_secretsmanager_secret` | no (report-only) |
| `aws_security_group_rule` | `aws_security_group` | no (report-only) |
| `aws_service_discovery_instance` | `aws_service_discovery_service` | no (report-only) |
| `aws_servicecatalog_portfolio_share` | `aws_servicecatalog_portfolio` | no (report-only) |
| `aws_servicecatalog_principal_portfolio_association` | `aws_servicecatalog_portfolio` | no (report-only) |
| `aws_servicecatalog_product_portfolio_association` | `aws_servicecatalog_product` | no (report-only) |
| `aws_servicecatalogappregistry_attribute_group_association` | `aws_servicecatalogappregistry_attribute_group` | no (report-only) |
| `aws_sesv2_email_identity_policy` | `aws_sesv2_email_identity` | no (report-only) |
| `aws_sesv2_tenant_resource_association` | `aws_sesv2_tenant` | no (report-only) |
| `aws_shield_protection_health_check_association` | `aws_shield_protection` | no (report-only) |
| `aws_sns_topic_policy` | `aws_sns_topic` | no (report-only) |
| `aws_sqs_queue_policy` | `aws_sqs_queue` | no (report-only) |
| `aws_ssm_maintenance_window_target` | `aws_ssm_maintenance_window` | no (report-only) |
| `aws_ssm_patch_group` | `aws_ssm_patch_baseline` | no (report-only) |
| `aws_ssoadmin_account_assignment` | `aws_ssoadmin_permission_set` | no (report-only) |
| `aws_ssoadmin_application_assignment` | `aws_ssoadmin_application` | no (report-only) |
| `aws_ssoadmin_customer_managed_policy_attachments_exclusive` | `aws_ssoadmin_permission_set` | no (report-only) |
| `aws_ssoadmin_managed_policy_attachment` | `aws_ssoadmin_permission_set` | no (report-only) |
| `aws_ssoadmin_managed_policy_attachments_exclusive` | `aws_ssoadmin_permission_set` | no (report-only) |
| `aws_ssoadmin_permission_set_inline_policy` | `aws_ssoadmin_permission_set` | no (report-only) |
| `aws_ssoadmin_permissions_boundary_attachment` | `aws_ssoadmin_permission_set` | no (report-only) |
| `aws_transfer_access` | `aws_transfer_server` | no (report-only) |
| `aws_transfer_web_app_customization` | `aws_transfer_web_app` | no (report-only) |
| `aws_verifiedaccess_instance_logging_configuration` | `aws_verifiedaccess_instance` | no (report-only) |
| `aws_verifiedaccess_instance_trust_provider_attachment` | `aws_verifiedaccess_instance` | no (report-only) |
| `aws_volume_attachment` | `aws_ebs_volume` | no (report-only) |
| `aws_vpc_endpoint_policy` | `aws_vpc_endpoint` | no (report-only) |
| `aws_vpc_endpoint_private_dns` | `aws_vpc_endpoint` | no (report-only) |
| `aws_vpc_endpoint_route_table_association` | `aws_vpc_endpoint` | no (report-only) |
| `aws_vpc_endpoint_security_group_association` | `aws_vpc_endpoint` | no (report-only) |
| `aws_vpc_endpoint_subnet_association` | `aws_vpc_endpoint` | no (report-only) |
| `aws_vpc_ipam_pool_cidr` | `aws_vpc_ipam_pool` | no (report-only) |
| `aws_vpc_route_server_propagation` | `aws_vpc_route_server` | no (report-only) |
| `aws_vpc_route_server_vpc_association` | `aws_vpc_route_server` | no (report-only) |
| `aws_vpc_security_group_vpc_association` | `aws_vpc` | no (report-only) |
| `aws_wafregional_web_acl_association` | `aws_wafregional_web_acl` | no (report-only) |
| `aws_wafv2_web_acl_association` | `aws_wafv2_web_acl` | no (report-only) |
| `aws_wafv2_web_acl_rule` | `aws_wafv2_web_acl` | no (report-only) |
| `aws_workspacesweb_browser_settings_association` | `aws_workspacesweb_browser_settings` | no (report-only) |
| `aws_workspacesweb_data_protection_settings_association` | `aws_workspacesweb_data_protection_settings` | no (report-only) |
| `aws_workspacesweb_ip_access_settings_association` | `aws_workspacesweb_ip_access_settings` | no (report-only) |
| `aws_workspacesweb_network_settings_association` | `aws_workspacesweb_network_settings` | no (report-only) |
| `aws_workspacesweb_session_logger_association` | `aws_workspacesweb_session_logger` | no (report-only) |
| `aws_workspacesweb_trust_store_association` | `aws_workspacesweb_trust_store` | no (report-only) |
| `aws_workspacesweb_user_access_logging_settings_association` | `aws_workspacesweb_user_access_logging_settings` | no (report-only) |
| `aws_workspacesweb_user_settings_association` | `aws_workspacesweb_user_settings` | no (report-only) |

**Total.** 173 types swept via a parent read.
<!-- survey-gen:end untaggable-parent-read -->

Being parent-readable only says the sweep can *see* the child. Whether it
can also *remove* it is a narrower, per-type question the parent read
alone does not settle, and the "Removed by this leg" column above is that
answer today rather than a promise about the rest of the row. Wired for
removal this pass: `aws_s3_bucket_policy`, this fork's first read-based
removal, because S3's `GetBucketPolicy` returns a clean "not found" when a bucket
carries none, so a parent read gives the sweep the same yes/no answer a
marker would have, and the bucket name is the whole of the policy's
identity end to end (`internal/live/discovery`'s gated e2e exercises this
against floci). A second type is wired this pass by a different route.
`aws_iam_role_policy` carries a second, free-standing argument the parent
alone does not supply, the inline policy's own name, which is what kept
it report-only before. A role-scoped `ListRolePolicies` returns that name
for every policy the role holds, so a parent-list-recovered leg
(`internal/live/discovery`'s `parentListChildSweep`, issue #692) reads
each child's whole identity from the list rather than guessing it, and
`GetRolePolicy` gives the same clean "not found" once a policy is deleted
while its role remains (verified against a real account and the gated
floci e2e). `aws_iam_role_policy_attachment` looks alike but stays
report-only for a different reason: it is admitted by the provider's own
identity schema rather than this fork's table, so the sweep's type
universe never lists it at all. `aws_route`, `aws_route53_record`,
`aws_route_table_association` and `aws_lb_target_group_attachment` are
one component short of what the parent alone determines; the
parent-list-recovered route could reach the ones whose scoped list
returns the missing component, once each is checked the way these two
were. The S3 siblings besides the policy,
and the SNS/SQS policy pair, are structurally named-singleton children
that would let a future pass wire them the same way `aws_s3_bucket_policy`
was wired here, once each one's own "found vs. not found" provider
behavior is checked the way the bucket policy's was. See
`internal/live/identity/parent.go`'s `parentReadRemovable` for the
per-type reasoning as it stands.

**The residue.** <!-- survey-gen:begin untaggable-residue -->
`aws_accessanalyzer_archive_rule`, `aws_acmpca_policy`,
`aws_app_cookie_stickiness_policy`, `aws_appautoscaling_policy`,
`aws_appflow_connector_profile`,
`aws_apprunner_default_auto_scaling_configuration_version`,
`aws_appstream_fleet_stack_association`, `aws_appstream_user`,
`aws_appstream_user_stack_association`, `aws_appsync_domain_name`,
`aws_appsync_domain_name_api_association`,
`aws_arczonalshift_autoshift_observer_notification_status`,
`aws_arczonalshift_zonal_autoshift_configuration`,
`aws_auditmanager_account_registration`, `aws_autoscaling_group`,
`aws_autoscaling_lifecycle_hook`, `aws_autoscaling_policy`,
`aws_autoscaling_schedule`, `aws_autoscaling_traffic_source_attachment`,
`aws_backup_restore_testing_selection`,
`aws_bedrock_model_invocation_logging_configuration`,
`aws_bedrockagentcore_resource_policy`,
`aws_bedrockagentcore_workload_identity`, `aws_cloudfront_cache_policy`,
`aws_cloudfront_origin_request_policy`,
`aws_cloudfront_realtime_log_config`,
`aws_cloudfront_response_headers_policy`, `aws_cloudfrontkeyvaluestore_key`,
`aws_cloudwatch_dashboard`, `aws_cloudwatch_event_api_destination`,
`aws_cloudwatch_event_archive`, `aws_cloudwatch_event_connection`,
`aws_cloudwatch_event_endpoint`, `aws_cloudwatch_event_permission`,
`aws_cloudwatch_log_account_policy`, `aws_cloudwatch_log_metric_filter`,
`aws_cloudwatch_log_resource_policy`, `aws_cloudwatch_log_stream`,
`aws_cloudwatch_log_subscription_filter`, `aws_cloudwatch_otel_enrichment`,
`aws_codebuild_webhook`,
`aws_codecommit_approval_rule_template_association`,
`aws_codedeploy_deployment_config`, `aws_cognito_user_pool_domain`,
`aws_config_conformance_pack`, `aws_config_organization_conformance_pack`,
`aws_config_remediation_configuration`,
`aws_connect_lambda_function_association`,
`aws_connect_user_hierarchy_structure`, `aws_controltower_control`,
`aws_datazone_asset_type`, `aws_db_instance_role_association`,
`aws_db_proxy_default_target_group`, `aws_devopsguru_event_sources_config`,
`aws_devopsguru_resource_collection`, `aws_devopsguru_service_integration`,
`aws_directory_service_conditional_forwarder`,
`aws_directory_service_trust`, `aws_dynamodb_global_secondary_index`,
`aws_dynamodb_global_table`, `aws_dynamodb_kinesis_streaming_destination`,
`aws_dynamodb_resource_policy`, `aws_ebs_fast_snapshot_restore`,
`aws_ebs_snapshot_block_public_access`, `aws_ec2_allowed_images_settings`,
`aws_ec2_transit_gateway_route`, `aws_ecr_pull_through_cache_rule`,
`aws_ecr_pull_time_update_exclusion`,
`aws_ecr_repository_creation_template`,
`aws_ecs_cluster_capacity_providers`, `aws_efs_replication_configuration`,
`aws_eks_access_policy_association`, `aws_emr_security_configuration`,
`aws_fsx_s3_access_point_attachment`, `aws_glue_classifier`,
`aws_glue_resource_policy`, `aws_glue_security_configuration`,
`aws_guardduty_organization_admin_account`, `aws_iam_account_alias`,
`aws_iam_account_password_policy`, `aws_iam_group`, `aws_iam_group_policy`,
`aws_iam_role_policies_exclusive`,
`aws_iam_role_policy_attachments_exclusive`,
`aws_inspector2_delegated_admin_account`,
`aws_inspector2_member_association`, `aws_iot_event_configurations`,
`aws_iot_thing`, `aws_iot_thing_group_membership`,
`aws_kinesis_account_settings`, `aws_kinesis_resource_policy`,
`aws_kms_alias`, `aws_lakeformation_data_cells_filter`,
`aws_lakeformation_lf_tag`, `aws_lakeformation_lf_tag_expression`,
`aws_lambda_layer_version_permission`, `aws_lambda_permission`,
`aws_lambda_provisioned_concurrency_config`, `aws_launch_configuration`,
`aws_licensemanager_association`, `aws_lightsail_bucket_resource_access`,
`aws_lightsail_domain_entry`, `aws_lightsail_lb_attachment`,
`aws_lightsail_lb_certificate_attachment`, `aws_lightsail_static_ip`,
`aws_macie2_classification_export_configuration`,
`aws_macie2_organization_admin_account`,
`aws_notifications_managed_notification_account_contact_association`,
`aws_notifications_managed_notification_additional_channel_association`,
`aws_notifications_notification_hub`,
`aws_observabilityadmin_telemetry_enrichment`,
`aws_observabilityadmin_telemetry_evaluation`,
`aws_observabilityadmin_telemetry_evaluation_for_organization`,
`aws_opensearch_authorize_vpc_endpoint_access`,
`aws_opensearch_package_association`,
`aws_opensearchserverless_access_policy`,
`aws_opensearchserverless_lifecycle_policy`,
`aws_opensearchserverless_security_policy`,
`aws_paymentcryptography_key_alias`,
`aws_pinpointsmsvoicev2_event_destination`,
`aws_pinpointsmsvoicev2_resource_policy`,
`aws_rds_cluster_role_association`, `aws_redshift_endpoint_access`,
`aws_redshift_endpoint_authorization`, `aws_redshift_logging`,
`aws_redshiftserverless_custom_domain_association`,
`aws_route53_cidr_collection`, `aws_route53_cidr_location`,
`aws_route53_hosted_zone_dnssec`, `aws_route53_key_signing_key`,
`aws_s3_account_public_access_block`,
`aws_s3control_multi_region_access_point`,
`aws_s3control_object_lambda_access_point`,
`aws_s3control_object_lambda_access_point_policy`,
`aws_sagemaker_servicecatalog_portfolio_status`, `aws_scheduler_schedule`,
`aws_securityhub_configuration_policy_association`,
`aws_securityhub_member`, `aws_securityhub_organization_admin_account`,
`aws_securityhub_standards_control`,
`aws_securityhub_standards_control_association`,
`aws_servicecatalog_budget_resource_association`,
`aws_servicecatalog_tag_option_resource_association`,
`aws_servicequotas_auto_management`, `aws_servicequotas_service_quota`,
`aws_ses_identity_policy`, `aws_ses_receipt_filter`, `aws_ses_receipt_rule`,
`aws_ses_receipt_rule_set`, `aws_ses_template`,
`aws_sesv2_account_vdm_attributes`, `aws_signer_signing_profile_permission`,
`aws_spot_datafeed_subscription`, `aws_ssm_resource_data_sync`,
`aws_ssm_service_setting`,
`aws_ssoadmin_instance_access_control_attributes`, `aws_ssoadmin_region`,
`aws_synthetics_group_association`, `aws_vpc_block_public_access_options`,
`aws_vpc_dhcp_options_association`,
`aws_vpc_security_group_rules_exclusive`, `aws_vpclattice_auth_policy`,
`aws_vpclattice_resource_policy`, `aws_wafv2_web_acl_logging_configuration`,
`aws_workmail_domain`, `aws_xray_encryption_config`,
`aws_xray_resource_policy`, `aws_xray_trace_segment_destination`,
`kubernetes_cluster_role_binding`, `kubernetes_config_map`,
`kubernetes_namespace` and `kubernetes_storage_class`<!-- survey-gen:end untaggable-residue --> are neither taggable nor
parent-readable: the three ECR registry types are account-level singletons
with no admitted parent resource to read at all, and the dashboard, the
KMS alias and the Lambda layer version are each client-named on their own
terms, with no dependency on any other admitted type's identity. The WAF
Classic and WAF Classic Regional match-set entries are a third shape: they
carry no `tags` argument in the pinned v6.59.0 provider (only the rules and
web ACLs of those two services do), and their identity is a bare
server-minted id with no parent argument in it, so neither path reaches
them. For these AWS entries,
issue #60 changes nothing: destroy the resource before removing its block,
or delete it out of band. Every plan still names this narrower list under
"Not swept for removal". The parent-readable set above is reported there
too when it is report-only, and left out of it entirely on the one row this
pass also removes.

The four Kubernetes types are not really residue: as the untaggable-admitted
entry above says, they carry `hashicorp/kubernetes`'s own marker
(`metadata.labels`) and the ordinary Kubernetes estate sweep already finds
them by it. They land in this roster only because "neither taggable nor
parent-readable" is the AWS-shaped test this partition runs; issue #60's
destroy-or-delete-out-of-band prescription is not needed for them.

**An import-derived prior state cannot hold config-only attributes, unless
an estate declares a `record_store`.** A provider attribute that the cloud
does not store and the configuration does not set has no value in a
projection, since no read can return it. When the resource changes for any
other reason, the provider's default arrives in the diff as a
null-to-default line beside the real change. `aws_security_group`'s
`revoke_rules_on_delete` is the case in the v0 subset. This is not specific
to marker runs. A stock `choudoufu import` of the same resource followed by
the same drift prints the identical line. It is cosmetic (the attribute is
only consulted on delete).

The same gap stops being cosmetic when the configuration *does* set such an
argument. Then the projection holds the null the read returned, the
configuration holds the written value, and every plan proposes the same
in-place update forever, a standing non-empty plan rather than a stray line
beside a real change - with no `record_store` declared. Where one is
declared, this is exactly the class "Attribute-level residue" above
(issue #275) exists for: nothing has classified the argument until an
estate's first choudoufu-driven apply, so the FIRST plan after adoption, or
after the argument's value first changes, still shows it, but the very next
plan is empty once that one apply has run. Verified directly against floci
for `revoke_rules_on_delete` on `aws_default_security_group` (issue #328):
the apply records `tofu-residue/<estate>/aws_default_security_group/...`
holding `revoke_rules_on_delete: true`, and the following cold replan
reports "No changes." `aws_kms_key`'s `deletion_window_in_days` and
`aws_route53_zone`'s `force_destroy` are the two other v0-subset arguments
in the same class: KMS and Route 53 never return either one, and both are
consulted only on destroy. The estate fixture leaves both at their defaults
and declares no `record_store` (`live/e2e/estate/keys.tf`, `dns.tf`), so for
it the standing-diff behavior above still applies in full - not because the
class is unrecoverable, but because that fixture has nowhere to record it.
If you need a non-default value for one of these with no `record_store`
declared, a marker run will re-propose it on every plan, that is the cost,
and it is visible rather than silent.

**A composed run applies several estates in one plan and one apply, and is
not all-or-nothing.** A root with no `live` block of its own that calls local
directories carrying one is a composed root: `module "net" { source = "../net" }`
beside `module "app" { source = "../app" }`. Each called directory keeps the
`live` block or sidecar it has when it runs alone, and that block names the
estate; the module call takes no `estate` argument. The run is one walk, so a
`data "terraform_estate_outputs"` block that names an estate in the run is
answered from that module's outputs in the walk, and a value only known after
apply (a new VPC's id) reaches the other estate in the same apply. Everything
that decides ownership stays per estate: each module gets its own estate
name, discovery, record store and markers, worked out as if the module were a
root, so a resource's `tofu-address` marker and its record key are the
address it has in its own directory (`aws_vpc.main`, not
`module.net.aws_vpc.main`), and a later run of one estate alone sees the same
ownership. An estate's local record store is the `.tofu-records` directory
beside its own files, not the root's.

What a composed root may hold and what it may not:

- It holds module calls, outputs and variables. A managed resource in the
  root is refused ("A composed root holds module calls only"), because the
  root has no estate to own it. Every module call must be a local directory
  with a live block ("A module call in a composed root has no live block").
- A module call takes no arguments, no `count`, `for_each` or `enabled`, and
  no `providers` map. An estate's inputs are its own variables' defaults, so
  its ownership is worked out from its own files; the language already
  refuses the repeat and the handed-in provider.
- Roles stay per estate. Each module's provider calls go through the provider
  blocks in that module's directory, so the role on the net estate's
  `assume_role` is the one that creates net's resources and no call is made
  under a role covering both. This depends on the role being in the provider
  block; an identity taken from the environment is one identity for every
  estate.
- The estates are applied together but not as one unit. A failed apply leaves
  every resource that was applied applied and recorded under its own estate
  (each record is written as its resource is applied), and a re-run plans
  only what is left. Nothing is rolled back.
- `-target`, `-exclude` and cone plans are refused. Plan one estate by running
  its directory alone.
- An estate in the run that reads another estate in the run is read from
  module outputs, so the read is not "as of the producer's last apply" and
  does not need the record store grant. Sensitive outputs are still refused.
  A read of an estate outside the run goes through the first estate's record
  store, because the run has one reader; keep such reads to estates sharing
  that store. An estate reading its own name is refused.
- The Kubernetes post-plan checks (the server-side dry run and the
  field-granular boundary check) are not run for a composed run, and the
  `undeclared_tagged = "untag"` verb's plan report is not shown. Reports
  (omissions, unowned, foreign) are printed once per estate without the
  estate's name on them.
- Each module's providers are started separately for that module's reads,
  so a composed run starts the providers of every estate once more than the
  same estates run one at a time.
  (`internal/command/live_compose.go`, `internal/tofu/inrun_estates.go`,
  asserted by `internal/command/live_compose_test.go` and
  `internal/tofu/inrun_estates_test.go`.)

**A joint run (Terragrunt `run --all`, Atmos `--all` / `--affected`) is one
plan, and one apply only from saved plans.** The units are joined into a
composed root written by choudoufu (OUTPUTS.md, "Joint runs"), so the limits
of a composed run apply to it (not all-or-nothing on apply, no `-target`).
The tools start a unit's apply only after the units it depends on have exited,
and Atmos refuses a plan file in a bulk apply, so an apply without the
`plan -out` files is one apply per unit, in order. An input read from another
unit's outputs is taken from the joint plan when choudoufu can trace it in the
tool's configuration (a `dependency.<name>.outputs.<output>` expression,
`!terraform.state` or `!terraform.output` with a plain path); a read it cannot
trace keeps the tool's last-applied value, and a joint plan that changes what
such a read reads fails. Units are found from the parent
process's name and arguments, so a wrapper script around the tool is not
recognised unless `CHOUDOUFU_JOINT_RUN` names a run id. The `plan -out` files
carry the joint plan, so a pull request's plan applies at merge in another
job; under Atmos's `deploy`, a component whose reviewed plan held a value known
after apply cannot pass `planfiles.verify: fail`, because Atmos counts that
value becoming known as drift, so `verify: warn` with `required: true` is the
setting, and choudoufu's own comparison with the reviewed plan refuses.

## Exclusion cohorts

The residue roster (issue #49): the entries above are what *is* implemented
and enforced. This section names what is not, as a set instead of an
implication, every cohort a resource type can be excluded by, with a
count and a one-sentence reason each, so that "not covered" answers a
per-type question without reading code. `live/residue.go` is the source:
every count below is either computed straight from `live/mapping.json`
(issue #43) and `live/registry.json` (issue #42), or, where a table cannot
carry the judgment, curated data with its evidence in that file's own
comments, the same way `internal/live/lint/admission.go`'s `opsExcluded`
carries the credential and waiter judgments above. A type in none of these
cohorts and also outside the v0 admission table is simply not wired yet,
the scoping boundary the unadmitted-type entry above already describes,
not an exclusion.

When a refused type falls in one of these cohorts, `internal/live/lint`'s
admission refusal names it: one more sentence, in the schema clause's own
voice, appended to the base "not in the table" message. A type in no
cohort gets nothing appended. `internal/live/lint/residue_test.go` pins one
such refusal per cohort below that a TF configuration can actually name,
`CFN-only constructs` cannot be, since no Terraform type maps to a
CloudFormation-only construct, so that cohort is doc-only.

#### Deprecated or EOL services

Eight AWS services this fork holds out of scope by policy: retired,
end-of-life, or being wound down. The service list and its judgment are
curated (`live/residue.go`'s `DeprecatedServices`). Each service's
registry-side footprint is computed against `live/registry.json`.

<!-- survey-gen:begin residue-deprecated -->
| Service | TF prefix | CFN registry types | Reason |
|---|---|---|---|
| Pinpoint | `aws_pinpoint_` | 19 | a service AWS is retiring (end-of-support October 30, 2026) |
| Greengrass V1 | `aws_greengrass_` | 16 | a service AWS has superseded with Greengrass V2, shipping no new features for V1 |
| WAF Classic | `aws_waf_` | 7 | a service AWS has superseded with the unified WAFv2 API |
| WAF Classic Regional | `aws_wafregional_` | 11 | a service AWS has superseded with the unified WAFv2 API, same as WAF Classic |
| App Mesh | `aws_appmesh_` | 7 | a service AWS has closed to new customers and is winding down |
| AppStream 2.0 | `aws_appstream_` | 13 | a service this fork holds out of scope by policy |
| DAX | `aws_dax_` | 3 | a service (DynamoDB Accelerator) this fork holds out of scope by policy |
| MediaStore | `aws_media_store_` | 1 | a service AWS discontinued effective November 13, 2025 (already past), which the pinned provider's own docs also flag as deprecated |

**Total.** 77 CloudFormation Registry types across 8 services.

0 Terraform types carry `live/mapping.json`'s own `via: "deprecated-service"` (issue #53): a TF prefix under one of the services above whose entire CFN Registry footprint ships no working handler at all, so a family sweep can never recover a real mapping for it either.
<!-- survey-gen:end residue-deprecated -->

#### CloudFormation-only constructs

CloudFormation Registry types that are CloudFormation's own template and
stack mechanics, not AWS infrastructure, the CFN-side mirror of this
fork's logical-resource family above (`null_resource`, `local_file`,
`random_password`, `time_sleep`): a construct whose whole value is
something a template-processing engine tracks, with no live twin any
provider could read back. The list is curated
(`live/residue.go`'s `CFNOnlyConstructs`). The "no TF counterpart" claim
that goes with it is computed, checked against `live/mapping.json` at
package load and again by `tools/survey-gen`'s drift test.

<!-- survey-gen:begin residue-cfn-only -->
| CFN type | Reason |
|---|---|
| `AWS::CloudFormation::WaitCondition` | a template-internal signal that a stack step finished, not an AWS resource |
| `AWS::CloudFormation::WaitConditionHandle` | the pre-signed URL a WaitCondition polls, existing only to be written to |
| `AWS::CloudFormation::Macro` | registers a template preprocessor for CloudFormation's own macro transform, not infrastructure |
| `AWS::CloudFormation::CustomResource` | a template escape hatch to an arbitrary Lambda-backed handler, with no AWS resource of its own |

**Total.** 4 constructs, none counted against coverage: no Terraform configuration can name a CloudFormation-only type, so none can ever be refused either.
<!-- survey-gen:end residue-cfn-only -->

#### The terminal taxonomy (issue #53)

`live/mapping.json`'s `via: "none"` used to be a single catch-all: 754 of
the roster's 1,691 Terraform types, "no CFN counterpart," no further word on
why. Issue #53 replaces the shrug with a taxonomy: every `none` row is now
either evidenced into one of three terminal classes below, or left
`none` is an explicitly counted **unclassified** remainder, never a silent
default. `tools/mapping-gen` assigns `tf-only` and `deprecated-service`
mechanically, each requiring corroboration beyond a name match before it
classifies anything (a name pattern plus the provider's own schema showing
no importable identity, for `tf-only`, and a TF prefix's entire
CloudFormation Registry footprint shipping no working handler, for
`deprecated-service`).
`cfn-unmodeled` is curated only, in `tools/mapping-gen/overlay.json`'s
`cfn_unmodeled` table, since proving a real resource has no CFN model at all
is a per-family judgment call this pass does not make on its own. The three
sections below and "Unclassified Terraform types" further down are what the
754 split into after this pass. A drift test (`TestNoBareNoneOnceEnforced`
in `tools/mapping-gen/mapping_gen_test.go`) forbids the unclassified count
from ever regrowing past where a later family sweep leaves it, and, once
the last sweep lands, forbids `none` outright.

#### TF-only constructs

Terraform provider constructs with no cloud resource of their own: waiters,
`aws_ami_copy`-style one-shot operations, `default_*` adopters that bring an
already-existing AWS default resource under management rather than
creating one. `via: "tf-only"` in `live/mapping.json`.

<!-- survey-gen:begin residue-tf-only -->
| Count | Note |
|---|---|
| 17 | an acceptance-side waiter: flips a pending cross-account request (an invitation, a peering or attachment offer) to accepted, with no cloud resource of its own (no identity schema in the provider's own schema, so no importable identity either) |
| 6 | an aws_ami_copy-style copy operation: starts a copy and tracks its result, with no CFN resource of its own (no identity schema in the provider's own schema, so no importable identity either) |
| 5 | a default_* adopter: brings an AWS-created default resource under management rather than creating one, with no CFN resource of its own (no identity schema in the provider's own schema, so no importable identity either) |
| 2 | a registration action: enrolls an account or resource into a feature, with no CFN resource of its own (no identity schema in the provider's own schema, so no importable identity either) |
| 1 | a confirmation waiter: flips a pending request to confirmed, with no CFN resource of its own (no identity schema in the provider's own schema, so no importable identity either) |
| 1 | a declarative exclusive-set manager: owns a hosted zone's entire recordset list on apply (any record not listed is removed), rather than the per-record aws_route53_record resource. The provider's own docs state destroying it halts management but does not delete the configured records - it never owned an AWS-side object of its own. |
| 1 | a declarative exclusive-set manager: replaces a RAM resource share's entire principal and resource-association lists on apply, rather than adding one item the way aws_ram_principal_association/aws_ram_resource_association do; the provider's own docs call it out as incompatible with mixing those per-item resources on the same share. No CFN resource of its own - it only ever sets AWS::RAM::ResourceShare's existing Principals/ResourceArns properties wholesale. |
| 1 | a default_* adopter: brings the AWS-created default VPC under management rather than creating one; CloudFormation's AWS::EC2::VPC always creates a new VPC and has no adopt-the-existing-default semantics, so there is no CFN resource of its own to alias to |
| 1 | a generic Cloud Control API passthrough: manages an arbitrary CFN-registry resource type by name via the CCAPI CRUDL operations, with no fixed cloud resource of its own |
| 1 | a generic tag escape-hatch: sets one tag key/value on an existing Transfer Family resource's ARN (for resources tagged outside Terraform, or tag keys requiring the aws: prefix), with no CFN resource of its own |
| 1 | a one-shot KMS Encrypt API call whose ciphertext result is stored in Terraform state; not a cloud resource |
| 1 | a preview/dry-run action: shows the next CIDR an IPAM pool would allocate without allocating it, with no CFN resource of its own |
| 1 | a region-level default-certificate override: overrides the system-default SSL/TLS CA certificate new RDS instances/clusters in the region will use going forward. Keyed by region, not an individual DB resource; deleting it reverts to the region's system default. No AWS::RDS::Certificate (or equivalent) type exists in the registry (RDS's modeled types are CustomDBEngineVersion, DBCluster, DBClusterParameterGroup, DBInstance, DBParameterGroup, DBProxy*, DBSecurityGroup*, DBShardGroup, DBSubnetGroup, EventSubscription, GlobalCluster, Integration, OptionGroup). |
| 1 | a registration: enables AWS Audit Manager for the account/region (RegisterAccount), a single account-scoped toggle with no cloud resource of its own |
| 1 | a registration: registers an existing member account as CloudTrail's AWS Organizations delegated administrator, with no cloud resource of its own |
| 1 | a running/stopped state toggle on an existing RDS instance (start/stop only); the provider's own docs state destroying this resource is a no-op and does not modify the instance's AWS-side state. No cloud resource of its own - it acts on an instance mapped elsewhere. |
| 1 | a settings singleton: reads/writes account-wide AWS Backup settings (e.g. cross-account/cross-region opt-in) via API, with no cloud resource of its own |
| 1 | a settings singleton: reads/writes region-wide AWS Backup service-opt-in settings via API, with no cloud resource of its own |
| 1 | a settings singleton: reads/writes the account-wide Chime SDK Voice logging configuration via API, with no cloud resource of its own |
| 1 | a settings singleton: reads/writes the account/region-wide Bedrock model-invocation logging configuration via API, with no cloud resource of its own |
| 1 | a settings singleton: sets the customer-managed KMS key used to encrypt an existing AgentCore token vault, with no cloud resource of its own |
| 1 | a state-setter: starts/stops an existing aws_instance, no CFN resource of its own |
| 1 | a status toggle for an existing aws_config_configuration_recorder: starts or stops recording via the Config API's Stop/StartConfigurationRecorder actions directly; AWS::Config::ConfigurationRecorder starts recording automatically once created (its own CFN doc: 'AWS CloudFormation starts the recorder as soon as the delivery channel is available... To stop the recorder without deleting it, call the StopConfigurationRecorder action... directly') and exposes no property for this control |
| 1 | a tagging-only wrapper for an AWS Organizations resource (account, OU, or root) created outside Terraform's own management - e.g. an account implicitly created by AWS Control Tower - with no cloud resource of its own (registry.terraform.io: "Manages an individual Organizations resource tag ... in cases where Organizations resources are created outside Terraform") |
| 1 | a verification waiter: polls until a domain identity's DNS verification record is detected, the same shape as the base overlay's aws_acm_certificate_validation - the provider's own docs say it 'doesn't represent an actual AWS entity' |
| 1 | a verification waiter: starts and tracks AWS::EC2::VPCEndpointService's private-DNS verification (StartVpcEndpointServicePrivateDnsVerification), with no CFN resource or property of its own - VPCEndpointService's property list carries no verification-status field |
| 1 | adds/removes an IoT thing from a thing group (AddThingToThingGroup); a dynamic relationship with no CFN AWS::IoT type of its own - ThingGroup and Thing are each modeled, but membership is neither a resource nor a property in either's CFN schema |
| 1 | adopts an existing Cognito User Pool Client (e.g. one AWS auto-creates for Managed Login branding or an OpenSearch domain's Cognito authentication) rather than creating one - the provider's own docs say it 'does not create or delete this resource, but instead assumes management of it', the same default_*-adopter shape as aws_default_vpc; no CFN resource of its own |
| 1 | an account-level ECR setting (PutAccountSetting, e.g. default basic scan type); a preference on the account, not a distinct resource, and no CFN AWS::ECR account-settings type exists |
| 1 | an account-level ECS default setting (PutAccountSettingDefault); a preference on the account, not a distinct resource |
| 1 | an account-level feature toggle enabling AWS Organizations-wide Service Catalog portfolio sharing; the entire resource is one required boolean (enabled), and the provider's own docs carry no Import section at all. No cloud resource of its own. |
| 1 | an account-level feature-enablement action (EnableSharingWithAwsOrganization): toggles RAM's AWS Organizations sharing integration for the whole account. No arguments beyond the toggle, keyed by account ID, no cloud resource of its own. |
| 1 | an account-wide IoT fleet-indexing configuration singleton (UpdateIndexingConfiguration); no CFN model |
| 1 | an account-wide IoT logging configuration singleton (SetV2LoggingOptions); no CFN model |
| 1 | an account/region-level feature toggle (Enabled/Disabled) controlling whether SageMaker AI Projects may use Service Catalog; its only arguments are region and status, and its import identity is the region itself, not a resource ID. No cloud resource of its own. |
| 1 | an account/region-wide EMR security setting (PutBlockPublicAccessConfiguration), not a per-cluster resource; no distinct identity, no CFN model |
| 1 | an account/region-wide IoT event-type configuration singleton (UpdateEventConfigurations); no CFN model |
| 1 | an activation action: flips a pending registration to active, with no CFN resource of its own (no identity schema in the provider's own schema, so no importable identity either) |
| 1 | an activation setting: designates which existing AWS::SES::ReceiptRuleSet is the account's active rule set (SetActiveReceiptRuleSet), with no CFN property of its own - AWS::SES::ReceiptRuleSet has no Active property and ships no update handler |
| 1 | an activation toggle: enables/disables Cost Explorer tracking for an existing cost allocation tag key, with no cloud resource of its own |
| 1 | an agreement action: accepts a Bedrock foundation model's EULA/offer for the account, with no cloud resource of its own |
| 1 | an agreement action: submits a Bedrock model-access use-case request for the account, with no cloud resource of its own |
| 1 | an association-manager: creates a delegation request for a control set within an existing Audit Manager assessment, with no cloud resource of its own |
| 1 | an association-manager: enables one of AWS's built-in managed Contributor Insights rule templates on an existing resource (import ID is resource_arn,template_name, not a CloudWatch::InsightRule ARN), with no cloud resource of its own |
| 1 | an association-manager: marks an existing App Runner AutoScalingConfiguration version as the account/region default, with no cloud resource of its own |
| 1 | an association-manager: shares an existing custom Audit Manager framework with another account, with no cloud resource of its own |
| 1 | an aws_ami_copy-style copy operation: starts a cross-region/cross-account EBS volume copy and tracks the resulting volume's id; the destination is an ordinary AWS::EC2::Volume but CFN's Volume resource has no cross-region copy-source semantics, so the copy operation itself models nothing CFN provides |
| 1 | an aws_ami_copy-style one-shot operation: starts a code-signing job against an S3 object and records its completed, immutable result, with no CFN resource of its own (registry has no AWS::Signer::SigningJob type; only SigningProfile and ProfilePermission) |
| 1 | an exclusive-set manager: overwrites a CloudFront KeyValueStore's entire key set to exactly what's configured (removing anything else), with no cloud resource of its own beyond the store |
| 1 | an invocation action: starts a QuickSight dataset ingestion (SPICE refresh) job and tracks its result, with no CFN resource of its own (registry search: AWS::QuickSight has no Ingestion type) |
| 1 | an invocation action: triggers a call and records its result, with no CFN resource of its own (no identity schema in the provider's own schema, so no importable identity either) |
| 1 | an invocation: triggers an App Runner StartDeployment call and tracks its result, with no cloud resource of its own |
| 1 | an operation: reimports/overwrites a REST API's OpenAPI definition via PutRestApi, with no cloud resource of its own (the API itself is aws_api_gateway_rest_api) |
| 1 | an out-of-band tag manager: sets a single tag on an existing DynamoDB resource without owning it, no CFN resource of its own |
| 1 | an out-of-band tag manager: sets a single tag on an existing EC2 resource without owning it, no CFN resource of its own |
| 1 | associates/disassociates a Grafana Enterprise license via a dedicated AssociateLicense/DisassociateLicense API; not any property of AWS::Grafana::Workspace's CFN schema |
| 1 | attaches a single arbitrary tag to an existing ECS resource by ARN (TagResource); no cloud resource of its own |
| 1 | attaches one managed policy across an arbitrary combination of users/roles/groups in a single resource; spans multiple possible CFN parent types at once, so it has no single CFN parent and no distinct identity of its own |
| 1 | authoritatively reconciles the complete set of inline policies on an existing IAM group; a declarative enforcer over another resource's state, not a resource with its own identity |
| 1 | authoritatively reconciles the complete set of inline policies on an existing IAM role; a declarative enforcer over another resource's state, not a resource with its own identity |
| 1 | authoritatively reconciles the complete set of inline policies on an existing IAM user; a declarative enforcer over another resource's state, not a resource with its own identity |
| 1 | authoritatively reconciles the complete set of managed-policy attachments on an existing IAM group; a declarative enforcer over another resource's state, not a resource with its own identity |
| 1 | authoritatively reconciles the complete set of managed-policy attachments on an existing IAM role; a declarative enforcer over another resource's state, not a resource with its own identity |
| 1 | authoritatively reconciles the complete set of managed-policy attachments on an existing IAM user; a declarative enforcer over another resource's state, not a resource with its own identity |
| 1 | creates a Grafana-internal service account inside the workspace; an application-level construct, not a CFN-modeled AWS resource of its own |
| 1 | designates the GuardDuty delegated administrator account org-wide (EnableOrganizationAdminAccount); a singleton, no CFN model |
| 1 | designates the Inspector delegated administrator account org-wide (EnableDelegatedAdminAccount); a singleton, no CFN model |
| 1 | designates the account-wide Firewall Manager administrator account (PutAdminAccount); an account-level singleton, no distinct resource identity, no CFN model |
| 1 | enables IAM Organizations-wide features (centralized root credential management, etc.) via EnableAWSOrganizationsRootCredentialsManagement-style calls; a singleton, no CFN model |
| 1 | enables Inspector scanning for specific resource types across accounts (BatchEnableMember-style call); not a distinct addressable resource |
| 1 | issues a short-lived Grafana workspace API key/credential (CreateWorkspaceApiKey); not a persistent CFN-managed resource |
| 1 | issues a token for a workspace service account; an ephemeral credential revealed once, no persistent CFN resource |
| 1 | locks an existing Glacier vault's policy (InitiateVaultLock/CompleteVaultLock); the vault itself has no CFN model to fold under, and locking is a one-time state transition, not a separate resource |
| 1 | manages the complete, authoritative set of LF-tags on a Data Catalog resource in one call (the successor to the singular resource_lf_tag); not a 1:1 mapping to a single AWS::LakeFormation::TagAssociation resource |
| 1 | maps SSO users/groups to Grafana Admin/Editor roles via UpdatePermissions; not a Workspace property (distinct from the SAML-only RoleValues nested under SamlConfiguration) |
| 1 | org-wide GuardDuty auto-enable configuration (UpdateOrganizationConfiguration); a singleton, no CFN model |
| 1 | org-wide GuardDuty auto-enable configuration, per protection-plan feature; a singleton, no CFN model |
| 1 | org-wide Inspector auto-enable configuration (UpdateOrganizationConfiguration); a singleton, no CFN model |
| 1 | reconfigures the SAML sub-block of an existing domain's fine-grained access control via UpdateElasticsearchDomainConfig; AWS::Elasticsearch::Domain's AdvancedSecurityOptionsInput schema (AnonymousAuthEnabled/Enabled/InternalUserDatabaseEnabled/MasterUserOptions) exposes no SAMLOptions, and this is not a resource of its own |
| 1 | sets a function's runtime-version update mode (PutRuntimeManagementConfig - Auto/FunctionUpdate/Manual); not a property AWS::Lambda::Function's CFN schema exposes, no resource of its own |
| 1 | sets the account's IAM alias (CreateAccountAlias); an account-level singleton, no CFN model |
| 1 | sets the account's global STS endpoint token-version preference (SetSecurityTokenServicePreferences); a singleton, no CFN model |
| 1 | sets the reverse-DNS (PTR) domain name on an existing Elastic IP via ModifyAddressAttribute; AWS::EC2::EIP's CFN schema (Address/Domain/InstanceId/IpamPoolId/NetworkBorderGroup/PublicIpv4Pool/Tags/TransferAddress) has no such property, and no resource of its own |
| 1 | the Glue Data Catalog's single account-wide resource policy (PutResourcePolicy); a singleton with no distinct identity, no CFN model |
| 1 | the account-wide IAM password policy (UpdateAccountPasswordPolicy); a singleton, no CFN model |
| 1 | the account-wide Kinesis Data Streams shard-limit settings (UpdateStreamLimits); a singleton, no CFN model |
| 1 | the account-wide Lake Formation / IAM Identity Center integration configuration (CreateLakeFormationIdentityCenterConfiguration); a singleton, no CFN model |
| 1 | toggles GuardDuty protection-plan features on a member account's detector from the admin account (UpdateMemberDetectors); not a property of the admin's own Detector resource, and AWS::GuardDuty::Member has no Features property |
| 1 | toggles a Lambda function's recursive-invocation loop detection (PutFunctionRecursionConfig); not a property AWS::Lambda::Function's CFN schema exposes, no resource of its own |
| 1 | waiter: records only that DNS validation finished; waiting belongs to the lifecycle layer, not a CFN resource of its own |

**Total.** 116 Terraform AWS resource types that are provider-side constructs, not infrastructure - no CloudFormation counterpart is expected for any of them. Each row's own note is in `live/mapping.json`.
<!-- survey-gen:end residue-tf-only -->

#### CFN-unmodeled resources

Real, live AWS resources the CloudFormation Registry simply does not model
(the canonical example is `aws_s3_object`, though it is not yet classified
here, because proving the negative is a family sweep's job, not this pass's).
`via: "cfn-unmodeled"` in `live/mapping.json`, curated only, so this table is
empty until a sweep adds its first entry.

<!-- survey-gen:begin residue-cfn-unmodeled -->
| Count | Note |
|---|---|
| 8 | same registry gap as aws_storagegateway_cache - AWS::StorageGateway's only registered CFN type is TapePool |
| 6 | real Device Farm resource; live/registry.json has zero AWS::DeviceFarm::* types |
| 5 | no AWS::WAF:: registry type names this specific resource (absent from the CFN Registry roster entirely, not merely unmatched by name) - WAF Classic is on live/residue.go's DeprecatedServices list (a service AWS has superseded with the unified WAFv2 API), but that family-level judgment is not why this type has no row; other AWS::WAF:: siblings that do have a registry type map normally |
| 4 | AWS::WorkMail has zero CFN Registry resource types at all - same evidence as aws_workmail_default_domain |
| 4 | real DataExchange resource; live/registry.json has zero AWS::DataExchange::* types |
| 4 | searched the registry for an AWS::AppFabric service: no AWS::AppFabric::* type exists anywhere in live/registry.json |
| 3 | no AWS::ServiceQuotas::* type exists in the registry at all - same registry-search evidence as aws_servicequotas_auto_management |
| 3 | real CodeCatalyst resource; live/registry.json has zero AWS::CodeCatalyst::* types (service unmodeled by CFN entirely) |
| 3 | searched the registry for a Chime SDK Voice CFN service: none exists at all |
| 2 | no AWS::WAFRegional:: registry type names this specific resource (absent from the CFN Registry roster entirely, not merely unmatched by name) - WAF Classic Regional is on live/residue.go's DeprecatedServices list (a service AWS has superseded with the unified WAFv2 API, same as WAF Classic), but that family-level judgment is not why this type has no row; other AWS::WAFRegional:: siblings that do have a registry type map normally |
| 2 | real account-level Cost Optimization Hub setting; live/registry.json has zero AWS::CostOptimizationHub::* types |
| 2 | searched the registry for an AWS::CloudHSM service: none exists anywhere in live/registry.json |
| 1 | AWS::EC2::Snapshot itself has no CFN Registry resource type at all (registry search for 'snapshot' under EC2 finds only SnapshotBlockPublicAccess), so the CreateVolumePermission attribute TF exposes as a separate resource cannot be modeled either |
| 1 | AWS::Lightsail::Disk exposes AttachedTo/AttachmentState/IsAttached only as Fn::GetAtt read-only attributes, not as settable Properties - the attach action itself is not something a CFN template can declare |
| 1 | AWS::NetworkFirewall::* carries no ContainerAssociation type (confirmed by search of every AWS::NetworkFirewall::* type in live/registry.json: Firewall, FirewallPolicy, LoggingConfiguration, RuleGroup, TLSInspectionConfiguration, VpcEndpointAssociation - none models linking an ECS/EKS cluster's containers to a Network Firewall for dynamic IP-set resolution, which is what this TF resource's own docs describe) |
| 1 | AWS::SWF has zero CFN Registry resource types at all (registry search for 'SWF' returns no matches) |
| 1 | AWS::StorageGateway's current CFN Registry footprint (live/registry.json) is a single type, AWS::StorageGateway::TapePool; no Cache/Gateway/Volume/FileShare type is registered even though these are real, actively used Storage Gateway resources |
| 1 | AWS::WorkMail has zero CFN Registry resource types at all (registry search for 'WorkMail' returns no matches) |
| 1 | Lex V1 has no registry model; AWS::Lex::Bot is V2-only per its own docs, corresponding to aws_lexv2models_bot |
| 1 | Lex V1 has no registry model; AWS::Lex::BotAlias is V2-only per its own docs (same note as AWS::Lex::Bot), and the provider has no V2 bot-alias resource to claim it instead |
| 1 | Lex V1 intent. AWS::Lex::Bot's own CFN doc states plainly: "Amazon Lex V2 is the only supported version in CloudFormation" - the registry's four Lex types (Bot, BotAlias, BotVersion, ResourcePolicy) are all V2-shaped (BotLocales/Intents/Slots are properties of AWS::Lex::Bot, not importable types); V1's standalone intent has no CFN counterpart at any version |
| 1 | Lex V1 slot type - same V2-only CFN gap as aws_lex_intent above |
| 1 | Macie member-account association. registry search: AWS::Macie has no Member type |
| 1 | a FinSpace Managed kdb+ (Kx) cluster; CFN's FinSpace coverage is only AWS::FinSpace::Environment (the legacy FinSpace platform), with no Kx sub-resources modeled at all |
| 1 | a FinSpace Managed kdb+ (Kx) database; not modeled by CFN's sole AWS::FinSpace::Environment type |
| 1 | a FinSpace Managed kdb+ (Kx) dataview; not modeled by CFN's sole AWS::FinSpace::Environment type |
| 1 | a FinSpace Managed kdb+ (Kx) environment - a distinct resource from the modeled AWS::FinSpace::Environment (the legacy FinSpace platform), created via the separate CreateKxEnvironment API; not itself a CFN type |
| 1 | a FinSpace Managed kdb+ (Kx) scaling group; not modeled by CFN's sole AWS::FinSpace::Environment type |
| 1 | a FinSpace Managed kdb+ (Kx) user; not modeled by CFN's sole AWS::FinSpace::Environment type |
| 1 | a FinSpace Managed kdb+ (Kx) volume; not modeled by CFN's sole AWS::FinSpace::Environment type |
| 1 | a Glacier vault with its own VaultARN; the CFN registry has zero AWS::Glacier types |
| 1 | a Global Accelerator custom-routing accelerator; CFN's GlobalAccelerator types (Accelerator/CrossAccountAttachment/EndpointGroup/Listener) are all standard-routing only, with no CustomRouting* types |
| 1 | a Global Accelerator custom-routing endpoint group; not modeled by any CFN GlobalAccelerator type |
| 1 | a Global Accelerator custom-routing listener; not modeled by any CFN GlobalAccelerator type |
| 1 | a Glue partition index (CreatePartitionIndex), with its own IndexName; AWS::Glue::Partition's schema (CatalogId/DatabaseName/PartitionInput/TableName) has no index-list property, and no separate PartitionIndex CFN type exists |
| 1 | a KMS custom key store (CloudHSM- or XKS-backed) with its own CustomKeyStoreId; not modeled by any CFN KMS type |
| 1 | a KMS grant with its own GrantId; not modeled by any CFN KMS type |
| 1 | a Kendra Experience (search UI) with its own Id/Arn; CFN's Kendra types are DataSource/Faq/Index only |
| 1 | a Kendra query-suggestions block list, a real resource with its own Id; not modeled by CFN's Kendra types |
| 1 | a Kendra thesaurus, a real resource with its own Id; not modeled by CFN's Kendra types |
| 1 | a Kinesis Data Analytics v2 application snapshot with its own SnapshotName; CFN's KinesisAnalyticsV2 types (Application/ApplicationCloudWatchLoggingOption/ApplicationOutput/ApplicationReferenceDataSource) do not include Snapshot |
| 1 | a License Configuration (the license-counting-rules object). registry search: AWS::LicenseManager has no LicenseConfiguration type (only Grant, License, LicenseAssetRuleSet) |
| 1 | a PrivateLink-style VPC endpoint into a domain. registry search: AWS::OpenSearchService has only Application and Domain |
| 1 | a QuickSight identity-store group. registry search: no Group type (QuickSight groups are an identity construct managed by API, not CFN) |
| 1 | a QuickSight multi-tenancy namespace (identity construct). registry search: no Namespace type |
| 1 | a QuickSight user (identity construct, typically federated via IAM/Identity Center). registry search: no User type |
| 1 | a Redshift Partner Integration record tying a cluster/database to an AWS-authorized partner name, with partner-driven status fields Terraform doesn't control. No AWS::Redshift Partner type exists in the registry (see aws_redshift_authentication_profile's note for the full Redshift type list). |
| 1 | a VPC endpoint connection into an OpenSearch Ingestion pipeline. registry search: AWS::OSIS has only a Pipeline type, no endpoint type |
| 1 | a custom plugin/dictionary package associated with a domain. registry search: AWS::OpenSearchService has only Application and Domain |
| 1 | a custom/reader endpoint on a Neptune cluster. registry search: AWS::Neptune has DBCluster, DBClusterParameterGroup, DBInstance, DBParameterGroup, DBSubnetGroup, EventSubscription, GlobalCluster - no ClusterEndpoint type |
| 1 | a multi-Region replica of an externally-sourced KMS key; AWS::KMS::ReplicaKey's schema (Description/Enabled/KeyPolicy/PendingWindowInDays/PrimaryKeyArn/Tags) has no key-material-import support, so an EXTERNAL-origin replica is not representable |
| 1 | a named JSON authentication-profile config object with its own identifier. No AWS::Redshift::AuthenticationProfile (or equivalent) type exists in the registry - Redshift's modeled types are Cluster, ClusterParameterGroup, ClusterSecurityGroup, ClusterSecurityGroupIngress, ClusterSubnetGroup, EndpointAccess, EndpointAuthorization, EventSubscription, Integration, ScheduledAction, SnapshotSchedule only. |
| 1 | a named pointer to one version of an existing template - confirmed via provider docs (template_id + template_version_number, no template content of its own). registry search: AWS::QuickSight::Template exists but there is no TemplateAlias type |
| 1 | a one-time RDS Reserved Instance purchase (a capacity/pricing commitment); the provider's own docs state it cannot be deleted through the API - destroy only removes it from Terraform state while the real reservation runs its term. No RDS reservation type exists in the registry (see aws_rds_cluster_endpoint's note for the full RDS type list). |
| 1 | a purchased ElastiCache reservation (PurchaseReservedCacheNodesOffering); a real, billed resource with its own ReservedCacheNodeId, but no AWS::ElastiCache reservation type is in the CFN registry |
| 1 | a real DynamoDB item (data plane, not control plane) - the canonical cfn-unmodeled shape named in tools/mapping-gen/taxonomy.go's own doc comment alongside aws_s3_object; no AWS::DynamoDB::Item type exists |
| 1 | a real HSM client certificate object (with its own public key, to be registered in the customer's HSM out of band). No AWS::Redshift HSM type exists in the registry (see aws_redshift_authentication_profile's note for the full Redshift type list). |
| 1 | a real HSM configuration object (server IP, partition name, certs). Same gap as aws_redshift_hsm_client_certificate - no AWS::Redshift HSM type exists in the registry. |
| 1 | a real IAM Identity Center managed application bound to Redshift, with its own AWS-generated ARN. No AWS::Redshift IdcApplication (or equivalent) type exists in the registry (see aws_redshift_authentication_profile's note for the full Redshift type list). |
| 1 | a real Savings Plan purchase; the provider's own docs state an active plan cannot be cancelled or deleted - destroying it only removes it from Terraform state while the real commitment runs its term (only a still-queued, not-yet-active plan can genuinely be deleted). No AWS::SavingsPlans service exists in live/registry.json's roster at all (verified against the registry's full service list) - Savings Plans aren't a CFN-modeled resource kind. |
| 1 | a real custom log source with its own provisioned infrastructure (a Glue crawler IAM role, cross-account trust via provider_identity, OCSF event-class config). No AWS::SecurityLake::CustomLogSource type exists in the registry - only AwsLogSource (for AWS-native sources), DataLake, Subscriber, and SubscriberNotification are modeled. |
| 1 | a real customer data record (not a control-plane resource); live/registry.json's CustomerProfiles types (Domain, DomainObjectType, ObjectType, Integration, ...) model schema/config, not individual profile records - no Profile type |
| 1 | a real, AWS-issued usage-limit object (RPU-hours or cross-region datasharing) with its own identifier. No AWS::RedshiftServerless UsageLimit type exists in the registry - RedshiftServerless's modeled types are Namespace, Snapshot, Workgroup only. |
| 1 | a real, AWS-issued usage-limit object (Spectrum data scanned, concurrency-scaling time, or cross-region datasharing caps) with its own identifier, distinct from the cluster it's scoped to. No AWS::Redshift UsageLimit type exists in the registry (see aws_redshift_authentication_profile's note for the full Redshift type list). |
| 1 | a real, named KMS-key grant object for cross-region encrypted snapshot copies, created in the destination region. No AWS::Redshift SnapshotCopyGrant type exists in the registry (see aws_redshift_authentication_profile's note for the full Redshift type list). |
| 1 | a real, per-VPC DNS Firewall fail-open setting (GetFirewallConfig/UpdateFirewallConfig), distinct from AWS::Route53Resolver::ResolverConfig (which only covers the unrelated AutodefinedReverseFlag setting). No AWS::Route53Resolver::FirewallConfig type exists in the registry. |
| 1 | a real, reusable Route 53 delegation set object with its own AWS-assigned ID and ARN, usable across multiple hosted zones. No AWS::Route53 DelegationSet type exists in the registry - Route53's modeled types are CidrCollection, DNSSEC, HealthCheck, HostedZone, KeySigningKey, RecordSet, RecordSetGroup only. |
| 1 | a real, standalone Augmented AI human-review workflow with its own name/ARN. No AWS::SageMaker::FlowDefinition type exists in the registry (SageMaker's ~39 modeled types include Domain, Endpoint, Model, ModelPackageGroup, Pipeline, ... but no FlowDefinition). |
| 1 | a real, standalone SageMaker training job with its own identifier and an ongoing lifecycle (the provider's own docs document an update timeout and cleanup-on-destroy flags, not a fire-and-forget run). No AWS::SageMaker::TrainingJob type exists in the registry (see aws_sagemaker_flow_definition's note). |
| 1 | a real, standalone Security Hub custom action target with its own ARN, wireable to EventBridge automations. No AWS::SecurityHub::ActionTarget type exists in the registry (SecurityHub's modeled types are AggregatorV2, AutomationRule, AutomationRuleV2, ConfigurationPolicy, Connector, ConnectorV2, DelegatedAdmin, FindingAggregator, Hub, HubV2, Insight, OrganizationConfiguration, PolicyAssociation, ProductSubscription, SecurityControl, Standard only). |
| 1 | a real, standalone private labeling workforce (Cognito- or OIDC-backed) with its own name/ARN. No AWS::SageMaker::Workforce type exists in the registry - only the related but distinct AWS::SageMaker::Workteam is modeled. |
| 1 | a real, standalone worker-facing UI template with its own name/ARN, used by human-review workflows. No AWS::SageMaker::HumanTaskUi type exists in the registry (see aws_sagemaker_flow_definition's note). |
| 1 | a real, standing cross-account authorization grant (CreateVPCAssociationAuthorization/DeleteVPCAssociationAuthorization) permitting another account's VPC to associate with a local private hosted zone. No AWS::Route53 authorization type exists in the registry (see aws_route53_delegation_set's note for the full Route53 type list) - cross-account authorization grants for Route53 aren't modeled. |
| 1 | a real, tracked RDS/Aurora snapshot-to-S3 export task (StartExportTask) with its own identifier and status/progress attributes. No snapshot or export-task type exists among RDS's registry types (see aws_rds_cluster_endpoint's note for the full list) - CFN does not model RDS snapshots or their exports at all. |
| 1 | a real, tracked SageMaker Ground Truth labeling job with completion telemetry (status, label counters, failure reason). No AWS::SageMaker::LabelingJob type exists in the registry (see aws_sagemaker_flow_definition's note). |
| 1 | a real, tracked SageMaker hyperparameter tuning job; the provider's own docs note Terraform does not wait for the job to reach a terminal state before returning. No AWS::SageMaker::HyperParameterTuningJob type exists in the registry (see aws_sagemaker_flow_definition's note). |
| 1 | a real, tracked manual Redshift cluster snapshot object with its own identifier and retention settings. No AWS::Redshift snapshot type exists in the registry (see aws_redshift_authentication_profile's note for the full Redshift type list). |
| 1 | a real, tracked one-shot export of a SageMaker model card to S3, with its own ARN-shaped identifier. No AWS::SageMaker::ModelCardExportJob type exists in the registry - only AWS::SageMaker::ModelCard (the card itself) is modeled, not its export jobs. |
| 1 | a real, versioned Route 53 traffic-policy document with its own ID and AWS-managed version number. No AWS::Route53 TrafficPolicy type exists in the registry (see aws_route53_delegation_set's note for the full Route53 type list). |
| 1 | a saved LF-tag expression (a named boolean combination of LF-tags) with its own name; not among CFN's LakeFormation types (DataCellsFilter/DataLakeSettings/Permissions/PrincipalPermissions/Resource/Tag/TagAssociation) |
| 1 | a service-specific credential (e.g. CodeCommit git credentials) with its own ServiceSpecificCredentialId; real and addressable, but CFN's IAM types include AccessKey, not this credential kind |
| 1 | account-level IP allow-list singleton. registry search: no IpRestriction type |
| 1 | adds a real AWS account as a Security Hub member of the calling admin account, optionally sending an invitation. No AWS::SecurityHub::Member type exists in the registry (see aws_securityhub_action_target's note for the full SecurityHub type list). |
| 1 | an AWS Management Console personalization setting (account color, visible regions/services); no CFN resource models console UI preferences |
| 1 | an EMR-on-EKS job template, addressable via its own JobTemplateId/Arn; CFN's EMRContainers coverage (Endpoint/SecurityConfiguration/VirtualCluster) has no JobTemplate type |
| 1 | an Elastic Transcoder pipeline; a real, addressable resource (PipelineId/Arn), but the CFN registry has zero AWS::ElasticTranscoder types at all |
| 1 | an Elastic Transcoder preset; a real, addressable resource (PresetId/Arn), but the CFN registry has zero AWS::ElasticTranscoder types at all |
| 1 | an Elasticsearch/OpenSearch VPC endpoint (cross-account PrivateLink-style access) with its own VpcEndpointId; not modeled by any AWS::Elasticsearch or AWS::OpenSearchService type in the registry |
| 1 | an FSx File Cache with its own FileCacheId/Arn; not present among the CFN registry's FSx types |
| 1 | an FSx backup with its own BackupId/Arn; no AWS::FSx::Backup type is in the CFN registry (only FileSystem/Volume/Snapshot/StorageVirtualMachine/DataRepositoryAssociation/S3AccessPointAttachment are modeled) |
| 1 | an IAM Identity Center identity-store user with its own UserId; CFN's IdentityStore coverage is Group/GroupMembership only, no User type |
| 1 | an account-level telemetry-configuration evaluation run. registry search: AWS::ObservabilityAdmin's 6 types (OrganizationCentralizationRule, OrganizationTelemetryRule, S3TableIntegration, TelemetryEnrichment, TelemetryPipelines, TelemetryRule) have no Evaluation type |
| 1 | an on-demand capacity-evaluation task run against an Outpost. registry search: AWS::Outposts has only a Site type (plus the unrelated AWS::S3Outposts::* family) - no CapacityTask type |
| 1 | an uploaded SSH public key for CodeCommit, with its own SSHPublicKeyId; no CFN IAM type models it |
| 1 | an uploaded X.509 signing certificate for a user, with its own CertificateId; no CFN IAM type models it |
| 1 | assigns a CustomPermissions profile to one specific user, the per-user counterpart of aws_quicksight_role_custom_permission. registry search: no per-user assignment type |
| 1 | assigns a user to a QuickSight role. registry search: no RoleMembership type |
| 1 | assigns an IAM policy to QuickSight users/groups. registry search: no IamPolicyAssignment type |
| 1 | assigns an existing CustomPermissions profile to an entire QuickSight role (ADMIN/AUTHOR/READER/...) within a namespace - confirmed via provider docs (role + namespace arguments, no permissions content of its own). registry search: no per-role assignment type; AWS::QuickSight::CustomPermissions models the permissions profile itself, not this assignment |
| 1 | associates a License Manager configuration with an existing resource (AMI, launch template, EC2 host) via UpdateLicenseSpecificationsForResource; registry search: AWS::LicenseManager only has Grant, License and LicenseAssetRuleSet, no association/specification type |
| 1 | associates a Redshift datashare with a consumer (account, ARN, or region); same gap as aws_redshift_data_share_authorization - no AWS::Redshift DataShare type exists in the registry. |
| 1 | associates a custom domain name and ACM certificate with a Redshift Serverless workgroup. AWS::RedshiftServerless::Workgroup's full property list (verified against the CFN template reference: BaseCapacity, ConfigParameters, EnhancedVpcRouting, MaxCapacity, NamespaceName, Port, PricePerformanceTarget, PubliclyAccessible, RecoveryPointId, SecurityGroupIds, SnapshotArn/Name/OwnerAccount, SubnetIds, Tags, TrackName, Workgroup, WorkgroupName) has no custom-domain property at all. |
| 1 | associates a member account with the Inspector delegated admin (mirroring AWS::GuardDuty::Member's concept); CFN's InspectorV2 types (Filter/CisScanConfiguration/CodeSecurityIntegration/CodeSecurityScanConfiguration) have no Member-equivalent type |
| 1 | associates an AWS Budget with a Service Catalog product or portfolio (a compound budget_name:resource_id link). No AWS::ServiceCatalog::BudgetResourceAssociation type exists in the registry (ServiceCatalog's modeled types are AcceptedPortfolioShare, CloudFormationProduct, CloudFormationProvisionedProduct, LaunchNotificationConstraint, LaunchRoleConstraint, LaunchTemplateConstraint, Portfolio, PortfolioPrincipalAssociation, PortfolioProductAssociation, PortfolioShare, ResourceUpdateConstraint, ServiceAction, ServiceActionAssociation, StackSetConstraint, TagOption, TagOptionAssociation only). |
| 1 | associates an existing cluster with an existing AWS::Redshift::SnapshotSchedule. AWS::Redshift::Cluster's full property list (verified against the CFN template reference) has no SnapshotSchedule/ScheduleIdentifier-linking property, and SnapshotSchedule itself is scoped independently - the cluster-to-schedule association isn't modeled by either type. |
| 1 | attaches a cross-account resource policy to the singleton per-account S3 Access Grants instance. No AWS::S3::AccessGrantsInstanceResourcePolicy type exists in the registry, and AccessGrantsInstance's own schema (primary identifier AccessGrantsInstanceArn; read-only AccessGrantsInstanceArn/Id; create-only Tags) carries no resource-policy property. |
| 1 | attaches a resource policy document to a Redshift Serverless resource ARN, generically. No AWS::RedshiftServerless ResourcePolicy type exists in the registry, and neither Namespace nor Workgroup's schema exposes a resource-policy property. |
| 1 | attaches a resource policy document to an arbitrary Redshift resource ARN (cluster, namespace, or snapshot, per the provider's own docs - not scoped to one resource kind). AWS::Redshift::Cluster does carry its own NamespaceResourcePolicy property, but since this TF resource is generic across resource kinds Redshift doesn't even give CFN types to (there is no Redshift snapshot type at all), pinning it to Cluster alone would misrepresent every non-cluster use - not modeled as a single fold target. |
| 1 | attaches a resource policy to an S3 Access Point. No AWS::S3::AccessPointPolicy type exists in the registry (verified against the full AWS::S3::* type list: AccessGrant, AccessGrantsInstance, AccessGrantsLocation, AccessPoint, Bucket, BucketPolicy, MultiRegionAccessPoint, MultiRegionAccessPointPolicy, StorageLens, StorageLensGroup - only AWS::S3ObjectLambda::AccessPointPolicy is modeled, for a different access-point kind). |
| 1 | configures where an existing CloudWatch RUM app monitor sends extended metrics (CloudWatch, Evidently, ...) via PutRumMetricsDestination. AWS::RUM::AppMonitor's full property list (verified against the CFN template reference: AppMonitorConfiguration, CustomEvents, CwLogEnabled, DeobfuscationConfiguration, Domain, DomainList, Name, Platform, ResourcePolicy, Tags) has no metric-destination property, and RUM has no other registry type. |
| 1 | creates a distinct VPC endpoint object (its own vpc_endpoint_id, DNS address, network interfaces) for a Redshift Serverless workgroup, not merely a workgroup setting. No AWS::RedshiftServerless EndpointAccess type exists in the registry - RedshiftServerless's modeled types are Namespace, Snapshot, Workgroup only. |
| 1 | cross-account resource policy for pipeline log ingestion. registry search: AWS::OSIS has only a Pipeline type |
| 1 | cross-account resource-based policy attached to a Firewall/FirewallPolicy/RuleGroup ARN via PutResourcePolicy. registry search: AWS::NetworkFirewall has Firewall, FirewallPolicy, LoggingConfiguration, RuleGroup, TLSInspectionConfiguration, VpcEndpointAssociation - no ResourcePolicy type |
| 1 | cross-cluster search connection. registry search: AWS::OpenSearchService has only Application and Domain |
| 1 | deploys a CloudFormation stack from a Serverless Application Repository application (application_id + semantic_version as the template source), with SAR-specific capabilities (CAPABILITY_RESOURCE_POLICY, CAPABILITY_AUTO_EXPAND). No AWS::ServerlessApplicationRepository service exists in live/registry.json's roster at all (verified against the registry's full service list) - the deployed artifact is CloudFormation's own Stack primitive, not a Registry type representing SAR itself. |
| 1 | designates an existing route table as a VPC's main route table (EC2's ReplaceRouteTableAssociation on the implicit main association). AWS::EC2::VPC carries no MainRouteTableId-style property, and the registry has no resource type for this association (only AWS::EC2::SubnetRouteTableAssociation exists, for subnet-level associations) - a well-known CloudFormation gap |
| 1 | enables the User Notifications service's organizational access (trusted-access-style toggle). registry search: AWS::Notifications' 9 types (ChannelAssociation, EventRule, ManagedNotification*, NotificationConfiguration, NotificationHub, OrganizationalUnitAssociation, NotificationsContacts::EmailContact) have no OrganizationsAccess type |
| 1 | enables trusted access for an AWS service at the organization level (EnableAWSServiceAccess). registry search: AWS::Organizations has Account, Organization, OrganizationalUnit, Policy, ResourcePolicy - no service-access type |
| 1 | executes a Redshift Data API SQL statement (ExecuteStatement) and tracks its own AWS-issued statement ID through a real status state machine (SUBMITTED/STARTED/FINISHED/FAILED/ABORTED). AWS::RedshiftServerless carries no Data-API type, and there is no separate AWS::RedshiftData CFN service at all - the executed statement is real tracked activity, not a CFN-modeled resource. |
| 1 | generated S3-compatible access-key credential for a Lightsail bucket. AWS::Lightsail::Bucket's full property list (AccessRules, BucketName, BundleId, ObjectVersioning, ReadOnlyAccessAccounts, ResourcesReceivingAccess, Tags) has no AccessKeys property - unlike AWS::IAM::AccessKey, Lightsail bucket keys are not CFN-declarable |
| 1 | grants a Redshift datashare authorization to a consumer account (or ADX); no AWS::Redshift DataShare/DataShareAuthorization type exists in the registry at all (see aws_redshift_authentication_profile's note) - Redshift data sharing predates/lacks CFN Registry support. |
| 1 | grants another account permission to create a VPC endpoint into a domain (AuthorizeVpcEndpointAccess). registry search: AWS::OpenSearchService has only Application and Domain - no authorization/access type |
| 1 | manages a custom Aurora cluster endpoint (a curated subset of readers, exposed under its own DNS name). No AWS::RDS::DBClusterEndpoint (or equivalent) type exists in live/registry.json - RDS's modeled types are CustomDBEngineVersion, DBCluster, DBClusterParameterGroup, DBInstance, DBParameterGroup, DBProxy, DBProxyEndpoint, DBProxyTargetGroup, DBSecurityGroup, DBSecurityGroupIngress, DBShardGroup, DBSubnetGroup, EventSubscription, GlobalCluster, Integration, OptionGroup only. |
| 1 | manages a real DS (delegation signer) record and its AWS-generated signing key for a Route53-registered domain's parent zone. No AWS::Route53Domains service exists in live/registry.json's roster at all (verified against the registry's full service list). |
| 1 | manages a specific security control's enablement status within a specific standard - a compound identity (security_control_id, standards_arn). AWS::SecurityHub::SecurityControl's primary identifier is SecurityControlId alone with no standards_arn dimension, so the per-standard scope this resource manages isn't what that type's identity models. |
| 1 | manages one provisioning artifact (product version) with its own AWS-issued ID and independent create/update/delete lifecycle. AWS::ServiceCatalog::CloudFormationProduct only accepts ProvisioningArtifactParameters at creation plus a write-only whole-list ReplaceProvisioningArtifacts operation on update (per live/registry.json) - it has no per-artifact identity or lifecycle of its own, so an individual artifact's independent management isn't modeled. |
| 1 | manages settings (contacts, name servers, auto-renew, transfer lock) on a domain already registered with Route53 Domains; the provider's own docs note destroy does not deregister the domain. Same gap as aws_route53domains_domain - no AWS::Route53Domains service exists in the registry. |
| 1 | materializes a traffic-policy version into actual DNS records at a name, with its own UUID identifier. No AWS::Route53 TrafficPolicyInstance type exists in the registry (see aws_route53_delegation_set's note for the full Route53 type list). |
| 1 | no AWS::ServiceQuotas::* type exists in the registry at all (confirmed by search; the only 'Quota' match anywhere in live/registry.json is the unrelated AWS::Batch::QuotaShare) |
| 1 | opts a principal+resource pair into Lake Formation's hybrid access mode; addressable via ListLakeFormationOptIns with its own identity, not modeled by any CFN LakeFormation type |
| 1 | per-account setting for where Macie writes classification results. registry search: AWS::Macie only has AllowList, CustomDataIdentifier, FindingsFilter, Session - no export-configuration type |
| 1 | places an existing asset (dashboard, analysis, dataset...) into a folder. AWS::QuickSight::Folder's full property list (AwsAccountId, FolderId, FolderType, Name, ParentFolderArn, Permissions, SharingModel, Tags) has no members/membership property - registry search confirms no separate FolderMembership type either |
| 1 | real AWS Organizations-wide IPAM delegated-admin enrollment with no CFN model - an org-level setting, not a property of any AWS::EC2::IPAM* type |
| 1 | real CloudWatch log subscription for a directory; live/registry.json's only AWS::DirectoryService types are MicrosoftAD and SimpleAD - no log-subscription type |
| 1 | real Comprehend custom entity recognizer; live/registry.json's only AWS::Comprehend types are DocumentClassifier and Flywheel - no EntityRecognizer type |
| 1 | real DNS conditional-forwarder resource for a directory; live/registry.json's only AWS::DirectoryService types are MicrosoftAD and SimpleAD - neither models sub-features like conditional forwarders |
| 1 | real DataZone resource; live/registry.json's DataZone types (Connection, DataSource, Domain, DomainUnit, Environment, FormType, Project, ...) have no AssetType |
| 1 | real DataZone resource; live/registry.json's DataZone types have no Glossary type |
| 1 | real DataZone resource; live/registry.json's DataZone types have no GlossaryTerm type |
| 1 | real DocumentDB resource; live/registry.json has no AWS::DocDB::DBClusterSnapshot type (CFN cannot create ad-hoc DocDB snapshots) |
| 1 | real EBS resource; live/registry.json has no AWS::EC2::Snapshot type (only the unrelated AWS::EC2::SnapshotBlockPublicAccess account setting) - CFN cannot create ad-hoc EBS snapshots |
| 1 | real EC2 account-wide spot datafeed S3 subscription with no CFN model - no matching AWS::EC2::* type in the registry |
| 1 | real EC2 resource (RDMA secondary network, a newer high-performance-networking feature) with its own ARN and identity; live/registry.json's EC2 types have no secondary-network type |
| 1 | real EC2 resource (subnet within an RDMA secondary network) with its own ARN and identity; live/registry.json's EC2 types have no secondary-subnet type |
| 1 | real EC2 single-instance spot request (RequestSpotInstances, the discouraged legacy API) with no CFN model - the registry's only spot-related EC2 type is AWS::EC2::SpotFleet, which models fleets, not a single instance request |
| 1 | real Elastic Disaster Recovery resource (an actively supported service, not deprecated); live/registry.json has zero AWS::DRS::* types |
| 1 | real IAM Identity Center multi-region provisioning (adds/removes a Region from an instance) with no CFN model - no AWS::SSO::Region type exists in the registry's 6 AWS::SSO::* types |
| 1 | real IAM Identity Center trusted OIDC token issuer with no CFN model - no AWS::SSO::TrustedTokenIssuer type exists in the registry's 6 AWS::SSO::* types |
| 1 | real MACsec CAK/CKN key association for a DX connection or LAG; live/registry.json's AWS::DirectConnect types have no MACsec key type |
| 1 | real ML capacity-block purchase, a distinct API from regular Capacity Reservations; live/registry.json's only capacity-reservation types are AWS::EC2::CapacityReservation and CapacityReservationFleet - no capacity-block type |
| 1 | real RADIUS MFA settings for a directory; live/registry.json's only AWS::DirectoryService types are MicrosoftAD and SimpleAD - no radius-settings type |
| 1 | real RDS resource; live/registry.json has no AWS::RDS::DBClusterSnapshot type (CFN cannot create ad-hoc RDS snapshots) |
| 1 | real RDS resource; live/registry.json has no AWS::RDS::DBSnapshot type (CFN cannot create ad-hoc RDS snapshots) |
| 1 | real SES account/identity config (SetIdentityNotificationTopic) with no CFN model - AWS::SES::EmailIdentity's property list (ConfigurationSetAttributes, DkimAttributes, DkimSigningAttributes, FeedbackAttributes, MailFromAttributes, Tags per its CFN docs) carries no notification-topic property, and no other AWS::SES::* type covers it |
| 1 | real SES sending-authorization policy (PutIdentityPolicy) with no CFN model - not a property of AWS::SES::EmailIdentity, and no AWS::SES::*Policy* type exists in the registry's 21 SES types |
| 1 | real SESv2 account-wide suppression-list config with no CFN model - no AWS::SES::Account* type exists in the registry |
| 1 | real SESv2 action (PutDedicatedIpInPool, assigning one IP to a pool) with no CFN model - AWS::SES::DedicatedIpPool's CFN properties are only PoolName, ScalingMode and Tags; it carries no member-IP list to attach to |
| 1 | real SNS account-wide SMS preferences (default SMS type, spend limit, etc.) with no CFN model - not a property of AWS::SNS::Topic, and no dedicated CFN type exists |
| 1 | real SNS mobile-push PlatformApplication resource with no CFN model - the registry's 4 AWS::SNS::* types (Subscription, Topic, TopicInlinePolicy, TopicPolicy) carry no PlatformApplication |
| 1 | real SSO application access-scope config (PutApplicationAccessScope) with no CFN model - AWS::SSO::Application's CFN properties (ApplicationProviderArn, Description, InstanceArn, Name, PortalOptions, Status, Tags per its CFN docs) carry no access-scope field |
| 1 | real SSO application assignment-required toggle (PutApplicationAssignmentConfiguration) with no CFN model - not among AWS::SSO::Application's CFN properties (see aws_ssoadmin_application_access_scope's evidence) |
| 1 | real Shield Advanced account subscription/enrollment (1-year commitment, auto-renew) with no CFN model - the registry's 4 AWS::Shield::* types (DRTAccess, ProactiveEngagement, Protection, ProtectionGroup) have none for the subscription itself |
| 1 | real Transcribe resource with no CFN model - same registry gap as aws_transcribe_language_model (only VocabularyFilter is registered) |
| 1 | real Transcribe resource with no CFN model - same registry gap as aws_transcribe_language_model (only VocabularyFilter is registered, not the base Vocabulary type) |
| 1 | real Transcribe resource with no CFN model - the registry's only AWS::Transcribe::* type is VocabularyFilter; no LanguageModel type exists |
| 1 | real Transfer Family custom SFTP host key (ImportHostKey) with no CFN model - not among AWS::Transfer::Server's CFN properties (Certificate, Domain, EndpointDetails, EndpointType, IdentityProviderDetails, IdentityProviderType, IpAddressType, LoggingRole, PostAuthenticationLoginBanner, PreAuthenticationLoginBanner, ProtocolDetails, Protocols, S3StorageOptions, SecurityPolicyName, StructuredLogDestinations, Tags, WorkflowDetails per its CFN docs) |
| 1 | real Transfer Family resource (an external-identity-group landing directory, CreateAccess) with no CFN model - not among AWS::Transfer::Server's CFN properties and no dedicated AWS::Transfer::Access type is registered |
| 1 | real VPC Lattice target registration (RegisterTargets) with no CFN model - AWS::VpcLattice::TargetGroup's CFN properties are Name, Type, Config/* and Tags only; no Targets list to attach to |
| 1 | real WAFv2 API key (for CAPTCHA/Challenge JS integration) with no CFN model - the registry's 6 AWS::WAFv2::* types (IPSet, LoggingConfiguration, RegexPatternSet, RuleGroup, WebACL, WebACLAssociation) carry no ApiKey type |
| 1 | real WorkSpaces directory registration with no CFN model - the registry's 4 AWS::WorkSpaces::* types (ConnectionAlias, Workspace, WorkspaceIpGroup, WorkspacesPool) carry no Directory type |
| 1 | real X-Ray account/region KMS encryption setting with no CFN model - not among the registry's 4 AWS::XRay::* types (Group, ResourcePolicy, SamplingRule, TransactionSearchConfig) |
| 1 | real X-Ray account/region trace-segment destination setting (XRay vs CloudWatchLogs) with no CFN model - not among the registry's 4 AWS::XRay::* types |
| 1 | real account-level AMI block-public-access setting; live/registry.json's EC2 types have no image-block-public-access type (the registry's only block-public-access types are SnapshotBlockPublicAccess and VPCBlockPublicAccessOptions/Exclusion, neither of which covers AMIs) |
| 1 | real account-level AZ-group opt-in setting; live/registry.json's EC2 types have no availability-zone-group type |
| 1 | real account-level Allowed AMIs setting; live/registry.json's EC2 types have no allowed-images-settings type |
| 1 | real account-level Compute Optimizer setting; live/registry.json's only AWS::ComputeOptimizer type is AutomationRule - no enrollment/status type |
| 1 | real account-level Config setting (evaluation-result retention period); live/registry.json's AWS::Config types have no RetentionConfiguration type |
| 1 | real account-level DevOps Guru setting (cross-service integrations); live/registry.json's DevOpsGuru types have no service-integration type |
| 1 | real account-level DevOps Guru setting (e.g. CloudTrail event source); live/registry.json's DevOpsGuru types (LogAnomalyDetectionIntegration, NotificationChannel, ResourceCollection) have no event-sources-config type |
| 1 | real account-level EC2 Serial Console access setting; live/registry.json's EC2 types have no serial-console-access type |
| 1 | real account/region-level EBS default-encryption-key setting; live/registry.json's EC2 types have no default-KMS-key type (unlike e.g. AWS::EC2::VPCBlockPublicAccessOptions, CFN does not model this particular EBS account default) |
| 1 | real account/region-level EBS encryption-by-default setting; live/registry.json's EC2 types have no encryption-by-default type |
| 1 | real account/region-level IMDS defaults setting; live/registry.json's EC2 types have no instance-metadata-defaults type |
| 1 | real account/region-level default T-instance credit-specification setting; live/registry.json's EC2 types have no default-credit-specification type |
| 1 | real account/resource-level Compute Optimizer setting; live/registry.json's only AWS::ComputeOptimizer type is AutomationRule - no preferences type |
| 1 | real additional-replication-region resource for a MicrosoftAD directory; live/registry.json's AWS::DirectoryService::MicrosoftAD has no inline multi-region property and there is no dedicated Region type |
| 1 | real cross-account proposal resource; AWS::DirectConnect::DirectConnectGatewayAssociation is a single-step CFN resource with no separate propose/accept pair, and live/registry.json has no Proposal type |
| 1 | real cross-region automated-backup replication feature; live/registry.json's AWS::RDS::DBInstance has no property for this and there is no dedicated type |
| 1 | real custom vocabulary resource for Contact Lens; live/registry.json's Connect types have no Vocabulary type |
| 1 | real directory-sharing resource; live/registry.json's only AWS::DirectoryService types are MicrosoftAD and SimpleAD - no sharing type |
| 1 | real per-AZ fast-snapshot-restore enablement for a snapshot; live/registry.json's EC2 types have no fast-snapshot-restore type |
| 1 | real per-connection DNS-resolution/options config with no CFN model - AWS::EC2::VPCPeeringConnection's CFN properties (AssumeRoleRegion, PeerOwnerId, PeerRegion, PeerRoleArn, PeerVpcId, Tags, VpcId per its CFN docs) carry no peering-options field |
| 1 | real per-organization auto-enable setting for Detective; live/registry.json's Detective types (Graph, MemberInvitation, OrganizationAdmin) have no OrganizationConfiguration type |
| 1 | real per-subnet CIDR reservation resource; live/registry.json's EC2 types have no subnet-cidr-reservation type |
| 1 | real point-in-time export resource (ExportTableToPointInTime); live/registry.json's AWS::DynamoDB types (GlobalTable, Table) have no export type |
| 1 | real resource (legacy AssociateBot API, Lex V1); live/registry.json's Connect types include only the generic IntegrationAssociation, which doesn't clearly correspond 1:1 to this legacy per-purpose association API - no dedicated BotAssociation type |
| 1 | real resource (legacy AssociateLambdaFunction API); live/registry.json's Connect types include only the generic IntegrationAssociation, which doesn't clearly correspond 1:1 to this legacy per-purpose association API - no dedicated LambdaFunctionAssociation type |
| 1 | real resource (repository trigger/notification config); live/registry.json's only AWS::CodeCommit type is Repository - no Trigger type |
| 1 | real resource allocating a hosted connection to another account; live/registry.json's AWS::DirectConnect::Connection type is for the connection owner only - no dedicated hosted-connection allocation type |
| 1 | real resource associating a claimed phone number with a contact flow; live/registry.json's Connect types have no dedicated association type for this pairing |
| 1 | real resource associating a hosted connection with a LAG; live/registry.json's AWS::DirectConnect::Lag has no inline property for adding existing connections and there is no dedicated association type |
| 1 | real resource designating an existing transit gateway route table as the TGW's default association route table; AWS::EC2::TransitGateway's own DefaultRouteTableAssociation property is a create-time enable/disable flag, not a pointer to a specific route table, so this action has no CFN property or type to fold into |
| 1 | real resource designating an existing transit gateway route table as the TGW's default propagation route table; AWS::EC2::TransitGateway's own DefaultRouteTablePropagation property is a create-time enable/disable flag, not a pointer to a specific route table, so this action has no CFN property or type to fold into |
| 1 | real resource importing an external disk image as an EBS snapshot; live/registry.json's EC2 types have no snapshot-import type |
| 1 | real resource referencing a managed prefix list from a transit gateway route table; live/registry.json's EC2 types have no transit-gateway-prefix-list-reference type |
| 1 | real resource registering third-party repo infrastructure (e.g. on-premises GitHub Enterprise Server); live/registry.json's AWS::CodeConnections types are Connection only - no Host type |
| 1 | real resource registering third-party repo infrastructure (e.g. on-premises GitHub Enterprise Server); live/registry.json's AWS::CodeStarConnections types are Connection, RepositoryLink, SyncConfiguration - no Host type |
| 1 | real resource-based policy set via PutResourcePolicy on a CodeBuild project or report group; AWS::CodeBuild::Project's CFN schema has no resource-policy property and live/registry.json has no separate CodeBuild policy type (only Fleet, Project, ReportGroup, SourceCredential) |
| 1 | real resource; live/registry.json's only AWS::CodeCommit type is Repository - no ApprovalRuleTemplate type |
| 1 | real resource; live/registry.json's only AWS::CodeCommit type is Repository - no association type for approval rule templates |
| 1 | real trust-relationship resource between directories; live/registry.json's only AWS::DirectoryService types are MicrosoftAD and SimpleAD - no trust type |
| 1 | real, per-rule X-Ray sampling/indexing rule with no CFN model - distinct from the account-wide singleton AWS::XRay::TransactionSearchConfig (whose only property is IndexingPercentage, with AccountId as primary identifier); no per-rule IndexingRule type is registered |
| 1 | references a SageMaker JumpStart public-hub model into a private Hub. AWS::SageMaker::Hub is modeled, but no AWS::SageMaker::HubContent/HubContentReference type exists in the registry - referencing content into a hub isn't modeled, only the hub container itself. |
| 1 | registers a Redshift (serverless or provisioned) namespace with the AWS Glue Data Catalog; the provider's own docs note AWS provides no reliable API to verify registration status. Neither AWS::Redshift nor AWS::RedshiftServerless carries a Glue Data Catalog registration type. |
| 1 | registers a member account as delegated administrator for a service. registry search: AWS::Organizations has no DelegatedAdministrator type |
| 1 | registers an already-existing Transit Gateway Connect peer with a device/link in a global network (confirmed via provider docs: "Associates a transit gateway Connect peer with a device"). registry search: AWS::NetworkManager has a ConnectPeer type (for creating SD-WAN Connect peers) but no separate association type for registering a TGW Connect peer |
| 1 | registers, renews, and deregisters a real domain name via Route53 Domains - an actual purchase/registration lifecycle. No AWS::Route53Domains service exists in live/registry.json's roster at all (verified against the registry's full service list). |
| 1 | registry search: AWS::Macie has no ClassificationJob type |
| 1 | registry search: AWS::Macie has no OrganizationAdminAccount type |
| 1 | registry search: AWS::Macie has no OrganizationConfiguration type |
| 1 | registry search: AWS::MemoryDB has ACL, Cluster, MultiRegionCluster, ParameterGroup, SubnetGroup, User - no Snapshot type |
| 1 | registry search: AWS::Neptune has no DBClusterSnapshot type |
| 1 | registry search: AWS::NetworkFlowMonitor has only a Monitor type, no Scope type |
| 1 | registry search: AWS::QuickSight's 18 types have no AccountSettings type (account-level singleton config, not CFN-modeled) |
| 1 | registry search: no AWS::Lightsail::KeyPair type exists at all (the 15 Lightsail registry types are Alarm, Bucket, Certificate, Container, Database, DatabaseSnapshot, Disk, DiskSnapshot, Distribution, Domain, Instance, InstanceSnapshot, LoadBalancer, LoadBalancerTlsCertificate, StaticIp) |
| 1 | registry search: no AWS::NetworkMonitor::* type exists at all (distinct from AWS::NetworkFlowMonitor, which is a different service) |
| 1 | registry search: no GroupMembership type |
| 1 | replicates a single S3 Tables table (by table_arn) to destination bucket(s). AWS::S3Tables::Table's full property list (verified against the CFN template reference: Compaction, IcebergMetadata, Namespace, OpenTableFormat, SnapshotManagement, StorageClassConfiguration, TableBucketARN, TableName, Tags, WithoutMetadata) has no Replication property - only the table-bucket-level AWS::S3Tables::TableBucket carries ReplicationConfiguration (see aws_s3tables_table_bucket_replication's fold). |
| 1 | same as aws_networkmonitor_monitor - no AWS::NetworkMonitor::* type in the registry |
| 1 | same as aws_ses_identity_policy: a sending-authorization policy on an identity, not a property of AWS::SES::EmailIdentity and not modeled by any other AWS::SES::* type |
| 1 | same gap as aws_opensearch_package - no CFN type models package associations |
| 1 | searched AWS::ACMPCA: only Certificate, CertificateAuthority, CertificateAuthorityActivation and Permission exist; no Policy type models the resource-based policy PutCertificateAuthorityPolicy attaches to a CA |
| 1 | searched AWS::Amplify: only App, Branch and Domain exist; no BackendEnvironment type models Amplify CLI backend environments |
| 1 | searched AWS::Amplify: only App, Branch and Domain exist; no Webhook type - note this is NOT AWS::CodePipeline::Webhook, a different service's unrelated same-named concept |
| 1 | searched AWS::AppRunner: no type models a custom domain association for a Service |
| 1 | searched AWS::AppRunner: only AutoScalingConfiguration, ObservabilityConfiguration, Service, VpcConnector and VpcIngressConnection exist; no Connection type models the (manually-authorized) source-repository connection |
| 1 | searched AWS::AppSync: schema is modeled only as one whole-document resource (GraphQLSchema's Definition/DefinitionS3Location); no type gives per-GraphQL-type granularity for the incremental CreateType/UpdateType API this TF resource wraps - not AWS::Cassandra::Type, an unrelated same-named type in a different service |
| 1 | searched AWS::Athena: only CapacityReservation, DataCatalog, NamedQuery, PreparedStatement and WorkGroup exist; no Database type (an Athena database is a Glue Data Catalog database under the hood, but that is a different CFN service, not an Athena-scoped match) |
| 1 | searched AWS::AuditManager: only Assessment and AssessmentFramework exist; no Control type models a custom Audit Manager control |
| 1 | searched AWS::AuditManager: only Assessment and AssessmentFramework exist; no type models a generated assessment report, which has its own id/lifecycle distinct from the assessment |
| 1 | searched AWS::Bedrock: no Evaluation type exists for model-evaluation jobs (AWS::BedrockAgentCore::Evaluator is a distinct agent-evaluation concept in a different sub-service) |
| 1 | searched AWS::Bedrock: no Model/CustomModel type exists; fine-tuned/custom models are not registry-modeled |
| 1 | searched AWS::Bedrock: no ProvisionedModelThroughput type exists, despite Provisioned Throughput having its own ARN and create/delete lifecycle |
| 1 | searched AWS::BedrockAgentCore: no Registry type exists among its ApiKeyCredentialProvider/BrowserCustom/.../WorkloadIdentity roster for this MCP-server/agent-skill catalog concept |
| 1 | searched AWS::Chime: only AppInstance, AppInstanceBot and AppInstanceUser exist (Chime SDK Identity); no VoiceConnector type - classic Chime Voice Connector has no CFN modeling at all |
| 1 | searched AWS::Chime: only AppInstance, AppInstanceBot and AppInstanceUser exist; no VoiceConnectorGroup type |
| 1 | searched AWS::Chime: only AppInstance, AppInstanceBot and AppInstanceUser exist; no type models Voice Connector SIP termination credentials |
| 1 | searched AWS::Chime: only AppInstance, AppInstanceBot and AppInstanceUser exist; no type models Voice Connector logging configuration |
| 1 | searched AWS::Chime: only AppInstance, AppInstanceBot and AppInstanceUser exist; no type models Voice Connector media streaming configuration |
| 1 | searched AWS::Chime: only AppInstance, AppInstanceBot and AppInstanceUser exist; no type models Voice Connector origination routing |
| 1 | searched AWS::Chime: only AppInstance, AppInstanceBot and AppInstanceUser exist; no type models Voice Connector termination routing |
| 1 | searched AWS::Cloud9: only EnvironmentEC2 exists; no type models adding a member/permission to an existing Cloud9 environment |
| 1 | searched AWS::CloudFront: KeyValueStore models only the store container; a single key-value pair is a data-plane item with its own import identity (store ARN + key name), the same aws_s3_object-style gap between CFN's control-plane container resource and per-item data |
| 1 | searched AWS::CloudFront: no FieldLevelEncryptionConfig/Profile type exists among its roster (AnycastIpList, CachePolicy, ..., VpcOrigin); field-level encryption has no CFN modeling |
| 1 | searched AWS::CloudFront: no FieldLevelEncryptionProfile type exists; field-level encryption has no CFN modeling |
| 1 | searched AWS::EC2 and AWS::ImageBuilder: no type models a plain custom AMI built from a snapshot/block-device mapping (AWS::ImageBuilder::Image is a distinct pipeline-built artifact, not this resource) |
| 1 | searched AWS::EC2 and AWS::ImageBuilder: no type models creating an AMI from a running instance |
| 1 | searched AWS::EC2: no type models AMI launch-permission grants (ModifyImageAttribute); the AMI itself (aws_ami) is also unmodeled by CFN in this registry |
| 1 | searched AWS::Logs: no type models exporting a log group to S3 Tables; this is a newer feature with no registry counterpart yet |
| 1 | searched AWS::Logs::AccountPolicy, the account-level policy resource: its PolicyType enum is DATA_PROTECTION_POLICY | SUBSCRIPTION_FILTER_POLICY | FIELD_INDEX_POLICY | TRANSFORMER_POLICY | METRIC_EXTRACTION_POLICY - no storage-tier option, and no other Logs type models the account-wide Infrequent-Access storage-tier policy this TF resource sets |
| 1 | searched the registry for a Chime SDK Media Pipelines CFN service: none exists (namesdata-generated.json's own mismatches roster confirms no CFN service normalizes to its AWS SDK id either) |
| 1 | searched the registry for an AWS::Account service (region opt-in/opt-out): no AWS::Account::* type exists anywhere in live/registry.json |
| 1 | searched the registry for an AWS::Account service (the AWS Account API's alternate-contact management): no AWS::Account::* type exists anywhere in live/registry.json |
| 1 | searched the registry for an AWS::Account service: no AWS::Account::* type exists anywhere in live/registry.json |
| 1 | searched the registry for an AWS::AppFabric service: no AWS::AppFabric::* type exists anywhere in live/registry.json (namesdata-generated.json's own mismatches roster confirms no CFN service normalizes to AppFabric's AWS SDK id either) |
| 1 | searched the registry for an AWS::CloudSearch service: none exists anywhere in live/registry.json |
| 1 | searched the registry for an AWS::CloudSearch service: none exists anywhere in live/registry.json (and its own parent domain is likewise unmodeled) |
| 1 | sets the S3 account-level Public Access Block configuration (a singleton per account). No AWS::S3::AccountPublicAccessBlock (or equivalent account-scoped) type exists in the registry - only the per-bucket PublicAccessBlockConfiguration property on AWS::S3::Bucket is modeled, a different scope entirely. |
| 1 | sets traffic-dial percentages on an existing S3 Multi-Region Access Point's routes; the provider's own docs note destroying this resource only removes it from state and does not reset the real routing configuration. AWS::S3::MultiRegionAccessPoint's registry entry has no update handler at all (handlers: create/read/delete/list true, update false) - CFN cannot modify an MRAP's routes after creation, so ongoing route management isn't modeled. |
| 1 | subscribes an AWS account to QuickSight (the one-time account-creation action). registry search: no AccountSubscription type |
| 1 | the classic (non-Cloud-WAN) device-to-device Connection object within a global network. registry search: AWS::NetworkManager's 16 types (ConnectAttachment, ConnectPeer, CoreNetwork*, CustomerGatewayAssociation, Device, DirectConnectGatewayAttachment, GlobalNetwork, Link, LinkAssociation, Site, SiteToSiteVpnAttachment, TransitGateway*, VpcAttachment) include no Connection type |
| 1 | the organization-wide counterpart of aws_observabilityadmin_telemetry_evaluation - same registry gap, no Evaluation type at any scope |
| 1 | toggles RDS/Aurora Database Activity Streams on an existing cluster (StartActivityStream/StopActivityStream), keyed by the parent cluster's own ARN with no independent stream identity. AWS::RDS::DBCluster's full property list (verified against the CFN template reference: AllowEngineModeChange, AssociatedRoles, ... EnableCloudwatchLogsExports, ... - no ActivityStream* property anywhere) has no activity-stream property; the feature isn't modeled at all. |
| 1 | toggles an individual legacy standards control, identified by its own per-standard-scoped ARN (standards_control_arn). AWS::SecurityHub::SecurityControl's primary identifier is SecurityControlId alone (the newer, standard-independent unified control view, per the registry) - a per-standard control ARN isn't the identity CFN models here. |
| 1 | uploads/manages an object's content in an S3 bucket - a data-plane operation (PutObject/DeleteObject), not account/control-plane infrastructure the CloudFormation Registry models. Deprecated by the provider in favor of aws_s3_object (identical functionality); see that row for the canonical evidence. |
| 1 | uploads/manages an object's content in an S3 bucket - a real, live piece of data-plane activity, but not a control-plane resource the CloudFormation Registry models (there is no AWS::S3::Object type; S3's modeled types are AccessGrant, AccessGrantsInstance, AccessGrantsLocation, AccessPoint, Bucket, BucketPolicy, MultiRegionAccessPoint, MultiRegionAccessPointPolicy, StorageLens, StorageLensGroup only). |

**Total.** 310 Terraform AWS resource types that are real infrastructure with no CloudFormation Registry model at all. Each row's own note is in `live/mapping.json`.
<!-- survey-gen:end residue-cfn-unmodeled -->

#### Unclassified Terraform types

Every `via: "none"` row of `live/mapping.json` still standing after the
terminal taxonomy above: a Terraform AWS resource type the join found no
CloudFormation Registry counterpart for, by name, curated overlay, or
mechanical classifier. Entirely computed, grouped by the row's own note.
The registry-backed admission path (issue #40) cannot reach any type in
this cohort by definition. The survey's other admission paths (client-named,
parent-derived) are unaffected and may still reach one.

<!-- survey-gen:begin residue-unmapped -->
| Count | Note |
|---|---|
| 1 | AWS::SES::EmailIdentity is already claimed by aws_ses_email_identity/aws_sesv2_email_identity; asserting a third synonym needs a decision, not a sweep guess |
| 1 | CFN models RoutingPolicyLabel as a property on several NetworkManager attachment types; the TF resource attaches generically across all of them |
| 1 | an exclusive-set manager spanning both SecurityGroupIngress and SecurityGroupEgress - no single CFN counterpart |
| 1 | attaches to private, public, or transit VIFs via a bare virtual_interface_id - no single fold parent among the three DirectConnect VIF types |
| 1 | creates SimpleAD, MicrosoftAD, or ADConnector depending on its type argument - three CFN targets, no single alias |
| 1 | creates an ingress or egress rule by its type argument, and both AWS::EC2::SecurityGroup{Ingress,Egress} are already claimed by the split per-direction TF types |
| 1 | legacy per-table replica API; AWS::DynamoDB::GlobalTable's Replicas is plausible but the correspondence to a plain Table's replica is unconfirmed |
| 1 | no registry candidate identified with confidence at sweep time |
| 1 | one TF resource registers any extension kind; the registry splits it across AWS::CloudFormation::{Resource,Module}{Version,DefaultVersion} by kind |
| 1 | one TF resource spans five distinct AWS::ServiceCatalog::*Constraint types depending on its type field |
| 1 | semantics too obscure to classify with confidence; no registry candidate found |
| 1 | targets either a Lambda alias or a raw version - two possible fold parents, no single correct one |
| 1 | the reverse-direction shape of AWS::IAM::UserToGroupAddition (one user to many groups vs one group to many users) - the correspondence is not clean |

**Total.** 13 Terraform AWS resource types with no CloudFormation Registry counterpart and no terminal classification yet - the count the family sweeps in issue #53's workplan burn down. Each row's own note is in `live/mapping.json`.
<!-- survey-gen:end residue-unmapped -->

#### Registry-laggard live services

Terraform types the join *did* map to a CloudFormation type, where that
CloudFormation Registry entry ships no working handler at all (`create`,
`read`, `update`, `delete` and `list` all false), the registry-backed
admission path resolves the identity question but has nothing to read or
list against. Covered only where the provider's own identity schema
reaches, which is what the union `live/survey-full.json` measures.
Entirely computed against `live/mapping.json` and `live/registry.json`,
excluding types already counted under "Deprecated or EOL services" above.

<!-- survey-gen:begin residue-laggard -->
| TF type | CFN type |
|---|---|
| `aws_alb_listener_certificate` | `AWS::ElasticLoadBalancingV2::ListenerCertificate` |
| `aws_appsync_api_cache` | `AWS::AppSync::ApiCache` |
| `aws_appsync_api_key` | `AWS::AppSync::ApiKey` |
| `aws_autoscalingplans_scaling_plan` | `AWS::AutoScalingPlans::ScalingPlan` |
| `aws_budgets_budget` | `AWS::Budgets::Budget` |
| `aws_cloud9_environment_ec2` | `AWS::Cloud9::EnvironmentEC2` |
| `aws_codebuild_project` | `AWS::CodeBuild::Project` |
| `aws_codebuild_report_group` | `AWS::CodeBuild::ReportGroup` |
| `aws_codebuild_source_credential` | `AWS::CodeBuild::SourceCredential` |
| `aws_codebuild_webhook` | `AWS::CodeBuild::Project` |
| `aws_codecommit_repository` | `AWS::CodeCommit::Repository` |
| `aws_config_configuration_recorder` | `AWS::Config::ConfigurationRecorder` |
| `aws_config_delivery_channel` | `AWS::Config::DeliveryChannel` |
| `aws_config_organization_custom_policy_rule` | `AWS::Config::OrganizationConfigRule` |
| `aws_config_organization_custom_rule` | `AWS::Config::OrganizationConfigRule` |
| `aws_config_organization_managed_rule` | `AWS::Config::OrganizationConfigRule` |
| `aws_dlm_lifecycle_policy` | `AWS::DLM::LifecyclePolicy` |
| `aws_dms_replication_instance` | `AWS::DMS::ReplicationInstance` |
| `aws_dms_replication_subnet_group` | `AWS::DMS::ReplicationSubnetGroup` |
| `aws_dms_replication_task` | `AWS::DMS::ReplicationTask` |
| `aws_docdb_cluster` | `AWS::DocDB::DBCluster` |
| `aws_docdb_cluster_instance` | `AWS::DocDB::DBInstance` |
| `aws_docdb_cluster_parameter_group` | `AWS::DocDB::DBClusterParameterGroup` |
| `aws_docdb_subnet_group` | `AWS::DocDB::DBSubnetGroup` |
| `aws_ec2_client_vpn_authorization_rule` | `AWS::EC2::ClientVpnAuthorizationRule` |
| `aws_ec2_client_vpn_endpoint` | `AWS::EC2::ClientVpnEndpoint` |
| `aws_ec2_client_vpn_network_association` | `AWS::EC2::ClientVpnTargetNetworkAssociation` |
| `aws_ec2_client_vpn_route` | `AWS::EC2::ClientVpnRoute` |
| `aws_elasticsearch_domain` | `AWS::Elasticsearch::Domain` |
| `aws_elasticsearch_domain_policy` | `AWS::Elasticsearch::Domain` |
| `aws_emr_cluster` | `AWS::EMR::Cluster` |
| `aws_emr_instance_fleet` | `AWS::EMR::InstanceFleetConfig` |
| `aws_emr_instance_group` | `AWS::EMR::InstanceGroupConfig` |
| `aws_emr_managed_scaling_policy` | `AWS::EMR::Cluster` |
| `aws_fsx_lustre_file_system` | `AWS::FSx::FileSystem` |
| `aws_fsx_ontap_file_system` | `AWS::FSx::FileSystem` |
| `aws_fsx_ontap_storage_virtual_machine` | `AWS::FSx::StorageVirtualMachine` |
| `aws_fsx_ontap_volume` | `AWS::FSx::Volume` |
| `aws_fsx_openzfs_file_system` | `AWS::FSx::FileSystem` |
| `aws_fsx_openzfs_snapshot` | `AWS::FSx::Snapshot` |
| `aws_fsx_openzfs_volume` | `AWS::FSx::Volume` |
| `aws_fsx_windows_file_system` | `AWS::FSx::FileSystem` |
| `aws_glue_catalog_table` | `AWS::Glue::Table` |
| `aws_glue_connection` | `AWS::Glue::Connection` |
| `aws_glue_dev_endpoint` | `AWS::Glue::DevEndpoint` |
| `aws_glue_ml_transform` | `AWS::Glue::MLTransform` |
| `aws_glue_partition` | `AWS::Glue::Partition` |
| `aws_iam_access_key` | `AWS::IAM::AccessKey` |
| `aws_iam_group_membership` | `AWS::IAM::UserToGroupAddition` |
| `aws_iot_policy_attachment` | `AWS::IoT::PolicyPrincipalAttachment` |
| `aws_iot_thing_principal_attachment` | `AWS::IoT::ThingPrincipalAttachment` |
| `aws_kinesis_analytics_application` | `AWS::KinesisAnalytics::Application` |
| `aws_lakeformation_data_lake_settings` | `AWS::LakeFormation::DataLakeSettings` |
| `aws_lakeformation_permissions` | `AWS::LakeFormation::Permissions` |
| `aws_lakeformation_resource` | `AWS::LakeFormation::Resource` |
| `aws_lb_listener_certificate` | `AWS::ElasticLoadBalancingV2::ListenerCertificate` |
| `aws_media_convert_queue` | `AWS::MediaConvert::Queue` |
| `aws_medialive_channel` | `AWS::MediaLive::Channel` |
| `aws_medialive_input` | `AWS::MediaLive::Input` |
| `aws_medialive_input_security_group` | `AWS::MediaLive::InputSecurityGroup` |
| `aws_network_interface_permission` | `AWS::EC2::NetworkInterfacePermission` |
| `aws_qldb_ledger` | `AWS::QLDB::Ledger` |
| `aws_route53_record` | `AWS::Route53::RecordSet` |
| `aws_sagemaker_code_repository` | `AWS::SageMaker::CodeRepository` |
| `aws_sagemaker_endpoint_configuration` | `AWS::SageMaker::EndpointConfig` |
| `aws_sagemaker_notebook_instance` | `AWS::SageMaker::NotebookInstance` |
| `aws_sagemaker_notebook_instance_lifecycle_configuration` | `AWS::SageMaker::NotebookInstanceLifecycleConfig` |
| `aws_sagemaker_workteam` | `AWS::SageMaker::Workteam` |
| `aws_service_discovery_http_namespace` | `AWS::ServiceDiscovery::HttpNamespace` |
| `aws_service_discovery_instance` | `AWS::ServiceDiscovery::Instance` |
| `aws_service_discovery_private_dns_namespace` | `AWS::ServiceDiscovery::PrivateDnsNamespace` |
| `aws_ses_receipt_filter` | `AWS::SES::ReceiptFilter` |
| `aws_ses_receipt_rule` | `AWS::SES::ReceiptRule` |
| `aws_ses_receipt_rule_set` | `AWS::SES::ReceiptRuleSet` |

**Total.** 74 types, covered only where the provider's own identity schema reaches (the union `live/survey-full.json` measures). A successor CFN type sometimes exists with working handlers - `AWS::Elasticsearch::Domain` above has no handlers, but its successor `AWS::OpenSearchService::Domain` does; `live/mapping.json` does not yet link `aws_opensearch_domain` to it.
<!-- survey-gen:end residue-laggard -->

#### Emulator-blocked

Types wireable against real AWS but not provable against the floci
emulator today (issue #26). Two are already admitted and carry standing
e2e residue (the retired `live/e2e/run.sh`'s `RESIDUE_UNOWNED` and `RESIDUE_CHANGED`),
three were kept out of a wiring slice entirely because the emulator gap
leaves nothing to prove admission against. Which floci behavior blocks
which type is read off the harness and the admission table, not derivable
from any artifact, so this roster is curated
(`live/residue.go`'s `EmulatorBlocked`).

<!-- survey-gen:begin residue-emulator -->
| Type | Admitted today | Reason |
|---|---|---|
| `aws_db_instance` | yes (standing e2e residue) | RDS only works fully against floci when the docker socket is mounted into the emulator container, which this harness does not do (lex00/floci#28) |
| `aws_iam_role` | yes (standing e2e residue) | floci's iam:GetRole omits Tags, so the role's own marker never reads back and every plan reports it unowned |
| `aws_s3_bucket_policy` | yes (standing e2e residue) | downstream of aws_iam_role's residue: its policy document embeds the unowned role's ARN, so its own plan never settles |
| `aws_ssm_document` | no | floci answers ssm:CreateDocument with UnsupportedOperation, so no SSM document can be created against the emulator at all (choudoufu#26) |

**Total.** 4 types.
<!-- survey-gen:end residue-emulator -->

## Workspaces

Under a live block a workspace is accepted and ignored (GitHub issue #2221).
`TF_WORKSPACE`, `workspace select <name>` and `workspace new <name>` succeed
with one warning: the workspace is ignored under live resource markers, the
estate is named, and separate environments need separate estate names. Plan and
apply run as the default workspace would, so a stock Atmos stack with
workspaces on (its default, one workspace per stack) needs only
`components.terraform.command: choudoufu`.

Records are not keyed by workspace, deliberately: the estate name is the unit
of ownership and the `tofu-estate` marker on each resource, so a workspace key
would split one estate's records from the markers that are the authority.
`workspace list` shows `default` plus the name a tool selected, `workspace show`
returns what was selected, and no per-workspace state file or directory is
created. `terraform.workspace` evaluates to `default` in a live run.

Two stacks that point at the same estate name share its records and its marked
resources. That is a warning, not a silent share: an apply under a non-default
workspace adds the workspace to a small registry beside the estate's hint
(`tofu-hints/<estate>/workspaces`, in the record store), and a plan or apply
under a different workspace then warns, naming both. The registry is a notice
and never authority, and a run with no record store has none to read. A stack
and a second stack that differ only by directory, with no workspace selected,
are not detected.
