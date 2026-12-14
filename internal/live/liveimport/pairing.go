// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/foreign"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/providerscope"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
	"github.com/intentius/choudoufu/pkg/registry"
)

// Pairing (GitHub issue #2445; ruled a mode of live-import,
// `live-import -pair-out=FILE -index-store=DIR`): the declared instances of
// one root are paired with the objects one local index version lists, and
// the pairs are written as a `pairs v1` file for live-import -ids to check.
// Nothing here writes to the cloud. Its reads are the caller's: the
// [ModelSource] (Cloud Control GetResource) for listed objects, and the
// providers in [PairingRequest.Live] for the pairs themselves.
//
// Pairing runs in rounds ([pairing.walk]). Each round resolves identity with
// the data sources read before pairing and with every confirmed pair's
// object as its provider read it, so ids built from the caller's account,
// from a parent's attribute, or inside a for_each over another block's
// instances render once what they read is known. A data source pairing
// cannot read (another root's state on a platform that is gone) is unknown:
// what depends on it does not render, and everything else still does.
//
// An instance pairs when:
//
//   - its import id renders, from configuration or from its paired
//     parents, and exactly one listed object of its type translates to it;
//     or no listed object does, or its type is not listed at all, and the
//     provider's read of that id finds the object (the id is the
//     configuration's own, so it names that object or none);
//   - its id is assigned by the cloud, and what its configuration says
//     about it picks exactly one listed object: its content-match row's
//     arguments ([foreign.MatchArguments]), its tags with the provider's
//     default_tags merged in, or, failing both, its arguments that read a
//     paired parent together with its plain ones ([pairing.byEvidence]).
//     A listing that does not carry a property or the tags is completed by
//     reading the listed objects one by one, within a bound. Tags alone
//     never pair: the one object they pick is reported under
//     needs_confirmation, and its line kept by hand pairs it.
//
// Every pair is read through its provider: a read that finds no object, or
// an object another owner's markers name, undoes it.
//
// One to one or nothing: two candidates, or one object two instances could
// claim, gives no pair, and every candidate is reported with the line that
// would settle it by hand. An object whose markers name another owner is in
// the way and never paired; one already carrying this estate's marker at
// the instance's address is reported as already owned.

// PairingFormatVersion is the report's "pairing" value.
const PairingFormatVersion = "v1"

// PairingProvider is one provider configuration as pairing sees it: where
// its block is, and the region and scope it runs in.
type PairingProvider struct {
	Addr addrs.AbsProviderConfig
	// Name is how the report names it: "aws", "aws.replica",
	// "module.net.aws".
	Name string
	File string
	Line int
	// Region is the block's literal region (or its static value), else the
	// environment's. Account is the scope id of the listing that holds its
	// objects: on AWS the account its credentials resolve to, or the
	// account of the role it assumes; on Kubernetes the cluster its
	// configuration reaches, as the listing names it. Either is empty when
	// not known, and Why then says why. A family whose objects are not
	// listed by region leaves Region empty.
	Region  string
	Account string
	Why     string
}

// PairingRequest is what [PairDeclared] pairs.
type PairingRequest struct {
	// Config is the root, loaded with the root variable values a plan here
	// would use.
	Config *configs.Config
	// Estate is the estate the root's plans run under.
	Estate string

	// Index is the version read, and IndexScope, IndexName, IndexStore and
	// IndexNote name it for the report ([ChooseIndexVersion]).
	Index      *adoption.IndexVersion
	IndexScope string
	IndexName  string
	IndexStore string
	IndexNote  string

	// RootAccount is the scope id the root's default configuration of the
	// listing's provider resolves to (an AWS account, a Kubernetes
	// cluster). A listing of another scope is refused.
	RootAccount string
	// Providers answers for each provider configuration a declared instance
	// uses.
	Providers func(addrs.AbsProviderConfig) PairingProvider
	// Models reads a Cloud Control model; nil refuses the types that need
	// one, as -adopt does.
	Models ModelSource
	// Roster is the registry roster; nil means [registry.Embedded].
	Roster *registry.Roster

	// Schemas are the providers' managed resource type schemas, and
	// DataResults the data sources the identity data-read phase read, as
	// a live plan hands them to identity resolution. Either may be nil.
	Schemas     map[string]providers.Schema
	DataResults map[string]cty.Value
	// Live configures providers to read paired objects with (an import by
	// id and a read, as -ids does). A read confirms a pair, and the object
	// it returns renders the ids and expansions that depend on it in the
	// next round. Nil reads nothing: ids built from parents then render
	// from the parents' paired ids alone.
	Live Providers

	// DataWaits says, for each data source block the data reads did not
	// answer, what its value waits for, keyed by the block's configuration
	// address (data.terraform_estate_outputs.platform,
	// module.app.data.x.y). An instance whose id does not render and whose
	// arguments reach such a block is reported with that sentence in place
	// of "pair it by hand" ([dataWaitReason]). Nil when every read
	// answered.
	DataWaits map[string]string

	// DataUnread names each data source the data reads left unread, keyed
	// by the block's configuration address, with the reason (a backend
	// that cannot be reached, a read the provider refused). The values of
	// those blocks alone are unknown; every other read is in DataResults.
	// The report notes each block once.
	DataUnread map[string]string
	// DataUnreadAfter names, for each block in DataUnread that was left
	// unread because it reads another unread block, that block's address.
	// The report names such a block in the line of the read it follows
	// from.
	DataUnreadAfter map[string]string

	// PairsPath is the pairs file as named on the command line, and
	// Existing its current content, nil when there is none.
	PairsPath string
	Existing  []byte
}

// PairingResult is the report and the pairs file to write.
type PairingResult struct {
	Report views.LiveImportPairingReport
	File   []byte
}

// existingLine is one resource line of the pairs file a run starts from.
type existingLine struct {
	raw  []byte
	pair Pair
}

// readExistingPairs parses the pairs file a re-run starts from, and keeps
// every resource line's bytes as written.
func readExistingPairs(name string, data []byte) ([]existingLine, error) {
	if data == nil {
		return nil, nil
	}
	if _, err := ParsePairs(name, bytes.NewReader(data)); err != nil {
		return nil, err
	}
	var out []existingLine
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	sawHeader := false
	lineNo := 0
	for sc.Scan() {
		lineNo++
		raw := sc.Bytes()
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		if !sawHeader {
			sawHeader = true
			continue
		}
		var p Pair
		if err := strictUnmarshal(bytes.TrimSpace(raw), &p); err != nil {
			return nil, fmt.Errorf("%s:%d: not a pair: %s", name, lineNo, err)
		}
		addr, diags := addrs.ParseAbsResourceInstanceStr(p.Address)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s:%d: %q is not a resource instance address", name, lineNo, p.Address)
		}
		p.Addr = addr
		p.Line = lineNo
		out = append(out, existingLine{raw: append([]byte(nil), raw...), pair: p})
	}
	return out, sc.Err()
}

// pairState is one declared instance as pairing settles it.
type pairState struct {
	d        declaredInstance
	typeName string
	cfnType  string
	provider PairingProvider
	bucket   string // listed type and location of its candidates

	// settled is one of the report groups once decided: "paired", "owned",
	// "ambiguous", "unmatched", "not_listed", "outside", "cannot_tell".
	settled string
	reason  string
	on      string
	// cannotTellKinds are the unobserved kinds a "cannot_tell" state's
	// objects would be ([pairing.cannotTell]).
	cannotTellKinds []string
	// tellKinds and tellWhy are the same for this round alone: a block
	// whose kind the listing names by no row, under a coverage entry for
	// every other kind that does not cover ([pairing.settleUnfound]).
	tellKinds  []string
	tellWhy    string
	node       *adoption.Node
	id         string
	candidates []*adoption.Node

	// formula is set for an instance whose id is built from its parents,
	// settled in a later round.
	formula *identity.Formula

	// final is set when placement settled the instance for good (outside
	// the listing, not importable); every other instance is matched again
	// each round until it pairs. unlisted is why its type has no candidate
	// bucket, when it has none: such an instance pairs only on an id
	// rendered from configuration, which the provider's read confirms.
	final    bool
	unlisted string
	// read is set once the paired object has been read through its
	// provider, confirmed is set when that read found it.
	read      bool
	confirmed bool
	// needsRead is set on a pair with no listed object behind it: it
	// stands only if the provider's read finds the object.
	needsRead bool
	// release is set for a block of a release provider, paired on its
	// release records ([pairing.byRelease]).
	release bool
	// stateFrom is the old state file's "from" a pair was made on, when it
	// was made on one ([pairing.byState]).
	stateFrom string
	// tagsOnly holds the tags a claim was made on when they were its only
	// evidence: such a claim is asked of the person, never paired.
	tagsOnly map[string]string
	// rests is, by argument, the paired instances whose read an argument
	// was answered from this round ([siblingEval]).
	rests map[string][]string
	// candidateID is the import id a listed candidate of st pairs with,
	// for a match whose pair renders its id otherwise than the listed
	// object translates ([pairing.byProperties]); nil for the listed
	// object's own id.
	candidateID func(*adoption.Node) (string, bool)
}

// rest records that st's argument arg was answered from the reads of the
// paired instances on.
func (st *pairState) rest(arg string, on []string) {
	if len(on) == 0 {
		return
	}
	if st.rests == nil {
		st.rests = map[string][]string{}
	}
	st.rests[arg] = on
}

// source names where a pair came from, for a report line.
func (st *pairState) source() string {
	if st.node != nil {
		return "index node " + st.node.ID
	}
	return "an id rendered from configuration"
}

// nodeField is f of st's listed object, or "" for a pair on a rendered id.
func (st *pairState) nodeField(f func(*adoption.Node) string) string {
	if st.node == nil {
		return ""
	}
	return f(st.node)
}

type pairing struct {
	ctx     context.Context
	req     PairingRequest
	roster  *registry.Roster
	account string
	// fam is the family the listing is of ([listingFamilyOf]).
	fam listingFamily
	// res resolves identity and lists instances the way -ids does.
	res *rootResolver

	buckets map[string][]*adoption.Node
	// byListed is every listed object a block can be paired with, by
	// listed type, and covered every listed type the version read.
	byListed map[string][]*adoption.Node
	covered  []string
	// held counts the listed objects a controller holds, which are never
	// candidates ([listingFamily.heldBy]); manifest is the types whose
	// listed type is their manifest's.
	held     int
	manifest map[string]bool
	// releases is every release record the listing holds, by the
	// release's key ([releaseRule]).
	releases map[string][]*adoption.Node
	// aliases is the listing's other spellings of its scope
	// ([listingFamily.scopeAliases]), read once.
	aliases  map[string]string
	coverage map[string]adoption.CoverageEntry
	ids      map[string][2]string // tfType\x00node -> id, why

	// paired is every object a settled pair holds, by [pairState.objectKey].
	paired map[string]*pairState
	byAddr map[string]*pairState
	kept   map[string]existingLine
	// fromState is, by address, the id an old state file's line of the
	// pairs file gives it: evidence the provider's read must confirm.
	fromState map[string]Pair

	rootRegion string
	uncovered  map[string]views.LiveImportPairingProvider

	// managed is every confirmed pair's object as its provider read it, by
	// address: identity resolution's ManagedResults for the next round.
	managed map[string]cty.Value
	// contested is every object two instances claimed, in any round, with
	// the addresses that claimed it; restart asks for a new walk.
	contested map[string][]string
	restart   bool

	// modelReads caches the listed objects read one by one (Cloud Control
	// GetResource), by node id; modelErrs is why a read failed.
	modelReads  map[string]map[string]any
	modelErrs   map[string]string
	objectReads int

	// patterns caches [generatedNamePattern] by address; nil means none.
	patterns map[string]*namePattern

	// keptReads is every kept line's object read this walk for an id built
	// from it ([pairing.keptAttr]), by address.
	keptReads map[string]keptRead

	// platformMade counts the listed objects left out because the listing
	// says the platform made them ([listedPlatformMade]).
	platformMade int

	// namedReads caches the reads of a same-named data source that answer
	// an id ([pairing.byNamedRead]), by type and the arguments read with.
	namedReads map[string]namedRead

	// candidateReads caches the reads of ambiguous blocks' listed
	// candidates by type and import id ([pairing.confirmCandidates]),
	// candidateReadCount counts them, and goneNodes is every listed
	// object such a read found gone, by node id.
	candidateReads     map[string]candidateRead
	candidateReadCount int
	goneNodes          map[string]bool
}

// PairDeclared pairs req.Config's declared instances with req.Index and
// returns the report and the pairs file. It writes nothing.
func PairDeclared(ctx context.Context, req PairingRequest) (*PairingResult, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	fail := func(summary, detail string) (*PairingResult, tfdiags.Diagnostics) {
		return nil, diags.Append(tfdiags.Sourceless(tfdiags.Error, summary, detail))
	}
	switch {
	case req.Config == nil || req.Config.Module == nil:
		return fail("No configuration", "Pairing reads the declared instances of the root in the working directory, and there is no configuration here.")
	case req.Index == nil:
		return fail("No index version", "Pairing needs one index version to pair with.")
	}
	fam, ok := listingFamilyOf(req.Index.Substrate())
	if !ok {
		return fail("Not a listing pairing reads", fmt.Sprintf("Pairing reads a cloud listing of %s, and index version %s has scope %s.", pairedFamilies(), req.IndexName, req.Index.Stamp.ScopeKey))
	}
	account := req.Index.ScopeID()
	noun := fam.scopeNoun
	if req.RootAccount == "" {
		return fail(strings.ToUpper(noun[:1])+noun[1:]+" not known", fam.rootUnknown)
	}
	if account != req.RootAccount {
		return fail("Listing of another "+noun, fmt.Sprintf("Index version %s lists %s %s, and this root's %s %s %s. A listing of another %s pairs nothing here, so nothing was written. List %s %s, or run in the root whose %s %s %s.", req.IndexName, noun, account, fam.reach, noun, req.RootAccount, noun, noun, req.RootAccount, strings.Replace(fam.reach, "resolve to", "reach", 1), noun, account))
	}

	existing, err := readExistingPairs(req.PairsPath, req.Existing)
	if err != nil {
		return fail("Cannot read the pairs file", fmt.Sprintf("%s. Pairing keeps every log and hand line of the file it rewrites, so it does not overwrite a file it cannot read. Nothing was written.", err))
	}

	roster := req.Roster
	if roster == nil {
		r, err := registry.Embedded()
		if err != nil {
			return fail("No registry roster", err.Error())
		}
		roster = r
	}

	pg := &pairing{
		ctx:       ctx,
		req:       req,
		roster:    roster,
		account:   account,
		fam:       fam,
		buckets:   map[string][]*adoption.Node{},
		byListed:  map[string][]*adoption.Node{},
		manifest:  map[string]bool{},
		releases:  map[string][]*adoption.Node{},
		coverage:  map[string]adoption.CoverageEntry{},
		ids:       map[string][2]string{},
		paired:    map[string]*pairState{},
		byAddr:    map[string]*pairState{},
		kept:      map[string]existingLine{},
		fromState: map[string]Pair{},

		contested:  map[string][]string{},
		modelReads: map[string]map[string]any{},
		modelErrs:  map[string]string{},
	}
	for _, c := range req.Index.Coverage {
		pg.coverage[c.ListedType+"\x00"+c.Location] = c
	}
	for i := range req.Index.Nodes {
		n := &req.Index.Nodes[i]
		if n.ListedType == "" || n.NativeID == "" {
			continue
		}
		if fam.release != nil {
			if key, _, _, ok := fam.release.record(n); ok {
				pg.releases[key] = append(pg.releases[key], n)
			}
		}
		if fam.heldBy != nil && fam.heldBy(n) != "" {
			pg.held++
			continue
		}
		// Any family's listing may say the platform made an object (a
		// cluster's add-ons, a service-linked role): it is never a
		// candidate.
		if listedPlatformMade(n) != "" {
			pg.platformMade++
			continue
		}
		key := n.ListedType + "\x00" + n.Location
		pg.buckets[key] = append(pg.buckets[key], n)
		pg.byListed[n.ListedType] = append(pg.byListed[n.ListedType], n)
	}
	for _, l := range existing {
		typeName := l.pair.Addr.Resource.Resource.Type
		if l.pair.FromKind() == PairFromState && generatedLogged(l.pair, typeName) == "" && unprovenLoggedID(l.pair, typeName) == "" {
			pg.fromState[l.pair.Addr.String()] = l.pair
		}
		if !regeneratedPair(l.pair) && generatedLogged(l.pair, typeName) == "" {
			pg.kept[l.pair.Addr.String()] = l
		}
	}

	var root PairingProvider
	if req.Providers != nil {
		root = req.Providers(fam.rootProvider())
	}
	pg.rootRegion = root.Region
	pg.res = newRootResolver(req.Config, fam.cloud(account, root), req.DataResults)
	pg.res.schemas = familySchemas(req.Config, fam, req.Schemas)

	// Rounds to a fixpoint. Each round resolves identity with what the
	// paired objects' reads gave, which renders ids and expands blocks the
	// round before could not; an object two instances come to claim in
	// different rounds restarts the walk with that object held by neither.
	var states []*pairState
	var instances []declaredInstance
	var undetermined []undeterminedBlock
	for attempt := 0; ; attempt++ {
		states, instances, undetermined = pg.walk(ctx)
		if !pg.restart || attempt >= len(req.Index.Nodes)+len(states) {
			break
		}
	}

	rep := views.LiveImportPairingReport{
		Pairing:   PairingFormatVersion,
		PairsFile: req.PairsPath,
		Estate:    req.Estate,
		Index: views.LiveImportPairingIndex{
			Scope:   req.IndexScope,
			Version: req.IndexName,
			Account: account,
			Regions: req.Index.Locations(),
			Store:   req.IndexStore,
			Chosen:  req.IndexNote,
		},
		Paired:            []views.LiveImportPairingPaired{},
		Ambiguous:         []views.LiveImportPairingInstance{},
		NeedsConfirmation: []views.LiveImportPairingConfirm{},
		Unmatched:         []views.LiveImportPairingInstance{},
		Unclaimed:         []views.LiveImportPairingNode{},
		NotListed:         []views.LiveImportPairingNotListed{},
		OutsideListing:    []views.LiveImportPairingOutside{},
		Kept:              []views.LiveImportPairingKept{},
		Overruled:         []views.LiveImportPairingKept{},
		Uncovered:         []views.LiveImportPairingProvider{},
		Owned:             []views.LiveImportPairingPaired{},
		Undecided:         []views.LiveImportPairingUndecided{},
		Notes:             []string{},
	}
	for _, u := range undetermined {
		rep.Undecided = append(rep.Undecided, views.LiveImportPairingUndecided{Address: u.Address, Reason: u.Reason})
	}
	uncovered := pg.uncovered
	if n := len(pg.modelReads); n > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("Read %d listed object(s) one by one for the properties and tags their listing did not carry.", n))
	}
	rep.Notes = append(rep.Notes, unreadNotes(pg.req.DataUnread, pg.req.DataUnreadAfter)...)
	if n := len(pg.namedReads); n > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("Read %d object(s) through their provider's data source of the same name, with the name and parent their block gives, for the id their type is imported by.", n))
	}
	if note := pg.candidateNote(); note != "" {
		rep.Notes = append(rep.Notes, note)
	}
	if pg.objectReads > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("Read %d paired object(s) through their provider, to confirm them and to render the ids that depend on them.", pg.objectReads))
	}
	if pg.platformMade > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("Left out %d listed object(s) the platform made itself, as the listing's platformMade fact says: no block is paired with one.", pg.platformMade))
	}
	if pg.held > 0 {
		madeBy := "a controller made (an owner reference, a Helm release's annotation, or one of Helm's release records)"
		if fam.heldNote != "" {
			madeBy = fam.heldNote
		}
		rep.Notes = append(rep.Notes, fmt.Sprintf("Left out %d listed object(s) %s: no block is paired with one.", pg.held, madeBy))
	}

	// The pairs to write, kept lines first and winning.
	type written struct {
		st   *pairState
		pair Pair
	}
	var listing []written
	for _, st := range states {
		if st.settled == "paired" {
			from := PairFromConfig
			if st.node != nil {
				from = PairFromIndex + ":" + st.node.ID
			}
			if st.stateFrom != "" {
				from = st.stateFrom
			}
			listing = append(listing, written{st: st, pair: Pair{Address: st.d.Addr.String(), ID: st.id, From: from}})
		}
	}
	listingByAddr := map[string]written{}
	listingByObject := map[string]written{}
	for _, w := range listing {
		listingByAddr[w.pair.Address] = w
		listingByObject[w.st.typeName+"\x00"+w.pair.ID] = w
	}
	suppressed := map[string]bool{}
	// A log or show -json line is a claim about some deployment of some
	// folder. Where the listing pairs the address with another object, on
	// what this folder's configuration says of it, or pairs the line's
	// object with another address, the configuration wins: the line is not
	// written, and is reported under overruled. A hand line is a person's
	// decision and is always kept.
	overruled := map[int]bool{}
	for i, l := range existing {
		if !readFromSource(l.pair) {
			continue
		}
		addr := l.pair.Addr.String()
		// A generated value's logged id is not its value: the line is
		// never kept, and the address is settled as with no log.
		why := generatedLogged(l.pair, l.pair.Addr.Resource.Resource.Type)
		switch w, ok := listingByAddr[addr]; {
		case why != "":
		case ok && w.pair.ID == l.pair.ID:
			// The same id, and -ids refuses it from a log for a type whose
			// logged id is not proven to be its import id; from the listing
			// it is carried. A log never leaves a pair worse than no log.
			if u := unprovenLoggedID(l.pair, l.pair.Addr.Resource.Resource.Type); u != "" {
				why = fmt.Sprintf("%s The listing pairs %s with the same id (%s, on %s), which -ids takes. The listing pair is written in its place.", u, addr, w.st.source(), w.st.on)
			}
		case ok:
			why = fmt.Sprintf("The listing pairs %s with id %q (%s, on %s); this line names %q, which this folder's configuration does not pick. The listing pair is written in its place.", addr, w.pair.ID, w.st.source(), w.st.on, l.pair.ID)
		default:
			if w, ok := listingByObject[l.pair.Addr.Resource.Resource.Type+"\x00"+l.pair.ID]; ok && w.pair.Address != addr {
				why = fmt.Sprintf("The listing pairs this object with %s (%s, on %s), so this folder's configuration gives it to another address. The line is not written.", w.pair.Address, w.st.source(), w.st.on)
			}
		}
		if _, ok := listingByAddr[addr]; !ok && why == "" && l.pair.FromKind() == PairFromState {
			why = pg.stateUnused(l.pair)
		}
		if why == "" {
			continue
		}
		overruled[i] = true
		rep.Overruled = append(rep.Overruled, views.LiveImportPairingKept{Address: l.pair.Address, ID: l.pair.ID, From: l.pair.From, Conflict: why, Line: l.pair.Line, IDProof: string(loggedIDProof(l.pair, l.pair.Addr.Resource.Resource.Type))})
	}
	// An address a kept line pairs is paired: it is listed under kept, and
	// never again as ambiguous, unmatched or not listed.
	keptAddr := map[string]bool{}
	for i, l := range existing {
		if regeneratedPair(l.pair) || overruled[i] {
			continue
		}
		keptAddr[l.pair.Addr.String()] = true
		k := views.LiveImportPairingKept{Address: l.pair.Address, ID: l.pair.ID, From: l.pair.From, Line: l.pair.Line, IDProof: string(loggedIDProof(l.pair, l.pair.Addr.Resource.Resource.Type))}
		if k.From == "" {
			k.From = "unspecified"
		}
		addr := l.pair.Addr.String()
		if w, ok := listingByAddr[addr]; ok {
			suppressed[addr] = true
			if w.pair.ID != l.pair.ID {
				k.Conflict = fmt.Sprintf("The listing pairs %s with id %q (%s); this line names %q. The line is kept and the listing pair is not written.", addr, w.pair.ID, w.st.source(), l.pair.ID)
			}
		}
		if w, ok := listingByObject[l.pair.Addr.Resource.Resource.Type+"\x00"+l.pair.ID]; ok && w.pair.Address != addr {
			suppressed[w.pair.Address] = true
			k.Conflict = strings.TrimSpace(k.Conflict + " " + fmt.Sprintf("The listing pairs this object with %s (%s); one object takes one address, so the listing pair is not written.", w.pair.Address, w.st.source()))
		}
		rep.Kept = append(rep.Kept, k)
	}

	var out bytes.Buffer
	out.WriteString(`{"pairs":"` + PairsFormatVersion + `"}` + "\n")
	for i, l := range existing {
		if regeneratedPair(l.pair) || overruled[i] {
			continue
		}
		out.Write(l.raw)
		out.WriteByte('\n')
	}
	sort.Slice(listing, func(i, j int) bool { return listing[i].pair.Address < listing[j].pair.Address })
	for _, w := range listing {
		if suppressed[w.pair.Address] {
			continue
		}
		out.Write(pairLine(w.pair))
		out.WriteByte('\n')
		rep.Paired = append(rep.Paired, views.LiveImportPairingPaired{
			Address:    w.pair.Address,
			Type:       w.st.typeName,
			ID:         w.pair.ID,
			Node:       w.st.nodeField(func(n *adoption.Node) string { return n.ID }),
			ListedType: w.st.nodeField(func(n *adoption.Node) string { return n.ListedType }),
			NativeID:   w.st.nodeField(func(n *adoption.Node) string { return n.NativeID }),
			On:         w.st.on,
		})
	}
	if _, err := ParsePairs(req.PairsPath, bytes.NewReader(out.Bytes())); err != nil {
		return fail("Pairing produced a pairs file that does not parse", fmt.Sprintf("%s. Nothing was written.", err))
	}

	// The other groups.
	notListed := map[string]*views.LiveImportPairingNotListed{}
	for _, st := range states {
		if keptAddr[st.d.Addr.String()] && (st.settled == "ambiguous" || st.settled == "needs_confirmation" || st.settled == "unmatched" || st.settled == "not_listed" || st.settled == "outside" || st.settled == "cannot_tell") {
			continue
		}
		switch st.settled {
		case "outside":
			o := views.LiveImportPairingOutside{Address: st.d.Addr.String(), Type: st.typeName, Provider: st.provider.Name, Reason: st.reason}
			// The import id, when it renders from configuration alone.
			if res, ok := pg.resolution(st.d.Addr); ok && res.Class == identity.ClassConcrete {
				o.ImportID = res.ImportID
			}
			rep.OutsideListing = append(rep.OutsideListing, o)
		case "owned":
			rep.Owned = append(rep.Owned, views.LiveImportPairingPaired{
				Address: st.d.Addr.String(), Type: st.typeName, ID: st.id, Node: st.nodeField(func(n *adoption.Node) string { return n.ID }),
				ListedType: st.nodeField(func(n *adoption.Node) string { return n.ListedType }), NativeID: st.nodeField(func(n *adoption.Node) string { return n.NativeID }), On: st.on,
			})
		case "needs_confirmation":
			rep.NeedsConfirmation = append(rep.NeedsConfirmation, views.LiveImportPairingConfirm{
				Address: st.d.Addr.String(), Type: st.typeName, Reason: st.reason, Tags: st.tagsOnly, OnlyCandidate: true,
				Candidate: pg.nodeEntry(st.node, st.typeName, st.cfnType, st.d.Addr.String(), ""),
			})
		case "ambiguous", "unmatched":
			e := views.LiveImportPairingInstance{Address: st.d.Addr.String(), Type: st.typeName, Reason: st.reason, Candidates: []views.LiveImportPairingNode{}}
			for _, n := range st.candidates {
				e.Candidates = append(e.Candidates, pg.nodeEntry(n, st.typeName, st.cfnType, st.d.Addr.String(), ""))
			}
			if st.settled == "ambiguous" {
				rep.Ambiguous = append(rep.Ambiguous, e)
			} else {
				rep.Unmatched = append(rep.Unmatched, e)
			}
		case "cannot_tell":
			rep.CannotTell = append(rep.CannotTell, views.LiveImportPairingCannotTell{Address: st.d.Addr.String(), Type: st.typeName, Kinds: st.cannotTellKinds, Reason: st.reason})
		case "not_listed":
			key := st.typeName + "\x00" + st.reason
			g, ok := notListed[key]
			if !ok {
				g = &views.LiveImportPairingNotListed{Type: st.typeName, Reason: st.reason}
				notListed[key] = g
			}
			g.Addresses = append(g.Addresses, st.d.Addr.String())
		}
	}
	nlKeys := make([]string, 0, len(notListed))
	for k := range notListed {
		nlKeys = append(nlKeys, k)
	}
	sort.Strings(nlKeys)
	for _, k := range nlKeys {
		rep.NotListed = append(rep.NotListed, *notListed[k])
	}
	provKeys := make([]string, 0, len(uncovered))
	for k := range uncovered {
		provKeys = append(provKeys, k)
	}
	sort.Strings(provKeys)
	for _, k := range provKeys {
		rep.Uncovered = append(rep.Uncovered, uncovered[k])
	}
	rep.Unclaimed = pg.unclaimed(states)
	for _, c := range req.Index.Coverage {
		if !coveredVerdict(c.Verdict) {
			rep.Unobserved = append(rep.Unobserved, views.LiveImportPairingUnobserved{ListedType: c.ListedType, Location: c.Location, Verdict: c.Verdict, Detail: c.Detail})
		}
	}
	sort.Slice(rep.Unobserved, func(i, j int) bool {
		if rep.Unobserved[i].ListedType != rep.Unobserved[j].ListedType {
			return rep.Unobserved[i].ListedType < rep.Unobserved[j].ListedType
		}
		return rep.Unobserved[i].Location < rep.Unobserved[j].Location
	})
	if len(rep.Unobserved) > 0 {
		kinds := map[string]bool{}
		for _, u := range rep.Unobserved {
			kinds[u.ListedType] = true
		}
		rep.Notes = append(rep.Notes, fmt.Sprintf("The listing did not observe %d kind(s), so an object of them can be neither paired nor called absent: see unobserved_kinds.", len(kinds)))
	}
	var withheld []views.LiveImportPairingUnpaired
	for _, w := range listing {
		if suppressed[w.pair.Address] && !keptAddr[w.pair.Address] {
			withheld = append(withheld, views.LiveImportPairingUnpaired{Address: w.pair.Address, Type: w.st.typeName, Status: "suppressed", Reason: "A kept line pairs its object with another address, so this listing pair is not written."})
		}
	}
	rep.Unpaired = unpairedOf(&rep, withheld)

	if len(rep.Undecided) > 0 {
		rep.Notes = append(rep.Notes, "Blocks under undetermined have a count, for_each or enabled that reads something no variable gives, so their instances are not known and none of them is paired. Pair them from a log or by hand.")
	}
	rep.Next = fmt.Sprintf("Check the pairs, which writes nothing: choudoufu live-import -ids=%s", req.PairsPath)

	rep.Counts = views.LiveImportPairingCounts{
		Declared:          len(instances),
		Paired:            len(rep.Paired),
		Ambiguous:         len(rep.Ambiguous),
		NeedsConfirmation: len(rep.NeedsConfirmation),
		Unmatched:         len(rep.Unmatched),
		Unclaimed:         len(rep.Unclaimed),
		NotListed:         len(rep.NotListed),
		OutsideListing:    len(rep.OutsideListing),
		Kept:              len(rep.Kept),
		Overruled:         len(rep.Overruled),
		Owned:             len(rep.Owned),
		Undetermined:      len(rep.Undecided),
		CannotTell:        len(rep.CannotTell),
		Unpaired:          len(rep.Unpaired),
	}
	return &PairingResult{Report: rep, File: out.Bytes()}, diags
}

// unpairedOf gathers every declared address the report's groups leave
// with no pair into one list, sorted by address.
func unpairedOf(rep *views.LiveImportPairingReport, withheld []views.LiveImportPairingUnpaired) []views.LiveImportPairingUnpaired {
	out := []views.LiveImportPairingUnpaired{}
	add := func(addr, typ, status, reason string) {
		out = append(out, views.LiveImportPairingUnpaired{Address: addr, Type: typ, Status: status, Reason: reason})
	}
	for _, e := range rep.Ambiguous {
		add(e.Address, e.Type, "ambiguous", e.Reason)
	}
	for _, e := range rep.NeedsConfirmation {
		add(e.Address, e.Type, "needs_confirmation", e.Reason)
	}
	for _, e := range rep.Unmatched {
		add(e.Address, e.Type, "unmatched", e.Reason)
	}
	for _, g := range rep.NotListed {
		for _, a := range g.Addresses {
			add(a, g.Type, "not_listed", g.Reason)
		}
	}
	for _, e := range rep.OutsideListing {
		add(e.Address, e.Type, "outside_listing", e.Reason)
	}
	for _, e := range rep.Undecided {
		add(e.Address, "", "undetermined", e.Reason)
	}
	for _, e := range rep.CannotTell {
		add(e.Address, e.Type, "cannot_tell", e.Reason)
	}
	out = append(out, withheld...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// registryProviderType is the provider type the registry roster's rows are
// for: every Terraform type in it is one hashicorp/aws serves.
const registryProviderType = "aws"

// ListedProvider is whether a listing of family can hold the objects of
// provider p as its own: one of the family's own provider types. A resource
// of any other provider is outside the listing: no listed object can be its,
// and that provider's arguments are its own.
func ListedProvider(family substrate.Substrate, p addrs.Provider) bool {
	f, ok := listingFamilies[family]
	return ok && f.own(p)
}

// place decides an instance's provider and candidate bucket, or settles it
// for good as outside the listing or not importable. An instance whose type
// the version did not list gets no bucket and keeps why in unlisted: it
// pairs only on an id rendered from configuration.
func (pg *pairing) place(st *pairState) {
	provAddr := providerscope.ResolveResource(st.d.Module, st.d.Resource)
	st.provider.Addr = provAddr
	// A value its provider generates is decided below, whatever its provider.
	if !recordBackedType(st.typeName) && !pg.fam.holds(provAddr.Provider) {
		st.provider.Name = provAddr.Provider.Type
		st.settled, st.final = "outside", true
		st.reason = fmt.Sprintf("provider %s is outside this listing", provAddr.Provider.Type)
		return
	}
	if pg.req.Providers != nil {
		st.provider = pg.req.Providers(provAddr)
	}
	if st.provider.Addr.Provider.Type == "" {
		st.provider.Addr = provAddr
	}
	if st.provider.Name == "" {
		st.provider.Name = provAddr.String()
	}
	// A value its provider generates has no cloud object, whatever the
	// provider block says of regions: no listing can have it, and its value
	// lived only in the lost state. It is not listed rather than unmatched,
	// so no pair is asked for it here; the plan shows what reads it.
	if recordBackedType(st.typeName) {
		st.unlisted = fmt.Sprintf("%s is a value terraform generated. No cloud object holds it, so no listing has it. Its value lived in the lost state, and the plan names what reads it.", st.typeName)
		return
	}
	if why := pg.providerUncovered(st.provider); why != "" {
		pg.uncovered[st.provider.Name] = views.LiveImportPairingProvider{
			Provider: st.provider.Name, File: st.provider.File, Line: st.provider.Line,
			Account: st.provider.Account, Region: st.provider.Region, Reason: why,
		}
		st.settled, st.final = "unmatched", true
		st.reason = fmt.Sprintf("Its provider configuration %s is outside the listing: %s Pair it from a log or by hand.", st.provider.Name, why)
		return
	}

	if pkgidentity.NotImportable(st.typeName) {
		st.settled, st.final = "unmatched", true
		st.reason = fmt.Sprintf("%s cannot be imported by its provider, so it cannot be adopted from a pair.", st.typeName)
		return
	}
	if pg.fam.releases(st.provider.Addr.Provider) {
		// A release is found by its records ([pairing.byRelease]).
		st.release = true
		return
	}

	// Which listed type holds its objects ([listingFamily.join]).
	listed, manifest, why := pg.fam.join(pg, st)
	if manifest {
		// Its listed type is its manifest's, known once its id renders.
		pg.manifest[st.typeName] = true
		st.unlisted = pg.fam.joinedByID
		return
	}
	if len(listed) == 0 {
		if kinds := pg.unobservedJoin(st); len(kinds) > 0 {
			pg.cannotTell(st, kinds)
			return
		}
		st.unlisted = why
		return
	}
	if !pg.fam.regional {
		st.cfnType = strings.Join(listed, " or ")
		st.bucket = pg.pool(listed)
		return
	}
	cfn := listed[0]
	st.cfnType = cfn

	region := st.provider.Region
	if c, ok := pg.coverage[cfn+"\x00"+region]; ok && coveredVerdict(c.Verdict) {
		st.bucket = cfn + "\x00" + region
		return
	} else if ok {
		pg.cannotTell(st, []string{cfn})
		return
	}
	// A type listed once for the whole account (a global type) is listed
	// under a location that is not one of the scope's regions.
	scoped := map[string]bool{}
	for _, l := range pg.req.Index.Locations() {
		scoped[l] = true
	}
	for _, c := range pg.req.Index.Coverage {
		if c.ListedType == cfn && !scoped[c.Location] && coveredVerdict(c.Verdict) {
			st.bucket = cfn + "\x00" + c.Location
			return
		}
	}
	st.unlisted = fmt.Sprintf("The index version did not list %s in %s.", cfn, region)
}

// unobservedJoin is the listed kinds st's family join names for it among
// the kinds the listing's coverage says it tried and did not observe, or
// nil. It asks the family's own join, over those kinds in place of the
// observed ones, so every family answers it the same way.
func (pg *pairing) unobservedJoin(st *pairState) []string {
	unobserved := map[string]bool{}
	for _, c := range pg.req.Index.Coverage {
		if !coveredVerdict(c.Verdict) && c.ListedType != "" && c.ListedType != "*" {
			unobserved[c.ListedType] = true
		}
	}
	for _, lt := range pg.listedTypes() {
		// Observed in some location: the join already had it.
		delete(unobserved, lt)
	}
	if len(unobserved) == 0 {
		return nil
	}
	kinds := make([]string, 0, len(unobserved))
	for lt := range unobserved {
		kinds = append(kinds, lt)
	}
	sort.Strings(kinds)
	saved := pg.covered
	pg.covered = kinds
	cp := *st
	listed, manifest, _ := pg.fam.join(pg, &cp)
	pg.covered = saved
	if manifest {
		return nil
	}
	return listed
}

// cannotTell marks st as one whose kinds the listing did not observe. It
// is not settled here: an import id its configuration renders still pairs
// it, confirmed by the provider's read, as for a type the listing never
// tried. Only a block nothing else pairs is settled cannot_tell, neither
// paired nor taken as absent, when the rounds end ([settleCannotTell]).
func (pg *pairing) cannotTell(st *pairState, kinds []string) {
	var seen []string
	for _, k := range kinds {
		for _, c := range pg.req.Index.Coverage {
			if c.ListedType != k || coveredVerdict(c.Verdict) {
				continue
			}
			if pg.fam.regional && st.provider.Region != "" && c.Location != st.provider.Region {
				continue
			}
			v := fmt.Sprintf("%s with verdict %q", k, c.Verdict)
			if c.Detail != "" {
				v += " (" + c.Detail + ")"
			}
			seen = append(seen, v)
			break
		}
	}
	st.cannotTellKinds = kinds
	st.unlisted = fmt.Sprintf("The listing tried and did not observe %s, so whether its object exists cannot be told.", strings.Join(seen, ", "))
}

// settleUnfound settles st, a block no listed object was found for and
// whose import id does not render, by what the listing's coverage says of
// its kind. A kind the listing lists (its import grammar fits listed
// objects) is unmatched: the listing was read for it. A kind the listing
// names by no row, under a coverage whose every-other-kind entry ("*")
// does not cover, is cannot_tell, settled so when the rounds end. Any other
// is not_listed, as before.
func (pg *pairing) settleUnfound(st *pairState, why string) {
	if kinds := pg.grammarKinds(st); len(kinds) > 0 {
		st.settled = "unmatched"
		st.cfnType = strings.Join(kinds, " or ")
		fit := ""
		if p := pg.namePatternFor(st); p != nil {
			fit = fmt.Sprintf(" Its name is %s, and no listed object's id fits it.", p.text)
		}
		st.reason = fmt.Sprintf("The listing lists %s, and its import id does not render from configuration.%s%s Pair it from a log or by hand.", st.cfnType, fit, why)
		return
	}
	if kinds := pg.hostKinds(st.typeName); len(kinds) > 0 {
		// The listing holds objects of the kinds the type's service lists,
		// and the engine has no id form that names one of them as this
		// type's: the "*" coverage entry is about other kinds.
		st.tellKinds = kinds
		st.tellWhy = fmt.Sprintf("The listing holds %s objects (%s), and the engine has no id form that matches one of them to %s; its import id does not render from configuration either, so whether its object is among them cannot be told.", pg.fam.unrowedHosts[st.typeName], strings.Join(kinds, ", "), st.typeName)
		st.settled, st.reason = "not_listed", st.tellWhy
		return
	}
	if c, ok := pg.wildcardCoverage(); ok && !coveredVerdict(c.Verdict) {
		detail := ""
		if c.Detail != "" {
			detail = " (" + c.Detail + ")"
		}
		st.tellKinds = []string{c.ListedType}
		st.tellWhy = fmt.Sprintf("%s is found in this listing by the id its configuration renders, and that id does not render. The listing's coverage reads %q for every kind it does not name one by one%s, so whether its object exists cannot be told.", st.typeName, c.Verdict, detail)
		st.settled, st.reason = "not_listed", st.tellWhy
		return
	}
	st.settled = "not_listed"
	st.reason = fmt.Sprintf("%s Its import id does not render from configuration either.%s Pair it from a log or by hand.", st.unlisted, why)
}

// hostKinds is the listed kinds, with objects in this listing, under the
// service host st's type lists its objects under when it has no asset row.
func (pg *pairing) hostKinds(typeName string) []string {
	host, ok := pg.fam.unrowedHosts[typeName]
	if !ok || host == "" {
		return nil
	}
	var kinds []string
	for _, lt := range pg.listedTypes() {
		if strings.HasPrefix(lt, host+"/") && len(pg.byListed[lt]) > 0 {
			kinds = append(kinds, lt)
		}
	}
	return kinds
}

// wildcardCoverage is the listing's coverage entry for every kind it does
// not name one by one, when it has one.
func (pg *pairing) wildcardCoverage() (adoption.CoverageEntry, bool) {
	for _, c := range pg.req.Index.Coverage {
		if c.ListedType == "*" {
			return c, true
		}
	}
	return adoption.CoverageEntry{}, false
}

// grammarKinds is the listed types holding an object whose id fits st's
// import grammar with every argument left open: the kinds its objects are
// listed under, for a type joined by its rendered id
// ([listingFamily.joinFit]). A grammar with no path literal naming a
// collection ("/serviceAccounts/") names no kind.
func (pg *pairing) grammarKinds(st *pairState) []string {
	if !pg.manifest[st.typeName] || pg.fam.joinFit == nil {
		return nil
	}
	row, ok := (&patternContext{schemas: pg.res.schemas}).identityEntry(st.typeName)
	if !ok || row.ServerAssigned || row.RecordBacked || len(row.Components) == 0 {
		return nil
	}
	var re strings.Builder
	path := false
	for _, c := range row.Components {
		if c.OmitIfAbsent {
			continue
		}
		if c.Block != "" || len(c.Path) > 0 {
			return nil
		}
		if c.Literal != "" {
			re.WriteString(regexp.QuoteMeta(c.Literal))
			path = path || (strings.Contains(c.Literal, "/") && strings.IndexFunc(c.Literal, unicode.IsLetter) >= 0)
		}
		if len(c.Attrs) == 0 && c.Cloud == "" {
			continue
		}
		if v, ok := pg.cloudValue(st, c.Cloud); ok && v != "" {
			re.WriteString(regexp.QuoteMeta(v))
			continue
		}
		re.WriteString(`[^/]+`)
	}
	if !path {
		return nil
	}
	grammar, err := regexp.Compile("^" + re.String() + "$")
	if err != nil {
		return nil
	}
	return pg.fam.joinFit(pg, st, grammar.MatchString)
}

// settleCannotTell settles as cannot_tell every block of an unobserved
// kind that the rounds left unpaired with no id of its own: nothing says
// whether its object exists.
func settleCannotTell(states []*pairState) {
	for _, st := range states {
		if len(st.cannotTellKinds) == 0 && len(st.tellKinds) == 0 {
			continue
		}
		switch st.settled {
		case "unmatched", "not_listed", "pending", "":
			st.settled = "cannot_tell"
			if len(st.tellKinds) > 0 {
				st.cannotTellKinds = st.tellKinds
				st.reason = st.tellWhy + " Pair it from a log or by hand."
				continue
			}
			st.reason = st.unlisted + " Pair it from a log or by hand, or list again with access to that kind."
		}
	}
}

func coveredVerdict(v string) bool {
	return v == "listed" || v == "filtered"
}

// providerUncovered is why a provider configuration's objects are outside
// the listing, or "".
func (pg *pairing) providerUncovered(p PairingProvider) string {
	if !pg.fam.regional {
		switch {
		case p.Account == "" && p.Why != "":
			return p.Why
		case p.Account == "":
			return pg.fam.scopeUnknown
		case p.Account != pg.account:
			return fmt.Sprintf("it reaches %s %s, and the listing is of %s %s.", pg.fam.scopeNoun, p.Account, pg.fam.scopeNoun, pg.account)
		}
		return ""
	}
	if p.Region == "" {
		why := "no region is stated in its block or the environment."
		if p.Why != "" {
			why = p.Why
		}
		return why
	}
	if p.Account != "" && p.Account != pg.account {
		return fmt.Sprintf("it runs in account %s, and the listing is of account %s.", p.Account, pg.account)
	}
	if p.Account == "" {
		why := "the account its credentials resolve to is not known."
		if p.Why != "" {
			why = p.Why
		}
		return why
	}
	locs := pg.req.Index.Locations()
	for _, l := range locs {
		if l == "*" || l == p.Region {
			return ""
		}
	}
	return fmt.Sprintf("the listing does not cover region %s (it covers %s).", p.Region, strings.Join(locs, ", "))
}

// nodeID is node's import id as tfType, through [NodeImportID].
func (pg *pairing) nodeID(n *adoption.Node, tfType, cfnType string) (string, string) {
	key := tfType + "\x00" + n.ID
	if got, ok := pg.ids[key]; ok {
		return got[0], got[1]
	}
	sub, scopeID := nodeSubstrate(n.ID)
	in := n
	if pg.fam.scopeAliases != nil {
		// The asset names the project as the configuration does before its
		// name is read, so a part the import id carries whole (a project
		// service's "<project>/<service>") is the project's id, never its
		// number.
		if pg.aliases == nil {
			pg.aliases = pg.fam.scopeAliases(pg.req.Index)
		}
		if spelled := unaliasScope(n.NativeID, pg.aliases); spelled != n.NativeID {
			cp := *n
			cp.NativeID = spelled
			in = &cp
		}
	}
	id, why := NodeImportID(pg.ctx, NodeImportIDInput{Substrate: sub, ScopeID: scopeID, TFType: tfType, CFNType: cfnType, Manifest: pg.manifest[tfType], Node: in}, pg.roster, pg.req.Models)
	if id != "" && pg.fam.scopeAliases != nil {
		// The import id names the scope as the configuration does (a
		// project id where the asset names the project's number): the
		// provider keeps that spelling, and another plans a replacement.
		if pg.aliases == nil {
			pg.aliases = pg.fam.scopeAliases(pg.req.Index)
		}
		id = unaliasScope(id, pg.aliases)
	}
	pg.ids[key] = [2]string{id, why}
	return id, why
}

// matchOne settles st for this round: on an id rendered from configuration
// (or from its paired parents), else on what tells its listed objects
// apart ([pairing.byEvidence]). An instance whose id is built from parents
// not all paired yet stays pending for a later round.
func (pg *pairing) matchOne(st *pairState) {
	pg.matchListing(st)
	if why := pg.dataWait(st); why != "" {
		st.reason = why
	}
	p, ok := pg.fromState[st.d.Addr.String()]
	if !ok || st.settled == "owned" || (st.settled == "claim" && st.tagsOnly == nil) {
		return
	}
	if st.settled == "claim" && pg.sameID(st.id, p.ID) {
		// The tags' one candidate is the object the old state names: two
		// sources agree, and the provider's read confirms it.
		st.tagsOnly, st.stateFrom, st.needsRead = nil, p.From, true
		st.on = fmt.Sprintf("%s; the id %s gives it", st.on, p.From)
		return
	}
	if st.settled == "claim" {
		// The tags pick one object and the old state names another:
		// neither is confirmed, so the tags' candidate is asked.
		return
	}
	pg.byState(st, p)
}

// byState pairs st on the id an old state file gives its address, when the
// listing and configuration settled nothing: on the listed object of its
// type that id names, or on no object, and in both cases only if the
// provider's read of the id finds it. An object in the way is never taken,
// and one to one or nothing still decides. Without a provider to read
// with, nothing confirms the id, and st is left as it was.
func (pg *pairing) byState(st *pairState, p Pair) {
	if pg.req.Live == nil {
		return
	}
	on := fmt.Sprintf("the id %s gives it", p.From)
	for _, n := range pg.buckets[st.bucket] {
		id, _ := pg.nodeID(n, st.typeName, st.cfnType)
		if id == "" || !pg.sameID(id, p.ID) {
			continue
		}
		here, w := pg.ownership(n, st.d.Addr)
		switch {
		case here:
			st.settled, st.node, st.id, st.on = "owned", n, id, on
		case w != "":
			st.settled, st.candidates = "unmatched", []*adoption.Node{n}
			st.reason = fmt.Sprintf("%s names %s's id %q, and the listed object with that id is in the way: %s It is never paired.", p.From, st.d.Addr, p.ID, w)
		default:
			st.settled, st.node, st.id, st.on, st.needsRead = "claim", n, id, on, true
			st.stateFrom = p.From
		}
		return
	}
	pg.claimUnlisted(st, p.ID, on)
	st.stateFrom = p.From
}

// stateUnused is why an old state file's line was not written as a pair,
// when no listing pair took its address.
func (pg *pairing) stateUnused(p Pair) string {
	typeName := p.Addr.Resource.Resource.Type
	if u := unprovenLoggedID(p, typeName); u != "" {
		return u + " The line is not written."
	}
	st, ok := pg.byAddr[p.Addr.String()]
	switch {
	case !ok:
		return "This folder's configuration declares no instance at this address, so the line is not written."
	case pg.req.Live == nil:
		return "No provider was given to read the id with, and an old state's id pairs only once the provider's read finds its object. The line is not written."
	case st.id != "" && !pg.sameID(st.id, p.ID):
		return fmt.Sprintf("This folder's configuration and listing give %s the id %q (%s), not the old state's %q. The line is not written. %s", st.d.Addr, st.id, st.on, p.ID, st.reason)
	case st.reason != "":
		return "The line is not written: " + st.reason
	}
	return "Nothing confirmed the id, so the line is not written."
}

// matchListing settles st from the listing and its configuration.
func (pg *pairing) matchListing(st *pairState) {
	if st.release {
		pg.byRelease(st)
		return
	}
	if pg.fam.match != nil {
		pg.fam.match(pg, st)
		return
	}
	if why, ok := pg.fam.importRefused[st.typeName]; ok {
		// The importer leaves the object in a state a run does not adopt:
		// a listed object of it is never paired.
		st.settled, st.reason = "unmatched", why
		return
	}
	nodes := pg.buckets[st.bucket]
	if j, ok := pg.fam.propertyJoins[st.typeName]; ok && st.bucket != "" {
		// A type joined on its properties is named by the cloud (a role
		// definition's GUID), so its rows are matched on what its block
		// states even when the id table renders an id, and that id is
		// rendered with what the matched row answers.
		pg.byProperties(st, pg.propertyRows(st, nodes, j), j)
		return
	}
	res, found := pg.resolution(st.d.Addr)

	id, on := "", ""
	switch {
	case found && res.Class == identity.ClassConcrete && res.ImportID != "":
		id, on = res.ImportID, "import id rendered from configuration"
	case found && res.Class == identity.ClassParentDerived && res.Formula != nil:
		st.formula = res.Formula
		var hole *identity.ParentRef
		rendered, ok := res.Formula.Render(func(p addrs.AbsResourceInstance, attr string) (string, bool) {
			v, ok := pg.liveOf(p, attr)
			if !ok && hole == nil {
				hole = &identity.ParentRef{Instance: p, Attr: attr}
			}
			return v, ok
		})
		if !ok {
			st.settled = "pending"
			st.reason = fmt.Sprintf("%s's import id is built from %s, and not every one of them is paired, so the id cannot be rendered.", st.d.Addr, joinAddrs(res.Formula.Parents))
			if hole != nil {
				st.reason = pg.unrenderedWhy(st.d.Addr, hole.Instance, hole.Attr, res.Formula.Parents)
			}
			return
		}
		id, on = rendered, "import id built from paired parents "+joinAddrs(res.Formula.Parents)
	case found && res.Class == identity.ClassNeedsDiscovery:
		// The cloud assigns the id, and for some types it is still
		// composed from the arguments and the account (a managed policy's
		// ARN): it is rendered, not looked for among every listed object.
		if inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr); why == "" {
			if arn, ok := pg.res.composedID(pg.ctx, st.typeName, inst); ok {
				id, on = arn, "ARN composed from its configuration and the account"
			}
		}
	}

	if id != "" && st.bucket == "" && pg.manifest[st.typeName] && pg.fam.joinID != nil {
		// A manifest's listed type is the apiVersion and kind its id names.
		if listed, why := pg.fam.joinID(pg, id); len(listed) > 0 {
			st.cfnType = strings.Join(listed, " or ")
			st.bucket = pg.pool(listed)
			nodes = pg.buckets[st.bucket]
		} else {
			st.unlisted = why
		}
	}
	if id != "" {
		if st.bucket != "" {
			pg.byID(st, nodes, id, on)
			return
		}
		// Not listed: the id is the configuration's own, so it names one
		// object or none, and the provider's read says which.
		if pg.fam.childrenUnlisted {
			parents := pg.pairedParents(st)
			switch {
			case len(parents) > 0:
			case len(managedRefs(st)) > 0:
				// It refers to a block of this folder, and that block is
				// not paired: the child waits on its parent's pair.
				st.settled = "pending"
				st.reason = fmt.Sprintf("%s Its import id %q renders from configuration, and no block it refers to is paired, so nothing places it in this listing's scope. Pair it from a log or by hand.", st.unlisted, id)
				return
			case pg.req.Live == nil:
				st.settled = "pending"
				st.reason = fmt.Sprintf("%s Its import id %q renders from configuration, and its parents are another folder's, so the provider's read of that id confirms it in a run that reads through providers. Pair it from a log or by hand.", st.unlisted, id)
				return
			}
			if other := pg.alsoRenders(st, id); other != "" {
				st.settled = "ambiguous"
				st.reason = fmt.Sprintf("%s renders the import id %q too, and no listed row tells the two apart, so neither pairs on it. Keep the right one's line.", other, id)
				return
			}
			if len(parents) == 0 {
				// It refers to no block of this folder: its parents are
				// another folder's (read through that root's state) or
				// named in configuration. The id names one object or none,
				// and the provider's read of that id says which, as for a
				// type no listing holds.
				pg.claimUnlisted(st, id, on+"; its parents are another folder's and the listing returns no row of its type, so the provider's read of that id confirms it")
				return
			}
			pg.claimUnlisted(st, id, on+" beside paired "+strings.Join(parents, " and ")+"; the listing returns no row of its type, so the provider's read confirms it")
			return
		}
		pg.claimUnlisted(st, id, on+"; its type is not listed, so the provider's read confirms it")
		return
	}

	why := ""
	if found && res.Reason != "" {
		why = " " + res.Reason
	}
	if st.bucket == "" {
		if pg.fam.readByName != nil && pg.fam.readByName(st.typeName) && pg.byNamedRead(st) {
			// The server mints its id, and its provider's data source of
			// the same name answers it for the block's name and parent.
			return
		}
		if recordBackedType(st.typeName) {
			// A generated value a paired name shows is imported by the
			// value read out of that name.
			if id, on, ok := pg.deriveGenerated(st); ok {
				pg.claimUnlisted(st, id, on)
				return
			}
		}
		if !recordBackedType(st.typeName) && pg.manifest[st.typeName] && pg.fam.joinFit != nil {
			// Joined by its rendered id, which renders except for a
			// generated part: the listed types an object's id fits.
			if p := pg.namePatternFor(st); p != nil {
				if listed := pg.fam.joinFit(pg, st, func(id string) bool { _, ok := p.fit(id); return ok }); len(listed) > 0 {
					st.cfnType = strings.Join(listed, " or ")
					if pg.byGeneratedName(st, pg.buckets[pg.pool(listed)]) {
						return
					}
				}
			}
		}
		if pg.fam.childAssets && pg.manifest[st.typeName] && pg.byChildAsset(st) {
			return
		}
		if recordBackedType(st.typeName) {
			// A generated value is decided where the plan shows its readers.
			st.settled, st.reason = "not_listed", st.unlisted
			return
		}
		pg.settleUnfound(st, why)
		return
	}
	// A name that renders except for a generated part is matched on the
	// text that renders, for every family: it is the id its configuration
	// gives, with the one part the lost state held left open.
	if pg.byGeneratedName(st, nodes) {
		return
	}
	// The id does not render, and the parts its import form reads still
	// may: each is an argument, or the scope the provider reaches.
	if pg.byImportParts(st, nodes, "import id's parts read from configuration") {
		return
	}
	if pg.fam.configIDOnly {
		// Nothing but the id the configuration states picks this family's
		// objects: a controller copies a block's labels onto objects nobody
		// declared.
		st.settled = "unmatched"
		st.reason = fmt.Sprintf("Its import id does not render from configuration, and a listed %s is paired only on the id its configuration gives.%s Pair it from a log or by hand.", st.cfnType, why)
		return
	}
	pg.byEvidence(st, nodes, why)
}

// liveOf answers a formula's parent attribute: from the parent's object as
// its provider read it, else from its pair (its id, or a property its
// listed object carries), else from a kept line's id.
func (pg *pairing) liveOf(parent addrs.AbsResourceInstance, attr string) (string, bool) {
	key := parent.String()
	if v, ok := pg.managed[key]; ok {
		if s, ok := foreign.LiveArgument(v, attr); ok {
			return s, true
		}
	}
	if ps, ok := pg.byAddr[key]; ok && ps.settled == "paired" {
		if pg.fam.attrOf != nil && ps.node != nil {
			// The family's import id is not its objects' id attribute (a
			// Cloudflare import id carries the account), so every
			// attribute, id included, is read off the listed object.
			return pg.fam.attrOf(ps.node, attr)
		}
		if attr == "id" {
			return ps.id, true
		}
		if ps.node != nil {
			if path, ok := pg.fam.propertyJoins[ps.typeName].attrs[attr]; ok {
				return nodeProperty(ps.node, path)
			}
			return nodeAttr(ps.node, attr)
		}
		return "", false
	}
	if k, ok := pg.kept[key]; ok {
		if attr == "id" {
			return k.pair.ID, true
		}
		return pg.keptAttr(parent, k.pair.ID, attr)
	}
	return "", false
}

// keptRead is a kept line's object, as the listing or its provider gave it.
type keptRead struct {
	node *adoption.Node
	live cty.Value
	why  string
}

// keptAttr answers attr of the object a kept line (a hand, log or show
// -json pair) names by id, for an id built from it: from the listed object
// that translates to that id, else from its provider's read by that id. Its
// object is read once a walk; why it could not be is kept for the report.
func (pg *pairing) keptAttr(parent addrs.AbsResourceInstance, id, attr string) (string, bool) {
	key := parent.String()
	r, ok := pg.keptReads[key]
	if !ok {
		r = pg.readKept(parent, id)
		pg.keptReads[key] = r
	}
	objKey := "id:" + parent.Resource.Resource.Type + "\x00" + id
	if r.node != nil {
		objKey = "node:" + r.node.ID
	}
	if holder, ok := pg.paired[objKey]; ok && holder.d.Addr.String() != key {
		// This walk gives its object to another address, so the line is
		// not this folder's and nothing is built from it.
		return "", false
	}
	if r.node != nil {
		if v, ok := nodeAttr(r.node, attr); ok {
			return v, true
		}
	}
	if r.live != cty.NilVal {
		return foreign.LiveArgument(r.live, attr)
	}
	return "", false
}

// readKept finds the object a kept line names: the listed object of its
// type that translates to id, and its provider's read by id when a provider
// is there to read with.
func (pg *pairing) readKept(parent addrs.AbsResourceInstance, id string) keptRead {
	var r keptRead
	st, ok := pg.byAddr[parent.String()]
	if !ok {
		r.why = fmt.Sprintf("%s is not a declared instance this walk knows.", parent)
		return r
	}
	if st.bucket != "" {
		for _, n := range pg.buckets[st.bucket] {
			if got, _ := pg.nodeID(n, st.typeName, st.cfnType); got == id {
				r.node = n
				break
			}
		}
	}
	if pg.req.Live == nil {
		if r.node == nil {
			r.why = fmt.Sprintf("no listed %s translates to its id %q, and no provider is configured to read it.", st.typeName, id)
		}
		return r
	}
	schema, ok := pg.req.Schemas[st.typeName]
	if !ok || schema.Block == nil {
		if r.node == nil {
			r.why = fmt.Sprintf("no listed %s translates to its id %q, and no provider schema for %s was loaded to read it with.", st.typeName, id, st.typeName)
		}
		return r
	}
	provider, err := pg.req.Live.ConfiguredProvider(pg.ctx, st.provider.Addr)
	if err != nil {
		r.why = fmt.Sprintf("its provider configuration %s could not be configured: %s", st.provider.Name, err)
		return r
	}
	pg.objectReads++
	got, why, gone := importAndRead(pg.ctx, provider, schema, st.typeName, id)
	switch {
	case gone:
		r.why = fmt.Sprintf("the provider's read of %s by id %q found no object.", st.typeName, id)
	case why != "":
		r.why = why
	default:
		r.live = got.live
	}
	return r
}

// unrenderedWhy is why a formula's parent attribute is not known, for the
// report: a paired or kept parent whose attribute could not be read is
// named with the attribute, and any other parent is not paired yet.
func (pg *pairing) unrenderedWhy(child, parent addrs.AbsResourceInstance, attr string, parents []addrs.AbsResourceInstance) string {
	key := parent.String()
	paired := false
	if ps, ok := pg.byAddr[key]; ok && ps.settled == "paired" {
		paired = true
	}
	if _, ok := pg.kept[key]; ok {
		paired = true
	}
	if !paired {
		return fmt.Sprintf("%s's import id is built from %s, and not every one of them is paired, so the id cannot be rendered.", child, joinAddrs(parents))
	}
	why := ""
	if r, ok := pg.keptReads[key]; ok && r.why != "" {
		why = " " + r.why
	}
	return fmt.Sprintf("%s's import id is built from %s.%s, and %s is paired but its %s could not be read, so the id cannot be rendered.%s Pair it by hand.", child, parent, attr, parent, attr, why)
}

// byImportParts settles st on the listed objects whose name, read into the
// parts its type's import form is filled with ([listingFamily.importValues]),
// has every part equal to the value st's configuration gives it: the argument
// of that name, or, for the family's scope argument left unset, the scope
// its provider configuration reaches. A type's rendered id is not always
// its import form: a project service renders as the service alone, and
// imports as "<project>/<service>". False, and st untouched, when the
// type has no form, a part has no known value, or nothing fits.
func (pg *pairing) byImportParts(st *pairState, nodes []*adoption.Node, on string) bool {
	if pg.fam.importValues == nil || len(nodes) == 0 {
		return false
	}
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr)
	if why != "" || inst.Resource == nil || inst.Module == nil || inst.Module.StaticEvaluator == nil {
		return false
	}
	value := func(name string) (string, bool) {
		if expr, set := argumentExpr(inst.Resource, []string{name}); set {
			if v, ok := namePartString(pg.ctx, inst, expr); ok {
				return v, true
			}
			if v, ok := pg.referencedArgument(st, expr); ok {
				return v, true
			}
			v, rests, ok := pg.siblings().expression(st.d.Addr, inst.Resource, inst.Rep, expr, expr.Range(), name)
			if ok {
				st.rest(name, rests)
			}
			return v, ok
		}
		if name == pg.fam.scopeArg {
			return pg.cloudValue(st, pg.fam.scopeValue)
		}
		return "", false
	}
	want := map[string]string{}
	var matches []*adoption.Node
	for _, n := range nodes {
		native := n.NativeID
		if pg.fam.scopeAliases != nil {
			if pg.aliases == nil {
				pg.aliases = pg.fam.scopeAliases(pg.req.Index)
			}
			native = unaliasScope(native, pg.aliases)
		}
		parts, ok := pg.fam.importValues(st.typeName, native)
		if !ok || len(parts) == 0 {
			continue
		}
		fits := true
		for name, got := range parts {
			v, known := want[name]
			if !known {
				if v, known = value(name); !known || v == "" {
					return false
				}
				want[name] = v
			}
			fits = fits && got == v
		}
		if fits {
			matches = append(matches, n)
		}
	}
	if len(matches) == 0 {
		return false
	}
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name+" "+strconv.Quote(want[name])+restsNote(st.rests[name]))
	}
	sort.Strings(names)
	pg.settle(st, matches, on+": "+strings.Join(names, ", ")+" match a listed object's", "")
	return true
}

// byID settles st with the listed objects whose id is want.
func (pg *pairing) byID(st *pairState, nodes []*adoption.Node, want, on string) {
	var matches, untranslated []*adoption.Node
	firstWhy := ""
	for _, n := range nodes {
		id, why := pg.nodeID(n, st.typeName, st.cfnType)
		if id != "" && pg.sameID(id, want) {
			matches = append(matches, n)
		}
		if id == "" {
			untranslated = append(untranslated, n)
			if firstWhy == "" {
				firstWhy = why
			}
		}
	}
	if len(matches) == 0 && pg.byImportParts(st, nodes, on+"; its import id's parts") {
		return
	}
	if len(matches) == 0 && len(untranslated) > 0 && len(untranslated) == len(nodes) {
		// No listed object gives an import id: the type has no
		// translation, or every one needs a model that could not be read.
		// They are listed for a hand pair, with the reason.
		if pg.req.Live != nil {
			pg.claimUnlisted(st, want, on+"; no listed object gives an import id to compare it with, so the provider's read confirms it")
			return
		}
		st.settled = "unmatched"
		st.candidates = untranslated
		st.reason = fmt.Sprintf("The configuration gives %s the import id %q, and no listed %s gives an import id to compare it with: %s Pair it by hand.", st.d.Addr, want, st.cfnType, firstWhy)
		return
	}
	if len(matches) == 0 && pg.req.Live != nil {
		// The id is the configuration's own: the listing not naming it
		// (a stale version, or another spelling of the same id) is no
		// evidence against it, and the provider's read decides.
		pg.claimUnlisted(st, want, on+"; no listed object translates to it, so the provider's read confirms it")
		return
	}
	pg.settle(st, matches, on, fmt.Sprintf("No listed %s translates to the import id %q the configuration gives %s.", st.cfnType, want, st.d.Addr))
	if st.settled == "claim" && st.id != want && pg.sameID(st.id, want) {
		// The listing spells the id otherwise; the configuration's
		// spelling is the one the provider keeps.
		st.id = want
	}
}

// claimUnlisted claims st on id with no listed object behind it. The pair
// stands only if the provider's read finds the object.
func (pg *pairing) claimUnlisted(st *pairState, id, on string) {
	st.settled = "claim"
	st.node = nil
	st.id = id
	st.on = on
	st.needsRead = true
}

// settle decides st from the listed objects that match it.
func (pg *pairing) settle(st *pairState, matches []*adoption.Node, on, noMatch string) {
	var free, inWay []*adoption.Node
	var why string
	for _, n := range matches {
		here, w := pg.ownership(n, st.d.Addr)
		if here {
			st.settled = "owned"
			st.node = n
			st.id, _ = pg.nodeID(n, st.typeName, st.cfnType)
			st.on = on
			return
		}
		if w != "" {
			inWay = append(inWay, n)
			why = w
			continue
		}
		free = append(free, n)
	}
	switch len(free) {
	case 0:
		st.settled = "unmatched"
		st.candidates = inWay
		if len(inWay) > 0 {
			st.reason = fmt.Sprintf("The listed object that matches (%s) is in the way: %s It is never paired.", on, why)
			return
		}
		st.reason = noMatch
	case 1:
		id, why := pg.nodeID(free[0], st.typeName, st.cfnType)
		if id == "" {
			st.settled = "unmatched"
			st.candidates = free
			st.reason = fmt.Sprintf("One listed object matches (%s), and it gives no import id: %s", on, why)
			return
		}
		st.settled = "claim"
		st.node = free[0]
		st.id = id
		st.on = on
	default:
		st.settled = "ambiguous"
		st.candidates = append(free, inWay...)
		st.on = on
		st.reason = fmt.Sprintf("%d listed objects match %s, and one to one or nothing gives no pair. Keep the right one's line.", len(free), on)
	}
}

// settleClaims turns this round's claims into pairs, one object to one
// instance: an object two instances claim pairs neither. One already
// paired in an earlier round and claimed again makes the earlier pair
// doubtful too, and what was rendered from it with it, so the walk
// restarts with the object held by no one.
func (pg *pairing) settleClaims(states []*pairState) {
	claims := map[string][]*pairState{}
	for _, st := range states {
		if st.settled == "claim" {
			claims[st.objectKey()] = append(claims[st.objectKey()], st)
		}
	}
	keys := make([]string, 0, len(claims))
	for k := range claims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		sts := claims[key]
		if names, ok := pg.contested[key]; ok {
			for _, s := range sts {
				pg.contest(s, key, names)
			}
			continue
		}
		held, wasHeld := pg.paired[key]
		if wasHeld {
			sts = append(sts, held)
		}
		// An old state's id yields to a claim on this folder's
		// configuration or listing: the state is of some deployment.
		var config []*pairState
		for _, s := range sts {
			if s.stateFrom == "" {
				config = append(config, s)
			}
		}
		if len(config) > 0 && len(config) < len(sts) {
			for _, s := range sts {
				if s.stateFrom != "" {
					s.settled, s.node = "unmatched", nil
					s.reason = fmt.Sprintf("%s gives %s the id %q, and that object is %s's on this folder's configuration, so the old state's line yields.", s.stateFrom, s.d.Addr, s.id, config[0].d.Addr)
				}
			}
			sts = config
		}
		if len(sts) == 1 && sts[0].tagsOnly != nil {
			// One listed object carries its tags and nothing else
			// tells it apart: asked of the person, never written.
			st := sts[0]
			st.settled = "needs_confirmation"
			st.reason = fmt.Sprintf("%s matches one listed object (%s) on its tags alone, which is not enough to pair on. If it is this block's object, keep the candidate's line.", st.d.Addr, st.node.ID)
			continue
		}
		if len(sts) == 1 {
			sts[0].settled = "paired"
			pg.paired[key] = sts[0]
			continue
		}
		var names []string
		for _, s := range sts {
			names = append(names, s.d.Addr.String())
		}
		sort.Strings(names)
		pg.contested[key] = names
		if wasHeld {
			pg.restart = true
		}
		for _, s := range sts {
			pg.contest(s, key, names)
		}
	}
}

// objectKey is the object a claim holds: its listed node, or its type and
// rendered id when no listed object is behind it.
func (st *pairState) objectKey() string {
	if st.node != nil {
		return "node:" + st.node.ID
	}
	return "id:" + st.typeName + "\x00" + st.id
}

// contest settles st as ambiguous on an object several instances claim.
func (pg *pairing) contest(st *pairState, key string, names []string) {
	st.settled = "ambiguous"
	if st.node != nil {
		st.candidates = []*adoption.Node{st.node}
		st.reason = fmt.Sprintf("One listed object (%s) matches %d declared instances (%s), and one to one or nothing gives no pair.", st.node.ID, len(names), strings.Join(names, ", "))
		return
	}
	st.reason = fmt.Sprintf("The import id %q renders for %d declared instances (%s), and one to one or nothing gives no pair.", st.id, len(names), strings.Join(names, ", "))
}

// ownership says whether n already carries this estate's marker at addr
// (here), or why its markers put it in the way.
func (pg *pairing) ownership(n *adoption.Node, addr addrs.AbsResourceInstance) (here bool, why string) {
	lower := lowerTags(n.Tags)
	if why := foreignOwner(lower, pg.req.Estate, addr); why != "" {
		return false, strings.Replace(why, "The live object", "The listed object", 1)
	}
	if lower[discovery.TagEstate] == pg.req.Estate {
		return true, ""
	}
	if owner, address := factsMarkers(n); owner != "" {
		if owner == pg.req.Estate && (address == "" || discovery.AddressMatches(discovery.EscapeAddress(address), addr.String())) {
			return true, ""
		}
		return false, fmt.Sprintf("The listed object's markers name owner %q at %q.", owner, address)
	}
	return false, ""
}

// nodeOwner is the owner n's markers name, empty when unmarked.
func nodeOwner(n *adoption.Node) string {
	lower := lowerTags(n.Tags)
	if v := lower[discovery.TagEstate]; v != "" {
		return v
	}
	if v, ok := lower["plunge-stack"]; ok {
		return "plunge-stack:" + v
	}
	for _, keys := range chantMarkerKeySets {
		if lower[keys[0]] == "chant" {
			return "chant:" + lower[keys[1]]
		}
	}
	owner, _ := factsMarkers(n)
	return owner
}

func factsMarkers(n *adoption.Node) (owner, address string) {
	if len(n.Facts) == 0 {
		return "", ""
	}
	var f struct {
		Markers *struct {
			Owner   string `json:"owner"`
			Address string `json:"address"`
		} `json:"markers"`
	}
	if json.Unmarshal(n.Facts, &f) != nil || f.Markers == nil {
		return "", ""
	}
	return f.Markers.Owner, f.Markers.Address
}

func lowerTags(tags map[string]string) map[string]string {
	out := make(map[string]string, len(tags))
	for k, v := range tags {
		out[strings.ToLower(k)] = v
	}
	return out
}

// nodeAttr reads one Terraform argument off a listed object's properties.
// A listing carries the cloud's property names (CidrBlock for cidr_block),
// so names are compared with case and underscores ignored. Only a string,
// number or bool is read.
func nodeAttr(n *adoption.Node, tfAttr string) (string, bool) {
	norm := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "_", "") }
	want := norm(tfAttr)
	short := n.ListedType
	if i := strings.LastIndex(short, "::"); i >= 0 {
		short = short[i+2:]
	}
	short = norm(short)
	keys := make([]string, 0, len(n.Attrs))
	for k := range n.Attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// The exact name first; then the name with a prefix the listed type's
	// own name ends with (GroupName on a SecurityGroup for name,
	// TopicName on a Topic), the way the cloud spells a type's own name.
	pick := ""
	for _, k := range keys {
		if norm(k) == want {
			pick = k
			break
		}
	}
	if pick == "" {
		if props, ok := n.Attrs["properties"].(map[string]any); ok && len(props) > 0 {
			// A Resource Graph row keeps a resource's own properties
			// (an identity's principalId) under properties.
			if v, ok := nodeAttr(&adoption.Node{ListedType: n.ListedType, Attrs: props}, tfAttr); ok {
				return v, true
			}
		}
		for _, k := range keys {
			nk := norm(k)
			if p, ok := strings.CutSuffix(nk, want); ok && p != "" && strings.HasSuffix(short, p) {
				pick = k
				break
			}
		}
	}
	for _, k := range keys {
		if k != pick {
			continue
		}
		switch v := n.Attrs[k].(type) {
		case string:
			return v, true
		case bool:
			return fmt.Sprint(v), true
		case float64:
			return fmt.Sprint(v), true
		case json.Number:
			return v.String(), true
		}
		return "", false
	}
	return "", false
}

// nodeName is a listed object's name for the report: its Name tag, else the
// first property whose name ends in Name.
func nodeName(n *adoption.Node) string {
	for k, v := range n.Tags {
		if strings.EqualFold(k, "name") {
			return v
		}
	}
	keys := make([]string, 0, len(n.Attrs))
	for k := range n.Attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.HasSuffix(k, "Name") {
			if s, ok := n.Attrs[k].(string); ok {
				return s
			}
		}
	}
	return ""
}

// nodeEntry is n as a report entry: a candidate for address (with the line
// that would settle it) or, with address empty, an unclaimed object.
func (pg *pairing) nodeEntry(n *adoption.Node, tfType, cfnType, address, reason string) views.LiveImportPairingNode {
	id, why := pg.nodeID(n, tfType, cfnType)
	tags := n.Tags
	if tags == nil {
		tags = map[string]string{}
	}
	e := views.LiveImportPairingNode{
		Node:       n.ID,
		ListedType: n.ListedType,
		NativeID:   n.NativeID,
		ID:         id,
		Name:       nodeName(n),
		Tags:       tags,
		Owner:      nodeOwner(n),
		Reason:     reason,
		Type:       tfType,
	}
	if id == "" {
		e.IDReason = why
	}
	if id != "" && address != "" {
		e.Line = string(pairLine(Pair{Address: address, ID: id, From: PairFromHand}))
	}
	return e
}

// unclaimed is every listed object, of a type and location the root's
// instances were matched against, that no instance holds.
func (pg *pairing) unclaimed(states []*pairState) []views.LiveImportPairingNode {
	type typed struct{ tfType, cfnType string }
	bucketType := map[string]typed{}
	held := map[string]bool{}
	contested := map[string][]string{}
	for _, st := range states {
		if st.bucket == "" {
			continue
		}
		if _, ok := bucketType[st.bucket]; !ok {
			bucketType[st.bucket] = typed{st.typeName, st.cfnType}
		}
		if (st.settled == "paired" || st.settled == "owned") && st.node != nil {
			held[st.node.ID] = true
		}
		if st.settled == "needs_confirmation" && st.node != nil {
			contested[st.node.ID] = append(contested[st.node.ID], st.d.Addr.String())
		}
		if st.settled == "ambiguous" {
			for _, n := range st.candidates {
				contested[n.ID] = append(contested[n.ID], st.d.Addr.String())
			}
		}
	}
	claims := pg.lineClaims(states)
	keys := make([]string, 0, len(bucketType))
	for k := range bucketType {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []views.LiveImportPairingNode{}
	for _, k := range keys {
		t := bucketType[k]
		for _, n := range pg.buckets[k] {
			if held[n.ID] || pg.claimedByLine(n, t.tfType, t.cfnType, claims[t.tfType]) {
				continue
			}
			reason := "No declared instance matches it."
			if pg.goneNodes[n.ID] {
				reason = "The provider's read of its import id found no object: the listing still held it, so no block pairs with it."
			} else if owner := nodeOwner(n); owner != "" && owner != pg.req.Estate {
				reason = fmt.Sprintf("Its markers name owner %q: it is in the way and never paired.", owner)
			} else if c := contested[n.ID]; len(c) > 0 {
				sort.Strings(c)
				reason = fmt.Sprintf("It matches more than one way (%s), so it is not paired.", strings.Join(c, ", "))
			}
			out = append(out, pg.nodeEntry(n, t.tfType, t.cfnType, "", reason))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node < out[j].Node })
	return out
}

// lineClaim is an object a pair with no listed object names: a kept log
// or hand line, or a pair rendered from configuration. id is the pair's
// import id, live the id attribute its provider's read gave, when read.
type lineClaim struct {
	node     string
	id, live string
}

// lineClaims is, by Terraform type, every object a kept line or a pair
// rendered from configuration claims.
func (pg *pairing) lineClaims(states []*pairState) map[string][]lineClaim {
	out := map[string][]lineClaim{}
	for addr, l := range pg.kept {
		typ := l.pair.Addr.Resource.Resource.Type
		c := lineClaim{id: l.pair.ID}
		if r, ok := pg.keptReads[addr]; ok {
			if r.node != nil {
				c.node = r.node.ID
			}
			c.live = liveIDFrom(typ, r.live)
		}
		out[typ] = append(out[typ], c)
	}
	for _, st := range states {
		if st.settled != "paired" || st.node != nil {
			continue
		}
		c := lineClaim{id: st.id}
		if v, ok := pg.managed[st.d.Addr.String()]; ok {
			c.live = liveIDFrom(st.typeName, v)
		}
		out[st.typeName] = append(out[st.typeName], c)
	}
	return out
}

// claimedByLine is whether one of claims names n: by its node, by the
// import id n translates to, or by the id the claim's provider read gave,
// which is the id the listing carries for an object whose import id is
// composite (a route table association's subnet/table pair).
func (pg *pairing) claimedByLine(n *adoption.Node, tfType, cfnType string, claims []lineClaim) bool {
	if len(claims) == 0 {
		return false
	}
	nid, _ := pg.nodeID(n, tfType, cfnType)
	for _, c := range claims {
		switch {
		case c.node != "" && c.node == n.ID:
			return true
		case nid != "" && c.id != "" && pg.sameID(nid, c.id):
			return true
		case c.live != "" && (pg.sameID(n.NativeID, c.live) || pg.sameID(n.PhysicalID, c.live)):
			return true
		}
	}
	return false
}

// pairLine is one pairs v1 line, without its newline.
func pairLine(p Pair) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(p)
	return bytes.TrimRight(b.Bytes(), "\n")
}
