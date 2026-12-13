// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import (
	"context"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
)

// GetObjectFresh reads the record-backed object recorded for addr, the
// value [SeedRecordForInstance] writes, with its recorded sensitivity
// re-applied. It reads past any run cache, like every read a write decision
// is made from.
//
// keyExists is whether any record is at addr's key; objectFound is whether
// that record holds an object. A key holding only an identity or residue is
// keyExists with objectFound false, which [SeedRecordForInstance] refuses to
// write an object over.
//
// live-import -ids reads it in its dry run (GitHub issue #2454), so a pair
// whose record would conflict with the one already stored is refused before
// anything is written, with both values in the report.
func (s *RecordStore) GetObjectFresh(ctx context.Context, addr addrs.AbsResourceInstance) (val cty.Value, keyExists, objectFound bool, err error) {
	if s == nil {
		return cty.NilVal, false, false, nil
	}
	env, _, exists, err := s.getRawFresh(ctx, addr)
	if err != nil || !exists {
		return cty.NilVal, exists, false, err
	}
	if env.Object == nil {
		return cty.NilVal, true, false, nil
	}
	val, _, _, err = decodeObjectValue(env.Object)
	if err != nil {
		return cty.NilVal, true, true, err
	}
	return val, true, true, nil
}
