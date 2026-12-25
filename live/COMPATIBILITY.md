# Compatibility reference

What choudoufu admits and refuses: the provider and resource types, how a
configuration must be written, and how it may be run.

This is the enumerated list. For why static evaluability is the rule behind
most of it, see [Identity](https://intentius.io/choudoufu/docs/model/identity/). To check
your own configuration against this list, see [How to check a configuration
before migrating](https://intentius.io/choudoufu/docs/use/check-a-config/).

**Layout.** This page is substrate-neutral: every section below covers
every substrate live markers support, with a note where a substrate
differs. `live/kubernetes/COMPATIBILITY.md`, `live/azure/COMPATIBILITY.md`
and `live/gcp/COMPATIBILITY.md` cover the same sections for Kubernetes,
Azure and GCP alone, including the ones where the answer is that the
substrate does not share the concern (ruled on
[#1602](https://github.com/INTENTIUS/choudoufu/issues/1602)).

## Your provider

The admission table, the marker carrier, the estate sweep and the governance
grant are all built for AWS. A resource from another provider is not refused
on sight, though, and the page used to say it was. What decides is whether
the type's identity can be derived from your configuration:

- A type whose provider publishes an identity schema that resolves from
  configuration is admitted through the schema fallback
  ([#243](https://github.com/INTENTIUS/choudoufu/issues/243)).
- Every `google_*` and `google-beta` type with a settable `labels` map and
  the computed `effective_labels` beside it carries its marker as labels
  ([#1119](https://github.com/INTENTIUS/choudoufu/issues/1119), ruled on
  [#1121](https://github.com/INTENTIUS/choudoufu/issues/1121)): 297 of
  hashicorp/google 8.6.0's types. GCP is a substrate in its own right: the
  marker is `tofu-estate`, an encoded `tofu-address` and, where AWS would
  write one, `tofu-slot`, all written on the create; the estate sweep is a
  Cloud Asset Inventory search by the estate label; and the fence is the
  project. The [GCP hub](https://intentius.io/choudoufu/gcp/) says what is
  proven and what is refused by name. A `google_*` resource's `tags`
  argument, where a type has one, is never a marker surface.
- Every `kubernetes_*` type whose schema carries object metadata resolves
  from `metadata.namespace` and `metadata.name` through one rule
  ([#1064](https://github.com/INTENTIUS/choudoufu/issues/1064); the four
  types that had ratified rows first,
  [#326](https://github.com/INTENTIUS/choudoufu/issues/326), keep them as
  a check on it), and `kubernetes_manifest`, so every custom resource,
  resolves from the natural key inside its manifest
  ([#1079](https://github.com/INTENTIUS/choudoufu/issues/1079)). They
  plan, and Kubernetes is a substrate in its own right: the marker is one
  `tofu-estate` label written on the create, the estate sweep lists every
  kind the cluster serves by that label and proposes removing an object
  whose block is gone, and one admission policy fences every write by it.
  The [Kubernetes hub](https://intentius.io/choudoufu/kubernetes/) says what is proven
  on a real cluster and what is refused by name;
  [#1016](https://github.com/INTENTIUS/choudoufu/issues/1016) is the
  ruling behind it.
- hashicorp/azurerm and azure/azapi are one Azure family
  ([#1120](https://github.com/INTENTIUS/choudoufu/issues/1120), ruled on
  [#1122](https://github.com/INTENTIUS/choudoufu/issues/1122)), built
  against azurerm 5.10.0 and azapi 2.13.0. An azurerm type binds by the ARM
  id template generated from azurerm's own id parsers, or by its identity
  schema; an `azapi_resource` binds by `type`, `parent_id` and `name`. The
  marker is the AWS tag pair in the `tags` argument both providers accept,
  read case-insensitively. The sweep is Azure Resource Graph, and the fence
  is resource-group RBAC plus Azure Policy on the tag. None of it has run
  against an emulator or a subscription yet: the
  [Azure hub](https://intentius.io/choudoufu/azure/) says what is built and
  what each claim is waiting on.
- A type whose provider publishes no identity at all, `github_*` and
  `fastly_*` among them
  ([#223](https://github.com/INTENTIUS/choudoufu/issues/223)), is refused
  as `unadmitted-type`. A root made only of such resources is blocked as a
  whole, and a mixed estate is reported root by root.

Azure ([#1120](https://github.com/INTENTIUS/choudoufu/issues/1120)) and GCP
([#1119](https://github.com/INTENTIUS/choudoufu/issues/1119)) each have
their own admission rule, marker carrier and emulator lane;
`live/azure/COMPATIBILITY.md` and `live/gcp/COMPATIBILITY.md` have the
detail.

## Your resource types

A type is admitted when its identity recovers from the live system, through the
admission table, the provider's own identity schema, or the way your
configuration names it.

Common types are largely covered. The connective tissue that long was not,
`aws_ecs_service`, `aws_lambda_permission`, `aws_cloudwatch_event_rule` and
`aws_cloudwatch_event_target`, carries full table rows since the 2026-08-15
ratification batch. API Gateway assembly is the named gap.
`aws_api_gateway_deployment` and `aws_api_gateway_resource` reach none of the
three admission paths.

`live/LIMITATIONS.md` carries the per-type detail.

### Readiness tiers

Beyond admission, `the tier definitions (#417)` names
four tiers by what recovers a type's identity when the record store, the
state file, or the tool itself is gone. Three tiers name the carrier
(marker-carried, declaration-carried, record-carried); the fourth is excluded
by design. `live/readiness.json` assigns every
provider type exactly one tier and one of six statuses; the table below is
generated from it. `live/COVERAGE.md` carries the same table with more
context, and [Resource tier lookup](https://intentius.io/choudoufu/docs/use/resource-tiers/) carries it broken out per type, in customer language, with a reason for
anything short of in-contract.

One reading trap before the table. The record-carried row counts two
populations: the types the record-located mechanism actually covers, and a
larger set of untaggable types with no admission row yet that the classifier
lands there by elimination. They differ threefold, and [Resource tier
lookup](https://intentius.io/choudoufu/docs/use/resource-tiers/) separates them.

The tier table is generated from `live/readiness.json` and rendered at
https://intentius.io/choudoufu/docs/use/resource-tiers/.

Since [#1600](https://github.com/INTENTIUS/choudoufu/issues/1600),
`live/readiness.json` carries a `kubernetes` block too: the four ratified
Kubernetes types are `marker-carried`, status `in-contract` -
`metadata.labels` is this substrate's marker, the role `tags` plays here.
`live/kubernetes/COMPATIBILITY.md`'s "Readiness tiers" has what the table
does and does not cover for this substrate.

It carries an `azure` block as well, rendered in `live/READINESS.md`'s Azure
section: azurerm 5.10.0's 1,106 types and the 3,397 ARM types azapi 2.13.0
can declare, tiered by the AWS rule. `live/azure/COMPATIBILITY.md`'s
"Readiness tiers" has the counts.

**GCP.** The labelled types are marker-carried. The network skeleton
(networks, subnetworks, firewalls, routes, routers, service accounts,
custom roles and the rest of the types with no `labels` map) is
declaration-carried: its identity is recomputed from the configuration's
`name`, `project` and location, and no stock argument can carry a marker on
it. An unlabelled type whose identity the server mints is record-carried:
its record holds the identity, as on AWS, and the markerless veto refuses
it only where no record store exists. `live/gcp/COMPATIBILITY.md`'s
"Readiness tiers" has what that tier costs the sweep.

## How your configuration is written

This is the group that catches people. Every row below is a different way of
asking an address or an identity to resolve before a provider can answer it;
[Identity](https://intentius.io/choudoufu/docs/model/identity/) states the rule in full.

### Expansion

`count` and `for_each` are expanded before anything is read, so that a marker
exists for every instance. That does not mean the values have to be written
in the configuration text. Two phases run in front of resolution and both
feed it:

- **Data sources are read first** ([#179](https://github.com/INTENTIUS/choudoufu/issues/179)),
  so `count = length(data.aws_availability_zones.all.names)` and
  `for_each = toset(data.aws_subnets.x.ids)` both expand normally. The phase
  calls a provider on purpose, ahead of resolution, precisely so that they
  can. What is refused is a data source that *cannot* be read that early.
- **A sibling's own keys carry across.** `for_each = aws_subnet.this` borrows
  that resource's expansion and `count = length(aws_eip.pool)` borrows its
  cardinality, neither needing a single live ID. Where a run has already
  resolved and discovered once, a second pass can also answer a `count` or
  `for_each` that reads a genuinely computed attribute of a sibling
  ([#187](https://github.com/INTENTIUS/choudoufu/issues/187)).

| Written like this | Why it stops |
|---|---|
| `for_each = module.net.subnet_ids`, and `count = length(module.net.subnet_ids)` | a module output is evaluable in an identity argument but not in an expansion. The expansion pass refuses it as "Module output not supported in static context" even when the output is a literal |
| `for_each = { for s in aws_subnet.app : s.id => s }` | the key clause reads the iteration variable, so the key is a live ID rather than one of the parent's own keys. A comprehension whose key clause does not read the value variable expands from the parent's keys |
| `for_each` over a `count`-expanded resource | `count` produces a tuple, and stock OpenTofu rejects a tuple as a `for_each` argument too |
| `count.index` in an identity-bearing argument, where two indices render the same value | both instances resolve to one live identity, so one marker is written over the other |
| a data source that cannot be read before the plan | it depends on a managed resource, names one in `depends_on`, has a non-static argument, or its provider cannot be configured pre-plan |

That last-but-one row is much narrower than it once was. `count.index` in an
ordinary tag, description or other non-identity argument is not refused at
all, and in an identity-bearing argument the test is collision rather than
indexing: `"name-${count.index}"`, `100 + count.index`,
`format("web-%d", count.index)` and `var.zones[count.index]` over distinct
zones are all admitted, and `count.index % 3` is admitted at `count = 3` and
refused at `count = 5`. `live/LIMITATIONS.md`'s `count-index-in-tag` entry
carries the full rule.

### `for_each` keys

An instance key becomes part of the `tofu-address` marker, so it must survive
being written to a tag and read back. Since
[#210](https://github.com/INTENTIUS/choudoufu/issues/210) that boundary is
wide: **every printable rune is permitted except six**. A key outside the raw
AWS tag-value character set is escaped into the marker rather than refused,
so dotted keys and CIDR blocks work. `alice.smith`, `2001:db8::/64`,
`eu-west-1a`, `eu/west` and `at@sign` are all ordinary keys.

Letters, digits, space and <!-- markerkey:extras -->`+` `-` `=` `.` `_` `:` `/` `@`<!-- /markerkey:extras -->
need no escaping, with one wrinkle: `+` is the escape introducer, so a
literal `+` is doubled inside the marker. It round-trips, and no key is
refused for containing one.

The six exclusions are <!-- markerkey:excluded -->`"` `\` `$` `%` `[` `]`<!-- /markerkey:excluded -->,
each colliding with an escaping rule this fork does not own:

| Rune | Why |
|---|---|
| `"` and `\` | `addrs`' `toHCLQuotedString` backslash-escapes them when OpenTofu renders a key into the declared side of an address comparison, so the key would decode differently on each side |
| `$` and `%` | the same function doubles either one when it immediately precedes `{`, a transformation with no per-rune inverse |
| `[` and `]` | `markers`' `EscapeAddress` scans for them to find an instance key's boundaries, before any key-level escaping runs, so a raw bracket corrupts the scan itself |

An empty key is refused too. An escaped address ending in a bare `:` does not
parse back as a marker.

One case is narrower. When the `for_each` expression itself is rooted at a
data source or another resource - anything known only once the cloud has been
read - the stamping pass cannot build the per-key escape table, so the key
set narrows back to the unescaped one: letters, digits, space and
<!-- markerkey:extras -->`+` `-` `=` `.` `_` `:` `/` `@`<!-- /markerkey:extras -->
([#227](https://github.com/INTENTIUS/choudoufu/issues/227)).

The rule lives in `internal/live/markerkey`, and both enforcement points,
lint and the resolver, read it from there, so the two cannot drift.

Since [#1639](https://github.com/INTENTIUS/choudoufu/issues/1639)
(merged), a Kubernetes object carries its block address too, as the
`choudoufu.intentius.io/tofu-address` annotation beside the estate label
(`live/MARKERS.md`, "Kubernetes: one label"), escaped through this same
rule. An instance key becomes part of it exactly as it becomes part of
the AWS tag value; the one difference is that an annotation has no length
cap, so there is no continuation-key splitting.

On GCP the `tofu-address` label is a fixed-length hash of the address as
OpenTofu prints it (`live/MARKERS.md`, "The address label"), so a key is
never escaped into it and never makes it longer.

### Identity arguments

Where the name in configuration is the identity, that argument must resolve
before a provider is called. An expression containing **no managed-resource
reference** is statically evaluated - and that covers literals, string
templates, input variables, locals, functions, `path.*`,
`terraform.workspace`, module outputs, data-source results, and arbitrary
composition of those. All three of these resolve:

```hcl
name   = lower("${var.env}-app")   # pure functions are fine
name   = module.naming.prefix      # a module output is an expression written
                                   # in the child scope, and this resolver
                                   # can enter that scope and evaluate it
bucket = data.aws_s3_bucket.x.id   # read by the data-read phase before
                                   # resolution begins
```

An expression that **does** reference a managed resource takes one of two
routes instead. By default it is matched structurally: a bare traversal
becomes a reference to that parent's identity attribute, and a string
template becomes a sequence of literal and parent parts, which is what makes
`"${aws_route_table.main.id}_0.0.0.0/0"` expressible. After one
resolve-and-discover cycle, a later pass can also read a sibling's genuinely
computed attribute out of what the cloud holds, which is what admits
`aws_acm_certificate.cert.domain_validation_options`.

Some expression shapes still stop:

| Written like this | Why it stops |
|---|---|
| a managed-resource reference inside a function call or arithmetic, with no live value for it | structural matching handles traversals and templates, not computation over a value that does not exist yet |
| `bucket_prefix = "app-"` with no `bucket` | the identity argument is not set |
| `name = var.secret_name` where the variable is `sensitive` | identities appear in logs and plan output. Wrap the specific value in `nonsensitive(...)` where it is not genuinely secret |
| `name = "app-${uuid()}"` | `uuid()`, `timestamp()` and `bcrypt()` return a different value on every evaluation |
| reading `.arn` where the table expects `name` | that attribute is not part of the identity |

`internal/live/identity/refusals.go` registers every refusal this pass can
produce, each with a one-line description, and `TestRefusalsRegistered` fails
if a new one is added without describing it there. It is the list the code
enforces.

Kubernetes adds two stops of its own to this table -
`metadata.generate_name` and a missing `namespace` on a namespaced kind,
both refused rather than defaulted - plus a narrower version of the
"computed some other way" row for `kubernetes_manifest`.
`live/kubernetes/COMPATIBILITY.md`'s "Identity arguments" has the table.

Azure adds no stop of its own here. Its identity arguments are the block's
`name`, `resource_group_name` and parents, or an `azapi_resource`'s `type`,
`parent_id` and `name`, and the subscription comes from the provider
block's `subscription_id` the way an AWS region does, or from
`ARM_SUBSCRIPTION_ID` when the block sets none.
`live/azure/COMPATIBILITY.md`'s "Identity arguments" has the detail.

GCP adds no stops of its own to this table; `live/gcp/COMPATIBILITY.md`'s
"Identity arguments" says why.

## Your modules

A marker binds to a configuration address and stays correct as long as that
address stays stable. That one test decides which module forms work.

**A plain `module "app" {}` call** with neither `count` nor `for_each` is
traversed like the root module. A resource inside binds by its module-qualified
address, `module.app.aws_x.y` or `module.a.module.b.aws_x.y` at any depth.

**`for_each` on a module call** works when every key is evaluable from
configuration alone. A key you chose does not move when a sibling appears or
goes, so `module.app["prod"]` survives whatever happens to
`module.app["staging"]`. Keys follow the same marker-safe character and length
rules as a resource's own `for_each` key, because the key becomes part of every
address inside the module.

**`count` on a module call** is admitted when the count is statically
evaluable and any `count.index` in the call's own arguments is provably
injective - a bare `count.index`, a template such as `"n-${count.index}"`,
or an arithmetic offset -
([#195](https://github.com/INTENTIUS/choudoufu/issues/195)). Resolution
traverses each instance, and `module.app[0].aws_x.y` binds exactly as soundly
as `module.app.aws_x.y` does. Shrinking a `count` retires the highest index
and never renumbers a survivor, which is what makes the address stable.

Two shapes are still refused: a `count` this pass cannot evaluate at all, as
non-static, and a statically-evaluable `count` whose own arguments read
`count.index` in a shape this pass cannot prove injective - typically an
index into a sibling's count-expanded collection, such as
`var.names[count.index]`. Unlike the same shape inside a resource's own
body, a module call's own arguments are never rendered against real
instance values, so an index is refused here even when the values it would
render happen to differ; a module has no identity schema of its own to
narrow the check with, so any unprovable shape anywhere in the call's
arguments refuses it.

Stamping keeps up, and since
[#644](https://github.com/INTENTIUS/choudoufu/issues/644) it needs no
special case for a keyed call at all: markers are written per instance,
during the plan walk, from the instance's own address. `module.sites[0]`
and `module.sites[1]` carry their own addresses because they are two
instances with two addresses, not because anything rendered a template.

A resource inside a `for_each`'d module needs its own marker built by hand
from the module's own key; see [How to write markers inside a for_each'd
module](MARKERS.md#writing-the-marker-by-hand-inside-a-keyed-module).

### Crossing a module boundary

A marker carries the full module-qualified address, escaped into a tag value
per `live/MARKERS.md` (`[` becomes `:`; `]` and `"` are dropped).
`choudoufu live-mv` handles those like any root address. Flattening a module
into the root, moving a resource into a module, and renaming across two module
instances are ordinary renames. A step through a `count`-keyed module instance
is one too, since
[#317](https://github.com/INTENTIUS/choudoufu/issues/317) retired the premise
that a module `count` renumbers its survivors. What `live-mv` refuses is the
pair of addresses that describes no move: the same address twice, two
different resource types, and anything that is not a managed resource.

`choudoufu live-import` traverses every managed resource instance in the
whole state - root and child modules alike.
[#59](https://github.com/INTENTIUS/choudoufu/issues/59)'s module epic gave the
other walkers (identity, discovery, stamp, projection, mv) real traversal and
this one matches them, so a resource's `tofu-address` marker carries its full
module path exactly as an ordinary plan and apply would write it.

The one piece #59 left for later is provider aliasing that crosses a module
boundary. A module inheriting its caller's provider, the overwhelmingly common
case, is unaffected.

A Kubernetes object now carries its block address too, as an annotation
beside the estate label ([#1639](https://github.com/INTENTIUS/choudoufu/issues/1639)),
so `live-mv` rewrites it there the same way it rewrites the AWS tag,
with one gap: a cross-estate move of a `kubernetes_manifest` object is
still refused by name. See `live/kubernetes/COMPATIBILITY.md`'s "Crossing
a module boundary".

On GCP `live-mv` is refused by name ("live-mv cannot rewrite a GCP
resource's labels yet") until its label rewrite lands, and writes nothing.
A rename still works without it: the records follow the address, and the
next plan rewrites the `tofu-address` label as an ordinary in-place change.

## Your accounts and regions

An estate can span provider configurations. One `provider "aws"` block per
account or region, each with its own `assume_role`, resources pinned with the
`provider` meta-argument. Admitted, and proven end to end against the emulator.

One bound. Resources needing marker discovery must share a single provider
configuration. The line runs through how identity is recovered rather than
through which account a resource sits in.

**Client-named types span freely.** An S3 bucket, an IAM role, a log group.
Their identity is already in your code, so nothing goes looking for them and
any provider configuration can manage them.

**Server-assigned types share one.** A VPC, a subnet, a security group, a KMS
key. AWS assigns their identity and choudoufu recovers it by reading markers
back, so a list issued against the wrong account or region reports the estate
as missing rather than unreachable. Spanning configurations with these is
refused, naming the configurations involved.

Split the configuration so discovery-needing resources share one provider
configuration, and run them separately. `-target` does not help, because the
check runs over the whole configuration during discovery, before any target
filter applies.

This is where the mode stands today rather than a permanent boundary. The
multi-pass machinery already exists.

**Kubernetes.** Every Kubernetes type resolves its identity from the
block's own `metadata.namespace`/`metadata.name`, or a manifest's natural
key, in the ordinary case - no live list against the cluster needed. An
identity argument that cannot resolve at all can fall back to a live
match on the block's own address annotation since
[#1605](https://github.com/INTENTIUS/choudoufu/issues/1605), but that
fallback is a same-estate, same-sweep affair scoped to the one provider
configuration the block already uses, not a second cluster or context.
So nothing about a Kubernetes type demands sharing a provider
configuration with another one the way an AWS server-assigned type's
cross-configuration discovery does: one `provider "kubernetes" {}` per
cluster or context spans as freely as one `provider "aws"` per
client-named type does. A root mixing `aws_*` and `kubernetes_*`
resources is ordinary, each substrate's admission, marker and sweep
independent; `live/kubernetes/COMPATIBILITY.md`'s "Mixed estates" has the
EKS `aws-auth` ConfigMap case, where the interesting behavior actually
lives.

**Azure.** One provider block per subscription. Every Azure identity is
built from the block and the provider block's `subscription_id` (or
`ARM_SUBSCRIPTION_ID` when the block sets none), so in the
ordinary case no type needs discovery and the AWS bound on sharing one
configuration does not arise. The sweep runs one Resource Graph
query per subscription the estate's resources resolve to, with that
subscription's own provider block, and a declared id in a subscription no
provider block names is warned by name as an incomplete sweep.
`live/azure/COMPATIBILITY.md`'s "Your accounts and regions" has the AKS
node resource group case.

**GCP.** The project is the unit, because the fence is project-scoped
(`live/MARKERS.md`, "Granting a GCP estate"): one estate per project. Lint
warns (`gcp-multi-project`) when one estate's google resources resolve to more than one project,
since two estates in one project are not fenced from each other. The sweep
searches every project the estate's resources name, so an estate that does
span projects is still swept whole. One `provider "google"` per project or
region is ordinary, and a root mixing `aws_*`, `kubernetes_*` and `google_*`
resources keeps each substrate's admission, marker and sweep independent.

A module call's `providers` mapping is honoured, and used to be refused. Since
[#188](https://github.com/INTENTIUS/choudoufu/issues/188)
`internal/live/providerscope` walks every ancestor call's mapping, the same
resolution stock OpenTofu performs, and planning, discovery and the projection
all read a resource's provider configuration through it. So
`providers = { aws = aws.useast1 }` plans and applies against the account or
region it names. The one mapping still refused is the child-side
`configuration_aliases` shape, `providers = { aws.primary = aws }`, and only
when the root declares no configuration under that same alias name.

One consequence of spanning configurations remains. An adoption hint's
`--region` and
`--endpoint-url` can name the wrong region for a resource found under a
different configuration. The printed command is wrong, not the plan.
Check the region before pasting it.

## How you run it

An acceptable configuration can still be refused by how it is invoked.

- A `backend "s3" {}` or `cloud {}` block is refused. Markers on the
  resources are the record of ownership. A backend would make a state file a
  second record of ownership, and that is what the refusal exists to
  prevent. The state file a run writes is on the machine that ran
  (`choudoufu-cache.tfstate`), and ownership is never read from it.
- Any workspace other than `default` is refused, and so are `workspace new`
  and `workspace select`.
- `force-unlock` is refused, since there is no lock
  ([CONCURRENCY.md](CONCURRENCY.md)).
- Every `tofu state` subcommand is refused, including read-only `state list`
  and `state show`.
- Four commands are refused: `import`, `refresh`, `taint`, `untaint`.
- A saved plan works in the stock form, with one difference. `plan
  -out=FILE` writes stock's own plan file, and `apply FILE` **re-reads the
  live system and plans against it**, then compares that fresh plan with
  the one the file describes. If the resources, actions, live objects and
  planned values are the same, it applies without re-prompting, as stock
  does. If they differ it refuses with `The approved plan no longer matches
  the live system` and exits **3**, so a pipeline can route it back to
  review. The file is an approval: it is never prior state, and it is never
  consulted for ownership
  ([#878](https://github.com/INTENTIUS/choudoufu/issues/878)).
- `live-plan -estate=NAME -out` stays refused: that directory has no `live`
  block, so plain `apply` in it is an ordinary state-backed command.
- The `-json` and `-json-into` flags are refused.
- A `-refresh-only` run is refused: both sides of that comparison are the
  live system here, so there is nothing for it to do.
- Four more flags are refused: `-state`, `-state-out`, `-backup`,
  `-generate-config-out`.

`apply -destroy` (and `choudoufu destroy`) work. They remove every object
this estate owns, in one apply, the same way `apply` after deleting every
resource block already did - see
[#320](https://github.com/INTENTIUS/choudoufu/issues/320).

**Kubernetes.** The command-level refusals above are unchanged; what's
different is a plan reaching the cluster at all.
`live/kubernetes/COMPATIBILITY.md`'s "How you run it" has the
`kubernetes_manifest` dry-run and unserved-CRD-kind behavior. Its "Known
differences" section is now a fixed one: a `create_before_destroy` replace
that also renamed the object used to order destroy-then-create here
against AWS's create-then-destroy
([#1541](https://github.com/INTENTIUS/choudoufu/issues/1541)), and
[#1605](https://github.com/INTENTIUS/choudoufu/issues/1605)'s address
annotation fixed it: `day2_replace` now runs on the kind substrate and
creates first, the same order as AWS.

**Azure.** The command-level refusals are unchanged. What differs is an
unmarked object at a declared id: an ARM create is a PUT that would update
it in place, so the plan refuses it by name under `declared_untagged =
"refuse"` (the default), `"keep"` and `"report"`, and lint's
`policy-overwrite-at-key` refuses `"keep"` and `"report"` before any plan.
`"adopt"` and `"converge"` admit the object first and write the markers
onto it in the plan. An object at a declared id carrying another estate's
marker, or this estate's for another address, is refused too, under every
verb, where AWS and Kubernetes warn (#2135); AKS produces both shapes on
the resources a cluster is given.
`live/azure/COMPATIBILITY.md`'s "How you run it" has the rest.

**GCP.** The command-level refusals above are unchanged. A plan reaches
Cloud Asset Inventory once per project for the sweep, so the Cloud Asset
API has to be enabled there; where it is not, the plan carries the warning
"GCP sweep incomplete" and is otherwise correct, unless it declares a
server-named google instance only the search can find, which it then
refuses rather than plan a duplicate.
`live/gcp/COMPATIBILITY.md`'s "How you run it" has the index lag.

## Constructs this page used to refuse, and no longer does

This section was a list of six constructs refused outright. All six have
since been admitted, five of them conditionally, and the conditions are worth
reading because each one is met by an ordinary estate.

- **`provisioner "local-exec"`, `"remote-exec"` and `"file"`, and
  resource-level `connection` blocks.** Admitted since
  [#353](https://github.com/INTENTIUS/choudoufu/issues/353). Stock keeps one
  piece of memory about a provisioner, the tainted bit set when a create-time
  provisioner fails, and the estate's record store is where that bit lives
  here. A `live` block implies a record store, so this needs no extra
  declaration. Nothing about the provisioner's *content* is stored, exactly as
  stock stores nothing: changing a `local-exec`'s `command` between runs
  produces an empty plan either way.
- **`data "terraform_remote_state"`.** Read from its own backend before
  resolution needs it. Its own arguments (`backend`, `config`, `workspace`)
  must be statically evaluable, the same rule any data source's arguments
  draw, and the backend's reachability and credentials are treated as a fact
  about the run rather than about the configuration. The real limitation is
  staleness, not refusal: once a producer estate adopts markers it stops
  writing that state file, and a reader pointed at it keeps returning a
  snapshot frozen at migration time, with nothing on either side able to
  detect it. `live/OUTPUTS.md`'s cross-estate pattern is the answer to *that*.
- **`moved` blocks.** Admitted. Two shapes are refused, and both are ways the
  alias would be built wrong rather than untidiness: a source address the
  configuration still declares, which stock refuses too as "Moved object still
  exists", and a pair whose two ends name different resource types. An
  endpoint passing through a `count`-expanded module instance is admitted
  since [#330](https://github.com/INTENTIUS/choudoufu/issues/330), and so is
  one through a `count`-expanded resource.
- **`random_password`, `random_bytes` and the `tls_*` family.** Admitted under
  the default. This is a setting, not a ban: what remembers a generated secret
  on stock OpenTofu is the state file, in clear, and what remembers it here is
  the estate's record store. Under `strict { secrets = "store" }`, the
  default, they run the stock lifecycle. Under
  `strict { secrets = "refuse" }` they are refused, which is what that setting
  is for. The record store is not a secret manager, and an estate that must
  hold no secret material at all is the case the toggle exists to serve.
- **`local_file` and `local_sensitive_file`.** Both admitted, `local_file`
  outright and `local_sensitive_file` under the same `secrets` default as
  above. `local_file` keeps one rule the record-backed types do not: its
  `filename` names a real file on the machine that ran the apply, so two
  instances at distinct addresses can still collide on one path, and the
  `count.index` check keeps running over its arguments.
- **`module { count = ... }`.** Admitted when the count is statically
  evaluable and any `count.index` in the call's own arguments is provably
  injective; an unprovable shape, typically an index into a sibling's
  collection, is refused. See [Your modules](#your-modules) above.

One construct in the same family genuinely is refused, and it has its own
section below: a module call's child-side `providers` mapping,
`providers = { aws.primary = aws }`, where the root declares no configuration
under that alias name.

**Kubernetes.** None of the six is a Kubernetes-specific history; each is
an OpenTofu-level or non-provider-type construct, and this section applies
to a Kubernetes root unchanged. The substrate itself used to be refused
outright, before [#1016](https://github.com/INTENTIUS/choudoufu/issues/1016)'s
ruling and the [#1064](https://github.com/INTENTIUS/choudoufu/issues/1064)/
[#1079](https://github.com/INTENTIUS/choudoufu/issues/1079) admission
rules - see `live/kubernetes/COMPATIBILITY.md`'s own version of this
section.

**GCP.** The same: none of the six is GCP-specific, and the section applies
to a GCP root unchanged.

## Effects do work

`null_resource`, `terraform_data`, `time_*` and the `random_*` family are
admitted. They run the stock provider lifecycle exactly as upstream, against a
record in the estate's record store. An older refusal message called them
unsupported. They are not.

Nothing has to be turned on for that: a `live` block with no `record_store`
block of its own gets an implied local one, a `.tofu-records` directory beside
the module, the way stock implies a local state file. For the local store,
declaring an estate is the whole setup step. Name a `record_store` to put the
records somewhere a team shares instead, which is a bucket you create first.

```hcl
# estate.chdf.hcl
estate = "my-estate"

record_store "s3" {
  bucket = "my-records-bucket"
}
```

The label picks the backend, `local` or `s3`. [Where things are
stored](STORAGE.md) has the arguments, and
[What you set up by hand](https://intentius.io/choudoufu/docs/use/setup/) has the bucket.

`null_resource`, `terraform_data`, `time_*` and the `random_*` family carry
no substrate identity of their own, so a Kubernetes or GCP root gets the
same lifecycle described above.

## Two hazards that are now refusals

Both used to fail silently. Lint now refuses them with a message naming the
fix.

**`lifecycle { ignore_changes = [tags] }` would defeat ownership markers.** The
stamp pass adds `tofu-estate` and `tofu-address` to the resource's tags, and a
plan ignoring tag changes discards the markers before they are written. The
resource would never be marked, and the next plan would propose another one.
Lint refuses `ignore_changes = all`, `ignore_changes = [tags]`, and any entry
naming a marker key ([#103](https://github.com/INTENTIUS/choudoufu/issues/103)).
Ignoring a tag key of your own, such as `tags["Owner"]`, stays admitted.

**Kubernetes carries the same hazard on its own marker surface.** The
label and manifest carriers (`metadata.labels`,
`manifest.metadata.labels`) are where this substrate writes `tofu-estate`,
and until [#1645](https://github.com/INTENTIUS/choudoufu/issues/1645)
(merged) `checkIgnoreChanges` refused only the AWS `tags` surface: it
returned at its schema check for any type that is not `markers.Taggable`,
which is every Kubernetes type, so `ignore_changes = all`,
`ignore_changes = [metadata]`, `ignore_changes = [metadata[0].labels]` and
`ignore_changes = [metadata[0].labels["tofu-estate"]]` all passed lint
silently. Refused now, the same way and for the same reason as the AWS
case; `live/kubernetes/COMPATIBILITY.md`'s version of this section has the
manifest-surface equivalents. Ignoring a label key of your own stays
admitted, the same over-refusal guard `tags["Owner"]` has. Since
[#1740](https://github.com/INTENTIUS/choudoufu/issues/1740) the address
annotation beside the label is covered too, and index spellings of either
path (`metadata[0]["labels"]`) are refused as their dotted forms are.

**GCP carries it on `labels`.** `ignore_changes = all`,
`ignore_changes = [labels]`, `ignore_changes = [labels["tofu-estate"]]` and
`ignore_changes = [labels["tofu-address"]]` on a labelled `google_*` type
are refused the same way. Ignoring a label key of your own,
`labels["owner"]`, stays admitted.

A related gap closed the same month: the stateful un-migration guard
(issue #613) that refuses a state-backed plan dropping this fork's
ownership marker used to read only the AWS tags map. Since
[#1649](https://github.com/INTENTIUS/choudoufu/issues/1649) (merged) it
reads the Kubernetes label and manifest surfaces too, so a state-backed
plan that would strip `tofu-estate` off a live Kubernetes object is
refused the same way a stripped tag is.

On Azure the tags hazard is the AWS one, with the marker key matched
case-insensitively, since ARM tag keys are: `tags["Tofu-Estate"]` is
refused as `tags["tofu-estate"]` is
([#1120](https://github.com/INTENTIUS/choudoufu/issues/1120)).

**A module call's child-side `providers` mapping can name an alias nothing
resolves.** The refused shape is `configuration_aliases`,
`providers = { aws.primary = aws }`
([#104](https://github.com/INTENTIUS/choudoufu/issues/104)). The alias is
on the child side, and the root declares no configuration under that name
for the module's resources to resolve against, so the provider would be
configured from the environment alone. The parent-side shape,
`providers = { aws = aws.useast1 }`, is resolved and honoured
([#188](https://github.com/INTENTIUS/choudoufu/issues/188)).
`providers = { aws = aws }` is admitted, and so is `{ myaws = aws }`, where
only the child's local name differs. Root-level provider aliases work, and
a resource's own `provider =` argument is honoured.

A `provider` block inside a child module is a different question, and it is
admitted. [#70](https://github.com/INTENTIUS/choudoufu/issues/70) originally
refused every one of them, on the measurement that none of the ten
most-installed shared AWS modules declares one and that upstream calls the
pattern legacy. The corpus then found a real site using exactly that shape,
and since [#201](https://github.com/INTENTIUS/choudoufu/issues/201) the live backend
walks to a module's own provider block and honours it rather than falling
back to the root. The one shape the rule still names is a module-local
provider block reached through a call using `count`, `for_each`, `enabled` or `depends_on`.
OpenTofu's own configuration validation rejects it before lint ever runs in
this fork and in stock alike.

## Editors and linters

The `estate.chdf.hcl` sidecar exists for this concern
([#72](https://github.com/INTENTIUS/choudoufu/issues/72)). It holds the live
configuration in a file whose extension stock tooling never reads, so every
`.tf` file stays free of non-standard syntax and stock `terraform validate`,
`tflint` and editors keep passing.

The in-`terraform` `live` block is the form that costs you. Stock Terraform and
stock OpenTofu reject a configuration containing one.

```
Error: Unsupported block type

  on main.tf line 6, in terraform:
   6:   live {

Blocks of type "live" are not expected here.
```

Expected. `live` is this fork's addition to the `terraform` block schema and
nothing signals it to a tool that never heard of it. Any tool validating
against upstream's schema behaves the same way, `tflint` included, since it
decodes HCL through OpenTofu's own libraries. Tools that only tokenize HCL,
including most highlighters and formatters, are unaffected.

Teams keeping the in-block form have three options. Run `choudoufu validate`
in CI instead of stock `terraform validate`, keep the `live` block in a small
root module stock tooling never touches, or move its content into the sidecar,
which is one file and zero edited lines. Declaring both forms at once is an
error.

For how the type and refusal counts on this page are measured, and what not
to read into them, see [How the compatibility numbers are
measured](https://intentius.io/choudoufu/docs/use/measurement/).
