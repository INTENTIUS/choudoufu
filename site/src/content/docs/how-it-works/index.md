---
title: What it is
description: How choudoufu keeps ownership on the resources.
prompt: >-
  Read https://intentius.io/choudoufu/how-it-works/ and explain what choudoufu
  would change for the configuration in this repository. Change no files.
  Never apply or destroy (`choudoufu apply`, `choudoufu destroy`, `tofu apply`), approve a saved plan, or merge; never edit or remove an owner tag by hand.
---

Your org already has tags, governs who may write them and fences roles by them.
This is [ABAC](https://docs.aws.amazon.com/IAM/latest/UserGuide/introduction_attribute-based-access-control.html).
Most of your tooling finds its targets by asking the cloud for those tags.
OpenTofu remembers its targets in a state file, and a resource belongs to the
root whose state lists it. So ownership is kept twice, and every change of
owner has to be made in both.

choudoufu is a build of OpenTofu that asks. It finds each resource by its tags
and reads them before every action. The backend still keeps one record per
resource.

choudoufu is OpenTofu with ownership on the resources. A state file holds the
record of ownership. The state lock protects that record, not the resources.
Move the record onto the resource and that lock isn't needed.

Each taggable resource carries its estate's marker. The backend still keeps
one record per resource.

![What choudoufu keeps, and where](../../../assets/diagram-pieces.svg)

## Three words

An estate is one configuration and everything it owns, named once in
`estate.chdf.hcl`, the live backend.

A marker is a tag or label holding the estate name. The block address sits
beside it: a tag, a label, or on Kubernetes the
`choudoufu.intentius.io/tofu-address` annotation ([Identity](identity/)).

A record holds what a read of the live resource leaves out, such as a
generated password ([Records](values/)).

## The marker says what you own

A plan finds resources by marker and reads each one live. Any tool can list an
estate:

```
aws resourcegroupstaggingapi get-resources \
  --tag-filters Key=tofu-estate,Values=prod-networking

kubectl get configmaps,services -A -l tofu-estate=prod-networking
```

## Who it fits

An organisation that already governs who may write tags. Your IAM decides
who may write tags, and choudoufu inherits that answer.

## Your backend and the live backend

![The two parts of a state file, and where each goes on the live backend](../../../assets/diagram-split.svg)

| | With a backend block | With the live backend |
|---|---|---|
| Permission unit | the state file | each resource |
| To narrow access | split the state | write a policy |
| Two applies at once | take turns on the state lock | run together, [one conditional write per record](locking/) |
| The state file is lost | restore it from your backend's versioning | plan again: ownership is [on the resources](local-state/) |

## Two runs, and many roots

[Resource-level concurrency](locking/) covers two applies to one estate.
[One plan, one apply, across roots](across-estates/) covers one run over
several roots.

## Upstream

choudoufu forks and tracks [opentofu/opentofu](https://github.com/opentofu/opentofu)
under MPL-2.0. It is not affiliated with OpenTofu or the Linux Foundation,
owner of the OpenTofu trademark.
