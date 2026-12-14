// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bytes"
	"fmt"
	"go/format"
	"reflect"
	"strings"

	"github.com/intentius/choudoufu/internal/live/identity"
)

// ImportIDsGoRel is the generated import-ID tables (INTENTIUS/choudoufu#2139
// items 3 and 7).
const ImportIDsGoRel = "pkg/identity/importids_generated_google.go"

// AssetVerdict is how a labelled type's Cloud Asset Inventory name becomes
// an import ID.
type AssetVerdict string

const (
	// AssetAsIs: the importer accepts the Asset path unchanged.
	AssetAsIs AssetVerdict = "as-is"
	// AssetRewritten: the Asset path's parts go into another form the
	// importer accepts.
	AssetRewritten AssetVerdict = "rewritten"
	// AssetUnknown: the source at the pin does not say, and a hit is
	// refused by name.
	AssetUnknown AssetVerdict = "unknown"
)

// AssetDecision is one labelled type's verdict.
type AssetDecision struct {
	Type    string
	Verdict AssetVerdict
	Row     identity.GoogleAssetImport
	Reason  string
}

// CompositeDecision is one unrowed composite-identity type's import forms,
// or why it has none.
type CompositeDecision struct {
	Type    string
	Labels  bool
	Formats []identity.GoogleImportFormat
	Reason  string
}

// ImportIDCounts are the totals the generated file states.
type ImportIDCounts struct {
	Labelled, AsIs, Rewritten, Unknown           int
	GoogleLabelled, GoogleAsIs, GoogleRewritten  int
	GoogleUnknown                                int
	Documented, GoogleDocumented                 int
	Composite, Composed, CompositeRefused        int
	Unlabelled, UnlabelledRowed                  int
	CompositeLabelled, CompositeLabelledComposed int
}

// sameSource returns the one source every provider serving t states, or
// false when they differ in any way the import tables read.
func sameSource(sources map[string]Source, facts map[string]TypeFacts) (Source, bool) {
	if len(sources) == 0 || len(sources) != len(facts) {
		return Source{}, false
	}
	var first Source
	for i, p := range sortedProviders(sources) {
		s := providerNeutral(sources[p])
		if i == 0 {
			first = s
			continue
		}
		if !reflect.DeepEqual(first, s) {
			return Source{}, false
		}
	}
	return first, true
}

// importCandidates are the forms t's importer accepts, in the order it
// tries them: its ParseImportId regexes, each with the template it parses,
// or, for an importer that is custom code, the forms its documentation
// lists whose every placeholder is an attribute of the type.
func importCandidates(src Source, tfs []TypeFacts) []identity.GoogleImportFormat {
	var out []identity.GoogleImportFormat
	if len(src.ImportFormats) > 0 {
		for _, re := range src.ImportFormats {
			if tmpl, ok := regexToTemplate(re); ok {
				out = append(out, identity.GoogleImportFormat{Template: tmpl, Regex: re})
			}
		}
		return out
	}
	for _, tmpl := range src.DocImportFormats {
		ok := len(placeholders(tmpl)) > 0
		for _, name := range placeholders(tmpl) {
			for _, tf := range tfs {
				if _, has := tf.Attrs[name]; !has {
					ok = false
				}
			}
		}
		if ok {
			out = append(out, identity.GoogleImportFormat{Template: tmpl})
		}
	}
	return out
}

// storedImportForm is the template of the id the provider keeps for an
// imported instance: the one its importer rebuilds when it states one, else
// the one its Create sets.
func storedImportForm(src Source) string {
	if src.ImportIDFormat != "" {
		return src.ImportIDFormat
	}
	return src.IDFormat
}

// placeholdersWithin reports whether tmpl has placeholders and each is one
// of path's.
func placeholdersWithin(tmpl, path string) bool {
	have := map[string]bool{}
	for _, n := range placeholders(path) {
		have[n] = true
	}
	ps := placeholders(tmpl)
	for _, n := range ps {
		if !have[n] {
			return false
		}
	}
	return len(ps) > 0
}

func samePlaceholderSet(a, b string) bool {
	pa, pb := placeholders(a), placeholders(b)
	if len(pa) == 0 || len(pa) != len(pb) {
		return false
	}
	set := map[string]bool{}
	for _, n := range pa {
		set[n] = true
	}
	for _, n := range pb {
		if !set[n] {
			return false
		}
	}
	return true
}

// decideAsset reads one labelled type's Asset name and import forms.
//
// The Asset name is what the type's *_meta.yaml records under
// cai_asset_name_formats, else, for a Magic Modules type, the default
// Magic Modules computes when it records none (api/resource.go's
// GetCaiAssetNameTemplate at the commit that generated the pin):
// "//<api_service_name>/<id format>". A handwritten type with no recorded
// format has no Asset name in the source, and takes the one Google
// documents for its asset type instead ([decideDocumented]).
func decideAsset(t string, sources map[string]Source, facts map[string]TypeFacts, names AssetNames) AssetDecision {
	d := decideAssetForm(t, sources, facts, names)
	if d.Verdict == AssetUnknown {
		return d
	}
	if strings.Contains(d.Row.Import.Template, "{{%") {
		d.Verdict, d.Row = AssetUnknown, identity.GoogleAssetImport{}
		d.Reason = "the import form has a path-escaped part"
		return d
	}
	if d.Row.NumberedProject == "" && strings.Contains(d.Row.Asset, "{{%") {
		// An escaped part is new to the runtime's reading; the page
		// says whether the project segment is a number.
		d.Row.NumberedProject = pageNumbered(names, d.Row.Host, d.Row.Asset)
	}
	return d
}

// listedUnlabelled are types with no labels that get an Asset row from the
// Asset name their provider source states, as a labelled type does, each
// with what it is decided for. A row lets a listing pair a declared block
// with its object; the type carries no marker either way.
var listedUnlabelled = map[string]string{
	"google_logging_metric":                  "a project's log-based metrics are listed as logging.googleapis.com/LogMetric, named by the metric's path-escaped name",
	"google_monitoring_alert_policy":         "a project's alert policies are listed as monitoring.googleapis.com/AlertPolicy, named by the number the API gives each; a listing pairs a block with one on its display name",
	"google_monitoring_notification_channel": "a project's notification channels are listed as monitoring.googleapis.com/NotificationChannel, named by the number the API gives each; a listing pairs a block with one on its display name",
}

// escapedWhole reports whether every path-escaped placeholder of path
// ("{{%name}}") is a whole segment: the runtime reads such a segment and
// unescapes it.
func escapedWhole(path string) bool {
	for _, seg := range strings.Split(path, "/") {
		if strings.Contains(seg, "{{%") {
			m := placeholderRe.FindStringSubmatch(seg)
			if m == nil || m[0] != seg {
				return false
			}
		}
	}
	return true
}

// pageNumbered is the placeholder of asset that Google's page puts the
// project's number against, for a page format under host that lines up
// with asset segment by segment, or "".
func pageNumbered(names AssetNames, host, asset string) string {
	plain := strings.ReplaceAll(asset, "{{%", "{{")
	for _, p := range pagePaths(names, host) {
		ok, number := alignPage(p, plain)
		if !ok || !number {
			continue
		}
		ds, ts := strings.Split(p, "/"), strings.Split(plain, "/")
		for i := range ds {
			if dv := docsVarSegment.FindStringSubmatch(ds[i]); dv != nil && dv[1] == docsProjectNumber {
				if tp := placeholderRe.FindStringSubmatch(ts[i]); tp != nil {
					return tp[2]
				}
			}
		}
	}
	return ""
}

// decideAssetForm is [decideAsset] before the checks on the form it gives.
func decideAssetForm(t string, sources map[string]Source, facts map[string]TypeFacts, names AssetNames) AssetDecision {
	d := AssetDecision{Type: t, Verdict: AssetUnknown}
	src, ok := sameSource(sources, facts)
	if !ok {
		d.Reason = "google and google-beta state different sources for this type, or one states none"
		return d
	}
	var asset string
	switch {
	case len(src.CAINameFormats) == 1:
		asset = src.CAINameFormats[0]
	case len(src.CAINameFormats) > 1:
		d.Reason = "the meta file records several Asset name formats, so a hit's form is not one"
		return d
	case src.Generation == "mmv1" && src.APIService != "" && src.IDFormat != "":
		asset = "//" + src.APIService + "/" + src.IDFormat
	default:
		return decideDocumented(d, src, names)
	}
	rest, ok := strings.CutPrefix(asset, "//")
	host, path, ok2 := strings.Cut(rest, "/")
	if !ok || !ok2 || host == "" || path == "" {
		d.Reason = fmt.Sprintf("the Asset name format %q is not //host/path", asset)
		return d
	}
	if !escapedWhole(path) {
		d.Reason = "the Asset name format has a path-escaped part inside a segment"
		return d
	}
	if len(placeholders(path)) == 0 {
		d.Reason = "the Asset name format names no part of the object"
		return d
	}
	d.Row = identity.GoogleAssetImport{Host: host, Asset: path}

	var tfs []TypeFacts
	for _, p := range sortedKeys(facts) {
		tfs = append(tfs, facts[p])
	}
	cands := importCandidates(src, tfs)
	if ns := src.ImportNameSet; ns != nil && path == "{{"+ns.Attr+"}}" {
		// The attribute the Asset name is made of holds the template the
		// importer expands into it, so an import form spelled
		// "{{name}}" is the short name its regex captures, not this
		// value: vertex_ai_tensorboard's "^(?P<name>[^/]+)$" rejects
		// every full name its Asset hit carries.
		if fd, ok := decideFullName(d, src, host, path, names); ok {
			if fd.Verdict == AssetUnknown {
				fd.Row = identity.GoogleAssetImport{}
			}
			return fd
		}
	}
	for _, c := range cands {
		if c.Template == path {
			d.Verdict, d.Row.Import = AssetAsIs, c
			if src.NameCollection != "" && path == src.IDFormat {
				// An import form "{{name}}" matches the bare Asset name
				// textually and says nothing of its shape. The Create's
				// collection does, and the page must document a name
				// that shape has ([decideCollection]).
				return decideCollection(d, src, host, path, names)
			}
			return d
		}
	}
	// The importer accepts several forms and the provider stores one of
	// them as the instance's id (the id its Create sets, or the one its
	// importer rebuilds). When that form is among the candidates and the
	// Asset name carries every part it is filled with, it is the form the
	// row renders: an id in another accepted spelling imports, then reads
	// as a different id than the one stock's state holds.
	if stored := storedImportForm(src); stored != "" {
		for _, c := range cands {
			if c.Template == stored && placeholdersWithin(c.Template, path) {
				d.Verdict, d.Row.Import = AssetRewritten, c
				return d
			}
		}
	}
	for _, c := range cands {
		if samePlaceholderSet(c.Template, path) {
			d.Verdict, d.Row.Import = AssetRewritten, c
			return d
		}
	}
	if fd, ok := decideFullName(d, src, host, path, names); ok {
		if fd.Verdict == AssetUnknown {
			fd.Row = identity.GoogleAssetImport{}
		}
		return fd
	}
	d.Row = identity.GoogleAssetImport{}
	if len(cands) == 0 {
		d.Reason = "the provider source states no import format for this type"
	} else {
		d.Reason = fmt.Sprintf("no import format carries exactly the parts of the Asset name %q", path)
	}
	return d
}

// decideComposite reads the import forms of an unrowed type whose identity
// schema requires two or more attributes, whose record carries only those
// components: each form whose parts are all identity attributes and include
// every required one.
func decideComposite(t string, labels bool, sources map[string]Source, facts map[string]TypeFacts) (CompositeDecision, bool) {
	var identityAttrs map[string]string
	for _, p := range sortedKeys(facts) {
		id := facts[p].Identity
		if identityAttrs == nil {
			identityAttrs = id
		} else if !reflect.DeepEqual(identityAttrs, id) {
			return CompositeDecision{Type: t, Labels: labels, Reason: "google and google-beta serve different identity schemas"}, requiredCount(identityAttrs) >= 2
		}
	}
	if requiredCount(identityAttrs) < 2 {
		return CompositeDecision{}, false
	}
	d := CompositeDecision{Type: t, Labels: labels}
	src, ok := sameSource(sources, facts)
	if !ok {
		d.Reason = "google and google-beta state different sources for this type, or one states none"
		return d, true
	}
	var tfs []TypeFacts
	for _, p := range sortedKeys(facts) {
		tfs = append(tfs, facts[p])
	}
	for _, c := range importCandidates(src, tfs) {
		ok := true
		have := map[string]bool{}
		for _, name := range placeholders(c.Template) {
			have[name] = true
			if _, isID := identityAttrs[name]; !isID {
				ok = false
			}
		}
		for name, flag := range identityAttrs {
			if flag == "R" && !have[name] {
				ok = false
			}
		}
		if ok && !strings.Contains(c.Template, "{{%") {
			d.Formats = append(d.Formats, c)
		}
	}
	if len(d.Formats) == 0 {
		switch {
		case src.Kind != "resource":
			d.Reason = "an IAM type's import ID is space-separated words, not a form its identity parts fill"
		case len(src.ImportFormats) == 0 && len(src.DocImportFormats) == 0:
			d.Reason = "the provider source states no import format for this type"
		default:
			d.Reason = "no import format is made of the identity schema's attributes"
		}
	}
	return d, true
}

func requiredCount(id map[string]string) int {
	n := 0
	for _, f := range id {
		if f == "R" {
			n++
		}
	}
	return n
}

// deriveImportIDs runs both decisions over every type.
func deriveImportIDs(ev Evidence, names AssetNames, byType map[string]map[string]TypeFacts, decisions []Decision) ([]AssetDecision, []CompositeDecision, ImportIDCounts, error) {
	var assets []AssetDecision
	var composites []CompositeDecision
	var c ImportIDCounts
	undocumented := map[string]Source{}
	for _, d := range decisions {
		inGoogle := containsStr(d.Providers, ProviderGoogle)
		_, mapped := documentedAssets[d.Type]
		_, listed := listedUnlabelled[d.Type]
		if (mapped || listed) && !d.Labels {
			// A type with no labels whose objects the inventory lists:
			// under an asset type the page documents ([documentedAsset]),
			// or by the Asset name its source states ([listedUnlabelled]).
			if src, ok := sameSource(ev.Types[d.Type], byType[d.Type]); ok && mapped && len(src.CAINameFormats) == 0 {
				undocumented[d.Type] = src
			}
			a := decideAsset(d.Type, ev.Types[d.Type], byType[d.Type], names)
			assets = append(assets, a)
			c.Unlabelled++
			if a.Verdict != AssetUnknown {
				c.UnlabelledRowed++
			}
		}
		if d.Labels {
			if src, ok := sameSource(ev.Types[d.Type], byType[d.Type]); ok && len(src.CAINameFormats) == 0 && (src.Generation != "mmv1" || src.APIService == "" || src.IDFormat == "") {
				undocumented[d.Type] = src
			}
			a := decideAsset(d.Type, ev.Types[d.Type], byType[d.Type], names)
			assets = append(assets, a)
			c.Labelled++
			if inGoogle {
				c.GoogleLabelled++
			}
			if a.Row.Documented {
				c.Documented++
				if inGoogle {
					c.GoogleDocumented++
				}
			}
			switch a.Verdict {
			case AssetAsIs:
				c.AsIs++
				if inGoogle {
					c.GoogleAsIs++
				}
			case AssetRewritten:
				c.Rewritten++
				if inGoogle {
					c.GoogleRewritten++
				}
			default:
				c.Unknown++
				if inGoogle {
					c.GoogleUnknown++
				}
			}
		}
		if d.Verdict != VerdictUnrowed {
			continue
		}
		cd, ok := decideComposite(d.Type, d.Labels, ev.Types[d.Type], byType[d.Type])
		if !ok {
			continue
		}
		composites = append(composites, cd)
		c.Composite++
		if d.Labels {
			c.CompositeLabelled++
		}
		if len(cd.Formats) > 0 {
			c.Composed++
			if d.Labels {
				c.CompositeLabelledComposed++
			}
		} else {
			c.CompositeRefused++
		}
	}
	if err := checkDocumentedAssets(undocumented, names); err != nil {
		return nil, nil, ImportIDCounts{}, err
	}
	return assets, composites, c, nil
}

// unrowedHosts is the service host each resource type with no
// [GoogleAssetImports] row names as its api_service, when every provider
// serving it names the same one: where a listing holds the type's objects,
// for a pairing report to say so ([identity.GoogleUnrowedHosts]).
func unrowedHosts(ev Evidence, assets []AssetDecision) map[string]string {
	rowed := map[string]bool{}
	for _, a := range assets {
		if a.Verdict != AssetUnknown {
			rowed[a.Type] = true
		}
	}
	out := map[string]string{}
	for t, byProv := range ev.Types {
		if rowed[t] {
			continue
		}
		host := ""
		for _, p := range sortedProviders(byProv) {
			s := byProv[p]
			if s.Kind != "resource" || s.APIService == "" || (host != "" && s.APIService != host) {
				host = ""
				break
			}
			host = s.APIService
		}
		if host != "" {
			out[t] = host
		}
	}
	return out
}

func renderImportIDs(assets []AssetDecision, composites []CompositeDecision, c ImportIDCounts, names AssetNames, hosts map[string]string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(`// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Code generated by tools/gcp-row-gen. DO NOT EDIT.

package identity

`)
	fmt.Fprintf(&b, `// GoogleAssetImports says, for each labelled hashicorp/google and
// google-beta %s type whose import form the provider source at the pin
// states, how a Cloud Asset Inventory hit's name becomes an import ID
// (INTENTIUS/choudoufu#2139 item 7). Of %d labelled types (%d served by
// hashicorp/google), %d take the Asset path as it is (%d), %d take it
// rewritten into another accepted form (%d), and %d are unknown (%d) and
// have no row: a hit of one is refused by name, never imported with a
// guessed ID.
//
// The provider source states no Asset name for a handwritten type, and
// %d rows (%d) take the name Google documents for the type's asset type
// instead, marked Documented. The page is
// %s
// (last updated %s), read into %s.
// It also gives rows to %d of %d types with no labels whose objects the
// inventory lists all the same.
var GoogleAssetImports = map[string]GoogleAssetImport{
`, ProviderVersion, c.Labelled, c.GoogleLabelled, c.AsIs, c.GoogleAsIs, c.Rewritten, c.GoogleRewritten, c.Unknown, c.GoogleUnknown,
		c.Documented, c.GoogleDocumented, names.Source, names.LastUpdated, AssetNamesJSONRel, c.UnlabelledRowed, c.Unlabelled)
	for _, a := range assets {
		if a.Verdict == AssetUnknown {
			continue
		}
		documented := ""
		if a.Row.Documented {
			documented = ", Documented: true"
		}
		if a.Row.NumberedProject != "" {
			documented += fmt.Sprintf(", NumberedProject: %q", a.Row.NumberedProject)
		}
		fmt.Fprintf(&b, "\t%q: {Host: %q, Asset: %q, Import: GoogleImportFormat%s%s},\n", a.Type, a.Row.Host, a.Row.Asset, renderFormat(a.Row.Import), documented)
	}
	b.WriteString("}\n\n")

	b.WriteString("// GoogleAssetUnknown is every labelled or page-mapped type with no\n// [GoogleAssetImports] row, and why neither the source at the pin nor\n// Google's asset names page gives one.\n")
	b.WriteString("var GoogleAssetUnknown = map[string]string{\n")
	for _, a := range assets {
		if a.Verdict == AssetUnknown {
			fmt.Fprintf(&b, "\t%q: %q,\n", a.Type, a.Reason)
		}
	}
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, `// GoogleCompositeImports are the import forms of each google type with no
// [GoogleTable] row whose identity schema requires two or more attributes
// (INTENTIUS/choudoufu#2139 item 3). Its record holds those attributes as
// Components and no import ID, and the record leg composes one from the
// first form whose every part the record carries. Of %d such types (%d
// labelled), %d compose (%d labelled) and %d are refused by name
// ([GoogleCompositeRefused]).
var GoogleCompositeImports = map[string][]GoogleImportFormat{
`, c.Composite, c.CompositeLabelled, c.Composed, c.CompositeLabelledComposed, c.CompositeRefused)
	for _, cd := range composites {
		if len(cd.Formats) == 0 {
			continue
		}
		var fs []string
		for _, f := range cd.Formats {
			fs = append(fs, renderFormat(f))
		}
		fmt.Fprintf(&b, "\t%q: {%s},\n", cd.Type, strings.Join(fs, ", "))
	}
	b.WriteString("}\n\n")

	b.WriteString("// GoogleCompositeRefused is every such type with no form, and why.\n")
	b.WriteString("var GoogleCompositeRefused = map[string]string{\n")
	for _, cd := range composites {
		if len(cd.Formats) == 0 {
			fmt.Fprintf(&b, "\t%q: %q,\n", cd.Type, cd.Reason)
		}
	}
	b.WriteString("}\n\n")

	b.WriteString("// GoogleImportRefused is every type whose importer a hand ruling reads as\n// leaving the object in a state a run does not adopt, with what pairing\n// tells a person about a block of it: a listing never pairs one.\n")
	b.WriteString("var GoogleImportRefused = map[string]string{\n")
	for _, t := range sortedKeys(importerRulings) {
		if r := importerRulings[t]; r.Refuse != "" {
			fmt.Fprintf(&b, "\t%q: %q,\n", t, r.Pairing)
		}
	}
	b.WriteString("}\n\n")

	b.WriteString("// GoogleUnrowedHosts is the service host of every resource type with no\n// [GoogleAssetImports] row, from its api_service: a listing's objects\n// under that host are the kinds the type's objects would be listed as.\n")
	b.WriteString("var GoogleUnrowedHosts = map[string]string{\n")
	for _, t := range sortedKeys(hosts) {
		fmt.Fprintf(&b, "\t%q: %q,\n", t, hosts[t])
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}

func renderFormat(f identity.GoogleImportFormat) string {
	if f.Regex == "" {
		return fmt.Sprintf("{Template: %q}", f.Template)
	}
	return fmt.Sprintf("{Template: %q, Regex: %q}", f.Template, f.Regex)
}
