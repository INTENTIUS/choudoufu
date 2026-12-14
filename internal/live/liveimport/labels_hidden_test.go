// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/live/markers"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
	"github.com/intentius/choudoufu/internal/tofu"
	"github.com/intentius/choudoufu/pkg/kubesweep"
)

// The label write and the metadata hashicorp/kubernetes's read leaves out
// (labels.go, [withHiddenMetadata]). A kind walk's tag write failed on a
// service-account token Secret with "metadata.annotations
// [kubernetes.io/service-account.name]: Required value": the provider's
// read drops every key under a *.kubernetes.io host the prior does not
// name, the Secret's only annotations were two such keys, and the
// provider's update of a map whose prior is empty is one JSON-patch "add"
// of the whole map, which replaced both. On an object whose hidden keys
// the API server does not require (a Deployment's revision, a Namespace's
// metadata.name label) the same write removes them and succeeds.
//
// k8sFilterProvider reproduces both halves of the provider from its
// source (kubernetes/structures.go's removeInternalKeys and
// kubernetes/patch_operations.go's diffStringMap) over one stored object
// that hiddenCluster serves to the engine's own cluster read.
//
// Proving it red: make withHiddenMetadata answer false and
// TestApproveLabel_KeepsMetadataTheProviderReadLeavesOut fails on both
// cases, the Secret with the API server's Required value and the
// Deployment with its revision annotation and internal label gone.

// k8sInternalKey is hashicorp/kubernetes 3.x's isInternalKey.
func k8sInternalKey(k string) bool {
	u, err := url.Parse("//" + k)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "app.kubernetes.io" || h == "service.beta.kubernetes.io" {
		return false
	}
	return strings.HasSuffix(h, "kubernetes.io")
}

// k8sFilterProvider is hashicorp/kubernetes's metadata handling for one
// typed object: its read keeps an internal key only when the prior names
// it, and its update patches each metadata map by the difference between
// the prior and the planned map, a whole-map add when the prior's is
// empty. required are annotations the API server refuses an object
// without.
type k8sFilterProvider struct {
	*tofu.MockProvider
	obj      *unstructured.Unstructured
	required []string
	applies  int
}

func newK8sFilterProvider(obj *unstructured.Unstructured, required ...string) *k8sFilterProvider {
	p := &k8sFilterProvider{MockProvider: &tofu.MockProvider{}, obj: obj, required: required}
	p.ConfigureProviderCalled = true
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		return providers.ReadResourceResponse{NewState: p.read(r.PriorState)}
	}
	p.PlanResourceChangeFn = func(r providers.PlanResourceChangeRequest) providers.PlanResourceChangeResponse {
		return providers.PlanResourceChangeResponse{PlannedState: r.ProposedNewState}
	}
	p.ApplyResourceChangeFn = func(r providers.ApplyResourceChangeRequest) providers.ApplyResourceChangeResponse {
		p.applies++
		oldL, _ := markers.LabelsOf(r.PriorState)
		newL, _ := markers.LabelsOf(r.PlannedState)
		oldA, _ := markers.AnnotationsOf(r.PriorState)
		newA, _ := markers.AnnotationsOf(r.PlannedState)
		labels := patchStringMap(p.obj.GetLabels(), oldL, newL)
		annotations := patchStringMap(p.obj.GetAnnotations(), oldA, newA)
		var resp providers.ApplyResourceChangeResponse
		for _, k := range p.required {
			if _, ok := annotations[k]; !ok {
				resp.Diagnostics = resp.Diagnostics.Append(tfdiags.Sourceless(tfdiags.Error, "Failed to update",
					fmt.Sprintf("Failed to update %s: %s %q is invalid: metadata.annotations[%s]: Required value", strings.ToLower(p.obj.GetKind()), p.obj.GetKind(), p.obj.GetName(), k)))
				return resp
			}
		}
		p.obj.SetLabels(labels)
		p.obj.SetAnnotations(annotations)
		resp.NewState = p.read(r.PlannedState)
		return resp
	}
	return p
}

// patchStringMap is the stored map after diffStringMap's operations.
func patchStringMap(live, old, planned map[string]string) map[string]string {
	if len(old) == 0 {
		return maps.Clone(planned)
	}
	out := maps.Clone(live)
	if out == nil {
		out = map[string]string{}
	}
	for k := range old {
		if _, ok := planned[k]; !ok {
			delete(out, k)
		}
	}
	maps.Copy(out, planned)
	return out
}

// read is the provider's read of the stored object under prior.
func (p *k8sFilterProvider) read(prior cty.Value) cty.Value {
	priorL, _ := markers.LabelsOf(prior)
	priorA, _ := markers.AnnotationsOf(prior)
	filter := func(live, prior map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range live {
			if _, named := prior[k]; k8sInternalKey(k) && !named {
				continue
			}
			out[k] = v
		}
		return out
	}
	return cty.ObjectVal(map[string]cty.Value{
		"id":   cty.StringVal(p.obj.GetNamespace() + "/" + p.obj.GetName()),
		"data": cty.NullVal(cty.Map(cty.String)),
		"metadata": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"name":             cty.StringVal(p.obj.GetName()),
			"namespace":        cty.StringVal(p.obj.GetNamespace()),
			"labels":           labelMap(filter(p.obj.GetLabels(), priorL)),
			"annotations":      labelMap(filter(p.obj.GetAnnotations(), priorA)),
			"uid":              cty.StringVal("00000000-0000-0000-0000-000000000000"),
			"resource_version": cty.StringVal("562"),
			"generation":       cty.NumberIntVal(1),
		})}),
	})
}

// hiddenCluster serves the provider's stored object to the engine's
// cluster read. A marker write on a typed object goes through the
// provider, so PatchMarkers is never expected.
type hiddenCluster struct {
	t          *testing.T
	obj        *unstructured.Unstructured
	apiVersion string
	reads      []kubesweep.ObjectRef
}

func (c *hiddenCluster) ReadObject(_ context.Context, ref kubesweep.ObjectRef) (*unstructured.Unstructured, bool, error) {
	c.reads = append(c.reads, ref)
	return c.obj.DeepCopy(), true, nil
}

func (c *hiddenCluster) PatchMarkers(context.Context, kubesweep.ObjectRef, map[string]string, map[string]string, string, bool) (*unstructured.Unstructured, string, error) {
	c.t.Error("a typed object's marker write went through the cluster patch")
	return nil, "", fmt.Errorf("unexpected")
}

func (c *hiddenCluster) TypeAPIVersion(context.Context, string) (string, error) {
	return c.apiVersion, nil
}

func storedObject(apiVersion, kind, namespace, name string, labels, annotations map[string]string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{}}
	u.SetAPIVersion(apiVersion)
	u.SetKind(kind)
	u.SetNamespace(namespace)
	u.SetName(name)
	u.SetLabels(maps.Clone(labels))
	u.SetAnnotations(maps.Clone(annotations))
	return u
}

type hiddenCase struct {
	typeName, addr, apiVersion, kind string
	labels, annotations              map[string]string
	required                         []string
}

func hiddenCases() map[string]hiddenCase {
	return map[string]hiddenCase{
		"a service-account token Secret whose required annotation the read leaves out": {
			typeName: "kubernetes_secret_v1", addr: "kubernetes_secret_v1.ci_token", apiVersion: "v1", kind: "Secret",
			labels: map[string]string{"app.kubernetes.io/part-of": "example", "team": "security"},
			annotations: map[string]string{
				"kubernetes.io/service-account.name": "deployer",
				"kubernetes.io/service-account.uid":  "00000000-0000-0000-0000-000000000000",
			},
			required: []string{"kubernetes.io/service-account.name"},
		},
		"a Deployment whose only annotation and only label the read leaves out": {
			typeName: "kubernetes_deployment_v1", addr: "kubernetes_deployment_v1.web", apiVersion: "apps/v1", kind: "Deployment",
			labels:      map[string]string{"kubernetes.io/metadata.name": "web"},
			annotations: map[string]string{"deployment.kubernetes.io/revision": "1"},
		},
	}
}

// hiddenEligible is the eligible instance ratification builds for tc: the
// provider's read of the object under an import's empty prior, and the
// cluster client when withCluster.
func hiddenEligible(t *testing.T, tc hiddenCase, withCluster bool) (*eligible, *k8sFilterProvider, *hiddenCluster) {
	obj := storedObject(tc.apiVersion, tc.kind, "example", strings.SplitN(tc.addr, ".", 2)[1], tc.labels, tc.annotations)
	p := newK8sFilterProvider(obj, tc.required...)
	e := &eligible{residuable: residuable{
		provider: p,
		schema:   configMapSchema(),
		typeName: tc.typeName,
		applied:  p.read(cty.NilVal),
		identity: cty.NilVal,
	}, labelled: true}
	var c *hiddenCluster
	if withCluster {
		c = &hiddenCluster{t: t, obj: obj, apiVersion: tc.apiVersion}
		e.patcher = c
	}
	return e, p, c
}

func TestApproveLabel_KeepsMetadataTheProviderReadLeavesOut(t *testing.T) {
	for name, tc := range hiddenCases() {
		t.Run(name, func(t *testing.T) {
			addr := mustAddr(t, tc.addr)
			e, p, c := hiddenEligible(t, tc, true)

			// The dry run (-ids without -approve) reaches the write's own
			// verdict and writes nothing.
			r := &Ratification{Estate: testEstate, eligible: map[string]*eligible{addr.String(): e}}
			if why := r.wouldRefuse(context.Background(), addr, ""); why != "" {
				t.Fatalf("the dry run refuses: %s", why)
			}
			if p.applies != 0 || !maps.Equal(p.obj.GetLabels(), tc.labels) || !maps.Equal(p.obj.GetAnnotations(), tc.annotations) {
				t.Fatalf("the dry run wrote: %d applies, labels %v, annotations %v", p.applies, p.obj.GetLabels(), p.obj.GetAnnotations())
			}

			out := approveOne(context.Background(), testEstate, addr, e, "")
			if out.Outcome != OutcomeStamped {
				t.Fatalf("outcome = %s (%s), want STAMPED", out.Outcome, out.Detail)
			}
			wantLabels := maps.Clone(tc.labels)
			wantLabels[markers.TagEstate] = testEstate
			wantAnnotations := maps.Clone(tc.annotations)
			wantAnnotations[markers.AddressAnnotation] = markers.EscapeAddress(addr.String())
			if got := p.obj.GetLabels(); !maps.Equal(got, wantLabels) {
				t.Errorf("stored labels = %v, want %v: only tofu-estate may change", got, wantLabels)
			}
			if got := p.obj.GetAnnotations(); !maps.Equal(got, wantAnnotations) {
				t.Errorf("stored annotations = %v, want %v: only the address annotation may change", got, wantAnnotations)
			}

			want := kubesweep.ObjectRef{APIVersion: tc.apiVersion, Kind: tc.kind, Namespace: "example", Name: p.obj.GetName()}
			if len(c.reads) == 0 || c.reads[len(c.reads)-1] != want {
				t.Errorf("cluster reads = %v, want %v", c.reads, want)
			}

			// The next plan reads from an import's empty prior again: the
			// hidden keys stay out of its view, the markers are in it, so
			// nothing the configuration does not declare plans.
			next := p.read(cty.NilVal)
			gotL, _ := markers.LabelsOf(next)
			gotA, _ := markers.AnnotationsOf(next)
			for k := range gotL {
				if k8sInternalKey(k) {
					t.Errorf("the next read shows the hidden label %s", k)
				}
			}
			for k := range gotA {
				if k8sInternalKey(k) {
					t.Errorf("the next read shows the hidden annotation %s", k)
				}
			}
			if gotL[markers.TagEstate] != testEstate || gotA[markers.AddressAnnotation] == "" {
				t.Errorf("the next read lost a marker: labels %v, annotations %v", gotL, gotA)
			}
		})
	}
}

// Without a cluster client the write is planned from the provider's view
// alone, as before this existed: the emulated provider then reproduces the
// walk's failure on the Secret, and the silent removal on the Deployment.
// This pins the emulator to the defect, so the test above is load-bearing.
func TestApproveLabel_ProviderViewAloneLosesHiddenMetadata(t *testing.T) {
	cases := hiddenCases()

	secret := cases["a service-account token Secret whose required annotation the read leaves out"]
	e, p, _ := hiddenEligible(t, secret, false)
	out := approveOne(context.Background(), testEstate, mustAddr(t, secret.addr), e, "")
	if out.Outcome != OutcomeFailed || !strings.Contains(out.Detail, "Required value") {
		t.Fatalf("outcome = %s (%s), want FAILED with the API server's Required value", out.Outcome, out.Detail)
	}
	if !maps.Equal(p.obj.GetAnnotations(), secret.annotations) {
		t.Errorf("a refused write changed the stored annotations: %v", p.obj.GetAnnotations())
	}

	deploy := cases["a Deployment whose only annotation and only label the read leaves out"]
	e, p, _ = hiddenEligible(t, deploy, false)
	out = approveOne(context.Background(), testEstate, mustAddr(t, deploy.addr), e, "")
	if out.Outcome != OutcomeStamped {
		t.Fatalf("outcome = %s (%s), want STAMPED", out.Outcome, out.Detail)
	}
	if _, kept := p.obj.GetAnnotations()["deployment.kubernetes.io/revision"]; kept {
		t.Error("the emulated provider kept the revision annotation; it no longer reproduces the whole-map add")
	}
}

// hiddenClusters hands every provider configuration the one client.
type hiddenClusters struct{ c *hiddenCluster }

func (h hiddenClusters) LabelPatcher(context.Context, addrs.AbsProviderConfig) (kubesweep.LabelPatcher, error) {
	return h.c, nil
}

// Ratify carries the run's cluster client to a label-surface instance, so
// -approve and the dry run both read the live metadata through it; a run
// with no client carries none.
func TestRatify_LabelSurfaceCarriesTheClusterClient(t *testing.T) {
	addr := "kubernetes_config_map.app"
	for name, clusters := range map[string]Clusters{
		"with a cluster client": hiddenClusters{&hiddenCluster{t: t}},
		"without one":           nil,
	} {
		t.Run(name, func(t *testing.T) {
			cloud := newLabelCloudProvider(map[string]string{"app": "web"})
			rat, diags := Ratify(context.Background(), Request{
				Estate:    testEstate,
				State:     configMapState(map[string]string{"app": "web"}),
				Providers: cloud,
				Clusters:  clusters,
			})
			if diags.HasErrors() {
				t.Fatalf("Ratify: %s", diags.Err())
			}
			e := rat.eligible[addr]
			if e == nil {
				t.Fatalf("%s is not eligible", addr)
			}
			if got := e.patcher != nil; got != (clusters != nil) {
				t.Errorf("patcher set = %v, want %v", got, clusters != nil)
			}
		})
	}
}
