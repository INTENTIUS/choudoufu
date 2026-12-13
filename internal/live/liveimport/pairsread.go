// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/configs"
)

// The pairs reader (GitHub issue #2446): `live-import -pairs-from=FILE`
// turns old CI log text, `show -json` output or an old state file into
// `pairs v1` lines for a person to review before they become a pairs file.
// It reads text and the
// configuration in the working folder, and prints; nothing else.
//
// A log is a claim about some deployment of some folder: a CI job's log often
// applies several folders, or one folder several times. So only addresses
// the folder's configuration declares are taken ([SelectDeclared]), and an
// address the log gives two ids for gives none ([PairsReading.Ambiguous]).
//
// A log line names an exact address, count index and for_each key
// included, and the state's id for it:
//
//	module.net.aws_vpc.main: Refreshing state... [id=vpc-0abc]
//	aws_s3_bucket.logs["eu"]: Creation complete after 2s [id=acme-logs-eu]
//	aws_instance.web[0]: Modifications complete after 1s [id=i-0abc]
//
// A logged id is the state's id attribute, which for some types is not the
// id the provider imports by (pkg/identity IDNotProvenWholeTypes); the
// write gate refuses such a pair, so the reader does not need to.

var (
	ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	logIDLine  = regexp.MustCompile(`: (Refreshing state\.\.\.|Creation complete after [^ \[]+|Modifications complete after [^ \[]+) \[id=(.*)\]\s*$`)
	logGone    = regexp.MustCompile(`: Destruction complete after [^ \[]+\s*$`)
)

// ReadPairsFrom reads pairs out of data, which is either `show -json`
// output (a JSON document) or log text. name is the file the data came from,
// written into each pair's "from". An address a log gives more than one id
// for is left out ([ReadPairsFile] says which).
func ReadPairsFrom(name string, data []byte) ([]Pair, error) {
	r, err := ReadPairsFile(name, data)
	if err != nil {
		return nil, err
	}
	return r.Pairs, nil
}

// PairsReading is what one file read for pairs gave.
type PairsReading struct {
	// Pairs is every address the file gives exactly one id for, in the
	// order the file first names them.
	Pairs []Pair
	// Lines is, by address, how many lines of the file name it with an id:
	// one per resource of a show -json document.
	Lines map[string]int
	// Ambiguous is every address a log gives more than one id for. None of
	// its ids is a pair: a log of several deployments of one folder names
	// each address once per deployment, and a replace names the old object
	// and the new one, and the order of the lines does not say which one
	// this folder's address holds.
	Ambiguous []AmbiguousRead
}

// AmbiguousRead is one address a log gives more than one id for.
type AmbiguousRead struct {
	Address string
	Addr    addrs.AbsResourceInstance
	// IDs are its distinct ids, in the order the log names them.
	IDs []string
	// From is the file, as a pair's "from" names it, without a line.
	From string
}

// ReadPairsFile reads pairs out of data, which is either `show -json` output
// or log text, and says what it left out.
func ReadPairsFile(name string, data []byte) (PairsReading, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed) {
		read := ReadPairsFromShowJSON
		if isStateFile(trimmed) {
			read = ReadPairsFromState
		}
		pairs, err := read(name, trimmed)
		if err != nil {
			return PairsReading{}, err
		}
		lines := map[string]int{}
		for _, p := range pairs {
			lines[p.Address]++
		}
		return PairsReading{Pairs: pairs, Lines: lines}, nil
	}
	return readLog(name, data)
}

// ReadPairsFromLog reads the pairs of log text: every managed resource line
// that names an id, one pair per address the log gives exactly one id for.
func ReadPairsFromLog(name string, data []byte) ([]Pair, error) {
	r, err := readLog(name, data)
	if err != nil {
		return nil, err
	}
	return r.Pairs, nil
}

// readLog reads every managed resource line of log text that names an id.
// An address named with one id, however many times, is a pair, from the last
// line that names it; a "Destruction complete" line after it drops it, since
// the object it named is gone. An address named with two or more ids is
// ambiguous and gives no pair.
func readLog(name string, data []byte) (PairsReading, error) {
	type seen struct {
		addr     addrs.AbsResourceInstance
		ids      []string
		lastLine int
		gone     bool
	}
	var order []string
	byAddr := map[string]*seen{}
	lines := map[string]int{}

	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := ansiEscape.ReplaceAllString(sc.Text(), "")
		if loc := logGone.FindStringIndex(line); loc != nil {
			if addr, ok := logAddress(line[:loc[0]]); ok {
				if s, ok := byAddr[addr.String()]; ok {
					s.gone = true
				}
			}
			continue
		}
		m := logIDLine.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		addr, ok := logAddress(line[:m[0]])
		if !ok {
			continue
		}
		id := strings.TrimSpace(line[m[4]:m[5]])
		if id == "" {
			continue
		}
		key := addr.String()
		s, ok := byAddr[key]
		if !ok {
			s = &seen{addr: addr}
			byAddr[key] = s
			order = append(order, key)
		}
		lines[key]++
		if !slices.Contains(s.ids, id) {
			s.ids = append(s.ids, id)
		}
		s.lastLine = lineNo
		s.gone = false
	}
	if err := sc.Err(); err != nil {
		return PairsReading{}, fmt.Errorf("%s: %w", name, err)
	}
	out := PairsReading{Lines: lines}
	for _, key := range order {
		s := byAddr[key]
		switch {
		case len(s.ids) > 1:
			out.Ambiguous = append(out.Ambiguous, AmbiguousRead{Address: key, Addr: s.addr, IDs: s.ids, From: PairFromLog + ":" + name})
		case s.gone:
		default:
			out.Pairs = append(out.Pairs, Pair{
				Address: key,
				ID:      s.ids[0],
				From:    fmt.Sprintf("%s:%s:%d", PairFromLog, name, s.lastLine),
				Addr:    s.addr,
			})
		}
	}
	return out, nil
}

// logAddress finds the managed resource instance address at the end of the
// text before a log line's verb. CI runners put a timestamp or a step name
// in front of it, so it tries every start after a space, leftmost first: the
// leftmost start that parses is the whole address, since a start inside a
// quoted key never parses.
func logAddress(prefix string) (addrs.AbsResourceInstance, bool) {
	prefix = strings.TrimRight(prefix, " ")
	for i := 0; i < len(prefix); i++ {
		if i > 0 && prefix[i-1] != ' ' && prefix[i-1] != '\t' {
			continue
		}
		cand := prefix[i:]
		if cand == "" || cand[0] == ' ' {
			continue
		}
		addr, diags := addrs.ParseAbsResourceInstanceStr(cand)
		if diags.HasErrors() {
			continue
		}
		if addr.Resource.Resource.Mode != addrs.ManagedResourceMode {
			return addrs.AbsResourceInstance{}, false
		}
		return addr, true
	}
	return addrs.AbsResourceInstance{}, false
}

type showJSONModule struct {
	Address   string `json:"address"`
	Resources []struct {
		Address string                     `json:"address"`
		Mode    string                     `json:"mode"`
		Values  map[string]json.RawMessage `json:"values"`
	} `json:"resources"`
	ChildModules []showJSONModule `json:"child_modules"`
}

type showJSONValues struct {
	RootModule *showJSONModule `json:"root_module"`
}

type showJSONDoc struct {
	Values     *showJSONValues `json:"values"`
	PriorState *struct {
		Values *showJSONValues `json:"values"`
	} `json:"prior_state"`
}

// ReadPairsFromShowJSON reads every managed resource with a string id out
// of `show -json` output: a state's (values) or a plan's (prior_state).
func ReadPairsFromShowJSON(name string, data []byte) ([]Pair, error) {
	var doc showJSONDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: not show -json output: %w", name, err)
	}
	values := doc.Values
	if values == nil && doc.PriorState != nil {
		values = doc.PriorState.Values
	}
	if values == nil || values.RootModule == nil {
		return nil, fmt.Errorf("%s: show -json output with no values.root_module (or prior_state.values.root_module); nothing to read", name)
	}
	var out []Pair
	var walk func(m *showJSONModule)
	walk = func(m *showJSONModule) {
		for _, r := range m.Resources {
			if r.Mode != "" && r.Mode != "managed" {
				continue
			}
			addr, diags := addrs.ParseAbsResourceInstanceStr(r.Address)
			if diags.HasErrors() || addr.Resource.Resource.Mode != addrs.ManagedResourceMode {
				continue
			}
			raw, ok := r.Values["id"]
			if !ok {
				continue
			}
			var id string
			if err := json.Unmarshal(raw, &id); err != nil || id == "" {
				continue
			}
			out = append(out, Pair{
				Address: addr.String(),
				ID:      id,
				From:    fmt.Sprintf("%s:%s", PairFromShowJSON, name),
				Addr:    addr,
			})
		}
		for i := range m.ChildModules {
			walk(&m.ChildModules[i])
		}
	}
	walk(values.RootModule)
	return out, nil
}

// stateFile is the part of a state file the reader looks at: each managed
// instance's address and its id attribute, and nothing else of it.
type stateFile struct {
	Version   *int `json:"version"`
	Resources []struct {
		Module    string `json:"module"`
		Mode      string `json:"mode"`
		Type      string `json:"type"`
		Name      string `json:"name"`
		Instances []struct {
			IndexKey   json.RawMessage `json:"index_key"`
			Attributes struct {
				ID json.RawMessage `json:"id"`
			} `json:"attributes"`
		} `json:"instances"`
	} `json:"resources"`
}

// isStateFile reports whether data is a state file rather than show -json
// output: a top-level version and resources list.
func isStateFile(data []byte) bool {
	var probe struct {
		Version   json.RawMessage `json:"version"`
		Resources json.RawMessage `json:"resources"`
	}
	return json.Unmarshal(data, &probe) == nil && probe.Version != nil && probe.Resources != nil
}

// ReadPairsFromState reads every managed instance with a string id out of a
// state file (format version 4), however old or partial: its address and
// its id attribute, never another value. The pair's "from" is
// state:<name>. An id from an old state is a claim like a logged one:
// pairing writes it only once the provider's read of it finds the object.
func ReadPairsFromState(name string, data []byte) ([]Pair, error) {
	var st stateFile
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s: not a state file: %w", name, err)
	}
	if st.Version == nil || *st.Version != 4 {
		v := "none"
		if st.Version != nil {
			v = fmt.Sprint(*st.Version)
		}
		return nil, fmt.Errorf("%s: a state file of format version %s; only version 4 is read", name, v)
	}
	var out []Pair
	for _, r := range st.Resources {
		if r.Mode != "managed" || r.Type == "" || r.Name == "" {
			continue
		}
		prefix := ""
		if r.Module != "" {
			prefix = r.Module + "."
		}
		for _, inst := range r.Instances {
			key := ""
			if k := bytes.TrimSpace(inst.IndexKey); len(k) > 0 && string(k) != "null" {
				var n int
				var s string
				switch {
				case json.Unmarshal(k, &n) == nil:
					key = addrs.IntKey(n).String()
				case json.Unmarshal(k, &s) == nil:
					key = addrs.StringKey(s).String()
				default:
					continue
				}
			}
			var id string
			if err := json.Unmarshal(inst.Attributes.ID, &id); err != nil || id == "" {
				continue
			}
			addr, diags := addrs.ParseAbsResourceInstanceStr(prefix + r.Type + "." + r.Name + key)
			if diags.HasErrors() || addr.Resource.Resource.Mode != addrs.ManagedResourceMode {
				continue
			}
			out = append(out, Pair{Address: addr.String(), ID: id, From: PairFromState + ":" + name, Addr: addr})
		}
	}
	return out, nil
}

// MergeReadPairs joins the pairs read from several sources in order,
// keeping the first of any two that name the same address and the same id.
// Two that disagree are both kept, so the review sees the disagreement and
// the pairs file parser refuses it until one is removed.
func MergeReadPairs(lists ...[]Pair) []Pair {
	seen := map[string]bool{}
	var out []Pair
	for _, list := range lists {
		for _, p := range list {
			key := p.Address + "\x00" + p.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
	}
	return out
}

// PairsSelection is what [SelectDeclared] takes from the files read, and
// what it leaves out and why.
type PairsSelection struct {
	// Pairs is every pair of an address the configuration declares, merged
	// across the files ([MergeReadPairs]).
	Pairs []Pair

	// UndeclaredLines counts the lines, over every file, that name an
	// address the configuration does not declare, and UndeclaredAddresses
	// those addresses. A log of a CI job that applied several folders names
	// every folder's resources; only this folder's are taken.
	UndeclaredLines     int
	UndeclaredAddresses int

	// Undetermined is every address on a block whose count or for_each
	// cannot be expanded from configuration, so whether the folder declares
	// it is not known; UndeterminedLines counts their lines. None is taken.
	Undetermined      []SelectedOut
	UndeterminedLines int

	// GeneratedLines counts the lines naming a value terraform generated,
	// which no cloud object holds: its logged id is not its value, so none
	// is taken. The value is read back out of what holds it.
	GeneratedLines int

	// Ambiguous is every declared (or undetermined) address a log gives
	// more than one id for. None of its ids is taken; pairing with a listing
	// settles it, or a hand line.
	Ambiguous []AmbiguousRead
}

// SelectedOut is one address left out, and why.
type SelectedOut struct {
	Address string
	Reason  string
}

// SelectDeclared keeps, of the files read, only the pairs of addresses the
// configuration in root declares ([CheckDeclared]: module paths, count
// indexes and for_each keys included), and counts the rest. An ambiguous
// address the configuration does not declare is counted with the
// undeclared, since it is no business of this folder.
func SelectDeclared(ctx context.Context, root *configs.Config, readings []PairsReading) PairsSelection {
	var out PairsSelection
	verdicts := map[string]DeclaredCheck{}
	check := func(addr addrs.AbsResourceInstance) DeclaredCheck {
		key := addr.String()
		if v, ok := verdicts[key]; ok {
			return v
		}
		v := CheckDeclared(ctx, root, addr)
		verdicts[key] = v
		return v
	}
	undeclared := map[string]bool{}
	undetermined := map[string]bool{}
	ambiguous := map[string]bool{}
	var lists [][]Pair
	for _, r := range readings {
		var kept []Pair
		for _, p := range r.Pairs {
			if recordBackedType(p.Addr.Resource.Resource.Type) {
				out.GeneratedLines += r.Lines[p.Address]
				continue
			}
			switch v := check(p.Addr); v.Verdict {
			case Declared:
				kept = append(kept, p)
			case DeclaredUndetermined:
				out.UndeterminedLines += r.Lines[p.Address]
				if !undetermined[p.Address] {
					undetermined[p.Address] = true
					out.Undetermined = append(out.Undetermined, SelectedOut{Address: p.Address, Reason: v.Reason})
				}
			default:
				out.UndeclaredLines += r.Lines[p.Address]
				undeclared[p.Address] = true
			}
		}
		for _, a := range r.Ambiguous {
			if recordBackedType(a.Addr.Resource.Resource.Type) {
				out.GeneratedLines += r.Lines[a.Address]
				continue
			}
			if check(a.Addr).Verdict == Undeclared {
				out.UndeclaredLines += r.Lines[a.Address]
				undeclared[a.Address] = true
				continue
			}
			if !ambiguous[a.Address+"\x00"+a.From] {
				ambiguous[a.Address+"\x00"+a.From] = true
				out.Ambiguous = append(out.Ambiguous, a)
			}
		}
		lists = append(lists, kept)
	}
	out.UndeclaredAddresses = len(undeclared)
	out.Pairs = MergeReadPairs(lists...)
	return out
}
