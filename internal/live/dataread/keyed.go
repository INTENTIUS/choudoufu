// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package dataread

import (
	"context"
	"fmt"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/intentius/choudoufu/internal/providers"
)

// ReadKeyed reads one data source through provider with a single argument
// set and every other argument left empty, and returns the value the
// provider read. It is the plan-time relation read of GitHub issue #2444:
// the foreign classifier asks which live object a bound parent is related
// to, by the parent's live id, through the provider's own data source for
// the related type. Nothing is written; a data source read is a read.
//
// The data source's schema comes from the provider, so the configuration
// value has exactly the shape the provider expects: [configschema.Block]'s
// empty value with argument set to value. A data source the provider does
// not serve, an argument its schema does not have, a failed read or an
// empty answer are errors, never a guessed value.
//
// The returned value carries the schema's sensitivity marks, as
// [Read]'s values do.
func ReadKeyed(ctx context.Context, provider providers.Interface, dataSource, argument, value string) (cty.Value, error) {
	schema := provider.GetProviderSchema(ctx)
	if schema.Diagnostics.HasErrors() {
		return cty.NilVal, fmt.Errorf("the provider would not serve its schema: %w", schema.Diagnostics.Err())
	}
	dsSchema, ok := schema.DataSources[dataSource]
	if !ok || dsSchema.Block == nil {
		return cty.NilVal, fmt.Errorf("the provider serves no data source %s", dataSource)
	}
	attr, ok := dsSchema.Block.Attributes[argument]
	if !ok || !(attr.Optional || attr.Required) {
		return cty.NilVal, fmt.Errorf("the %s data source takes no %s argument", dataSource, argument)
	}
	v, err := convert.Convert(cty.StringVal(value), attr.ImpliedType())
	if err != nil {
		return cty.NilVal, fmt.Errorf("the %s data source's %s argument does not take a string: %w", dataSource, argument, err)
	}

	empty := dsSchema.Block.EmptyValue()
	if empty.IsMarked() {
		// A schema's empty value carries no marks; one that did would panic
		// AsValueMap below, so refuse it rather than read through it.
		return cty.NilVal, fmt.Errorf("the %s data source's empty configuration carries marks", dataSource)
	}
	vals := empty.AsValueMap()
	if vals == nil {
		vals = map[string]cty.Value{}
	}
	vals[argument] = v
	config := cty.ObjectVal(vals)

	resp := provider.ReadDataSource(ctx, providers.ReadDataSourceRequest{
		TypeName: dataSource,
		Config:   config,
	})
	if resp.Diagnostics.HasErrors() {
		return cty.NilVal, fmt.Errorf("the provider said: %w", resp.Diagnostics.Err())
	}
	state := resp.State
	if state == cty.NilVal || state.IsNull() {
		return cty.NilVal, fmt.Errorf("the read returned no value")
	}
	if marks := dsSchema.Block.ValueMarks(state, nil, nil); len(marks) > 0 {
		state = state.MarkWithPaths(marks)
	}
	return state, nil
}
