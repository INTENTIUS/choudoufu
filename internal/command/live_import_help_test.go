// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"
	"testing"
)

// GitHub issue #1396's first half. live-import migrates a Kubernetes estate
// as well as an AWS one, and its help described only AWS: two markers on
// every resource, a tags argument as the only carrier, and tagging APIs as
// the only thing -parallelism bounds. An operator reading it would conclude
// that no Kubernetes resource can carry a marker at all, which three
// shipped carriers contradict (#1073, #1109).
//
// This pins what the help has to say about the second substrate, and - the
// half that matters more - the three AWS-only sentences it must not go back
// to saying. A test that only looked for the new words would pass with the
// old claims still sitting beside them.
func TestLiveImportHelpDescribesBothSubstrates(t *testing.T) {
	help := (&LiveImportCommand{}).Help()

	for _, want := range []string{
		// The Kubernetes marker is one label, with the address in an
		// annotation (#1639).
		"one label, tofu-estate, and the address in the\n  choudoufu.intentius.io/tofu-address annotation",
		// Where a typed kubernetes_* resource carries it (#1073), and how
		// a kubernetes_manifest gets it (#1109).
		"metadata.labels",
		"kubernetes_manifest",
		"merge patch",
		// -parallelism bounds API server writes too, not tagging calls
		// alone.
		"API server push back",
		// The label-value cap, which is the second defect's user-facing
		// half: an estate name may be longer than a label value.
		"capped at 63",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("live-import's help no longer contains %q, so it does not describe the Kubernetes substrate it migrates", want)
		}
	}

	for _, gone := range []string{
		// The address once stayed off a Kubernetes object; -approve now
		// writes the annotation.
		"and no address",
		// Every resource gets both markers.
		"tofu-estate and tofu-address markers onto every resource",
		// A tags argument is the only carrier.
		"whose provider schema carries a tags argument can carry a marker",
		// Tagging APIs are the only thing -parallelism bounds.
		"Lower it if the account's tagging APIs\n                          push back",
	} {
		if strings.Contains(help, gone) {
			t.Errorf("live-import's help says %q again. That is true of an AWS estate and false of a Kubernetes one, which this command also migrates.", gone)
		}
	}
}

// GitHub issue #2446: the help names -ids, the pairs file, the gate's bar
// and -pairs-from.
func TestLiveImportHelpDescribesIDs(t *testing.T) {
	help := (&LiveImportCommand{}).Help()
	for _, want := range []string{
		"live-import -ids=PATH",
		"-ids=path",
		`{"pairs":"v1"}`,
		"no create, destroy or\n  replace",
		"-pairs-from=path",
		"-json",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("live-import's help does not contain %q", want)
		}
	}
}

// GitHub issue #2445: the help names the -pair-out mode, what -index-store
// points at, and where the report goes.
func TestLiveImportHelpNamesPairOut(t *testing.T) {
	help := (&LiveImportCommand{}).Help()
	for _, want := range []string{
		"live-import -pair-out=PATH -index-store=DIR",
		"PATH.report.json",
		"the one that holds index/",
		"One to one or nothing",
		"Nothing is written to the\n  cloud",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("live-import's help does not contain %q", want)
		}
	}
}

// GitHub issue #2453: -state and -estate have defaults (the backend block's
// state, the estate a live run resolves), and the help says so instead of
// calling either one required.
func TestLiveImportHelpStatesTheDefaults(t *testing.T) {
	help := (&LiveImportCommand{}).Help()
	for _, want := range []string{
		"live-import [-state=PATH] [-estate=NAME] [-json] [-approve]",
		"-adopt=PATH -index-store=DIR [-estate=NAME] [-approve]",
		"Defaults to the state\n                          the configuration's backend block names",
		"Defaults to the estate a live\n                          run of this configuration resolves",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("live-import's help does not contain %q", want)
		}
	}
	for _, gone := range []string{
		"Required unless -adopt",
		"there is no configuration to derive it from",
		"live-import -state=PATH -estate=NAME",
		"-index-store=DIR -estate=NAME",
	} {
		if strings.Contains(help, gone) {
			t.Errorf("live-import's help says %q again; -state and -estate both have defaults", gone)
		}
	}
}

// The plan bar on -state: the help says the root is planned before the
// write, with the -ids bar, what a create there means, and that -json goes
// with -state.
func TestLiveImportHelpDescribesTheStateBar(t *testing.T) {
	help := (&LiveImportCommand{}).Help()
	for _, want := range []string{
		"Before anything is written, the root is planned",
		"The bar is the one -ids holds: no create, destroy or replace",
		"either the state is\n  incomplete, or the resource is not built yet",
		"never a destroy",
		"writes nothing unless the bar\n  holds",
		"a -state run's (or one from the\n                          backend's state)",
		"Not with -adopt.",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("live-import's help does not contain %q", want)
		}
	}
	if strings.Contains(help, "the -state and -adopt reports are text only") {
		t.Errorf("live-import's help still calls the -state report text only")
	}
}

// GitHub issue #2445: the stock ending is in the help.
func TestLiveImportHelpNamesImportsOut(t *testing.T) {
	help := (&LiveImportCommand{}).Help()
	for _, want := range []string{
		"live-import -ids=PATH -imports-out=PATH [-json]",
		"-imports-out=path",
		"-approve is refused",
		"needs no estate.chdf.hcl and no\n  record store",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("live-import's help does not contain %q", want)
		}
	}
}
