// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/staticeval"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// remoteStateType is the data source that reads another root's state.
const remoteStateType = "terraform_remote_state"

// unreadableSuffix ends the error the builtin terraform provider adds to a
// terraform_remote_state read that failed, after the data source's address
// (internal/builtin/providers/tf, ReadDataSource).
const unreadableSuffix = ": Unable to read remote state"

// UnreachableRead is a terraform_remote_state data source whose read failed
// when the root was planned (GitHub issue #2445, the cold-start walk: the
// platform an estate's roots read each other's state through is gone).
type UnreachableRead struct {
	Address string
	File    string
	Line    int
	Backend string
	// Reason is what the read reported, the backend's own errors joined.
	Reason string
}

// planErrors is the error-severity diagnostics of diags, as the plan
// summary prints them: a warning (a deprecated attribute, a value derived
// from one) is not a reason the plan did not run.
func planErrors(diags tfdiags.Diagnostics) []tfdiags.Diagnostic {
	var out []tfdiags.Diagnostic
	for _, d := range diags {
		if d.Severity() == tfdiags.Error {
			out = append(out, d)
		}
	}
	return out
}

func diagText(d tfdiags.Diagnostic) string {
	desc := d.Description()
	if desc.Detail == "" {
		return desc.Summary
	}
	return desc.Summary + ": " + desc.Detail
}

// planFailure is the PlanSummary for a plan that returned errors. When any
// of them is a terraform_remote_state read that failed, the summary carries
// those reads as one condition, each with its file and line and the errors
// its read reported just before it; everything else stays listed. The plan
// is never run with those reads unknown: the root's plan waits for them.
func planFailure(ctx context.Context, config *configs.Config, diags tfdiags.Diagnostics) PlanSummary {
	errs := planErrors(diags)
	if len(errs) == 0 {
		return PlanSummary{Error: "the root could not be planned: the plan returned nothing."}
	}
	var reads []UnreachableRead
	var pending, other []string
	for _, d := range errs {
		text := diagText(d)
		addr, ok := strings.CutSuffix(d.Description().Summary, unreadableSuffix)
		if !ok || d.Description().Detail != "" {
			pending = append(pending, text)
			continue
		}
		r := remoteStateRead(ctx, config, addr)
		// A read's own errors come just before the line the provider adds
		// for it; a diagnostic with a source location is not one of them.
		r.Reason = strings.Join(pending, "; ")
		if r.Reason == "" {
			r.Reason = "the read failed"
		}
		pending = nil
		reads = append(reads, r)
	}
	other = append(other, pending...)
	sort.Slice(reads, func(i, j int) bool { return reads[i].Address < reads[j].Address })
	if len(reads) == 0 {
		return PlanSummary{Error: "the root could not be planned: " + joinProblems(other)}
	}
	return PlanSummary{Error: unreachableLine(reads, other), Unreachable: reads, Other: other}
}

// joinProblems is problems as the plan summary has always printed them.
func joinProblems(problems []string) string {
	if len(problems) == 1 {
		return problems[0]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d problems:\n", len(problems))
	for _, p := range problems {
		b.WriteString("\n- " + p)
	}
	return b.String()
}

// unreachableLine is the condition in one plain line.
func unreachableLine(reads []UnreachableRead, other []string) string {
	parts := make([]string, 0, len(reads))
	for _, r := range reads {
		where := r.Address
		if r.File != "" {
			where = fmt.Sprintf("%s (%s:%d)", r.Address, r.File, r.Line)
		}
		parts = append(parts, where)
	}
	line := fmt.Sprintf("the root's plan cannot run until it can read another root's state: %s could not be read.", strings.Join(parts, ", "))
	if len(other) > 0 {
		line += fmt.Sprintf(" The plan also reported %d other problem(s): %s", len(other), strings.Join(other, "; "))
	}
	return line
}

// remoteStateRead finds the data block addr names, for its file, line and
// backend. A block it cannot find is reported by address alone.
func remoteStateRead(ctx context.Context, config *configs.Config, addr string) UnreachableRead {
	out := UnreachableRead{Address: addr}
	inst, diags := addrs.ParseAbsResourceInstanceStr(addr)
	if diags.HasErrors() || config == nil {
		return out
	}
	cfg := config.Descendent(inst.Module.Module())
	if cfg == nil || cfg.Module == nil {
		return out
	}
	dr, ok := cfg.Module.DataResources[inst.Resource.Resource.String()]
	if !ok || dr.Type != remoteStateType {
		return out
	}
	out.File = dr.DeclRange.Filename
	if cfg.Module.SourceDir != "" {
		if rel, err := filepath.Rel(config.Module.SourceDir, out.File); err == nil && !strings.HasPrefix(rel, "..") {
			out.File = rel
		}
	}
	out.Line = dr.DeclRange.Start.Line
	if backend, ok := staticString(ctx, cfg.Module, dr, "backend"); ok {
		out.Backend = backend
	}
	return out
}

// staticString is a data block's argument as a literal string.
func staticString(ctx context.Context, mod *configs.Module, dr *configs.Resource, name string) (string, bool) {
	v, why := staticeval.Argument(ctx, mod, dr, name)
	return v, why == ""
}

// blockedView is the plan's blocked condition for the -ids and -state
// reports, or nil.
func (s PlanSummary) blockedView() *views.LiveImportIDsPlanBlocked {
	if len(s.Unreachable) == 0 {
		return nil
	}
	out := &views.LiveImportIDsPlanBlocked{Condition: views.LiveImportPlanBlockedRemoteState, Other: nonNil(s.Other)}
	for _, r := range s.Unreachable {
		out.Reads = append(out.Reads, views.LiveImportIDsUnreachableRead{
			Address: r.Address, File: r.File, Line: r.Line, Backend: r.Backend, Reason: r.Reason,
		})
	}
	return out
}
