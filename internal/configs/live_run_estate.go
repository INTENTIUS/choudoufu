// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package configs

import "path/filepath"

// NameEstateForRun gives a live configuration that declares no estate the
// name a run was invoked with, and reports whether it did. A configuration
// whose live block or sidecar sets "estate" keeps its own name: whether the
// two agree is the command's question, since only the command knows which
// flag it is answering for.
func (l *Live) NameEstateForRun(name string) bool {
	if l == nil || name == "" {
		return false
	}
	if l.EstateSet && !l.EstateFromRun {
		return false
	}
	l.Estate = name
	l.EstateSet = true
	l.EstateFromRun = true
	return true
}

// SetRunEstate asks the parser to name the estate of the module in dir for
// this run: every later load of that directory whose live configuration
// declares no estate gets name, as if it had been written there. Other
// directories, child modules among them, are untouched. An empty name turns
// it off.
//
// It is the seam the -estate flag on plan and apply goes through, so that
// every reader of the root's live configuration (the marker writer, the
// record store's key prefix, discovery, the outputs record and the plan
// file's approval check) sees the one name, whichever load it came from.
func (p *Parser) SetRunEstate(dir, name string) {
	p.runEstateDir = ""
	p.runEstate = name
	if name != "" {
		p.runEstateDir = filepath.Clean(dir)
	}
}

// applyRunEstate is [Parser.SetRunEstate]'s effect on one loaded module.
func (p *Parser) applyRunEstate(dir string, mod *Module) {
	if p.runEstate == "" || mod == nil || mod.Live == nil {
		return
	}
	if filepath.Clean(dir) != p.runEstateDir {
		return
	}
	mod.Live.NameEstateForRun(p.runEstate)
}
