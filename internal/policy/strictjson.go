// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// DuplicateKeyError is the error [DecodeStrictJSON] returns for an object
// that holds the same key twice.
type DuplicateKeyError struct {
	// Path is where the object is, as "denials[0]", or "" for the top level.
	Path string
	Key  string
}

func (e *DuplicateKeyError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("key %q appears twice", e.Key)
	}
	return fmt.Sprintf("%s: key %q appears twice", e.Path, e.Key)
}

// ErrTrailingData is the error [DecodeStrictJSON] returns when something
// follows the value.
var ErrTrailingData = errors.New("more follows the JSON value")

// DecodeStrictJSON decodes b as exactly one JSON value into generic values:
// map[string]any, []any, string, json.Number, bool and nil. Unlike
// encoding/json, where the last of two equal keys wins without a word, it
// refuses an object that holds a key twice ([DuplicateKeyError]); and it
// refuses anything after the value but white space ([ErrTrailingData]).
// Keys are compared exactly; the caller decides what a key in another case
// means.
func DecodeStrictJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := decodeValue(dec, "")
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrTrailingData
	}
	return v, nil
}

func decodeValue(dec *json.Decoder, path string) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("an object key is not a string")
				}
				if _, dup := obj[key]; dup {
					return nil, &DuplicateKeyError{Path: path, Key: key}
				}
				sub := key
				if path != "" {
					sub = path + "." + key
				}
				v, err := decodeValue(dec, sub)
				if err != nil {
					return nil, err
				}
				obj[key] = v
			}
			if _, err := dec.Token(); err != nil { // '}'
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for i := 0; dec.More(); i++ {
				v, err := decodeValue(dec, fmt.Sprintf("%s[%d]", path, i))
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			if _, err := dec.Token(); err != nil { // ']'
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	default:
		return tok, nil
	}
}
