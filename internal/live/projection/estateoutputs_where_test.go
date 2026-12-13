// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package projection

import (
	"strings"
	"testing"

	"github.com/intentius/choudoufu/pkg/staterecord"
)

// An output with no record names the store the read went to, by kind and
// location, so a read sent to the wrong store says which one it was.
func TestReadEstateOutputsNotRecordedNamesTheStore(t *testing.T) {
	dir := t.TempDir()
	raw, err := staterecord.NewLocalStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	// As a run opens it: under the run cache.
	cached := staterecord.NewRunCache(raw, "")
	_, diags := ReadEstateOutputs(t.Context(), EstateOutputsSource{Store: cached, Estate: "app", StoreType: "local"}, "network", []string{"vpc_id"})
	desc := onlyError(t, diags)
	if desc.Summary != SummaryEstateOutputNotRecorded || !strings.Contains(desc.Detail, "read from the local directory "+dir) {
		t.Errorf("the refusal does not name the store it read:\n%s", desc.Detail)
	}

	// A store that cannot say where it is is named by its record_store
	// kind.
	wrapped := struct{ staterecord.Store }{raw}
	_, diags = ReadEstateOutputs(t.Context(), EstateOutputsSource{Store: wrapped, Estate: "app", StoreType: "gcs"}, "network", []string{"vpc_id"})
	if desc := onlyError(t, diags); !strings.Contains(desc.Detail, `read from this run's record_store "gcs"`) {
		t.Errorf("the refusal does not name the store's kind:\n%s", desc.Detail)
	}
}

// Every store says where it is without a credential.
func TestEveryStoreSaysWhereItIs(t *testing.T) {
	for _, s := range []staterecord.Store{
		&staterecord.LocalStore{}, &staterecord.S3Store{}, &staterecord.KubernetesStore{}, &staterecord.AzureBlobStore{}, &staterecord.GCSStore{},
	} {
		if _, ok := s.(staterecord.Located); !ok {
			t.Errorf("%T does not say where it is", s)
		}
	}
}
