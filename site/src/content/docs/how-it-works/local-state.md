---
title: The local state file
description: The state file each run writes on the machine that ran.
prompt: >-
  Read https://intentius.io/choudoufu/how-it-works/local-state/ and check whether
  this repository's CI uploads `.terraform/`. Change no files.
  Never apply or destroy (`choudoufu apply`, `choudoufu destroy`, `tofu apply`), approve a saved plan, or merge; never edit or remove an owner tag by hand.
---

By default, every run writes an ordinary state file, `.terraform/choudoufu-cache.tfstate`.
Ownership is never read from it. A default plan reads the live system, so a
fresh checkout or CI runner plans correctly.

Under `secrets = "refuse"` or `"ssm"` the file is written only when
`CHOUDOUFU_STATE_CACHE` names a path.

## The exit

Copy the file to `terraform.tfstate` and delete `estate.chdf.hcl`. Stock
OpenTofu runs with it ([Undo](../../docs/use/migrate/#undo)). It holds sensitive values in clear
([`live/STORAGE.md`](https://github.com/INTENTIUS/choudoufu/blob/main/live/STORAGE.md)).
