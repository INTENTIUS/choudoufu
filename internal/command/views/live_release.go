// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package views

import (
	"encoding/json"
	"fmt"
	"strings"
)

// LiveReleaseFormat is the version of the `live-release -json` document.
// Readers check it before reading anything else.
const LiveReleaseFormat = "v1"

// The outcomes a resource or a record object can have in a
// [LiveReleaseDocument].
const (
	// LiveReleaseWould is a dry run's: the removal was read and planned and
	// would be made with -approve.
	LiveReleaseWould = "would_remove"
	// LiveReleaseRemoved is an -approve run's removal that landed.
	LiveReleaseRemoved = "removed"
	// LiveReleaseFailed is a removal that could not be planned or made. The
	// object is as it was, unless the detail says the write may have
	// partly landed.
	LiveReleaseFailed = "failed"
	// LiveReleaseKept is a record object an -approve run did not delete,
	// because a marker of this estate may still be in place.
	LiveReleaseKept = "kept"
)

// LiveReleaseDocument is the whole report of one `live-release` run, printed
// as one JSON document under -json and as text otherwise.
type LiveReleaseDocument struct {
	// Format is [LiveReleaseFormat].
	Format string `json:"live_release"`
	Estate string `json:"estate"`
	// Approve is whether the run was given -approve.
	Approve bool `json:"approve"`
	// Complete is true when nothing of this estate's is left to remove: no
	// resource failed, no instance went unread, and (under -approve) every
	// record object was deleted. A dry run is complete when -approve would
	// have nothing left over.
	Complete bool `json:"complete"`
	// Resources is every resource found carrying this estate's tofu-estate
	// marker, and every one that could not be checked, in address order.
	Resources []LiveReleaseResource `json:"resources"`
	// Unread is every declared instance this run could not read, whose type
	// can carry a marker.
	Unread []LiveReleaseUnread `json:"unread"`
	// Records is the record store objects under this estate's prefixes.
	Records LiveReleaseRecords `json:"records"`
}

// LiveReleaseResource is one resource's marker removal.
type LiveReleaseResource struct {
	// Address is the address the run found it at: the declared instance,
	// or the tofu-address an undeclared one carries. May be empty.
	Address string `json:"address"`
	Type    string `json:"type"`
	ID      string `json:"id"`
	// Keys are the marker keys removed, or that would be.
	Keys    []string `json:"keys"`
	Outcome string   `json:"outcome"`
	Detail  string   `json:"detail"`
}

// LiveReleaseUnread is one declared instance whose live object was not read.
type LiveReleaseUnread struct {
	Address string `json:"address"`
	Type    string `json:"type"`
	Reason  string `json:"reason"`
}

// LiveReleaseRecords is the record store half of the report.
type LiveReleaseRecords struct {
	// Prefixes are the key prefixes listed: the estate's records, outputs
	// and discovery hint. Empty when the root has no record_store.
	Prefixes []string `json:"prefixes"`
	// Objects is every object listed under them, in key order.
	Objects []LiveReleaseRecord `json:"objects"`
	// Kept says why an -approve run deleted none of them, or "".
	Kept string `json:"kept"`
}

// LiveReleaseRecord is one record store object.
type LiveReleaseRecord struct {
	Key     string `json:"key"`
	Outcome string `json:"outcome"`
	Detail  string `json:"detail,omitempty"`
}

// LiveRelease is live-release's output.
type LiveRelease interface {
	Report(doc LiveReleaseDocument)
	JSON(doc LiveReleaseDocument)
}

// NewLiveRelease returns live-release's view over view.
func NewLiveRelease(view *View) LiveRelease {
	return &liveReleaseHuman{view: view}
}

type liveReleaseHuman struct {
	view *View
}

// JSON prints doc as one JSON document.
func (v *liveReleaseHuman) JSON(doc LiveReleaseDocument) {
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		v.view.streams.Print(fmt.Sprintf("{\"error\": %q}\n", err.Error()))
		return
	}
	v.view.streams.Print(string(encoded) + "\n")
}

// Report prints doc as text.
func (v *liveReleaseHuman) Report(doc LiveReleaseDocument) {
	v.view.streams.Print(RenderLiveRelease(doc))
}

// RenderLiveRelease is the text report.
func RenderLiveRelease(doc LiveReleaseDocument) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Estate %q.\n\n", doc.Estate)

	fmt.Fprintf(&b, "Resources carrying this estate's markers: %d\n", len(doc.Resources))
	for _, r := range doc.Resources {
		name := r.Address
		if name == "" {
			name = r.Type
		}
		switch r.Outcome {
		case LiveReleaseFailed:
			fmt.Fprintf(&b, "  FAILED %s (%s %s): %s\n", name, r.Type, r.ID, r.Detail)
		default:
			fmt.Fprintf(&b, "  %s (%s %s): %s\n", name, r.Type, r.ID, strings.Join(r.Keys, ", "))
		}
	}
	if len(doc.Unread) > 0 {
		fmt.Fprintf(&b, "\nNot read, so not checked for markers: %d\n", len(doc.Unread))
		for _, u := range doc.Unread {
			fmt.Fprintf(&b, "  %s: %s\n", u.Address, u.Reason)
		}
	}

	b.WriteString("\n")
	if len(doc.Records.Prefixes) == 0 {
		b.WriteString("No record store: no records to delete.\n")
	} else {
		fmt.Fprintf(&b, "Record objects under %s: %d\n", strings.Join(doc.Records.Prefixes, ", "), len(doc.Records.Objects))
		for _, o := range doc.Records.Objects {
			switch o.Outcome {
			case LiveReleaseFailed:
				fmt.Fprintf(&b, "  FAILED %s: %s\n", o.Key, o.Detail)
			default:
				fmt.Fprintf(&b, "  %s\n", o.Key)
			}
		}
	}

	b.WriteString("\n")
	removed, failed := 0, 0
	for _, r := range doc.Resources {
		switch r.Outcome {
		case LiveReleaseRemoved:
			removed++
		case LiveReleaseFailed:
			failed++
		}
	}
	deleted := 0
	for _, o := range doc.Records.Objects {
		if o.Outcome == LiveReleaseRemoved {
			deleted++
		}
	}
	switch {
	case !doc.Approve:
		b.WriteString("Nothing has been changed. Rerun with -approve to remove the markers, then the records.\n")
	case doc.Complete:
		fmt.Fprintf(&b, "Removed the markers from %d resource(s) and deleted %d record object(s). No resource was changed in any other way.\n", removed, deleted)
	default:
		fmt.Fprintf(&b, "Removed the markers from %d resource(s); %d failed. Deleted %d record object(s).\n", removed, failed, deleted)
		if doc.Records.Kept != "" {
			fmt.Fprintf(&b, "The records were kept: %s\n", doc.Records.Kept)
		}
		b.WriteString("Fix what failed and run the command again. It finishes the job.\n")
	}
	return b.String()
}
