// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"
	"testing"
)

// live-import -estate follows the configuration's estate the way plan and
// apply do (live_run_estate.go): a configuration that declares its estate
// keeps it, a flag naming another is refused before anything is read, and a
// name given to a root that declares none must agree with the tofu-estate
// tags its resources stamp. Every mode goes through the one helper, so a
// pairs approval cannot stamp a name the root's plans do not run under.

func liveImportRunEstateCloud() *importCloud {
	cloud := importNewCloud()
	cloud.put("aws_s3_bucket", "tofu-import-unit-data",
		map[string]string{"id": "tofu-import-unit-data", "bucket": "tofu-import-unit-data"},
		map[string]string{})
	return cloud
}

func TestLiveImport_estateFlagNamingAnotherIsRefused(t *testing.T) {
	for name, args := range map[string][]string{
		"-state": {"-state=import.tfstate"},
		"-ids":   {"-ids=pairs.jsonl"},
	} {
		t.Run(name, func(t *testing.T) {
			cloud := liveImportRunEstateCloud()
			c, done := newLiveImportCommandIn(t, "live-import-run-estate/declared", cloud.provider())
			code := c.Run(append([]string{"-no-color", "-estate=other-estate"}, args...))
			output := done(t)
			if code == 0 {
				t.Fatalf("exit 0 for -estate=other-estate under a live block naming declared-estate\nstdout:\n%s", output.Stdout())
			}
			if !strings.Contains(output.Stderr(), summaryRunEstateConflict) {
				t.Errorf("stderr does not carry %q:\n%s", summaryRunEstateConflict, output.Stderr())
			}
			if len(cloud.applied) != 0 {
				t.Errorf("a refused run wrote %v", cloud.applied)
			}
		})
	}
}

func TestLiveImport_estateFlagNamingTheDeclaredEstateRuns(t *testing.T) {
	cloud := liveImportRunEstateCloud()
	c, done := newLiveImportCommandIn(t, "live-import-run-estate/declared", cloud.provider())
	code := c.Run([]string{"-no-color", "-state=import.tfstate", "-estate=declared-estate"})
	output := done(t)
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
	}
	if !strings.Contains(output.Stdout(), `"declared-estate"`) {
		t.Errorf("the report does not name the declared estate:\n%s", output.Stdout())
	}
}

func TestLiveImport_estateFlagAgainstStampedTagsIsRefused(t *testing.T) {
	cloud := liveImportRunEstateCloud()
	c, done := newLiveImportCommandIn(t, "live-import-run-estate/tagged", cloud.provider())
	code := c.Run([]string{"-no-color", "-state=import.tfstate", "-estate=other-estate"})
	output := done(t)
	if code == 0 {
		t.Fatalf("exit 0 for -estate=other-estate on resources stamping tofu-estate = stamped-estate\nstdout:\n%s", output.Stdout())
	}
	if !strings.Contains(output.Stderr(), summaryRunEstateConflict) || !strings.Contains(output.Stderr(), "stamped-estate") {
		t.Errorf("stderr does not name the conflict:\n%s", output.Stderr())
	}
}
