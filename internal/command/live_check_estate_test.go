// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/arguments"
)

// live-check -estate names the estate of a live root whose configuration
// declares none, with the rules -estate has on plan (live_run_estate.go):
// one directory run as several instances is checked once per instance and
// reported under that instance's name.

type liveCheckEstateDoc struct {
	Estate       string `json:"estate"`
	EstateSource string `json:"estate_source"`
	RecordStore  *struct {
		Prefix string `json:"prefix"`
	} `json:"record_store"`
}

func runLiveCheck(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	c, done := newLiveCheckCommand(t)
	code := c.Run(args)
	out := done(t)
	return code, out.Stdout(), out.Stderr()
}

func TestLiveCheckEstate_parsesTheFlag(t *testing.T) {
	args, diags := arguments.ParseLiveCheck([]string{"-json", "-estate=web-blue", "some/dir"})
	if diags.HasErrors() {
		t.Fatalf("parse failed: %s", diags.Err())
	}
	if args.Estate != "web-blue" || args.Dir != "some/dir" || !args.JSON {
		t.Errorf("parsed %+v, want estate web-blue, dir some/dir and -json", args)
	}
}

// TestLiveCheckEstate_namesAnUndeclaredEstate: two instances of one
// directory whose live block declares no estate each get a document under
// their own name, from the flag, with the record store prefix to match.
func TestLiveCheckEstate_namesAnUndeclaredEstate(t *testing.T) {
	dir := unnamedEstateFixture(t, "")
	for _, estate := range []string{"web-blue", "web-green"} {
		t.Run(estate, func(t *testing.T) {
			_, stdout, stderr := runLiveCheck(t, "-json", "-estate="+estate, dir)
			var doc liveCheckEstateDoc
			if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
				t.Fatalf("stdout is not one JSON document: %s\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
			}
			if doc.Estate != estate {
				t.Errorf("estate = %q, want %q", doc.Estate, estate)
			}
			if doc.EstateSource != "flag" {
				t.Errorf("estate_source = %q, want \"flag\"", doc.EstateSource)
			}
			if doc.RecordStore == nil || !strings.Contains(doc.RecordStore.Prefix, estate) {
				t.Errorf("record_store = %+v, want a prefix under %q", doc.RecordStore, estate)
			}
		})
	}
}

// TestLiveCheckEstate_withoutTheFlagKeepsThePathName: the same directory
// with no -estate is reported under the name its path gives, as before.
func TestLiveCheckEstate_withoutTheFlagKeepsThePathName(t *testing.T) {
	dir := unnamedEstateFixture(t, "")
	_, stdout, _ := runLiveCheck(t, "-json", dir)
	var doc liveCheckEstateDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %s\n%s", err, stdout)
	}
	if doc.EstateSource == "flag" {
		t.Errorf("estate_source is \"flag\" with no -estate")
	}
}

// TestLiveCheckEstate_declaredEstateKeepsItsName: a live block that declares
// its estate accepts the same name and refuses another, with plan's summary.
func TestLiveCheckEstate_declaredEstateKeepsItsName(t *testing.T) {
	t.Run("same name", func(t *testing.T) {
		_, stdout, stderr := runLiveCheck(t, "-json", "-estate=live-unit", approvalFixture(t, ""))
		var doc liveCheckEstateDoc
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("stdout is not one JSON document: %s\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		if doc.Estate != "live-unit" {
			t.Errorf("estate = %q, want live-unit", doc.Estate)
		}
		if doc.EstateSource == "flag" {
			t.Errorf("estate_source = \"flag\" for an estate the live block declares")
		}
	})
	t.Run("another name", func(t *testing.T) {
		code, stdout, stderr := runLiveCheck(t, "-json", "-estate=somewhere-else", approvalFixture(t, ""))
		if code != 1 {
			t.Fatalf("exit code %d, want 1\nstdout:\n%s", code, stdout)
		}
		if !strings.Contains(stderr, summaryRunEstateConflict) {
			t.Errorf("wrong diagnostic:\n%s", stderr)
		}
		if strings.TrimSpace(stdout) != "" {
			t.Errorf("a refused -estate printed a report:\n%s", stdout)
		}
	})
}

// TestLiveCheckEstate_stampedTagsDeclareTheEstate: a configuration that
// stamps its own tofu-estate tag keeps that name.
func TestLiveCheckEstate_stampedTagsDeclareTheEstate(t *testing.T) {
	dir := unnamedEstateFixture(t, "resource \"aws_s3_bucket\" \"data\" {\n  bucket = \"tofu-live-unit-data\"\n  tags = {\n    \"tofu-estate\" = \"live-unit\"\n  }\n}")
	code, stdout, stderr := runLiveCheck(t, "-json", "-estate=somewhere-else", dir)
	if code != 1 {
		t.Fatalf("exit code %d, want 1\nstdout:\n%s", code, stdout)
	}
	if !strings.Contains(stderr, summaryRunEstateConflict) {
		t.Errorf("wrong diagnostic:\n%s", stderr)
	}
}

// TestLiveCheckEstate_needsALiveBlock: a configuration with no live block and
// no estate.chdf.hcl is refused by name, as plan refuses it.
func TestLiveCheckEstate_needsALiveBlock(t *testing.T) {
	td := t.TempDir()
	testCopyDir(t, testFixturePath("live-plan"), td)
	code, stdout, stderr := runLiveCheck(t, "-json", "-estate=live-unit", td)
	if code != 1 {
		t.Fatalf("exit code %d, want 1\nstdout:\n%s", code, stdout)
	}
	if !strings.Contains(stderr, "-estate needs a live block") {
		t.Errorf("wrong diagnostic:\n%s", stderr)
	}
}
