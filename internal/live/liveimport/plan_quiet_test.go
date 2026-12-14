// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"context"
	"reflect"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/lang/marks"
	"github.com/intentius/choudoufu/internal/plans"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tofu"
)

const quietConfig = `
provider "aws" {
  default_tags {
    tags = { team = "platform" }
  }
}

resource "aws_s3_bucket" "a" {}
resource "aws_s3_bucket" "b" {}
resource "aws_s3_bucket" "c" {}
resource "aws_s3_bucket" "d" {}
resource "aws_s3_bucket" "e" {}
`

// noValueChange is q as an entry under no_value_change_updates.
func noValueChange(q views.LiveImportIDsQuietUpdate) views.LiveImportIDsQuietUpdate {
	q.Reason = views.LiveImportIDsNoValueChangeReason
	return q
}

func quietSchema() providers.Schema {
	return providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":            {Type: cty.String, Computed: true},
		"force_destroy": {Type: cty.Bool, Optional: true},
		"description":   {Type: cty.String, Optional: true},
		"tags":          {Type: cty.Map(cty.String), Optional: true},
		"tags_all":      {Type: cty.Map(cty.String), Optional: true, Computed: true},
	}}}
}

// quietObject is one bucket's value; nil arguments are null.
func quietObject(id string, forceDestroy *bool, description string, tags map[string]string) cty.Value {
	fd := cty.NullVal(cty.Bool)
	if forceDestroy != nil {
		fd = cty.BoolVal(*forceDestroy)
	}
	tagVal := func(m map[string]string) cty.Value {
		if m == nil {
			return cty.NullVal(cty.Map(cty.String))
		}
		if len(m) == 0 {
			return cty.MapValEmpty(cty.String)
		}
		vals := map[string]cty.Value{}
		for k, v := range m {
			vals[k] = cty.StringVal(v)
		}
		return cty.MapVal(vals)
	}
	return cty.ObjectVal(map[string]cty.Value{
		"id":            cty.StringVal(id),
		"force_destroy": fd,
		"description":   cty.StringVal(description),
		"tags":          tagVal(tags),
		"tags_all":      cty.MapVal(map[string]cty.Value{"team": cty.StringVal("platform")}),
	})
}

// The provider reads description ("cloud") and the tags (none of the
// block's own) from the cloud, and keeps
// force_destroy as the prior state had it, as a provider does with an
// argument that only steers its own behaviour.
func quietProvider() *tofu.MockProvider {
	p := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"aws_s3_bucket": quietSchema()},
	}}
	p.ConfigureProviderCalled = true
	p.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		vals := r.PriorState.AsValueMap()
		vals["description"] = cty.StringVal("cloud")
		vals["tags"] = cty.MapValEmpty(cty.String)
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	return p
}

func TestQuietUpdates_unreadArgumentsAndDefaultTags(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": quietConfig})
	schema := quietSchema()
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	yes := true
	type upd struct{ before, after cty.Value }
	changes := map[string]upd{
		// force_destroy is never read back.
		"a": {quietObject("a", nil, "cloud", map[string]string{}), quietObject("a", &yes, "cloud", map[string]string{})},
		// The block's own tag repeats the default with its value.
		"b": {quietObject("b", nil, "cloud", map[string]string{}), quietObject("b", nil, "cloud", map[string]string{"team": "platform"})},
		// description is read from the cloud: a real change.
		"c": {quietObject("c", nil, "cloud", map[string]string{}), quietObject("c", nil, "mine", map[string]string{})},
		// Both quiet classes at once.
		"d": {quietObject("d", nil, "cloud", map[string]string{}), quietObject("d", &yes, "cloud", map[string]string{"team": "platform"})},
		// A tag of the same key with another value writes to the cloud.
		"e": {quietObject("e", nil, "cloud", map[string]string{}), quietObject("e", nil, "cloud", map[string]string{"team": "other"})},
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	provider := quietProvider()
	for name, u := range changes {
		addr, diags := addrs.ParseAbsResourceInstanceStr("aws_s3_bucket." + name)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: u.before, After: u.after}}
		src, err := rc.Encode(&schema)
		if err != nil {
			t.Fatal(err)
		}
		plan.Changes.Resources = append(plan.Changes.Resources, src)
		holds[addr.String()] = &held{addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: u.before}, provider: provider}
	}

	// Each of these calls the provider's update at apply: it changes no
	// value a read shows, and it is not quiet.
	uc := classifyUpdates(context.Background(), cfg, plan, holds, nil)
	if len(uc.Quiet) != 0 {
		t.Errorf("quiet updates: %+v, want none", uc.Quiet)
	}
	want := []views.LiveImportIDsQuietUpdate{
		noValueChange(views.LiveImportIDsQuietUpdate{Address: "aws_s3_bucket.a", Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"force_destroy"}, AttributeClasses: map[string]string{"force_destroy": views.LiveImportUpdateUnreadOnly}}),
		noValueChange(views.LiveImportIDsQuietUpdate{Address: "aws_s3_bucket.b", Classes: []string{views.LiveImportUpdateMergedViewUnchanged}, MergedViewUnchanged: []string{"tags.team:tags_all"}, AttributeClasses: map[string]string{"tags.team": views.LiveImportUpdateMergedViewUnchanged}}),
		noValueChange(views.LiveImportIDsQuietUpdate{Address: "aws_s3_bucket.d", Classes: []string{views.LiveImportUpdateUnreadOnly, views.LiveImportUpdateMergedViewUnchanged}, UnreadOnly: []string{"force_destroy"}, MergedViewUnchanged: []string{"tags.team:tags_all"}, AttributeClasses: map[string]string{"force_destroy": views.LiveImportUpdateUnreadOnly, "tags.team": views.LiveImportUpdateMergedViewUnchanged}}),
	}
	if !reflect.DeepEqual(uc.NoValueChange, want) {
		t.Errorf("no value change updates:\n got %+v\nwant %+v", uc.NoValueChange, want)
	}
}

// An update whose only difference is a value the import read without its
// sensitivity (a secret version's secret_data, which the plan marks
// sensitive) writes nothing. It is unread_only, naming the attribute,
// and never an update with no attribute.
func TestQuietUpdates_sensitivityAloneIsUnreadOnly(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `resource "google_secret_manager_secret_version" "v" {}`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":          {Type: cty.String, Computed: true},
		"secret_data": {Type: cty.String, Optional: true, Sensitive: true},
	}}}
	addr, diags := addrs.ParseAbsResourceInstanceStr("google_secret_manager_secret_version.v")
	if diags.HasErrors() {
		t.Fatal(diags.Err())
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("google")}
	before := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("v1"), "secret_data": cty.StringVal("s")})
	after := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("v1"), "secret_data": cty.StringVal("s").Mark(marks.Sensitive)})
	rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: before, After: after}}
	src, err := rc.Encode(&schema)
	if err != nil {
		t.Fatal(err)
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	plan.Changes.Resources = append(plan.Changes.Resources, src)
	holds := map[string]*held{addr.String(): {addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: before}}}
	uc := classifyUpdates(context.Background(), cfg, plan, holds, nil)
	want := []views.LiveImportIDsQuietUpdate{{Address: addr.String(), Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"secret_data"}, AttributeClasses: map[string]string{"secret_data": views.LiveImportUpdateUnreadOnly}}}
	if !reflect.DeepEqual(uc.Quiet, want) || len(uc.NoValueChange) != 0 || len(uc.Writing) != 0 {
		t.Errorf("quiet updates:\n got %+v\nwant %+v\nno value change %+v, writing %+v", uc.Quiet, want, uc.NoValueChange, uc.Writing)
	}
}

// A Secret's metadata block, planned with an annotation the provider
// filters from its read: the second read hands it back, yet the apply
// sends the whole annotations map and removes the annotation a
// controller set. A block's members cannot be told unread, so the update
// is not quiet; a lone bool beside it, set the same way, is.
func TestQuietUpdates_aBlockIsNeverUnreadOnly(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "kubernetes_secret_v1" "token" {}
resource "kubernetes_secret_v1" "flag" {}
`})
	schema := providers.Schema{Block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id":                             {Type: cty.String, Computed: true},
			"wait_for_service_account_token": {Type: cty.Bool, Optional: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"metadata": {Nesting: configschema.NestingList, MinItems: 1, MaxItems: 1, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
				"name":        {Type: cty.String, Required: true},
				"annotations": {Type: cty.Map(cty.String), Optional: true},
			}}},
		},
	}}
	obj := func(id string, annotations map[string]string, wait cty.Value) cty.Value {
		ann := cty.MapValEmpty(cty.String)
		if len(annotations) > 0 {
			m := map[string]cty.Value{}
			for k, v := range annotations {
				m[k] = cty.StringVal(v)
			}
			ann = cty.MapVal(m)
		}
		return cty.ObjectVal(map[string]cty.Value{
			"id":                             cty.StringVal(id),
			"wait_for_service_account_token": wait,
			"metadata":                       cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal(id), "annotations": ann})}),
		})
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("kubernetes")}
	// The read keeps what the prior state held for both arguments, as a
	// provider that filters kubernetes.io annotations does.
	provider := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"kubernetes_secret_v1": schema},
	}}
	provider.ConfigureProviderCalled = true
	provider.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		return providers.ReadResourceResponse{NewState: r.PriorState}
	}
	sa := map[string]string{"kubernetes.io/service-account.name": "deployer"}
	changes := map[string][2]cty.Value{
		"token": {obj("token", nil, cty.NullVal(cty.Bool)), obj("token", sa, cty.True)},
		"flag":  {obj("flag", nil, cty.NullVal(cty.Bool)), obj("flag", nil, cty.True)},
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	for name, c := range changes {
		addr, diags := addrs.ParseAbsResourceInstanceStr("kubernetes_secret_v1." + name)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: c[0], After: c[1]}}
		src, err := rc.Encode(&schema)
		if err != nil {
			t.Fatal(err)
		}
		plan.Changes.Resources = append(plan.Changes.Resources, src)
		holds[addr.String()] = &held{addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: c[0]}, provider: provider}
	}
	got := classifyUpdates(context.Background(), cfg, plan, holds, nil).NoValueChange
	want := []views.LiveImportIDsQuietUpdate{
		noValueChange(views.LiveImportIDsQuietUpdate{Address: "kubernetes_secret_v1.flag", Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"wait_for_service_account_token"}, AttributeClasses: map[string]string{"wait_for_service_account_token": views.LiveImportUpdateUnreadOnly}}),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("no value change updates:\n got %+v\nwant %+v", got, want)
	}
}

// The 8-folder estate's observability, messaging and app plans after
// import, as their applies showed them: the digest topic's tags repeat the
// provider's default tags (one of them from a variable), and tags_all, its
// merged view, is unchanged and holds them; each SNS subscription sets confirmation_timeout_in_minutes
// and endpoint_auto_confirms, which the import read left null and the
// provider never reads back. Both are quiet. A third topic whose
// display_name the cloud holds otherwise writes, and is named with the
// attribute it changes, never its value.
func TestQuietUpdates_snsTopicTagsAndSubscriptionsFromTheEstate(t *testing.T) {
	cfg := loadIDsConfigVars(t, map[string]string{"main.tf": `
variable "env" {
  type = string
}
provider "aws" {
  default_tags {
    tags = {
      team    = "sre"
      service = "observability"
      env     = var.env
      demo    = "qfl"
    }
  }
}
resource "aws_sns_topic" "digest" {}
resource "aws_sns_topic" "named" {
  display_name = "Orders"
}
resource "aws_sns_topic_subscription" "to_queue" {}
`}, map[string]cty.Value{"env": cty.StringVal("prod")})
	topic := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":           {Type: cty.String, Computed: true},
		"display_name": {Type: cty.String, Optional: true},
		"tags":         {Type: cty.Map(cty.String), Optional: true},
		"tags_all":     {Type: cty.Map(cty.String), Optional: true, Computed: true},
	}}}
	sub := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":                              {Type: cty.String, Computed: true},
		"protocol":                        {Type: cty.String, Required: true},
		"raw_message_delivery":            {Type: cty.Bool, Optional: true},
		"confirmation_timeout_in_minutes": {Type: cty.Number, Optional: true},
		"endpoint_auto_confirms":          {Type: cty.Bool, Optional: true},
	}}}
	all := cty.MapVal(map[string]cty.Value{"demo": cty.StringVal("qfl"), "env": cty.StringVal("prod"), "service": cty.StringVal("observability"), "team": cty.StringVal("sre")})
	topicObj := func(display string, tags cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("arn:aws:sns:us-east-2:000000000000:t"), "display_name": cty.StringVal(display), "tags": tags, "tags_all": all})
	}
	subObj := func(timeout, auto cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("arn:aws:sns:us-east-2:000000000000:t:1"), "protocol": cty.StringVal("sqs"), "raw_message_delivery": cty.True, "confirmation_timeout_in_minutes": timeout, "endpoint_auto_confirms": auto})
	}
	// The provider reads display_name and tags from the cloud ("" and
	// none of the block's own), and keeps the subscription's two
	// arguments as the prior state had them.
	provider := &tofu.MockProvider{GetProviderSchemaResponse: &providers.GetProviderSchemaResponse{
		Provider:      providers.Schema{Block: &configschema.Block{}},
		ResourceTypes: map[string]providers.Schema{"aws_sns_topic": topic, "aws_sns_topic_subscription": sub},
	}}
	provider.ConfigureProviderCalled = true
	provider.ReadResourceFn = func(r providers.ReadResourceRequest) providers.ReadResourceResponse {
		vals := r.PriorState.AsValueMap()
		if r.TypeName == "aws_sns_topic" {
			vals["display_name"] = cty.StringVal("")
			vals["tags"] = cty.MapValEmpty(cty.String)
		}
		return providers.ReadResourceResponse{NewState: cty.ObjectVal(vals)}
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	type change struct {
		schema        providers.Schema
		before, after cty.Value
	}
	changes := map[string]change{
		"aws_sns_topic.digest": {topic, topicObj("", cty.MapValEmpty(cty.String)), topicObj("", cty.MapVal(map[string]cty.Value{"env": cty.StringVal("prod"), "team": cty.StringVal("sre")}))},
		"aws_sns_topic.named":  {topic, topicObj("", cty.MapValEmpty(cty.String)), topicObj("Orders", cty.MapValEmpty(cty.String))},
		"aws_sns_topic_subscription.to_queue": {sub,
			subObj(cty.NullVal(cty.Number), cty.NullVal(cty.Bool)),
			subObj(cty.NumberIntVal(1), cty.False)},
	}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	for a, c := range changes {
		addr, diags := addrs.ParseAbsResourceInstanceStr(a)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: c.before, After: c.after}}
		src, err := rc.Encode(&c.schema)
		if err != nil {
			t.Fatal(err)
		}
		plan.Changes.Resources = append(plan.Changes.Resources, src)
		holds[a] = &held{addr: addr, providerAddr: provAddr, schema: c.schema, obj: liveObject{live: c.before}, provider: provider}
	}
	uc := classifyUpdates(context.Background(), cfg, plan, holds, nil)
	quiet, writing := uc.NoValueChange, uc.Writing
	wantQuiet := []views.LiveImportIDsQuietUpdate{
		noValueChange(views.LiveImportIDsQuietUpdate{Address: "aws_sns_topic.digest", Classes: []string{views.LiveImportUpdateMergedViewUnchanged}, MergedViewUnchanged: []string{"tags.env:tags_all", "tags.team:tags_all"},
			AttributeClasses: map[string]string{"tags.env": views.LiveImportUpdateMergedViewUnchanged, "tags.team": views.LiveImportUpdateMergedViewUnchanged}}),
		noValueChange(views.LiveImportIDsQuietUpdate{Address: "aws_sns_topic_subscription.to_queue", Classes: []string{views.LiveImportUpdateUnreadOnly}, UnreadOnly: []string{"confirmation_timeout_in_minutes", "endpoint_auto_confirms"},
			AttributeClasses: map[string]string{"confirmation_timeout_in_minutes": views.LiveImportUpdateUnreadOnly, "endpoint_auto_confirms": views.LiveImportUpdateUnreadOnly}}),
	}
	if !reflect.DeepEqual(quiet, wantQuiet) || len(uc.Quiet) != 0 {
		t.Errorf("no value change:\n got %+v\nwant %+v\nquiet %+v", quiet, wantQuiet, uc.Quiet)
	}
	wantWriting := []views.LiveImportIDsWritingUpdate{{Address: "aws_sns_topic.named", Attributes: []string{"display_name"}}}
	if !reflect.DeepEqual(writing, wantWriting) {
		t.Errorf("writing:\n got %+v\nwant %+v", writing, wantWriting)
	}
}

// The Google small estate's plan after import: six objects move
// terraform_labels from {} to the provider's own and the configuration's
// labels, while labels and effective_labels are unchanged and the cloud's
// effective labels already hold every entry. Which map is the merged view
// is read from the schema (computed) and the values (unchanged, a
// superset), so the same class covers AWS's tags_all. A label the view
// does not hold, or a view the plan changes, is no proof.
func TestQuietUpdates_googleTerraformLabelsUnderUnchangedEffectiveLabels(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "google_storage_bucket" "data" {}
resource "google_pubsub_topic" "jobs" {}
resource "google_pubsub_topic" "other" {}
resource "google_pubsub_topic" "moved" {}
`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":               {Type: cty.String, Computed: true},
		"labels":           {Type: cty.Map(cty.String), Optional: true},
		"terraform_labels": {Type: cty.Map(cty.String), Computed: true},
		"effective_labels": {Type: cty.Map(cty.String), Computed: true},
	}}}
	m := func(kv ...string) cty.Value {
		if len(kv) == 0 {
			return cty.MapValEmpty(cty.String)
		}
		vals := map[string]cty.Value{}
		for i := 0; i < len(kv); i += 2 {
			vals[kv[i]] = cty.StringVal(kv[i+1])
		}
		return cty.MapVal(vals)
	}
	obj := func(tl, el cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("x"), "labels": m("demo", "cs1"), "terraform_labels": tl, "effective_labels": el})
	}
	effective := m("demo", "cs1", "goog-terraform-provisioned", "true")
	provisioned := m("demo", "cs1", "goog-terraform-provisioned", "true")
	changes := map[string][2]cty.Value{
		"google_storage_bucket.data": {obj(m(), effective), obj(provisioned, effective)},
		"google_pubsub_topic.jobs":   {obj(m(), effective), obj(provisioned, effective)},
		// The cloud's effective labels lack the provider's label: it
		// would be written.
		"google_pubsub_topic.other": {obj(m(), m("demo", "cs1")), obj(provisioned, m("demo", "cs1"))},
		// The merged view itself changes.
		"google_pubsub_topic.moved": {obj(m(), m("demo", "cs1")), obj(provisioned, effective)},
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("google")}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	for a, c := range changes {
		addr, diags := addrs.ParseAbsResourceInstanceStr(a)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: c[0], After: c[1]}}
		src, err := rc.Encode(&schema)
		if err != nil {
			t.Fatal(err)
		}
		plan.Changes.Resources = append(plan.Changes.Resources, src)
		holds[a] = &held{addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: c[0]}}
	}
	uc := classifyUpdates(context.Background(), cfg, plan, holds, nil)
	quiet, writing := uc.NoValueChange, uc.Writing
	entry := func(a string) views.LiveImportIDsQuietUpdate {
		return noValueChange(views.LiveImportIDsQuietUpdate{Address: a, Classes: []string{views.LiveImportUpdateMergedViewUnchanged},
			MergedViewUnchanged: []string{"terraform_labels.demo:effective_labels", "terraform_labels.goog-terraform-provisioned:effective_labels"},
			AttributeClasses:    map[string]string{"terraform_labels.demo": views.LiveImportUpdateMergedViewUnchanged, "terraform_labels.goog-terraform-provisioned": views.LiveImportUpdateMergedViewUnchanged}})
	}
	if want := []views.LiveImportIDsQuietUpdate{entry("google_pubsub_topic.jobs"), entry("google_storage_bucket.data")}; !reflect.DeepEqual(quiet, want) || len(uc.Quiet) != 0 {
		t.Errorf("no value change:\n got %+v\nwant %+v\nquiet %+v", quiet, want, uc.Quiet)
	}
	wantWriting := []views.LiveImportIDsWritingUpdate{
		// Both are computed: the provider plans them and the code asks
		// for no change.
		{Address: "google_pubsub_topic.moved", Attributes: []string{"effective_labels", "terraform_labels"}, Unasked: []string{"effective_labels", "terraform_labels"}},
		{Address: "google_pubsub_topic.other", Attributes: []string{"terraform_labels"}, Unasked: []string{"terraform_labels"}},
	}
	if !reflect.DeepEqual(writing, wantWriting) {
		t.Errorf("writing:\n got %+v\nwant %+v", writing, wantWriting)
	}
}

// The Cloudflare small estate's D1 database plans an update on every run,
// even over the state its own apply wrote: file_size, num_tables and
// version, which configuration cannot set, go to unknown. That is its own
// class, neither quiet nor writing. A computed attribute beside an
// argument the configuration changes is writing.
func TestQuietUpdates_computedValuesGoingUnknownAreTheirOwnClass(t *testing.T) {
	cfg := loadIDsConfig(t, map[string]string{"main.tf": `
resource "cloudflare_d1_database" "jobs" {}
resource "cloudflare_d1_database" "renamed" {
  name = "cs1-new"
}
`})
	schema := providers.Schema{Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id":         {Type: cty.String, Computed: true},
		"name":       {Type: cty.String, Required: true},
		"file_size":  {Type: cty.Number, Computed: true},
		"num_tables": {Type: cty.Number, Computed: true},
		"version":    {Type: cty.String, Computed: true},
	}}}
	obj := func(name string, known bool) cty.Value {
		vals := map[string]cty.Value{"id": cty.StringVal("c5bc"), "name": cty.StringVal(name),
			"file_size": cty.NumberIntVal(12288), "num_tables": cty.NumberIntVal(0), "version": cty.StringVal("production")}
		if !known {
			vals["file_size"], vals["num_tables"], vals["version"] = cty.UnknownVal(cty.Number), cty.UnknownVal(cty.Number), cty.UnknownVal(cty.String)
		}
		return cty.ObjectVal(vals)
	}
	changes := map[string][2]cty.Value{
		"cloudflare_d1_database.jobs":    {obj("cs1-jobs", true), obj("cs1-jobs", false)},
		"cloudflare_d1_database.renamed": {obj("cs1-old", true), obj("cs1-new", false)},
	}
	provAddr := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("cloudflare")}
	plan := &plans.Plan{Changes: plans.NewChanges()}
	holds := map[string]*held{}
	for a, c := range changes {
		addr, diags := addrs.ParseAbsResourceInstanceStr(a)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		rc := &plans.ResourceInstanceChange{Addr: addr, PrevRunAddr: addr, ProviderAddr: provAddr, Change: plans.Change{Action: plans.Update, Before: c[0], After: c[1]}}
		src, err := rc.Encode(&schema)
		if err != nil {
			t.Fatal(err)
		}
		plan.Changes.Resources = append(plan.Changes.Resources, src)
		holds[a] = &held{addr: addr, providerAddr: provAddr, schema: schema, obj: liveObject{live: c[0]}}
	}
	uc := classifyUpdates(context.Background(), cfg, plan, holds, nil)
	writing, unknown := uc.Writing, uc.ComputedUnknown
	if len(uc.Quiet) != 0 || len(uc.NoValueChange) != 0 {
		t.Errorf("quiet: %+v, no value change: %+v", uc.Quiet, uc.NoValueChange)
	}
	if want := []views.LiveImportIDsWritingUpdate{{Address: "cloudflare_d1_database.jobs", Attributes: []string{"file_size", "num_tables", "version"}}}; !reflect.DeepEqual(unknown, want) {
		t.Errorf("computed unknown:\n got %+v\nwant %+v", unknown, want)
	}
	if want := []views.LiveImportIDsWritingUpdate{{Address: "cloudflare_d1_database.renamed", Attributes: []string{"file_size", "name", "num_tables", "version"},
		Unasked: []string{"file_size", "num_tables", "version"}}}; !reflect.DeepEqual(writing, want) {
		t.Errorf("writing:\n got %+v\nwant %+v", writing, want)
	}
}
