// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/pkg/adoption"
)

// gwSettingsConfig counts its parameters and their versions by the length
// of a list the configuration writes out, whose values read another
// folder's state.
const gwSettingsConfig = `
provider "google" {
  project = "example-project"
}

data "terraform_remote_state" "data" {
  backend = "local"
  config  = { path = "data.tfstate" }
}

locals {
  settings = [
    { key = "db", value = data.terraform_remote_state.data.outputs.db_name },
    { key = "topic", value = data.terraform_remote_state.data.outputs.topic },
  ]
}

resource "google_parameter_manager_parameter" "setting" {
  count        = length(local.settings)
  parameter_id = "app-${local.settings[count.index].key}"
  format       = "UNFORMATTED"
}

resource "google_parameter_manager_parameter_version" "setting" {
  count                = length(local.settings)
  parameter            = google_parameter_manager_parameter.setting[count.index].id
  parameter_version_id = "v1"
  parameter_data       = local.settings[count.index].value
}

resource "google_parameter_manager_parameter_version" "unknown" {
  count                = length(data.terraform_remote_state.data.outputs.names)
  parameter            = google_parameter_manager_parameter.setting[count.index].id
  parameter_version_id = "v2"
}
`

// A count that is the length of a list the configuration writes out is
// known though the list's values read a data source: the versions expand,
// pair under their parameters, and the -ids check finds them declared. A
// count whose list is the data source's own stays undetermined.
func TestPairingGoogleWalk_aCountOverAWrittenListExpands(t *testing.T) {
	v := gwListing(t, func(nodes []adoption.Node) []adoption.Node {
		for _, k := range []string{"db", "topic"} {
			param := "projects/" + gwProject + "/locations/global/parameters/app-" + k
			nodes = append(nodes,
				gwNode("parametermanager.googleapis.com/Parameter", "global", "//parametermanager.googleapis.com/"+param),
				gwNode("parametermanager.googleapis.com/ParameterVersion", "global", "//parametermanager.googleapis.com/"+param+"/versions/v1"))
		}
		return nodes
	})
	got := gwOutcomes(runGW(t, gwSettingsConfig, v, nil).Report)
	for i, k := range []string{"db", "topic"} {
		a := "google_parameter_manager_parameter_version.setting[" + string(rune('0'+i)) + "]"
		want := "projects/" + gwProject + "/locations/global/parameters/app-" + k + "/versions/v1"
		if o := got[a]; o.status != "paired" || o.id != want {
			t.Errorf("%s: %+v, want paired on %s", a, o, want)
		}
	}
	if o := got["google_parameter_manager_parameter_version.unknown"]; o.status != "undetermined" || !strings.Contains(o.reason, "count is not statically known") {
		t.Errorf("unknown: %+v, want undetermined", o)
	}

	cfg := loadIDsConfig(t, map[string]string{"main.tf": gwSettingsConfig})
	if c := CheckDeclared(context.Background(), cfg, mustInstance(t, "google_parameter_manager_parameter_version.setting[1]")); c.Verdict != Declared {
		t.Errorf("setting[1]: %s (%s), want declared", c.Verdict, c.Reason)
	}
	if c := CheckDeclared(context.Background(), cfg, mustInstance(t, "google_parameter_manager_parameter_version.setting[2]")); c.Verdict != Undeclared {
		t.Errorf("setting[2]: %s (%s), want undeclared: count is 2", c.Verdict, c.Reason)
	}
	if c := CheckDeclared(context.Background(), cfg, mustInstance(t, "google_parameter_manager_parameter_version.unknown[0]")); c.Verdict != DeclaredUndetermined {
		t.Errorf("unknown[0]: %s (%s), want undetermined", c.Verdict, c.Reason)
	}
}
