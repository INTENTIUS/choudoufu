// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"fmt"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/dataread"
	"github.com/intentius/choudoufu/internal/live/foreign"
)

// relationReader is the foreign classifier's plan-time relation read
// (GitHub issue #2444, [foreign.Request.Read]): one data source read
// through the provider configuration discovery listed with, which is the
// same configured instance the listing used. It only reads. Nil when no
// provider configuration listed anything, and the classifier then says the
// read was not made.
func (p *projectionProviders) relationReader(addr addrs.AbsProviderConfig) foreign.RelationReader {
	if addr.Provider.Type == "" {
		return nil
	}
	return func(ctx context.Context, dataSource, argument, value string) (cty.Value, error) {
		provider, err := p.ConfiguredProvider(ctx, addr)
		if err != nil {
			return cty.NilVal, fmt.Errorf("provider %s could not be configured: %w", addr, err)
		}
		return dataread.ReadKeyed(ctx, provider, dataSource, argument, value)
	}
}
