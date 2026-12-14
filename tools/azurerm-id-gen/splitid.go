// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// Ids a parser splits on "|". Some azurerm resources keep an id that is
// not one ARM id: the parser its importer or IDValidationFunc calls splits
// the id on "|" into a fixed number of parts and builds the id type from
// them, and the resource formats the same parts joined by "|" as the id it
// sets. azurerm_monitor_diagnostic_setting's ParseMonitorDiagnosticId
// splits "{resourceUri}|{name}" and hands the parts to
// NewScopedDiagnosticSettingID, whose own ID() is the ARM form the provider
// never imports; azurerm_role_definition's parse.RoleDefinitionId splits
// "{role definition resource id}|{scope}" into RoleDefinitionID's
// ResourceID and Scope. The id type's segments then describe the parts,
// never the id, and a template read from them alone is an id the provider
// refuses.
//
// Such a row is derived here, from the parser itself, into a composite row
// (the class whose ids are parts joined by "|"), and refused when any of
// the following does not hold:
//
//   - the parser is a function on the importer's path that returns the id
//     type and splits its own input parameter on "|", checking the count of
//     parts against one integer;
//   - every part is used once in building the id type: as an argument of a
//     function returning the id type (a constructor), which stores it in a
//     field named like one of the type's value segments, or as a field of a
//     literal of the id type. A part stored in a field that is a value
//     segment is that segment; at most one part may be stored in a field
//     that is no segment, and that part is the whole id the type's segments
//     describe (RoleDefinitionID's ResourceID);
//   - the resource builds its id with the same join: a fmt.Sprintf in the
//     resource's file, or the id type's own ID(), whose format is as many
//     %s as there are parts joined by "|" and whose arguments read the
//     parts' fields in order.
//
// Each part's components are the components the row already mapped for its
// segment (or all of them, for the whole-id part), so every argument is the
// one the ARM mapping chose and checked.

// splitParser is a parser that splits its input on "|".
type splitParser struct {
	p     *pkg
	f     *ast.File
	fd    *ast.FuncDecl
	parts string // the local holding the split
	n     int
}

// splitParserOf finds the parser on r's validating expression that splits
// its input on "|" and returns the id type src names. Nil when there is
// none, and the reason when one splits but its count is not one integer.
func (l *loader) splitParserOf(r registration, src *idSource) (*splitParser, string) {
	if src == nil || r.Expr == nil {
		return nil, ""
	}
	var found *splitParser
	why := ""
	seen := map[*ast.FuncDecl]bool{}
	var walk func(p *pkg, f *ast.File, n ast.Node, depth int)
	visit := func(p *pkg, f *ast.File, fd *ast.FuncDecl, depth int) {
		if fd == nil || seen[fd] || depth > 4 || found != nil || !l.followable(p.path) {
			return
		}
		seen[fd] = true
		if sp, problem := l.splitsInput(p, f, fd, src); sp != nil || problem != "" {
			found, why = sp, problem
			if sp == nil {
				found = &splitParser{}
			}
			return
		}
		walk(p, f, fd.Body, depth+1)
	}
	walk = func(p *pkg, f *ast.File, n ast.Node, depth int) {
		if n == nil || p == nil {
			return
		}
		ast.Inspect(n, func(n ast.Node) bool {
			if found != nil {
				return false
			}
			switch x := n.(type) {
			case *ast.CallExpr:
				if se, ok := x.Fun.(*ast.SelectorExpr); ok && se.Sel.Name == "None" {
					return false
				}
				if fp, ff, fd := l.funcRef(p, f, x.Fun); fd != nil {
					visit(fp, ff, fd, depth)
				}
			case *ast.SelectorExpr:
				if fp, ff, fd := l.funcRef(p, f, x); fd != nil {
					visit(fp, ff, fd, depth)
				}
			case *ast.Ident:
				if fd := p.funcs[x.Name]; fd != nil {
					visit(p, p.fileOf[fd], fd, depth)
				}
			}
			return true
		})
	}
	walk(r.Pkg, r.File, r.Expr, 0)
	if found != nil && found.fd == nil {
		return nil, why
	}
	return found, why
}

// splitsInput reports whether fd returns the id type src names and splits
// its first parameter on "|", with the count it checks.
func (l *loader) splitsInput(p *pkg, f *ast.File, fd *ast.FuncDecl, src *idSource) (*splitParser, string) {
	if fd.Body == nil || fd.Type.Results == nil || len(fd.Type.Results.List) == 0 || fd.Type.Params == nil || len(fd.Type.Params.List) == 0 || len(fd.Type.Params.List[0].Names) == 0 {
		return nil, ""
	}
	if tp, name := l.typeRef(p, f, fd.Type.Results.List[0].Type); tp == nil || tp.path != src.Package || name != src.TypeName {
		return nil, ""
	}
	input := fd.Type.Params.List[0].Names[0].Name
	parts := ""
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || parts != "" || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
			return true
		}
		call, ok := as.Rhs[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		se, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || se.Sel.Name != "Split" {
			return true
		}
		if pkgID, ok := se.X.(*ast.Ident); !ok || p.imports[f][pkgID.Name] != "strings" {
			return true
		}
		if arg, ok := call.Args[0].(*ast.Ident); !ok || arg.Name != input {
			return true
		}
		if sep, ok := stringLit(call.Args[1]); !ok || sep != "|" {
			return true
		}
		if lhs, ok := as.Lhs[0].(*ast.Ident); ok {
			parts = lhs.Name
		}
		return true
	})
	if parts == "" {
		return nil, ""
	}
	n := -1
	ast.Inspect(fd.Body, func(node ast.Node) bool {
		be, ok := node.(*ast.BinaryExpr)
		if !ok || (be.Op != token.NEQ && be.Op != token.EQL) {
			return true
		}
		call, ok := be.X.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		if fn, ok := call.Fun.(*ast.Ident); !ok || fn.Name != "len" {
			return true
		}
		if id, ok := call.Args[0].(*ast.Ident); !ok || id.Name != parts {
			return true
		}
		lit, ok := be.Y.(*ast.BasicLit)
		if !ok || lit.Kind != token.INT {
			return true
		}
		v, err := strconv.Atoi(lit.Value)
		if err != nil || (n >= 0 && n != v) {
			n = -2
			return false
		}
		n = v
		return true
	})
	if n < 2 {
		return nil, fmt.Sprintf("its parser %s splits its id on | and checks no single count of parts", fd.Name.Name)
	}
	return &splitParser{p: p, f: f, fd: fd, parts: parts, n: n}, ""
}

// partFields is, for each part of sp's split, the field of the id type it
// is stored in, read from the constructor it is handed to or the literal
// it is a field of.
func (l *loader) partFields(sp *splitParser, src *idSource) ([]string, string) {
	fields := make([]string, sp.n)
	index := func(e ast.Expr) int {
		ix, ok := e.(*ast.IndexExpr)
		if !ok {
			return -1
		}
		if id, ok := ix.X.(*ast.Ident); !ok || id.Name != sp.parts {
			return -1
		}
		lit, ok := ix.Index.(*ast.BasicLit)
		if !ok || lit.Kind != token.INT {
			return -1
		}
		v, err := strconv.Atoi(lit.Value)
		if err != nil || v < 0 || v >= sp.n {
			return -1
		}
		return v
	}
	why := ""
	set := func(i int, field string) {
		if why != "" {
			return
		}
		if fields[i] != "" {
			why = fmt.Sprintf("part %d of the split is stored twice", i+1)
			return
		}
		fields[i] = field
	}
	ast.Inspect(sp.fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			fp, _, fd := l.funcRef(sp.p, sp.f, x.Fun)
			if fd == nil || fd.Type.Results == nil || len(fd.Type.Results.List) == 0 {
				return true
			}
			if tp, name := l.typeRef(fp, fp.fileOf[fd], fd.Type.Results.List[0].Type); tp == nil || tp.path != src.Package || name != src.TypeName {
				return true
			}
			var params []string
			for _, fld := range fd.Type.Params.List {
				for _, nm := range fld.Names {
					params = append(params, nm.Name)
				}
			}
			fieldOf, problem := constructorFields(fd)
			for k, a := range x.Args {
				i := index(a)
				if i < 0 {
					continue
				}
				if problem != "" || k >= len(params) || fieldOf[params[k]] == "" {
					why = fmt.Sprintf("part %d of the split is handed to %s, which does not store it in a field", i+1, fd.Name.Name)
					return false
				}
				set(i, fieldOf[params[k]])
			}
		case *ast.CompositeLit:
			if x.Type == nil {
				return true
			}
			if tp, name := l.typeRef(sp.p, sp.f, x.Type); tp == nil || tp.path != src.Package || name != src.TypeName {
				return true
			}
			for _, el := range x.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if i := index(kv.Value); ok && i >= 0 {
					set(i, key.Name)
				}
			}
		}
		return true
	})
	if why != "" {
		return nil, why
	}
	for i, f := range fields {
		if f == "" {
			return nil, fmt.Sprintf("part %d of the split is stored in no field of %s", i+1, src.TypeName)
		}
	}
	return fields, ""
}

// joinsFields reports whether the resource's file, or the id type's own
// ID(), formats fields joined by "|" in this order: the id the resource
// sets.
func (l *loader) joinsFields(r registration, src *idSource, fields []string) (string, bool) {
	want := strings.TrimSuffix(strings.Repeat("%s|", len(fields)), "|")
	match := func(root ast.Node) (string, bool) {
		at := ""
		ast.Inspect(root, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || at != "" {
				return at == ""
			}
			se, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || se.Sel.Name != "Sprintf" || len(call.Args) != len(fields)+1 {
				return true
			}
			format, ok := stringLit(call.Args[0])
			if !ok {
				if id, isIdent := call.Args[0].(*ast.Ident); isIdent {
					format = localString(root, id.Name)
				}
			}
			if format != want {
				return true
			}
			for i, a := range call.Args[1:] {
				if !strings.EqualFold(fieldName(a), fields[i]) {
					return true
				}
			}
			at = l.relPath(l.fset.Position(call.Pos()).Filename) + ":" + strconv.Itoa(l.fset.Position(call.Pos()).Line)
			return false
		})
		return at, at != ""
	}
	if r.File != nil {
		if at, ok := match(r.File); ok {
			return at, true
		}
	}
	if p := l.load(src.Package); p != nil {
		if m := p.method(src.TypeName, "ID"); m != nil && m.Body != nil {
			return match(m.Body)
		}
	}
	return "", false
}

// localString is the string literal a local of n is assigned, or "".
func localString(n ast.Node, name string) string {
	out := ""
	ast.Inspect(n, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range as.Lhs {
			if id, ok := lhs.(*ast.Ident); ok && id.Name == name && i < len(as.Rhs) {
				if s, ok := stringLit(as.Rhs[i]); ok {
					out = s
				}
			}
		}
		return true
	})
	return out
}

// splitID turns e, a row whose components were mapped from src's segments,
// into the composite row of the parts its parser splits, or refuses it.
// ok false means the parser splits nothing and e stands.
func (l *loader) splitID(r registration, src *idSource, e entry) (entry, bool) {
	sp, why := l.splitParserOf(r, src)
	if sp == nil && why == "" {
		return e, false
	}
	refuse := func(why string) (entry, bool) {
		e.Class, e.Reason, e.Detail = classUnmapped, "id split on |: "+why, ""
		e.Components, e.Template = nil, ""
		return e, true
	}
	if why != "" {
		return refuse(why)
	}
	fields, why := l.partFields(sp, src)
	if why != "" {
		return refuse(why)
	}
	at := l.relPath(l.fset.Position(sp.fd.Pos()).Filename) + ":" + strconv.Itoa(l.fset.Position(sp.fd.Pos()).Line)
	built, ok := l.joinsFields(r, src, fields)
	if !ok {
		return refuse(fmt.Sprintf("%s splits it into %s, and neither the resource nor %s.ID() formats those fields joined by |", sp.fd.Name.Name, strings.Join(fields, ", "), src.TypeName))
	}
	info := &compositeInfo{Join: "|", Create: built}
	var comps []component
	var tmpls []string
	whole := false
	for i, field := range fields {
		var part []component
		tmpl := ""
		for _, c := range e.Components {
			if strings.EqualFold(c.Segment, field) {
				part = append(part, c)
			}
		}
		switch {
		case len(part) == 1 && (len(part[0].Attrs) == 1 || part[0].Cloud != ""):
			tmpl = "{" + part[0].Segment + "}"
		case len(part) > 1:
			return refuse(fmt.Sprintf("part %d, field %s, is mapped to %d components", i+1, field, len(part)))
		case len(part) == 1:
			return refuse(fmt.Sprintf("part %d, field %s, reads no single argument", i+1, field))
		case whole:
			return refuse(fmt.Sprintf("parts of fields that name no segment of %s are more than one", src.TypeName))
		default:
			whole = true
			part = e.Components
			tmpl = e.Template
		}
		if i > 0 {
			comps = appendLiteral(comps, "|")
		}
		cp := compositePart{IDType: src.TypeName, Package: src.Package, Template: tmpl, Validator: map[string]string{}}
		for _, c := range part {
			if c.Literal != "" && len(c.Attrs) == 0 && c.Cloud == "" {
				comps = appendLiteral(comps, c.Literal)
				continue
			}
			comps = append(comps, c)
			cp.Arguments = append(cp.Arguments, c.Attrs...)
		}
		if len(cp.Arguments) == 0 {
			return refuse(fmt.Sprintf("part %d, field %s, reads no argument", i+1, field))
		}
		info.Parts = append(info.Parts, cp)
		tmpls = append(tmpls, tmpl)
	}
	e.Class = classComposite
	e.Components = comps
	e.Composite = info
	e.Template = strings.Join(tmpls, "|")
	info.Split = at
	return e, true
}
