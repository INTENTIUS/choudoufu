# Migrate an existing estate

Migrating binds the resources an existing configuration manages to that
configuration, one marker at a time, until each carries its own ownership
record. Nothing does this automatically, and the failure mode is quiet.

Turning on the live backend does not bind resources you already manage. A resource
with no marker is not yours yet, so the first plan reads it as absent and
proposes a second one beside it. Applying that plan succeeds, and creates the
duplicate.

Run `choudoufu plan` and read the `Adoptable` and `Unowned` sections before
applying anything.

## The order

1. Leave the `backend` or `cloud` block where it is. Beside a live
   configuration choudoufu ignores it for state, with a warning, and an apply
   publishes the estate's non-sensitive outputs there for
   `terraform_remote_state` readers.
2. Write `estate.chdf.hcl` beside the configuration. With an `s3`, `gcs` or
   `azurerm` backend block it can be empty: the record store is derived from
   that backend's bucket, under `tofu-records/<estate>/`, and the estate name
   from its state key (`prod/network/terraform.tfstate` gives `prod-network`),
   else from the root's path in the repository. Name either one to override
   it ([`STORAGE.md`](STORAGE.md)):

   ```hcl
   # estate.chdf.hcl
   estate = "my-estate"

   record_store "s3" {
     bucket = "my-records-bucket"
   }
   ```
3. `choudoufu init`. It prints where records go and the estate name, and
   every `plan` prints them again:

   ```
   Records: s3 bucket "acme-tfstate" under tofu-records/prod-network/ (derived from backend "s3" at backend.tf:2); estate "prod-network" (from the backend key)
   ```
4. `choudoufu live-check`, which reports what in the configuration can move
   under markers and names what stops the rest.
5. `choudoufu live-import`, which reads the old state straight from the
   backend block, writes nothing and prints the report, then the same command
   with `-approve`, which stamps the markers
   ([the bulk path](#moving-a-large-estate-in-one-go)). `-state=<file>` reads a
   file instead, for a backend whose settings come only from
   `-backend-config`; `-estate=<name>` overrides the derived name.
6. `choudoufu plan`. It is empty once every resource carries its markers.
7. Archive the old state ([below](#archive-the-old-state)).

## What a configuration still asks of the hosted platform

A configuration written for a hosted Terraform service usually depends on it
beyond the `cloud` block. `live-check` reports these when the root module has
a `cloud` block or a `remote` backend (also when a live block makes choudoufu
ignore it), under the host the block names, or the platform's default host
when it names none. Every item is a warning. Nothing in the section refuses a
configuration or changes the exit code.

The kinds are:

- `module_source`: an uninstalled module whose registry host is that host.
  Vendor it under a local path or point its source at the repository it is
  built from. A module installed under `.terraform/modules` is read and not
  listed.
- `nested_module_source`: the same, for a module call inside an installed or
  vendored module; vendoring the outer module does not fetch it. The file and
  line are the vendored call's.
- `remote_state`: a `terraform_remote_state` with `backend = "remote"`.
- `outputs_read`: a read of another workspace's outputs through the
  platform's provider.
- `provider_resource`: any other resource or data source of the platform's
  provider.
- `unset_variable`: a required root variable with no value. The platform held
  the values.
- `sensitive_variable`: the same for a variable declared `sensitive`, or one
  that feeds a sensitive provider argument (known when `choudoufu init` has
  installed the provider). Its value cannot be rebuilt from the live system or
  a log, so it is listed apart.
- `provider_credentials`: a provider block, other than AWS, that names no
  credentials where the environment gives none either. The platform's workspace
  supplied them. This is a heuristic on argument names, credential blocks
  (a Kubernetes `exec` block with a `command`) and environment prefixes;
  providers that need no credentials are skipped.

For the two output reads, when another root of the same repository names the
workspace in its own `cloud` block, the replacement says to read it with
`data "terraform_estate_outputs"` and gives that root's estate, whose outputs
are recorded under `tofu-outputs/<estate>/` in its record store
([OUTPUTS.md](OUTPUTS.md#what-an-output-read-is-for)). Otherwise it names the
data source and asks for the estate, or says to pass the values as variables.
An apply under a `cloud` block publishes outputs to no state location, so a
reader still on the platform keeps the outputs it last saw.

`live-check -json` carries the section as one object, `hosted_service`, left
out when the root has neither block:

```json
{
  "hosted_service": {
    "host": "registry.example.com",
    "findings": [
      {
        "kind": "module_source",
        "file": "main.tf",
        "line": 10,
        "address": "module.vpc",
        "message": "...",
        "replacement": "..."
      }
    ]
  }
}
```

`findings` is sorted by file and line. `file` is relative to the checked
directory and slash-separated, `line` is 1-based, and `address` is the module
call, resource, variable or provider block, left out when there is none. The
kind values are stable.

## Keep the old state until the migration is done

The old state is `choudoufu live-import`'s input for
[the bulk path](#moving-a-large-estate-in-one-go). It may sit in the backend or
in a file. The bulk path reads every instance from it with its `count` index
or `for_each` key. It verifies each against the live system. Deleting the
state early takes that path away and gains nothing.

A root with no state to read adopts from other inputs.

- `live-import -ids` takes a pairs file of addresses and import ids
  ([below](#when-the-state-cannot-be-read-a-pairs-file)). `-pairs-from` fills
  it from old CI logs. `-pair-out` fills it from behold's account listing.
- `live-import -adopt` takes an adoption file naming objects in an index.

With neither and no backend block the command stops before it reaches the
live system.

```
Error: No state file named
```

[COLD-START.md](COLD-START.md)
walks one root through the pairs file from a terminal.

Keeping the state costs nothing while you decide. The live backend ignores a
`terraform.tfstate` beside a live configuration.

## Archive the old state

After the migration the old state document still lists every resource. An
apply publishes an outputs-only document to the backend for
`terraform_remote_state` readers, but it never overwrites a document that
holds resources: that is a stock state somebody may still own
([`internal/command/live_remote_state.go`](https://github.com/INTENTIUS/choudoufu/blob/main/internal/command/live_remote_state.go)).
So until it is archived, every `terraform_remote_state` and Atmos
`!terraform.state` reader keeps reading the pre-migration outputs.

Once `choudoufu plan` is empty, keep a copy and move the document aside. The
next `choudoufu apply` writes the outputs-only document in its place:

```
tofu state pull > pre-live.tfstate      # keep this copy somewhere safe
aws s3 mv s3://acme-tfstate/prod/network/terraform.tfstate \
          s3://acme-tfstate/archive/prod/network/terraform.tfstate
```

For gcs, `gcloud storage mv` the object under the backend's `prefix`; for
azurerm, copy the blob named by `key` to another name and delete the
original. A versioned bucket keeps the old version either way.

## What binds on its own, and what does not

Four groups. Which one a resource falls into decides the work.

**Already marked.** A resource carrying this estate's `tofu-estate` and
`tofu-address` tags binds on the first plan with no action from you. Arriving
from `choudoufu live-import`, this is everything.

**Offered for adoption.** Where AWS assigned the identity, the configuration
holds nothing naming the live object and the marker is the only way back. A
VPC, a subnet and a security group are the common cases. The plan still
offers a match when configuration content is distinctive enough to compare: a
VPC by `cidr_block`, a security group by `name`, a subnet by `cidr_block` and
`availability_zone`. `matchTable`
in
[`internal/live/foreign/classify.go`](https://github.com/INTENTIUS/choudoufu/blob/main/internal/live/foreign/classify.go)
holds the full list, though you do not need it in advance. The plan's
`Adoptable` section names each match and what it matched on.

**Offered through a bound neighbour.** An internet gateway and a route table
have nothing in their own arguments that names one live object, but each is
related to something that does. Once the VPC an `aws_internet_gateway`'s
`vpc_id` refers to is bound in the same plan, the unmarked gateway attached to
that VPC is offered, and the `Adoptable` entry says `attached to aws_vpc.main`.
Two gateways declared on one VPC get no offer.

A route table is offered through a declared `aws_route_table_association` in
its own module that pairs it with a subnet. Once that subnet is bound in the
same plan, the plan reads the provider's `aws_route_table` data source once by
the subnet's id, a read that changes nothing. The live route table it returns
is offered when its associations name that subnet explicitly, none of them is
a main association, it carries no estate's marker, and no other declared route
table resolves to it. The `Adoptable` entry says `associated with
aws_subnet.a`. A subnet with no explicit association resolves to its VPC's main
table, which is never offered to a declared route table. A table with several
declared associations is offered only when every one resolves to the same live
table. One subnet associated with two declared route tables, or a read that
fails, gives no offer, and the Foreign line says which.

An association declared with `count` or `for_each` is read one instance at a
time, with that instance's own `count.index`, `each.key` and `each.value`. Its
`route_table_id` and `subnet_id` must each come down to one declared
instance's `id`. These forms do:

- `subnet_id = aws_subnet.a.id` and `route_table_id = aws_route_table.rt.id`
- `for_each = aws_subnet.this` with `subnet_id = each.value.id`, when
  `aws_subnet.this`'s own keys are known from configuration
- `aws_subnet.this[each.key].id` and `aws_route_table.private[each.key].id`
  under a `for_each` known from configuration
- `aws_subnet.private[count.index].id` under a `count` known from
  configuration

Keyed route tables such as `aws_route_table.private["a"]` are offered the same
way. An association whose `count` or `for_each` configuration cannot settle
(one that reads a data source, say), or whose `route_table_id` may name the
table but does not come down to one instance, gives that route table no offer,
and the Foreign line says why.

Until the neighbour is bound, the line says the instance waits on its parent,
so adopt the VPC or subnet first and plan again.

**Adopted by hand.** Everything else with a marker to write. `aws_kms_key` and
`aws_lb_listener` are server-assigned too, but nothing in their configuration
or their neighbours tells one from another, so the classifier never offers
them. A key is its description and policy. A listener is a port and protocol
on a load balancer named only by a live ARN. Write their markers yourself.

`aws_route`, `aws_route_table_association` and `aws_iam_role_policy_attachment`
bind through their parents: their identity composes from the parents'
markers, and they bind on the plan after the parents do.

`aws_eip` binds by slot marker, so a pre-existing unmarked EIP is never offered.
The first apply gives it a fresh slot instead of recognising the old one.

A `count` or `for_each` instance of a type in `matchTable` is matched like any
other, with its arguments evaluated for that instance: `count.index`,
`each.key` and `each.value` take the instance's own values. A `count = 2` VPC
pool whose `cidr_block` is `cidrsubnet(var.base, 8, count.index)` gets one
offer per instance, each naming its keyed address (`aws_vpc.pool[0]`,
`aws_vpc.pool[1]`). Two instances whose arguments come out the same, such as a
pool whose CIDR does not read `count.index`, are offered nothing: content
cannot say which member a live object is, and that is a slot marker's answer.
An argument that reads another resource's attribute has no value before the
run, so that instance is offered nothing and the `Foreign` line says which
argument stopped it.

An indexed or keyed instance that no offer covers shows `[NEEDS_DISCOVERY]`
in the `Not read from the live system` section, and the line says that an
existing unmarked object is not found by marker discovery. Read it as work to
do: write the markers yourself, or pair the instance with its id in a
`choudoufu live-import -ids` file.

**Where you still have the state file, skip the matching.** `choudoufu
live-import` reads every instance, index and key included, from the state and
stamps the address it reads rather than trying to recognise the object. If
your estate is expanded and you still have its state file, take
[the bulk path](#moving-a-large-estate-in-one-go) and hand-write nothing.

Hand-write markers before the first apply only if you are working the loop
below and a specific instance must survive.

## Moving a large estate in one go

Try this before the loop. `choudoufu live-import` reads an existing state file
once, verifies each entry against the live system, and stamps markers on what
verifies, leaving you in the "already marked" group above with nothing to
hand-write.

The markers `live-import` stamps are the same `tofu-estate` and `tofu-address`
pair every other adoption path writes, and the state file is opened once,
read-only, and never modified.

Two runs, the same two flags:

```
$ choudoufu live-import -state=terraform.tfstate -estate=my-estate
$ choudoufu live-import -state=terraform.tfstate -estate=my-estate -approve
```

The first writes nothing and prints a ratification report and the root's
plan. The second stamps every entry the report showed as `VERIFIED` or
`DRIFTED`, when that plan holds the bar below. `MISSING`, `UNTAGGABLE` and
`UNADMITTED_TYPE` are never stamped, and the report says why for each one.

`DRIFTED` means the object answered and at least one attribute differs from
what the state recorded; the report names each one. It is stamped like a
`VERIFIED` entry. The marker goes onto the object as it is now, the state's
recorded values are not written back, and the next `live-plan` shows any
difference between your configuration and the object. As for every entry, the
tag write is refused if its plan would change anything besides tags.

Every address in the state has to be declared by the configuration in the
directory you run it in, `count`, `for_each` and module instances included. A
state older than its code, or one from another root, names addresses no block
declares, and a marker there is one the next plan treats as undeclared, whose
default policy is to destroy. Such an entry is listed under `UNDECLARED` with
its reason, and `-approve` writes nothing for it. So is one whose `count` or
`for_each` cannot be expanded from the configuration alone. The expansion uses
the root variable values a plan in that directory would use: `terraform.tfvars`,
`*.auto.tfvars`, `TF_VAR_` variables, `-var` and `-var-file`, then each
variable's default. A `count` or `for_each` that reads a resource attribute or
a data source still cannot be expanded.

Before anything is written, the root is planned as if every entry `-approve`
would stamp or record were in place, each as the run read it from the live
system, refreshing nothing, with the same root variable values. This is the
plan `-ids` makes, with the same bar: no create, destroy or replace. In-place
updates are listed and allowed. The report prints the plan's counts and each
address, and `-approve` runs the whole check again and writes nothing unless
the bar holds. A bar that does not hold is in the report, and the exit status
stays 0.

What the bar stops, for a state:

- A declared instance the state does not hold, or holds as `MISSING`, plans
  as a create. Either the state is incomplete, or the resource is not built
  yet. For one that is not built, comment its block out, run `-approve`,
  restore the block, and let the next plan create it.
- A `DRIFTED` entry whose difference the configuration settles in place shows
  as an update and is stamped. One the configuration settles by replacing the
  object shows as a replace and fails the bar; change the configuration to
  match the object.
- An `UNDECLARED` entry is not in the planned state, so it never shows as a
  destroy.

`-json` prints the run as one document (`live_import_state: "v1"`): each
entry's address, type, status, live id, detail, drifted attributes,
`undeclared` and whether the plan held it in place, the counts by status,
the plan by action in the shape of the `-ids` document, `bar_holds`,
`bar_reason`, `wrote`, and under `-approve` each write's outcome.

Without `-estate`, the run uses the estate a live run of the configuration
resolves. `-estate` follows the same rule on every `live-import` mode as on
plan and apply: a configuration that declares its estate keeps it, and a
different name is refused (`Estate named by both the live block and
-estate`); a root that declares none runs under the name given, which must
agree with any `tofu-estate` tag its resources stamp. So the markers a
migration writes always name the estate the root's plans run under.

To watch the `-approve` run, add `-progress-json`. It writes one JSON line
to stderr for each resource as its marker write returns, in the order the
writes return:

```
{"at":"2026-10-16T12:00:00.123456789Z","estate_from":"","estate_to":"my-estate","address":"aws_s3_bucket.data","live_id":"my-bucket","outcome":"stamped"}
```

`outcome` is `stamped`, `refused` or `skipped`, and the last two carry a
`reason`. Entries that are never written get a `skipped` line, so the lines
add up to the report. When the bar does not hold, nothing is written and no
line is printed. `estate_from` is empty because the source is a state
file. `live-mv -progress-json` prints the same line for its one write, with
`moved` in place of `stamped`. Each child that follows its parent gets a
`moved` line of its own whose `follows` names the parent. Stdout is the same
with or without the flag.

Run it in the root the state belongs to, in a directory `choudoufu init` has
already prepared, beside the same provider configuration the state was last
applied with. Identity comes out of the state file rather than out of a
resource block; the configuration supplies the providers and the declared
addresses.

Because the file is only ever read, there is no rollback step to plan for. A
marker write is additive, and the state file is exactly as usable by stock
OpenTofu after a stamp as it was before.

It is also the path that answers the `count`/`for_each` limit above, and the
one to reach for on an estate that has grown expanded. A generated 79-resource
estate with `count`, `for_each` and module-nested expansion present, applied by
stock `terraform` against a local emulator and then migrated (measured in
[#575](https://github.com/INTENTIUS/choudoufu/pull/575), answering
[#574](https://github.com/INTENTIUS/choudoufu/issues/574)):

| | Count |
|---|---|
| Verified or drifted, so stamped from state | 38 of 79 |
| Untaggable, so no marker to write; identity composes from a stamped parent | 41 of 79 |
| **Needed a hand-typed marker** | **0** |

Every `count` instance, every `for_each`'d record, and every module-nested
`count` instance took its own correctly interpolated marker, down to
`module.team_pod["pod-a"].aws_iam_role.pod_role[0]`. The plan-based loop's
blind spot never fires, because nothing on this path matches content.

Two bounds on that measurement, both worth knowing before you rely on it. The
ratio was taken at one scale, against a generated estate rather than somebody's
real one. And stamping is one tag-write round trip per resource, so its cost
is linear in the resource count - the shape, not a seconds figure: [what a
plan costs](https://github.com/INTENTIUS/choudoufu/blob/main/live/costs/plan-cost.md#emulator-wall-clock-is-not-on-this-page)
and [what you pay, and when](https://github.com/INTENTIUS/choudoufu/blob/main/live/costs/what-you-pay.md#and-an-emulator-cannot-answer-this-question)
both withhold an emulator-measured wall clock deliberately, since it grades
the machine the test ran on rather than this repository's code; issue #566's
own local-emulator seconds are dropped here for the same reason rather than
republished as if they answered the question those two pages say a real-AWS
run is needed for.

## When the state cannot be read: a pairs file

`live-import -ids` adopts one root from a pairs file. Each line gives an
address and the id its object imports by. Run it in the root after
`choudoufu init`. Pass the variables a plan needs as you would to `plan`. The
gate's expansion and its plan both use them.

The pairs file is JSON Lines. The first line is the header. Each other line is
one resource.

```
{"pairs":"v1"}
{"address":"module.net.aws_vpc.main","id":"vpc-0abc","from":"log:ci.log:42"}
{"address":"aws_s3_bucket.logs[\"eu\"]","id":"acme-logs-eu","from":"hand"}
```

`from` is optional and names the pair's source.

| `from` | Source |
|---|---|
| `log:<file>:<line>` | a CI log line |
| `show-json:<file>` | `show -json` output |
| `state:<file>` | an old state file's id for the address |
| `index:<node id>` | an account listing |
| `hand` | typed by hand |

A file that repeats an address or an object (a type and an id) is refused whole.

### A secret id: `value_from`

A line with `id` keeps the id in the pairs file, on disk in the root. For a
`random_password` or any other id that is a secret, name the id by reference
instead. Give `value_from` and leave `id` out:

```
{"address":"random_password.signing","value_from":"holder","from":"hand"}
{"address":"random_password.admin","value_from":"env:ADMIN_PASSWORD","from":"hand"}
```

| `value_from` | The id is |
|---|---|
| `holder` | the generated value read back out of the paired object that holds it, on every run |
| `env:<NAME>` | the value of environment variable `NAME` in the run's environment, exactly as `id` would give it |

`holder` needs no value from you. Use it when the dry run's `recovered` entry
for the address has a `found_in`. `env:<NAME>` is for a value you supply, such
as one typed at a prompt. A run with `NAME` unset or empty stops with an error
that names `NAME`.

The id is resolved in memory, on the dry run and again on `-approve`. The
report gives `var.import_<address>` as the entry's id. `-imports-out` writes
the import block with that variable, for a plan run with `TF_VAR_import_<address>`
set. A run with a `TF_LOG` setting on refuses the pair, since a provider's log
can carry an import id. The record `-approve` writes for a record-backed type
keeps the value the way [SECRETS.md](SECRETS.md) describes for every
generated value.

A line gives `id` or `value_from`, one of the two. The header stays
`{"pairs":"v1"}`.

Old CI logs are the best source. Each `Refreshing state... [id=...]` and
`Creation complete ... [id=...]` line names an exact address with its `count`
index or `for_each` key. `-pairs-from` reads log text, `show -json` output and
old state files. From a state file it takes each address and its id, and no
other value. It prints the pairs it finds for you to review. Pairing pairs a
`state:` line only when the provider's read of its id finds the object, so a
state of another deployment pairs nothing.

```
$ choudoufu live-import -pairs-from=ci.log -pairs-from=show.json > pairs.jsonl
```

It prints only the addresses this folder's configuration declares, so run it
in the folder, with the `-var` and `-var-file` values its deployment uses. An
address the log names with two ids prints nothing; stderr names it. Edit the
output before you use it. Keep the lines you want adopted and add the rest by
hand.

The dry run and the write follow as with a state file.

```
$ choudoufu live-import -ids=pairs.jsonl
$ choudoufu live-import -ids=pairs.jsonl -approve
```

Each pair passes a gate before anything is written.

1. The configuration must declare the address once expanded. Module instances
   and keys count. The next plan treats a marker at an undeclared address as
   undeclared. Its default policy destroys the object. A `count` or
   `for_each` gets a write only when the configuration alone expands it.
2. The id is imported and read through the block's provider. A marker of
   another estate refuses the object. A plunge stack's or chant's marker
   refuses it too. So does this estate's marker at another address. A type
   whose tags are set only at create is refused as well. An id the cloud has
   dropped is `MISSING`.
3. The block's identity is evaluated for that instance in its own module and
   compared with what was read. The import id is compared where the
   configuration gives one (a bucket's name). Identifying arguments are
   compared where the type has them (a VPC's `cidr_block` or a security group's
   `name`). A mismatch is refused with both values. Each argument must
   evaluate to get a write. Some types log an id that may differ from their
   import id. A pair from a log or `show -json` is refused for those. Pair them
   by hand.
4. The root is planned as if every passing pair were marked. A declared
   instance without a pair plans as a create. The plan passes when it holds
   only in-place updates. Those are listed.
5. Each pair's marker write is planned the way `-approve` plans it, and
   nothing is applied. A write whose plan changes more than the markers
   refuses the pair with the reason `-approve` would give, and the bar then
   fails, so `-approve` leaves every object as it is. A single value the
   provider keeps only in state, such as a default the plan fills in, passes
   when a read hands the planned value back: the same check that lists an
   update under `no_value_change_updates`. A sensitive value always refuses
   the pair.

The dry run lists every tag `-approve` would write. Each resource gets
`tofu-estate` and `tofu-address`. A long address continues in
`tofu-address-2` to `-4`. `count` members get `tofu-slot` when their paired
indices run from zero in sequence. A set paired with a gap gets its slot from
the next plan. The report says so.

Some resources keep their ownership in the record store. `random_id` is one.
An untaggable type whose identity comes from outside the configuration is
another. The report lists these as record-carried. Such a pair needs a
`record_store` in the configuration. The dry run then lists the record
`-approve` would write with its store and key. It plans the root with that
record in place. The entry says what was checked in place of identity. A
different record already in the store refuses the pair with both values. The
same record already there is left as it is. A configuration lacking
`record_store` plans the block as a create.

`-approve` runs the whole gate again and writes only when the bar holds. The
report lists refused pairs. The exit status is 0 whenever the file parsed and
every write succeeded. A failed write exits 2. The `-json` report is one
document (`live_import_ids: "v1"`). Each pair entry holds its status with the
reason. It also holds the tags and the record. The document also holds the plan by action and `bar_holds`. Under
`-approve` it adds each write's outcome.

For each replace in the plan, `plan.unread_replace_paths` names the arguments
that force it, in the shape `-classify-plan` gives: each path with `steps`,
`proven` and a `reason` when the proof does not hold. A proven argument is one
the provider keeps in state alone, so the value before the replace is the
provider's own, and `lifecycle { ignore_changes }` on it leaves the live value
as it is. A path whose planned value is known only after the apply lists under
`follows_from` the planned creates and replaces its expression refers to,
directly or through a local value. Every replace stays under `plan.replaces`
and in `bar_reason`, and the bar counts it.

```json
"unread_replace_paths": [
  {"address": "aws_eks_cluster.main", "paths": [
    {"path": "access_config[0].bootstrap_cluster_creator_admin_permissions",
     "steps": ["access_config", 0, "bootstrap_cluster_creator_admin_permissions"],
     "proven": true}]},
  {"address": "aws_iam_openid_connect_provider.cluster", "paths": [
    {"path": "url", "steps": ["url"], "proven": false,
     "reason": "the planned value is known only after the apply",
     "follows_from": ["aws_eks_cluster.main"]}]}
]
```

Plan again afterwards. Apply only a plan whose creates are all new resources.

### Pairing from a listing: `-pair-out`

`live-import -pair-out` writes the pairs file from a listing of the account.
It fills in what the logs leave out. List the account with `behold index aws`.
Then run these in the root with the variables a plan needs.

```
$ choudoufu live-import -pair-out=pairs.jsonl -index-store=$HOME/.local/share/behold
$ choudoufu live-import -ids=pairs.jsonl
```

`-index-store` is the directory that holds `index/`. behold writes it under
`~/.local/share/behold` or `$XDG_DATA_HOME/behold`. The run finds the account
this root's credentials resolve to. It pairs with the newest version in the
store that lists that account. The report names the version it read. A
listing of another account is refused. A provider configured for another
region or account goes under `uncovered_providers` with its file and line.

An instance pairs with one listed object on any of these grounds.

- Its import id renders from configuration (a bucket's name or a queue's URL)
  and the object gives the same id.
- Its identifying arguments match the object's.
- Its id is built from parents that paired.

Pairing is one to one. An instance with two candidates stays open. An object
that two instances could claim stays open too. An object marked by another
owner is in the way and stays unpaired. An object with this estate's marker at
the address is listed as owned.

The report is printed and also written to `pairs.jsonl.report.json` beside the
pairs file. `-json` prints it as one JSON document.

| Group | Holds |
|---|---|
| `paired` | instances with one match |
| `ambiguous` | instances with two or more candidates |
| `unmatched` | instances with no candidate |
| `unclaimed` | listed objects that matched no block |
| `not_listed` | declared types the version left out |

Every candidate carries its import id. It also gives the
exact hand line that picks it: `{"address":...,"id":...,"from":"hand"}`.

Run it again after a new listing. It rewrites only its own lines
(`"from":"index:..."`). Log and hand lines stay as written. A kept line that
disagrees with the listing stays. The report shows the conflict under `kept`.
The run only reads the cloud. It reads the caller identity. An object's Cloud
Control model is read too when the import id needs it (a function listed by
its ARN). The file then goes through the `-ids` gate like any other.

## The loop

For an estate small enough that a few tag writes are less trouble than a
bulk run. It has the limit above. An instance is offered only where its
arguments tell it from its siblings and other live objects. Use `live-import`
for an expanded estate whose state file still exists. A pairs file covers the
rest when the state file is gone
([above](#when-the-state-cannot-be-read-a-pairs-file)).

1. **Add the sidecar.** Create `estate.chdf.hcl` beside the configuration with
   `estate = "..."` as its body, or put `live { estate = "..." }` in
   `terraform`. Either form, not both. Leave the `backend` or `cloud` block in
   place ([the order](#the-order)).

   Leave `terraform.tfstate` alone. It is inert here and stays the bulk path's
   input.
2. **Plan.** `choudoufu plan` runs discovery and prints an `Adoptable` section
   above the ordinary plan, one entry per live resource matching a declared
   block on everything discovery can compare but carrying no marker yet.
3. **Read it.** Each entry names the live resource, what it matched on, and a
   ready-to-run adoption command. This is the step the warning exists for.
4. **Run the adoption commands.** For a type the classifier can offer, the hint
   is the tag write itself.

   ```
   aws ec2 create-tags --resources 'vpc-0123456789abcdef0' \
     --tags 'Key=tofu-estate,Value=my-estate' 'Key=tofu-address,Value=aws_vpc.main' \
     --region 'us-east-1'
   ```

   Paste it as printed. It is built from choudoufu's own provider
   configuration, so it carries `--region` and `--endpoint-url` whenever the
   provider block or environment supplies them. The write lands on the same
   region and endpoint the plan just listed rather than wherever your AWS CLI
   profile points. Every value is shell-quoted, so a `for_each` key containing
   a space or bracket survives the paste.

   The printed one-liner covers types tagged through `ec2 create-tags`. An
   `aws_route53_zone`, `aws_lb`, `aws_lb_target_group` or `aws_sns_topic`
   candidate comes with its marker pair and no command, because each service
   has its own tagging call. Write the same two tags with that call.

   A hand-written marker for an expanded instance uses the escaping rule from
   `live/MARKERS.md`. `[` becomes `:`. `]` and `"` are deleted. So `aws_vpc.pool[0]` is written `aws_vpc.pool:0`, and
   `aws_security_group.svc["alpha"]` is written
   `aws_security_group.svc:alpha`.

   ```
   aws ec2 create-tags --resources 'vpc-9a5e998c' \
     --tags 'Key=tofu-estate,Value=my-estate' 'Key=tofu-address,Value=aws_vpc.pool:0'
   ```

   Two tags are enough even for a `count` instance. A hand-written pair
   without `tofu-slot` still binds on `tofu-address`, and the next plan
   proposes adding the slot as an ordinary in-place tags update.

5. **Plan again.** Every adopted resource reads back its own markers and
   reports no changes.
6. **Delete the state file, if you want it gone.** This is optional
   housekeeping, and it comes last. Nothing reads or refuses the file
   itself, and nothing checks that you removed it. What is refused is a
   later run without `estate.chdf.hcl` (or the live block) whose plan would strip this estate's
   markers: see
   [Leaving, and the guard](#leaving-and-the-guard-that-makes-it-deliberate).

There is no `choudoufu adopt` command and no need for one. Two tags is the
whole contract (`live/MARKERS.md`), so any tool that writes two tags can adopt
a resource.

## Leaving, and the guard that makes it deliberate

Leaving is supported and cheap, and the smoke proves it: the
[roundtrip claim](smoke/claims/roundtrip.md)
adopts a stock estate, operates it, and hands it back. The exit is one
file and one deletion: the local state file copied to `terraform.tfstate`, and
`estate.chdf.hcl` (or the live block) deleted. Stock's first plan back proposes exactly one kind of
change, removing the two marker tags. Run that leg with stock OpenTofu
and you are done.

Run it with choudoufu instead and one guard stands in the way, on
purpose. A choudoufu run without `estate.chdf.hcl` or a live block behaves as stock does,
with a single measured exception: a plan that would strip a migrated
estate's ownership markers is computed, rendered in full, and then
refused with `Plan would remove this estate's ownership markers`. The
refusal exists for the accidental case - a live block lost to a bad
merge or a wrong directory reads on screen as routine tag drift, and
applying it un-migrates the estate silently. A deliberate exit says
which estate it means:

```
CHOUDOUFU_UNMIGRATE=my-estate choudoufu apply
```

The variable takes the estate's name (or several, comma-separated)
rather than an on/off value, so a setting exported once in CI approves
the estate the operator was looking at and nothing else. With it set,
the same plan carries a warning headline instead of the refusal.

That is the entire boundary. An unmigrated estate never meets the
guard, which is what keeps the
[stock-when-you-need-it proof](smoke/claims/roundtrip.md#stock-when-you-need-it-claim-8-until-it-merged-here)'s
measured parity intact: no `estate.chdf.hcl` or live block means stock behavior, and the one
divergence is this refusal, on a migrated estate, guarding the
migration you already performed.

## Client-named resources, and the `Unowned` section

A client-named type already carries its identity in the configuration, an S3
bucket name, an IAM role name, a log group name. With no discovery step to
skip, it is tempting to assume the resource at your declared name is yours.

It is not treated that way. A live resource at a declared client name without
this estate's `tofu-estate` marker is refused from prior state. The plan
proposes creating what your configuration declares, which the cloud rejects for
name-unique types while the unmarked one holds the name, and the refusal prints
as an omission tagged `[UNOWNED]`.

Those refusals gather into an `Unowned` section, one entry per live resource.

- **`[ADOPTABLE]`** shows the two tag values that claim it for this estate,
  ready to copy.
- **`[IN_THE_WAY]`** belongs to another estate, or cannot be checked. It only
  blocks the create the plan proposes.

Adoption here is the same deliberate tag write as the server-assigned path.
Read the entry, run the tag write it names, plan again.

To avoid doing this one resource at a time, set
`policy { declared_untagged = "adopt" }` in the live configuration. It adopts
every resource in that situation at once. Read what the other three settings do
first.

"That situation" is an object carrying no estate marker at all - the
`[ADOPTABLE]` entries. An `[IN_THE_WAY]` entry held by another estate is not in
it, and no verb you can set will claim one. [What the matrix does not
govern](OWNERSHIP-POLICY.md#what-the-matrix-does-not-govern)
has the two commands that do cross that boundary.

## What has no adoption path

A type outside the admission table has no adoption path at all. Hand-stamping
markers does not help, because nothing sweeps for a type this configuration
cannot declare. [Compatibility reference](https://intentius.io/choudoufu/docs/use/compatibility/) covers finding yours.

On Azure, `live-import` and `live-mv` write the same markers into `tags`.
ARM tag keys are case-insensitive, so a `Tofu-Estate` already on an object
counts as the marker and is rewritten under that spelling, never beside a
lowercase copy. An `azapi_resource` that keeps its tags in `body.tags` is
written there. Whether an azapi object can carry a marker depends on its ARM
type and API version, so a subnet declared through azapi is migrated like
`azurerm_subnet`: no marker, its identity kept in the record store, and its
removal later found from that record.

## If you are used to import, moved and removed

Stock needs those three because state is authoritative and each edits that
record surgically. `import` writes an entry, `moved` rewrites an address,
`removed` with `lifecycle { destroy = false }` drops an entry without touching
the object.

Here the record that decides ownership is the marker on the resource, so those
three have nothing to edit: any tool that can write two tags does the work
they existed for. Adopting is the marker stamp above, or `live-import` in
bulk. Renaming is `choudoufu live-mv <old> <new>`,
rewriting the `tofu-address` tag in place and leaving unadopted resources
alone. An honourable `moved` block is carried as an alias - the marker
reads under both addresses and rewrites in place - and only the shapes
that cannot alias are refused.

Forgetting without destroying is the one inexact parallel. Deleting a resource
block leaves its marker on the live object, and `undeclared_tagged` defaults to
`delete`, so the next plan destroys it. That matches upstream without a
`removed` block.

For the equivalent of `removed` with `destroy = false`, set the policy.

```hcl
# estate.chdf.hcl
estate = "my-estate"

policy {
  undeclared_tagged = "untag"   # stop managing it, leave it running
}
```

`untag` removes this estate's marker and leaves the resource alone. `keep`
leaves both untouched. [The ownership policy matrix](OWNERSHIP-POLICY.md) covers the rest of the
matrix.

## On Azure

The path is the AWS one. Both Azure estates on [the board](BOARD.md),
`reference-azure` and `corpus-azapi-role-assignment`, clear every stage on
floci-az, migrate included. `live-import -approve` reads the stock state once, verifies
each object at its ARM id, and writes `tofu-estate` and `tofu-address` as
ARM tags through a tags-only plan and apply: azurerm's `tags` argument, or
an `azapi_resource`'s top-level `tags`, or its `body.tags` where the
configuration keeps them there. A key the object already carries as
`Tofu-Estate` is rewritten under that spelling, since ARM refuses two keys
that differ only by case.

An Azure object is client-named: the configuration states the whole ARM id
(seven untaggable azurerm types can mint their name instead). That changes
the `Unowned` case above. A cloud that rejects a create at a taken name
makes an unmarked object a harmless refusal there, but an ARM create is a
PUT, and a PUT at an existing id updates the object in place.
So the plan refuses such an object by name, "Unmarked live object at the
declared id would be overwritten", under `declared_untagged = "refuse"`
(the default), `"keep"` and `"report"`, and lint refuses `"keep"` and
`"report"` outright (`policy-overwrite-at-key`). `"adopt"` and `"converge"`
admit the object first and write the markers onto it in the plan. Adopt it
with `"adopt"`, or write the two tags by hand and plan again.

If the stock state lives in the `azurerm` backend, `live-import` reads it
from there through the backend block. Keep the blob as the way back until the
plan has been empty for as long as you need, then
[archive it](#archive-the-old-state).
`live/azure/ADOPT.md` has the rest.

## On GCP

The three groups above hold, and the bulk path is the same command.
`choudoufu live-import -approve` writes `tofu-estate`, the encoded
`tofu-address` and, where a set needs one, `tofu-slot` into each labelled
resource's own `labels` map through a labels-only plan and apply
(`live/gcp/ADOPT.md`). A plan that would replace the resource or change
anything else is refused, as is a resource labelled for another estate and
an estate name over 63 characters, the longest label value GCP accepts.

The network skeleton (networks, subnetworks, firewalls, routes, routers,
service accounts, custom roles) has no labels map and no adoption path,
and needs none: it binds by the `name`, `project` and location the
configuration declares, the way `aws_route` binds through its parents.

Two things differ from AWS. The fence is the project, so migrate one
estate per project before granting it
([`live/MARKERS.md`](MARKERS.md#granting-a-gcp-estate)). And `live-mv`
rewrites a GCP resource's `tofu-address` label in place, after asking Cloud
Asset Inventory whether anything else in the destination estate already
carries the new value.

## Getting back out

Know this before you start. Keeping the door open costs nothing.

Markers are plain tags and the resources are ordinary resources. Delete
`estate.chdf.hcl` (or the live block), restore a `backend` if you want one, and import the
resources into a fresh state file with stock tooling. Marker tags can stay.
Stock OpenTofu ignores them. `choudoufu live-release` in the root lists the
markers and the estate's records. Run it again with `-approve` to remove them.
