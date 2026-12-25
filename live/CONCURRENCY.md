# Two runs at once

What happens when two runs write one estate at the same time: no lock is held
across a run, and each race ends in a re-plan or a named collision.

No lock is held across a run. Ownership lives on the resources themselves, and
contention settles at the API being written to. Two simultaneous applies against one estate
resolve one of four ways.

| Race | Outcome |
|---|---|
| Two creates of the same client-named resource | The cloud's uniqueness constraint rejects the second. The loser re-plans, binds to the winner's resource, and comes back clean. |
| Two creates of the same server-assigned resource | Both are created. The next plan reports a marker collision naming both live IDs and refuses rather than guessing. A human deletes one. |
| Divergent in-place updates | Last writer wins at the API, unless a saved plan is refused ([below](#an-attribute-the-cloud-holds)). The next plan converges. |
| An update racing a destroy | The loser gets not-found, re-plans, and converges. |

No race orphans a resource silently. Each case is a clean re-plan or a named
collision.

The second race needs the next plan's list to show both objects. On AWS the
list is Cloud Control's, read from each service's own store. On GCP the
server-assigned labelled types are listed through their own services, and
[gcp/COMPATIBILITY.md](gcp/COMPATIBILITY.md#two-creates-of-one-server-assigned-object)
names the ones that are what the race tests; two others are bound from the
Cloud Asset Inventory index, which can miss the newer object. GCP list
consistency is claimed for Cloud Storage only. Every other GCP service
binds, consistency unmeasured.

A lock does not help with a crash mid-apply: a resource created and not yet
recorded is orphaned either way. Under markers the tag rode the create call,
so the resource is found again with nothing to unlock.

## The record store is not locked either

Records are the other thing two runs can both write. Every record write is one
conditional request, `If-None-Match: *` to create and `If-Match` with the
version read to update or delete, decided in one atomic step by S3 or a
cluster's API server, which keeps nothing afterwards.

| Race | Outcome |
|---|---|
| Two runs create the same record | One `PutObject` wins. The other is told by name, with both versions |
| Two runs update the same record | The first wins. The second fails with a named write conflict and changes nothing |
| An update racing a delete | The loser is told its version is not the store's (`412`, or `404` for a gone key) |
| Two runs change different resources | Both land: an apply writes only the records it changed ([tg-estate-overlap](https://github.com/INTENTIUS/terragucci/blob/8ad15b839f2c6c60219dc9483eba2cb2c9b63421/stack/harness/scenarios/tg-estate-overlap/scenario.json)) |

[Claim 2](smoke/claims/no-self-managed-locks.md) races two writers at the
wire, one named conflict per round, and kills an apply with `SIGKILL` for the
next run to finish. The last row is terragucci's `tg-estate-overlap`
scenario, cited in claim 2's AWS cell as `choudoufu/rows-overlap`: two pull
requests change different queues of one estate, both waves apply, and each
queue's record lands. Its row counts once terragucci records it on the release
the claims are about.

A dead run leaves nothing held, so `force-unlock` is refused: there is no
lock. The local store takes a lock file for one file write, and the next
writer breaks a stale one.

## An attribute the cloud holds

An ordinary resource's record holds its identity and what the cloud cannot
give back, and an unchanged record is not written. So two plain applies
changing an attribute the provider reads back are last-writer-wins at the
cloud API. `apply <planfile>` re-reads the live system and refuses, exit 3,
when one of its changes' before- or after-values moved since approval, unless
both runs re-read before either writes.
[STORAGE.md](STORAGE.md#requests) has the detail;
[claim 15](smoke/claims/apply-what-was-approved.md) races two saved plans on
one queue (steps 8-14 of `apply-what-was-approved`).

Two runs on different resources of one estate are safe together. Serialise
applies in CI when two runs may touch the same resource and neither uses a
saved plan. Two estates need none
([claim 13](smoke/claims/the-tag-is-the-boundary.md)).

## When one change reads the other

When one run changes a resource that another run's change reads, two plain
applies can both land. The dependent resource may keep the older value until
the next plan corrects it, and neither run reports it. A saved plan applied
after the other run is refused with exit status 3 if a known value it writes
has moved.

If both configurations already hold the reference, a change to the first
resource can change the second too. Treat the two runs as touching the same
resource and serialise them, or use saved plans.

`live/smoke/drafts/two-applies-one-depends-on-the-other.sh` is written for
this case and has no recorded run.
