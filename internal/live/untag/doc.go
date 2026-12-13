// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package untag is GitHub issue #67's apply-time half of the
// undeclared_tagged = "untag" verb: releasing one tag key from a live
// resource this estate owns but no configuration declares.
//
// internal/live/discovery/policy.go's applyOrphanPolicy already withholds
// such a resource from the sweep's destroy proposal and records why in the
// plan - the plan-time half, which needed no cloud write at all. What it
// could not do is release the tag, because an undeclared orphan has no
// configuration block for the ordinary plan graph to hang an update off
// of: OpenTofu's graph either destroys an orphan with no config or leaves
// it alone, nothing in between. This package is the "in between" - one
// provider round trip per resource, run once, after a real apply, outside
// the graph entirely. See internal/backend/local's LiveRun.AfterApply
// and internal/command/live_mode.go's liveRunner for where it is
// called from and why that is the one place a real apply, and never a
// plan, is known to have happened.
//
// Every write here follows internal/live/liveimport's own marker-only
// pattern (see that package's stamp.go, tags.go and labels.go):
// PlanResourceChange then ApplyResourceChange, with a change touching
// anything but the one key refused before ApplyResourceChange is ever
// called. The key comes off whichever map internal/live/substrate says the
// type's schema carries its marker in: the tags map on an AWS type,
// metadata[0].labels on a Kubernetes one (GitHub issue #1644). A
// manifest-declared Kubernetes object has no typed map for a plan to be
// confined to, so it is released by a label-delete merge patch through the
// caller's cluster client instead, dry-run first (GitHub issue #1656; see
// manifest.go), and refused by name when there is no client. It is duplicated
// rather than shared, the same choice liveimport made against
// internal/live/mv's identical shape and for the same reason: there is no
// exported seam to call through without exposing another package's private
// state for one caller, and every version is small enough to read on its
// own. The one part that is shared is the judgement of a co-change the
// provider keeps only in state (internal/live/cochange): the stamp and its
// release call the same function, so a release never refuses a co-change
// the stamp accepted on the same object.
package untag
