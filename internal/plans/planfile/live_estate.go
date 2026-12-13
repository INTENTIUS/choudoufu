// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package planfile

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"
)

// liveEstateFilename is this fork's entry: the estate a live plan was made
// under when -estate named it for the run (see plans.Plan.LiveEstate).
// Written only then, so every other plan file is byte-for-byte what it was.
const liveEstateFilename = "tfplan-live-estate.txt"

func writeLiveEstateEntry(zw *zip.Writer, estate string) error {
	if estate == "" {
		return nil
	}
	w, err := zw.CreateHeader(&zip.FileHeader{
		Name:     liveEstateFilename,
		Method:   zip.Deflate,
		Modified: time.Now(),
	})
	if err != nil {
		return fmt.Errorf("failed to create embedded estate name: %w", err)
	}
	if _, err := io.WriteString(w, estate); err != nil {
		return fmt.Errorf("failed to write embedded estate name: %w", err)
	}
	return nil
}

// ReadLiveEstate returns the estate -estate named for the run that made the
// plan, or "" when the plan file has no such entry.
func (r *Reader) ReadLiveEstate() (string, error) {
	f, err := r.zip.Open(liveEstateFilename)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("failed to extract the estate name from plan file: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return "", fmt.Errorf("failed to read the estate name from plan file: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}
