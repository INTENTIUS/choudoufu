// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

// metadataKeysProvider is the stub label surface's provider, reading
// annotations from live through hashicorp/kubernetes's filter. With echo
// set it also answers every prior annotation the live object lacks with
// the prior's own value, the way a provider that preserves an argument from
// its prior would; the seed must never let such an answer stand.
func metadataKeysProvider(liveAnnotations map[string]string, echo bool) *tofu.MockProvider {
	schema := stubLabelledNamespaceSchema()
	metaTy := schema.Block.BlockTypes["metadata"].Block.ImpliedType()
	p := &tofu.MockProvider{
		GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
			Provider:      providers.Schema{Block: &configschema.Block{}},
			ResourceTypes: map[string]providers.Schema{"stub_namespace": schema},
		},
	}
	p.ConfigureProviderCalled = true
	p.ImportResourceStateFn = func(r providers.ImportResourceStateRequest) providers.ImportResourceStateResponse {
		return providers.ImportResourceStateResponse{ImportedResources: []providers.ImportedResource{{
			TypeName: r.TypeName,
			State: cty.ObjectVal(map[string]cty.Value{
				"id":       cty.StringVal(r.Target.ID),
				"metadata": cty.ListValEmpty(metaTy),
			}),
		}}}
	}
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		priorAnns := cty.NilVal
		if m := r.PriorState.GetAttr("metadata"); !m.IsNull() && m.LengthInt() == 1 {
			priorAnns = m.Index(cty.NumberIntVal(0)).GetAttr("annotations")
		}
		anns := stubFlattenMap(liveAnnotations, priorAnns)
		if echo && priorAnns != cty.NilVal && !priorAnns.IsNull() {
			merged := map[string]cty.Value{}
			for k, v := range priorAnns.AsValueMap() {
				merged[k] = v
			}
			if anns.LengthInt() > 0 {
				for k, v := range anns.AsValueMap() {
					merged[k] = v
				}
			}
			anns = cty.MapVal(merged)
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(map[string]cty.Value{
			"id": cty.StringVal("deployer-token"),
			"metadata": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
				"name":        cty.StringVal("deployer-token"),
				"labels":      cty.MapValEmpty(cty.String),
				"annotations": anns,
				"uid":         cty.StringVal("0000"),
			})}),
		})}
	}
	return p
}

// metadataSeedRefConfig is written to a temporary directory rather than
// kept under testdata, which the identity golden sweeps: its stub types
// resolve no identity, and a committed copy would move that file's header
// for nothing it pins.
const metadataSeedRefConfig = `# A service-account token Secret's shape. Its one annotation under a
# kubernetes.io host takes its value from another resource of the same
# folder, which configuration alone does not evaluate before the read, so the
# seed has the key and no value for it. hashicorp/kubernetes keeps a live key
# under such a host only when the prior names it, whatever value it gives.

resource "stub_namespace" "sa" {
  metadata {
    name = "deployer"
  }
}

resource "stub_namespace" "token" {
  metadata {
    name = "deployer-token"
    annotations = {
      "kubernetes.io/service-account.name" = stub_namespace.sa.metadata[0].name
      "kubernetes.io/description"          = stub_namespace.sa.metadata[0].uid
      "team.example.com/owner"             = "platform"
    }
  }
}
`

func projectedTokenAttrs(t *testing.T, p *tofu.MockProvider) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(metadataSeedRefConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(t, dir)
	addr := mustAddr(t, `stub_namespace.token`)
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("stub")}
	res, diags := BuildFrom(context.Background(), cfg, []identity.Resolution{
		{Addr: addr, Class: identity.ClassConcrete, ImportID: "deployer-token"},
	}, SingleProvider(provAddr, p))
	assertNoErrors(t, diags)
	is := res.State.ResourceInstance(addr)
	if is == nil || is.Current == nil {
		t.Fatal("stub_namespace.token is not in the projection")
	}
	return string(is.Current.AttrsJSON)
}

// TestMetadataSeedKeepsDeclaredKeysWhoseValuesReadAnotherResource is the
// recovery walk's kubernetes_secret_v1.ci_token: its configuration declares
// the annotation kubernetes.io/service-account.name with a value read from
// the service account's block, and the live Secret holds exactly that. The
// metadata seed evaluated the whole annotations map or nothing, the
// reference stopped it, the prior named no key, the provider's read dropped
// the annotation, and the plan proposed adding a value the object already
// held. Terraform's own prior names the key, and plans nothing.
//
// The provider keeps a live key under a kubernetes.io host when the prior
// names it, whatever value the prior gives, so the seed names every key the
// configuration declares. The values come from the live object: a declared
// key whose live value differs from the configuration still plans that
// change, and a key nobody declared stays out.
func TestMetadataSeedKeepsDeclaredKeysWhoseValuesReadAnotherResource(t *testing.T) {
	live := map[string]string{
		"kubernetes.io/service-account.name":   "deployer",
		"kubernetes.io/description":            "set by hand",
		"kubernetes.io/legacy-token-last-used": "2026-01-01",
		"team.example.com/owner":               "platform",
	}
	got := projectedTokenAttrs(t, metadataKeysProvider(live, false))
	for _, want := range []string{
		`"kubernetes.io/service-account.name":"deployer"`,
		`"kubernetes.io/description":"set by hand"`,
		`"team.example.com/owner":"platform"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the projected prior is missing %s, a declared key the live object holds:\n%s", want, got)
		}
	}
	if strings.Contains(got, "legacy-token-last-used") {
		t.Errorf("the projected prior carries a key under kubernetes.io the configuration never declared:\n%s", got)
	}
	if strings.Contains(got, metadataSeedPlaceholder) {
		t.Errorf("the seed's placeholder reached the projected prior:\n%s", got)
	}
}

// TestMetadataSeedPlaceholderNeverStands: a declared key the live object
// lacks is absent from the prior, so the plan proposes adding it, even
// through a provider that answers a prior value it was handed back as its
// own.
func TestMetadataSeedPlaceholderNeverStands(t *testing.T) {
	live := map[string]string{
		"kubernetes.io/service-account.name": "deployer",
	}
	got := projectedTokenAttrs(t, metadataKeysProvider(live, true))
	if strings.Contains(got, metadataSeedPlaceholder) {
		t.Errorf("the seed's placeholder reached the projected prior through an echoing read:\n%s", got)
	}
	if strings.Contains(got, "kubernetes.io/description") {
		t.Errorf("the prior holds kubernetes.io/description, which the live object lacks:\n%s", got)
	}
	if !strings.Contains(got, `"kubernetes.io/service-account.name":"deployer"`) {
		t.Errorf("the prior lost the live annotation:\n%s", got)
	}
}
