// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package policyexec runs the programs the policy evaluators use (opa, and
// the -policy-command), so that a time limit or an interrupt stops the
// program and everything it started.
package policyexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"time"
)

// MaxOutput is the most a program may print on stdout. A plan's verdict is
// small; a program that prints more than this is not printing one.
const MaxOutput = 64 << 20

// Outcome is what a finished, stopped or failed run produced.
type Outcome struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int // -1 when the program did not exit on its own
	// TooMuch is set when stdout passed MaxOutput.
	TooMuch bool
	// Err is set when the program could not be started, or did not exit on
	// its own (ctx ended it); ExitCode is then -1.
	Err error
	// LeftChild is set when the program exited and left a process it
	// started still running: in its process group, or holding its output
	// open past the program's exit. Run has stopped it. ExitCode is the
	// program's own.
	LeftChild bool
}

// Run runs cmd with stdin as its standard input. The program leads a
// process group of its own, and Run stops that group on every way the run
// ends: when ctx is done, and after the program exits, so nothing it started
// outlives it. A process left behind is reported in [Outcome.LeftChild].
func Run(ctx context.Context, cmd *exec.Cmd, stdin []byte) Outcome {
	var stdout limitedBuffer
	var stderr tailBuffer
	stdout.max = MaxOutput
	stderr.max = 16 << 10
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	setProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second

	if err := cmd.Start(); err != nil {
		return Outcome{ExitCode: -1, Err: err}
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			killProcessGroup(cmd)
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	// A child that held stdout or stderr open past the program's exit makes
	// Wait give up after WaitDelay; one that let go of them may still run.
	left := errors.Is(err, exec.ErrWaitDelay) || groupLeftBehind(cmd)
	killProcessGroup(cmd)

	out := Outcome{Stdout: stdout.buf.Bytes(), Stderr: stderr.Bytes(), TooMuch: stdout.over}
	if ctx.Err() != nil {
		out.ExitCode = -1
		out.Err = ctx.Err()
		return out
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		out.ExitCode = 0
	case errors.As(err, &exitErr) && exitErr.Exited():
		out.ExitCode = exitErr.ExitCode()
	case errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Exited():
		out.ExitCode = cmd.ProcessState.ExitCode()
	default:
		out.ExitCode = -1
		out.Err = err
	}
	out.LeftChild = left
	return out
}

// limitedBuffer keeps the first max bytes written to it and records that
// more came.
type limitedBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room < len(p) {
		b.over = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	buf []byte
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte { return b.buf }

var _ io.Writer = (*limitedBuffer)(nil)
var _ io.Writer = (*tailBuffer)(nil)
