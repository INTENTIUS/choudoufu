// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package sensitive

import (
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/engine/forkport"
	"github.com/intentius/choudoufu/internal/lang/marks"
)

// TestMarksOnly: an update is sensitivity alone when the objects are equal
// unmarked and sensitive at different paths; the apply then stores the
// planned object without calling the provider.
func TestMarksOnly(t *testing.T) {
	t.Setenv(forkport.AllOff, "")
	t.Setenv(forkport.Switch(Name), "")
	obj := func(secret cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("a"), "secret": secret})
	}
	plain := obj(cty.StringVal("example-value"))
	marked := obj(cty.StringVal("example-value").Mark(marks.Sensitive))
	other := obj(cty.StringVal("other-value").Mark(marks.Sensitive))
	unknown := obj(cty.UnknownVal(cty.String).Mark(marks.Sensitive))
	null := cty.NullVal(plain.Type())

	for name, tc := range map[string]struct {
		before, after cty.Value
		want          bool
	}{
		"newly sensitive":          {plain, marked, true},
		"no longer sensitive":      {marked, plain, true},
		"same paths":               {marked, marked, false},
		"value changes too":        {plain, other, false},
		"value unknown":            {plain, unknown, false},
		"create":                   {null, marked, false},
		"delete":                   {marked, null, false},
		"no prior object at all":   {cty.NilVal, marked, false},
		"no planned object at all": {plain, cty.NilVal, false},
	} {
		if got := MarksOnly(tc.before, tc.after); got != tc.want {
			t.Errorf("%s: MarksOnly = %v, want %v", name, got, tc.want)
		}
	}

	// With the port off the apply calls the provider for every update.
	t.Setenv(forkport.Switch(Name), "1")
	if MarksOnly(plain, marked) {
		t.Errorf("port off: MarksOnly = true, want false")
	}
}
