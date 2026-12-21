// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hclpolicy

// core::getdatasource (GitHub issue #2497), from its reference page:
// https://developer.hashicorp.com/terraform/policy/reference/functions/getdatasource
//
// "Terraform policy passes the data source configuration to the provider,
// and returns a matching data source object." The evaluator does not reach
// a provider itself: whoever builds it hands it a [DataSourceReader]. The
// plan and apply commands, given -policy-data-sources, pass one that reads
// through the root module's providers; policy-test passes one that answers
// from the test file's data blocks. Without a reader the function is
// refused by name when the file is parsed.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/intentius/choudoufu/internal/policy"
)

// DataSourceRequest is one core::getdatasource call.
type DataSourceRequest struct {
	// Type is the data source type, the call's first argument, such as
	// "aws_kms_key".
	Type string

	// ProviderName is the provider's local name: Type up to its first "_",
	// as a data block's provider is found in a configuration.
	ProviderName string

	// ProviderSource is the source the policy block's required_providers
	// gives ProviderName, as written, such as "hashicorp/aws".
	ProviderSource string

	// Config is the call's second argument: a known object with no marks.
	Config cty.Value
}

// DataSourceReader reads the data source a core::getdatasource call asks
// for. It returns one object, or an error, which fails the check.
//
// ReadDataSource must return once ctx is done, with an error.
type DataSourceReader interface {
	ReadDataSource(ctx context.Context, req DataSourceRequest) (cty.Value, error)
}

// NewWithDataSources returns the .policy.hcl evaluator with
// core::getdatasource answered by r.
func NewWithDataSources(r DataSourceReader) policy.Evaluator {
	return evaluator{reader: r}
}

// getDataSourceFunc is core::getdatasource(data_source_type, config).
//
// A config that is not yet known gives an unknown result, which a condition
// counts as failed. Any other failure, from a malformed call to a read the
// provider refuses or a read past the time limit, is recorded in
// fe.readErr and fails the file: core::try does not turn it into a
// fallback value.
func (fe *fileEval) getDataSourceFunc(ctx context.Context, r DataSourceReader) function.Function {
	return function.New(&function.Spec{
		Params: []function.Parameter{
			{Name: "data_source_type", Type: cty.String},
			{
				Name:             "config",
				Type:             cty.DynamicPseudoType,
				AllowDynamicType: true,
				AllowUnknown:     true,
				AllowNull:        true,
				AllowMarked:      true,
			},
		},
		Type: function.StaticReturnType(cty.DynamicPseudoType),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			typ := args[0].AsString()
			fail := func(err error) (cty.Value, error) {
				err = fmt.Errorf("%s: %s(%q): %w", fe.pf.display, fnGetDataSource, typ, err)
				if fe.readErr == nil {
					fe.readErr = err
				}
				return cty.NilVal, err
			}

			cfg, cfgMarks := args[1].UnmarkDeep()
			if !cfg.IsWhollyKnown() {
				return cty.DynamicVal, nil
			}
			if cfg.IsNull() {
				return fail(fmt.Errorf("the configuration is null; it must be an object"))
			}
			ty := cfg.Type()
			switch {
			case ty.IsObjectType():
			case ty.IsMapType():
				cfg = cty.ObjectVal(cfg.AsValueMap())
			default:
				return fail(fmt.Errorf("the configuration must be an object, not %s", ty.FriendlyName()))
			}

			name, _, ok := strings.Cut(typ, "_")
			if !ok || name == "" {
				return fail(fmt.Errorf("%q is not a data source type: a type starts with its provider's name and an underscore", typ))
			}
			source, ok := fe.pf.requiredProviders[name]
			if !ok {
				return fail(fmt.Errorf("the policy block's required_providers has no %q entry, which names the provider that reads this data source", name))
			}

			key, err := readKey(typ, source, cfg)
			if err != nil {
				return fail(err)
			}
			v, cached := fe.reads[key]
			if !cached {
				v, err = r.ReadDataSource(ctx, DataSourceRequest{Type: typ, ProviderName: name, ProviderSource: source, Config: cfg})
				if err == nil && ctx.Err() != nil {
					err = ctx.Err()
				}
				if err != nil {
					return fail(err)
				}
				if v == cty.NilVal || v.IsNull() || !v.IsWhollyKnown() || !v.Type().IsObjectType() {
					return fail(fmt.Errorf("the read did not return a known object"))
				}
				fe.reads[key] = v
			}
			if len(cfgMarks) > 0 {
				// Part of the configuration is sensitive; so is what it
				// found.
				v = v.WithMarks(cfgMarks)
			}
			return v, nil
		},
	})
}

// readKey identifies a call by its type, provider source and configuration.
func readKey(typ, source string, cfg cty.Value) (string, error) {
	b, err := ctyjson.Marshal(cfg, cfg.Type())
	if err != nil {
		return "", fmt.Errorf("the configuration cannot be read: %w", err)
	}
	t, err := ctyjson.MarshalType(cfg.Type())
	if err != nil {
		return "", fmt.Errorf("the configuration cannot be read: %w", err)
	}
	return typ + "\x00" + source + "\x00" + string(t) + "\x00" + string(b), nil
}

// mockDataReader answers core::getdatasource in a .policytest.hcl file from
// its data blocks, as the data block reference describes: the first label
// is the type the call names, and the call's arguments must appear in the
// mock's attrs (https://developer.hashicorp.com/terraform/policy/reference/test/data).
type mockDataReader struct {
	env *testEnv
}

func (r mockDataReader) ReadDataSource(_ context.Context, req DataSourceRequest) (cty.Value, error) {
	want := map[string]cty.Value{}
	for k, v := range req.Config.AsValueMap() {
		// An argument set to null matches a mock that leaves it out.
		if !v.IsNull() {
			want[k] = v
		}
	}
	wantVal := cty.EmptyObjectVal
	if len(want) > 0 {
		wantVal = cty.ObjectVal(want)
	}

	var names []string
	var found cty.Value
	for _, m := range r.env.tf.mocks {
		if m.kind != mockData || m.first != req.Type {
			continue
		}
		v, err := r.env.mockValue(m.name(), m.rng)
		if err != nil {
			return cty.NilVal, err
		}
		known, ok := subsetMatch(v, wantVal)
		if !known {
			return cty.NilVal, fmt.Errorf("%s holds a value that is not known, so it cannot be matched", m.name())
		}
		if ok {
			names = append(names, m.name())
			found = v
		}
	}
	switch len(names) {
	case 0:
		return cty.NilVal, fmt.Errorf("no data block of type %s in the test file has attrs holding the call's arguments %s", req.Type, describeConfig(req.Config))
	case 1:
		return found, nil
	}
	sort.Strings(names)
	return cty.NilVal, fmt.Errorf("the call's arguments %s match %s; the function returns one data source, so they must match one data block", describeConfig(req.Config), strings.Join(names, ", "))
}

func describeConfig(cfg cty.Value) string {
	b, err := json.Marshal(jsonable(cfg))
	if err != nil {
		return "(unreadable)"
	}
	return string(b)
}
