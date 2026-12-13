// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/intentius/choudoufu/internal/command/arguments"
)

// live-check -var-file reads a deployment's own variables file, so a folder
// run as several deployments is checked once per deployment with its values.

func TestLiveCheckVarFile_parsesTheFlag(t *testing.T) {
	args, diags := arguments.ParseLiveCheck([]string{"-json", "-var-file=stage.tfvars", "-var-file=/tmp/typed.tfvars.json", "some/dir"})
	if diags.HasErrors() {
		t.Fatalf("parse failed: %s", diags.Err())
	}
	if len(args.VarFiles) != 2 || args.VarFiles[0] != "stage.tfvars" || args.VarFiles[1] != "/tmp/typed.tfvars.json" || args.Dir != "some/dir" {
		t.Errorf("parsed %+v, want both variables files in order and dir some/dir", args)
	}
}

func TestLiveCheckVarFile_setsTheVariable(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(`
terraform {
  cloud {
    organization = "acme"
    workspaces { tags = ["notify"] }
  }
}

variable "env" {
  type = string
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stage.tfvars"), []byte("env = \"stage\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unset := func(args ...string) bool {
		t.Helper()
		_, stdout, stderr := runLiveCheck(t, args...)
		var doc struct {
			Hosted *struct {
				Findings []struct {
					Kind    string `json:"kind"`
					Address string `json:"address"`
				} `json:"findings"`
			} `json:"hosted_service"`
		}
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("stdout is not one JSON document: %s\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		if doc.Hosted == nil {
			t.Fatalf("no hosted_service section:\n%s", stdout)
		}
		for _, f := range doc.Hosted.Findings {
			if f.Kind == "unset_variable" && f.Address == "var.env" {
				return true
			}
		}
		return false
	}
	if !unset("-json", dir) {
		t.Fatal("without -var-file, var.env is not reported unset; the fixture tests nothing")
	}
	if unset("-json", "-var-file="+filepath.Join(dir, "stage.tfvars"), dir) {
		t.Error("with -var-file=stage.tfvars, var.env is still reported unset")
	}
}
