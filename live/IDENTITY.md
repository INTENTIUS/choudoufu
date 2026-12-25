# Identity

Which real resource a configuration address refers to. AWS already knows this,
once you tell it.

![How a plan binds a configuration address to a live resource](../docs/diagrams/diagram-identity.svg)

Two tags, written as the resource is created.

```
tofu-estate  = prod-networking
tofu-address = aws_vpc.main
```

That pair carries the ownership contract for any instance a name can
identify. Any tool that can write two tags can adopt a resource. Any
tool that can read them can tell you what an estate contains.

One construct needs a third tag. A `count` address is a position, not a
name - `aws_eip.pool[1]` says "the second one," and which live resource
is second changes when the pool scales or reorders - so each member
also carries `tofu-slot`, a stable identifier assigned once at creation
and never reused. Slots bind; addresses follow: when slots exist, the
address tag has no say in which object is which, and the plan rewrites
addresses around the slots. (Two mechanical footnotes live in
`live/MARKERS.md`: an address too long for one tag value continues into
numbered continuation tags, and characters AWS tags cannot carry are
escaped - both invisible in ordinary use.)

## Where the marker comes from

The stamp pass writes `tofu-estate` and `tofu-address` into the resource's own
`tags` argument, so the plan renders them and the apply sends them like any
other tag you declared.

For most types the AWS provider carries tags on the create call itself, which
means a create that succeeds carries its marker already. Where a service cannot
tag on create, choudoufu tags immediately after the create returns, and a crash
in that window leaves a resource nothing can bind to. The window is not a
moment: it is the provider's whole create step plus the tag write, measured at
15.0s for `aws_route53_zone` against the pinned emulator (#1535). That case is what
[adoption](https://intentius.io/choudoufu/docs/use/migrate/) exists for.

## Recovering an address

Two paths, decided by who chose the identity.

**The configuration named it.** An S3 bucket, an IAM role, a log group. The
name is already in your code, so nothing has to go looking. The tag confirms
ownership rather than establishing it.

**AWS assigned it.** A VPC, a subnet, a security group. Nothing in the
configuration names the live object, so the tag is the only way back. Discovery
lists by tag and reads the address off what comes back.

The second path is why identity arguments must be computable before a provider
runs. The next section states the rule in full.

## The static-evaluability rule

A marker names which configuration address a live resource belongs to, so
an expansion or an identity has to be settleable before the marker is
written. What that requires in practice is narrower than it once was, and
narrower than "written literally in the configuration text" - the
paragraphs below say exactly which shapes still stop a run.

The rule is also a consequence of the cold path rather than a law of the
design: the local state file
([#685](https://github.com/INTENTIUS/choudoufu/issues/685)) is there
between runs, and as its vouching widens and the plan-node seam
([#644](https://github.com/INTENTIUS/choudoufu/issues/644)) lands, the
shapes this rule refuses shrink to the genuinely cold case: an estate
encountered with no local state file, no record and no marker to read.

This is the rule behind what [Compatibility
reference](https://intentius.io/choudoufu/aws/compatibility/) still refuses, and it is
narrower than "the value is not written in the configuration text". Two
phases run ahead of resolution and feed it: data sources are read before
anything resolves, so a `count` or `for_each` over one expands normally, and
a second pass can answer a reference to a genuinely computed attribute of a
sibling from what the cloud holds. What stops is an expansion or an identity
that no phase can settle before a marker has to be written - a module output
read in a `count` or `for_each`, a `for_each` key that is a parent's live ID,
or a `count.index` two instances render identically.

`count` on a module call is **not** one of them. It is admitted when the
count is statically evaluable and the call's own arguments use `count.index`
only where this fork can prove two instances cannot render the same value -
the same test one paragraph up. Then every resource inside is addressed by
the call's instance key, `module.app[0].aws_x.y` binds exactly as soundly as
`module.app.aws_x.y` does, and the fork stamps that marker for you rather
than leaving you to write it.

The premise this page used to state, that `count` renumbers every address
beneath it, is false for the shape OpenTofu actually produces: shrinking a
`count` retires the highest index and never renumbers a survivor, so an
integer module-instance key is as stable an address component as a resource's
own count key.

## Untaggable is not unidentifiable

About half the AWS provider's resource types carry no `tags` argument at all:
**852 of 1699** at provider 6.59.0, counted from `live/readiness.json`'s
`facts.taggable` at commit `cfd0dc58d4`. None of them can hold a marker. This
gets read as a coverage hole, and it is not one.

An untaggable resource's address is composed rather than looked up.
`aws_iam_role_policy` is a role name and a policy name.
`aws_iam_role_policy_attachment` is the two things it attaches.
`aws_route53_record` is a zone, a name and a type. Every part comes from your
configuration or from a parent that does carry a marker, so the address
resolves identically on every run with nothing stored anywhere. That is what
the [declaration-carried tier](READINESS.md)
names.

One scenario runs this. `just smoke carve-by-retag`
([claim 7 on AWS](smoke/claims/identity-is-a-tag.md#on-aws), on the emulator)
stands up an estate with stock OpenTofu in which half the resources take no
tags, adopts it, and removes the state file. The taggable half is stamped. The
other half is composed from a stamped parent, with nothing written for it. A
role is then moved to another estate by rewriting its tag, and its
`aws_iam_role_policy` and `aws_iam_role_policy_attachment` follow with no
write to either. Both estates plan clean afterwards.

The scenario keeps its records throughout. Two more scenarios for AWS are
written and have no recorded run, so neither is a proven claim yet.
`just smoke a-derived-name-needs-no-record` deletes the record store and the
local state file, then plans an `aws_route` and an `aws_iam_role_policy` from the
configuration and their marked parents.
`just smoke a-parent-proves-no-child` deletes the same two children out of band
while their parents stay marked, and holds the next plan to recreating both.
Both run on the emulator, and both wait under
[`live/smoke/drafts/`](https://github.com/INTENTIUS/choudoufu/blob/main/live/smoke/drafts/README.md).
No AWS scenario removes an untaggable resource's block.

They are not a rounding error. On the same generated terralith [what a plan
costs](https://github.com/INTENTIUS/choudoufu/blob/main/live/costs/plan-cost.md#the-measured-split-on-a-migrated-estate)
counts at commit `cfd0dc58d4`, shaped like an estate that had grown
organically, the untaggable share of *instances* at its three sizes was 41 of
79 (52%), 164 of 301 (54%) and 410 of 745 (55%), all three made up entirely of
the types named above. A realistic estate is roughly half resources that hold
a marker and half resources that derive their identity from one.

What untaggability does bound is governance, not identity. An
`aws:ResourceTag` condition has nothing to match on a resource with no tags,
so a grant covering those types is wider than its condition says.
[Where AWS honours the condition](IAM-REFERENCE.md)
has that limit, and
[`live/MARKERS.md`](https://github.com/INTENTIUS/choudoufu/blob/main/live/MARKERS.md)
has the per-service breakdown. Being identifiable without a tag and being
governable by one are different properties, and only the second one is
missing here. `just smoke the-fence-gap-is-as-stated` measures that reach for two
untaggable IAM types and compares it with the table in `live/MARKERS.md`. It is
written for real AWS, because the emulator does not supply a resource's tags to
IAM conditions on IAM actions, and it has no recorded run.

One thing does follow on the identity side, and it is worth stating so this
section is not read as "nothing changes": a marker proves the resource
carrying it exists. It says nothing about a child derived from it. Existence
of an untaggable resource is settled by reading it, never by reading its
parent's tag.

## On GCP

The same contract, carried by labels
([#1121](https://github.com/INTENTIUS/choudoufu/issues/1121)). A label
value cannot spell an address, so `tofu-address` holds a fixed-length
encoding of it, two SHA-256 prefixes for the block and the instance, which
a plan matches against the configuration and never decodes:

```
tofu-estate  = prod-networking
tofu-address = pbto3ksmyaajifkcwdi2kvn7ls-pbto3ksmyaajifkcwdi2kvn7ls
```

That is `google_compute_network.main`. `live/MARKERS.md`, "GCP: labels",
has the encoding precisely enough to compute it elsewhere. `tofu-slot`
works as on AWS, because GCP has server-named types whose `count` sets are
fungible.

The two recovery paths above hold, with one difference in the second. A
labelled type the server names is found by listing on the estate label
through Cloud Asset Inventory and matching the address label. GCP's
untaggable share is its network skeleton (networks, subnetworks, firewalls,
routes, routers, service accounts, custom roles), and like AWS's it is
declaration-carried: its identity is recomputed from the configuration's
`name`, `project` and location on every run. What it loses is governance
and the sweep: no label means nothing for the sweep to find an undeclared
one by, and the fence on every GCP type is the project, not the marker.

## Renaming

Rename the block, then rewrite the tag.

```
choudoufu live-mv aws_vpc.old aws_vpc.new
```

The tag write is the move. An honourable `moved` block is carried the
same way: discovery reads the marker under both of its addresses, and
the ordinary tags diff rewrites it to the new one in place - which is
what keeps the migration blocks published modules ship working. The
shapes that cannot be aliased are refused loudly, by the one predicate
lint and discovery share.

## Stripping a marker

Nothing in choudoufu prevents it. The tags live in your account and your
account's access controls protect them. A stripped marker hides the resource
from the next plan, which proposes a replacement beside it.

[`live/MARKERS.md`](https://github.com/INTENTIUS/choudoufu/blob/main/live/MARKERS.md)
is the normative spec. It covers the escaping rule, continuation tags and the
rename rule, and says which protections were tested rather than assumed.

## On Azure

The marker is the same tag pair, `tofu-estate` and `tofu-address`, in the
`tags` argument azurerm and azapi both accept
([#1122](https://github.com/INTENTIUS/choudoufu/issues/1122)). Three
things differ.

ARM tag keys and ARM ids are case-insensitive. The stamp writes the keys
lowercase and every reader folds case, so a configuration that sets
`Tofu-Estate` itself is checked as the marker and keeps its spelling.

Identity is the ARM id, and the configuration states it. An azurerm id is a
template over `name`, `resource_group_name` and the parents, generated from
azurerm's own id parsers into `live/azurerm-ids.json`; an `azapi_resource`
id is its `parent_id`, `type` and `name`. So the tag confirms ownership
rather than recovering the object, the first of the two paths above. Seven
untaggable azurerm types mint a GUID name when it is left out, and such an
instance is held by its record.

Untaggable is just as common. Of azurerm 5.10.0's 1,106 types, 719 have no
ARM tags map; of the 3,397 ARM types azapi 2.13.0 can declare, 2,366 take
no tags at their latest API version. An untaggable type whose id the
declaration supplies binds from the configuration, and a removed block of
one is found through its record. `live/READINESS.md`'s Azure section has
the tiers, and `live/MARKERS.md`'s "Granting an Azure estate" says which of
them the resource-group fence still covers.

Stripping a marker reads differently too. A stripped `tofu-estate` on AWS
makes the next plan propose a replacement beside the resource. On Azure the
resource still sits at its declared id, and creating there would be a PUT
over it, so the plan refuses it by name until it is adopted
(`policy { declared_untagged = "adopt" }`) or the tags are written back.
`live/azure/ADOPT.md` has the detail.
