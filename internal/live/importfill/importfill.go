// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package importfill sets, on an imported object, the arguments its
// provider's import cannot carry, when the imported value shows them.
//
// hashicorp/random imports random_password and random_string by the value
// alone. Every other argument comes back at its schema default, whatever
// the configuration says, and every one of them forces a replacement on
// change. A configuration with special = false then plans to replace the
// value it just imported, and the import needs a lifecycle ignore_changes
// edit to hold. The value itself shows what the arguments were: a password
// with no special character in it was made with special = false or happens
// to have none, and either way the configuration's special = false
// describes it. Fill takes the configuration's argument whenever the value
// fits it, so the import holds with no edit.
//
// What each argument says about the value is data: [fills]. An argument
// with no row is left as the import set it, and an argument the value does
// not fit is left too, so the plan shows the change it would make.
package importfill

import (
	"strings"
	"unicode"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
)

// Config answers one argument of the configuration: its value, or ok false
// when the configuration does not set it or it is not known.
type Config func(name string) (cty.Value, bool)

// fill is one argument the import cannot carry.
type fill struct {
	// fits reports whether value, the imported object's value attribute,
	// fits the configuration's argument v. obj is the imported object and
	// cfg the configuration, for an argument whose meaning reads another.
	fits func(value string, v cty.Value, obj cty.Value, cfg Config) bool
	// also is an argument that must take the same value: a deprecated
	// alias the provider keeps equal.
	also string
}

// row is one type's fills, and the attribute that holds its value.
type row struct {
	value string
	args  map[string]fill
}

// stringArgs is random_password's and random_string's arguments: their
// import sets the value and length, and every other argument to its
// default (provider 3.7.2, resource_password.go and resource_string.go
// ImportState).
var stringArgs = map[string]fill{
	"length":           {fits: lengthIs},
	"special":          {fits: classOff(isSpecial)},
	"upper":            {fits: classOff(isUpper)},
	"lower":            {fits: classOff(isLower)},
	"numeric":          {fits: classOff(isDigit), also: "number"},
	"number":           {fits: classOff(isDigit), also: "numeric"},
	"min_special":      {fits: atLeast(isSpecialRune)},
	"min_upper":        {fits: atLeast(unicode.IsUpper)},
	"min_lower":        {fits: atLeast(unicode.IsLower)},
	"min_numeric":      {fits: atLeast(unicode.IsDigit)},
	"override_special": {fits: specialsWithin},
	"keepers":          {fits: anyValue},
}

// fills is hashicorp/random's own statement of what its imports carry,
// keyed by type. A keepers map is the configuration's record of what last
// caused a new value; no import carries it and no value shows it, so the
// configuration's is taken.
var fills = map[string]row{
	"random_password": {value: "result", args: stringArgs},
	"random_string":   {value: "result", args: stringArgs},
	"random_id":       {value: "b64_url", args: map[string]fill{"keepers": {fits: anyValue}}},
	"random_uuid":     {value: "result", args: map[string]fill{"keepers": {fits: anyValue}}},
}

// Has reports whether typeName has arguments its import cannot carry.
func Has(typeName string) bool {
	_, ok := fills[typeName]
	return ok
}

// Fill is obj with each argument of typeName that its import cannot carry
// set to the configuration's value, where the configuration sets it, it
// differs, and obj's value fits it. Every other attribute is as obj has
// it. obj is returned unchanged when typeName has no row, or obj or its
// value is not a known object.
func Fill(typeName string, obj cty.Value, cfg Config) cty.Value {
	r, ok := fills[typeName]
	if !ok || cfg == nil || obj == cty.NilVal || obj.IsNull() || !obj.IsWhollyKnown() || !obj.Type().IsObjectType() {
		return obj
	}
	if !obj.Type().HasAttribute(r.value) {
		return obj
	}
	rv, _ := obj.GetAttr(r.value).Unmark()
	if rv.IsNull() || !rv.IsKnown() || rv.Type() != cty.String {
		return obj
	}
	value := rv.AsString()

	if obj.IsMarked() {
		return obj
	}
	attrs := obj.AsValueMap()
	set := map[string]cty.Value{}
	for name, f := range r.args {
		if !obj.Type().HasAttribute(name) {
			continue
		}
		v, ok := cfg(name)
		if !ok || v == cty.NilVal || v.IsNull() || !v.IsWhollyKnown() {
			continue
		}
		v, _ = v.UnmarkDeep()
		cur, _ := attrs[name].UnmarkDeep()
		if cur.Type().Equals(v.Type()) && cur.RawEquals(v) {
			continue
		}
		if !f.fits(value, v, obj, cfg) {
			continue
		}
		set[name] = v
		if f.also != "" && obj.Type().HasAttribute(f.also) {
			if _, given := cfg(f.also); !given {
				set[f.also] = v
			}
		}
	}
	if len(set) == 0 {
		return obj
	}
	for name, v := range set {
		ty := obj.Type().AttributeType(name)
		if !v.Type().Equals(ty) {
			conv, err := convert.Convert(v, ty)
			if err != nil {
				return obj
			}
			v = conv
		}
		attrs[name] = v
	}
	return cty.ObjectVal(attrs)
}

func lengthIs(value string, v cty.Value, _ cty.Value, _ Config) bool {
	if v.IsMarked() || v.Type() != cty.Number {
		return false
	}
	n, acc := v.AsBigFloat().Int64()
	return acc == 0 && n == int64(len([]rune(value)))
}

// classOff is an on/off argument for one class of character: false fits a
// value with none of it. true is the default the import already set.
func classOff(in func(rune, string) bool) func(string, cty.Value, cty.Value, Config) bool {
	return func(value string, v cty.Value, _ cty.Value, cfg Config) bool {
		if v.IsMarked() || v.Type() != cty.Bool || v.True() {
			return false
		}
		specials := overrideSpecial(cfg)
		for _, r := range value {
			if in(r, specials) {
				return false
			}
		}
		return true
	}
}

// atLeast is a minimum count of one class of character.
func atLeast(in func(rune) bool) func(string, cty.Value, cty.Value, Config) bool {
	return func(value string, v cty.Value, _ cty.Value, _ Config) bool {
		if v.IsMarked() || v.Type() != cty.Number {
			return false
		}
		want, acc := v.AsBigFloat().Int64()
		if acc != 0 {
			return false
		}
		var n int64
		for _, r := range value {
			if in(r) {
				n++
			}
		}
		return n >= want
	}
}

// specialsWithin is override_special: every special character in the
// value is one of the set.
func specialsWithin(value string, v cty.Value, _ cty.Value, _ Config) bool {
	if v.IsMarked() || v.Type() != cty.String {
		return false
	}
	set := v.AsString()
	for _, r := range value {
		if !isAlnum(r) && !strings.ContainsRune(set, r) {
			return false
		}
	}
	return true
}

func anyValue(string, cty.Value, cty.Value, Config) bool { return true }

// defaultSpecials is the provider's special set when override_special is
// not given.
const defaultSpecials = "!@#$%&*()-_=+[]{}<>:?"

func overrideSpecial(cfg Config) string {
	if cfg != nil {
		if v, ok := cfg("override_special"); ok && !v.IsMarked() && !v.IsNull() && v.IsKnown() && v.Type() == cty.String {
			return v.AsString()
		}
	}
	return defaultSpecials
}

func isAlnum(r rune) bool { return r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) }

func isSpecial(r rune, specials string) bool {
	return !isAlnum(r) || strings.ContainsRune(specials, r)
}

func isSpecialRune(r rune) bool { return !isAlnum(r) }

func isUpper(r rune, _ string) bool { return unicode.IsUpper(r) }
func isLower(r rune, _ string) bool { return unicode.IsLower(r) }
func isDigit(r rune, _ string) bool { return unicode.IsDigit(r) }
