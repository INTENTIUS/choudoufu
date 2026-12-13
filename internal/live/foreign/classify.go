// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package foreign

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/tfdiags"
	residue "github.com/intentius/choudoufu/live"
)

// Request is one classification pass.
type Request struct {
	// Estate is the estate whose ownership boundary this classification is
	// drawn around. A live resource carrying this value in its tofu-estate
	// tag is owned and never reaches this package.
	Estate string

	// Config is the configuration the discovery pass ran against, which is
	// where the declared instances and their identity-bearing arguments are
	// read from.
	Config *configs.Config

	// Report is the report half of one discovery pass. It must have been
	// gathered with [discovery.Request.CollectUnclaimed] set, or there is
	// nothing to classify - and the scan rows will say so, which is what
	// [Result.Unswept] reports. Issue #751: this classifier builds what an
	// operator reads, so it receives [discovery.Report] and structurally
	// cannot reach the engine's [discovery.Verdicts] - the boundary that
	// makes a vouch-pass-style leak unrepresentable rather than merely
	// fixed once.
	Report *discovery.Report

	// Orphans is the one verdict product this classifier legitimately
	// reads - owned-but-undeclared resources appear in the operator's
	// report too - passed explicitly so the exception is visible at the
	// call site instead of hiding behind a whole-Result reference.
	Orphans []discovery.OwnedResource

	// Bound is the other verdict product read here, passed explicitly for
	// Orphans' reason: the declared instances this run bound and the live
	// id each bound to. A type matched through a neighbour ([relationTable],
	// GitHub issue #2444) is offered only when its parent is in it.
	Bound []discovery.Binding

	// Read is the plan-time relation read of a [relationRule] with a Read
	// row: one data source read through the provider the discovery pass
	// listed with, keyed by a bound parent's live id. It is called only for
	// an unbound instance of such a type whose parents are all bound, once
	// per parent, and only reads. Nil means this run reads nothing, and such
	// an instance gets no offer and says why. A read error is a reason on the
	// Foreign line, never a failure of the plan.
	Read RelationReader

	// Region is the region the discovery pass listed in, as the provider
	// configuration knows it - the same value handed to
	// [discovery.Request.Region]. It travels into the adoption hint as a
	// --region flag, so that the printed command talks to the same region
	// the resource was found in rather than whatever the operator's CLI
	// profile defaults to. Empty leaves the flag off the hint.
	Region string

	// EndpointURL is the custom endpoint the provider configuration reaches
	// the cloud through, when one is configured - a LocalStack-style
	// emulator, a VPC endpoint. It travels into the adoption hint as an
	// --endpoint-url flag for the same reason Region does. Empty leaves the
	// flag off the hint.
	EndpointURL string
}

// matchTable is the per-type list of identity-bearing arguments a content
// match is allowed to use, and the whole extent of what this package will
// match on. A type absent from it can never produce a bind candidate.
//
// The entries are the arguments that name a specific resource within its
// scope, not merely arguments that happen to be in configuration: a security
// group's name is unique within a VPC, a VPC's CIDR is the thing that makes
// it that VPC, a subnet is its CIDR within its availability zone. Tags are
// deliberately absent - matching on a Name tag is how a tool ends up
// adopting the wrong resource.
//
// The marker-path types missing from this table are missing on purpose.
// aws_route_table and aws_internet_gateway have nothing in their own
// arguments that distinguishes one from another: each is "the one attached
// to this VPC" or "the one this subnet uses", and vpc_id is a live ID rather
// than a configuration value. The gateway is matched through that neighbour
// instead, once it is bound in the same run ([relationTable], GitHub issue
// #2444), because its listing carries the VPC it is attached to. The route
// table's listing is the managed resource, which carries no associations,
// so it is matched through a plan-time read instead: once the subnet a
// declared association pairs it with is bound, the provider's route table
// data source, keyed by that subnet's live id, names the table explicitly
// associated with it ([relationRead]). aws_eip instances are explicitly fungible, and aws_kms_key has no
// such neighbour - a key's arguments are its description, its
// usage and its policy, none of which names one key rather than another,
// and adopting a key by its description is exactly the guess this table
// exists to refuse. Adoption for a KMS key is refuse-only: it is reported
// as foreign with the marker pair to stamp, and never offered.
//
// The types #20 and #21 add split the same way. aws_lb and
// aws_lb_target_group join the table on their name argument: ELBv2 requires
// a load balancer name to be unique within an account and region, and a
// target group name likewise, which is the same guarantee a security
// group's name carries within its VPC. aws_sns_topic joins on name for a
// stronger reason still - a topic name is unique within an account and
// region by construction, since the ARN is built out of it, so a name match
// there is not a heuristic at all.
//
// aws_lb_listener and aws_lb_target_group_attachment are refuse-only, and
// for the route table's reason rather than the KMS key's. A listener's
// arguments are its port, its protocol and its default action, which
// describe one listener of a load balancer whose identity is a live ARN
// this package has no configuration value for; two load balancers with an
// HTTP listener on 80 are indistinguishable here. An attachment is the same
// shape one level down, and is derived rather than discovered anyway: its
// identity comes out of its parent's live ARN, so there is never an
// unclaimed one waiting to be matched.
//
// The third marker slice (#20) splits the same way again. aws_launch_template
// joins on its name argument — EC2 requires launch template names to be
// unique within an account and region, the ELBv2 guarantee. aws_sfn_state_machine
// joins on name for the topic's stronger reason: the state machine's ARN is
// built out of the name, so a name match is not a heuristic.
// aws_acm_certificate joins on domain_name with the hosted zone's caveat
// spelled out: ACM permits several certificates for one domain, and two live
// certificates matching one declared block is the ambiguity the one-to-one
// rule refuses rather than resolves. The per-rule security group resources
// are refuse-only for the listener's reason — a port range, a protocol and a
// CIDR describe one rule of a group whose identity is a live sg- ID this
// package has no configuration value for, and aws_ebs_volume for the
// EIP's: a size and an availability zone distinguish nothing, and adopting
// one of several identical volumes would be a guess.
var matchTable = map[string][]string{
	"aws_security_group": {"name"},
	"aws_vpc":            {"cidr_block"},
	"aws_subnet":         {"cidr_block", "availability_zone"},
	// A hosted zone's domain name is what makes it that zone, the same way
	// a security group's name is. Route 53 does permit two zones with the
	// same name, which is why the identity table says the name is not the
	// zone's identity - but two live zones matching one declared block is
	// the ambiguity the one-to-one rule below already refuses rather than
	// resolves, so matching on it is safe. The provider stores the name
	// with the trailing dot trimmed, so a configuration written
	// "example.com." reads as a near miss and says so.
	"aws_route53_zone": {"name"},
	// ELBv2 names, unique per account and region by the API's own rule.
	"aws_lb":              {"name"},
	"aws_lb_target_group": {"name"},
	// A topic name, unique per account and region because the ARN is built
	// out of it.
	"aws_sns_topic": {"name"},
	// #20's third slice. A launch template name is unique per account and
	// region by EC2's own rule; a state machine name is unique because its
	// ARN is built out of it, the topic's reason; a certificate's domain
	// name is what a declared block means, with duplicates refused by the
	// one-to-one rule, the hosted zone's treatment.
	"aws_launch_template":   {"name"},
	"aws_sfn_state_machine": {"name"},
	"aws_acm_certificate":   {"domain_name"},
}

// MatchArguments is the identity-bearing arguments [matchTable] lists for
// typeName, in order, and whether the type has a row at all. The slice is a
// copy. live-import -ids compares the same arguments with the object a pair
// names (GitHub issue #2446), so the two checks share one table.
func MatchArguments(typeName string) ([]string, bool) {
	attrs, ok := matchTable[typeName]
	if !ok {
		return nil, false
	}
	return append([]string(nil), attrs...), true
}

// LiveArgument is one identity-bearing argument read off a live object the
// way a content match reads it: a known, unmarked value converted to a
// string, or false when the object does not carry one.
func LiveArgument(obj cty.Value, attr string) (string, bool) {
	return liveString(obj, attr)
}

// Classify sorts every unclaimed live resource discovery found into foreign,
// bind candidate, or other estate, and records which resource types the
// classification can speak for at all.
//
// It writes nothing. Its input is the discovery result and the
// configuration, and the one read it makes is [Request.Read], for an
// instance of a type whose relation only a data source shows (GitHub issue
// #2444); a failed read is a reason, never an error. Error diagnostics mean the
// inputs were unusable, not that anything about the live system is wrong -
// there is no live-system condition this package treats as an error, because
// "somebody else's resource exists" is not one.
func Classify(ctx context.Context, req Request) (*Result, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	res := &Result{Estate: req.Estate}

	switch {
	case req.Report == nil:
		return res, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"No discovery result to classify",
			"Foreign classification runs over the output of a discovery pass, and none was given.",
		))
	case req.Config == nil || req.Config.Module == nil:
		return res, diags.Append(tfdiags.Sourceless(
			tfdiags.Error,
			"No configuration to classify against",
			"Foreign classification needs the configuration the discovery pass ran against, so that a live resource can be compared with the instances that are actually declared, and none was given.",
		))
	}

	c := &classifier{req: req, res: res}
	res.ControllerHeld = append([]discovery.ControllerHeldResource(nil), req.Report.ControllerHeld...)
	c.sweepCoverage()
	c.buildSlots(ctx)
	c.classify()
	c.finish()
	// Issue #1628: a controller-held resource never reaches [classify] or
	// [finish] above - [applyControllerHeld] already took it out of
	// Unclaimed before this pass ran - so a create whose identity-bearing
	// arguments match one needs its own pairing over the same slots, or the
	// lookalike guard would say nothing about it at all.
	c.controllerHeldLookalikes()
	// The rename pass reads the owned side of the discovery result - the
	// orphans and the unbound declared instances - rather than the unclaimed
	// side everything above works on, so it runs on its own and changes
	// neither.
	c.renames(ctx)
	// Removal reporting runs last because it is the one part of this pass
	// that has to know what the rename pairing concluded: nothing discovery
	// withheld for a possible rename is in it.
	c.removals()

	return res, diags
}

// ---------------------------------------------------------------------------
// The classifier
// ---------------------------------------------------------------------------

type classifier struct {
	req Request
	res *Result

	// slots holds the declared, unbound instances a live resource could be
	// offered for, by type.
	slots map[string][]*slot

	// unmatchable records why a type can never produce a bind candidate, so
	// that a foreign line can say so rather than being silent about it.
	unmatchable map[string]string

	// pairs holds every (live resource, slot) exact match found, before
	// uniqueness is decided.
	pairs []pair

	// reads holds this pass's relation reads by data source, argument and
	// value, so a parent two declared instances relate to is read once.
	reads map[string]relationReadResult

	// joining holds, by module instance and block, the declared instances
	// of a joining type and what their relation arguments name, so a block
	// several declared instances are related through is expanded once.
	joining map[string]joiningBlock
}

// slot is one declared instance waiting to be found, with the values of its
// identity-bearing arguments as configuration gives them.
type slot struct {
	addr   addrs.AbsResourceInstance
	values []AttrMatch

	// why is non-empty when this instance cannot take part in matching at
	// all, and says which argument could not be read.
	why string

	// rel is set for a slot of a [relationTable] type: values then name
	// each parent and its live id, and [relationMatches] compares them.
	rel *relationRule

	// readID is, for a rule with a Read row, the live id the relation read
	// named for every parent: the one listed object this slot can match.
	readID string
}

// pair is one exact content match between a live resource and a slot.
type pair struct {
	live *discovery.UnclaimedResource
	slot *slot
	on   []AttrMatch
}

// sweepCoverage works out which types this classification can speak for.
func (c *classifier) sweepCoverage() {
	swept := make(map[string]bool)

	// declaredTypes is GitHub issue #388 edge 3's own exception to the
	// "a sweep row never belongs in this report" rule just below: a type
	// entirely answered by the record store carries Sweep=true on its scan
	// row (discovery.partitionSweepTypes routes it there, alongside the
	// truly undeclared types this rule exists for), but the configuration
	// still declares it, and discovery.scanType's collectUnclaimed
	// parameter still collected its unclaimed population when this run
	// asked for one. Built once, from the same ManagedResources walk the
	// "types discovery never listed" loop below already does, rather than
	// re-deriving it per scan row.
	declaredTypes := make(map[string]bool, len(c.req.Config.Module.ManagedResources))
	for _, rc := range c.req.Config.Module.ManagedResources {
		declaredTypes[rc.Type] = true
	}

	for _, s := range c.req.Report.Scans {
		if s.Sweep && !(declaredTypes[s.TypeName] && s.Scope == discovery.ScopeAll) {
			// A sweep row ordinarily lists a type the configuration does
			// not declare, made to find resources this estate owns and no
			// longer declares. It never looks at unclaimed resources and
			// no declared instance of that type exists to offer one to, so
			// it says nothing either way about foreign resources and does
			// not belong in this coverage report. Its own coverage is
			// reported as [Result.SweepGaps] and [Result.SweepCovered].
			//
			// declaredTypes[s.TypeName] && s.Scope == discovery.ScopeAll is
			// the one case that is NOT this: the configuration does
			// declare the type, and ScopeAll is discovery.scanType's own
			// signal that this particular call widened past a server-side
			// estate filter and so genuinely could have seen an unclaimed
			// object of it, wherever CollectUnclaimed pushed the scan.
			continue
		}
		if s.CacheVouch {
			// Issue #692: this scan listed a type to vouch cache entries,
			// not to classify its population - unmarked sightings from it
			// were never offered to this report. Treating it as swept
			// would overclaim ("every live resource carries a marker")
			// over objects nobody classified, and would make the report
			// text depend on whether a cache file was present.
			continue
		}
		if g := c.markerUnreadableGap(s.TypeName); g != nil {
			// Issue #1132: the listing behind this scan row succeeded, but
			// no leg could read a marker off anything it returned.
			// Falling through to the switch below would read that silence
			// as "looked at everything and it was all marked" - exactly
			// the overclaim the gap exists to flag - so this type answers
			// to the same evidence that gap does, here, and is reported
			// unswept instead of swept.
			//
			// Issue #1136 widens what gets here in two ways, both through
			// [classifier.markerUnreadableGap] rather than a second copy
			// of this block. The native/provider leg now files the gap too
			// (it did not when this was written, which is why the wording
			// below no longer names [scanTypeCloudControl]), and the
			// transient half of it files
			// [discovery.SweepGapTagIndexUnavailable], which means the
			// same thing for coverage: nothing of this type was
			// classified, so nothing may be claimed about it.
			//
			// The two legs also differ in what they did with the objects,
			// which is why the sentence below says "every object was
			// skipped OR left unclassifiable" rather than the Cloud
			// Control leg's own "skipped". Cloud Control skips them;
			// [discovery.scanType]'s collectUnclaimed path keeps them and
			// puts them in Report.Unclaimed, where [classifier.classify]
			// and [classifier.finish] now decline to call them foreign for
			// the same reason this block declines to call the type swept.
			c.res.Unswept = append(c.res.Unswept, Unswept{
				TypeName: s.TypeName,
				Reason:   UnsweptMarkerUnreadable,
				Detail: fmt.Sprintf(
					"%s was listed, but this run could read no ownership marker off any object of it (%s), so every object was skipped or left unclassifiable rather than classified. Nothing below says whether a foreign %s exists, and nothing says every live %s carries this estate's marker either - only that none could be confirmed either way.",
					s.TypeName, g.Detail, s.TypeName, s.TypeName),
			})
			continue
		}
		switch {
		case c.problemFor(s.TypeName, discovery.ProblemTypeNotListable) != nil:
			c.res.Unswept = append(c.res.Unswept, Unswept{
				TypeName: s.TypeName,
				Reason:   UnsweptNotListable,
				Detail: fmt.Sprintf(
					"The provider cannot list %s at all, so no resource of that type was looked at. Nothing below says anything about whether foreign %s resources exist.",
					s.TypeName, s.TypeName),
			})
		case c.problemFor(s.TypeName, discovery.ProblemListFailed) != nil:
			c.res.Unswept = append(c.res.Unswept, Unswept{
				TypeName: s.TypeName,
				Reason:   UnsweptListFailed,
				Detail: fmt.Sprintf(
					"Listing %s failed, so no resource of that type was looked at. A foreign %s could exist and would not appear below.",
					s.TypeName, s.TypeName),
			})
		case s.Scope != discovery.ScopeAll:
			c.res.Unswept = append(c.res.Unswept, Unswept{
				TypeName: s.TypeName,
				Reason:   UnsweptEstateScoped,
				Detail: fmt.Sprintf(
					"%s was listed with the server-side estate filter on, so only this estate's own resources crossed the wire and unclaimed ones were never visible. This says nothing about whether any exist.",
					s.TypeName),
			})
		default:
			swept[s.TypeName] = true
			c.res.Swept = append(c.res.Swept, s.TypeName)
		}
	}

	// Types the configuration declares that discovery never listed, because
	// nothing of that type needed discovering. Their identities come out of
	// configuration, so the run never enumerates them and a foreign one is
	// invisible to this pass.
	for _, rc := range c.req.Config.Module.ManagedResources {
		typeName := rc.Type
		if swept[typeName] || c.hasScan(typeName) {
			continue
		}
		if _, exists := c.res.UnsweptOf(typeName); exists {
			continue
		}
		c.res.Unswept = append(c.res.Unswept, Unswept{
			TypeName: typeName,
			Reason:   UnsweptNotScanned,
			Detail: fmt.Sprintf(
				"No instance of %s needed marker discovery, so nothing of that type was listed on this configuration's behalf. The removal sweep may have listed it, but a sweep asks the provider for this estate's own resources and no others, so no unclaimed %s ever crossed the wire. Foreign resources of this type cannot appear below.",
				typeName, typeName),
		})
	}
}

// buildSlots reads the identity-bearing arguments of every declared instance
// that is unbound and eligible for matching.
func (c *classifier) buildSlots(ctx context.Context) {
	c.slots = make(map[string][]*slot)
	c.unmatchable = make(map[string]string)

	for _, addr := range c.req.Report.Unbound {
		typeName := addr.Resource.Resource.Type

		if rule, ok := relationTable[typeName]; ok {
			if s := c.relationSlot(ctx, addr, rule); s != nil {
				c.slots[typeName] = append(c.slots[typeName], s)
			}
			continue
		}

		attrs, ok := matchTable[typeName]
		if !ok {
			c.unmatchable[typeName] = fmt.Sprintf(
				"no argument of a declared %s distinguishes one live resource of that type from another, so nothing here could be offered for adoption without guessing",
				typeName)
			continue
		}
		// The block is the one addr's OWN module declares, and its arguments
		// are evaluated in that module's scope, with var.* answered by what
		// its caller passes this instance. A child module may declare a block
		// of the same type and name as the root's; matching the child on the
		// root's block would offer a live object for the wrong configuration
		// (GitHub issue #2451).
		//
		// A count or for_each instance gets a slot of its own, its arguments
		// evaluated with its own count.index or each.key/each.value (GitHub
		// issue #2443). The one-to-one rule in [classifier.finish] spans the
		// type, so a count pool whose arguments do not read count.index has
		// identical slots and a live object matching them is offered for
		// none: it binds by slot marker instead (claim 7,
		// count-is-a-fungible-set), which an offer does not write.
		inst, scopeWhy := staticeval.ForInstance(ctx, c.req.Config, addr)
		if inst.Resource == nil {
			// Discovery already refuses to run against resolutions and a
			// configuration that disagree, so this is unreachable in
			// practice; treating it as "not matchable" keeps it harmless.
			continue
		}

		s := &slot{addr: addr, why: scopeWhy}
		for _, name := range attrs {
			if s.why != "" {
				break
			}
			v, why := staticeval.ArgumentScoped(ctx, inst.Module, inst.Resource, name, inst.Rep)
			if why != "" {
				s.why = why
				break
			}
			s.values = append(s.values, AttrMatch{Attr: name, Value: v})
		}
		c.slots[typeName] = append(c.slots[typeName], s)
	}
}

// classify walks the unclaimed resources, buckets the other-estate ones, and
// records every exact match for the uniqueness pass in finish.
func (c *classifier) classify() {
	byEstate := make(map[string]*EstateCount)
	typesSeen := make(map[string]map[string]bool)

	for i := range c.req.Report.Unclaimed {
		u := &c.req.Report.Unclaimed[i]

		// Issue #1136. This object reached Unclaimed because no marker
		// could be read off it, not because it carries none: for a type
		// the run has filed a marker-unreadable gap for, "no tofu-estate
		// tag" is what an unreadable read looks like, and it is
		// indistinguishable from the real thing. Forming an adoption pair
		// from it would propose retagging a resource that may already
		// carry this estate's marker for another address - the wrong
		// marker live/MARKERS.md and HANDOFF's safety rule put above every
		// other consideration.
		//
		// Measured: corpus-ec2-instance-complete's ninth "foreign" object
		// was module.ec2_complete.aws_iam_role.this[0], this estate's own
		// role, created and stamped by this run's own migrate and
		// confirmed carrying both markers by `aws iam list-role-tags`
		// against the same emulator.
		if c.markerUnreadableGap(u.TypeName) != nil {
			continue
		}

		// Discovery only ever puts resources with no tofu-estate tag in this
		// list, but classification is the place where "whose is it" is
		// answered, so it answers it from the tags rather than from where
		// the resource happened to arrive from.
		switch estate := u.Tags[discovery.TagEstate]; {
		case estate == c.req.Estate:
			// Ours. Discovery bound it or reported it as malformed; either
			// way it is not unclaimed and not this package's business.
			continue
		case estate != "":
			e := byEstate[estate]
			if e == nil {
				e = &EstateCount{Estate: estate}
				byEstate[estate] = e
				typesSeen[estate] = make(map[string]bool)
			}
			e.Count++
			if !typesSeen[estate][u.TypeName] {
				typesSeen[estate][u.TypeName] = true
				e.Types = append(e.Types, u.TypeName)
			}
			continue
		}

		for _, s := range c.slots[u.TypeName] {
			if s.why != "" || len(s.values) == 0 {
				continue
			}
			if on, ok := matches(u, s); ok {
				c.pairs = append(c.pairs, pair{live: u, slot: s, on: on})
			}
		}
	}

	// The per-type tally discovery keeps for resources it filtered out
	// without recording their estate. Those resources never reach
	// [discovery.Report.Unclaimed], so this count is the only trace of them,
	// and dropping it would under-report how crowded the account is.
	unnamed := &EstateCount{}
	for _, s := range c.req.Report.Scans {
		// Sweep rows are excluded for the same reason they are excluded from
		// the coverage report above: this section is about the types the
		// configuration declares, and a count that appeared or vanished
		// depending on which admitted types happen to be filterable would be
		// a number nobody could act on.
		if s.OtherEstate == 0 || s.Sweep {
			continue
		}
		unnamed.Count += s.OtherEstate
		unnamed.Types = append(unnamed.Types, s.TypeName)
	}

	for _, e := range byEstate {
		sort.Strings(e.Types)
		c.res.OtherEstates = append(c.res.OtherEstates, *e)
	}
	if unnamed.Count > 0 {
		sort.Strings(unnamed.Types)
		c.res.OtherEstates = append(c.res.OtherEstates, *unnamed)
	}
	sort.Slice(c.res.OtherEstates, func(i, j int) bool {
		return c.res.OtherEstates[i].Estate < c.res.OtherEstates[j].Estate
	})
}

// finish decides which matches survive the one-to-one rule and fills in the
// foreign list with everything that did not.
func (c *classifier) finish() {
	perLive := make(map[string][]pair)
	perSlot := make(map[string][]pair)
	for _, p := range c.pairs {
		perLive[liveKey(p.live)] = append(perLive[liveKey(p.live)], p)
		perSlot[p.slot.addr.String()] = append(perSlot[p.slot.addr.String()], p)
	}

	adopted := make(map[string]Candidate)

	for i := range c.req.Report.Unclaimed {
		u := &c.req.Report.Unclaimed[i]
		if estate := u.Tags[discovery.TagEstate]; estate != "" {
			continue
		}
		// Issue #1136, the same gate [classifier.classify] applies, and
		// the one that actually stops the wrong sentence being printed.
		// "Foreign" is a claim - this resource is in your account and
		// nobody's estate owns it - and this run has no evidence for it:
		// it could read no marker off any object of the type. The type's
		// own [UnsweptMarkerUnreadable] line says so in the coverage
		// section, which is the honest place for it, and says explicitly
		// that nothing below settles whether a foreign one exists.
		if c.markerUnreadableGap(u.TypeName) != nil {
			continue
		}

		key := liveKey(u)
		ps := perLive[key]

		switch {
		case len(ps) == 1 && len(perSlot[ps[0].slot.addr.String()]) == 1:
			p := ps[0]
			adopted[p.slot.addr.String()] = Candidate{
				Resource:      c.resource(u, ""),
				Addr:          p.slot.addr,
				Matched:       p.on,
				MarkerEstate:  c.req.Estate,
				MarkerAddress: discovery.EscapeAddress(p.slot.addr.String()),
				Hint:          adoptionHint(c.req, u, p.slot.addr),
			}
		case len(ps) == 1:
			var other []string
			for _, q := range perSlot[ps[0].slot.addr.String()] {
				if liveKey(q.live) == key {
					continue
				}
				other = append(other, liveID(q.live))
			}
			sort.Strings(other)
			c.res.Foreign = append(c.res.Foreign, c.resource(u, fmt.Sprintf(
				"it matches the declared %s, but so does %s, and adopting one of several identical-looking resources would be a guess",
				ps[0].slot.addr, strings.Join(other, " and "))))
		case len(ps) > 1:
			addrsMatched := make([]string, 0, len(ps))
			for _, q := range ps {
				addrsMatched = append(addrsMatched, q.slot.addr.String())
			}
			sort.Strings(addrsMatched)
			c.res.Foreign = append(c.res.Foreign, c.resource(u, fmt.Sprintf(
				"it matches %s equally well, so which one it would be adopted as is not something its content answers",
				strings.Join(addrsMatched, " and "))))
		default:
			c.res.Foreign = append(c.res.Foreign, c.resource(u, c.whyNoMatch(u)))
		}
	}

	for _, cand := range adopted {
		c.res.Candidates = append(c.res.Candidates, cand)
	}

	sort.Slice(c.res.Foreign, func(i, j int) bool {
		if c.res.Foreign[i].TypeName != c.res.Foreign[j].TypeName {
			return c.res.Foreign[i].TypeName < c.res.Foreign[j].TypeName
		}
		return c.res.Foreign[i].LiveID < c.res.Foreign[j].LiveID
	})
	sort.Slice(c.res.Candidates, func(i, j int) bool {
		return c.res.Candidates[i].Addr.String() < c.res.Candidates[j].Addr.String()
	})
	sort.Strings(c.res.Swept)
	sort.Slice(c.res.Unswept, func(i, j int) bool {
		return c.res.Unswept[i].TypeName < c.res.Unswept[j].TypeName
	})
}

// controllerHeldLookalikes pairs the slots [buildSlots] already built against
// [Result.ControllerHeld] (GitHub issue #1628), on the exact same content-
// match [matches] uses for an adoption candidate and the exact same
// one-to-one rule [finish] applies before trusting one: a controller-held
// resource must be the only one of its type matching the slot, and the slot
// must be the only one it matches, or neither side settles anything and this
// stays silent, same as an ambiguous adoption pair does.
//
// It runs after [finish] but reads only c.slots, which buildSlots populated
// once and finish never mutates.
func (c *classifier) controllerHeldLookalikes() {
	type chPair struct {
		ch   *discovery.ControllerHeldResource
		slot *slot
		on   []AttrMatch
	}
	var pairs []chPair
	for i := range c.req.Report.ControllerHeld {
		ch := &c.req.Report.ControllerHeld[i]
		for _, s := range c.slots[ch.TypeName] {
			if s.why != "" || len(s.values) == 0 {
				continue
			}
			if on, ok := matchesResource(ch.Resource, s); ok {
				pairs = append(pairs, chPair{ch: ch, slot: s, on: on})
			}
		}
	}

	perCH := make(map[string][]chPair)
	perSlot := make(map[string][]chPair)
	for _, p := range pairs {
		key := p.ch.TypeName + "/" + p.ch.ImportID
		perCH[key] = append(perCH[key], p)
		perSlot[p.slot.addr.String()] = append(perSlot[p.slot.addr.String()], p)
	}

	seen := make(map[string]bool)
	for _, p := range pairs {
		key := p.ch.TypeName + "/" + p.ch.ImportID
		if len(perCH[key]) != 1 || len(perSlot[p.slot.addr.String()]) != 1 {
			continue
		}
		if seen[p.slot.addr.String()] {
			continue
		}
		seen[p.slot.addr.String()] = true
		c.res.ControllerHeldLookalikes = append(c.res.ControllerHeldLookalikes, Lookalike{
			Addr:        p.slot.addr,
			TypeName:    p.ch.TypeName,
			LiveID:      p.ch.ImportID,
			DisplayName: p.ch.DisplayName,
			Matched:     p.on,
			HeldBy:      p.ch.HeldBy,
		})
	}
	sort.Slice(c.res.ControllerHeldLookalikes, func(i, j int) bool {
		return c.res.ControllerHeldLookalikes[i].Addr.String() < c.res.ControllerHeldLookalikes[j].Addr.String()
	})
}

// removals reports the live resources this estate owns and no longer
// declares, which the plan proposes destroying.
//
// It decides nothing. Discovery already settled which orphans are removals
// and which are withheld for a possible rename, and settled it before the
// projection was built, because that is the only order in which a rename
// cannot become a destroy. This pass reads that decision and writes the
// section an operator reads it in.
func (c *classifier) removals() {
	for _, o := range c.req.Orphans {
		if !o.Removal {
			continue
		}
		// Whether the block still exists is asked of the orphan's OWN module,
		// through the same function discovery answers it with when it sets
		// identity.Resolution.Undeclared. This used to read the ROOT module's
		// ManagedResources with the module path stripped off the address it
		// looked up, so for an orphan inside a module it answered a question
		// about a different block - and got both directions wrong, reporting
		// a block still declared in the child as deleted and a block that
		// exists only at the root as still there. See GitHub issue #316.
		blockExists := identity.DeclaresBlock(c.req.Config, o.Addr)
		c.res.Removals = append(c.res.Removals, Removal{
			Resource: Resource{
				TypeName:    o.TypeName,
				LiveID:      o.ImportID,
				DisplayName: o.DisplayName,
				Tags:        sortTags(o.Tags),
				Why:         removalWhy(o.TypeName, o.Normalized, !blockExists),
			},
			Addr:       o.Addr,
			Marker:     o.Marker,
			Normalized: o.Normalized,
			BlockGone:  !blockExists,
			Swept:      o.Swept,
		})
	}
	sort.Slice(c.res.Removals, func(i, j int) bool {
		return c.res.Removals[i].Addr.String() < c.res.Removals[j].Addr.String()
	})

	for _, g := range c.req.Report.SweepGaps {
		c.res.SweepGaps = append(c.res.SweepGaps, SweepGap{
			TypeName: g.TypeName,
			Reason:   SweepGapReason(g.Reason),
			Detail:   g.Detail,
		})
	}
	c.res.SweepCovered = append(c.res.SweepCovered, c.req.Report.SweepCovered...)

	for _, f := range c.req.Report.ParentReads {
		c.res.ParentReads = append(c.res.ParentReads, ParentReadFinding{
			TypeName:    f.TypeName,
			Parent:      f.Parent,
			ParentAddr:  f.ParentAddr,
			ParentValue: f.ParentValue,
			LiveID:      f.ImportID,
			DisplayName: f.DisplayName,
			Removal:     f.Removal,
			Withheld:    f.Withheld,
		})
	}
}

func removalWhy(typeName, marker string, blockGone bool) string {
	if blockGone {
		return fmt.Sprintf(
			"it carries this estate's marker for %s, and the configuration declares no %s block by that name any more",
			marker, typeName)
	}
	return fmt.Sprintf(
		"it carries this estate's marker for %s, and the resource block still there no longer expands to that instance",
		marker)
}

// whyNoMatch explains, for one live resource that matched nothing, what the
// obstacle was: the type is not matchable, nothing of that type is waiting
// to be found, an argument could not be read from configuration, or the
// values simply differ.
func (c *classifier) whyNoMatch(u *discovery.UnclaimedResource) string {
	slots := c.slots[u.TypeName]
	if len(slots) == 0 {
		if why, ok := c.unmatchable[u.TypeName]; ok {
			return why
		}
		_, matchable := matchTable[u.TypeName]
		_, related := relationTable[u.TypeName]
		if !matchable && !related {
			return fmt.Sprintf(
				"no argument of a declared %s distinguishes one live resource of that type from another, so nothing here could be offered for adoption without guessing",
				u.TypeName)
		}
		return fmt.Sprintf(
			"no declared %s is waiting to be found: every one in this configuration is already bound to a live resource",
			u.TypeName)
	}

	for _, s := range slots {
		if s.why != "" {
			return fmt.Sprintf("the declared %s could not be compared with it: %s", s.addr, s.why)
		}
	}

	// The ordinary case: a real live resource whose content is simply not
	// the declared one's. Naming the values is what makes a near miss
	// legible as a near miss rather than as a mystery.
	var parts []string
	for _, s := range slots {
		if s.rel != nil {
			parts = append(parts, relationNearMiss(u, s))
			continue
		}
		var pairs []string
		for _, want := range s.values {
			got, ok := liveString(u.Resource, want.Attr)
			if !ok {
				got = "(not set)"
			}
			pairs = append(pairs, fmt.Sprintf("%s %q != %q", want.Attr, got, want.Value))
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", s.addr, strings.Join(pairs, ", ")))
	}
	return "its content matches no declared instance waiting to be found: " + strings.Join(parts, "; ")
}

func (c *classifier) resource(u *discovery.UnclaimedResource, why string) Resource {
	return Resource{
		TypeName:    u.TypeName,
		LiveID:      u.ImportID,
		DisplayName: u.DisplayName,
		Tags:        sortTags(u.Tags),
		Why:         why,
	}
}

func (c *classifier) problemFor(typeName string, kind discovery.ProblemKind) *discovery.Problem {
	for i, p := range c.req.Report.Problems {
		if p.Kind == kind && p.TypeName == typeName {
			return &c.req.Report.Problems[i]
		}
	}
	return nil
}

// sweepGapFor mirrors problemFor for [discovery.SweepGap]: it answers
// whether discovery filed a gap of the given reason for typeName, so
// sweepCoverage can read the same evidence [SweepGapMarkerUnreadable] (and
// any sibling reason a future caller matches on) already carries, instead
// of re-deriving a weaker signal from the scan row alone.
// markerUnreadableGap is the one place this package asks "did this run fail
// to read a marker off every object of typeName", and it is deliberately one
// place: three call sites act on that answer ([classifier.sweepCoverage]
// keeps the type out of [Result.Swept], [classifier.classify] forms no
// adoption pair from its objects, [classifier.finish] calls none of them
// foreign), and the three must never disagree about which types they mean.
//
// Two discovery reasons say it. [discovery.SweepGapMarkerUnreadable] is the
// permanent one - no leg can ever read this type's marker, whether because
// the CFN schema has no Tags property (Cloud Control leg) or because the
// provider's list call returns none and the Resource Groups Tagging API
// does not index the service (native leg, issue #1136).
// [discovery.SweepGapTagIndexUnavailable] is its possibly-transient twin,
// where the index could not be consulted at all. The REMEDY differs -
// retry, versus do not bother - and that is why discovery keeps them apart;
// but for this package the fact is identical, because coverage is about
// what was established and neither established anything.
func (c *classifier) markerUnreadableGap(typeName string) *discovery.SweepGap {
	if g := c.sweepGapFor(typeName, discovery.SweepGapMarkerUnreadable); g != nil {
		return g
	}
	return c.sweepGapFor(typeName, discovery.SweepGapTagIndexUnavailable)
}

func (c *classifier) sweepGapFor(typeName string, reason discovery.SweepGapReason) *discovery.SweepGap {
	for i, g := range c.req.Report.SweepGaps {
		if g.Reason == reason && g.TypeName == typeName {
			return &c.req.Report.SweepGaps[i]
		}
	}
	return nil
}

// hasScan reports whether a type was listed on the configuration's behalf.
// A sweep row does not count: the question this answers is "was anything of
// this type enumerated for the foreign report", and a sweep enumerates for
// the removal report.
func (c *classifier) hasScan(typeName string) bool {
	for _, s := range c.req.Report.Scans {
		// A cache-vouching scan (issue #692) is not "listed on the
		// configuration's behalf" for coverage purposes: its sightings
		// vouch cache entries and were never classified here, and
		// counting it would make this report differ between a run with a
		// cache file and one without.
		if s.TypeName == typeName && !s.Sweep && !s.CacheVouch {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Matching
// ---------------------------------------------------------------------------

// matches reports whether one live resource carries exactly the values one
// declared instance's identity-bearing arguments have. Every argument must
// be present and equal; an attribute the provider did not send is a
// non-match, never a wildcard.
func matches(u *discovery.UnclaimedResource, s *slot) ([]AttrMatch, bool) {
	return matchesResource(u.Resource, s)
}

// matchesResource is [matches] over a listed object directly, rather than an
// [discovery.UnclaimedResource] wrapping one - what [controllerHeldLookalikes]
// needs, since a [discovery.ControllerHeldResource] carries its object the
// same way but is never itself an UnclaimedResource.
func matchesResource(obj cty.Value, s *slot) ([]AttrMatch, bool) {
	if s.rel != nil {
		return relationMatches(obj, s)
	}
	on := make([]AttrMatch, 0, len(s.values))
	for _, want := range s.values {
		got, ok := liveString(obj, want.Attr)
		if !ok || got != want.Value {
			return nil, false
		}
		on = append(on, want)
	}
	return on, true
}

// liveString reads one string attribute off a listed resource object.
func liveString(obj cty.Value, attr string) (string, bool) {
	if obj == cty.NilVal || obj.IsNull() {
		return "", false
	}
	ty := obj.Type()
	if !ty.IsObjectType() || !ty.HasAttribute(attr) {
		return "", false
	}
	v, marks := obj.GetAttr(attr).Unmark()
	if len(marks) > 0 || v.IsNull() || !v.IsKnown() {
		return "", false
	}
	s, err := convert.Convert(v, cty.String)
	if err != nil {
		return "", false
	}
	return s.AsString(), true
}

// adoptionHint is the one-line command that adopts a live resource: stamp
// the two marker tags on it. There is no adopt subcommand to point at - the
// marker spec is deliberately the whole contract, so the hint is the tag
// write itself, which any tool honoring live/MARKERS.md can perform.
//
// Which command, and how to spell it, used to be a ten-row hand table
// (ec2Types, issue #38's era) naming only the EC2-family types this package
// knew an `aws ec2 create-tags` call for. It is now
// [residue.TagVerbForType]: live/tag-verbs.json's botocore-derived join of
// u.TypeName's CFN service to that service's own tagging operation (issue
// #52). A type whose service the artifact never resolved a single
// composable verb for - ambiguous (IAM, ACM, CloudWatch Logs), none (S3),
// a two-part identity no generic join can fill in (Route53, SSM), or a
// service the artifact has no row for at all - gets no hint, same as every
// non-EC2 type got before this replaced the hand table.
//
// The hint is built to be pasted verbatim, the same standard renameCommand
// holds itself to: every interpolated value goes through shellQuote (a
// for_each key can carry a space or a bracket), and the region and endpoint
// the provider configuration listed through ride along as --region and
// --endpoint-url, so the command lands where the resource actually is
// rather than wherever the operator's CLI profile points.
func adoptionHint(req Request, u *discovery.UnclaimedResource, addr addrs.AbsResourceInstance) string {
	if u.ImportID == "" {
		return ""
	}
	tv, ok := residue.TagVerbForType(u.TypeName)
	if !ok || !tv.Known || !tv.Composable {
		return ""
	}

	tagsPart, ok := tagPairs(tv, req, addr)
	if !ok {
		return ""
	}

	cmd := fmt.Sprintf("aws %s %s --%s %s --%s %s",
		tv.CLIService,
		residue.XformName(tv.Operation),
		residue.XformName(tv.ResourceArg),
		shellQuote(u.ImportID),
		residue.XformName(tv.TagsArg),
		tagsPart,
	)
	if req.Region != "" {
		cmd += " --region " + shellQuote(req.Region)
	}
	if req.EndpointURL != "" {
		cmd += " --endpoint-url " + shellQuote(req.EndpointURL)
	}
	return cmd
}

// tagPairs renders the two marker tags (tofu-estate, tofu-address) in
// whichever shape tv.TagsShape names: "list" is a space-separated run of
// individually shell-quoted "<KeyField>=<key>,<ValueField>=<value>" tokens
// - EC2's own "Key=...,Value=..." pairs are this shape with
// KeyField/ValueField "Key"/"Value", which is what keeps this generic
// composer byte-for-byte compatible with the hand-written ec2Types hint it
// replaces - and "map" is one shell-quoted "<key>=<value>,<key>=<value>"
// token, the flat-map shorthand Lambda's and SQS's tagging calls take.
// Anything else reports ok=false rather than guess at a rendering.
func tagPairs(tv residue.TagVerb, req Request, addr addrs.AbsResourceInstance) (string, bool) {
	escapedAddr := discovery.EscapeAddress(addr.String())
	// Almost always one chunk. An address long enough to need continuation
	// tags (live/MARKERS.md, "tofu-address continuation tags") gets one
	// Key=tofu-address-N pair per chunk here too, so the hinted CLI command
	// adopts the resource completely rather than writing a truncated
	// tofu-address a later run would refuse to read back.
	chunks := discovery.SplitAddress(escapedAddr)
	switch tv.TagsShape {
	case "list":
		pairs := []string{
			shellQuote(fmt.Sprintf("%s=%s,%s=%s", tv.TagKeyField, discovery.TagEstate, tv.TagValueField, req.Estate)),
		}
		for i, chunk := range chunks {
			pairs = append(pairs, shellQuote(fmt.Sprintf("%s=%s,%s=%s", tv.TagKeyField, discovery.AddressTagKey(i), tv.TagValueField, chunk)))
		}
		return strings.Join(pairs, " "), true
	case "map":
		parts := []string{fmt.Sprintf("%s=%s", discovery.TagEstate, req.Estate)}
		for i, chunk := range chunks {
			parts = append(parts, fmt.Sprintf("%s=%s", discovery.AddressTagKey(i), chunk))
		}
		return shellQuote(strings.Join(parts, ",")), true
	default:
		return "", false
	}
}

func liveKey(u *discovery.UnclaimedResource) string {
	return u.TypeName + "/" + liveID(u)
}

func liveID(u *discovery.UnclaimedResource) string {
	if u.ImportID != "" {
		return u.ImportID
	}
	return "(no identity) " + u.DisplayName
}
