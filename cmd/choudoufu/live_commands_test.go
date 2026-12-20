// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/intentius/choudoufu/internal/command"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/command/workdir"
	"github.com/intentius/choudoufu/internal/terminal"
)

// liveCommandNames are this fork's live-* commands (and investigate, mcp).
// The CLI is commandMain's urfave/cli tree, built from
// command.RootCommander; upstream removed the legacy mitchellh/cli commands
// map in 1.14, so RootCommander is the only place each has to be reachable.
var liveCommandNames = []string{"live-check", "live-plan", "live-mv", "live-import", "live-ls", "live-bucket", "live-cluster", "live-summary", "live-sweep-secrets", "live-affected", "live-cone", "live-history", "live-graph", "live-plan-set", "live-release", "live-waves", "live-wave-apply", "investigate", "mcp", "policy-check", "policy-test"}

// TestCommandMainRoutesLiveCommands is the routing half of GitHub issue
// #1778's step 3 test (internal/command's TestNewCLIDispatchesLiveCommands
// is the execution half, with test providers this package cannot inject).
// It goes through commandMain's own pieces: detectSubcommand, which decides
// which command's environment arguments apply, and commandToCli, which
// builds the urfave/cli tree commandMain runs. A name missing from
// RootCommander is the root command with one leftover argument here, which
// commandMain answers with "no command named" and os.Exit, so the routing is
// asserted before anything is run.
func TestCommandMainRoutesLiveCommands(t *testing.T) {
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })

	for _, name := range liveCommandNames {
		var help, version bool
		var chdir string
		os.Args = []string{"choudoufu", name}
		if got := detectSubcommand(command.RootCommander(&help, &version, &chdir)); got != name {
			t.Errorf("the new CLI routes %q to %q, so the default CLI cannot run it", name, got)
		}
	}
}

// TestCommandMainRunsLiveCommands runs commands end to end through
// commandToCli, the function commandMain hands os.Args to, over the
// live-block fixture: live-check -json, which needs neither a cloud nor a
// provider, and force-unlock, which liveCommandGuard must refuse before
// any backend is opened.
func TestCommandMainRunsLiveCommands(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join("..", "..", "internal", "command", "testdata", "live-block"))
	if err != nil {
		t.Fatal(err)
	}

	run := func(t *testing.T, args ...string) (int, *terminal.TestOutput) {
		t.Helper()
		td := t.TempDir()
		data, err := os.ReadFile(filepath.Join(fixture, "main.tf"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(td, "main.tf"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(td)

		streams, done := terminal.StreamsForTesting(t)
		meta := func() (command.Meta, int) {
			return command.Meta{
				WorkingDir: workdir.NewDir("."),
				View:       views.NewView(streams),
			}, 0
		}

		var help, version bool
		var chdir string
		root := commandToCli("", command.RootCommander(&help, &version, &chdir), meta)
		runErr := root.Run(context.Background(), append([]string{"choudoufu"}, args...))
		output := done(t)
		if runErr == nil {
			return 0, output
		}
		if code, ok := runErr.(ExitCodeError); ok {
			return int(code), output
		}
		t.Fatalf("running %v: %s", args, runErr)
		return 0, nil
	}

	t.Run("live-check -json runs", func(t *testing.T) {
		code, output := run(t, "live-check", "-json")
		if code != 0 {
			t.Fatalf("exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
		}
		if !strings.Contains(output.Stdout(), `"schemas"`) {
			t.Errorf("live-check -json did not print its roster document:\n%s", output.Stdout())
		}
	})

	t.Run("force-unlock is refused under a live block", func(t *testing.T) {
		code, output := run(t, "force-unlock", "-no-color", "-force", "some-lock-id")
		if code != 1 {
			t.Fatalf("exit code %d, want 1\nstdout:\n%s\nstderr:\n%s", code, output.Stdout(), output.Stderr())
		}
		if got := output.Stderr(); !strings.Contains(got, "There is no lock to force open") {
			t.Errorf("force-unlock was not refused by the live-markers guard:\n%s", got)
		}
	})
}

// GitHub issue #2488: a usage error from policy-check goes to stderr and
// leaves stdout empty, since under -json stdout is the result document and
// an error prints none (INTENTIUS/terragucci#1578). Other commands print
// their usage on stdout as they always have.
func TestPolicyCheckUsageErrorsGoToStderr(t *testing.T) {
	run := func(t *testing.T, args ...string) (int, string, string) {
		t.Helper()
		t.Chdir(t.TempDir())
		// Usage text is written to the process's own stdout and stderr, not
		// the view's streams, so capture those.
		outF, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
		if err != nil {
			t.Fatal(err)
		}
		errF, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
		if err != nil {
			t.Fatal(err)
		}
		oldOut, oldErr := os.Stdout, os.Stderr
		os.Stdout, os.Stderr = outF, errF
		defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()

		streams, done := terminal.StreamsForTesting(t)
		meta := func() (command.Meta, int) {
			return command.Meta{WorkingDir: workdir.NewDir("."), View: views.NewView(streams)}, 0
		}
		var help, version bool
		var chdir string
		root := commandToCli("", command.RootCommander(&help, &version, &chdir), meta)
		runErr := root.Run(context.Background(), append([]string{"choudoufu"}, args...))
		view := done(t)
		os.Stdout, os.Stderr = oldOut, oldErr
		_ = outF.Close()
		_ = errF.Close()
		stdout, _ := os.ReadFile(outF.Name())
		stderr, _ := os.ReadFile(errF.Name())
		code := 0
		if runErr != nil {
			c, ok := runErr.(ExitCodeError)
			if !ok {
				t.Fatalf("running %v: %s", args, runErr)
			}
			code = int(c)
		}
		return code, string(stdout) + view.Stdout(), string(stderr) + view.Stderr()
	}

	for name, args := range map[string][]string{
		"an unknown flag":       {"policy-check", "-bogus", "-json"},
		"a flag with no value":  {"policy-check", "-json", "-policies"},
		"a bad boolean":         {"policy-check", "-json=maybe", "-policy-command=true"},
		"an unknown flag alone": {"policy-check", "-bogus"},
	} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := run(t, args...)
			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if stdout != "" {
				t.Errorf("stdout is not empty:\n%s", stdout)
			}
			if !strings.Contains(stderr, "Usage: choudoufu [global options] policy-check") {
				t.Errorf("stderr has no usage:\n%s", stderr)
			}
		})
	}

	t.Run("plan still prints its usage on stdout", func(t *testing.T) {
		code, stdout, _ := run(t, "plan", "-bogus")
		if code != 1 || !strings.Contains(stdout, "Usage: choudoufu [global options] plan") {
			t.Errorf("exit %d, stdout:\n%s", code, stdout)
		}
	})
}
