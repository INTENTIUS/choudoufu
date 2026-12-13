// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command/views"
)

// GitHub issue #2445: the stock ending. live-import-basic has no live
// block, no estate file and no record store, as a root that only wants its
// state back has none. The read-only -ids runs work there; -approve still
// needs an estate.

const importsTestPairs = `{"pairs":"v1"}
{"address":"aws_s3_bucket.data","id":"tofu-import-unit-data","from":"hand"}
{"address":"aws_s3_bucket.ghost","id":"tofu-import-unit-ghost","from":"hand"}
`

func importsTestCloud() *importCloud {
	cloud := importNewCloud()
	cloud.put("aws_s3_bucket", "tofu-import-unit-data",
		map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
		map[string]string{})
	cloud.put("aws_s3_bucket", "tofu-import-unit-ghost",
		map[string]string{"id": "tofu-import-unit-ghost", "bucket": "tofu-import-unit-ghost"},
		map[string]string{})
	return cloud
}

func writeImportsTestPairs(t *testing.T) {
	t.Helper()
	if err := os.WriteFile("pairs.jsonl", []byte(importsTestPairs), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLiveImport_importsOutWithNoEstateOrRecordStore(t *testing.T) {
	cloud := importsTestCloud()
	c, done := newLiveImportCommand(t, cloud)
	writeImportsTestPairs(t)

	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-imports-out=imports.tf"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}
	got, err := os.ReadFile("imports.tf")
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	for _, want := range []string{"from pairs.jsonl", "to = aws_s3_bucket.data", `id = "tofu-import-unit-data"`} {
		if !strings.Contains(text, want) {
			t.Errorf("imports.tf does not contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "ghost") || strings.Count(text, "import {") != 1 {
		t.Errorf("imports.tf has a block for the undeclared pair, or not exactly one block:\n%s", text)
	}
	for _, want := range []string{"Wrote 1 import block(s) to imports.tf; 1 pair(s) left out", "REFUSED (1)", "IMPORT (1)", "no create, destroy or replace"} {
		if !strings.Contains(output.Stdout(), want) {
			t.Errorf("the report does not contain %q:\n%s", want, output.Stdout())
		}
	}
	if strings.Contains(output.All(), "No estate declared") {
		t.Errorf("an -imports-out run warns about the estate:\n%s", output.All())
	}
	if len(cloud.applied) != 0 {
		t.Errorf("an -imports-out run wrote %v", cloud.applied)
	}
	if tags := cloud.tagsOf("aws_s3_bucket", "tofu-import-unit-data"); len(tags) != 0 {
		t.Errorf("an -imports-out run tagged the bucket: %v", tags)
	}
}

func TestLiveImport_importsOutJSON(t *testing.T) {
	c, done := newLiveImportCommand(t, importsTestCloud())
	writeImportsTestPairs(t)

	code := c.Run([]string{"-no-color", "-json", "-ids=pairs.jsonl", "-imports-out=imports.tf"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit %d\nstderr:\n%s", code, output.Stderr())
	}
	var doc views.LiveImportIDsDocument
	if err := json.Unmarshal([]byte(output.Stdout()), &doc); err != nil {
		t.Fatalf("%s\n%s", err, output.Stdout())
	}
	if doc.Format != "v1" || doc.Imports == nil || doc.Imports.File != "imports.tf" || doc.Imports.Blocks != 1 || doc.Imports.LeftOut != 1 || doc.Wrote {
		t.Errorf("document = %+v, imports %+v", doc, doc.Imports)
	}
}

func TestLiveImport_idsDryRunWithNoEstate(t *testing.T) {
	cloud := importsTestCloud()
	c, done := newLiveImportCommand(t, cloud)
	writeImportsTestPairs(t)

	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}
	// Warnings print with the report, on stdout.
	if !strings.Contains(output.Stdout(), "No estate declared") {
		t.Errorf("the dry run does not say its estate is a label:\n%s", output.Stdout())
	}
	if len(cloud.applied) != 0 {
		t.Errorf("a dry run wrote %v", cloud.applied)
	}
}

// The -approve path is unchanged: with no estate it still refuses, and
// writes nothing.
func TestLiveImport_idsApproveStillNeedsAnEstate(t *testing.T) {
	cloud := importsTestCloud()
	c, done := newLiveImportCommand(t, cloud)
	writeImportsTestPairs(t)

	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-approve"})
	output := done(t)
	if code == 0 {
		t.Fatalf("exit 0 for -approve with no estate\nstdout:\n%s", output.Stdout())
	}
	if !strings.Contains(output.Stderr(), "No estate named") {
		t.Errorf("stderr does not refuse on the estate:\n%s", output.Stderr())
	}
	if len(cloud.applied) != 0 {
		t.Errorf("a refused run wrote %v", cloud.applied)
	}
}

// A root whose only state block is a cloud block on a host that does not
// resolve, with no estate file: the dry run and -imports-out never reach
// the backend. -approve still refuses for want of an estate.
func TestLiveImport_cloudBlockRootReadOnly(t *testing.T) {
	for name, args := range map[string][]string{
		"dry run":      {"-ids=pairs.jsonl"},
		"-imports-out": {"-ids=pairs.jsonl", "-imports-out=imports.tf"},
	} {
		t.Run(name, func(t *testing.T) {
			cloud := importsTestCloud()
			c, done := newLiveImportCommandIn(t, "live-import-cloud-block", cloud.provider())
			writeImportsTestPairs(t)
			code := c.Run(append([]string{"-no-color"}, args...))
			output := done(t)
			if code != 0 {
				t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
			}
			if strings.Contains(output.All(), "platform.invalid") {
				t.Errorf("the run reached for the cloud block's host:\n%s", output.All())
			}
			if len(cloud.applied) != 0 {
				t.Errorf("a read-only run wrote %v", cloud.applied)
			}
		})
	}
}

// -imports-out never replaces a file it did not write.
func TestLiveImport_importsOutRefusesAForeignFile(t *testing.T) {
	cloud := importsTestCloud()
	c, done := newLiveImportCommand(t, cloud)
	writeImportsTestPairs(t)
	const foreign = "resource \"aws_s3_bucket\" \"keep\" {}\n"
	if err := os.WriteFile("imports.tf", []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}

	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-imports-out=imports.tf"})
	output := done(t)
	if code != 1 {
		t.Fatalf("exit %d, want 1\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}
	got, err := os.ReadFile("imports.tf")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != foreign {
		t.Fatalf("the foreign file was changed:\n%s", got)
	}
	msg := strings.Join(strings.Fields(output.Stderr()), " ")
	if !strings.Contains(msg, "imports.tf exists") || !strings.Contains(msg, "Choose another name, or move the file.") {
		t.Errorf("refusal does not name the file and the remedy:\n%s", output.Stderr())
	}
}

func TestLiveImport_importsOutReplacesItsOwnFile(t *testing.T) {
	cloud := importsTestCloud()
	c, done := newLiveImportCommand(t, cloud)
	writeImportsTestPairs(t)
	earlier := "# Written by choudoufu live-import -imports-out from old.jsonl.\n\nimport {\n  to = aws_s3_bucket.old\n  id = \"old\"\n}\n"
	if err := os.WriteFile("imports.tf", []byte(earlier), 0o600); err != nil {
		t.Fatal(err)
	}

	code := c.Run([]string{"-no-color", "-ids=pairs.jsonl", "-imports-out=imports.tf"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}
	got, err := os.ReadFile("imports.tf")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "from pairs.jsonl") || strings.Contains(string(got), "aws_s3_bucket.old") {
		t.Fatalf("its own earlier file was not replaced:\n%s", got)
	}
}
