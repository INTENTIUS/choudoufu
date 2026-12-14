// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/intentius/choudoufu/internal/addrs"
)

// The pairs file (GitHub issue #2446), `pairs v1`: JSON Lines, a first line
// {"pairs":"v1"}, then one resource per line naming its address and the id
// its provider imports it by, with an optional "from" saying where the pair
// came from:
//
//	{"pairs":"v1"}
//	{"address":"module.net.aws_vpc.main","id":"vpc-0abc","from":"log:ci.log:42"}
//	{"address":"aws_s3_bucket.logs[\"eu\"]","id":"acme-logs-eu","from":"hand"}
//
// A line may name its id by reference in place of writing it, with
// "value_from" and no "id": "env:<NAME>" (the environment variable NAME of
// the -ids run holds the id) or "holder" (the run reads the generated value
// back out of the paired object that holds it, [deriveGenerated]). Either
// way the id is resolved in memory on every run and never written to the
// file, a report or an import block. The format version stays v1: the
// field is an addition, and every line written before it reads the same.
//
//	{"address":"random_password.signing","value_from":"holder","from":"hand"}
//	{"address":"random_password.admin","value_from":"env:ADMIN_PASSWORD","from":"hand"}
//
// It is the approved artifact for adopting a root whose state cannot be
// read. The file is refused whole when a line does not parse, when the
// header is missing, or when one address or one object (a type and an id)
// appears twice: which of two lines is right is a question only the person
// who wrote them can answer.

// PairsFormatVersion is the header value this package reads and writes.
const PairsFormatVersion = "v1"

// The "from" kinds a pair may name.
const (
	PairFromLog      = "log"
	PairFromShowJSON = "show-json"
	// PairFromState is an id an old state file holds for the address: a
	// stale or partial state, or one of another deployment. Pairing takes
	// it as evidence the provider's read must confirm, and writes it again
	// only when the read does.
	PairFromState = "state"
	PairFromIndex = "index"
	PairFromHand  = "hand"
	// PairFromConfig is a pair pairing wrote on an import id rendered from
	// configuration (and the paired objects it reads), with no listed
	// object behind it. Like an index pair, a re-run writes it again.
	PairFromConfig = "config"
)

// regeneratedPair reports whether p is a line pairing writes itself, which
// a re-run replaces rather than keeps.
func regeneratedPair(p Pair) bool {
	k := p.FromKind()
	return k == PairFromIndex || k == PairFromConfig || k == PairFromState
}

// readFromSource reports whether p's id was read out of a log, show -json
// output or an old state file: the state's id attribute, from some
// deployment of some folder.
func readFromSource(p Pair) bool {
	k := p.FromKind()
	return k == PairFromLog || k == PairFromShowJSON || k == PairFromState
}

// Pair is one line of a pairs file.
type Pair struct {
	// Address is the resource instance address, as written in the file.
	Address string `json:"address"`
	// ID is the id the provider imports the object by. Empty in the file
	// when ValueFrom names it; [RatifyPairs] resolves it in memory.
	ID string `json:"id,omitempty"`
	// From says where the pair came from: "log:<file>:<line>",
	// "show-json:<file>", "state:<file>", "index:<node id>" or "hand". Empty when the file
	// does not say.
	From string `json:"from,omitempty"`
	// ValueFrom names where the id is read on each run, in place of ID:
	// "env:<NAME>" or "holder" ([PairValueFromEnv], [PairValueFromHolder]).
	ValueFrom string `json:"value_from,omitempty"`

	// Addr is Address parsed. Line is the pair's line in the file, counted
	// from 1. Neither is written back out.
	Addr addrs.AbsResourceInstance `json:"-"`
	Line int                       `json:"-"`
}

// The "value_from" forms a pair may name.
const (
	// PairValueFromEnv is "env:<NAME>": the environment variable NAME of the
	// -ids run holds the id.
	PairValueFromEnv = "env"
	// PairValueFromHolder is "holder": the id is the generated value the
	// run reads back out of the paired object that holds it.
	PairValueFromHolder = "holder"
)

// ValueFromEnv is the environment variable a pair's "value_from" names,
// and whether it names one.
func (p Pair) ValueFromEnv() (string, bool) {
	kind, name, ok := strings.Cut(p.ValueFrom, ":")
	return name, ok && kind == PairValueFromEnv && name != ""
}

// envName is an environment variable name a pair may name.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validValueFrom checks a pair's "value_from".
func validValueFrom(v string) error {
	if v == PairValueFromHolder {
		return nil
	}
	if kind, name, ok := strings.Cut(v, ":"); ok && kind == PairValueFromEnv && envName.MatchString(name) {
		return nil
	}
	return fmt.Errorf("value_from %q is not one of env:<NAME> or holder", v)
}

// FromKind is the kind part of From: one of the PairFrom constants, or ""
// when From is empty.
func (p Pair) FromKind() string {
	if p.From == PairFromHand {
		return PairFromHand
	}
	kind, _, _ := strings.Cut(p.From, ":")
	return kind
}

// PairsFile is a parsed pairs file.
type PairsFile struct {
	// Path is the file the pairs were read from, for the report.
	Path  string
	Pairs []Pair
}

// OpenPairs reads and parses the pairs file at path.
func OpenPairs(path string) (*PairsFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	pf, err := ParsePairs(path, f)
	if err != nil {
		return nil, err
	}
	return pf, nil
}

type pairsHeader struct {
	Pairs string `json:"pairs"`
}

// ParsePairs parses a pairs file. name is used in error messages and kept as
// the file's Path.
func ParsePairs(name string, r io.Reader) (*PairsFile, error) {
	out := &PairsFile{Path: name}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	sawHeader := false
	addresses := map[string]int{}
	objects := map[string]int{}
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if !sawHeader {
			var h pairsHeader
			if err := strictUnmarshal(line, &h); err != nil || h.Pairs == "" {
				return nil, fmt.Errorf("%s:%d: the first line of a pairs file is {\"pairs\":%q}", name, lineNo, PairsFormatVersion)
			}
			if h.Pairs != PairsFormatVersion {
				return nil, fmt.Errorf("%s:%d: pairs format %q is not one this version reads; it reads %q", name, lineNo, h.Pairs, PairsFormatVersion)
			}
			sawHeader = true
			continue
		}

		var p Pair
		if err := strictUnmarshal(line, &p); err != nil {
			return nil, fmt.Errorf("%s:%d: not a pair: %s", name, lineNo, err)
		}
		p.Line = lineNo
		if p.Address == "" {
			return nil, fmt.Errorf("%s:%d: the pair names no address", name, lineNo)
		}
		switch {
		case p.ValueFrom != "" && p.ID != "":
			return nil, fmt.Errorf("%s:%d: the pair for %s gives both id and value_from; a line gives one of them", name, lineNo, p.Address)
		case p.ValueFrom != "":
			if err := validValueFrom(p.ValueFrom); err != nil {
				return nil, fmt.Errorf("%s:%d: %s", name, lineNo, err)
			}
		case p.ID == "":
			return nil, fmt.Errorf("%s:%d: the pair for %s names no id", name, lineNo, p.Address)
		}
		addr, diags := addrs.ParseAbsResourceInstanceStr(p.Address)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s:%d: %q is not a resource instance address: %s", name, lineNo, p.Address, diags.Err())
		}
		p.Addr = addr
		if err := validFrom(p.From); err != nil {
			return nil, fmt.Errorf("%s:%d: %s", name, lineNo, err)
		}

		key := addr.String()
		if first, dup := addresses[key]; dup {
			return nil, fmt.Errorf("%s:%d: %s is paired twice, here and on line %d; one address names one object", name, lineNo, key, first)
		}
		addresses[key] = lineNo
		if p.ValueFrom == "" {
			obj := addr.Resource.Resource.Type + "\x00" + p.ID
			if first, dup := objects[obj]; dup {
				return nil, fmt.Errorf("%s:%d: %s id %q is paired twice, here and on line %d; one object takes one address", name, lineNo, addr.Resource.Resource.Type, p.ID, first)
			}
			objects[obj] = lineNo
		}

		out.Pairs = append(out.Pairs, p)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if !sawHeader {
		return nil, fmt.Errorf("%s: the file is empty; a pairs file starts with {\"pairs\":%q}", name, PairsFormatVersion)
	}
	return out, nil
}

// validFrom checks a pair's "from" against the kinds.
func validFrom(from string) error {
	if from == "" || from == PairFromHand || from == PairFromConfig {
		return nil
	}
	kind, rest, ok := strings.Cut(from, ":")
	if !ok || rest == "" {
		return fmt.Errorf("from %q is not one of log:<file>:<line>, show-json:<file>, state:<file>, index:<node id>, config or hand", from)
	}
	switch kind {
	case PairFromLog:
		i := strings.LastIndex(rest, ":")
		if i <= 0 {
			return fmt.Errorf("from %q names no line; a log source is log:<file>:<line>", from)
		}
		if n, err := strconv.Atoi(rest[i+1:]); err != nil || n < 1 {
			return fmt.Errorf("from %q names no line; a log source is log:<file>:<line>", from)
		}
	case PairFromShowJSON, PairFromIndex, PairFromState:
	default:
		return fmt.Errorf("from %q is not one of log:<file>:<line>, show-json:<file>, state:<file>, index:<node id>, config or hand", from)
	}
	return nil
}

func strictUnmarshal(line []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("more than one JSON value on the line")
	}
	return nil
}

// WritePairs writes pairs as a pairs file: the header, then one line per
// pair in the order given.
func WritePairs(w io.Writer, pairs []Pair) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(pairsHeader{Pairs: PairsFormatVersion}); err != nil {
		return err
	}
	for _, p := range pairs {
		if p.ValueFrom != "" {
			// A resolved id stays in memory.
			p.ID = ""
		}
		if err := enc.Encode(p); err != nil {
			return err
		}
	}
	return nil
}
