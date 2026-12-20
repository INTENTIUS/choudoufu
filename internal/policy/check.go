// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Preflighter is an optional interface an [Evaluator] may implement to check,
// before any plan exists, what it can check without one: that the program it
// runs is installed, that its files parse. The caller calls Preflight once,
// before the plan, with the same Dir and Files Evaluate will get, and
// refuses the operation on an error. Evaluate must not rely on Preflight
// having run.
type Preflighter interface {
	Preflight(ctx context.Context, dir string, files []string) error
}

// Config is what the caller (the -policies and -policy-command flags) asks
// for.
type Config struct {
	// Dir is -policies, or "" when the flag was not given.
	Dir string

	// Command is -policy-command, or "" when the flag was not given.
	Command string

	// Kinds are the file kinds a directory may hold. A file whose name
	// matches no kind is not a policy file and is ignored.
	Kinds []Kind

	// NewCommand builds the command evaluator for Command.
	NewCommand func(command string) Evaluator
}

// Check is a policy check prepared from a [Config]: the directory has been
// read and every evaluator is known.
type Check struct {
	dir   string
	steps []step
}

type step struct {
	eval  Evaluator
	files []string
}

// Prepare reads the policy directory and builds the evaluators. It fails
// closed: a directory that is missing or holds no policy file, a policy file
// of a kind choudoufu does not evaluate, and an empty -policy-command are
// errors.
func Prepare(cfg Config) (*Check, error) {
	c := &Check{}
	if cfg.Dir != "" {
		dir, err := filepath.Abs(cfg.Dir)
		if err != nil {
			return nil, fmt.Errorf("-policies=%s: %w", cfg.Dir, err)
		}
		// The directory the flag names may itself be a symlink: resolve
		// it, so the walk reads what it points to. Symlinks inside it are
		// refused by the walk.
		resolved, err := filepath.EvalSymlinks(filepath.Clean(dir))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("the policy directory %s does not exist", cfg.Dir)
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read the policy directory %s: %w", cfg.Dir, err)
		}
		dir = resolved
		info, err := os.Stat(dir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("the policy directory %s does not exist", cfg.Dir)
		case err != nil:
			return nil, fmt.Errorf("cannot read the policy directory %s: %w", cfg.Dir, err)
		case !info.IsDir():
			return nil, fmt.Errorf("-policies names %s, which is not a directory", cfg.Dir)
		}
		byKind, err := findPolicyFiles(dir, cfg.Dir, cfg.Kinds)
		if err != nil {
			return nil, err
		}
		found := false
		var suffixes []string
		for i, k := range cfg.Kinds {
			suffixes = append(suffixes, "*"+k.Suffix)
			files := byKind[i]
			if len(files) == 0 {
				continue
			}
			found = true
			if k.New == nil {
				return nil, fmt.Errorf("this choudoufu does not evaluate *%s files, and the policy directory %s holds %s. It refuses the directory rather than ignore them", k.Suffix, cfg.Dir, listFiles(dir, files))
			}
			c.steps = append(c.steps, step{eval: k.New(), files: files})
		}
		if !found {
			return nil, fmt.Errorf("the policy directory %s holds no policy files (%s)", cfg.Dir, strings.Join(suffixes, ", "))
		}
		c.dir = dir
	}
	if cfg.Command != "" {
		if strings.TrimSpace(cfg.Command) == "" {
			return nil, errors.New("-policy-command is blank")
		}
		if cfg.NewCommand == nil {
			return nil, errors.New("no command evaluator is configured (this is a bug in choudoufu)")
		}
		c.steps = append(c.steps, step{eval: cfg.NewCommand(cfg.Command)})
	}
	if len(c.steps) == 0 {
		return nil, errors.New("no policy flag was given (this is a bug in choudoufu)")
	}
	return c, nil
}

// Evaluators returns the [Evaluator.Name] of each evaluator the check runs,
// in the order it runs them.
func (c *Check) Evaluators() []string {
	names := make([]string, 0, len(c.steps))
	for _, s := range c.steps {
		names = append(names, s.eval.Name())
	}
	return names
}

// Preflight runs each evaluator's [Preflighter], if it has one.
func (c *Check) Preflight(ctx context.Context) error {
	for _, s := range c.steps {
		p, ok := s.eval.(Preflighter)
		if !ok || len(s.files) == 0 {
			continue
		}
		if err := p.Preflight(ctx, c.dir, s.files); err != nil {
			return fmt.Errorf("%s: %w", s.eval.Name(), err)
		}
	}
	return nil
}

// Run evaluates every evaluator against the plan, in order, and returns all
// of their findings together. Every evaluator runs, so a denial from any of
// them refuses; the first error ends the run and is returned instead, since
// an operation is refused on it anyway.
//
// Neither the Result nor the error is redacted: see [Redactor].
func (c *Check) Run(ctx context.Context, planJSON []byte) (*Result, error) {
	doc, err := DecodePlan(planJSON)
	if err != nil {
		return nil, fmt.Errorf("the plan's JSON form does not decode: %w", err)
	}
	total := &Result{}
	for _, s := range c.steps {
		in := &Input{PlanJSON: planJSON, Plan: doc}
		if len(s.files) > 0 {
			in.Dir = c.dir
			in.Files = append([]string(nil), s.files...)
		}
		res, err := s.eval.Evaluate(ctx, in)
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.eval.Name(), err)
		}
		total.Add(res)
	}
	return total, nil
}

// FindFiles walks the directory dir names, which may itself be a symlink,
// and returns for each suffix the files under it whose names end in that
// suffix, sorted, with the refusals of a -policies directory: a missing
// directory, a symlink inside it, an entry that is not a regular file or a
// directory, and a suffix written in another case are errors.
func FindFiles(dir string, suffixes ...string) (map[string][]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(abs))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the directory %s does not exist", dir)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the directory %s: %w", dir, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("cannot read the directory %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	kinds := make([]Kind, len(suffixes))
	for i, s := range suffixes {
		kinds[i] = Kind{Suffix: s}
	}
	byKind, err := findPolicyFiles(resolved, dir, kinds)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for i, s := range suffixes {
		out[s] = byKind[i]
	}
	return out, nil
}

// findPolicyFiles walks dir, which messages call label, and returns, for each kind (by index), the
// files whose base name ends in its suffix, sorted. A file matches the kind
// with the longest suffix it ends in.
//
// It refuses, naming the entry, rather than skip a file it might be meant
// to read (GitHub issue #2485):
//
//   - a symlink anywhere under dir, to a file or a directory, since the walk
//     does not follow one and would leave out what it points to;
//   - any other entry that is neither a directory nor a regular file (a named
//     pipe, a socket, a device);
//   - a file whose name ends in a kind's suffix written in another case
//     (extra.Rego, b.Policy.hcl), which a case-sensitive match would skip.
func findPolicyFiles(dir, label string, kinds []Kind) (map[int][]string, error) {
	out := map[int][]string{}
	var problems []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			rel = path
		}
		switch t := d.Type(); {
		case t&fs.ModeSymlink != 0:
			problems = append(problems, fmt.Sprintf("%s is a symlink, which choudoufu does not follow", rel))
			return nil
		case d.IsDir():
			return nil
		case !t.IsRegular():
			problems = append(problems, fmt.Sprintf("%s is not a regular file", rel))
			return nil
		}
		name := d.Name()
		lower := strings.ToLower(name)
		best, bestLen := -1, 0
		folded, foldedLen := -1, 0
		for i, k := range kinds {
			if k.Suffix == "" {
				continue
			}
			if strings.HasSuffix(name, k.Suffix) && len(k.Suffix) > bestLen {
				best, bestLen = i, len(k.Suffix)
			}
			if strings.HasSuffix(lower, strings.ToLower(k.Suffix)) && len(k.Suffix) > foldedLen {
				folded, foldedLen = i, len(k.Suffix)
			}
		}
		if folded >= 0 && folded != best {
			// The longest suffix the name ends in, case aside, is not one
			// it ends in exactly.
			problems = append(problems, fmt.Sprintf("%s ends in %s in another case", rel, kinds[folded].Suffix))
			return nil
		}
		if best >= 0 {
			out[best] = append(out[best], path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("cannot read the policy directory %s: %w", label, err)
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, fmt.Errorf("the policy directory %s holds entries choudoufu would not read, and it refuses the directory rather than skip them: %s. Use regular files and directories, with policy suffixes in lower case", label, strings.Join(problems, "; "))
	}
	for _, files := range out {
		sort.Strings(files)
	}
	return out, nil
}

func listFiles(dir string, files []string) string {
	var names []string
	for _, f := range files {
		if rel, err := filepath.Rel(dir, f); err == nil {
			f = rel
		}
		names = append(names, f)
	}
	return strings.Join(names, ", ")
}
