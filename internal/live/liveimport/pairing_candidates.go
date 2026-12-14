// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/intentius/choudoufu/pkg/adoption"
)

// A listing can still hold an object its service has deleted: Cloud Asset
// keeps a deleted alert policy for days after the Monitoring API stops
// listing it. Several listed objects that match a block are then one live
// object and the ones that are gone, and one to one or nothing would ask
// the person to pick among objects that are not there.
//
// So before a block settles ambiguous on a bounded list of listed
// candidates, each candidate is read through its provider by its import
// id, the same import and read that confirms a pair ([pairing.readPaired]).
// A candidate the provider finds no object for is dropped. One left pairs,
// and its pair says how many others were gone; two or more stay ambiguous
// with the live ones alone; none leaves the block unmatched. A read that
// fails for another reason keeps its candidate, and the reason says so.

// maxCandidateReads is how many listed candidates of one block pairing
// reads through their provider to drop the ones that are gone
// ([pairing.confirmCandidates]); a block with more stays ambiguous on its
// listing, unread, and the reason gives the count.
const maxCandidateReads = 8

// keepLine closes an ambiguous block's reason.
const keepLine = " Keep the right one's line."

// candidateRead is one candidate's import and read by its import id: gone
// when the provider found no object, why when the read failed otherwise,
// and the object read when it found one.
type candidateRead struct {
	got      liveObject
	why      string
	gone     bool
	noImport bool
}

// confirmCandidates drops from an ambiguous st the listed candidates its
// provider reads as gone, and settles st on the rest. It leaves st as it
// was without a provider to read with, without the type's schema, for a
// type its provider imports nothing of, and for fewer than two candidates.
func (pg *pairing) confirmCandidates(st *pairState) {
	if st.settled != "ambiguous" || len(st.candidates) < 2 || pg.req.Live == nil {
		return
	}
	if schema, ok := pg.req.Schemas[st.typeName]; !ok || schema.Block == nil {
		return
	}
	if len(st.candidates) > maxCandidateReads {
		st.say(fmt.Sprintf(" The provider's read confirms at most %d listed candidates of one block, and %d are listed here, so each stays a candidate unread.", maxCandidateReads, len(st.candidates)))
		return
	}
	var live, gone []*adoption.Node
	var failed []string
	for _, n := range st.candidates {
		id := pg.candidateImportID(st, n)
		if id == "" {
			// No import id to read it by: it stays, as the listing has it.
			live = append(live, n)
			continue
		}
		r := pg.readCandidate(st, id)
		switch {
		case r.noImport:
			// Its provider imports nothing of the type, so no candidate is
			// adopted by an import whatever the reads say.
			return
		case r.gone:
			gone = append(gone, n)
		case r.why != "":
			failed = append(failed, strings.TrimSuffix(r.why, "."))
			live = append(live, n)
		default:
			live = append(live, n)
		}
	}
	failedNote := ""
	for _, why := range failed {
		failedNote += " " + why + ", so it stays a candidate."
	}
	if len(gone) == 0 {
		st.say(failedNote)
		return
	}
	for _, n := range gone {
		pg.goneNodes[n.ID] = true
	}
	on := st.on
	if on == "" {
		on = "its configuration"
	}
	switch len(live) {
	case 0:
		st.settled, st.candidates, st.on = "unmatched", nil, ""
		st.reason = fmt.Sprintf("%d listed %s match %s, and %s gone: %s. Pair it from a log or by hand.", len(gone), objects(len(gone)), on, eachOrIt(len(gone)), goneWhy(len(gone)))
	case 1:
		st.settled, st.candidates, st.reason = "", nil, ""
		pg.settle(st, live, fmt.Sprintf("%s; %d other listed %s that match %s gone: %s", on, len(gone), objects(len(gone)), isAre(len(gone)), goneWhy(len(gone))), "")
		if st.settled == "claim" && st.candidateID != nil {
			st.id = pg.candidateImportID(st, live[0])
		}
		if st.settled == "claim" && len(failed) > 0 {
			st.on += "; " + strings.ToLower(failed[0][:1]) + failed[0][1:] + ", so this pair rests on the listing"
		}
	default:
		total := len(st.candidates)
		st.candidates = live
		if prefix := strconv.Itoa(total) + " "; strings.HasPrefix(st.reason, prefix) {
			st.reason = strconv.Itoa(len(live)) + " " + strings.TrimPrefix(st.reason, prefix)
		}
		said := fmt.Sprintf(" %d other listed %s that matched %s gone: %s.%s", len(gone), objects(len(gone)), isAre(len(gone)), goneWhy(len(gone)), failedNote)
		st.say(said)
	}
}

// candidateImportID is the import id candidate n of st would pair with, or
// "" when it gives none.
func (pg *pairing) candidateImportID(st *pairState, n *adoption.Node) string {
	if st.candidateID != nil {
		id, ok := st.candidateID(n)
		if !ok {
			return ""
		}
		return id
	}
	id, _ := pg.nodeID(n, st.typeName, st.cfnType)
	return id
}

// say adds said to an ambiguous st's reason, before the line that closes
// it.
func (st *pairState) say(said string) {
	if rest, ok := strings.CutSuffix(st.reason, keepLine); ok {
		st.reason = rest + said + keepLine
		return
	}
	st.reason += said
}

// readCandidate is the import and read of a candidate of st by id, read
// once a run.
func (pg *pairing) readCandidate(st *pairState, id string) candidateRead {
	key := st.typeName + "\x00" + id
	if r, ok := pg.candidateReads[key]; ok {
		return r
	}
	var r candidateRead
	provider, err := pg.req.Live.ConfiguredProvider(pg.ctx, st.provider.Addr)
	if err != nil {
		r.why = fmt.Sprintf("its provider configuration %s could not be configured: %s", st.provider.Name, err)
	} else {
		pg.candidateReadCount++
		r.got, r.why, r.gone, r.noImport = importRead(pg.ctx, provider, pg.req.Schemas[st.typeName], st.typeName, id)
	}
	pg.candidateReads[key] = r
	return r
}

// candidateReadOf returns the read of st's paired object made while its
// candidates were confirmed, when one found it.
func (pg *pairing) candidateReadOf(st *pairState) (liveObject, bool) {
	if st.node == nil {
		return liveObject{}, false
	}
	r, ok := pg.candidateReads[st.typeName+"\x00"+st.id]
	if !ok || r.gone || r.noImport || r.why != "" {
		return liveObject{}, false
	}
	return r.got, true
}

// candidateNote is the report's note on the candidates read, or "".
func (pg *pairing) candidateNote() string {
	if pg.candidateReadCount == 0 {
		return ""
	}
	n := len(pg.goneNodes)
	if n == 0 {
		return fmt.Sprintf("Read %d listed candidate(s) of ambiguous blocks through their provider by import id, and the provider found each one.", pg.candidateReadCount)
	}
	return fmt.Sprintf("Read %d listed candidate(s) of ambiguous blocks through their provider by import id. %d listed %s gone: the listing still held %s after the provider stopped finding %s, so %s dropped from the candidates.", pg.candidateReadCount, n, objectIsAre(n), themIt(n), themIt(n), theyWasWere(n))
}

func objects(n int) string {
	if n == 1 {
		return "object"
	}
	return "objects"
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func objectIsAre(n int) string {
	return objects(n) + " " + isAre(n)
}

func eachOrIt(n int) string {
	if n == 1 {
		return "it is"
	}
	return "each is"
}

func themIt(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func theyWasWere(n int) string {
	if n == 1 {
		return "it was"
	}
	return "they were"
}

// goneWhy says how candidates are known to be gone.
func goneWhy(n int) string {
	if n == 1 {
		return "the provider's read of its import id found no object, and the listing still held it"
	}
	return "the provider's read of each one's import id found no object, and the listing still held them"
}
