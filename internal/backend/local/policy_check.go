// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package local

import (
	"context"
	"os"

	"github.com/intentius/choudoufu/internal/backend"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// askPolicyCheck consults [backend.Operation.PolicyCheck], if the caller set
// one, about a finished plan (GitHub issue #2478). It returns the check's
// diagnostics and whether the operation must stop.
//
// A plan that errored is not evaluated: the operation fails on its own
// errors, and a policy verdict on a partial plan would mean nothing. The
// check runs under a context that is cancelled when the operation is asked
// to stop, gracefully or not, so an interrupt ends it while the state lock
// is still held.
//
// When there is no check this is a nil check and nothing else, which is
// every run that did not pass a policy flag.
func askPolicyCheck(stopCtx, cancelCtx context.Context, op *backend.Operation, plan *plans.Plan, config *configs.Config, schemas *tofu.Schemas, planErrored bool) (tfdiags.Diagnostics, bool) {
	if op.PolicyCheck == nil || plan == nil || plan.Errored || planErrored {
		return nil, false
	}
	ctx, cancel := context.WithCancel(stopCtx)
	defer cancel()
	stop := context.AfterFunc(cancelCtx, cancel)
	defer stop()
	diags := op.PolicyCheck(ctx, plan, config, schemas)
	return diags, diags.HasErrors()
}

// applyPolicyCheck is opApply's use of [askPolicyCheck], shared by its two
// branches. A refusal is reported with diags, the diagnostics opApply has
// gathered so far, and ends the operation; warnings are shown at once, ahead
// of the prompt and the apply, as the plan guard's are.
func applyPolicyCheck(stopCtx, cancelCtx context.Context, op *backend.Operation, runningOp *backend.RunningOperation, plan *plans.Plan, config *configs.Config, schemas *tofu.Schemas, diags tfdiags.Diagnostics) bool {
	policyDiags, refused := askPolicyCheck(stopCtx, cancelCtx, op, plan, config, schemas, diags.HasErrors())
	if refused {
		op.ReportResult(runningOp, diags.Append(policyDiags))
		return true
	}
	if len(policyDiags) > 0 {
		op.View.Diagnostics(policyDiags)
	}
	return false
}

// removeRefusedPlanFile removes what is at path when it is a plan file this
// plan would have replaced, so that a plan the policy check refused leaves
// no plan file behind, not even an older one an apply could still take. A
// directory, or nothing at all, is left alone.
func removeRefusedPlanFile(path string) {
	if path == "" {
		return
	}
	if info, err := os.Lstat(path); err == nil && !info.IsDir() {
		_ = os.Remove(path)
	}
}
