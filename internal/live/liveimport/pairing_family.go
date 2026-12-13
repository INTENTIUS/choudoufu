// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/armtypes"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/live/providerscope"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/live/substrate"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/pkg/adoption"
	pkgidentity "github.com/intentius/choudoufu/pkg/identity"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// A listing is read from one family's inventory: a Cloud Control listing of
// an AWS account, a discovery-and-LIST listing of a Kubernetes cluster. The
// listing's stamp declares which ([adoption.IndexVersion.Substrate]), and
// [substrate.ForInventory] names the family whose providers' objects it
// holds. What pairing does differently per family is data, here: what the
// listing's scope is called, where a block's candidates are listed, how a
// Terraform type joins a listed type, and which listed objects are a
// controller's and never anyone's candidate. Everything else (rendering the
// id, one to one or nothing, the provider's read, the markers) is the same
// walk for every family.

// listingFamily is what pairing knows about one family's listings.
type listingFamily struct {
	family substrate.Substrate

	// listingOf names a listing of this family for a message ("an AWS
	// account"), scopeNoun its scope id ("account"), and reach what
	// resolves a provider configuration to a scope ("credentials resolve
	// to").
	listingOf string
	scopeNoun string
	reach     string
	// rootUnknown is the refusal's detail when the root's scope is not
	// known, and scopeUnknown why a provider configuration is uncovered
	// when its own is not.
	rootUnknown  string
	scopeUnknown string

	// regional: a provider configuration names the one location its
	// objects are listed under (an AWS region), so a block's candidates are
	// its listed type in that location, and a provider configuration with
	// no location is outside the listing. Otherwise a block's candidates
	// are its listed types in every location the listing covers
	// (namespaces and the cluster), and its id says which.
	regional bool

	// schemaIdentity: identity is resolved with the family's provider
	// schemas, whose shapes ([substrate.Substrate.SynthesizeIdentity]) render
	// import ids for types no hand row covers. AWS resolves without: its
	// hand table renders the id strings, and its identity-schema route
	// gives identity values and no string.
	schemaIdentity bool

	// configIDOnly: a listed object is paired only on an import id rendered
	// from configuration, never on what its properties or labels share
	// with a block. A Kubernetes object's id is its kind, namespace and
	// name, all of which the configuration states, and a controller copies
	// a template's labels onto objects nobody declared.
	configIDOnly bool

	// childrenUnlisted: the listing does not return every type the
	// family's blocks declare (Resource Graph has no row for a storage
	// container or a queue, Cloud Asset Inventory none for an IAM member),
	// so a type with no listed row is no evidence its objects are absent.
	// A block of such a type pairs on its rendered id only when a block its
	// configuration refers to is paired, and the provider's read confirms
	// it ([pairing.pairedParent]).
	childrenUnlisted bool

	// foldCase: the family's ids compare case-insensitively (an ARM id), so
	// a listed row matches a rendered id in another casing. The id written
	// is the rendered one, the casing the provider's own state keeps.
	foldCase bool

	// scopeAliases is every other spelling of the scope the listing
	// itself declares, mapped to the scope id ids are compared in: a Google
	// project's number, which some asset names carry where the import id
	// carries the project id. Only a mapping the listing states is used.
	scopeAliases func(v *adoption.IndexVersion) map[string]string

	// join is the listed types a declared type's objects are listed under
	// in this version, or why there are none. manifest is set for a type
	// whose listed type is not known until its id renders ([listingFamily.joinID]).
	join func(pg *pairing, st *pairState) (listed []string, manifest bool, why string)
	// joinID is the listed types for a manifest type's rendered id.
	joinID func(pg *pairing, id string) (listed []string, why string)
	// joinedByID is why a type whose listed type its rendered id picks has
	// no candidates while that id does not render.
	joinedByID string
	// joinFit is the listed types holding an object whose import id fits,
	// for such a type whose id renders except for a generated part
	// ([pairing.byGeneratedName]).
	joinFit func(pg *pairing, st *pairState, fits func(id string) bool) []string

	// scopeValue is the cloud component an identity entry names the
	// listing's scope by (an AWS account id, an Azure subscription, a
	// Google project): a block that leaves it unset takes its provider
	// configuration's, which is the listing's scope when that
	// configuration reaches it ([pairing.cloudValue]).
	scopeValue pkgidentity.CloudValue

	// heldBy is why a listed object is a controller's and never a
	// candidate, or "".
	heldBy func(n *adoption.Node) string
	// heldNote says who made the objects heldBy leaves out, for the
	// report's note; empty means a controller.
	heldNote string

	// match, when set, settles an instance from the listing in place of
	// the id and evidence rules: a family whose objects' ids are assigned
	// by the cloud and whose identity resolution renders none (Cloudflare).
	match func(pg *pairing, st *pairState)
	// childAssets: a type with no row joining it to a listed type, whose id
	// the cloud completes (a secret version's number), pairs with the one
	// asset listed directly under a paired parent it refers to
	// ([pairing.byChildAsset]).
	childAssets bool

	// propertyJoins are types the family's id join cannot map, by
	// resource type: the listed type their objects are rows of, and the
	// arguments a block is matched with a row on ([pairing.byProperties]).
	propertyJoins map[string]propertyJoin

	// attrOf, when set, reads a paired parent's attribute off its listed
	// object, id included, for a family whose import id is not its
	// objects' id attribute.
	attrOf func(n *adoption.Node, tfAttr string) (string, bool)

	// cloud is the account, region or subscription identity resolution
	// renders with, from the listing's scope id and the root's provider
	// configuration of this family.
	cloud func(scopeID string, root PairingProvider) pkgidentity.CloudContext

	// release describes a provider whose resource is a release the listing
	// holds only as its release records: Helm's provider, whose one
	// resource is a chart release in a cluster this family lists. Nil for a
	// family with none.
	release *releaseRule
}

// releaseRule is how a release a listing holds as records is found: the
// providers that declare one, the arguments that name it, and how a listed
// object reads as one of its records.
type releaseRule struct {
	providers []string
	// nameArg and namespaceArg are the block's arguments that name the
	// release, and defaultNamespace the namespace an unset namespaceArg
	// means.
	nameArg, namespaceArg, defaultNamespace string
	// record reads a listed object as one record of a release: the
	// release's key (namespace/name, its import id), the revision, and
	// whether the release is still installed.
	record func(n *adoption.Node) (key string, revision int, live bool, ok bool)
	// noun names the record in a message.
	noun string
}

// listingFamilies is every family pairing reads a listing of.
var listingFamilies = map[substrate.Substrate]listingFamily{
	substrate.AWS:        awsListing,
	substrate.Kubernetes: kubernetesListing,
	substrate.Azure:      azureListing,
	substrate.Google:     googleListing,
	substrate.Cloudflare: cloudflareListing,
}

// listingFamilyOf is the family whose listing an index version is, by the
// substrate its scope declares.
func listingFamilyOf(inventory string) (listingFamily, bool) {
	s, ok := substrate.ForInventory(inventory)
	if !ok {
		return listingFamily{}, false
	}
	f, ok := listingFamilies[s]
	return f, ok
}

// holds is whether a listing of this family can hold provider p's objects:
// the family's own providers', and a release provider's releases.
func (f listingFamily) holds(p addrs.Provider) bool {
	return f.own(p) || f.releases(p)
}

// own is whether p is one of the family's own providers.
func (f listingFamily) own(p addrs.Provider) bool {
	return slices.Contains(f.family.ProviderTypes(), p.Type)
}

// releases is whether p's resource is a release this family's listing
// holds as records.
func (f listingFamily) releases(p addrs.Provider) bool {
	return f.release != nil && slices.Contains(f.release.providers, p.Type)
}

// rootProvider is the root module's default configuration of the family's
// provider.
func (f listingFamily) rootProvider() addrs.AbsProviderConfig {
	return addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider(f.family.ProviderTypes()[0])}
}

// pairedFamilies names the listings pairing reads, for a refusal.
func pairedFamilies() string {
	var names []string
	for _, s := range substrate.All {
		if f, ok := listingFamilies[s]; ok {
			names = append(names, f.listingOf)
		}
	}
	return strings.Join(names, " or ")
}

var awsListing = listingFamily{
	family:       substrate.AWS,
	listingOf:    "an AWS account",
	scopeNoun:    "account",
	reach:        "credentials resolve to",
	rootUnknown:  "This root's credentials did not resolve to an account, so a listing cannot be checked against it. Nothing was written.",
	scopeUnknown: "the account its credentials resolve to is not known.",
	regional:     true,
	scopeValue:   pkgidentity.CloudAccountID,
	join: func(pg *pairing, st *pairState) ([]string, bool, string) {
		// The listing itself says what was enumerable, so the wider join
		// (rows from every provenance) is the right question here; a type
		// it maps to that the version did not list still gives no bucket.
		cfn, ok := pg.roster.CloudControlType(st.typeName)
		if !ok {
			cfn, ok = pg.roster.CloudControlTypeOrService(st.typeName)
		}
		if !ok {
			return nil, false, fmt.Sprintf("No listed AWS type corresponds to %s, so a listing of an AWS account cannot name its objects.", st.typeName)
		}
		return []string{cfn}, false, ""
	},
	cloud: func(scopeID string, root PairingProvider) pkgidentity.CloudContext {
		return pkgidentity.CloudContext{AccountID: scopeID, Region: root.Region}
	},
}

var kubernetesListing = listingFamily{
	family:         substrate.Kubernetes,
	listingOf:      "a Kubernetes cluster",
	scopeNoun:      "cluster",
	reach:          "provider configuration reaches",
	rootUnknown:    "This root's kubernetes provider configuration did not resolve to a cluster, so a listing cannot be checked against it. Nothing was written.",
	scopeUnknown:   "the cluster its configuration reaches is not known.",
	schemaIdentity: true,
	configIDOnly:   true,
	join:           kubernetesJoin,
	joinID:         kubernetesJoinID,
	joinedByID:     "Its listed type is its manifest's apiVersion and kind, and its import id does not render.",
	heldBy:         kubernetesHeldBy,
	cloud: func(string, PairingProvider) pkgidentity.CloudContext {
		return pkgidentity.CloudContext{}
	},
	release: &releaseRule{
		providers:        []string{"helm"},
		nameArg:          "name",
		namespaceArg:     "namespace",
		defaultNamespace: "default",
		noun:             "Helm release record",
		record: func(n *adoption.Node) (string, int, bool, bool) {
			name, rev, live, ok := kubesweep.HelmReleaseRecordOf(n.Tags)
			if !ok || n.Location == "" || n.Location == "cluster" {
				return "", 0, false, false
			}
			return n.Location + "/" + name, rev, live, true
		},
	},
}

// kubernetesJoin is the listed group/version/kinds whose objects a provider
// type manages ([kubesweep.TypeListsAs]). The manifest type manages any
// kind; its listed type is its manifest's apiVersion and kind, known once
// its id renders.
func kubernetesJoin(pg *pairing, st *pairState) ([]string, bool, string) {
	if schema, ok := pg.req.Schemas[st.typeName]; ok && schema.Block != nil && markers.ManifestSurface(schema.Block) {
		return nil, true, ""
	}
	var listed []string
	for _, lt := range pg.listedTypes() {
		apiVersion, kind := splitKubernetesListedType(lt)
		if kubesweep.TypeListsAs(st.typeName, apiVersion, kind) {
			listed = append(listed, lt)
		}
	}
	if len(listed) == 0 {
		kind, _, _ := kubesweep.KindOfType(st.typeName)
		return nil, false, fmt.Sprintf("The index version listed no kind %s manages (%s), so its objects there are not known.", st.typeName, kind)
	}
	return listed, false, ""
}

// kubernetesJoinID is the listed type a manifest's import id names.
func kubernetesJoinID(pg *pairing, id string) ([]string, string) {
	apiVersion, kind, _, _, ok := kubesweep.ParseManifestImportID(id)
	if !ok {
		return nil, fmt.Sprintf("Its import id %q names no apiVersion and kind.", id)
	}
	lt := apiVersion + "/" + kind
	if slices.Contains(pg.listedTypes(), lt) {
		return []string{lt}, ""
	}
	return nil, fmt.Sprintf("The index version did not list %s.", lt)
}

// kubernetesHeldBy is why a listed object is a controller's: an owner
// reference, Helm's release annotation, or one of Helm's own release
// records (a release is paired through its records, never a block of the
// record's kind). The rest of
// [kubesweep.ControllerMade] reads metadata.managedFields, which a listing
// does not carry; an object only those signals would catch (an Endpoints
// object, a volumeClaimTemplate's claim) stays a candidate, and is paired
// only when the configuration declares its kind, namespace and name.
func kubernetesHeldBy(n *adoption.Node) string {
	md, _ := n.Attrs["metadata"].(map[string]any)
	if refs, _ := md["ownerReferences"].([]any); len(refs) > 0 {
		var owners []string
		for _, r := range refs {
			ref, _ := r.(map[string]any)
			kind, _ := ref["kind"].(string)
			name, _ := ref["name"].(string)
			owners = append(owners, kind+" "+name)
		}
		sort.Strings(owners)
		return fmt.Sprintf("it is made by its owner (%s, metadata.ownerReferences)", strings.Join(owners, ", "))
	}
	if name, rev, _, ok := kubesweep.HelmReleaseRecordOf(n.Tags); ok {
		return fmt.Sprintf("it is Helm's record of release %s, revision %d", name, rev)
	}
	ann := map[string]string{}
	if a, ok := md["annotations"].(map[string]any); ok {
		for k, v := range a {
			if s, ok := v.(string); ok {
				ann[k] = s
			}
		}
	}
	if rel, ok := kubesweep.HelmReleaseOf(ann); ok {
		return fmt.Sprintf("it is Helm release %s's", rel)
	}
	return ""
}

// listedTypes is every listed type the version read with a covering verdict,
// sorted.
func (pg *pairing) listedTypes() []string {
	if pg.covered == nil {
		set := map[string]bool{}
		for _, c := range pg.req.Index.Coverage {
			if coveredVerdict(c.Verdict) {
				set[c.ListedType] = true
			}
		}
		if set["*"] {
			// A listing of every type it could read names its types by
			// its rows.
			delete(set, "*")
			for lt := range pg.byListed {
				set[lt] = true
			}
		}
		pg.covered = make([]string, 0, len(set))
		for lt := range set {
			pg.covered = append(pg.covered, lt)
		}
		sort.Strings(pg.covered)
	}
	return pg.covered
}

// pool is the candidate bucket of listed types, in every location the
// version covers: their objects, one per native id.
func (pg *pairing) pool(listed []string) string {
	key := "pool\x00" + strings.Join(listed, "\x00")
	if _, ok := pg.buckets[key]; ok {
		return key
	}
	seen := map[string]bool{}
	nodes := []*adoption.Node{}
	for _, lt := range listed {
		for _, n := range pg.byListed[lt] {
			// One object listed at two versions of its group is one object.
			if seen[n.NativeID] {
				continue
			}
			seen[n.NativeID] = true
			nodes = append(nodes, n)
		}
	}
	pg.buckets[key] = nodes
	return key
}

// sameID compares a listed object's import id with a rendered one, as the
// family's ids compare.
func (pg *pairing) sameID(a, b string) bool {
	if pg.fam.scopeAliases != nil {
		if pg.aliases == nil {
			pg.aliases = pg.fam.scopeAliases(pg.req.Index)
		}
		a, b = unaliasScope(a, pg.aliases), unaliasScope(b, pg.aliases)
	}
	if pg.fam.foldCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// familySchemas is the provider schemas identity resolution renders this
// family's ids with: the declared types of the family's providers, and
// none for a family whose ids its hand table renders.
func familySchemas(cfg *configs.Config, fam listingFamily, schemas map[string]providers.Schema) map[string]providers.Schema {
	if !fam.schemaIdentity || len(schemas) == 0 || cfg == nil {
		return nil
	}
	out := map[string]providers.Schema{}
	cfg.DeepEach(func(c *configs.Config) {
		if c.Module == nil {
			return
		}
		for _, rc := range c.Module.ManagedResources {
			if !fam.own(providerscope.ResolveResource(c, rc).Provider) {
				continue
			}
			if s, ok := schemas[rc.Type]; ok {
				out[rc.Type] = s
			}
		}
	})
	if len(out) == 0 {
		return out
	}
	// The rest of the family's provider's types, undeclared: identity
	// reads a provider's schemas together (a context attribute such as a
	// Google project is told apart by a second type treating it the same).
	for name, s := range schemas {
		if _, ok := out[name]; ok {
			continue
		}
		implied := addrs.Resource{Mode: addrs.ManagedResourceMode, Type: name}.ImpliedProvider()
		if slices.Contains(fam.family.ProviderTypes(), implied) {
			out[name] = s
		}
	}
	return out
}

// declaredSchemaIdentity is the provider schemas -ids resolves identity
// with, as pairing does for a listing of each block's family: every declared
// type whose provider belongs to a family that renders its ids from its
// schemas' shapes, and none for the rest. A root of AWS blocks alone gets
// none, as before.
func declaredSchemaIdentity(cfg *configs.Config, schemas map[string]providers.Schema) map[string]providers.Schema {
	if len(schemas) == 0 || cfg == nil {
		return nil
	}
	out := map[string]providers.Schema{}
	families := map[string]bool{}
	cfg.DeepEach(func(c *configs.Config) {
		if c.Module == nil {
			return
		}
		for _, rc := range c.Module.ManagedResources {
			s, ok := substrate.ForProvider(providerscope.ResolveResource(c, rc).Provider.Type)
			if !ok || !listingFamilies[s].schemaIdentity {
				continue
			}
			if sc, ok := schemas[rc.Type]; ok {
				out[rc.Type] = sc
				for _, p := range s.ProviderTypes() {
					families[p] = true
				}
			}
		}
	})
	if len(out) == 0 {
		return nil
	}
	// The rest of those providers' types, as pairing reads them
	// ([familySchemas]).
	for name, s := range schemas {
		if _, ok := out[name]; !ok && families[addrs.Resource{Mode: addrs.ManagedResourceMode, Type: name}.ImpliedProvider()] {
			out[name] = s
		}
	}
	return out
}

// byRelease settles a release provider's block on its release records:
// the release its arguments name, in the namespace they name, is listed
// when one of its records is, and pairs on that release's import id. The
// newest record stands for it.
func (pg *pairing) byRelease(st *pairState) {
	rule := pg.fam.release
	inst, why := staticeval.ForInstance(pg.ctx, pg.req.Config, st.d.Addr)
	if why == "" && inst.Resource == nil {
		why = "its block is not found"
	}
	if why != "" {
		st.settled, st.reason = "unmatched", fmt.Sprintf("%s names a release, and %s. Pair it from a log or by hand.", st.d.Addr, why)
		return
	}
	name, why := staticeval.ArgumentScoped(pg.ctx, inst.Module, inst.Resource, rule.nameArg, inst.Rep)
	ns := rule.defaultNamespace
	if why == "" {
		content, _, _ := inst.Resource.Config.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: rule.namespaceArg}}})
		if content != nil {
			if _, set := content.Attributes[rule.namespaceArg]; set {
				ns, why = staticeval.ArgumentScoped(pg.ctx, inst.Module, inst.Resource, rule.namespaceArg, inst.Rep)
			}
		}
	}
	if why != "" {
		st.settled, st.reason = "unmatched", fmt.Sprintf("%s names a release, and %s. Pair it from a log or by hand.", st.d.Addr, why)
		return
	}
	key := ns + "/" + name
	var newest *adoption.Node
	rev := -1
	live := false
	for _, n := range pg.releases[key] {
		_, r, l, _ := rule.record(n)
		if r > rev {
			newest, rev, live = n, r, l
		}
	}
	on := fmt.Sprintf("release %s named by its %s and %s", key, rule.nameArg, rule.namespaceArg)
	switch {
	case newest != nil && live:
		st.settled = "claim"
		st.node = newest
		st.id = key
		st.on = on + ", listed as " + rule.noun + " " + newest.NativeID
	case pg.req.Live != nil:
		pg.claimUnlisted(st, key, on+"; no live "+rule.noun+" of it is listed, so the provider's read confirms it")
	case newest != nil:
		st.settled, st.reason = "unmatched", fmt.Sprintf("The newest %s of release %s (%s) says it is uninstalled.", rule.noun, key, newest.NativeID)
	default:
		st.settled, st.reason = "unmatched", fmt.Sprintf("No %s of release %s is listed. Pair it from a log or by hand.", rule.noun, key)
	}
}

// pairedParent is a block st's configuration refers to that is paired in
// this walk, in st's own module instance, or "" when none is. A child no
// listing returns pairs on its rendered id only beside a paired parent: the
// id is built from configuration and from that parent, and the parent being
// there is what places the child in this listing's scope at all.
func (pg *pairing) pairedParent(st *pairState) string {
	found := pg.pairedParents(st)
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

// pairedParents is every instance [pairing.pairedParent] could name, sorted:
// each paired or confirmed-kept instance of a managed block st's
// configuration refers to, directly or through a local value, and only the
// instance a reference picks when it picks one (x["a"], or x[each.key] with
// st's own key).
func (pg *pairing) pairedParents(st *pairState) []string {
	seen := map[string]bool{}
	var found []string
	for _, t := range blockRefs(st) {
		for _, other := range pg.byAddr {
			key := other.d.Addr.String()
			if seen[key] || !other.d.Addr.Module.Equal(st.d.Addr.Module) || other.d.Addr.Resource.Resource != t.res {
				continue
			}
			if t.keyed && other.d.Addr.Resource.Key != t.key {
				continue
			}
			if other.settled == "paired" || pg.keptConfirmed(other.d.Addr) {
				seen[key] = true
				found = append(found, key)
			}
		}
	}
	sort.Strings(found)
	return found
}

// refTarget is one managed block a configuration refers to, and the
// instance the reference picks when it picks one.
type refTarget struct {
	res   addrs.Resource
	key   addrs.InstanceKey
	keyed bool
}

// blockRefs is every managed block st's configuration refers to: in its
// arguments and nested blocks, and in the local values they read, followed
// through. An index the reference gives (a literal, or one read from st's
// own each.key or count.index) picks its instance.
func blockRefs(st *pairState) []refTarget {
	if st.d.Resource == nil || st.d.Resource.Config == nil {
		return nil
	}
	var locals map[string]*configs.Local
	if st.d.Module != nil && st.d.Module.Module != nil {
		locals = st.d.Module.Module.Locals
	}
	ectx := repetitionContext(st.d.Addr.Resource.Key)
	var out []refTarget
	followed := map[string]bool{}
	var visit func(expr hcl.Expression, ectx *hcl.EvalContext)
	visit = func(expr hcl.Expression, ectx *hcl.EvalContext) {
		indexed := map[string]bool{}
		if sx, ok := expr.(hclsyntax.Expression); ok && ectx != nil {
			hclsyntax.VisitAll(sx, func(n hclsyntax.Node) hcl.Diagnostics {
				ie, ok := n.(*hclsyntax.IndexExpr)
				if !ok {
					return nil
				}
				col, ok := ie.Collection.(*hclsyntax.ScopeTraversalExpr)
				if !ok {
					return nil
				}
				ref, diags := addrs.ParseRef(col.Traversal)
				if diags.HasErrors() || len(ref.Remaining) != 0 {
					return nil
				}
				res, ok := ref.Subject.(addrs.Resource)
				if !ok || res.Mode != addrs.ManagedResourceMode {
					return nil
				}
				k, kd := ie.Key.Value(ectx)
				if kd.HasErrors() || !k.IsWhollyKnown() || k.IsNull() {
					return nil
				}
				key, err := addrs.ParseInstanceKey(k)
				if err != nil {
					return nil
				}
				indexed[res.String()] = true
				out = append(out, refTarget{res: res, key: key, keyed: true})
				return nil
			})
		}
		for _, trav := range expr.Variables() {
			ref, diags := addrs.ParseRef(trav)
			if diags.HasErrors() {
				continue
			}
			switch subj := ref.Subject.(type) {
			case addrs.Resource:
				if subj.Mode == addrs.ManagedResourceMode && !indexed[subj.String()] {
					out = append(out, refTarget{res: subj})
				}
			case addrs.ResourceInstance:
				if subj.Resource.Mode == addrs.ManagedResourceMode {
					out = append(out, refTarget{res: subj.Resource, key: subj.Key, keyed: true})
				}
			case addrs.LocalValue:
				l, ok := locals[subj.Name]
				if !ok || followed[subj.Name] || l.Expr == nil {
					continue
				}
				followed[subj.Name] = true
				// A local value is the module's, read with no instance's
				// repetition: only a literal index picks an instance.
				visit(l.Expr, &hcl.EvalContext{})
			}
		}
	}
	for _, expr := range bodyExprs(st.d.Resource.Config) {
		visit(expr, ectx)
	}
	return out
}

// repetitionContext is an evaluation context holding an instance's each.key
// or count.index, for an index expression that reads only those.
func repetitionContext(key addrs.InstanceKey) *hcl.EvalContext {
	switch k := key.(type) {
	case addrs.StringKey:
		return &hcl.EvalContext{Variables: map[string]cty.Value{"each": cty.ObjectVal(map[string]cty.Value{"key": cty.StringVal(string(k))})}}
	case addrs.IntKey:
		return &hcl.EvalContext{Variables: map[string]cty.Value{"count": cty.ObjectVal(map[string]cty.Value{"index": cty.NumberIntVal(int64(k))})}}
	}
	return &hcl.EvalContext{}
}

// bodyExprs is every argument expression in body, nested blocks included.
func bodyExprs(body hcl.Body) []hcl.Expression {
	sb, ok := body.(*hclsyntax.Body)
	if !ok {
		attrs, _ := body.JustAttributes()
		var out []hcl.Expression
		for _, a := range attrs {
			out = append(out, a.Expr)
		}
		return out
	}
	var out []hcl.Expression
	for _, a := range sb.Attributes {
		out = append(out, a.Expr)
	}
	for _, b := range sb.Blocks {
		out = append(out, bodyExprs(b.Body)...)
	}
	return out
}

// keptConfirmed is whether addr is paired by a kept line (a hand, log or
// show -json line) whose object its provider's read found: a parent of any
// origin, once confirmed, places its children in the listing's scope as a
// listing pair does. The read is the one [pairing.keptAttr] makes, made
// once a walk; without a provider to read with nothing confirms it.
func (pg *pairing) keptConfirmed(addr addrs.AbsResourceInstance) bool {
	k, ok := pg.kept[addr.String()]
	if !ok {
		return false
	}
	r, ok := pg.keptReads[addr.String()]
	if !ok {
		r = pg.readKept(addr, k.pair.ID)
		pg.keptReads[addr.String()] = r
	}
	return r.live != cty.NilVal
}

// bodyTraversals is every variable reference in body, nested blocks
// included.
func bodyTraversals(body hcl.Body) []hcl.Traversal {
	sb, ok := body.(*hclsyntax.Body)
	if !ok {
		attrs, _ := body.JustAttributes()
		var out []hcl.Traversal
		for _, a := range attrs {
			out = append(out, a.Expr.Variables()...)
		}
		return out
	}
	var out []hcl.Traversal
	for _, a := range sb.Attributes {
		out = append(out, a.Expr.Variables()...)
	}
	for _, b := range sb.Blocks {
		out = append(out, bodyTraversals(b.Body)...)
	}
	return out
}

// alsoRenders is another declared instance whose rendered import id is id,
// whatever its type, or "".
func (pg *pairing) alsoRenders(st *pairState, id string) string {
	self := st.d.Addr.String()
	var others []string
	for _, r := range pg.res.resolvedInstances() {
		addr := r.Addr.String()
		if addr == self || r.ImportID == "" || !pg.sameID(r.ImportID, id) {
			continue
		}
		others = append(others, addr)
	}
	if len(others) == 0 {
		return ""
	}
	sort.Strings(others)
	return others[0]
}

var azureListing = listingFamily{
	family:           substrate.Azure,
	listingOf:        "an Azure subscription",
	scopeNoun:        "subscription",
	reach:            "provider configuration reaches",
	rootUnknown:      "This root's azurerm provider configuration did not resolve to a subscription, so a listing cannot be checked against it. Nothing was written.",
	scopeUnknown:     "the subscription its configuration reaches is not known.",
	schemaIdentity:   true,
	configIDOnly:     true,
	childrenUnlisted: true,
	foldCase:         true,
	scopeValue:       pkgidentity.CloudSubscriptionID,
	join:             azureJoin,
	propertyJoins:    azurePropertyJoins,
	cloud: func(scopeID string, _ PairingProvider) pkgidentity.CloudContext {
		return pkgidentity.CloudContext{SubscriptionID: scopeID}
	},
}

// azureListedSpellings is a Resource Graph type spelled otherwise than the
// ARM type it lists, by the ARM type, lowercased: the resource containers
// table names a resource group by its path under the subscription.
var azureListedSpellings = map[string]string{
	"microsoft.resources/resourcegroups": "microsoft.resources/subscriptions/resourcegroups",
}

// azureJoin is the listed type of a declared type's ARM type: the Resource
// Graph type, which is the ARM type lowercased, or its other spelling.
func azureJoin(pg *pairing, st *pairState) ([]string, bool, string) {
	arm, ok := armtypes.AzurermARMType(st.typeName)
	if j, joined := azurePropertyJoins[st.typeName]; !ok && joined {
		for _, lt := range pg.listedTypes() {
			if strings.EqualFold(lt, j.listedType) {
				return []string{lt}, false, ""
			}
		}
		return nil, false, fmt.Sprintf("%s objects are %s rows, and the listing holds none.", st.typeName, j.listedType)
	}
	if !ok {
		if parents := managedRefTypes(st); len(parents) > 0 {
			return nil, false, fmt.Sprintf("%s is a child of %s, and the subscription listing holds no child resources, so it pairs only beside a paired parent, on the id its configuration renders.", st.typeName, strings.Join(parents, " or "))
		}
		return nil, false, fmt.Sprintf("%s has no ARM resource type a listed row is joined to, so no row of the subscription listing is its object.", st.typeName)
	}
	want := strings.ToLower(arm)
	if other, ok := azureListedSpellings[want]; ok {
		want = other
	}
	var listed []string
	for _, lt := range pg.listedTypes() {
		if strings.EqualFold(lt, want) {
			listed = append(listed, lt)
		}
	}
	if len(listed) == 0 {
		return nil, false, fmt.Sprintf("The listing holds no %s row.", arm)
	}
	return listed, false, ""
}

var googleListing = listingFamily{
	family:           substrate.Google,
	listingOf:        "a Google Cloud project",
	scopeNoun:        "project",
	reach:            "provider configuration reaches",
	rootUnknown:      "This root's google provider configuration did not resolve to a project, so a listing cannot be checked against it. Nothing was written.",
	scopeUnknown:     "the project its configuration reaches is not known.",
	schemaIdentity:   true,
	configIDOnly:     true,
	childrenUnlisted: true,
	join:             googleJoin,
	joinID:           googleJoinID,
	joinFit:          googleJoinFit,
	scopeValue:       pkgidentity.CloudProject,
	joinedByID:       "It has no Cloud Asset row a listed asset is joined to, so only an asset named by the import id its configuration renders could be its object.",
	scopeAliases:     googleProjectNumbers,
	childAssets:      true,
	cloud: func(string, PairingProvider) pkgidentity.CloudContext {
		return pkgidentity.CloudContext{}
	},
}

// googleJoin is the listed types a declared type's objects are listed
// under: those whose asset names carry the service host the type's Asset
// row names. Its import id then picks the one asset type among them whose
// names translate to it ([NodeImportID]).
func googleJoin(pg *pairing, st *pairState) ([]string, bool, string) {
	row, ok := pkgidentity.GoogleAssetImports[st.typeName]
	if !ok {
		// Joined by its rendered id: an asset named by it ([googleJoinID]).
		return nil, true, ""
	}
	prefix := "//" + row.Host + "/"
	// The listed types whose assets are this type's: those an asset of
	// translates to its import id. A host lists other kinds beside it (a
	// secret's versions are assets of secretmanager too), and a row of
	// another kind is no candidate. When no asset translates, every type of
	// the host is, as before, and each candidate says why it gives no id.
	var listed, host []string
	for _, lt := range pg.listedTypes() {
		hosted, translates := false, false
		for _, n := range pg.byListed[lt] {
			if !strings.HasPrefix(n.NativeID, prefix) {
				continue
			}
			hosted = true
			if _, ok := pkgidentity.GoogleAssetImportID(st.typeName, n.NativeID); ok {
				translates = true
				break
			}
		}
		if translates {
			listed = append(listed, lt)
		}
		if hosted {
			host = append(host, lt)
		}
	}
	if len(listed) == 0 {
		listed = host
	}
	if len(listed) == 0 {
		return nil, false, fmt.Sprintf("The listing holds no asset of %s.", row.Host)
	}
	return listed, false, ""
}

// googleProjectNumbers is every project number the listing declares beside
// its project id, read off the project's own asset: its name carries the
// id, and its project field the number.
func googleProjectNumbers(v *adoption.IndexVersion) map[string]string {
	out := map[string]string{}
	if v == nil {
		return out
	}
	// The listing's scope names both when the lister read them.
	var scope struct {
		ProjectID     string `json:"projectId"`
		ProjectNumber string `json:"projectNumber"`
	}
	if json.Unmarshal(v.Stamp.Scope, &scope) == nil && scope.ProjectID != "" && scope.ProjectNumber != "" {
		out[scope.ProjectNumber] = scope.ProjectID
	}
	for _, n := range v.Nodes {
		attrs := n.Attrs
		if attrs == nil {
			continue
		}
		extra, _ := attrs["additionalAttributes"].(map[string]any)
		id, _ := extra["projectId"].(string)
		project, _ := attrs["project"].(string)
		number, ok := strings.CutPrefix(project, "projects/")
		if id == "" || !ok || number == "" || n.NativeID != "//cloudresourcemanager.googleapis.com/projects/"+id {
			continue
		}
		out[number] = id
	}
	return out
}

// unaliasScope is id with every projects/<alias> segment spelled with the
// scope id it stands for.
func unaliasScope(id string, aliases map[string]string) string {
	if len(aliases) == 0 {
		return id
	}
	parts := strings.Split(id, "/")
	for i := 1; i < len(parts); i++ {
		if parts[i-1] != "projects" {
			continue
		}
		if to, ok := aliases[parts[i]]; ok {
			parts[i] = to
		}
	}
	return strings.Join(parts, "/")
}

// googleJoinID is the listed types of the assets whose names are id, for a
// type with no Asset row: a service account's asset is named by the same
// path its import id is.
func googleJoinID(pg *pairing, id string) ([]string, string) {
	var listed []string
	for _, lt := range pg.listedTypes() {
		for _, n := range pg.byListed[lt] {
			rest, ok := strings.CutPrefix(n.NativeID, "//")
			if !ok {
				continue
			}
			if _, path, found := strings.Cut(rest, "/"); found && pg.sameID(path, id) {
				listed = append(listed, lt)
				break
			}
		}
	}
	if len(listed) == 0 {
		return nil, fmt.Sprintf("No listed asset is named %q, its import id, and it has no Cloud Asset row to join it otherwise: a binding in an IAM policy, for one, is not an asset.", id)
	}
	return listed, ""
}

// googleJoinFit is the listed types holding an asset whose name, as st's
// import id, fits: the join [googleJoinID] makes, for an id that renders
// except for a generated part.
func googleJoinFit(pg *pairing, st *pairState, fits func(id string) bool) []string {
	var listed []string
	for _, lt := range pg.listedTypes() {
		for _, n := range pg.byListed[lt] {
			if id, _ := pg.nodeID(n, st.typeName, lt); id != "" && fits(id) {
				listed = append(listed, lt)
				break
			}
		}
	}
	return listed
}

// managedRefTypes is the managed resource types st's block refers to,
// sorted: the parents a child's configuration names.
func managedRefTypes(st *pairState) []string {
	if st.d.Resource == nil || st.d.Resource.Config == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, trav := range bodyTraversals(st.d.Resource.Config) {
		ref, diags := addrs.ParseRef(trav)
		if diags.HasErrors() {
			continue
		}
		var res addrs.Resource
		switch subj := ref.Subject.(type) {
		case addrs.Resource:
			res = subj
		case addrs.ResourceInstance:
			res = subj.Resource
		default:
			continue
		}
		if res.Mode == addrs.ManagedResourceMode && !seen[res.Type] {
			seen[res.Type] = true
			out = append(out, res.Type)
		}
	}
	sort.Strings(out)
	return out
}
