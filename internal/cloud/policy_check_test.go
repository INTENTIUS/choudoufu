// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package cloud

import (
	"context"
	"errors"
	"testing"

	"github.com/intentius/choudoufu/internal/backend"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
)

// GitHub issue #2478: a workspace that runs operations remotely refuses the
// policy flags, since the check runs in this process and the plan is made
// elsewhere.
func TestPolicyCheckRefusedRemotely(t *testing.T) {
	for _, opType := range []backend.OperationType{backend.OperationTypePlan, backend.OperationTypeApply} {
		b, bCleanup := testBackendWithName(t)
		defer bCleanup()

		op, _, done := testOperationPlan(t, "./testdata/plan")
		op.Type = opType
		op.Workspace = testBackendSingleWorkspaceName
		called := false
		op.PolicyCheck = func(context.Context, *plans.Plan, *configs.Config, *tofu.Schemas) tfdiags.Diagnostics {
			called = true
			return nil
		}
		_, err := b.Operation(context.Background(), op)
		done(t)
		if !errors.Is(err, backend.ErrPolicyCheckRemote) {
			t.Fatalf("%s: got %v, want the policy refusal", opType, err)
		}
		if called {
			t.Fatal("the check was called for a remote operation")
		}
	}
}
