// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/lang/marks"
	"github.com/intentius/choudoufu/internal/plugins"
	"github.com/intentius/choudoufu/internal/policy/hclpolicy"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// policyDataSources is the [hclpolicy.DataSourceReader] behind
// -policy-data-sources (GitHub issue #2497): core::getdatasource reads a
// data source through the root module's own configuration of the
// provider, with the run's credentials.
//
//   - The provider is the one the policy block's required_providers names
//     for the data source type's prefix, its source read as a
//     configuration reads it (hashicorp/aws is registry.opentofu.org's).
//   - The root module must use that provider: name it in
//     required_providers, configure it in a provider block, or have a
//     resource or data block that uses it. Otherwise the call fails, rather
//     than configure a provider the configuration never asked for.
//   - The configuration is the root module's default (unaliased) provider
//     block, evaluated as live roots evaluate provider blocks: variables,
//     locals and functions, no resource or data source. With no block the
//     provider is configured empty, as an implied provider is, and reads
//     its settings from the environment.
//   - Every failure, from a provider that is not installed to a read the
//     provider refuses, is an error, and the check fails.
//
// Values the data source's schema marks sensitive are marked so for the
// policy and are added to the redaction of the check's messages.
type policyDataSources struct {
	lib plugins.Library

	mu     sync.Mutex
	config *configs.Config
	mgr    plugins.ProviderManager
	byAddr map[addrs.Provider]providers.Interface
	// sensitive are the sensitive values read so far, in the generic JSON
	// form [policycheck.Redactor.Add] takes.
	sensitive []any
}

func newPolicyDataSources(lib plugins.Library) *policyDataSources {
	return &policyDataSources{lib: lib}
}

// begin readies the reader for one check of a plan of config.
func (r *policyDataSources) begin(config *configs.Config) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config = config
	r.sensitive = nil
}

// end shuts down every provider the check started and returns the
// sensitive values it read.
func (r *policyDataSources) end(ctx context.Context) []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mgr != nil {
		_ = r.mgr.Shutdown(context.WithoutCancel(ctx))
	}
	r.mgr = nil
	r.byAddr = nil
	r.config = nil
	out := r.sensitive
	r.sensitive = nil
	return out
}

func (r *policyDataSources) ReadDataSource(ctx context.Context, req hclpolicy.DataSourceRequest) (cty.Value, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.config == nil || r.config.Module == nil {
		return cty.NilVal, fmt.Errorf("there is no configuration to read providers from (this is a bug in choudoufu)")
	}
	addr, diags := addrs.ParseProviderSourceString(req.ProviderSource)
	if diags.HasErrors() {
		return cty.NilVal, fmt.Errorf("required_providers gives %q the source %q, which is not a provider source: %s", req.ProviderName, req.ProviderSource, diags.Err())
	}
	root := r.config.Module
	if !rootUsesProvider(root, addr) {
		return cty.NilVal, fmt.Errorf("the root module does not use provider %s, which the policy's required_providers names for %q. core::getdatasource reads only through a provider the root module uses", addr, req.ProviderName)
	}
	if !r.lib.HasProvider(addr) {
		return cty.NilVal, fmt.Errorf("provider %s is not installed; run \"choudoufu init\"", addr)
	}
	if r.mgr == nil {
		r.mgr = r.lib.NewProviderManager()
		r.byAddr = map[addrs.Provider]providers.Interface{}
	}

	schema, schemaDiags := r.mgr.GetProviderSchema(ctx, addr)
	if schemaDiags.HasErrors() {
		return cty.NilVal, fmt.Errorf("cannot read the schema of provider %s: %w", addr, schemaDiags.Err())
	}
	ds, ok := schema.DataSources[req.Type]
	if !ok || ds.Block == nil {
		return cty.NilVal, fmt.Errorf("provider %s has no data source %s", addr, req.Type)
	}
	cfg, err := ds.Block.CoerceValue(req.Config)
	if err != nil {
		return cty.NilVal, fmt.Errorf("the configuration does not fit the schema of %s: %s", req.Type, describePathError(err))
	}

	provider, err := r.provider(ctx, root, addr, schema)
	if err != nil {
		return cty.NilVal, err
	}
	validate := provider.ValidateDataResourceConfig(ctx, providers.ValidateDataResourceConfigRequest{TypeName: req.Type, Config: cfg})
	if validate.Diagnostics.HasErrors() {
		return cty.NilVal, fmt.Errorf("provider %s refused the configuration: %w", addr, validate.Diagnostics.Err())
	}
	resp := provider.ReadDataSource(ctx, providers.ReadDataSourceRequest{TypeName: req.Type, Config: cfg})
	if err := ctx.Err(); err != nil {
		return cty.NilVal, fmt.Errorf("the read did not finish: %w", err)
	}
	if resp.Diagnostics.HasErrors() {
		return cty.NilVal, fmt.Errorf("provider %s could not read it: %w", addr, resp.Diagnostics.Err())
	}
	v := resp.State
	if v == cty.NilVal || v.IsNull() || !v.IsWhollyKnown() {
		return cty.NilVal, fmt.Errorf("provider %s returned no known value", addr)
	}
	v, _ = v.UnmarkDeep()
	pvm := ds.Block.ValueMarks(v, nil, nil)
	if err := r.rememberSensitive(v, pvm); err != nil {
		return cty.NilVal, err
	}
	return v.MarkWithPaths(pvm), nil
}

// provider returns the configured provider for addr, configuring it on
// first use from the root module's default provider block.
func (r *policyDataSources) provider(ctx context.Context, root *configs.Module, addr addrs.Provider, schema providers.ProviderSchema) (providers.Interface, error) {
	if p, ok := r.byAddr[addr]; ok {
		return p, nil
	}
	block := schema.Provider.Block
	if block == nil {
		block = &configschema.Block{}
	}
	abs := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addr}
	body := hcl.EmptyBody()
	ident := configs.StaticIdentifier{
		Module:  addrs.RootModule,
		Subject: fmt.Sprintf("provider.%s", root.LocalNameForProvider(addr)),
	}
	if found := providerBlockFor(root, abs); found != nil {
		body = found.Config
		ident.DeclRange = found.DeclRange
	}
	if root.StaticEvaluator == nil {
		return nil, fmt.Errorf("the root module's provider block for %s cannot be evaluated here", addr)
	}
	val, hclDiags := root.StaticEvaluator.DecodeBlock(ctx, body, block.DecoderSpec(), ident)
	if hclDiags.HasErrors() {
		return nil, fmt.Errorf("the root module's provider block for %s cannot be evaluated before the run: %s. core::getdatasource configures the provider from variables, locals and constants only", addr, hclDiags.Error())
	}
	if !val.IsWhollyKnown() {
		return nil, fmt.Errorf("the root module's provider block for %s holds a value that is not known before the run", addr)
	}
	p, diags := r.mgr.NewConfiguredProvider(ctx, addr, val)
	if diags.HasErrors() {
		return nil, fmt.Errorf("cannot configure provider %s: %w", addr, diags.Err())
	}
	r.byAddr[addr] = p
	return p, nil
}

// rememberSensitive keeps the values the schema marks sensitive, for the
// redaction of the check's messages.
func (r *policyDataSources) rememberSensitive(v cty.Value, pvm []cty.PathValueMarks) error {
	for _, m := range pvm {
		if !m.Marks.Has(marks.Sensitive) {
			continue
		}
		sub, err := m.Path.Apply(v)
		if err != nil || sub.IsNull() {
			continue
		}
		b, err := ctyjson.Marshal(sub, sub.Type())
		if err != nil {
			return fmt.Errorf("a sensitive value cannot be read for redaction: %w", err)
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var generic any
		if err := dec.Decode(&generic); err != nil {
			return fmt.Errorf("a sensitive value cannot be read for redaction: %w", err)
		}
		r.sensitive = append(r.sensitive, generic)
	}
	return nil
}

// rootUsesProvider reports whether mod names addr in required_providers,
// configures it in a provider block, or has a resource or data block that
// uses it.
func rootUsesProvider(mod *configs.Module, addr addrs.Provider) bool {
	if mod.ProviderRequirements != nil {
		for _, rp := range mod.ProviderRequirements.RequiredProviders {
			if rp.Type == addr {
				return true
			}
		}
	}
	for _, pc := range mod.ProviderConfigs {
		if mod.ProviderForLocalConfig(addrs.LocalProviderConfig{LocalName: pc.Name}) == addr {
			return true
		}
	}
	for _, rs := range []map[string]*configs.Resource{mod.ManagedResources, mod.DataResources} {
		for _, res := range rs {
			if res.Provider == addr {
				return true
			}
		}
	}
	return false
}

// describePathError writes a cty path error with its path.
func describePathError(err error) string {
	if pe, ok := err.(cty.PathError); ok && len(pe.Path) > 0 {
		return fmt.Sprintf("%s: %s", tfdiags.FormatCtyPath(pe.Path), pe.Error())
	}
	return err.Error()
}
