// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package importfill

import (
	"testing"

	"github.com/zclconf/go-cty/cty"
)

// imported is what hashicorp/random's import of value gives: the value and
// its length, every other argument at its default.
func imported(value string) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"id":               cty.StringVal("none"),
		"result":           cty.StringVal(value),
		"length":           cty.NumberIntVal(int64(len(value))),
		"special":          cty.True,
		"upper":            cty.True,
		"lower":            cty.True,
		"numeric":          cty.True,
		"number":           cty.True,
		"min_special":      cty.NumberIntVal(0),
		"min_upper":        cty.NumberIntVal(0),
		"min_lower":        cty.NumberIntVal(0),
		"min_numeric":      cty.NumberIntVal(0),
		"override_special": cty.NullVal(cty.String),
		"keepers":          cty.NullVal(cty.Map(cty.String)),
	})
}

func config(args map[string]cty.Value) Config {
	return func(name string) (cty.Value, bool) {
		v, ok := args[name]
		return v, ok
	}
}

func TestFill(t *testing.T) {
	tests := map[string]struct {
		value string
		args  map[string]cty.Value
		want  map[string]cty.Value
	}{
		"special false, no special character": {
			value: "aB3dE6gH9jK2",
			args:  map[string]cty.Value{"length": cty.NumberIntVal(12), "special": cty.False},
			want:  map[string]cty.Value{"special": cty.False, "length": cty.NumberIntVal(12)},
		},
		"special false, a special character: left for the plan": {
			value: "aB3dE6gH9j-2",
			args:  map[string]cty.Value{"special": cty.False},
			want:  map[string]cty.Value{"special": cty.True},
		},
		"numeric false sets the alias it keeps equal": {
			value: "abcdEFGH",
			args:  map[string]cty.Value{"numeric": cty.False},
			want:  map[string]cty.Value{"numeric": cty.False, "number": cty.False},
		},
		"upper false with an upper case letter: left": {
			value: "abcD",
			args:  map[string]cty.Value{"upper": cty.False},
			want:  map[string]cty.Value{"upper": cty.True},
		},
		"minimums the value meets, and one it does not": {
			value: "ab12CD",
			args:  map[string]cty.Value{"min_numeric": cty.NumberIntVal(2), "min_upper": cty.NumberIntVal(3)},
			want:  map[string]cty.Value{"min_numeric": cty.NumberIntVal(2), "min_upper": cty.NumberIntVal(0)},
		},
		"override_special the value keeps to": {
			value: "ab_cd!",
			args:  map[string]cty.Value{"override_special": cty.StringVal("_!")},
			want:  map[string]cty.Value{"override_special": cty.StringVal("_!")},
		},
		"override_special the value does not keep to": {
			value: "ab_cd#",
			args:  map[string]cty.Value{"override_special": cty.StringVal("_!")},
			want:  map[string]cty.Value{"override_special": cty.NullVal(cty.String)},
		},
		"a length that is not the value's": {
			value: "abc",
			args:  map[string]cty.Value{"length": cty.NumberIntVal(4)},
			want:  map[string]cty.Value{"length": cty.NumberIntVal(3)},
		},
		"keepers are the configuration's": {
			value: "abc",
			args:  map[string]cty.Value{"keepers": cty.MapVal(map[string]cty.Value{"k": cty.StringVal("v")})},
			want:  map[string]cty.Value{"keepers": cty.MapVal(map[string]cty.Value{"k": cty.StringVal("v")})},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := Fill("random_password", imported(tc.value), config(tc.args))
			for attr, want := range tc.want {
				if g := got.GetAttr(attr); !g.RawEquals(want) {
					t.Errorf("%s = %#v, want %#v", attr, g, want)
				}
			}
			if !got.GetAttr("result").RawEquals(cty.StringVal(tc.value)) {
				t.Errorf("result changed")
			}
		})
	}
}

func TestFill_typeWithNoRowIsUnchanged(t *testing.T) {
	obj := imported("abc")
	if got := Fill("random_pet", obj, config(map[string]cty.Value{"special": cty.False})); !got.RawEquals(obj) {
		t.Errorf("random_pet changed: %#v", got)
	}
	if Has("random_pet") || !Has("random_password") || !Has("random_string") {
		t.Errorf("Has is wrong")
	}
}

func TestFill_markedValueIsLeft(t *testing.T) {
	// A value that is not wholly known is returned as it is.
	obj := cty.ObjectVal(map[string]cty.Value{"result": cty.UnknownVal(cty.String), "special": cty.True})
	if got := Fill("random_password", obj, config(map[string]cty.Value{"special": cty.False})); !got.RawEquals(obj) {
		t.Errorf("unknown value changed: %#v", got)
	}
}
