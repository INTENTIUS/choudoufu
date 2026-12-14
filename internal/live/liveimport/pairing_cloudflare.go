// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	version "github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
)

// cloudflareListing pairs a listing of a Cloudflare account (chant's
// Cloudflare lister, scope = account id). Every id is the cloud's, so no
// import id renders from configuration alone: a block is matched with the
// listed objects of its kind on the arguments that name an object (a
// queue's name, a DNS record's name and type), its import id is the one
// the lister emitted, checked against the one its configuration and the
// account render, and a child is matched under its paired parent. The join
// from a listed kind to a resource type is per provider major
// ([substrate.CloudflareKindForType]).
var cloudflareListing = listingFamily{
	family:       substrate.Cloudflare,
	listingOf:    "a Cloudflare account",
	scopeNoun:    "account",
	reach:        "provider configuration reaches",
	rootUnknown:  "This root's cloudflare provider configuration does not say which account it reaches, so a listing cannot be checked against it. Name the account with -index-scope=cloudflare/<account id>. Nothing was written.",
	scopeUnknown: "the account its configuration reaches is not known.",
	join:         cloudflareJoin,
	heldBy:       listedPlatformMade,
	heldNote:     "Cloudflare made itself (a managed ruleset, the DNS record a custom domain adds), as the listing's platformMade fact says",
	match:        cloudflareMatch,
	attrOf:       cloudflareAttr,
	cloud: func(scopeID string, _ PairingProvider) pkgidentity.CloudContext {
		return pkgidentity.CloudContext{AccountID: scopeID}
	},
}

// cloudflareJoin is the listed kind a declared type's objects are, at the
// provider major the configuration pins.
func cloudflareJoin(pg *pairing, st *pairState) ([]string, bool, string) {
	major, why := cloudflareMajor(pg.req.Config, st.d.Addr.Module, st.provider.Addr.Provider)
	if why != "" {
		return nil, false, why
	}
	kind, ok := substrate.CloudflareKindForType(major, st.typeName)
	if !ok {
		return nil, false, fmt.Sprintf("No listed Cloudflare kind holds %s objects at provider major %d, so the listing cannot name its objects.", st.typeName, major)
	}
	for _, lt := range pg.listedTypes() {
		if lt == kind.ListedType {
			return []string{lt}, false, ""
		}
	}
	return nil, false, fmt.Sprintf("The index version did not list %s, the kind %s objects are.", kind.ListedType, st.typeName)
}

// cloudflareMajor is the one provider major the version constraints on p
// admit, from st's module up to the root, among the majors the join is
// measured for. Type names and import ids changed between majors (v4's
// cloudflare_record is v5's cloudflare_dns_record), so a configuration
// that does not pin one major is not joined at all.
func cloudflareMajor(root *configs.Config, mod addrs.ModuleInstance, p addrs.Provider) (int, string) {
	want := substrate.CloudflareProviderSource()
	if got := p.Namespace + "/" + p.Type; got != want {
		return 0, fmt.Sprintf("Its provider is %s, and the Cloudflare join is measured for %s.", p.ForDisplay(), want)
	}
	majors, measuredAt := substrate.CloudflareMajors()
	var constraints version.Constraints
	found := false
	for m := mod.Module(); ; m = m.Parent() {
		if cfg := root.Descendent(m); cfg != nil && cfg.Module != nil && cfg.Module.ProviderRequirements != nil {
			for _, rp := range cfg.Module.ProviderRequirements.RequiredProviders {
				if rp.Type == p && len(rp.Requirement.Required) > 0 {
					constraints = append(constraints, rp.Requirement.Required...)
					found = true
				}
			}
		}
		if m.IsRoot() {
			break
		}
	}
	measured := make([]string, 0, len(majors))
	for _, m := range majors {
		measured = append(measured, fmt.Sprintf("%d (%s)", m, measuredAt[m]))
	}
	if !found {
		return 0, fmt.Sprintf("No required_providers entry pins a version of %s, so which major's type names and import ids the configuration means is not stated; the join is measured for major %s.", want, strings.Join(measured, ", "))
	}
	var admitted []int
	for m := 1; m <= 9; m++ {
		if admitsMajor(constraints, m) {
			admitted = append(admitted, m)
		}
	}
	if len(admitted) != 1 {
		return 0, fmt.Sprintf("Its version constraint %q admits provider major(s) %v, not exactly one, so which major's type names and import ids it means is not stated.", constraints.String(), admitted)
	}
	for _, m := range majors {
		if m == admitted[0] {
			return m, ""
		}
	}
	return 0, fmt.Sprintf("Its version constraint %q pins provider major %d, and the Cloudflare join is measured for major %s only: that major's kinds and import ids are not.", constraints.String(), admitted[0], strings.Join(measured, ", "))
}

// admitsMajor is whether some release of major m meets cs, probing the
// minors a constraint names in practice.
func admitsMajor(cs version.Constraints, m int) bool {
	for minor := 0; minor < 200; minor++ {
		for _, patch := range []int{0, 999} {
			v, err := version.NewVersion(fmt.Sprintf("%d.%d.%d", m, minor, patch))
			if err == nil && cs.Check(v) {
				return true
			}
		}
	}
	return false
}

// listedPlatformMade is the lister's reason an object is the platform's
// own, or "": the node's listedFacts.platformMade, a sentence. Every
// family honours it.
func listedPlatformMade(n *adoption.Node) string {
	if len(n.ListedFacts) == 0 {
		return ""
	}
	var f struct {
		PlatformMade string `json:"platformMade"`
	}
	if json.Unmarshal(n.ListedFacts, &f) != nil {
		return ""
	}
	return f.PlatformMade
}

// listedImportID is the import id the lister emitted for n (its facts.cloudIds
// import-id), or "".
func listedImportID(n *adoption.Node) string {
	if len(n.Facts) == 0 {
		return ""
	}
	var f struct {
		CloudIDs []struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		} `json:"cloudIds"`
	}
	if json.Unmarshal(n.Facts, &f) != nil {
		return ""
	}
	for _, c := range f.CloudIDs {
		if c.Kind == "import-id" {
			return c.Value
		}
	}
	return ""
}

// cloudflareAttr reads Terraform attribute tfAttr off a listed object
// through its kind's attribute map.
func cloudflareAttr(n *adoption.Node, tfAttr string) (string, bool) {
	kind, ok := substrate.CloudflareKindOf(n.ListedType)
	if !ok {
		return "", false
	}
	prop, ok := kind.Attrs[tfAttr]
	if !ok {
		return "", false
	}
	if prop == "@native" {
		return n.NativeID, n.NativeID != ""
	}
	switch v := n.Attrs[prop].(type) {
	case string:
		return v, v != ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	}
	return "", false
}

var cloudflareTemplateVar = regexp.MustCompile(`\{([a-z_]+)\}`)

// cloudflareRender renders the first of forms whose variables all have
// values.
func cloudflareRender(forms []string, vars map[string]string) (string, bool) {
	for _, form := range forms {
		ok := true
		out := cloudflareTemplateVar.ReplaceAllStringFunc(form, func(m string) string {
			v, has := vars[m[1:len(m)-1]]
			if !has || v == "" {
				ok = false
			}
			return v
		})
		if ok {
			return out, true
		}
	}
	return "", false
}

// cloudflareArgs evaluates the arguments st's kind is matched and its
// import id rendered on. pending is set when one of them reads a parent
// not paired yet.
func (pg *pairing) cloudflareArgs(st *pairState, kind substrate.CloudflareKind) (vals, whys map[string]string, pending string) {
	vals, whys = map[string]string{}, map[string]string{}
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr)
	if inst.Resource == nil || why != "" {
		if why == "" {
			why = "its block is not found"
		}
		for _, n := range cloudflareArgNames(kind) {
			whys[n] = why
		}
		return vals, whys, ""
	}
	for _, name := range cloudflareArgNames(kind) {
		v, why, waits := pg.blockArg(st, inst, name)
		switch {
		case waits != "" && pending == "":
			pending = waits
		case why != "":
			whys[name] = why
		default:
			vals[name] = v
		}
	}
	return vals, whys, pending
}

// cloudflareArgNames is every argument st's kind reads: what it matches
// and breaks ties on, its parent, the variables of its import id, and the
// account.
func cloudflareArgNames(kind substrate.CloudflareKind) []string {
	set := map[string]bool{"account_id": true}
	for _, n := range kind.Match {
		set[n] = true
	}
	for _, n := range kind.Tiebreak {
		set[n] = true
	}
	if kind.Parent != nil {
		set[kind.Parent.Arg] = true
	}
	for _, form := range kind.ImportID {
		for _, m := range cloudflareTemplateVar.FindAllStringSubmatch(form, -1) {
			if m[1] != "account" && m[1] != "id" {
				set[m[1]] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// blockArg is one argument's value: a paired parent's attribute when it
// refers to one, else its value from configuration and the data sources
// read. waits names the parent when it refers to one not paired.
func (pg *pairing) blockArg(st *pairState, inst staticeval.Instance, name string) (val, why, waits string) {
	content, _, diags := inst.Resource.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: name}}})
	if diags.HasErrors() {
		return "", fmt.Sprintf("its %s argument could not be read", name), ""
	}
	attr, ok := content.Attributes[name]
	if !ok {
		return "", fmt.Sprintf("it sets no %s argument", name), ""
	}
	if v, ok := pg.parentValue(st, inst, attr.Expr); ok {
		return v, "", ""
	}
	if v, rests, ok := pg.siblings().expression(st.d.Addr, inst.Resource, inst.Rep, attr.Expr, attr.Range, name); ok {
		// It reads another resource of the folder through a local, a
		// module output or each.value: answered by that resource's
		// configuration or its pair's read.
		st.rest(name, rests)
		return v, "", ""
	}
	if parent, ok := pg.managedReferenceIn(st, inst, attr.Expr); ok {
		if ps, held := pg.byAddr[parent]; held && ps.settled == "paired" {
			return "", fmt.Sprintf("its %s argument reads an attribute of paired %s that the listing does not carry", name, parent), ""
		}
		return "", "", parent
	}
	if inst.Module == nil || inst.Module.StaticEvaluator == nil {
		return "", fmt.Sprintf("its %s argument could not be evaluated", name), ""
	}
	eval := inst.Module.StaticEvaluator
	if lookup, _ := identity.DataLookupFor(pg.res.data, st.d.Addr.Module.Module()); lookup != nil {
		eval = eval.WithDataResults(lookup)
	}
	ident := configs.StaticIdentifier{Module: st.d.Addr.Module.Module(), Subject: fmt.Sprintf("%s.%s", inst.Resource.Addr(), name), DeclRange: attr.Range}
	v, evalDiags, recovered := staticeval.Scoped(pg.ctx, eval, attr.Expr, ident, inst.Rep, nil)
	if recovered != nil || evalDiags.HasErrors() {
		return "", fmt.Sprintf("its %s argument does not evaluate from configuration and the data sources read", name), ""
	}
	if v.IsNull() || !v.IsWhollyKnown() {
		return "", fmt.Sprintf("its %s argument is not known from configuration and the data sources read", name), ""
	}
	if v.IsMarked() {
		return "", fmt.Sprintf("its %s argument is sensitive", name), ""
	}
	s, err := convert.Convert(v, cty.String)
	if err != nil {
		return "", fmt.Sprintf("its %s argument is not a string", name), ""
	}
	return s.AsString(), "", ""
}

// managedReference names the managed resource expr refers to, when it is
// one reference to one.
func managedReference(expr hcl.Expression) (string, bool) {
	trav, diags := hcl.AbsTraversalForExpr(expr)
	if diags.HasErrors() {
		return "", false
	}
	ref, rd := addrs.ParseRef(trav)
	if rd.HasErrors() {
		return "", false
	}
	switch sub := ref.Subject.(type) {
	case addrs.ResourceInstance:
		return sub.String(), sub.Resource.Mode == addrs.ManagedResourceMode
	case addrs.Resource:
		return sub.String(), sub.Mode == addrs.ManagedResourceMode
	}
	return "", false
}

// cloudflareMatch settles st with the listed objects of its kind: those
// whose match arguments equal its own, whose import id is the one its
// configuration and the account render, and, when more than one is left,
// whose tiebreak arguments equal its own. A tiebreak that does not render
// leaves them all ambiguous. One to one or nothing decides.
func cloudflareMatch(pg *pairing, st *pairState) {
	if st.bucket == "" {
		st.settled = "unmatched"
		st.reason = st.unlisted + " Pair it from a log or by hand."
		return
	}
	kind, ok := substrate.CloudflareKindOf(st.cfnType)
	if !ok {
		st.settled = "unmatched"
		st.reason = fmt.Sprintf("No Cloudflare kind is %s.", st.cfnType)
		return
	}
	vals, whys, pending := pg.cloudflareArgs(st, kind)
	if pending != "" {
		st.settled = "pending"
		st.reason = fmt.Sprintf("%s's arguments read %s, which is not paired, so its listed objects cannot be told apart. Pair it from a log or by hand.", st.d.Addr, pending)
		return
	}
	if acct, ok := vals["account_id"]; ok && acct != pg.account {
		st.settled = "unmatched"
		st.reason = fmt.Sprintf("Its account_id is %s, and the listing is of account %s.", acct, pg.account)
		return
	}
	for _, name := range kind.Match {
		if why, bad := whys[name]; bad {
			st.settled = "unmatched"
			st.reason = fmt.Sprintf("A listed %s is matched on its %s, and %s. Pair it from a log or by hand.", kind.ListedType, strings.Join(kind.Match, " and "), why)
			return
		}
	}
	if len(kind.Match) == 0 {
		st.settled = "unmatched"
		st.reason = fmt.Sprintf("Nothing a block of %s states names one listed %s. Pair it from a log or by hand.", st.typeName, kind.ListedType)
		return
	}

	render := func(n *adoption.Node) (string, bool) {
		v := map[string]string{"account": pg.account}
		for k, x := range vals {
			v[k] = x
		}
		if id, ok := cloudflareAttr(n, "id"); ok {
			v["id"] = id
		}
		return cloudflareRender(kind.ImportID, v)
	}
	var matches []*adoption.Node
	otherParent := 0
	for _, n := range pg.buckets[st.bucket] {
		same := true
		for _, name := range kind.Match {
			got, ok := cloudflareAttr(n, name)
			if !ok || got != vals[name] {
				same = false
				break
			}
		}
		if !same {
			continue
		}
		rendered, rok := render(n)
		listed, _ := pg.nodeID(n, st.typeName, st.cfnType)
		if rok && listed != "" && listed != rendered {
			// The same name under another parent (another zone, namespace
			// or queue).
			otherParent++
			continue
		}
		matches = append(matches, n)
	}
	on := "its " + strings.Join(kind.Match, " and ")
	if len(matches) > 1 && len(kind.Tiebreak) > 0 {
		for _, name := range kind.Tiebreak {
			if why, bad := whys[name]; bad {
				st.settled = "ambiguous"
				st.candidates = matches
				st.on = on
				st.reason = fmt.Sprintf("%d listed %s objects have its %s, and %s, which is what tells them apart, so none is picked. Keep the right one's line.", len(matches), kind.ListedType, strings.Join(kind.Match, " and "), why)
				return
			}
		}
		var narrowed []*adoption.Node
		for _, n := range matches {
			same := true
			for _, name := range kind.Tiebreak {
				if got, ok := cloudflareAttr(n, name); !ok || got != vals[name] {
					same = false
				}
			}
			if same {
				narrowed = append(narrowed, n)
			}
		}
		matches = narrowed
		on += " and " + strings.Join(kind.Tiebreak, " and ")
	}
	noMatch := fmt.Sprintf("No listed %s has its %s.", kind.ListedType, on[len("its "):])
	if otherParent > 0 {
		noMatch = fmt.Sprintf("%s %d listed under another parent do.", noMatch, otherParent)
	}
	// A kind the lister gives no import id for (an Access application) is
	// imported by the id its configuration and the account render.
	for _, n := range matches {
		key := st.typeName + "\x00" + n.ID
		if id, _ := pg.nodeID(n, st.typeName, st.cfnType); id == "" {
			if rendered, ok := render(n); ok {
				pg.ids[key] = [2]string{rendered, ""}
			}
		}
	}
	pg.settle(st, matches, on, noMatch)
}
