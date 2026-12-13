// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/live/identity"
	"github.com/intentius/choudoufu/internal/live/projection"
	"github.com/intentius/choudoufu/internal/providers"
)

// A resource whose name ends in a generated value is parent-derived on an
// attribute that is not its parent's id, so its id does not render from
// its parents' ids. -approve stamped it and recorded the id it stamped:
// release reads it by that record. With a record that holds no id, it is
// unread and reported as stamped, which keeps the records.
func TestLiveReleaseTargets_generatedNameIsReadByItsRecord(t *testing.T) {
	config := liveLsLoadConfig(t, `
resource "random_id" "suffix" {
  byte_length = 4
}

resource "aws_s3_bucket" "uploads" {
  bucket = "acme-uploads-${random_id.suffix.hex}"
}
`)
	parse := func(s string) addrs.AbsResourceInstance {
		a, diags := addrs.ParseAbsResourceInstanceStr(s)
		if diags.HasErrors() {
			t.Fatal(diags.Err())
		}
		return a
	}
	bucket, suffix := parse("aws_s3_bucket.uploads"), parse("random_id.suffix")
	all := []identity.Resolution{
		{Addr: suffix, Class: identity.ClassRecordBacked},
		{Addr: bucket, Class: identity.ClassParentDerived, Formula: &identity.Formula{
			Parts: []identity.Part{
				{Literal: "acme-uploads-"},
				{Parent: &identity.ParentRef{Instance: suffix, Attr: "hex"}},
			},
			Parents: []addrs.AbsResourceInstance{suffix},
		}},
	}
	schemas := map[string]providers.Schema{
		"aws_s3_bucket": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":     {Type: cty.String, Computed: true},
			"bucket": {Type: cty.String, Optional: true},
			"tags":   {Type: cty.Map(cty.String), Optional: true},
		}}},
		"random_id": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id":  {Type: cty.String, Computed: true},
			"hex": {Type: cty.String, Computed: true},
		}}},
	}
	primary := addrs.AbsProviderConfig{Module: addrs.RootModule, Provider: addrs.NewDefaultProvider("aws")}
	records := func(recs map[string]projection.LocatedRecord) func(addrs.AbsResourceInstance) (projection.LocatedRecord, bool, error) {
		return func(a addrs.AbsResourceInstance) (projection.LocatedRecord, bool, error) {
			r, ok := recs[a.String()]
			return r, ok, nil
		}
	}

	// Stamped and recorded with its id: read by it.
	groups, unread, stamped := liveReleaseTargets(config, all, nil, primary, nil, schemas,
		records(map[string]projection.LocatedRecord{bucket.String(): {ImportID: "acme-uploads-1a2b3c4d"}}))
	found := false
	for _, g := range groups {
		for _, tg := range g.Targets {
			if tg.Marker == bucket.String() && tg.ImportID == "acme-uploads-1a2b3c4d" {
				found = true
			}
		}
	}
	if !found || len(unread) != 0 || len(stamped) != 0 {
		t.Fatalf("groups %+v unread %+v stamped %v, want the bucket read by its recorded id", groups, unread, stamped)
	}

	// A record with no id: unread, and stamped, so the records stay.
	_, unread, stamped = liveReleaseTargets(config, all, nil, primary, nil, schemas,
		records(map[string]projection.LocatedRecord{bucket.String(): {Components: map[string]string{"bucket": "x"}}}))
	if len(unread) != 1 || unread[0].Address != bucket.String() || !stamped[bucket.String()] {
		t.Fatalf("unread %+v stamped %v, want the bucket unread and stamped", unread, stamped)
	}

	// No record: never stamped by this estate; reported, and it does not
	// hold the records.
	_, unread, stamped = liveReleaseTargets(config, all, nil, primary, nil, schemas, records(nil))
	if len(unread) != 1 || stamped[bucket.String()] {
		t.Fatalf("unread %+v stamped %v, want the bucket unread and not stamped", unread, stamped)
	}
}
