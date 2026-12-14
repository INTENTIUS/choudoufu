// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/arguments"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/dataread"
	"github.com/intentius/choudoufu/internal/live/liveimport"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/pkg/cloudcontrol"
)

// executePair is `live-import -pair-out=FILE -index-store=DIR` (GitHub
// issue #2445): pair the root's declared instances with the newest listing
// in the store of the account the root's credentials resolve to, write the
// pairs file and the report beside it, and print the report. It writes
// nothing to the cloud. Its cloud calls are the caller-identity read for
// each provider configuration whose account the configuration does not
// state, and a Cloud Control GetResource for a listed object whose import
// id needs its model.
func (c *LiveImportCommand) executePair(ctx context.Context, args *arguments.LiveImport, diags tfdiags.Diagnostics) int {
	view := views.NewLiveImport(c.View)
	fail := func(more tfdiags.Diagnostics) int {
		c.View.Diagnostics(diags.Append(more))
		return 1
	}
	// With -imports-out the run goes on to what -ids=<PairOut>
	// -imports-out does, with its refusals first, so a refused run costs
	// nothing. That half resolves its estate as -ids would.
	idsArgs := *args
	idsArgs.IDsPath, idsArgs.PairOut, idsArgs.IndexStore = args.PairOut, "", ""
	if args.ImportsOut != "" {
		if d := importsOutWritable(args.ImportsOut); d != nil {
			return fail(tfdiags.Diagnostics{}.Append(d))
		}
	}

	c.useRunEstate(args.Estate)
	cfg, cfgDiags := c.loadConfig(ctx, ".")
	diags = diags.Append(cfgDiags)
	if cfgDiags.HasErrors() {
		c.View.Diagnostics(diags)
		return 1
	}
	if args.Estate != "" {
		if estateDiags := liveImportRunEstate(ctx, cfg, args.Estate); estateDiags.HasErrors() {
			return fail(estateDiags)
		}
	} else {
		estate, _, estateDiags := liveEstateFor(ctx, "", cfg)
		diags = diags.Append(estateDiags)
		// GitHub issue #2445: pairing writes no marker, so a root with no
		// live setup pairs under a derived name, used only as a label.
		if estate == "" && !estateDiags.HasErrors() {
			estate = liveImportReadOnlyEstate(cfg)
		}
		if estate == "" {
			return fail(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"No estate named",
				"live-import resolves the estate the way a live run does (the live block's estate argument, the configuration's tofu-estate tags, the backend key, then the root's path), and nothing here resolved one. Pass -estate=<name>.",
			)))
		}
		args.Estate = estate
	}

	scopes := newPairingProviders(cfg)
	choice, root, providersFor, models, scopeDiags := c.pairListing(ctx, args, scopes)
	if scopeDiags.HasErrors() {
		return fail(scopeDiags)
	}

	existing, err := os.ReadFile(args.PairOut)
	if os.IsNotExist(err) {
		existing, err = nil, nil
	}
	if err != nil {
		return fail(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot read the pairs file", err.Error())))
	}

	// GitHub issue #2445, the cold-start walk: pairing reads what -ids
	// reads. The providers' schemas and the identity data reads (the
	// caller's account, a partition, a policy document) let identity
	// render what a live plan renders, and each pair is read back through
	// its provider, which confirms it and renders the ids built from it.
	// Every read is read-only; a phase that fails leaves pairing with less
	// to go on, never with a refusal.
	var live liveimport.Providers
	var schemas map[string]providers.Schema
	var dataResults map[string]cty.Value
	var dataUnread []dataread.Unread
	c.pairOpenEstateOutputs(ctx, cfg, args.Estate)
	if coreOpts, err := c.contextOpts(ctx); err == nil {
		provs := newProjectionProviders(cfg, coreOpts.Plugins)
		defer provs.close(ctx)
		// Configure each provider as -ids and -imports-out do: a provider
		// block that reads a data source (terraform_remote_state of the
		// folder upstream) is answered by the provider-configuration data
		// reads, and with no record store and no state, as -imports-out
		// runs them. Without them the confirming reads failed to
		// configure the provider where the imports run did not.
		liveImportProviderDataReads(ctx, cfg, provs, nil, nil)
		schemas = provs.resourceSchemas(ctx)
		var drDiags tfdiags.Diagnostics
		dataResults, dataUnread, drDiags = pairingDataReads(ctx, cfg, provs, schemas, pairingDemands(cfg, choice.Version.Substrate()))
		for _, d := range drDiags {
			log.Printf("[TRACE] live-import: pairing's identity data reads: %s", d.Description().Summary)
		}
		live = provs
	} else {
		log.Printf("[TRACE] live-import: pairing reads nothing through providers: %s", err)
	}

	res, pairDiags := liveimport.PairDeclared(ctx, liveimport.PairingRequest{
		Config:      cfg,
		Estate:      args.Estate,
		Index:       choice.Version,
		IndexScope:  choice.ScopeKey,
		IndexName:   choice.Name,
		IndexStore:  args.IndexStore,
		IndexNote:   choice.Note,
		RootAccount: root.Account,
		Providers:   providersFor,
		Models:      models,
		Schemas:     schemas,
		DataResults: dataResults,
		Live:        live,
		DataWaits:   c.pairingDataWaits(ctx, cfg, dataResults),
		DataUnread:  pairingUnreadReasons(dataUnread),
		PairsPath:   args.PairOut,
		// The read each unread read waited on, so the report names a
		// dependent in the line of the read it follows from.
		DataUnreadAfter: pairingUnreadAfter(dataUnread),
		Existing:        existing,
	})
	diags = diags.Append(pairDiags)
	if pairDiags.HasErrors() || res == nil {
		c.View.Diagnostics(diags)
		return 1
	}

	reportJSON, err := views.MarshalLiveImportPairing(res.Report)
	if err != nil {
		return fail(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot encode the pairing report", err.Error())))
	}
	if err := writeFileReplacing(args.PairOut, res.File); err != nil {
		return fail(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot write the pairs file", err.Error())))
	}
	if err := writeFileReplacing(args.PairOut+".report.json", reportJSON); err != nil {
		return fail(tfdiags.Diagnostics{}.Append(tfdiags.Sourceless(tfdiags.Error, "Cannot write the pairing report", err.Error())))
	}

	stopped := false
	if args.ImportsOut != "" {
		doc, idsDiags := c.pairThenImports(ctx, &idsArgs)
		diags = diags.Append(idsDiags)
		stopped = doc == nil
		if args.JSON {
			res.Report.ImportsOut = doc
		} else {
			view.Pairing(res.Report)
			if doc != nil {
				view.IDs(*doc)
			}
		}
	}
	if args.JSON {
		view.PairingJSON(res.Report)
	} else if args.ImportsOut == "" {
		view.Pairing(res.Report)
	}
	c.View.Diagnostics(diags)
	if diags.HasErrors() || stopped {
		return 1
	}
	return 0
}

// pairThenImports is the second half of -pair-out with -imports-out: the
// -ids run over the pairs file just written, as a separate
// "live-import -ids=<file> -imports-out=<file>" would make it.
func (c *LiveImportCommand) pairThenImports(ctx context.Context, args *arguments.LiveImport) (*views.LiveImportIDsDocument, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	var err error
	if c.pluginPath, err = c.loadPluginPath(); err != nil {
		return nil, diags.Append(err)
	}
	diags = diags.Append(c.providerDevOverrideRuntimeWarnings())
	doc, more := c.idsImportsOut(ctx, args)
	return doc, diags.Append(more)
}

// pairsResolutionInputs is what -ids resolves identity with beyond
// configuration, read as pairing reads it (GitHub issue #2445): the
// identity data reads, and the account and region of the root's default
// aws provider configuration. Every read is read-only, and a read that
// fails leaves the check with less to go on, never with a refusal: what
// depends on it does not render, and the check says so per pair.
func pairsResolutionInputs(ctx context.Context, cfg *configs.Config, provs *projectionProviders) (map[string]cty.Value, string, string, map[string]providers.Schema) {
	schemas := provs.resourceSchemas(ctx)
	dataResults, unread, drDiags := liveDataReadsEach(ctx, cfg, provs, schemas)
	for _, d := range drDiags {
		log.Printf("[TRACE] live-import: -ids identity data reads: %s", d.Description().Summary)
	}
	for _, u := range unread {
		log.Printf("[TRACE] live-import: -ids identity data reads: %s was left unread: %s", u.Address, u.Detail)
	}
	rootAWS := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	usesAWS := false
	for _, p := range cfg.ProviderTypes() {
		if p == rootAWS.Provider {
			usesAWS = true
			break
		}
	}
	if !usesAWS {
		return dataResults, "", "", schemas
	}
	root := newPairingProviders(cfg).get(ctx, rootAWS)
	if root.Why != "" {
		log.Printf("[TRACE] live-import: -ids: the root's aws provider configuration: %s", root.Why)
	}
	return dataResults, root.Account, root.Region, schemas
}

// writeFileReplacing writes data to path through a file beside it and a
// rename, so a reader never sees half a file.
func writeFileReplacing(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// pairingProviders answers, for each aws provider configuration the root's
// instances use, where its block is and which region and account it runs
// in. Region and credentials are read from the block without starting the
// provider plugin: a literal (or statically known) value, else the
// environment, the way the provider reads them. The account is the
// assume_role role's account when the block names a role, else the
// caller-identity read under the block's credentials.
type pairingProviders struct {
	cfg *configs.Config
	// family is the listing's family: only its own providers' blocks are
	// read ([liveimport.ListedProvider]). AWS unless pairListing names
	// another.
	family substrate.Substrate

	mu    sync.Mutex
	cache map[string]liveimport.PairingProvider
	creds map[string]providerCredentials
	accts map[string][2]string
}

// providerCredentials is what a block's credentials resolved to, for the
// model reads.
type providerCredentials struct {
	provider aws.CredentialsProvider
	explicit bool
	roleARN  string
	region   string
}

func newPairingProviders(cfg *configs.Config) *pairingProviders {
	return &pairingProviders{
		cfg:    cfg,
		family: substrate.AWS,
		cache:  map[string]liveimport.PairingProvider{},
		creds:  map[string]providerCredentials{},
		accts:  map[string][2]string{},
	}
}

var pairingProviderSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{
		{Name: "region"}, {Name: "profile"}, {Name: "access_key"}, {Name: "secret_key"}, {Name: "token"},
	},
	Blocks: []hcl.BlockHeaderSchema{{Type: "assume_role"}},
}

var pairingAssumeRoleSchema = &hcl.BodySchema{
	Attributes: []hcl.AttributeSchema{{Name: "role_arn"}},
}

func (p *pairingProviders) get(ctx context.Context, addr addrs.AbsProviderConfig) liveimport.PairingProvider {
	key := providerCacheKey(addr)
	p.mu.Lock()
	if got, ok := p.cache[key]; ok {
		p.mu.Unlock()
		return got
	}
	p.mu.Unlock()

	out := liveimport.PairingProvider{Addr: addr, Name: pairingProviderName(addr)}
	// Region, profile and credentials are the listed provider's arguments.
	// Another provider's block is not read for them, nor the environment's
	// region given to it: its objects are outside the listing.
	if !liveimport.ListedProvider(p.family, addr.Provider) {
		out.Why = "its provider is outside this listing."
		p.mu.Lock()
		p.cache[key] = out
		p.mu.Unlock()
		return out
	}
	var mod *configs.Module
	if c := p.cfg.Descendent(addr.Module); c != nil {
		mod = c.Module
	}
	attrs := map[string]string{}
	roleARN, roleKnown := "", true
	if mod != nil {
		if pc := providerBlockFor(mod, addr); pc != nil {
			out.File = pc.DeclRange.Filename
			out.Line = pc.DeclRange.Start.Line
			content, _, _ := pc.Config.PartialContent(pairingProviderSchema)
			if content != nil {
				for name, attr := range content.Attributes {
					v, ok := staticString(ctx, mod, attr.Expr, name)
					if ok {
						attrs[name] = v
					} else if name == "region" {
						out.Why = "its region is not known from configuration."
					}
				}
				for _, blk := range content.Blocks {
					rc, _, _ := blk.Body.PartialContent(pairingAssumeRoleSchema)
					if rc == nil {
						continue
					}
					if a, ok := rc.Attributes["role_arn"]; ok {
						if v, ok := staticString(ctx, mod, a.Expr, "role_arn"); ok {
							roleARN = v
						} else {
							roleKnown = false
						}
					}
				}
			}
		}
	}

	out.Region = attrs["region"]
	if out.Region == "" && out.Why == "" {
		for _, name := range []string{"AWS_REGION", "AWS_DEFAULT_REGION"} {
			if v := os.Getenv(name); v != "" {
				out.Region = v
				break
			}
		}
	}

	var base aws.CredentialsProvider
	explicit := false
	credKey := "default"
	switch {
	case attrs["access_key"] != "" && attrs["secret_key"] != "":
		base = credentials.NewStaticCredentialsProvider(attrs["access_key"], attrs["secret_key"], attrs["token"])
		explicit = true
		credKey = "keys:" + attrs["access_key"]
	case attrs["profile"] != "":
		profile := attrs["profile"]
		region := out.Region
		base = &lazyCredentials{load: func(ctx context.Context) (aws.CredentialsProvider, error) {
			c, err := config.LoadDefaultConfig(ctx, config.WithSharedConfigProfile(profile), config.WithRegion(region))
			if err != nil {
				return nil, err
			}
			return c.Credentials, nil
		}}
		explicit = true
		credKey = "profile:" + profile
	}

	switch {
	case !roleKnown:
		out.Why = "its assume_role role_arn is not known from configuration."
	case roleARN != "":
		arn, ok := cloudcontrol.ParseARN(roleARN)
		if !ok || arn.Account == "" {
			out.Why = fmt.Sprintf("its assume_role role_arn %q names no account.", roleARN)
		} else {
			out.Account = arn.Account
		}
	default:
		account, why := p.callerAccount(ctx, credKey, base, out.Region)
		out.Account = account
		if why != "" && out.Why == "" {
			out.Why = why
		}
	}

	p.mu.Lock()
	p.cache[key] = out
	p.creds[key] = providerCredentials{provider: base, explicit: explicit, roleARN: roleARN, region: out.Region}
	p.mu.Unlock()
	return out
}

// callerAccount is the caller-identity read under creds (nil: the default
// chain), once per credential source.
func (p *pairingProviders) callerAccount(ctx context.Context, credKey string, creds aws.CredentialsProvider, region string) (string, string) {
	p.mu.Lock()
	if got, ok := p.accts[credKey]; ok {
		p.mu.Unlock()
		return got[0], got[1]
	}
	p.mu.Unlock()

	if region == "" {
		region = "us-east-1"
	}
	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	opts := []func(*config.LoadOptions) error{config.WithRegion(region)}
	if creds != nil {
		opts = append(opts, config.WithCredentialsProvider(creds))
	}
	account, why := "", ""
	awsCfg, err := config.LoadDefaultConfig(readCtx, opts...)
	if err == nil {
		var out *sts.GetCallerIdentityOutput
		out, err = sts.NewFromConfig(awsCfg).GetCallerIdentity(readCtx, &sts.GetCallerIdentityInput{})
		if err == nil && out.Account != nil {
			account = *out.Account
		}
	}
	if err != nil {
		why = fmt.Sprintf("the caller-identity read under its credentials failed: %s.", err)
	}
	p.mu.Lock()
	p.accts[credKey] = [2]string{account, why}
	p.mu.Unlock()
	return account, why
}

// models is the Cloud Control model read for listed objects, under the
// credentials of the provider configuration at addr (the root's default).
// A configuration that assumes a role gets none: pairing does not assume a
// role, and such an object's id is left for a hand pair with its reason.
func (p *pairingProviders) models(addr addrs.AbsProviderConfig) liveimport.ModelSource {
	p.mu.Lock()
	creds := p.creds[providerCacheKey(addr)]
	p.mu.Unlock()
	if creds.roleARN != "" {
		return func(context.Context, string, string, string) (map[string]any, error) {
			return nil, fmt.Errorf("the root's provider configuration assumes role %s, and pairing does not assume it to read a model", creds.roleARN)
		}
	}
	endpoint := os.Getenv("AWS_ENDPOINT_URL_CLOUDCONTROL")
	if endpoint == "" {
		endpoint = os.Getenv("AWS_ENDPOINT_URL")
	}
	var mu sync.Mutex
	clients := map[string]*cloudcontrol.Client{}
	return func(ctx context.Context, region, cfnType, identifier string) (map[string]any, error) {
		if region == "" {
			region = creds.region
		}
		mu.Lock()
		client, ok := clients[region]
		if !ok {
			client = cloudcontrol.New(cloudcontrol.Config{
				Endpoint:             endpoint,
				Region:               region,
				Credentials:          creds.provider,
				SignEndpointOverride: creds.explicit,
			})
			clients[region] = client
		}
		mu.Unlock()
		desc, err := client.GetResource(ctx, cfnType, identifier)
		if err != nil {
			return nil, err
		}
		return desc.Properties, nil
	}
}

// pairingProviderName is how the report names a provider configuration:
// "aws", "aws.replica", "module.net.aws".
func pairingProviderName(addr addrs.AbsProviderConfig) string {
	name := addr.Provider.Type
	if addr.Alias != "" {
		name += "." + addr.Alias
	}
	if !addr.Module.IsRoot() {
		name = addr.Module.String() + "." + name
	}
	return name
}

// staticString evaluates expr in mod's static scope to a known string.
func staticString(ctx context.Context, mod *configs.Module, expr hcl.Expression, subject string) (string, bool) {
	if mod == nil || mod.StaticEvaluator == nil || !staticeval.AllowedExpr(expr) {
		return "", false
	}
	val, ok := staticeval.EvaluateOK(ctx, mod.StaticEvaluator, expr, subject)
	if !ok || val == cty.NilVal || val.IsNull() || !val.IsKnown() || val.IsMarked() || val.Type() != cty.String {
		return "", false
	}
	return val.AsString(), true
}

// pairListing chooses the listing -pair-out reads and the scope the root's
// provider configurations reach. Without -index-scope that is the AWS account
// the root's default aws provider configuration's credentials resolve to,
// and the newest listing of it. With -index-scope naming another family's
// listing, the scope is the one it names: a cluster or a subscription has no
// call that answers "which one do these credentials reach", so every
// provider configuration of the family is taken to reach the scope the
// flag names, and the listing is that scope's, or that one scope digest's.
func (c *LiveImportCommand) pairListing(ctx context.Context, args *arguments.LiveImport, scopes *pairingProviders) (*liveimport.IndexChoice, liveimport.PairingProvider, func(addrs.AbsProviderConfig) liveimport.PairingProvider, liveimport.ModelSource, tfdiags.Diagnostics) {
	var diags tfdiags.Diagnostics
	noListing := func(err error) tfdiags.Diagnostics {
		return diags.Append(tfdiags.Sourceless(tfdiags.Error, "No listing to pair with", fmt.Sprintf("%s. Nothing was written.", err)))
	}
	var scope *liveimport.IndexScope
	if args.IndexScope != "" {
		s, err := liveimport.ParseIndexScope(args.IndexScope)
		if err != nil {
			return nil, liveimport.PairingProvider{}, nil, nil, noListing(err)
		}
		scope = &s
	}

	if scope == nil || scope.Family() == substrate.AWS {
		root := scopes.get(ctx, addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")})
		if root.Account == "" {
			why := root.Why
			if why == "" {
				why = "its credentials did not resolve."
			}
			return nil, root, nil, nil, diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Account not known",
				fmt.Sprintf("Pairing checks the listing's account against the account this root's credentials resolve to, and the root's default aws provider configuration gave none: %s Nothing was written.", why),
			))
		}
		var choice *liveimport.IndexChoice
		var err error
		if scope == nil {
			choice, err = liveimport.ChooseIndexVersion(args.IndexStore, root.Account)
		} else {
			// The account still comes from the credentials; the flag can
			// only pin one of its scopes, and a listing of another account
			// is refused as it always is.
			pinned := *scope
			pinned.ScopeID = root.Account
			if scope.ScopeID != root.Account {
				return nil, root, nil, nil, noListing(fmt.Errorf("-index-scope names account %s, and this root's credentials resolve to account %s", scope.ScopeID, root.Account))
			}
			choice, err = liveimport.ChooseScopedListing(args.IndexStore, pinned)
		}
		if err != nil {
			return nil, root, nil, nil, noListing(err)
		}
		return choice, root, func(addr addrs.AbsProviderConfig) liveimport.PairingProvider { return scopes.get(ctx, addr) }, scopes.models(root.Addr), diags
	}

	choice, err := liveimport.ChooseScopedListing(args.IndexStore, *scope)
	if err != nil {
		return nil, liveimport.PairingProvider{}, nil, nil, noListing(err)
	}
	scopes.family = scope.Family()
	providersFor := func(addr addrs.AbsProviderConfig) liveimport.PairingProvider {
		if !scope.Holds(addr.Provider) {
			return scopes.get(ctx, addr)
		}
		out := liveimport.PairingProvider{Addr: addr, Name: pairingProviderName(addr), Account: scope.ScopeID}
		if c := scopes.cfg.Descendent(addr.Module); c != nil && c.Module != nil {
			if pc := providerBlockFor(c.Module, addr); pc != nil {
				out.File = pc.DeclRange.Filename
				out.Line = pc.DeclRange.Start.Line
			}
		}
		return out
	}
	root := providersFor(addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider(scope.Family().ProviderTypes()[0])})
	return choice, root, providersFor, nil, diags
}

// pairingDemands is [liveimport.PairingDataDemands] as the demands dataread
// analyses; the two packages share the field layout and not an import.
func pairingDemands(cfg *configs.Config, inventory string) []dataread.Demand {
	sources := liveimport.PairingDataDemands(cfg, inventory)
	out := make([]dataread.Demand, len(sources))
	for i, s := range sources {
		out[i] = dataread.Demand(s)
	}
	return out
}

// pairingDataReads is [liveDataReadsEach] with pairing's own demands added
// ([liveimport.PairingDataDemands]): the listing family's data sources,
// read before ids render whether or not identity's probe asks for them.
// Those extra demands are best effort. One that cannot be read before the
// plan (a policy document built from a managed resource's arn) is dropped
// from the demand, so the report names only reads that identity asked for
// or that failed.
func pairingDataReads(ctx context.Context, cfg *configs.Config, provs livePlanProviders, resourceSchemas map[string]providers.Schema, demand []dataread.Demand) (map[string]cty.Value, []dataread.Unread, tfdiags.Diagnostics) {
	managedTypes := provs.managedTypesByProvider(ctx)
	analyze := func(demand []dataread.Demand) *dataread.Analysis {
		return dataread.Analyze(ctx, cfg, dataread.Options{
			Schemas:              resourceSchemas,
			ProviderManagedTypes: managedTypes,
			Demand:               demand,
		})
	}
	analysis := analyze(demand)
	if kept := readableDemands(analysis, demand); len(kept) < len(demand) {
		analysis = analyze(kept)
	}
	return readEachDemanded(ctx, cfg, provs, analysis, managedTypes)
}

// liveDataReadsEach is [liveDataReads] under [dataread.ReadEach]'s
// contract, for live-import's checks that gather what they can before the
// plan: a read that fails, or that cannot be read before the plan, leaves
// its own values unknown and comes back in unread, and every other read is
// returned.
func liveDataReadsEach(ctx context.Context, cfg *configs.Config, provs livePlanProviders, resourceSchemas map[string]providers.Schema) (map[string]cty.Value, []dataread.Unread, tfdiags.Diagnostics) {
	managedTypes := provs.managedTypesByProvider(ctx)
	analysis := dataread.Analyze(ctx, cfg, dataread.Options{
		Schemas:              resourceSchemas,
		ProviderManagedTypes: managedTypes,
	})
	return readEachDemanded(ctx, cfg, provs, analysis, managedTypes)
}

func readEachDemanded(ctx context.Context, cfg *configs.Config, provs livePlanProviders, analysis *dataread.Analysis, managedTypes map[addrs.Provider]map[string]bool) (map[string]cty.Value, []dataread.Unread, tfdiags.Diagnostics) {
	if analysis.Empty() {
		return nil, nil, nil
	}
	return dataread.ReadEach(ctx, cfg, analysis, liveProviderReads{
		inner: provs,
		live:  dataread.ReadableProviders(cfg, analysis, managedTypes),
	})
}

// pairingUnreadReasons is unread as [liveimport.PairingRequest.DataUnread]
// takes it: each block's address and its reason.
func pairingUnreadReasons(unread []dataread.Unread) map[string]string {
	if len(unread) == 0 {
		return nil
	}
	out := make(map[string]string, len(unread))
	for _, u := range unread {
		out[u.Address] = u.Detail
	}
	return out
}

// pairingUnreadAfter is, for each unread read that waited on another,
// that read's address ([liveimport.PairingRequest.DataUnreadAfter]).
func pairingUnreadAfter(unread []dataread.Unread) map[string]string {
	out := map[string]string{}
	for _, u := range unread {
		if u.After != "" {
			out[u.Address] = u.After
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// readableDemands is demand without the sources analysis refused.
func readableDemands(analysis *dataread.Analysis, demand []dataread.Demand) []dataread.Demand {
	refused := map[string]bool{}
	for _, src := range analysis.Demanded() {
		if !src.Eligible && !src.OutOfScope {
			refused[src.Module.String()+"\x00"+src.Resource.String()] = true
		}
	}
	var kept []dataread.Demand
	for _, d := range demand {
		if !refused[d.Module.String()+"\x00"+d.Resource.String()] {
			kept = append(kept, d)
		}
	}
	return kept
}
