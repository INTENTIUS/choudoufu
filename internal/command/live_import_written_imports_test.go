// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/liveimport"
)

// The variable an imports file declares for a secret's import id goes
// with the file's import blocks; the person's own variables and blocks
// stay.
func TestWithoutWrittenImports_dropsTheFilesVariables(t *testing.T) {
	dir := t.TempDir()
	written := filepath.Join(dir, "imports.tf")
	own := filepath.Join(dir, "main.tf")
	if err := os.WriteFile(written, []byte(liveimport.ImportsHeader+" from pairs.jsonl.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("# the person's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := func(file string) hcl.Range { return hcl.Range{Filename: file} }
	cfg := &configs.Config{Module: &configs.Module{
		Import: []*configs.Import{{DeclRange: at(written)}, {DeclRange: at(own)}},
		Variables: map[string]*configs.Variable{
			"import_random_password_p": {Name: "import_random_password_p", DeclRange: at(written)},
			"env":                      {Name: "env", DeclRange: at(own)},
		},
	}}
	got := withoutWrittenImports(cfg)
	if len(got.Module.Import) != 1 || got.Module.Import[0].DeclRange.Filename != own {
		t.Errorf("imports = %+v", got.Module.Import)
	}
	if _, ok := got.Module.Variables["import_random_password_p"]; ok || got.Module.Variables["env"] == nil || len(got.Module.Variables) != 1 {
		t.Errorf("variables = %v", got.Module.Variables)
	}
	if len(cfg.Module.Variables) != 2 || len(cfg.Module.Import) != 2 {
		t.Errorf("the config itself changed")
	}
}
