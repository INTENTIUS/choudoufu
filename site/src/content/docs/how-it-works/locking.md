---
title: Resource-level concurrency
description: Two applies to one estate can run together. choudoufu writes one record per resource, each with a conditional write.
prompt: >-
  Read https://intentius.io/choudoufu/how-it-works/locking/ and say which of
  our CI applies to one estate can run together. Change no files.
  Never apply or destroy (`choudoufu apply`, `choudoufu destroy`, `tofu apply`), approve a saved plan, or merge; never edit or remove an owner tag by hand.
---

OpenTofu and Terraform lock each state file. The lock protects the record of
ownership in that file, not the resources. choudoufu keeps one record per resource in a
[record store](../values/), so two applies that touch different resources can
run at the same time. A run's write to a record fails if another run wrote it
first, so no lock is needed.

## Two applies, one estate

Apply A changes `db` while apply B changes `dns`, in the same estate.

| | With a state lock | With the live backend |
|---|---|---|
| Apply A changes `db` | Takes the lock | Lands |
| Apply B changes `dns` | Runs after A releases the lock | Lands |
| A saved plan for `db`, made before A applied | Refused as stale | Refused before anything changes, naming `db` |
| An apply killed part way | `force-unlock` releases the lock | Leaves nothing to release, and `force-unlock` is rejected |

## What refused means

No run silently overwrites another's write. Two kinds of refusal hold that.

`choudoufu apply <planfile>` plans the live system again first. If the result
is not the approved plan, it stops with "The approved plan no longer matches
the live system", exit status 3, before anything changes.

A run that wrote a record after this one read it wins that record. The store
refuses this run's write with "Record store write conflict", naming the
resource and both versions. Every other record still gets its try, so one pass
shows every conflict. Re-plan and re-apply.

## The write

A create goes through only if nothing is there yet (`If-None-Match: *` on S3).
An update or a delete goes through only if the record is unchanged since the
run read it (`If-Match` with the version it read). Azure Blob Storage takes the
same two headers. GCS sends `ifGenerationMatch`, and a Kubernetes Secret is
written conditionally on its `resourceVersion`.

## What it does not do

A run that fails part way keeps the records it already wrote.

A record holds only what a read of the resource leaves out, such as a generated
password. An attribute the provider reads back has no record, so two plain
applies that change it without a saved plan are last writer wins at the cloud
API. So two runs on different resources are safe together. Serialise when two
runs may touch the same resource and neither uses a saved plan. A change that
reads another run's resource [counts as the same resource](https://github.com/INTENTIUS/choudoufu/blob/main/live/CONCURRENCY.md#when-one-change-reads-the-other). In
[terragucci](https://intentius.io/terragucci/concepts/locking-and-staleness/#with-choudoufu)
each wave holds the resources it changes, so applies to different resources of
one estate run at once.
