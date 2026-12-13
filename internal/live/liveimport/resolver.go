// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"log"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/instances"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
)

// rootResolver is how pairing and the -ids check both resolve a root's
// identities and list its instances (GitHub issue #2445, the cold-start
// walk). There is one of it so that a pair pairing wrote is never refused
// by -ids for a reason pairing had already resolved.
//
// It resolves with the identity data reads, every data source the read
// phase did not answer given as unknown, the caller's account and region,
// and, on a second pass, every read paired object. It lists a block's
// instances by static expansion first, then from identity resolution (a map
// whose keys are written out and whose values read resource attributes),
// then from another block's instances (for_each = aws_sns_topic.this).
type rootResolver struct {
	config *configs.Config
	cloud  pkgidentity.CloudContext
	data   map[string]cty.Value
	// schemas are the provider schemas a family whose ids are rendered from
	// its schemas' shapes resolves with ([listingFamily.schemaIdentity]);
	// nil for the rest.
	schemas map[string]providers.Schema

	resolved *identity.Result
	// resolvedLive is the resolution with the read objects; nil before any.
	resolvedLive *identity.Result
}

func newRootResolver(config *configs.Config, cloud pkgidentity.CloudContext, dataResults map[string]cty.Value) *rootResolver {
	return &rootResolver{config: config, cloud: cloud, data: withUnreadUnknown(config, dataResults)}
}

// resolve runs identity resolution twice: on configuration and the data
// reads alone, and again with managed, the read objects by address. The
// second answers what reads a parent's computed attribute; it is not a
// superset of the first, since a block that reads a parent it was handed no
// object for can refuse there, so [rootResolver.resolution] takes a
// rendered id from either.
func (r *rootResolver) resolve(ctx context.Context, managed map[string]cty.Value) {
	// No Schemas but a family's whose shapes render id strings: a type
	// resolved from the provider's identity schema alone gets identity
	// values and no import id string, and a pair is an import id string.
	// The hand table renders the strings.
	ictx := identity.Context{Cloud: r.cloud, DataResults: r.data, Schemas: r.schemas}
	var diags tfdiags.Diagnostics
	r.resolved, diags = identity.ResolveWith(ctx, r.config, ictx)
	traceResolution("configuration", r.resolved, diags)
	r.resolvedLive = nil
	if len(managed) == 0 {
		return
	}
	ictx.ManagedResults = make(map[string]cty.Value, len(managed))
	for k, v := range managed {
		ictx.ManagedResults[k] = v
	}
	r.resolvedLive, diags = identity.ResolveWith(ctx, r.config, ictx)
	traceResolution("the read objects", r.resolvedLive, diags)
}

// traceResolution logs one pass's classes and refusals at TRACE.
func traceResolution(pass string, res *identity.Result, diags tfdiags.Diagnostics) {
	for _, d := range diags {
		log.Printf("[TRACE] live-import: resolution with %s: %s: %s", pass, d.Description().Summary, d.Description().Detail)
	}
	if res == nil {
		return
	}
	for _, r := range res.All() {
		log.Printf("[TRACE] live-import: resolution with %s: %s is %s %q", pass, r.Addr, r.Class, r.ImportID)
	}
}

// resolution is addr's resolution: a rendered id from either pass first,
// then the configuration pass's answer, then the other's.
func (r *rootResolver) resolution(addr addrs.AbsResourceInstance) (identity.Resolution, bool) {
	base, okBase := identity.Resolution{}, false
	if r.resolved != nil {
		base, okBase = r.resolved.Get(addr)
	}
	live, okLive := identity.Resolution{}, false
	if r.resolvedLive != nil {
		live, okLive = r.resolvedLive.Get(addr)
	}
	switch {
	case okBase && base.Class == identity.ClassConcrete && base.ImportID != "":
		return base, true
	case okLive && live.Class == identity.ClassConcrete && live.ImportID != "":
		return live, true
	case okBase:
		return base, true
	}
	return live, okLive
}

// resolvedInstances is every instance either pass lists.
func (r *rootResolver) resolvedInstances() []identity.Resolution {
	var out []identity.Resolution
	for _, res := range []*identity.Result{r.resolved, r.resolvedLive} {
		if res != nil {
			out = append(out, res.All()...)
		}
	}
	return out
}

// composedID is the import id the service mints for inst from its
// configuration and the account, for a type whose identity row leaves the
// id to the cloud and whose ARN is nonetheless composed from its arguments
// ([discovery.ComposedARN]), and false otherwise. It never changes the
// type's identity class: pairing takes it as a candidate id that the
// provider's read confirms, and -ids compares it with the pair.
func (r *rootResolver) composedID(ctx context.Context, typeName string, inst staticeval.Instance) (string, bool) {
	return discovery.ComposedARN(ctx, typeName, inst.Module, inst.Resource, r.cloud.AccountID, inst.Rep)
}

// expand is every instance the root declares as far as the last
// [rootResolver.resolve] knows: base (the static expansion) with the
// instances resolution lists for the undetermined blocks and those a
// for_each over another block's instances gives, in address order, and the
// blocks still undetermined.
func (r *rootResolver) expand(base []declaredInstance, undetermined []undeterminedBlock) ([]declaredInstance, []undeterminedBlock) {
	extra, und := r.fromResolution(base, undetermined)
	all := append(append([]declaredInstance(nil), base...), extra...)
	more, und := overBlockInstances(r.config, all, und)
	all = append(all, more...)
	sort.Slice(all, func(i, j int) bool { return all[i].Addr.String() < all[j].Addr.String() })
	return all, und
}

// fromResolution is the instances identity resolution lists for blocks the
// static expansion could not (a for_each over another block's instances, a
// map whose keys are written out and whose values read resource
// attributes), and the blocks still without instances.
func (r *rootResolver) fromResolution(base []declaredInstance, undetermined []undeterminedBlock) ([]declaredInstance, []undeterminedBlock) {
	if len(undetermined) == 0 {
		return nil, undetermined
	}
	known := make(map[string]bool, len(base))
	for _, d := range base {
		known[d.Addr.String()] = true
	}
	var extra []declaredInstance
	var still []undeterminedBlock
	for _, u := range undetermined {
		found := 0
		for _, res := range r.resolvedInstances() {
			addr := res.Addr
			if addr.Resource.Resource.Mode != addrs.ManagedResourceMode || known[addr.String()] {
				continue
			}
			block := addr.ContainingResource().String()
			module := addr.Module.String()
			if block != u.Address && module != u.Address && !strings.HasPrefix(module, u.Address+".") && !strings.HasPrefix(module, u.Address+"[") {
				continue
			}
			cfg := r.config.Descendent(addr.Module.Module())
			if cfg == nil || cfg.Module == nil {
				continue
			}
			rc, ok := cfg.Module.ManagedResources[addr.Resource.Resource.String()]
			if !ok {
				continue
			}
			if (rc.Count != nil || rc.ForEach != nil) && addr.Resource.Key == addrs.NoKey {
				continue
			}
			known[addr.String()] = true
			extra = append(extra, declaredInstance{Addr: addr, Module: cfg, Resource: rc})
			found++
		}
		if found == 0 {
			still = append(still, u)
		}
	}
	return extra, still
}

// declared is [CheckDeclared] for addr, with one more answer: an address
// whose count or for_each is not statically known is declared when the
// expansion all (from [rootResolver.expand]) lists it. Such an instance's
// scope has its key, and each.value unknown: what reads each.value does
// not evaluate, and the identity check says so rather than guessing.
func (r *rootResolver) declared(ctx context.Context, addr addrs.AbsResourceInstance, all []declaredInstance) DeclaredCheck {
	decl := CheckDeclared(ctx, r.config, addr)
	if decl.Verdict != DeclaredUndetermined {
		return decl
	}
	for _, d := range all {
		if !d.Addr.Equal(addr) {
			continue
		}
		scope, _, ok := staticeval.ModuleScope(ctx, r.config, addr.Module)
		if !ok || d.Module == nil || d.Resource == nil {
			return decl
		}
		return DeclaredCheck{Verdict: Declared, Module: d.Module, Instance: staticeval.Instance{
			Module:   scope,
			Resource: d.Resource,
			Rep:      keyRepetition(addr.Resource.Key),
		}}
	}
	return decl
}

// keyRepetition is the repetition data an instance key gives with nothing
// else known: count.index, or each.key with each.value unknown.
func keyRepetition(key addrs.InstanceKey) instances.RepetitionData {
	switch k := key.(type) {
	case addrs.IntKey:
		return instances.RepetitionData{CountIndex: cty.NumberIntVal(int64(k))}
	case addrs.StringKey:
		return instances.RepetitionData{EachKey: cty.StringVal(string(k)), EachValue: cty.DynamicVal}
	}
	return instances.RepetitionData{}
}

// withUnreadUnknown is results with every data source the read phase did
// not answer (one with no count or for_each, in a module instance reached
// without either) given as unknown. A data source pairing cannot read,
// such as another root's state through a platform that is gone, then
// leaves unknown exactly what depends on it: an id built from it does not
// render, while a count over a list whose length is written out, or a
// for_each over a map whose keys are, still expands.
func withUnreadUnknown(root *configs.Config, results map[string]cty.Value) map[string]cty.Value {
	out := make(map[string]cty.Value, len(results))
	for k, v := range results {
		out[k] = v
	}
	answered := map[string]bool{}
	for k := range results {
		if addr, diags := addrs.ParseAbsResourceInstanceStr(k); !diags.HasErrors() {
			answered[addr.ContainingResource().String()] = true
		}
	}
	for _, mod := range staticModuleInstances(root) {
		cfg := root.Descendent(mod.Module())
		if cfg == nil || cfg.Module == nil {
			continue
		}
		for _, dr := range cfg.Module.DataResources {
			if dr.Count != nil || dr.ForEach != nil {
				continue
			}
			block := dr.Addr().Absolute(mod)
			if answered[block.String()] {
				continue
			}
			out[block.Instance(addrs.NoKey).String()] = cty.DynamicVal
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
