# Recover an estate

The machine that applied is gone, or the record store is, or both, and there
are live resources on the other side of it. This page is the order to do
things in, and the inventory of what does not come back.

Two claims already demonstrate the recovery, executable, against a real
emulator, each with a `BREAK=1` arm that proves the assertion is
load-bearing. Run them rather than reading a description of them:

| Claim | What it shows | Command |
|---|---|---|
| [Claim 5: Recovery is a re-run, never surgery](smoke/claims/recovery-is-a-rerun.md) | An apply that crashed after a create, and a working copy with every local file deleted. Both end in a clean re-run. | `just smoke recovery-is-a-rerun` |
| [Claim 5 on AWS, step 7 and `BREAK_EARLY_RECORD=1`](smoke/claims/recovery-is-a-rerun.md#on-aws) | The local state file gone and the record intact recovers; the record missing produces a named duplicate, never a silent bind. Claim 17's own scenario was dropped as a duplicate of this one. | `just smoke a-killed-apply-hides-nothing` |

Everything below is the part neither claim supplies: what to do, in order,
and what the damage is when it is not recoverable.

## First, work out what you actually lost

The three artifacts fail differently and only one of them is serious.

**The local state file** (`choudoufu-cache.tfstate` under the data directory)
holds no ownership. A default plan reads the live system and is the same
without it. A `-refresh=false` plan reads what it would have served from the
file. Claim 5's step 3 deletes it along with the whole `.terraform`
directory and the next plan is `No changes.`

**The markers** are the ownership record, and they are on the live objects
themselves. Losing your local machine does not touch them. Losing them means
somebody untagged your resources, which is a different problem than this page
and is covered by
[the ownership policy matrix](OWNERSHIP-POLICY.md).

**The record store** is the one with no recovery path. It holds the values of
resources that have no cloud object at all, and for a narrow slice of AWS
types it holds the only copy of an identity. That is the rest of this page.
Where those records are kept changes how likely you are to get them back and
changes nothing about the inventory below. [Where things are
stored](STORAGE.md) has
the backends. A bucket is the one store where a deleted record has an undo:
the store refuses a bucket without versioning, so every deleted record is
still there as a noncurrent version until the lifecycle rule expires it.

**When a record is written.** A record-backed or record-carried instance's
record is written the moment that instance's apply step returns, and a
destroyed instance's record is removed the same way (#1944). Every other
record, and anything the instance's own write leaves out (the residue a
provider has to be asked about), is written once the whole apply is over. So
an apply killed partway leaves a record for every record-held instance that
had returned: the next plan binds the access key or attachment it created
and keeps the password it generated, and the re-run neither duplicates nor
regenerates them. What a kill can still lose is an instance in flight when
it lands, whose create reached the cloud and whose step had not returned. A
kill also loses the residue of every instance whose step had returned, since
finding residue takes two provider Reads that only the final pass makes. The
re-run's plan then cannot compare those arguments: it reads them as unknown
or proposes one update to the instance, and that apply's final pass writes
the residue (#1953). [Claim 5](smoke/claims/recovery-is-a-rerun.md) measures
both sides: `a-killed-apply-hides-nothing` kills an apply after a
record-carried inline policy, a `random_password` and a `terraform_data`
have returned, and its `BREAK_EARLY_RECORD=1` arm, a binary that writes no
record until the walk is over, duplicates the policy and regenerates the
password.

**The marker window.** Two declarable types, `aws_route53_zone` and
`aws_route53_health_check`, cannot take tags in their create call: their
CloudFormation counterparts read `tag_on_create: false` in
`live/registry.json`, so the markers are written through the Tagging API
only once the create returns (#1084). For a zone that return comes after the
provider has waited for Route 53 to report the change `INSYNC`, 15.0s on
floci; for a health check it is a few round trips. An apply killed in that
window leaves a zone or health check with no markers and no record. The next
plan proposes creating it again, and the re-run creates a second one beside
the orphan. When the orphan is the only unowned object of its type, the
plan's `[POSSIBLE DUPLICATE]` warning names it and says that a killed apply
can leave exactly this object, though the check cannot tell it apart from
any other unowned one. Recover by running the adopt command the warning
prints, which writes the two tags, then plan again; the plan binds it and
proposes no create. If the re-run has already applied, delete the unmarked
one by hand, as Claim 5's step 6 does. With two or more unowned objects of
the type the warning stays silent, and `choudoufu plan -filter unowned`
lists them for you to choose from. Attributing the orphan to the killed run
(an intent record plus CloudTrail) is deferred to #1119 (#2009).

## "Cannot carry a marker" is not the same as "needs a record"

Worth separating before the numbers, because conflating the two badly
overstates the damage. A type's tag surface decides where a marker could be
written. It does not decide how the identity is recovered, and those are
different questions with different answers.

Every untaggable type comes back one of a few ways, and none of them is
"read it out of a record". How many types take each way, on AWS and on GCP,
is the generated table in [`live/READINESS.md`](READINESS.md) ("How each
type comes back"), rendered by `tools/readiness-gen` from the same data as
the readiness tiers, so its figures cannot drift from them (#696, #2134):

| How it comes back | What it means |
|---|---|
| server-minted | The API mints its identity and there is nothing to carry a marker; the markerless veto, held by a record where a record store can hold the identity |
| unbindable | The cloud can list them, but nothing pairs a listing with a declaration |
| client-named | The configuration names it, so the name re-derives every run |
| parent-derived | Composed from parents that are themselves identified |
| account-derived (AWS) or project-derived (GCP) | One per account, region or project; the scope is the identity |
| unique-name | The name is unique by construction |

The bottom four need no carrier at all: their identity re-derives from the
declaration on every plan, with nothing stored anywhere. They are the
declaration-carried tier. `aws_iam_group_policy_attachment` is the shape -
untaggable, with nowhere to hang a marker, and fully identified as `{group}`
`/` `{policy_arn}`, the two parents it attaches. Untaggable cloud resources
are overwhelmingly derivable.

The record store's own population is the other thing entirely: resources with
no cloud object at all. The overlap - a live object exists, and a record is the
only copy of which one it is - is the record-carried tier, counted in the
same generated table. That overlap is what the rest of this page is about, and it
is the small part of untaggability, not the shape of it.

## What comes back from the live cloud alone

Most of an estate does. Derived from `live/readiness.json`, last committed at
commit `0182aea761` against provider `hashicorp/aws` `6.59.0`: of the 1,699
provider resource types this fork classifies, 1,225 recover their identity
with no record, no local state file and no memory of a prior run.

| Tier | Types | In-contract | How it recovers |
|---|---|---|---|
| marker-carried | 846 | 682 | The `tofu-address` tag on the object is the identity. The sweep reads it back. |
| declaration-carried | 379 | 341 | Recomputed from the configuration plus the parent's live identity, every run. |

`in-contract` is the column that means usable today; the rest is ordinary
admission debt. [The resource tier
lookup](https://intentius.io/choudoufu/docs/use/resource-tiers/) has the per-type table and
the definitions, including the caveat that matters most here: a
declaration-carried instance derived from a parent is only as recoverable as
that parent.

Those tiers are measured on `hashicorp/aws`. On another provider family a
markerless type's configured identity is not enough on its own any more:
see "Markerless objects outside AWS" below.

## What does not come back

Three populations, and they are not the same kind of loss.

### Resources with no cloud object at all

`random_pet`, `random_password`, `null_resource`, `terraform_data`,
`time_sleep`, the `tls_*` family. There is nothing live to find, because
nothing was ever created. The record was the object. Lose it and the value
regenerates on the next apply, the same way it would if you deleted these
from a stock state file.

The tombstone and deposed seeds live here too, and they are what make a crash
between a destroy and a create recoverable. Losing them costs that
recoverability, silently, until the next crash.

### A removed block of an untaggable type, record lost

A type with no marker surface (an untaggable AWS type, or a GCP type with
no labels map such as `google_compute_subnetwork`) is declaration-carried:
its identity is recomputed from configuration, and nothing lists it by
marker. Remove its block and the plan destroys it from its record. Lose that
record first, and nothing left in the run knows the object or its type: the
configuration no longer declares it, the record is gone, and no sweep can
see it. The object is left in place, never destroyed by a guess.

What the plan does report is the gap itself. Every unlabelled type the
configuration still declares appears under "Not swept for removal" as
`TYPE_NOT_TAGGABLE`, on AWS and on GCP alike (GitHub issue #2119, D3). That
list is the reminder that removals of those types ride on the records.

The recovery is step 2 below: restore the record's noncurrent version, then
plan, and the destroy comes back. Without a restore, find the object with
the cloud's own console or CLI and delete it by hand.

### The 96 in-contract record-carried AWS types

These do have a live object. It carries no tag, and its identity is minted by
the server rather than written by your configuration, so the record was the
only place the pairing was ever held. Grouped by what breaks, at commit
`0182aea761`:

| Shape | n | Example |
|---|---|---|
| attachment / association | 30 | `aws_efs_mount_target` |
| account or region singleton | 15 | `aws_securityhub_account` |
| WAF Classic | 12 | `aws_waf_ipset` |
| immutable versioned artifact | 9 | `aws_lambda_layer_version` |
| CloudFront sub-object | 7 | `aws_cloudfront_origin_access_control` |
| **server-minted credential** | **5** | **`aws_iam_access_key`** |
| other | 18 | `aws_kms_custom_key_store` |

For the 45 attachments and singletons, AWS enforces uniqueness, so the
duplicate create Claim 3 promises will mostly fail loudly at apply rather than
silently double something. That is the benign half. It is inference from the
AWS APIs rather than something measured here, and "fails loudly" is not the
same as "recovers" - see the honest edge at the end of this page for what you
can actually do about it.

The dangerous subset is where the duplicate succeeds.

### Markerless objects outside AWS

Since the maintainer's ruling of 2026-10-20, a declared instance whose type
has no marker surface and which has no record is not owned, even when an
object is live at the identity its configuration computes. Before it, a
lost record store cost such an instance nothing: the plan re-derived the
identity and adopted whatever was there, which is also how an object
somebody else made at that name, or one a destroy left in place, was
silently taken over.

Now a lost record store leaves every such instance of a provider family
other than AWS out of the prior state. The plan warns `Unrecorded live
object at a declared identity` for each one and proposes creating it. Where
the create is idempotent, enabling a `google_project_service` that is
already enabled, applying it is harmless and the apply writes the record
back. Where the identity is unique, a `google_compute_firewall` name, the
apply fails at the provider while the old object holds it; a family that
knows its creates collide stops the plan at
`Unlabelled live object holds the declared name` instead, and none does
today (`live/SUBSTRATES.md`).

AWS is unchanged. Its untaggable types are attachments and associations
whose ownership is their tagged parents', so they still re-derive and bind
with no record, and the Kubernetes patch types judged by field manager are
unchanged too.

To take the objects back after checking they are yours: restore the store
(step 2 below), or run `live-import` against a state file that holds them
(step 5), or set `policy { declared_untagged = "adopt" }` in the live block
for one plan and apply, which admits them and records them, then remove it.

### `aws_iam_access_key`, worked

Lose the record store on an estate that declares one, and three things happen
together:

1. **The secret is gone for good.** IAM returns a secret access key exactly
   once, at create. Nothing can reproduce it. Consumers holding it keep
   working, which is why you may not notice.
2. **The plan proposes a create, and it succeeds.** No uniqueness constraint
   refuses a second key for a user.
3. **The original key stays live and valid.** A working AWS credential that
   nothing manages, nothing rotates, and no plan will ever propose destroying,
   because nothing knows it exists.

There is a hard edge that stops this being merely untidy. **IAM allows two
access keys per user**, and the common rotation setup already uses both: one
active, one mid-rotation. In that case the create fails *and* you are left
holding an unmanaged credential, with no way to tell which of the two live
keys was the managed one except by hand.

An orphaned credential is a security finding. Treat a record-store loss on an
estate declaring `aws_iam_access_key` as an incident, audit the user's keys
against what the configuration expects, and deactivate what you cannot
account for.

## What the damage cannot be, and what it can

The reassuring half first, because it is real and it bounds everything above.

**A lost record can never produce a wrong marker.** An identity-bearing
argument is evaluated through `internal/live/staticeval`, whose `Allowed`
predicate admits exactly five traversal roots: `var`, `local`, `path`,
`terraform` and `tofu`. A value that came out of the record store is not one
of them, so it is never folded into a marker. Where the identity cannot be
rendered, the instance is omitted with a named reason and the plan proposes a
create. A duplicate is the failure mode; a marker pointing at somebody else's
object is not.

**A record-backed value can still be a component of another resource's
identity**, and this page says so because two other pages on this site used to
say the opposite. `name = "svc-${random_pet.suffix.id}"` is the ordinary shape.
The corpus estates have it: `corpus-eks-basic`'s cluster takes its name from
`random_string.suffix`, and `terraform-aws-dynamodb-table`'s table is
`"my-table-${random_pet.this.id}"`. Identity resolution does not refuse it. It
handles the reference structurally, and the child resolves as *parent-derived*
with the pet's attribute as a part of its formula.

The consequence is the one to plan around. Lose that record, and the pet is
proposed for create with a fresh value, so every resource named after it is
proposed for create too, under a name no live object has. `renderFormula`
checks that every formula parent is present before rendering anything and
omits the child as `PARENT_UNAVAILABLE` rather than guessing, so nothing is
mis-bound - but nothing rescues it either. Per-instance marker binding runs
only for instances whose identity is server-assigned; a parent-derived
instance is bound by its formula, so its own `tofu-address` tag does not bring
it back.

The live objects are not endangered by this. The sweep still records those
addresses as declared, so their tagged objects are never read as orphans and
never proposed for destruction. They are simply left behind, alongside a
second set the apply would create.

The adoption ledger is where this becomes visible: `choudoufu plan
-adoption-only` prints these instances as **waits on parent**. Read it before
you apply anything.

## A removed block of an untaggable type, record lost

An untaggable resource carries no marker, so no sweep can find it. While the
estate's record of it survives, removing its block still plans the destroy:
the record leg reads the identity back and the plan proposes it like any
other removal (#2119). With the record lost as well, nothing tells a run the
resource was ever the estate's, and it is left running unowned. There is no
per-run warning for this, since it would fire on nearly every estate; each
plan counts the declared untaggable types under `Not swept for removal` as
`TYPE_NOT_TAGGABLE`, and `-verbose` names them.

The recovery is the record's previous version, restored before the next
plan:

- AWS: the `s3` store's noncurrent version of the record object (step 2
  below).
- Azure: the `azurerm` store requires blob versioning, so the deleted or
  overwritten record blob is still a previous version. List it with
  `az storage blob list --include v --prefix <record key>` and copy it back
  over the current blob with `az storage blob copy start` from the
  `?versionid=` URL, or promote it under the blob's Versions tab in the
  portal.

## The procedure

**1. Change nothing by hand.** No state surgery, no editing records, no
deleting the tags on live objects to "start clean". The markers are the
ownership record and they are the thing that still works.

**2. Restore the record store if you can.** choudoufu reads and writes keys and
keeps no second copy, so whether a restore exists is a property of the backend
and of the durability you put under it. On `s3` the deleted objects have noncurrent
versions, because the store refuses a bucket without versioning, and this is
the whole recovery. On `gcs` it is the same: the store refuses a bucket
without object versioning and a lifecycle rule that expires noncurrent
versions only, so a deleted record is a noncurrent generation to restore. It takes `s3:ListBucketVersions` and
`s3:DeleteObjectVersion`, which the estate's own role does not have
([What a recovery needs](https://intentius.io/choudoufu/docs/use/bucket/#what-a-recovery-needs)). Check before
doing anything else: restoring is strictly better than every option below it,
and it makes the rest of this page moot.

**3. `init`, then plan for the report rather than for the diff.**

```
choudoufu init
choudoufu plan -adoption-only
```

The adoption ledger answers only "which live resource does each declared
instance bind to", and it fits on a screen. The full plan's own resource diff
is the wrong instrument here: it tells you what would change, not why an
instance failed to bind.

**4. Read the classes, not the count.** Each declared instance lands in one:

| Class | What it means | What to do |
|---|---|---|
| `already marked` | The estate's markers are on the live resource. | Nothing. This is the recovered majority. |
| `adoptable now` | A live resource sits at the declared identity, carrying no marker. | Run the tag write the ledger prints. |
| `waits on parent` | A parent it derives from did not resolve. | Fix the parent first; see the section above. |
| `no path` | Needs a marker and no live resource was offered. | The record-carried case. Steps 5 and 6. |
| `in the way` | A live resource holds the identity and is not this run's to claim. | Stop. Another estate owns it. |
| `nothing live` | Nothing was found; an apply creates it. | Correct if the resource genuinely does not exist. Check that it does not. |

**5. Seed what you can from a stock state file.** If a `terraform.tfstate`
still exists that holds these instances - an old backup, a copy from before
the migration, a colleague's working copy - then
[`choudoufu live-import`](https://intentius.io/choudoufu/docs/use/migrate/) reads it, and it
is one of the two ways the fork writes a record outside an apply. Do this
before anything else in this step.

Without a stock state file, a pairs file does the same for each resource you
can name: its address and the id its provider imports it by.
`choudoufu live-import -ids=pairs.jsonl` imports and reads each one, and a
pair that passes the whole write gate (the address is declared, the object's
markers allow it, its identity matches the configuration where the
configuration gives one, and the root plans with no create, destroy or
replace) seeds the record under `-approve`, through the same writer the
state-file path uses. The dry run lists every record it would write, with the
store and key. A store that already holds a different record there refuses the
pair with both values and writes nothing. See [the pairs
file](MIGRATE.md#when-the-state-cannot-be-read-a-pairs-file).

**6. Plan again, and read the reason on anything still unbound.** Re-run step
3. What remains is the honest edge.

## The honest edge

With no record, no stock state file to seed from and no pair naming it, a
record-carried instance has no way back today. It is worth being exact about why, because the obvious
remedy looks available and is not.

**`choudoufu import` is refused under a live block**, with its own message
("Import is not available under live resource markers"). It writes into a state
file that would carry ownership, and here ownership is on the resource. The
message directs you to adopt the resource by stamping its markers instead -
which is the right answer for most types and no answer at all for this one,
because a record-carried type has no `tags` argument to stamp.

**And nothing else writes a record outside an apply.**
`projection.SeedLocatedForInstance` has exactly two callers, both in
`internal/live/liveimport/stamp.go`, which the state-file migration and the
pairs file share. That is why step 5 is worth trying and why it stops where
it does: each needs the object named, by a state file or by a pair.

So the record stays absent, and the next plan takes the branch in
`internal/live/projection/build.go` that reads:

```
No persisted record exists yet for <address>, so this resource has not been
created yet. The plan will propose creating it.
```

The mechanism underneath is worth knowing, because it means the answer is
stable rather than intermittent: the run cache loads the estate's whole record
namespace in bulk, so a key inside that namespace that is not in the snapshot
is answered "does not exist" directly, with no backend round trip. There is no
retry that produces a different result.

That is where recovery stops. Issue
[#1323](https://github.com/INTENTIUS/choudoufu/issues/1323) is the open design
for a re-seed, and it notes the thing that makes the gap frustrating rather
than fundamental: every one of the 96 types is importable as far as the
provider is concerned (`facts.not_importable` is false for all of them at
commit `0182aea761`). The identity is derivable, and a pair that names the
object writes it down (step 5). Without a pair, nothing does.

Until that lands, the options are: restore the store, accept the duplicate
create and clean up the original by hand, or remove the block from the
configuration and manage the object outside the estate. For
`aws_iam_access_key` specifically, re-read the worked example above before
choosing the second one.

One protection that does *not* extend here, so you do not count on it:
`strict { no_source_create = "refuse" }` is the default, and it refuses an
instance with no record, no live marker and no derivable identity - but its
own condition excludes record-backed rows. It protects a config-identified
type whose derivation failed. It does not protect this slice.

## What a machine checks, and what a human last checked

This page tells you to trust these behaviours in an emergency, so it should
say who verified them.

None of the scenarios under `live/smoke/scenarios/` run in CI, **including
both recovery claims on this page**; they are hand-run. Nothing schedules
them. They passed when somebody last typed
`just smoke <name>`, and the claim pages record the result rather than a date.

So: run them yourself. Both take about two minutes against the emulator, need
no AWS account, and the `BREAK=1` arm is what tells you the assertion is still
load-bearing rather than passing vacuously.

The two findings in "What the damage cannot be" were read out of the code
rather than measured on a running estate. No scenario covers a record-store
loss underneath a parent-derived child today; that gap is worth a claim of its
own and does not have one.

## Related

- [Where things are stored](STORAGE.md) - what the
  record store holds, per-backend, and who can read it
- [What you set up by hand](https://intentius.io/choudoufu/docs/use/setup/) - what has to
  exist before the first plan
- [Resource tier lookup](https://intentius.io/choudoufu/docs/use/resource-tiers/) - your own
  types, one by one
- [Migrate an existing estate](https://intentius.io/choudoufu/docs/use/migrate/) - the path
  in from a stock state file, which is also the path back if you still have one
