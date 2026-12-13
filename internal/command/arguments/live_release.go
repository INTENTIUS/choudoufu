// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package arguments

import (
	"fmt"

	"github.com/intentius/choudoufu/internal/tfdiags"
)

// LiveRelease is the parsed command line of "choudoufu live-release".
type LiveRelease struct {
	// Estate names the estate whose markers and records are removed, for a
	// root that declares none. As on live-import, a root that declares its
	// estate keeps it and a different name is refused.
	Estate string

	// Approve removes what the dry run lists. Without it nothing is written.
	Approve bool

	// JSON prints the report as one JSON document.
	JSON bool

	// Vars is -var and -var-file, read the way a plan in this directory
	// reads them, so the run finds the instances a plan would.
	Vars *Vars
}

// BindLiveRelease registers live-release's options on cli.
func BindLiveRelease(cli *CommandLine) *LiveRelease {
	lr := &LiveRelease{}
	BindView(cli, viewFlagNone)

	var input bool
	cli.StringVar(&lr.Estate, "estate", "", "The estate whose markers and records are removed. Defaults to the estate the live block resolves.").SetDisplay("=name")
	cli.BoolVar(&lr.Approve, "approve", false, "Remove the markers and records the dry run lists.")
	cli.BoolVar(&lr.JSON, "json", false, "Print the report as one JSON document.")
	cli.BoolVar(&input, "input", true, "Accepted and ignored: this command never prompts.").SetDisplay("=false")
	lr.Vars = BindVars(cli)

	var rest []string
	cli.VariadicArg(&rest, "ARGS")
	cli.PreHook(func() tfdiags.Diagnostics {
		var diags tfdiags.Diagnostics
		if len(rest) > 0 {
			diags = diags.Append(tfdiags.Sourceless(tfdiags.Error, "Unexpected argument",
				fmt.Sprintf("live-release takes no positional arguments; it runs in the root it releases. Got %q.", rest[0])))
		}
		return diags
	})
	return lr
}

// ParseLiveRelease processes CLI arguments through [BindLiveRelease].
func ParseLiveRelease(args []string) (*LiveRelease, tfdiags.Diagnostics) {
	cli := new(CommandLine)
	lr := BindLiveRelease(cli)
	closer, diags := cli.parseWithHooks("live-release", args)
	closer()
	return lr, diags
}
