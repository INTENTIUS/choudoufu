// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/apparentlymart/go-versions/versions"
	"github.com/apparentlymart/go-versions/versions/constraints"
	"github.com/hashicorp/hcl/v2/ext/tryfunc"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	ctyyaml "github.com/zclconf/go-cty-yaml"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"

	"github.com/intentius/choudoufu/internal/lang/funcs"
)

// The functions a policy may call, from the functions reference
// (https://developer.hashicorp.com/terraform/policy/reference/functions).
// Every name there is either in supportedFunctions or in refusedFunctions.
const (
	fnGetResources  = "core::getresources"
	fnGetDataSource = "core::getdatasource"
	fnLength        = "core::length"
)

// getDataSourceRefused is why core::getdatasource is refused in a file read
// without -policy-data-sources (GitHub issue #2497).
const getDataSourceRefused = "it asks a provider to read a data source, which reaches the cloud with the run's credentials. " +
	"choudoufu plan and apply run it when given -policy-data-sources; without that flag, and always in policy-check, which runs no provider, it is refused"

// refusedFunctions are documented functions choudoufu does not run, each
// with the reason a policy that calls one is refused.
var refusedFunctions = map[string]string{
	"core::gethttprequest": "it makes an HTTP request, and choudoufu's policy check reaches no network (the Rego evaluator refuses http.send for the same reason)",
}

// functions returns the functions a policy expression may call, bound to
// the plan for core::getresources.
func functions(pd *planData) map[string]function.Function {
	fs := map[string]function.Function{
		fnGetResources: getResourcesFunc(pd),
		fnLength:       lengthFunc,

		// Terraform policy functions.
		"core::alltrue":            allTrueFunc,
		"core::anytrue":            anyTrueFunc,
		"core::contains_substring": containsSubstringFunc,
		"core::regex_match":        regexMatchFunc,
		"core::semvercmp":          semverCmpFunc,
		"core::semverconstraint":   semverConstraintFunc,
		"core::valuetostring":      valueToStringFunc,

		// Numeric functions.
		"core::abs":      stdlib.AbsoluteFunc,
		"core::ceil":     stdlib.CeilFunc,
		"core::floor":    stdlib.FloorFunc,
		"core::log":      stdlib.LogFunc,
		"core::max":      stdlib.MaxFunc,
		"core::min":      stdlib.MinFunc,
		"core::parseint": stdlib.ParseIntFunc,
		"core::pow":      stdlib.PowFunc,
		"core::signum":   stdlib.SignumFunc,

		// String functions.
		"core::chomp":      stdlib.ChompFunc,
		"core::endswith":   funcs.EndsWithFunc,
		"core::format":     stdlib.FormatFunc,
		"core::formatdate": stdlib.FormatDateFunc,
		"core::indent":     stdlib.IndentFunc,
		"core::join":       stdlib.JoinFunc,
		"core::lower":      stdlib.LowerFunc,
		"core::regex":      stdlib.RegexFunc,
		"core::regexall":   stdlib.RegexAllFunc,
		"core::split":      stdlib.SplitFunc,
		"core::startswith": funcs.StartsWithFunc,
		"core::strrev":     stdlib.ReverseFunc,
		"core::substr":     stdlib.SubstrFunc,
		"core::title":      stdlib.TitleFunc,
		"core::trim":       stdlib.TrimFunc,
		"core::trimprefix": stdlib.TrimPrefixFunc,
		"core::trimspace":  stdlib.TrimSpaceFunc,
		"core::trimsuffix": stdlib.TrimSuffixFunc,
		"core::upper":      stdlib.UpperFunc,

		// Collection functions.
		"core::can":             tryfunc.CanFunc,
		"core::chunklist":       stdlib.ChunklistFunc,
		"core::coalescelist":    stdlib.CoalesceListFunc,
		"core::compact":         stdlib.CompactFunc,
		"core::concat":          stdlib.ConcatFunc,
		"core::contains":        stdlib.ContainsFunc,
		"core::distinct":        stdlib.DistinctFunc,
		"core::element":         stdlib.ElementFunc,
		"core::flatten":         stdlib.FlattenFunc,
		"core::formatlist":      stdlib.FormatListFunc,
		"core::keys":            stdlib.KeysFunc,
		"core::merge":           stdlib.MergeFunc,
		"core::one":             funcs.OneFunc,
		"core::range":           stdlib.RangeFunc,
		"core::reverse":         stdlib.ReverseListFunc,
		"core::setintersection": stdlib.SetIntersectionFunc,
		"core::setproduct":      stdlib.SetProductFunc,
		"core::setsubtract":     stdlib.SetSubtractFunc,
		"core::setunion":        stdlib.SetUnionFunc,
		"core::slice":           stdlib.SliceFunc,
		"core::sort":            stdlib.SortFunc,
		"core::tolist":          funcs.MakeToFunc(cty.List(cty.DynamicPseudoType)),
		"core::toset":           funcs.MakeToFunc(cty.Set(cty.DynamicPseudoType)),
		"core::values":          stdlib.ValuesFunc,
		"core::zipmap":          stdlib.ZipmapFunc,

		// Encoding and decoding functions.
		"core::csvdecode":  stdlib.CSVDecodeFunc,
		"core::jsondecode": stdlib.JSONDecodeFunc,
		"core::jsonencode": stdlib.JSONEncodeFunc,
		"core::yamldecode": ctyyaml.YAMLDecodeFunc,
		"core::yamlencode": ctyyaml.YAMLEncodeFunc,

		// Type conversion and inspection functions.
		"core::issensitive":  funcs.IsSensitiveFunc,
		"core::nonsensitive": funcs.NonsensitiveFunc,
		"core::sensitive":    funcs.SensitiveFunc,
		"core::type":         typeFunc,

		// Terraform-specific functions.
		"core::timeadd":   stdlib.TimeAddFunc,
		"core::timecmp":   funcs.TimeCmpFunc,
		"core::timestamp": funcs.TimestampFunc,
		"core::try":       tryfunc.TryFunc,
	}
	return fs
}

// supportedFunctions is the set of names functions returns, and
// core::getdatasource, which an evaluation adds when it has a
// [DataSourceReader] and parseFile refuses when it has none.
var supportedFunctions = func() map[string]bool {
	out := map[string]bool{fnGetDataSource: true}
	for name := range functions(nil) {
		out[name] = true
	}
	return out
}()

// SupportedFunctions lists, sorted, the functions a policy may call.
func SupportedFunctions() []string {
	out := make([]string, 0, len(supportedFunctions))
	for name := range supportedFunctions {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// RefusedFunctions lists, sorted, the documented functions choudoufu
// refuses by name.
func RefusedFunctions() []string {
	out := make([]string, 0, len(refusedFunctions))
	for name := range refusedFunctions {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// getResourcesFunc returns the managed resource instances of one type that
// exist after the run and match every entry of an optional filter map. A
// filter entry that is itself a map matches when the resource's attribute
// holds at least those keys with those values.
func getResourcesFunc(pd *planData) function.Function {
	return function.New(&function.Spec{
		Params: []function.Parameter{
			{Name: "resource_type", Type: cty.String},
		},
		VarParam: &function.Parameter{
			Name:             "filter",
			Type:             cty.DynamicPseudoType,
			AllowDynamicType: true,
			AllowNull:        true,
		},
		Type: function.StaticReturnType(cty.DynamicPseudoType),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			if len(args) > 2 {
				return cty.NilVal, function.NewArgErrorf(2, "core::getresources takes a resource type and at most one filter")
			}
			typ := args[0].AsString()
			filter := cty.NullVal(cty.DynamicPseudoType)
			if len(args) == 2 {
				filter = args[1]
			}
			if !filter.IsNull() && !(filter.Type().IsObjectType() || filter.Type().IsMapType()) {
				return cty.NilVal, function.NewArgErrorf(1, "the filter must be a map of attribute names to values")
			}
			var out []cty.Value
			for _, res := range pd.byType[typ] {
				if filter.IsNull() {
					out = append(out, res)
					continue
				}
				known, ok := subsetMatch(res, filter)
				if !known {
					// Whether this resource belongs in the result is not
					// known until apply, so the result is not either.
					return cty.DynamicVal, nil
				}
				if ok {
					out = append(out, res)
				}
			}
			if len(out) == 0 {
				return cty.EmptyTupleVal, nil
			}
			return cty.TupleVal(out), nil
		},
	})
}

// subsetMatch reports whether have holds every key of want with an equal
// value, descending into nested maps and objects. known is false when the
// answer depends on a value not known until apply.
func subsetMatch(have, want cty.Value) (known, ok bool) {
	have, _ = have.Unmark()
	want, _ = want.Unmark()
	if !want.IsKnown() || !have.IsKnown() {
		return false, false
	}
	if want.IsNull() {
		return true, have.IsNull()
	}
	if have.IsNull() {
		return true, false
	}
	wt, ht := want.Type(), have.Type()
	if (wt.IsObjectType() || wt.IsMapType()) && (ht.IsObjectType() || ht.IsMapType()) {
		for it := want.ElementIterator(); it.Next(); {
			k, wv := it.Element()
			key := k.AsString()
			var hv cty.Value
			switch {
			case ht.IsObjectType():
				if !ht.HasAttribute(key) {
					return true, false
				}
				hv = have.GetAttr(key)
			default:
				if !have.HasIndex(k).True() {
					return true, false
				}
				hv = have.Index(k)
			}
			known, ok := subsetMatch(hv, wv)
			if !known || !ok {
				return known, ok
			}
		}
		return true, true
	}
	eq, _ := have.UnmarkDeep()
	weq, _ := want.UnmarkDeep()
	res := eq.Equals(weq)
	if !res.IsKnown() {
		return false, false
	}
	return true, res.True()
}

// lengthFunc counts the elements of a list, set, tuple, map or object, or
// the characters of a string.
var lengthFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{
			Name:             "value",
			Type:             cty.DynamicPseudoType,
			AllowDynamicType: true,
			AllowUnknown:     true,
		},
	},
	Type: function.StaticReturnType(cty.Number),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		v := args[0]
		ty := v.Type()
		switch {
		case ty == cty.DynamicPseudoType:
			return cty.UnknownVal(cty.Number), nil
		case ty == cty.String:
			if !v.IsKnown() {
				return cty.UnknownVal(cty.Number), nil
			}
			return stdlib.Strlen(v)
		case ty.IsTupleType():
			return cty.NumberIntVal(int64(ty.Length())), nil
		case ty.IsObjectType():
			return cty.NumberIntVal(int64(len(ty.AttributeTypes()))), nil
		case ty.IsListType() || ty.IsSetType() || ty.IsMapType():
			return v.Length(), nil
		default:
			return cty.NilVal, fmt.Errorf("core::length needs a list, map, set, tuple, object or string, not %s", ty.FriendlyName())
		}
	},
})

// boolElements returns the elements of a list, set or tuple of booleans.
func boolElements(fn string, v cty.Value) ([]cty.Value, error) {
	ty := v.Type()
	if !(ty.IsListType() || ty.IsSetType() || ty.IsTupleType()) {
		return nil, fmt.Errorf("%s needs a list of booleans, not %s", fn, ty.FriendlyName())
	}
	var out []cty.Value
	for it := v.ElementIterator(); it.Next(); {
		_, ev := it.Element()
		if !ev.IsNull() && ev.IsKnown() && ev.Type() != cty.Bool {
			return nil, fmt.Errorf("%s needs a list of booleans, and an element is %s", fn, ev.Type().FriendlyName())
		}
		out = append(out, ev)
	}
	return out, nil
}

// allTrueFunc is core::alltrue: true when every element is true or the list
// is empty, false when an element is false or null, and an error when an
// element is not a boolean.
var allTrueFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{Name: "list", Type: cty.DynamicPseudoType, AllowDynamicType: true},
	},
	Type: function.StaticReturnType(cty.Bool),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		elems, err := boolElements("core::alltrue", args[0])
		if err != nil {
			return cty.NilVal, err
		}
		unknown := false
		for _, ev := range elems {
			switch {
			case ev.IsNull():
				return cty.False, nil
			case !ev.IsKnown():
				unknown = true
			case ev.False():
				return cty.False, nil
			}
		}
		if unknown {
			return cty.UnknownVal(cty.Bool), nil
		}
		return cty.True, nil
	},
})

// anyTrueFunc is core::anytrue: true when an element is true, unknown when
// none is true and one is unknown, false otherwise. Null elements are
// ignored; an element that is not a boolean is an error.
var anyTrueFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{Name: "list", Type: cty.DynamicPseudoType, AllowDynamicType: true},
	},
	Type: function.StaticReturnType(cty.Bool),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		elems, err := boolElements("core::anytrue", args[0])
		if err != nil {
			return cty.NilVal, err
		}
		unknown := false
		for _, ev := range elems {
			switch {
			case ev.IsNull():
			case !ev.IsKnown():
				unknown = true
			case ev.True():
				return cty.True, nil
			}
		}
		if unknown {
			return cty.UnknownVal(cty.Bool), nil
		}
		return cty.False, nil
	},
})

var containsSubstringFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{Name: "str", Type: cty.String},
		{Name: "substr", Type: cty.String},
	},
	Type: function.StaticReturnType(cty.Bool),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		return cty.BoolVal(strings.Contains(args[0].AsString(), args[1].AsString())), nil
	},
})

// regexMatchFunc is core::regex_match, in Go's regular expression syntax.
// A pattern that does not compile is an error.
var regexMatchFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{Name: "str", Type: cty.String},
		{Name: "pattern", Type: cty.String},
	},
	Type: function.StaticReturnType(cty.Bool),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		re, err := regexp.Compile(args[1].AsString())
		if err != nil {
			return cty.NilVal, function.NewArgErrorf(1, "invalid regular expression: %s", err)
		}
		return cty.BoolVal(re.MatchString(args[0].AsString())), nil
	},
})

// semverPattern is the regular expression semver.org gives for a valid
// semantic version, MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD].
var semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

type semver struct {
	core [3]*big.Int
	pre  []string
}

func parseSemver(s string) (semver, error) {
	m := semverPattern.FindStringSubmatch(s)
	if m == nil {
		return semver{}, fmt.Errorf("%q is not a semantic version (MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD])", s)
	}
	var v semver
	for i := 0; i < 3; i++ {
		v.core[i], _ = new(big.Int).SetString(m[i+1], 10)
	}
	if m[4] != "" {
		v.pre = strings.Split(m[4], ".")
	}
	return v, nil
}

// compareSemver orders two versions by semantic-version precedence: the
// numeric core first, then a version with a pre-release before one without,
// then the pre-release identifiers one by one. Build metadata does not
// count.
func compareSemver(a, b semver) int {
	for i := 0; i < 3; i++ {
		if c := a.core[i].Cmp(b.core[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		x, y := a.pre[i], b.pre[i]
		xn, xNum := new(big.Int).SetString(x, 10)
		yn, yNum := new(big.Int).SetString(y, 10)
		switch {
		case xNum && yNum:
			if c := xn.Cmp(yn); c != 0 {
				return c
			}
		case xNum:
			return -1
		case yNum:
			return 1
		default:
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(a.pre) < len(b.pre):
		return -1
	case len(a.pre) > len(b.pre):
		return 1
	}
	return 0
}

var semverCmpFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{Name: "version_a", Type: cty.String},
		{Name: "version_b", Type: cty.String},
	},
	Type: function.StaticReturnType(cty.Number),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		a, err := parseSemver(args[0].AsString())
		if err != nil {
			return cty.NilVal, function.NewArgError(0, err)
		}
		b, err := parseSemver(args[1].AsString())
		if err != nil {
			return cty.NilVal, function.NewArgError(1, err)
		}
		return cty.NumberIntVal(int64(compareSemver(a, b))), nil
	},
})

// semverConstraintFunc is core::semverconstraint, with the version
// constraint syntax of the configuration language: comma-separated
// constraints with =, !=, >, >=, <, <= and ~>.
var semverConstraintFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{Name: "version", Type: cty.String},
		{Name: "constraint", Type: cty.String},
	},
	Type: function.StaticReturnType(cty.Bool),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		vs := args[0].AsString()
		if _, err := parseSemver(vs); err != nil {
			return cty.NilVal, function.NewArgError(0, err)
		}
		v, err := versions.ParseVersion(vs)
		if err != nil {
			return cty.NilVal, function.NewArgErrorf(0, "%q is not a version: %s", vs, err)
		}
		spec, err := constraints.ParseRubyStyleMulti(args[1].AsString())
		if err != nil {
			return cty.NilVal, function.NewArgErrorf(1, "%q is not a version constraint: %s", args[1].AsString(), err)
		}
		return cty.BoolVal(versions.MeetingConstraints(spec).Has(v)), nil
	},
})

// valueToStringFunc is core::valuetostring: a primitive as itself, any
// other value as indented JSON, an unknown value as (unknown) and null as
// (null).
var valueToStringFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{
			Name:             "value",
			Type:             cty.DynamicPseudoType,
			AllowDynamicType: true,
			AllowUnknown:     true,
			AllowNull:        true,
		},
	},
	Type: function.StaticReturnType(cty.String),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		s, err := valueToString(args[0])
		if err != nil {
			return cty.NilVal, err
		}
		return cty.StringVal(s), nil
	},
})

const (
	unknownText = "(unknown)"
	nullText    = "(null)"
)

func valueToString(v cty.Value) (string, error) {
	v, _ = v.UnmarkDeep()
	switch {
	case !v.IsKnown():
		return unknownText, nil
	case v.IsNull():
		return nullText, nil
	case v.Type() == cty.String:
		return v.AsString(), nil
	case v.Type() == cty.Number:
		return v.AsBigFloat().Text('f', -1), nil
	case v.Type() == cty.Bool:
		if v.True() {
			return "true", nil
		}
		return "false", nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(jsonable(v)); err != nil {
		return "", fmt.Errorf("core::valuetostring: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// jsonable turns a value into something encoding/json writes as the
// value's JSON form, with unknown values, at any depth, as "(unknown)".
func jsonable(v cty.Value) any {
	switch {
	case !v.IsKnown():
		return unknownText
	case v.IsNull():
		return nil
	}
	ty := v.Type()
	switch {
	case ty == cty.String:
		return v.AsString()
	case ty == cty.Number:
		return json.Number(v.AsBigFloat().Text('f', -1))
	case ty == cty.Bool:
		return v.True()
	case ty.IsObjectType() || ty.IsMapType():
		out := map[string]any{}
		for it := v.ElementIterator(); it.Next(); {
			k, ev := it.Element()
			out[k.AsString()] = jsonable(ev)
		}
		return out
	case ty.IsListType() || ty.IsSetType() || ty.IsTupleType():
		out := []any{}
		for it := v.ElementIterator(); it.Next(); {
			_, ev := it.Element()
			out = append(out, jsonable(ev))
		}
		return out
	}
	return ty.FriendlyName()
}

// typeFunc is core::type: the value's type, written as a type constraint
// such as string or object({name=string}).
var typeFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{
			Name:             "value",
			Type:             cty.DynamicPseudoType,
			AllowDynamicType: true,
			AllowUnknown:     true,
			AllowNull:        true,
		},
	},
	Type: function.StaticReturnType(cty.String),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		ty := args[0].Type()
		if ty == cty.DynamicPseudoType {
			return cty.UnknownVal(cty.String), nil
		}
		return cty.StringVal(typeexpr.TypeString(ty)), nil
	},
})
