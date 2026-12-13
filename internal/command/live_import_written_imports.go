// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"io"
	"os"

	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/live/liveimport"
)

// withoutWrittenImports is config with the root module's import blocks
// that came from a file -imports-out wrote (one starting with
// [liveimport.ImportsHeader]) left out, for the bar's plan.
//
// The bar plans the root with the pairs of THIS run's pairs file in place.
// A file an earlier -imports-out run left in the root (another deployment's,
// or this one's from before) is configuration, and its blocks would import
// objects into that plan that no pair here names: another deployment's
// object at the same address turns a create into an update, and the bar
// holds on an object this run never checked. The person's own import blocks
// stay. config itself is not changed.
func withoutWrittenImports(config *configs.Config) *configs.Config {
	if config == nil || config.Module == nil || len(config.Module.Import) == 0 {
		return config
	}
	written := map[string]bool{}
	kept := make([]*configs.Import, 0, len(config.Module.Import))
	for _, ic := range config.Module.Import {
		file := ic.DeclRange.Filename
		w, seen := written[file]
		if !seen {
			w = writtenByImportsOut(file)
			written[file] = w
		}
		if !w {
			kept = append(kept, ic)
		}
	}
	// A variable an imports file declares carries a secret's import id to
	// its block ([liveimport.GeneratedDerivation]); nothing else reads it.
	vars := config.Module.Variables
	for name, v := range config.Module.Variables {
		file := v.DeclRange.Filename
		w, seen := written[file]
		if !seen {
			w = writtenByImportsOut(file)
			written[file] = w
		}
		if !w {
			continue
		}
		if len(vars) == len(config.Module.Variables) {
			vars = make(map[string]*configs.Variable, len(config.Module.Variables))
			for k, kv := range config.Module.Variables {
				vars[k] = kv
			}
		}
		delete(vars, name)
	}
	if len(kept) == len(config.Module.Import) && len(vars) == len(config.Module.Variables) {
		return config
	}
	mod := *config.Module
	mod.Import = kept
	mod.Variables = vars
	out := *config
	out.Module = &mod
	return &out
}

// writtenByImportsOut is whether path starts with [liveimport.ImportsHeader].
func writtenByImportsOut(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, len(liveimport.ImportsHeader))
	n, _ := io.ReadFull(f, head)
	return string(head[:n]) == liveimport.ImportsHeader
}
