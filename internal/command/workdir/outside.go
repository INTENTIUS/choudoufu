// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package workdir

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

// OutsideRootEnvVar names a directory outside every root under which each
// root gets a directory of its own, holding that root's data directory (in
// place of ".terraform") and its dependency lock file (in place of
// ".terraform.lock.hcl"). With it set, a run neither reads nor writes
// either of those inside the root, so the engine and another tool can work
// in the same folder without rewriting each other's lock file or provider
// cache, and a committed lock file stays as it was.
//
// TF_DATA_DIR covers only the data directory and names one directory for
// the whole process; nothing upstream moves the lock file. When both are
// set, TF_DATA_DIR still names the data directory and the lock file goes
// to the root's directory here. Unset, nothing changes.
const OutsideRootEnvVar = "CHOUDOUFU_DATA_HOME"

// outsideDataDirName is the data directory's name inside a root's
// directory under [OutsideRootEnvVar]; the lock file sits beside it.
const outsideDataDirName = "data"

// OutsideRootDir is root's own directory under [OutsideRootEnvVar], and
// whether the variable is set. The directory's name is the root's base name
// and a digest of its absolute path with symbolic links resolved, so two
// roots never share one and the same root finds the same one on every run,
// whether it was reached by -chdir, a positional argument or a symlink.
func OutsideRootDir(root string) (string, bool) {
	base := os.Getenv(OutsideRootEnvVar)
	if base == "" {
		return "", false
	}
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = filepath.Clean(root)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	sum := sha256.Sum256([]byte(abs))
	name := filepath.Base(abs) + "-" + hex.EncodeToString(sum[:8])
	return filepath.Join(base, name), true
}

// OutsideDataDir is root's data directory under [OutsideRootEnvVar], when
// that is set and TF_DATA_DIR is not.
func OutsideDataDir(root string) (string, bool) {
	if os.Getenv(workingDirEnvVarKey) != "" {
		return "", false
	}
	dir, ok := OutsideRootDir(root)
	if !ok {
		return "", false
	}
	return filepath.Join(dir, outsideDataDirName), true
}

// ProcessDataDir is the data directory of the root in the process working
// directory, for code that reads it without a [Dir]: TF_DATA_DIR, else the
// directory under [OutsideRootEnvVar], else ".terraform".
func ProcessDataDir() string {
	if dir := os.Getenv(workingDirEnvVarKey); dir != "" {
		return dir
	}
	if dir, ok := OutsideDataDir("."); ok {
		return dir
	}
	return DefaultDataDir
}
