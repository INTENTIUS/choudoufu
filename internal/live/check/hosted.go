// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package check

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/providers"
)

// This file is GitHub issue #2448. A configuration written for a hosted
// Terraform service usually depends on it beyond the cloud block: modules
// from its registry, remote-state reads, its own provider, variable values
// it held, credentials it supplied. Each of those is visible to live-check
// somewhere else, none of them as a dependency on the service. This section
// gathers them under one heading, with file and line, and says what to do
// instead.
//
// Everything here is a warning. Nothing in it makes [Report.Blocked] true
// and no exit code reads it.

// hostedPlatform is the one place the hosted service is named in code: the
// host its cloud block and remote backend default to, the provider source
// its own resources come from, and the data source that reads another
// workspace's outputs. Public text says "the hosted platform".
type hostedPlatform struct {
	// DefaultHost is the host a cloud block or remote backend names when it
	// sets no hostname.
	DefaultHost string

	// ProviderNamespace and ProviderType identify the service's own
	// provider. The registry host is ignored, so a source spelled with
	// either registry matches.
	ProviderNamespace string
	ProviderType      string

	// OutputsDataSource is the provider data source that reads another
	// workspace's outputs, and the arguments naming the workspace and its
	// organization.
	OutputsDataSource    string
	OutputsWorkspaceArg  string
	OutputsOrganizationA string
}

var hostedPlatforms = []hostedPlatform{
	{
		DefaultHost:          "app.terraform.io",
		ProviderNamespace:    "hashicorp",
		ProviderType:         "tfe",
		OutputsDataSource:    "tfe_outputs",
		OutputsWorkspaceArg:  "workspace",
		OutputsOrganizationA: "organization",
	},
}

// credentialless are provider types that need no credentials of their own,
// so a provider block for one of them is not a dependency on the service. A
// substrate family's provider whose credentials come from sources neither
// its block nor the environment shows answers
// [substrate.CredentialsOutsideConfig] instead.
var hostedCredentialless = map[string]bool{
	"random": true, "null": true, "local": true, "time": true, "archive": true,
	"external": true, "http": true, "tls": true, "template": true,
	"cloudinit": true, "dns": true, "terraform": true, "tfe": true,
}

// hostedCredentialSource is where a provider type that no substrate family
// claims reads its credentials from, beyond its own upper-cased type name in
// the environment and the arguments [hostedCredentialAttrs] matches. A
// family's providers answer [substrate.CredentialEnvPrefixes] and
// [substrate.CredentialBlocks].
type hostedCredentialSource struct {
	// envPrefixes are environment variable prefixes it reads.
	envPrefixes []string

	// blocks are nested blocks that supply a credential by themselves.
	blocks []substrate.CredentialBlock

	// connections maps a nested block (or object argument) that holds
	// another provider's connection arguments to that provider's type,
	// whose own credential arguments and blocks count inside it.
	connections map[string]string
}

// hostedCredentialSources: helm's kubernetes block (an object argument from
// helm 3) takes the kubernetes provider's connection arguments, exec block
// included. github's app_auth block signs in as a GitHub App with its key
// file.
var hostedCredentialSources = map[string]hostedCredentialSource{
	"azuread": {envPrefixes: []string{"ARM_"}},
	"helm":    {envPrefixes: []string{"KUBE"}, connections: map[string]string{"kubernetes": "kubernetes"}},
	"github": {
		envPrefixes: []string{"GITHUB_"},
		blocks:      []substrate.CredentialBlock{{Name: "app_auth", Required: "pem_file"}},
	},
}

// hostedCredentialAttrs are fragments of an argument name that carry or
// locate a credential.
var hostedCredentialAttrs = []string{
	"token", "password", "secret", "key", "credential", "config_path",
	"kubeconfig", "profile", "client_id", "username",
}

// The kinds of finding. They are the contract of the "hosted_service" key of
// live-check -json: add one, never rename one.
const (
	HostedModuleSource       = "module_source"
	HostedNestedModuleSource = "nested_module_source"
	HostedRemoteState        = "remote_state"
	HostedOutputsRead        = "outputs_read"
	HostedProviderResource   = "provider_resource"
	HostedUnsetVariable      = "unset_variable"
	HostedSensitiveVariable  = "sensitive_variable"
	HostedProviderCredential = "provider_credentials"
)

// HostedFinding is one thing a configuration still asks of the hosted
// platform.
type HostedFinding struct {
	// Kind is one of the Hosted* constants.
	Kind string

	// File is the path of the declaration relative to the checked directory,
	// slash-separated, and Line its first line. A file outside the checked
	// directory keeps the path it was read from.
	File string
	Line int

	// Address names the declaration where it has one: a module call, a
	// resource, a variable or a provider block.
	Address string

	// Message says what the configuration asks of the platform, and
	// Replacement what to do about it.
	Message     string
	Replacement string
}

// HostedReport is the hosted-service section. A nil *HostedReport means the
// configuration names no cloud block and no remote backend, and has no
// section.
type HostedReport struct {
	// Host is the host the cloud block or remote backend names, or the
	// platform's default host when it names none.
	Host string

	Findings []HostedFinding
}

// HostedOptions carries what the analysis needs beyond the loaded tree.
type HostedOptions struct {
	// Env is the process environment as "KEY=value" entries, for the
	// provider credential check. Nil means [os.Environ].
	Env []string

	// Schemas are the managed resource schemas, when available. They let the
	// variable check see which arguments are sensitive.
	Schemas map[string]providers.Schema
}

// HostedService builds the hosted-service section for a loaded directory, or
// nil when the root module has neither a cloud block nor a remote backend.
//
// It reads the configuration tree and the module manifest result only; it
// contacts nothing. Call it after Analyze, like AttributeUnsetVariables, so
// the unset variable set is complete.
func HostedService(dir string, load LoadResult, opts HostedOptions) *HostedReport {
	cfg := load.Config
	if cfg == nil || cfg.Module == nil {
		return nil
	}
	plat := hostedPlatforms[0]
	host, found := hostedHost(cfg.Module, plat)
	if !found {
		return nil
	}
	rep := &HostedReport{Host: host}
	h := &hostedRun{dir: dir, load: load, opts: opts, plat: plat, host: host, rep: rep}
	h.modules()
	h.tree()
	h.variables()
	h.providerCredentials()

	sort.SliceStable(rep.Findings, func(i, j int) bool {
		a, b := rep.Findings[i], rep.Findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Kind < b.Kind
	})
	return rep
}

// hostedHost reads the host the root module's cloud block or remote backend
// names. found is false when it has neither.
func hostedHost(mod *configs.Module, plat hostedPlatform) (string, bool) {
	var body hcl.Body
	switch {
	case mod.CloudConfig != nil:
		body = mod.CloudConfig.Config
	case mod.IgnoredCloud != nil:
		body = mod.IgnoredCloud.Config
	case mod.Backend != nil && mod.Backend.Type == "remote":
		body = mod.Backend.Config
	case mod.IgnoredBackend != nil && mod.IgnoredBackend.Type == "remote":
		body = mod.IgnoredBackend.Config
	default:
		return "", false
	}
	if v := hostedBodyAttrs(body)["hostname"]; v != "" {
		return v, true
	}
	return plat.DefaultHost, true
}

// hostedBodyAttrs reads the literal string arguments of a cloud block or
// remote backend body: hostname, organization, and the name of its
// workspaces block as "workspaces.name". Arguments that do not evaluate
// without variables are left out.
func hostedBodyAttrs(body hcl.Body) map[string]string {
	out := map[string]string{}
	if body == nil {
		return out
	}
	syn, ok := body.(*hclsyntax.Body)
	if !ok {
		return out
	}
	for name, attr := range syn.Attributes {
		if s, ok := literalString(attr.Expr); ok {
			out[name] = s
		}
	}
	for _, blk := range syn.Blocks {
		if blk.Type != "workspaces" {
			continue
		}
		for name, attr := range blk.Body.Attributes {
			if s, ok := literalString(attr.Expr); ok {
				out["workspaces."+name] = s
			}
		}
	}
	return out
}

func literalString(expr hcl.Expression) (string, bool) {
	if expr == nil {
		return "", false
	}
	v, diags := expr.Value(nil)
	if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
		return "", false
	}
	return v.AsString(), true
}

// literalObject evaluates an object expression item by item, keeping the
// items that evaluate without variables.
func literalObject(expr hcl.Expression) map[string]cty.Value {
	out := map[string]cty.Value{}
	if v, diags := expr.Value(nil); !diags.HasErrors() && v.IsKnown() && !v.IsNull() && v.Type().IsObjectType() {
		for k, e := range v.AsValueMap() {
			out[k] = e
		}
		return out
	}
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return out
	}
	for _, item := range obj.Items {
		k, diags := item.KeyExpr.Value(nil)
		if diags.HasErrors() || !k.IsKnown() || k.IsNull() || k.Type() != cty.String {
			continue
		}
		v, diags := item.ValueExpr.Value(nil)
		if diags.HasErrors() {
			continue
		}
		out[k.AsString()] = v
	}
	return out
}

func stringIn(m map[string]cty.Value, key string) string {
	v, ok := m[key]
	if !ok || !v.IsKnown() || v.IsNull() || v.IsMarked() || v.Type() != cty.String {
		return ""
	}
	return v.AsString()
}

type hostedRun struct {
	dir  string
	load LoadResult
	opts HostedOptions
	plat hostedPlatform
	host string
	rep  *HostedReport
}

func (h *hostedRun) add(f HostedFinding) { h.rep.Findings = append(h.rep.Findings, f) }

// pos renders a range as the report's relative file and its line.
func (h *hostedRun) pos(r hcl.Range) (string, int) {
	file := r.Filename
	if file == "" {
		return "", 0
	}
	if abs, err := filepath.Abs(h.dir); err == nil {
		if rel, err := filepath.Rel(abs, file); err == nil && !strings.HasPrefix(rel, "..") {
			file = rel
		}
	}
	return filepath.ToSlash(file), r.Start.Line
}

// modules reports the unreadable modules whose registry host is the
// platform's. A module that was installed or vendored is read and is not in
// the unresolved list, so it does not appear here.
func (h *hostedRun) modules() {
	for _, um := range h.load.UnresolvedModules {
		src, err := addrs.ParseModuleSource(um.Source)
		if err != nil {
			continue
		}
		reg, ok := src.(addrs.ModuleSourceRegistry)
		if !ok || !strings.EqualFold(reg.Package.Host.String(), h.host) {
			continue
		}
		path := strings.Split(um.Path, ".")
		call := h.callAt(path)
		f := HostedFinding{Address: "module." + strings.Join(path, ".module.")}
		if call != nil {
			f.File, f.Line = h.pos(call.DeclRange)
		}
		if len(path) == 1 {
			f.Kind = HostedModuleSource
			f.Message = "Module \"" + um.Path + "\" is sourced from " + um.Source + ", the hosted platform's registry, and is not installed. It cannot be fetched without the platform."
			f.Replacement = "Vendor the module under a local path and set source to that path, or set source to the repository the module is built from."
		} else {
			f.Kind = HostedNestedModuleSource
			f.Message = "Module call \"" + path[len(path)-1] + "\" inside \"" + strings.Join(path[:len(path)-1], ".") + "\" is sourced from " + um.Source + ", the hosted platform's registry. Vendoring the outer module does not fetch it."
			f.Replacement = "Vendor this module too and edit the call's source to the vendored path, or point it at the repository the module is built from."
		}
		h.add(f)
	}
}

// callAt finds the module call at a dotted path in the loaded tree. The
// unresolved child is not in the tree, so the call is read from its parent.
func (h *hostedRun) callAt(path []string) *configs.ModuleCall {
	cfg := h.load.Config
	for _, name := range path[:len(path)-1] {
		cfg = cfg.Children[name]
		if cfg == nil {
			return nil
		}
	}
	return cfg.Module.ModuleCalls[path[len(path)-1]]
}

// tree walks every module for remote-state reads and for resources and data
// sources of the platform's provider.
func (h *hostedRun) tree() {
	h.load.Config.DeepEach(func(c *configs.Config) {
		if c.Module == nil {
			return
		}
		for _, key := range sortedResourceKeys(c.Module.DataResources) {
			r := c.Module.DataResources[key]
			switch {
			case r.Type == "terraform_remote_state":
				h.remoteState(c, r)
			case h.isPlatformProvider(r.Provider) && r.Type == h.plat.OutputsDataSource:
				h.outputsRead(c, r)
			case h.isPlatformProvider(r.Provider):
				h.providerResource(c, r, "data source")
			}
		}
		for _, key := range sortedResourceKeys(c.Module.ManagedResources) {
			r := c.Module.ManagedResources[key]
			if h.isPlatformProvider(r.Provider) {
				h.providerResource(c, r, "resource")
			}
		}
	})
}

func sortedResourceKeys(m map[string]*configs.Resource) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (h *hostedRun) isPlatformProvider(p addrs.Provider) bool {
	return p.Namespace == h.plat.ProviderNamespace && p.Type == h.plat.ProviderType
}

func (h *hostedRun) address(c *configs.Config, r *configs.Resource) string {
	addr := r.Addr().String()
	if len(c.Path) > 0 {
		addr = "module." + strings.Join(c.Path, ".module.") + "." + addr
	}
	return addr
}

func (h *hostedRun) remoteState(c *configs.Config, r *configs.Resource) {
	syn, ok := r.Config.(*hclsyntax.Body)
	if !ok {
		return
	}
	be, ok := syn.Attributes["backend"]
	if !ok {
		return
	}
	if kind, _ := literalString(be.Expr); kind != "remote" {
		return
	}
	var cfg map[string]cty.Value
	if attr, ok := syn.Attributes["config"]; ok {
		cfg = literalObject(attr.Expr)
	}
	workspace := ""
	if w, ok := cfg["workspaces"]; ok && w.IsKnown() && !w.IsNull() && w.Type().IsObjectType() && w.Type().HasAttribute("name") {
		if n := w.GetAttr("name"); n.IsKnown() && !n.IsNull() && !n.IsMarked() && n.Type() == cty.String {
			workspace = n.AsString()
		}
	}
	file, line := h.pos(r.DeclRange)
	h.add(HostedFinding{
		Kind:        HostedRemoteState,
		File:        file,
		Line:        line,
		Address:     h.address(c, r),
		Message:     "Reads another workspace's outputs through the hosted platform's remote backend" + workspaceNote(workspace) + ". The read needs the platform at plan time.",
		Replacement: h.outputsReplacement(workspace),
	})
}

func (h *hostedRun) outputsRead(c *configs.Config, r *configs.Resource) {
	workspace := ""
	if syn, ok := r.Config.(*hclsyntax.Body); ok {
		if attr, ok := syn.Attributes[h.plat.OutputsWorkspaceArg]; ok {
			workspace, _ = literalString(attr.Expr)
		}
	}
	file, line := h.pos(r.DeclRange)
	h.add(HostedFinding{
		Kind:        HostedOutputsRead,
		File:        file,
		Line:        line,
		Address:     h.address(c, r),
		Message:     "Reads another workspace's outputs through the hosted platform's provider" + workspaceNote(workspace) + ". The read needs the platform at plan time.",
		Replacement: h.outputsReplacement(workspace),
	})
}

func (h *hostedRun) providerResource(c *configs.Config, r *configs.Resource, what string) {
	file, line := h.pos(r.DeclRange)
	h.add(HostedFinding{
		Kind:        HostedProviderResource,
		File:        file,
		Line:        line,
		Address:     h.address(c, r),
		Message:     "The " + what + " " + r.Type + " belongs to the hosted platform's own provider and talks to the platform's API.",
		Replacement: "Keep it in a configuration that still runs on the platform, or remove it from this one.",
	})
}

func workspaceNote(workspace string) string {
	if workspace == "" {
		return ""
	}
	return " (workspace \"" + workspace + "\")"
}

// outputsReplacement says what to read instead. When the producing root is
// another root of the same repository its estate is named; otherwise the
// sentence says what the estate argument takes.
func (h *hostedRun) outputsReplacement(workspace string) string {
	if estate := h.producerEstate(workspace); estate != "" {
		return "If the root that produces these outputs runs with choudoufu, read them with data \"terraform_estate_outputs\" and estate = \"" + estate + "\" (they are recorded under tofu-outputs/" + estate + "/ in its record store). Otherwise pass the values as variables for the run."
	}
	return "If the root that produces these outputs runs with choudoufu, read them with data \"terraform_estate_outputs\" and its estate name (they are recorded under tofu-outputs/<estate>/ in its record store). Otherwise pass the values as variables for the run."
}

// producerEstate looks for a sibling root in the same repository whose cloud
// block or remote backend names the workspace, and returns the estate that
// root takes. It returns "" when none is found.
func (h *hostedRun) producerEstate(workspace string) string {
	if workspace == "" {
		return ""
	}
	abs, err := filepath.Abs(h.dir)
	if err != nil {
		return ""
	}
	top := filepath.Dir(abs)
	for d := abs; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			top = d
			break
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}

	estate := ""
	visited := 0
	_ = filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
		if err != nil || estate != "" {
			return fs.SkipAll
		}
		if !d.IsDir() {
			return nil
		}
		switch d.Name() {
		case ".git", ".terraform", ".terragrunt-cache", "node_modules":
			return fs.SkipDir
		}
		visited++
		if visited > 3000 {
			return fs.SkipAll
		}
		if path == abs {
			return nil
		}
		mod, diags := configs.NewParser(nil).LoadConfigDir(path)
		if mod == nil || diags.HasErrors() {
			return nil
		}
		var body hcl.Body
		switch {
		case mod.CloudConfig != nil:
			body = mod.CloudConfig.Config
		case mod.IgnoredCloud != nil:
			body = mod.IgnoredCloud.Config
		case mod.Backend != nil && mod.Backend.Type == "remote":
			body = mod.Backend.Config
		case mod.IgnoredBackend != nil && mod.IgnoredBackend.Type == "remote":
			body = mod.IgnoredBackend.Config
		}
		if body == nil || hostedBodyAttrs(body)["workspaces.name"] != workspace {
			return nil
		}
		if mod.Live != nil && mod.Live.EstateSet && mod.Live.Estate != "" {
			estate = mod.Live.Estate
		} else {
			estate = configs.EstateFromRootPath(path)
		}
		return nil
	})
	return estate
}

// variables reports the required root variables that have no value, apart
// when the value cannot be rebuilt.
func (h *hostedRun) variables() {
	mod := h.load.Config.Module
	unset := map[string]bool{}
	for _, name := range h.load.UnsetVariables() {
		unset[name] = true
	}
	// The static evaluator reads variables lazily, so a variable nothing
	// evaluated is absent from the set above. A required variable with no
	// default and no value in the directory's tfvars files is unset either way.
	if h.load.vars != nil {
		h.load.vars.mu.Lock()
		for name, v := range mod.Variables {
			if v.Default != cty.NilVal {
				continue
			}
			if _, ok := h.load.vars.fromFiles[name]; !ok {
				unset[name] = true
			}
		}
		h.load.vars.mu.Unlock()
	}
	// TF_VAR_<name> in the environment is a value the run has: the remedy
	// below names it, so following the remedy must clear the finding.
	env := h.opts.Env
	if env == nil {
		env = os.Environ()
	}
	for _, kv := range env {
		if name, ok := strings.CutPrefix(kv, "TF_VAR_"); ok {
			if i := strings.IndexByte(name, '='); i > 0 {
				delete(unset, name[:i])
			}
		}
	}
	fed := h.sensitiveFed(unset)
	users := h.variableUsers(unset)

	names := make([]string, 0, len(unset))
	for name := range unset {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		v, ok := mod.Variables[name]
		if !ok {
			continue
		}
		file, line := h.pos(v.DeclRange)
		f := HostedFinding{File: file, Line: line, Address: "var." + name}
		if v.Sensitive || fed[name] != "" {
			f.Kind = HostedSensitiveVariable
			why := "is declared sensitive"
			if !v.Sensitive {
				why = "feeds the sensitive argument " + fed[name]
			}
			f.Message = "Variable \"" + name + "\" has no value and " + why + ". The hosted platform held its value, and it cannot be rebuilt from the live system or from a log."
			f.Replacement = "Supply it from your own secret store, for example with TF_VAR_" + name + " in the environment."
			if u := users[name]; len(u) > 0 {
				// The value went into a resource argument, so the live
				// resource may still hold it. A different value would make
				// the first plan change the live one.
				f.Message = "Variable \"" + name + "\" has no value and " + why + ". The hosted platform held its value. It is used by " + strings.Join(u, " and ") + ", so the live resource may still hold it. A different value makes the plan change the live one."
				f.Replacement = "Read the value from the live resource or your own secret store. Supply it with TF_VAR_" + name + " in the environment."
			}
		} else {
			f.Kind = HostedUnsetVariable
			f.Message = "Variable \"" + name + "\" has no value. The hosted platform held the values of this configuration's variables."
			f.Replacement = "Give it a default, put it in a tfvars file, or set TF_VAR_" + name + " for the run."
		}
		h.add(f)
	}
}

// variableUsers maps an unset variable to the root module's resource
// arguments that read it directly, as "type.name (argument)", in a stable
// order. It reads the configuration only, so it answers without provider
// schemas: a directory that was never initialized still gets the answer.
func (h *hostedRun) variableUsers(unset map[string]bool) map[string][]string {
	out := map[string][]string{}
	for _, key := range sortedResourceKeys(h.load.Config.Module.ManagedResources) {
		r := h.load.Config.Module.ManagedResources[key]
		syn, ok := r.Config.(*hclsyntax.Body)
		if !ok {
			continue
		}
		argNames := make([]string, 0, len(syn.Attributes))
		for argName := range syn.Attributes {
			argNames = append(argNames, argName)
		}
		sort.Strings(argNames)
		for _, argName := range argNames {
			for _, trav := range syn.Attributes[argName].Expr.Variables() {
				if trav.RootName() != "var" || len(trav) < 2 {
					continue
				}
				step, ok := trav[1].(hcl.TraverseAttr)
				if !ok || !unset[step.Name] {
					continue
				}
				use := r.Type + "." + r.Name + " (" + argName + ")"
				if !slices.Contains(out[step.Name], use) {
					out[step.Name] = append(out[step.Name], use)
				}
			}
		}
	}
	return out
}

// sensitiveFed maps an unset variable to "type.name.argument" when it is read
// by an argument the provider schema marks sensitive in the root module.
func (h *hostedRun) sensitiveFed(unset map[string]bool) map[string]string {
	out := map[string]string{}
	if len(h.opts.Schemas) == 0 {
		return out
	}
	for _, key := range sortedResourceKeys(h.load.Config.Module.ManagedResources) {
		r := h.load.Config.Module.ManagedResources[key]
		sch, ok := h.opts.Schemas[r.Type]
		if !ok || sch.Block == nil {
			continue
		}
		syn, ok := r.Config.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for argName, attr := range syn.Attributes {
			sa, ok := sch.Block.Attributes[argName]
			if !ok || !sa.Sensitive {
				continue
			}
			for _, trav := range attr.Expr.Variables() {
				if trav.RootName() != "var" || len(trav) < 2 {
					continue
				}
				step, ok := trav[1].(hcl.TraverseAttr)
				if ok && unset[step.Name] && out[step.Name] == "" {
					out[step.Name] = r.Type + "." + r.Name + "." + argName
				}
			}
		}
	}
	return out
}

// providerCredentials reports provider blocks that name no credentials
// while the environment gives none either: the platform's workspace
// supplied them. A provider whose default chain reads sources neither shows
// ([substrate.CredentialsOutsideConfig], AWS) is not reported.
func (h *hostedRun) providerCredentials() {
	env := h.opts.Env
	if env == nil {
		env = os.Environ()
	}
	h.load.Config.DeepEach(func(c *configs.Config) {
		if c.Module == nil {
			return
		}
		keys := make([]string, 0, len(c.Module.ProviderConfigs))
		for k := range c.Module.ProviderConfigs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			p := c.Module.ProviderConfigs[key]
			fqn := c.Module.ProviderForLocalConfig(addrs.LocalProviderConfig{LocalName: p.Name})
			if hostedCredentialless[fqn.Type] || substrate.CredentialsOutsideConfig(fqn.Type) {
				continue
			}
			syn, ok := p.Config.(*hclsyntax.Body)
			if !ok {
				continue
			}
			if namesCredential(bodyNode(syn), fqn.Type) || hasCredentialEnv(env, fqn.Type, p.Name) {
				continue
			}
			file, line := h.pos(p.DeclRange)
			addr := "provider." + p.Name
			if p.Alias != "" {
				addr += "." + p.Alias
			}
			h.add(HostedFinding{
				Kind:        HostedProviderCredential,
				File:        file,
				Line:        line,
				Address:     addr,
				Message:     "Provider \"" + p.Name + "\" names no credentials here and the environment gives none. The hosted platform's workspace supplied them to the run.",
				Replacement: "Set the provider's credential environment variables for the run, or name its credentials in the provider block.",
			})
		}
	})
}

// credentialNode is one level of a provider block: its arguments, and its
// nested blocks by type. A nested block written as an object argument
// (`kubernetes = { exec = { ... } }`) and a `dynamic` block's content are
// nodes of the same shape.
type credentialNode struct {
	attrs    map[string]hclsyntax.Expression
	children map[string][]credentialNode
}

func bodyNode(body *hclsyntax.Body) credentialNode {
	n := credentialNode{attrs: map[string]hclsyntax.Expression{}, children: map[string][]credentialNode{}}
	for name, attr := range body.Attributes {
		n.attrs[name] = attr.Expr
		if obj, ok := attr.Expr.(*hclsyntax.ObjectConsExpr); ok {
			n.children[name] = append(n.children[name], objectNode(obj))
		}
	}
	for _, blk := range body.Blocks {
		switch {
		case blk.Type == "dynamic" && len(blk.Labels) == 1:
			for _, content := range blk.Body.Blocks {
				if content.Type == "content" {
					n.children[blk.Labels[0]] = append(n.children[blk.Labels[0]], bodyNode(content.Body))
				}
			}
		default:
			n.children[blk.Type] = append(n.children[blk.Type], bodyNode(blk.Body))
		}
	}
	return n
}

func objectNode(obj *hclsyntax.ObjectConsExpr) credentialNode {
	n := credentialNode{attrs: map[string]hclsyntax.Expression{}, children: map[string][]credentialNode{}}
	for _, item := range obj.Items {
		name := hcl.ExprAsKeyword(item.KeyExpr)
		if name == "" {
			v, diags := item.KeyExpr.Value(nil)
			if diags.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
				continue
			}
			name = v.AsString()
		}
		n.attrs[name] = item.ValueExpr
		if inner, ok := item.ValueExpr.(*hclsyntax.ObjectConsExpr); ok {
			n.children[name] = append(n.children[name], objectNode(inner))
		}
	}
	return n
}

// namesCredential is whether a provider block of providerType names a
// credential at node: an argument [hostedCredentialAttrs] matches, a
// credential block the provider takes with its required argument set, or a
// connection block holding another provider's arguments that names one.
func namesCredential(node credentialNode, providerType string) bool {
	return namesCredentialDepth(node, providerType, 0)
}

func namesCredentialDepth(node credentialNode, providerType string, depth int) bool {
	for name := range node.attrs {
		lower := strings.ToLower(name)
		for _, frag := range hostedCredentialAttrs {
			if strings.Contains(lower, frag) {
				return true
			}
		}
	}
	src := hostedCredentialSources[providerType]
	blocks := slices.Concat(substrate.CredentialBlocks(providerType), src.blocks)
	for _, cb := range blocks {
		for _, child := range node.children[cb.Name] {
			if expr, ok := child.attrs[cb.Required]; ok && !isNullLiteral(expr) {
				return true
			}
		}
	}
	if depth > 0 {
		return false
	}
	for name, inner := range src.connections {
		for _, child := range node.children[name] {
			if namesCredentialDepth(child, inner, depth+1) {
				return true
			}
		}
	}
	return false
}

func isNullLiteral(expr hclsyntax.Expression) bool {
	lit, ok := expr.(*hclsyntax.LiteralValueExpr)
	return ok && lit.Val.IsNull()
}

func hasCredentialEnv(env []string, providerType, localName string) bool {
	prefixes := []string{strings.ToUpper(strings.ReplaceAll(providerType, "-", "_")) + "_"}
	prefixes = append(prefixes, hostedCredentialSources[providerType].envPrefixes...)
	prefixes = append(prefixes, substrate.CredentialEnvPrefixes(providerType)...)
	if localName != providerType {
		prefixes = append(prefixes, strings.ToUpper(strings.ReplaceAll(localName, "-", "_"))+"_")
	}
	for _, kv := range env {
		key, val, _ := strings.Cut(kv, "=")
		if val == "" {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(strings.ToUpper(key), p) {
				return true
			}
		}
	}
	return false
}
