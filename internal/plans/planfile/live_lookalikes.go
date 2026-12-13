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
	"time"
)

// liveLookalikesFilename is this fork's entry (GitHub issue #2452): the
// lookalike guard's findings for the plan, as the JSON array "show -json"
// prints under "live_lookalikes". Written only when the guard found
// something, so every other plan file is byte-for-byte what it was. Its
// content is opaque here; internal/command writes and reads it.
const liveLookalikesFilename = "tfplan-live-lookalikes.json"

func writeLiveLookalikesEntry(zw *zip.Writer, src []byte) error {
	if len(src) == 0 {
		return nil
	}
	w, err := zw.CreateHeader(&zip.FileHeader{
		Name:     liveLookalikesFilename,
		Method:   zip.Deflate,
		Modified: time.Now(),
	})
	if err != nil {
		return fmt.Errorf("failed to create embedded lookalike findings: %w", err)
	}
	if _, err := w.Write(src); err != nil {
		return fmt.Errorf("failed to write embedded lookalike findings: %w", err)
	}
	return nil
}

// readLiveLookalikes returns the entry's content, or nil when the plan file
// has none.
func (r *Reader) readLiveLookalikes() ([]byte, error) {
	f, err := r.zip.Open(liveLookalikesFilename)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to extract the lookalike findings from plan file: %w", err)
	}
	defer f.Close()
	return io.ReadAll(f)
}
