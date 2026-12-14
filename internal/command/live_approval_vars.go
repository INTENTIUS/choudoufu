// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/backend"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// useApprovedPlanVariables gives the apply of a saved plan under a live block
// the root variable values the plan file carries.
//
// Upstream's "apply <planfile>" takes its variables from the file and asks
// for none. Under a live block the file is an approval and this run plans
// again (readApprovedPlan), so that second plan would otherwise collect its
// variables the way a bare apply does, from -var, -var-file, the
// environment and the automatic files, and ask for every required one the
// plan was given on its own command line. Each value the file records is
// added here for a variable this run was given no value for, before
// anything reads the run's variables.
//
// A value this run was given keeps precedence. A different value makes the
// second plan differ from the approved one, and the approval guard refuses
// it, the counterpart of upstream's refusal of a value that differs from
// the plan's.
//
// Ephemeral variables keep upstream's rule: the file records no value for
// them (plans.Plan.EphemeralVariables), so the apply is given them again.
// Sensitive variables are recorded in the file as upstream records them, and
// the configuration marks them sensitive again on the second plan.
func (m *Meta) useApprovedPlanVariables(plan *plans.Plan) tfdiags.Diagnostics {
	var diags tfdiags.Diagnostics
	if plan == nil || len(plan.VariableValues) == 0 {
		return diags
	}
	given, givenDiags := m.collectVariableValues()
	diags = diags.Append(givenDiags)
	if given == nil {
		return diags
	}
	for name, dv := range plan.VariableValues {
		if plan.EphemeralVariables[name] {
			continue
		}
		if _, ok := given[name]; ok {
			continue
		}
		val, err := dv.Decode(cty.DynamicPseudoType)
		if err != nil {
			diags = diags.Append(tfdiags.Sourceless(
				tfdiags.Error,
				"Invalid variable value in plan",
				fmt.Sprintf("Invalid value for variable %q recorded in plan file: %s.", name, err),
			))
			continue
		}
		if val.IsNull() {
			continue
		}
		m.updateInputVariableCache(name, unparsedVariableValuePlan{value: val})
	}
	return diags
}

// unparsedVariableValuePlan is a variable value read from a saved plan file.
// It is already a value, so the parsing mode does not apply to it.
type unparsedVariableValuePlan struct {
	value cty.Value
}

var _ backend.UnparsedVariableValue = unparsedVariableValuePlan{}

func (v unparsedVariableValuePlan) ParseVariableValue(configs.VariableParsingMode) (*tofu.InputValue, tfdiags.Diagnostics) {
	return &tofu.InputValue{Value: v.value, SourceType: tofu.ValueFromPlan}, nil
}
