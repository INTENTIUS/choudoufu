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

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
)

// GitHub issue #2444: types matched through a bound neighbour. A
// server-assigned type whose own arguments name no live object can still be
// told apart by what it is related to, when that neighbour is bound in the
// same run: a VPC has at most one attached internet gateway, and a route
// table is the one explicitly associated with a subnet. The relation is
// read, off the listed object or through the provider, and compared with
// the bound parent's live id, never guessed.
//
// What the listed object is decides which relations can be read off it.
// Discovery lists a type through the provider's own list resource with the
// resource object included (internal/live/discovery's scanType and
// relistOneForLookalikes), and that object is decoded against the managed
// resource's schema (internal/plugin6's ListResource): it carries what the
// managed resource's read carries and nothing more. A type listed through
// Cloud Control or a service's list API arrives with no object at all, and
// gets no offer. A rule's LiveAttr must therefore be an attribute of the
// managed resource itself.
//
// The managed route table carries no associations, so no listed one shows
// which subnet it serves. Its rule has a Read row instead ([relationRead]):
// once the subnet is bound, one read of the provider's route table data
// source keyed by the subnet's live id names the table associated with it,
// and the listed object whose id is that table is the only one the slot can
// match. The read happens at plan time, only for an unbound instance of the
// type whose parents are all bound, once per parent, and only reads.
//
// The rules are data. Control flow never names a type: everything below
// reads the rule.

// RelationReader reads the data source dataSource with argument set to
// value and every other argument empty, through the provider the discovery
// pass listed with, and returns what it read. It only reads.
type RelationReader func(ctx context.Context, dataSource, argument, value string) (cty.Value, error)

// relationRule is how one type is matched through a neighbour.
type relationRule struct {
	// Argument is the argument that references the parent, such as
	// vpc_id = aws_vpc.main.id. It is on the instance itself, or, when Via
	// is set, on the joining instance.
	Argument string

	// ParentType is the type the argument must reference, by its id.
	ParentType string

	// Via, when set, is a joining type whose declared instances state the
	// relation: one whose ViaSelf argument references this instance's id
	// and whose Argument references the parent's.
	Via     string
	ViaSelf string

	// LiveAttr is where the listed object carries the parent's live id: one
	// attribute, or a collection of objects and the attribute in each.
	LiveAttr []string

	// Exclude, when set, is a collection of objects and a boolean
	// attribute in each; a listed object with any element where it is true,
	// or whose collection cannot be read, is never offered.
	Exclude []string

	// Relation is the wording the offer names it with ("attached to").
	Relation string

	// Read, when set, is where the relation is read from instead of the
	// listed object: LiveAttr then names the listed object's own id, and
	// the slot matches the one listed object whose id the read names.
	Read *relationRead
}

// relationRead is a relation read through the provider at plan time, for a
// type whose listed object does not carry it.
type relationRead struct {
	// DataSource is the data source read, and Key the argument set to the
	// bound parent's live id.
	DataSource string
	Key        string

	// ID is the attribute of the read object that is its live id.
	ID string

	// Assoc is a collection of objects on the read object and the
	// attribute in each naming the parent; Explicit is a boolean in each
	// element. The read counts only when some element names the bound
	// parent with Explicit false, and no element has it true or unreadable.
	Assoc    []string
	Explicit string
}

// relationReadResult is one relation read's answer.
type relationReadResult struct {
	val cty.Value
	err error
}

// relationTable is the per-type relation a content match may use when
// [matchTable] has no row for the type. Each type name here is registered
// in live/derivation_guard_test.go.
//
// aws_kms_key and aws_lb_listener have no row and stay refuse-only (the
// comment above matchTable says why).
var relationTable = map[string]relationRule{
	// A VPC has at most one attached internet gateway. vpc_id is an
	// attribute of the managed resource, the VPC it is attached to; a
	// listed gateway that does not carry it is offered nothing.
	"aws_internet_gateway": {
		Argument:   "vpc_id",
		ParentType: "aws_vpc",
		LiveAttr:   []string{"vpc_id"},
		Relation:   "attached to",
	},
	// A declared route table is the one a declared association pairs with
	// a bound subnet. The listed route table does not say which subnets it
	// serves, so the subnet's association is read through the provider's
	// route table data source by subnet_id. A subnet with no explicit
	// association resolves there to its VPC's main table (or the read
	// fails), and a main table is never offered to a declared route table:
	// only an association with main false naming the subnet counts.
	"aws_route_table": {
		Via:        "aws_route_table_association",
		ViaSelf:    "route_table_id",
		Argument:   "subnet_id",
		ParentType: "aws_subnet",
		LiveAttr:   []string{"id"},
		Relation:   "associated with",
		Read: &relationRead{
			DataSource: "aws_route_table",
			Key:        "subnet_id",
			ID:         "id",
			Assoc:      []string{"associations", "subnet_id"},
			Explicit:   "main",
		},
	},
}

// relationSlot builds the slot for addr, an instance of a type with a
// [relationRule]. Its values are one per parent: the relation's wording and
// parent address as Attr, the parent's live id as Value. why says what
// stopped it, "waits on parent" among them.
func (c *classifier) relationSlot(ctx context.Context, addr addrs.AbsResourceInstance, rule relationRule) *slot {
	inst, scopeWhy := staticeval.ForInstance(ctx, c.req.Config, addr)
	if inst.Resource == nil {
		return nil
	}
	s := &slot{addr: addr, rel: &rule}

	var parents []addrs.AbsResourceInstance
	if rule.Via == "" {
		if scopeWhy != "" {
			s.why = scopeWhy
			return s
		}
		p, why := parentRef(inst.Module, inst.Resource, addr.Module, rule.Argument, rule.ParentType)
		if why != "" {
			s.why = why
			return s
		}
		parents = append(parents, p)
	} else {
		// The relation is read off the joining type's declared instances,
		// each in its own scope; nothing of this instance's own arguments
		// is read, so its own collection need not be statically known.
		// Only its address must be one a joining instance names.
		ps, why := c.viaParents(ctx, addr, rule)
		if why != "" {
			s.why = why
			return s
		}
		parents = ps
	}

	for _, p := range parents {
		id, ok := c.boundID(p)
		if !ok {
			s.why = fmt.Sprintf("it waits on parent %s, which is not bound to a live object in this run; it is %s %s, and that relation is read off the parent's live id", p, rule.Relation, p)
			s.values = nil
			return s
		}
		s.values = append(s.values, AttrMatch{Attr: rule.Relation + " " + p.String(), Value: id})
	}
	if rule.Read != nil {
		readID, why := c.readRelation(ctx, rule, s.values)
		if why != "" {
			s.why = why
			s.values = nil
			return s
		}
		s.readID = readID
	}
	return s
}

// readRelation reads, for each bound parent in values, the object rule's
// Read row relates to it, and returns that object's live id when every
// parent names the same one. why says what stopped it.
func (c *classifier) readRelation(ctx context.Context, rule relationRule, values []AttrMatch) (string, string) {
	rd := rule.Read
	if c.req.Read == nil {
		return "", fmt.Sprintf("its relation (%s) is read through the provider's %s data source, and this run makes no such read", values[0].Attr, rd.DataSource)
	}
	readID := ""
	for _, want := range values {
		parent := strings.TrimPrefix(want.Attr, rule.Relation+" ")
		res := c.relationRead(ctx, rd, want.Value)
		if res.err != nil {
			return "", fmt.Sprintf("reading the %s data source by %s %s (the live id of %s) failed, so which live object it is cannot be told: %s", rd.DataSource, rd.Key, want.Value, parent, res.err)
		}
		id, why := readRelatedID(res.val, rd, want.Value)
		if why != "" {
			return "", fmt.Sprintf("the %s data source read by %s %s (the live id of %s) %s", rd.DataSource, rd.Key, want.Value, parent, why)
		}
		if readID != "" && id != readID {
			return "", fmt.Sprintf("its declared relations resolve to different live objects (%s and %s), so no one live object is the declared one", readID, id)
		}
		readID = id
	}
	return readID, ""
}

// relationRead is one read, made at most once per data source, argument
// and value in a pass.
func (c *classifier) relationRead(ctx context.Context, rd *relationRead, value string) relationReadResult {
	key := rd.DataSource + "\x00" + rd.Key + "\x00" + value
	if res, ok := c.reads[key]; ok {
		return res
	}
	if c.reads == nil {
		c.reads = make(map[string]relationReadResult)
	}
	val, err := c.req.Read(ctx, rd.DataSource, rd.Key, value)
	res := relationReadResult{val: val, err: err}
	c.reads[key] = res
	return res
}

// readRelatedID is the live id of the object a relation read returned, when
// it is explicitly related to parentID: some element of rd.Assoc names
// parentID with rd.Explicit false, and none has rd.Explicit true or
// unreadable. why, when the read does not settle it, completes "the read
// ...".
func readRelatedID(val cty.Value, rd *relationRead, parentID string) (string, string) {
	if len(rd.Assoc) != 2 {
		return "", "has no association to compare, so nothing relates it to its parent"
	}
	elems, ok := liveObjects(val, rd.Assoc[0])
	if !ok {
		return "", fmt.Sprintf("returned no readable %s, so nothing shows it is explicitly related to its parent", rd.Assoc[0])
	}
	if liveFlagged(val, rd.Assoc[0], rd.Explicit) {
		return "", fmt.Sprintf("returned an object whose %s include one with %s true or unreadable, which a declared one never has", rd.Assoc[0], rd.Explicit)
	}
	explicit := false
	for _, e := range elems {
		v, ok := liveString(e, rd.Assoc[1])
		if !ok || v != parentID {
			continue
		}
		// liveFlagged above already ruled out true and unreadable; a
		// null flag is not "false" either.
		if f, ok := liveString(e, rd.Explicit); ok && f == "false" {
			explicit = true
			break
		}
	}
	if !explicit {
		return "", fmt.Sprintf("returned an object with no %s whose %s is %s, so it is not explicitly related to its parent", rd.Assoc[0], rd.Assoc[1], parentID)
	}
	id, ok := liveString(val, rd.ID)
	if !ok || id == "" {
		return "", fmt.Sprintf("returned an object with no %s", rd.ID)
	}
	return id, ""
}

// boundID is the live id the instance at addr was bound to in this run.
func (c *classifier) boundID(addr addrs.AbsResourceInstance) (string, bool) {
	for _, b := range c.req.Bound {
		if b.Addr.Equal(addr) && b.ImportID != "" {
			return b.ImportID, true
		}
	}
	return "", false
}

// parentRef reads argument off rc, declared in mod at module instance
// modInst, as a plain reference to one parentType instance's id, and
// returns that instance's address. Anything else (an expression, a
// collection, another attribute, a parent declared elsewhere) is not a
// relation this package can read, and why says so.
func parentRef(mod *configs.Module, rc *configs.Resource, modInst addrs.ModuleInstance, argument, parentType string) (addrs.AbsResourceInstance, string) {
	notPlain := fmt.Sprintf("its %s argument is not a plain reference to one %s's id, so nothing relates it to a bound %s", argument, parentType, parentType)
	content, _, diags := rc.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: argument}}})
	if diags.HasErrors() {
		return addrs.AbsResourceInstance{}, fmt.Sprintf("its %s argument could not be read from configuration", argument)
	}
	attr, ok := content.Attributes[argument]
	if !ok {
		return addrs.AbsResourceInstance{}, fmt.Sprintf("it sets no %s argument, which is what relates it to a %s", argument, parentType)
	}
	trav, tDiags := hcl.AbsTraversalForExpr(attr.Expr)
	if tDiags.HasErrors() {
		return addrs.AbsResourceInstance{}, notPlain
	}
	ref, rDiags := addrs.ParseRef(trav)
	if rDiags.HasErrors() || ref == nil {
		return addrs.AbsResourceInstance{}, notPlain
	}
	if len(ref.Remaining) != 1 {
		return addrs.AbsResourceInstance{}, notPlain
	}
	if step, ok := ref.Remaining[0].(hcl.TraverseAttr); !ok || step.Name != "id" {
		return addrs.AbsResourceInstance{}, notPlain
	}
	var ri addrs.ResourceInstance
	switch subject := ref.Subject.(type) {
	case addrs.ResourceInstance:
		ri = subject
	case addrs.Resource:
		ri = subject.Instance(addrs.NoKey)
	default:
		return addrs.AbsResourceInstance{}, notPlain
	}
	if ri.Resource.Mode != addrs.ManagedResourceMode || ri.Resource.Type != parentType {
		return addrs.AbsResourceInstance{}, notPlain
	}
	prc, ok := mod.ManagedResources[ri.Resource.String()]
	if !ok {
		return addrs.AbsResourceInstance{}, notPlain
	}
	// A reference with no key to a block with count or for_each names the
	// whole collection, not one parent.
	if ri.Key == addrs.NoKey && (prc.Count != nil || prc.ForEach != nil) {
		return addrs.AbsResourceInstance{}, notPlain
	}
	return addrs.AbsResourceInstance{Module: modInst, Resource: ri}, ""
}

// relationIDAttr is the attribute a relation argument reads off the
// instance it names: the instance's live id, the value a bound parent's
// binding carries.
const relationIDAttr = "id"

// joiningBlock is one joining block's declared instances in one module
// instance, with what each instance's relation arguments name, or why its
// instances cannot be enumerated from configuration.
type joiningBlock struct {
	insts []identity.InstanceArgumentRefs
	why   string
}

// viaParents reads the parents a joining type's declared instances relate
// addr to. Every declared instance of the joining type in addr's own module
// instance is expanded (count, for_each, or a for_each over another
// resource whose keys are known) and its ViaSelf and Argument resolved in
// that instance's own scope, so `aws_route_table.private[each.key].id`,
// `each.value.id` under `for_each = aws_subnet.this` and
// `aws_subnet.private[count.index].id` each name one instance. A joining
// block that may refer to addr in a form this package cannot read leaves
// the relation unknown, so addr gets no parents and why says so: an
// association missed is a relation missed, and an offer made on part of
// the relations could be the wrong object.
func (c *classifier) viaParents(ctx context.Context, addr addrs.AbsResourceInstance, rule relationRule) ([]addrs.AbsResourceInstance, string) {
	cfg, ok := identity.ConfigForModule(c.req.Config, addr.Module)
	if !ok || cfg.Module == nil {
		return nil, fmt.Sprintf("its module %s could not be found in the configuration", addr.Module)
	}
	mod := cfg.Module
	self := addr.Resource.Resource
	names := make([]string, 0, len(mod.ManagedResources))
	for name := range mod.ManagedResources {
		names = append(names, name)
	}
	sort.Strings(names)

	var parents []addrs.AbsResourceInstance
	seen := make(map[string]bool)
	for _, name := range names {
		rc := mod.ManagedResources[name]
		if rc.Type != rule.Via {
			continue
		}
		// A block whose ViaSelf names addr's block, reads each.* (whose
		// value may be addr), or reaches through a local or a module
		// output may relate addr; one that cannot be read then leaves the
		// relation unknown. Any other unreadable block (route_table_id =
		// var.id) cannot name a declared instance and is passed over.
		mayRelate := mayReferTo(rc, rule.ViaSelf, self)
		jb := c.joiningInstances(ctx, addr.Module, rc.Addr(), rule)
		if jb.why != "" {
			if mayRelate {
				return nil, fmt.Sprintf("the instances of %s cannot be enumerated from configuration, so which %s it pairs %s with is not known: %s", rc.Addr().Absolute(addr.Module), rule.ParentType, addr, jb.why)
			}
			continue
		}
		for _, inst := range jb.insts {
			selfRef := inst.Args[rule.ViaSelf]
			if selfRef.Ref == nil {
				if mayRelate {
					return nil, fmt.Sprintf("%s's %s does not name one instance, so whether it pairs %s with a %s cannot be read from configuration: %s", inst.Addr, rule.ViaSelf, addr, rule.ParentType, selfRef.Why)
				}
				continue
			}
			if !selfRef.Ref.Instance.Equal(addr) {
				continue
			}
			if selfRef.Ref.Attr != relationIDAttr {
				return nil, fmt.Sprintf("%s's %s reads %s.%s rather than its %s, so it is not read as a relation", inst.Addr, rule.ViaSelf, addr, selfRef.Ref.Attr, relationIDAttr)
			}
			pRef := inst.Args[rule.Argument]
			if pRef.Ref == nil {
				return nil, fmt.Sprintf("%s pairs it with something, but its %s does not name one %s's %s: %s", inst.Addr, rule.Argument, rule.ParentType, relationIDAttr, pRef.Why)
			}
			if pRef.Ref.Instance.Resource.Resource.Mode != addrs.ManagedResourceMode || pRef.Ref.Instance.Resource.Resource.Type != rule.ParentType || pRef.Ref.Attr != relationIDAttr {
				return nil, fmt.Sprintf("%s pairs it with %s.%s, which is not a %s's %s", inst.Addr, pRef.Ref.Instance, pRef.Ref.Attr, rule.ParentType, relationIDAttr)
			}
			if key := pRef.Ref.Instance.String(); !seen[key] {
				seen[key] = true
				parents = append(parents, pRef.Ref.Instance)
			}
		}
	}
	if len(parents) == 0 {
		return nil, fmt.Sprintf("no declared %s pairs it with a %s, so nothing relates it to a bound neighbour", rule.Via, rule.ParentType)
	}
	return parents, ""
}

// joiningInstances is [identity.ArgumentRefs] for one joining block in one
// module instance, made at most once per block in a pass.
func (c *classifier) joiningInstances(ctx context.Context, modInst addrs.ModuleInstance, res addrs.Resource, rule relationRule) joiningBlock {
	key := modInst.String() + "\x00" + res.String() + "\x00" + rule.ViaSelf + "\x00" + rule.Argument
	if jb, ok := c.joining[key]; ok {
		return jb
	}
	if c.joining == nil {
		c.joining = make(map[string]joiningBlock)
	}
	insts, why := identity.ArgumentRefs(ctx, c.req.Config, modInst, res, []string{rule.ViaSelf, rule.Argument})
	jb := joiningBlock{insts: insts, why: why}
	c.joining[key] = jb
	return jb
}

// mayReferTo reports whether rc's argument could name an instance of the
// resource block res: it mentions res, or it reads each.*, a local or a
// module output, any of which may stand for res.
func mayReferTo(rc *configs.Resource, argument string, res addrs.Resource) bool {
	content, _, diags := rc.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: argument}}})
	if diags.HasErrors() {
		return true
	}
	attr, ok := content.Attributes[argument]
	if !ok {
		return false
	}
	for _, v := range attr.Expr.Variables() {
		switch v.RootName() {
		case "each", "local", "module":
			return true
		}
		ref, d := addrs.ParseRef(v)
		if d.HasErrors() || ref == nil {
			continue
		}
		switch subject := ref.Subject.(type) {
		case addrs.Resource:
			if subject.Equal(res) {
				return true
			}
		case addrs.ResourceInstance:
			if subject.Resource.Equal(res) {
				return true
			}
		}
	}
	return false
}

// relationMatches is [matchesResource] for a relation slot: the listed
// object carries every parent's live id where the rule says, and nothing
// the rule excludes.
func relationMatches(obj cty.Value, s *slot) ([]AttrMatch, bool) {
	if len(s.values) == 0 {
		return nil, false
	}
	if s.rel.Read != nil {
		// The relation was read through the provider; the listed object
		// matches when it is the object the read named.
		if s.readID == "" {
			return nil, false
		}
		carried, ok := liveRelationIDs(obj, s.rel.LiveAttr)
		if !ok || !carried[s.readID] {
			return nil, false
		}
		return append([]AttrMatch(nil), s.values...), true
	}
	if len(s.rel.Exclude) == 2 && liveFlagged(obj, s.rel.Exclude[0], s.rel.Exclude[1]) {
		return nil, false
	}
	carried, ok := liveRelationIDs(obj, s.rel.LiveAttr)
	if !ok {
		return nil, false
	}
	for _, want := range s.values {
		if !carried[want.Value] {
			return nil, false
		}
	}
	return append([]AttrMatch(nil), s.values...), true
}

// liveRelationIDs reads the ids a listed object carries at path: one
// attribute, or a collection of objects and the attribute in each. ok is
// false when the object does not carry the path at all, which is never read
// as "carries nothing".
func liveRelationIDs(obj cty.Value, path []string) (map[string]bool, bool) {
	switch len(path) {
	case 1:
		v, ok := liveString(obj, path[0])
		if !ok || v == "" {
			return nil, false
		}
		return map[string]bool{v: true}, true
	case 2:
		elems, ok := liveObjects(obj, path[0])
		if !ok {
			return nil, false
		}
		out := make(map[string]bool, len(elems))
		for _, e := range elems {
			if v, ok := liveString(e, path[1]); ok && v != "" {
				out[v] = true
			}
		}
		return out, true
	default:
		return nil, false
	}
}

// liveFlagged reports whether any object in the collection attr carries a
// true flag. An unreadable collection or flag counts as flagged, so an
// object whose exclusion cannot be ruled out is never offered.
func liveFlagged(obj cty.Value, attr, flag string) bool {
	elems, ok := liveObjects(obj, attr)
	if !ok {
		return true
	}
	for _, e := range elems {
		if !e.Type().IsObjectType() || !e.Type().HasAttribute(flag) {
			return true
		}
		v, marks := e.GetAttr(flag).Unmark()
		if len(marks) > 0 || !v.IsKnown() {
			return true
		}
		if v.IsNull() {
			continue
		}
		if v.Type() != cty.Bool || v.True() {
			return true
		}
	}
	return false
}

// liveObjects reads a list or set of objects off a listed object.
func liveObjects(obj cty.Value, attr string) ([]cty.Value, bool) {
	if obj == cty.NilVal || obj.IsNull() {
		return nil, false
	}
	ty := obj.Type()
	if !ty.IsObjectType() || !ty.HasAttribute(attr) {
		return nil, false
	}
	v, marks := obj.GetAttr(attr).Unmark()
	if len(marks) > 0 || v.IsNull() || !v.IsKnown() || !v.CanIterateElements() {
		return nil, false
	}
	var out []cty.Value
	for it := v.ElementIterator(); it.Next(); {
		_, e := it.Element()
		e, _ = e.Unmark()
		if e.IsNull() || !e.IsKnown() || !e.Type().IsObjectType() {
			return nil, false
		}
		out = append(out, e)
	}
	return out, true
}

// relationNearMiss is [classifier.whyNoMatch]'s line for a relation slot.
func relationNearMiss(u *discovery.UnclaimedResource, s *slot) string {
	want := make([]string, 0, len(s.values))
	for _, v := range s.values {
		want = append(want, fmt.Sprintf("%s (%s)", v.Attr, v.Value))
	}
	if _, ok := liveRelationIDs(u.Resource, s.rel.LiveAttr); !ok {
		return fmt.Sprintf("%s (%s, but its listing carries no %s to compare)", s.addr, strings.Join(want, ", "), strings.Join(s.rel.LiveAttr, "."))
	}
	if s.rel.Read != nil {
		return fmt.Sprintf("%s (%s, and the %s data source names %s, not this one)", s.addr, strings.Join(want, ", "), s.rel.Read.DataSource, s.readID)
	}
	if len(s.rel.Exclude) == 2 && liveFlagged(u.Resource, s.rel.Exclude[0], s.rel.Exclude[1]) {
		return fmt.Sprintf("%s (%s, but its listing is %s or does not say it is not, and a declared one never is)", s.addr, strings.Join(want, ", "), s.rel.Exclude[1])
	}
	return fmt.Sprintf("%s (%s, and its %s names another)", s.addr, strings.Join(want, ", "), strings.Join(s.rel.LiveAttr, "."))
}
