---
title: What it is
description: How choudoufu keeps ownership on the resources.
prompt: >-
  Read https://intentius.io/choudoufu/how-it-works/ and explain what choudoufu
  would change for the configuration in this repository. Change no files.
  Never apply or destroy (`choudoufu apply`, `choudoufu destroy`, `tofu apply`), approve a saved plan, or merge; never edit or remove an owner tag by hand.
---

OpenTofu decides what it owns from state. The tool's idea of ownership and your
ABAC policy are two separate records that can disagree. choudoufu keeps its own
marker on each taggable resource, and records hold the rest.

![What choudoufu keeps, and where](../../../assets/diagram-pieces.svg)

## Three words

An estate is one configuration and everything it owns, named once in
`estate.chdf.hcl`, the live backend. One plan can cover
[several](across-estates/).

A marker is a tag or label holding the estate name. The block address sits
beside it ([Identity](identity/)).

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

## Your backend and the live backend

![The two parts of a state file, and where each goes on the live backend](../../../assets/diagram-split.svg)

| | With a backend block | With the live backend |
|---|---|---|
| Permission unit | the state file | each resource |
| To narrow access | split the state | write a policy |
| Losing the state file | restore it from your backend's versioning | plan again, since the file is a [cache](cache/) |
| Two applies at once | take turns | [run together](locking/) |

## Your ABAC policy

On AWS, IAM conditions on `tofu-estate` scope a role to one estate
([Gate](../aws/gate/)). [GCP](../gcp/gate/), [Azure](../azure/gate/) and
[Kubernetes](../kubernetes/gate/) have their own fences.

## Upstream

choudoufu forks and tracks [opentofu/opentofu](https://github.com/opentofu/opentofu)
under MPL-2.0. It is not affiliated with OpenTofu or the Linux Foundation,
owner of the OpenTofu trademark.
