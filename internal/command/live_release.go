// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/discovery"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/lint"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/live/providerscope"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/live/untag"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/staterecord"
)

// LiveReleaseCommand backs one root out of live markers: it removes this
// engine's ownership markers from every resource that carries the root's
// estate, then deletes the estate's record and output objects. It never
// deletes or changes a cloud resource in any other way.
//
// # Finding what the estate owns
//
// The run is the front half of a plan: the same configuration load, lint,
// data reads, identity resolution and marker discovery (liveDiscover), so it
// finds what a plan would call this estate's, by marker and by record. Every
// instance that pass makes concrete is a candidate, declared or not, and so
// is every undeclared resource the sweep saw carrying the estate's marker.
// Nothing is removed because the configuration names it: each candidate is
// read through its provider, and only one whose tofu-estate is exactly this
// estate is touched ([untag.ReleaseEstate]).
//
// # The write
//
// The removal is the marker writer run backwards: the same marker-only
// provider plan and apply untag's release uses for every surface (an AWS or
// ARM tags map, a Kubernetes labels map, a GCP labels map, and an API patch
// for a manifest). It removes every key in [markers.TagKeys] that the object
// carries, in one write, so no object is ever left with an address and no
// estate. Other tags are copied through unchanged; a plan that would change
// anything else is refused for that resource.
//
// # Order
//
// Markers first, records last, and records only when no marker removal
// failed. A marker is what a plan reads ownership from; a record is never
// read as permission to delete a cloud object. So while any marker is left,
// its record stays beside it, and a plan reads that resource exactly as it
// did before the run: owned, with its record. A resource whose marker is
// gone and whose record remains is not proposed for destruction, because no
// marker claims it. A rerun finds the markers still in place and finishes.
type LiveReleaseCommand struct {
	Meta
}

// LiveReleaseCommander is live-release's entry in the new CLI's command
// tree. See [LiveCommanders].
func LiveReleaseCommander() Command {
	cmd := Command{
		Name:  "live-release",
		Short: (&LiveReleaseCommand{}).Synopsis(),
	}
	args := arguments.BindLiveRelease(&cmd.CommandLine)
	applyLegacyHelp(&cmd, (&LiveReleaseCommand{}).Help())
	cmd.Run = func(meta Meta) int {
		return (&LiveReleaseCommand{Meta: meta}).Execute(args)
	}
	return cmd
}

func (c *LiveReleaseCommand) Run(rawArgs []string) int {
	return RunCommand(LiveReleaseCommander(), c.Meta, rawArgs)
}

func (c *LiveReleaseCommand) Execute(args *arguments.LiveRelease) int {
	ctx := c.CommandContext()
	var diags tfdiags.Diagnostics

	var err error
	if c.pluginPath, err = c.loadPluginPath(); err != nil {
		c.View.Diagnostics(diags.Append(err))
		return 1
	}
	c.Meta.input = false
	diags = diags.Append(c.providerDevOverrideRuntimeWarnings())

	doc, runDiags := c.liveRelease(ctx, args)
	diags = diags.Append(runDiags)
	view := views.NewLiveRelease(c.View)
	if doc != nil {
		if args.JSON {
			view.JSON(*doc)
		} else {
			view.Report(*doc)
		}
	}
	if args.JSON {
		c.View.DiagnosticsToStderr(diags)
	} else {
		c.View.Diagnostics(diags)
	}
	if diags.HasErrors() || doc == nil || (args.Approve && !doc.Complete) {
		return 1
	}
	return 0
}

// liveNoEstateNamed is the refusal for a writing run of a root that resolves
// no estate. live-import -approve has always made it; live-release makes the
// same one.
func liveNoEstateNamed(command string) tfdiags.Diagnostic {
	return tfdiags.Sourceless(
		tfdiags.Error,
		"No estate named",
		command+" resolves the estate the way a live run does (the live block's estate argument, the configuration's tofu-estate tags, the backend key, then the root's path), and nothing here resolved one. Pass -estate=<name>.",
	)
}

// liveRelease is the pipeline: the plan's front half through discovery,
// the marker removals, then the records.
func (c *LiveReleaseCommand) liveRelease(ctx context.Context, args *arguments.LiveRelease) (*views.LiveReleaseDocument, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics

	readPar, parDiags := readParallelismSetting()
	diags = diags.Append(parDiags)
	if parDiags.HasErrors() {
		return nil, diags
	}

	// -estate goes in at the loader, as on live-import, plan and apply.
	c.useRunEstate(args.Estate)
	config, cfgDiags := c.loadConfig(ctx, ".")
	diags = diags.Append(cfgDiags)
	if cfgDiags.HasErrors() {
		return nil, diags
	}

	estate := args.Estate
	if estate != "" {
		if d := liveImportRunEstate(ctx, config, estate); d.HasErrors() {
			return nil, diags.Append(d)
		}
	} else {
		var estateDiags tfdiags.Diagnostics
		estate, _, estateDiags = liveEstateFor(ctx, "", config)
		diags = diags.Append(estateDiags)
		if estateDiags.HasErrors() {
			return nil, diags
		}
		if estate == "" {
			return nil, diags.Append(liveNoEstateNamed("live-release"))
		}
	}

	var rs *configs.LiveRecordStore
	var rt *configs.LiveRetry
	if config.Module != nil && config.Module.Live != nil {
		rs, rt = config.Module.Live.RecordStore, config.Module.Live.Retry
	}
	store, storeDiags := openRecordStoreForRelease(ctx, projection.NewRecordStore, rs, rt, estate)
	diags = diags.Append(storeDiags)
	if storeDiags.HasErrors() {
		return nil, diags
	}
	if rs != nil {
		c.liveEstateOutputs().open(store, rs, estate, "")
	}

	coreOpts, err := c.contextOpts(ctx)
	if err != nil {
		return nil, diags.Append(err)
	}
	provs := newProjectionProviders(config, coreOpts.Plugins)
	defer func() { diags = diags.Append(provs.close(ctx)) }()

	schemas := provs.resourceSchemas(ctx)
	if issues := lint.CheckWith(ctx, config, lint.Context{Schemas: schemas}); len(issues) > 0 {
		diags = diags.Append(lint.Diagnostics(issues))
		if lint.HasErrors(issues) {
			return nil, diags
		}
	}

	dataResults, drDiags := liveDataReads(ctx, config, provs, schemas, nil)
	diags = diags.Append(drDiags)
	if drDiags.HasErrors() {
		return nil, diags
	}
	resolutions, idDiags := liveResolve(ctx, config, provs, schemas, dataResults, nil)
	diags = diags.Append(idDiags)
	if idDiags.HasErrors() {
		return nil, diags
	}
	recordStore := projection.NewRecordEnvelopeStore(store, recordKeyPrefixFor(config, estate))
	var pdDiags tfdiags.Diagnostics
	// Serving, as live-import's: every resource this command checks is
	// read through its provider, so configuring that provider is a
	// precondition of the release. A provider block that reads a data
	// source of a provider this folder manages nothing through - the
	// cluster's own address read from the cloud that hosts it - is
	// configured from that read, the way the plan's graph configures it.
	provs.providerDataResults, provs.providerManagedResults, pdDiags = liveProviderDataReads(ctx, config, provs, schemas, resolutions, recordStore, readPar, nil, nil, true)
	diags = diags.Append(pdDiags)
	if pdDiags.HasErrors() {
		return nil, diags
	}

	var recordShrinkStore *projection.RecordStore
	if nodeResolveEnabled() {
		recordShrinkStore = recordStore
	}
	pol := livePolicy(config.Module.Live, estate)
	deposed := collectDeposedRecords(ctx, recordStore, config, resolutions.All(), nil)
	disco, primary, providerOf, discoDiags := liveDiscover(ctx, config, resolutions, nil, estate, provs, pol, store, views.NewLivePlan(c.View), recordShrinkStore, deposed, nil, false, nil)
	diags = diags.Append(discoDiags)
	if discoDiags.HasErrors() {
		// The plan refuses here too: a marker problem means the estate's
		// ownership records disagree, and which object an address names is
		// then not known.
		return nil, diags
	}

	// An instance whose record holds its identity is not swept for its
	// marker (the node resolver reads it from the record), so discovery
	// leaves it unbound; the record is where its id is. It can still carry
	// a marker: -approve stamps a taggable object and records it too.
	recorded := func(addr addrs.AbsResourceInstance) (projection.LocatedRecord, bool, error) {
		if recordStore == nil {
			return projection.LocatedRecord{}, false, nil
		}
		rec, _, _, found, err := recordStore.GetIdentity(ctx, addr)
		return rec, found, err
	}
	groups, unread, stamped := liveReleaseTargets(config, resolutions.All(), disco, primary, providerOf, schemas, recorded)
	resources, releaseDiags := liveReleaseMarkers(ctx, groups, estate, !args.Approve, func(ctx context.Context, g untagGroup, dryRun bool) (*untag.Result, tfdiags.Diagnostics) {
		provider, err := provs.ConfiguredProvider(ctx, g.Provider)
		if err != nil {
			return nil, tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, "Provider unavailable for the marker release",
				fmt.Sprintf("Provider %s could not be configured, so %d resource(s) it reaches were not checked for estate %q's markers: %s. Nothing was changed through it.", g.Provider, len(g.Targets), estate, err)))
		}
		return untag.ReleaseEstate(ctx, provider, liveUntagCluster(provs.kubernetesSweepers(), g.Provider), estate, dryRun, g.Targets)
	})
	diags = diags.Append(releaseDiags)

	doc := &views.LiveReleaseDocument{
		Format:    views.LiveReleaseFormat,
		Estate:    estate,
		Approve:   args.Approve,
		Resources: resources,
		Unread:    unread,
	}
	markersDone := !releaseDiags.HasErrors()
	for _, r := range resources {
		if r.Outcome == views.LiveReleaseFailed {
			markersDone = false
		}
	}
	// A resource -approve stamped and recorded that this run could not read
	// may still carry a marker, and its record is the way back to it: the
	// records stay until it is read.
	var stampedUnread []string
	for _, u := range unread {
		if stamped[u.Address] {
			stampedUnread = append(stampedUnread, u.Address+": "+u.Reason)
		}
	}
	if len(stampedUnread) > 0 {
		markersDone = false
		if args.Approve {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Some recorded resources were not read",
				fmt.Sprintf("%d resource(s) estate %q recorded were not read, so they may still carry its markers and its records were kept:\n  - %s\nFix what kept each one unread and run live-release -approve again.", len(stampedUnread), estate, strings.Join(stampedUnread, "\n  - "))))
		}
	}
	var recDiags tfdiags.Diagnostics
	doc.Records, recDiags = liveReleaseRecords(ctx, store, liveReleasePrefixes(rs, estate), args.Approve, markersDone)
	diags = diags.Append(recDiags)
	doc.Complete = markersDone && !recDiags.HasErrors() && doc.Records.Kept == ""
	for _, o := range doc.Records.Objects {
		if o.Outcome == views.LiveReleaseFailed {
			doc.Complete = false
		}
	}
	return doc, diags
}

// openRecordStoreForRelease opens the estate's record store, or returns nil
// for a root with no record_store. A store that will not open stops the run,
// as it does live-import's: the records are half of what is removed. No
// contract is asserted; deleting the estate's own objects needs none of the
// guarantees a write of new records does.
func openRecordStoreForRelease(ctx context.Context, open recordStoreOpener, rs *configs.LiveRecordStore, rt *configs.LiveRetry, estate string) (staterecord.Store, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	if rs == nil {
		return nil, diags
	}
	opts, err := recordStoreOpenOptions()
	if err != nil {
		return nil, diags.Append(recordStoreOpenDiag(rs.Type, err))
	}
	store, err := open(ctx, rs, rt, estate, ".", opts...)
	if err != nil {
		return nil, diags.Append(recordStoreOpenDiag(rs.Type, err))
	}
	return store, diags.Append(bucketWaiverWarnings(rs))
}

// liveReleasePrefixes are the record store namespaces this estate owns: its
// records (the record_store block's key_prefix when it sets one), its root
// outputs and its discovery hint. Nil with no record_store.
func liveReleasePrefixes(rs *configs.LiveRecordStore, estate string) []string {
	if rs == nil {
		return nil
	}
	return []string{
		projection.RecordStoreKeyPrefix(rs, estate),
		projection.RootOutputKeyPrefix(estate),
		projection.HintKeyPrefix(estate),
	}
}

// liveReleaseTargets turns what discovery made of the estate into the
// resources to read, grouped by the provider configuration that reaches
// them. Candidates are every undeclared resource the sweep saw carrying the
// estate's marker, and every instance discovery left with a concrete
// identity: bound by marker or record, or derived from configuration. A
// parent-derived identity is rendered from its parents' ids when every part
// it needs is an id. Types with no marker surface carry no marker and are
// left out. An instance discovery left unbound because the estate's record
// holds its identity is read by the id in its record, whatever its class:
// it may carry a marker as well. A declared instance whose type can carry a
// marker and whose identity this run cannot settle is returned in unread.
func liveReleaseTargets(config *configs.Config, all []identity.Resolution, disco *discovery.Result, primary addrs.AbsProviderConfig, providerOf map[string]addrs.AbsProviderConfig, schemas map[string]providers.Schema, recorded func(addrs.AbsResourceInstance) (projection.LocatedRecord, bool, error)) ([]untagGroup, []views.LiveReleaseUnread, map[string]bool) {
	var groups []untagGroup
	byProvider := map[string]int{}
	seen := map[string]bool{}
	add := func(p addrs.AbsProviderConfig, t untag.Target) {
		if p.Provider.Type == "" {
			return
		}
		schema, ok := schemas[t.TypeName]
		if !ok || schema.Block == nil {
			return
		}
		if _, ok := substrate.SurfaceOf(p.Provider.Type, schema.Block); !ok {
			return
		}
		id := t.ImportID
		if id == "" && t.Identity != cty.NilVal && !t.Identity.IsNull() {
			id = t.Identity.GoString()
		}
		key := untagGroupKey(p) + "\x00" + t.TypeName + "\x00" + id
		if seen[key] {
			return
		}
		seen[key] = true
		t.ProviderType = p.Provider.Type
		pk := untagGroupKey(p)
		i, ok := byProvider[pk]
		if !ok {
			i = len(groups)
			byProvider[pk] = i
			groups = append(groups, untagGroup{Provider: p})
		}
		groups[i].Targets = append(groups[i].Targets, t)
	}

	var resolved []identity.Resolution
	if disco != nil {
		for _, o := range disco.Orphans {
			addr := o.Normalized
			if o.Addressable {
				addr = o.Addr.String()
			}
			p := o.Provider
			if p.Provider.Type == "" {
				p = primary
			}
			add(p, untag.Target{TypeName: o.TypeName, ImportID: o.ImportID, Identity: o.Identity, Marker: addr, DisplayName: o.DisplayName})
		}
		resolved = disco.Resolutions
	} else {
		resolved = all
	}

	ids := make(map[string]string, len(resolved))
	for _, r := range resolved {
		if r.Class == identity.ClassConcrete && r.ImportID != "" {
			ids[r.Addr.String()] = r.ImportID
		}
	}

	unread := []views.LiveReleaseUnread{}
	// stamped is every unread address the record store holds a record
	// for, or could not say: -approve records what it stamps, so each one
	// may still carry a marker.
	stamped := map[string]bool{}
	for _, r := range resolved {
		typeName := r.Addr.Resource.Resource.Type
		p, declared := liveReleaseProviderOf(config, r.Addr)
		if !declared {
			p = providerOf[r.Addr.String()]
			if p.Provider.Type == "" {
				p = primary
			}
		}
		switch r.Class {
		case identity.ClassConcrete:
			if r.ImportID != "" || (r.Identity != cty.NilVal && !r.Identity.IsNull() && r.Identity.IsWhollyKnown()) {
				add(p, untag.Target{TypeName: typeName, ImportID: r.ImportID, Identity: r.Identity, Marker: r.Addr.String()})
				continue
			}
		case identity.ClassParentDerived:
			if r.Formula != nil {
				id, ok := r.Formula.Render(func(parent addrs.AbsResourceInstance, attr string) (string, bool) {
					v, ok := ids[parent.String()]
					return v, ok && attr == "id"
				})
				if ok && id != "" {
					add(p, untag.Target{TypeName: typeName, ImportID: id, Marker: r.Addr.String()})
					continue
				}
			}
		}
		// Not settled above: the sweep found no marker, the record holds its
		// identity and no sweep looked, or its id is built from a parent
		// value other than an id (a generated name). The record the stamping
		// wrote holds the id it stamped; it is read like any other, and with
		// no record nothing here names it.
		if recorded != nil {
			rec, found, err := recorded(r.Addr)
			switch {
			case err != nil:
				if liveReleaseCanCarry(p, schemas[typeName]) {
					unread = append(unread, views.LiveReleaseUnread{
						Address: r.Addr.String(),
						Type:    typeName,
						Reason:  fmt.Sprintf("its record could not be read (%s), so it was not read. Check it for tofu-* tags with the cloud's own tools.", err),
					})
					stamped[r.Addr.String()] = true
				}
				continue
			case found && rec.ImportID != "":
				add(p, untag.Target{TypeName: typeName, ImportID: rec.ImportID, Marker: r.Addr.String()})
				continue
			case !found && r.Class != identity.ClassConcrete && r.Class != identity.ClassParentDerived:
				// Never stamped: no record, and no marker the sweep saw.
				continue
			}
			// A record of identity components and no import id, or an id
			// this run cannot settle.
			if found && liveReleaseCanCarry(p, schemas[typeName]) {
				stamped[r.Addr.String()] = true
			}
		} else if r.Class != identity.ClassConcrete && r.Class != identity.ClassParentDerived {
			continue
		}
		if !declared || !liveReleaseCanCarry(p, schemas[typeName]) {
			continue
		}
		unread = append(unread, views.LiveReleaseUnread{
			Address: r.Addr.String(),
			Type:    typeName,
			Reason:  "its identity could not be settled from configuration, its parents' ids or its record, so it was not read. Check it for tofu-* tags with the cloud's own tools.",
		})
	}
	sort.Slice(unread, func(i, j int) bool { return unread[i].Address < unread[j].Address })
	sort.SliceStable(groups, func(i, j int) bool { return untagGroupKey(groups[i].Provider) < untagGroupKey(groups[j].Provider) })
	return groups, unread, stamped
}

// liveReleaseCanCarry is whether a resource of schema, reached through
// provider p, has a surface a marker can be written on.
func liveReleaseCanCarry(p addrs.AbsProviderConfig, schema providers.Schema) bool {
	if schema.Block == nil {
		return false
	}
	_, ok := substrate.SurfaceOf(p.Provider.Type, schema.Block)
	return ok
}

// liveReleaseProviderOf is the provider configuration a declared instance's
// own block names, and false for an address no block declares.
func liveReleaseProviderOf(config *configs.Config, addr addrs.AbsResourceInstance) (addrs.AbsProviderConfig, bool) {
	modCfg, ok := identity.ConfigForModule(config, addr.Module)
	if !ok || modCfg == nil || modCfg.Module == nil {
		return addrs.AbsProviderConfig{}, false
	}
	rc := modCfg.Module.ResourceByAddr(addr.Resource.Resource)
	if rc == nil {
		return addrs.AbsProviderConfig{}, false
	}
	return providerscope.ResolveResource(modCfg, rc), true
}

// liveReleaseRelease is one provider configuration's marker release.
type liveReleaseRelease func(ctx context.Context, g untagGroup, dryRun bool) (*untag.Result, tfdiags.Diagnostics)

// liveReleaseMarkers runs release over every group and reports each target
// that carried this estate's marker, and each one that could not be
// checked. A failure on one group or one target never stops the rest.
func liveReleaseMarkers(ctx context.Context, groups []untagGroup, estate string, dryRun bool, release liveReleaseRelease) ([]views.LiveReleaseResource, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	out := []views.LiveReleaseResource{}
	for _, g := range groups {
		res, d := release(ctx, g, dryRun)
		diags = diags.Append(d)
		if res == nil {
			for _, t := range g.Targets {
				out = append(out, views.LiveReleaseResource{
					Address: t.Marker, Type: t.TypeName, ID: t.ImportID, Keys: []string{},
					Outcome: views.LiveReleaseFailed,
					Detail:  "Not checked: the provider configuration that reaches it could not be used.",
				})
			}
			continue
		}
		for _, o := range res.Outcomes {
			if o.OK && !o.Carried {
				continue
			}
			r := views.LiveReleaseResource{
				Address: o.Marker, Type: o.TypeName, ID: o.ImportID,
				Keys: o.Keys, Detail: o.Detail,
			}
			if r.Keys == nil {
				r.Keys = []string{}
			}
			switch {
			case !o.OK:
				r.Outcome = views.LiveReleaseFailed
			case dryRun:
				r.Outcome = views.LiveReleaseWould
			default:
				r.Outcome = views.LiveReleaseRemoved
			}
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Address != out[j].Address {
			return out[i].Address < out[j].Address
		}
		return out[i].ID < out[j].ID
	})
	if dryRun {
		return out, diags
	}
	var failed []string
	for _, r := range out {
		if r.Outcome == views.LiveReleaseFailed {
			failed = append(failed, fmt.Sprintf("%s (%s %s): %s", r.Address, r.Type, r.ID, r.Detail))
		}
	}
	if len(failed) > 0 {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Some markers were not removed",
			fmt.Sprintf("%d resource(s) still carry estate %q's markers, so its records were kept:\n  - %s\nFix each one and run live-release -approve again.", len(failed), estate, strings.Join(failed, "\n  - "))))
	}
	return out, diags
}

// liveReleaseRecords lists every object under prefixes and, under approve
// when markersDone, deletes each one. The provisioning sentinel a store
// keeps under the records prefix is the store's, not a record, and is left.
// A delete that fails is reported and the rest go on.
func liveReleaseRecords(ctx context.Context, store staterecord.Store, prefixes []string, approve, markersDone bool) (views.LiveReleaseRecords, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	rec := views.LiveReleaseRecords{Prefixes: []string{}, Objects: []views.LiveReleaseRecord{}}
	if store == nil || len(prefixes) == 0 {
		return rec, diags
	}
	rec.Prefixes = append(rec.Prefixes, prefixes...)

	var keys []string
	seen := map[string]bool{}
	for _, prefix := range prefixes {
		listed, err := store.List(ctx, staterecord.NamespacePrefix(prefix))
		if err != nil {
			return rec, diags.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot list the estate's records",
				fmt.Sprintf("Listing %s in the record store failed: %s. No record was deleted.", prefix, err)))
		}
		for _, k := range listed {
			if seen[k] || !strings.HasPrefix(k, staterecord.NamespacePrefix(prefix)) {
				continue
			}
			if k == staterecord.NamespacePrefix(prefix)+staterecord.SentinelName || strings.HasSuffix(k, "/"+staterecord.SentinelName) {
				continue
			}
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	outcome := views.LiveReleaseWould
	switch {
	case approve && !markersDone:
		outcome = views.LiveReleaseKept
		rec.Kept = "a resource may still carry this estate's markers, and a marker's record stays beside it until the marker is gone."
	case approve:
		outcome = ""
	}
	var failed int
	for _, k := range keys {
		o := views.LiveReleaseRecord{Key: k, Outcome: outcome}
		if outcome == "" {
			if err := liveReleaseDelete(ctx, store, k); err != nil {
				o.Outcome = views.LiveReleaseFailed
				o.Detail = err.Error()
				failed++
			} else {
				o.Outcome = views.LiveReleaseRemoved
			}
		}
		rec.Objects = append(rec.Objects, o)
	}
	if failed > 0 {
		diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Some records were not deleted",
			fmt.Sprintf("%d of %d record object(s) under this estate's prefixes could not be deleted; the report names each one. Run live-release -approve again to delete the rest.", failed, len(keys))))
	}
	return rec, diags
}

// liveReleaseDelete deletes one record object at the version it holds now.
// A key already gone counts as deleted.
func liveReleaseDelete(ctx context.Context, store staterecord.Store, key string) error {
	_, version, exists, err := store.Get(ctx, key)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	err = store.Delete(ctx, key, version)
	var conflict *staterecord.VersionConflictError
	if errors.As(err, &conflict) && conflict.ActualVersion == "" {
		return nil
	}
	if err != nil {
		log.Printf("[WARN] live-release: deleting %s: %s", key, err)
	}
	return err
}

func (c *LiveReleaseCommand) Synopsis() string {
	return "Remove this estate's markers and records from one root"
}

func (c *LiveReleaseCommand) Help() string {
	helpText := `
Usage: choudoufu [global options] live-release [-estate=NAME] [-json] [-approve]

  Backs one root out of live resource markers. Run it in the root, after
  "choudoufu init". Without -approve it lists what it would remove and
  changes nothing.

  It finds this estate's resources the way a plan does: by marker, by
  record and from configuration. It reads each one, and only a resource
  whose tofu-estate tag is this estate's is listed. For each, it removes
  the marker keys it carries: tofu-estate, tofu-address, tofu-address-2 to
  -4 and tofu-slot (on Kubernetes the tofu-estate label, and on a
  kubernetes_manifest also the choudoufu.intentius.io/tofu-address
  annotation). Every other tag is kept. Another estate's markers are never
  touched. The write is a marker-only change, and a resource whose plan
  would change anything else is not written and is listed as failed. No
  resource is created, destroyed or otherwise changed.

  It then deletes the record store objects under this estate's prefixes:
  tofu-records/<estate>/ (or the record_store block's key_prefix),
  tofu-outputs/<estate>/ and tofu-hints/<estate>/. Nothing else in the
  store is touched.

  Markers go first. The records are deleted only when every marker was
  removed, so a resource that still carries a marker keeps its record. If
  a removal fails, for example because tagging is denied for that
  resource, the run reports it, carries on with the rest, keeps the
  records and exits 1. Fix it and run the command again: it finds what is
  left and finishes.

  A declared instance whose identity cannot be settled without a plan is
  listed as not read. Check those with the cloud's own tools.

Options:

  -estate=name     The estate to back out. Defaults to the estate a live
                   run of this configuration resolves. A configuration
                   that declares its estate keeps it, and a different name
                   is refused.

  -approve         Remove the markers, then the records. Without it,
                   nothing is changed.

  -json            Print the report as one JSON document (live_release
                   v1) on stdout.

  -var 'foo=bar'   Set a root variable, as plan does. Repeatable.

  -var-file=file   Read root variable values from a file, as plan does.
                   Repeatable.

  -no-color        If specified, output won't contain any color.
`
	return strings.TrimSpace(helpText)
}
