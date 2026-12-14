// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package liveimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/intentius/choudoufu/internal/addrs"
	"github.com/intentius/choudoufu/internal/command/views"
	"github.com/intentius/choudoufu/internal/configs"
	"github.com/intentius/choudoufu/internal/configs/configschema"
	"github.com/intentius/choudoufu/internal/lang/marks"
	"github.com/intentius/choudoufu/internal/live/cochange"
	"github.com/intentius/choudoufu/internal/providers"
	"github.com/intentius/choudoufu/internal/tfdiags"
)

// Reasons a forcing path is not proven before the proof's own reads run.
const (
	replaceReasonSensitive = "the argument is sensitive: it is never proven, and its value is never shown"
	replaceReasonNoSchema  = "no schema was loaded for this type, so the plan's values are unread"
	replaceReasonDecode    = "the plan's values for this object do not fit the type's schema"
	replaceReasonPath      = "the plan's path does not fit the type's schema"
)

// replaceChange is one replace of a saved plan, as show -json gives it.
type replaceChange struct {
	address, typ                    string
	before, after, afterUnknown     json.RawMessage
	beforeSensitive, afterSensitive json.RawMessage
	replacePaths                    []json.RawMessage
}

// unreadReplacePaths is [replaceProof] for one replace of a saved plan, its
// values and forcing paths decoded from show -json.
func unreadReplacePaths(ctx context.Context, config *configs.Config, rc replaceChange, schemas map[string]providers.Schema, provs Providers, planned []addrs.AbsResourceInstance) (views.LiveImportIDsReplacePaths, error) {
	addr, diags := addrs.ParseAbsResourceInstanceStr(rc.address)
	if diags.HasErrors() {
		return views.LiveImportIDsReplacePaths{Address: rc.address}, fmt.Errorf("the plan names %q, which is not a resource address", rc.address)
	}
	r := forcedReplace{addr: addr, typ: rc.typ, raw: rc.replacePaths}
	schema, ok := schemas[rc.typ]
	if ok && schema.Block != nil {
		r.schema = &schema
		ty := schema.Block.ImpliedType()
		before, err1 := ctyjson.Unmarshal(rc.before, ty)
		after, err2 := afterValue(ty, rc.after, rc.afterUnknown)
		if err1 == nil && err2 == nil {
			r.before = before.MarkWithPaths(sensitivePaths(ty, rc.beforeSensitive))
			r.after = after.MarkWithPaths(sensitivePaths(ty, rc.afterSensitive))
		}
	}
	return replaceProof(ctx, config, r, provs, planned), nil
}

// forcedReplace is one replace of an object the plan reads before, as
// either plan gives it: -classify-plan's show -json, or the plan an -ids
// dry run makes in memory.
type forcedReplace struct {
	addr addrs.AbsResourceInstance
	typ  string
	// schema is the type's schema; nil when none was loaded.
	schema *providers.Schema
	// before and after are the plan's values with their sensitive marks,
	// after with its unknowns; cty.NilVal when they do not fit the schema.
	before, after cty.Value
	// raw is each forcing path as show -json's replace_paths gives it.
	raw []json.RawMessage
}

// replaceProof runs the unread-argument proof on each argument that
// forces a replace ([cochange.UnreadPaths]), at any depth, and names the
// planned replaces and creates a path's value waits on ([followsFrom]).
// -classify-plan and the -ids dry run both call it, with the same
// schemas and the same providers. A proven path is an argument the
// provider never reads from the cloud, so the value the import read there
// is the provider's own and is no evidence of the live value; the proof
// leaves open whether the live value equals the code. A sensitive path is
// never proven.
func replaceProof(ctx context.Context, config *configs.Config, r forcedReplace, provs Providers, planned []addrs.AbsResourceInstance) views.LiveImportIDsReplacePaths {
	out := views.LiveImportIDsReplacePaths{Address: r.addr.String(), Paths: make([]views.LiveImportIDsReplacePath, len(r.raw))}
	for i, raw := range r.raw {
		out.Paths[i] = views.LiveImportIDsReplacePath{Path: rawPathString(raw), Steps: planSteps(raw)}
	}
	notProven := func(reason string) views.LiveImportIDsReplacePaths {
		for i := range out.Paths {
			if out.Paths[i].Reason == "" {
				out.Paths[i].Reason = reason
			}
		}
		return out
	}
	if r.schema == nil || r.schema.Block == nil {
		return notProven(replaceReasonNoSchema)
	}
	if r.before == cty.NilVal || r.after == cty.NilVal {
		return notProven(replaceReasonDecode)
	}
	schema := *r.schema
	ty := schema.Block.ImpliedType()

	var idx []int
	var paths []cty.Path
	for i, raw := range r.raw {
		p, err := decodePlanPath(ty, raw)
		if err != nil {
			out.Paths[i].Reason = replaceReasonPath
			continue
		}
		out.Paths[i].Path = strings.TrimPrefix(tfdiags.FormatCtyPath(p), ".")
		if unknownAt(r.after, p) {
			out.Paths[i].FollowsFrom = followsFrom(config, r.addr, p, planned)
		}
		if schemaSensitiveAt(schema.Block, p) || markedAlong(r.before, p) || markedAlong(r.after, p) {
			out.Paths[i].Reason = replaceReasonSensitive
			continue
		}
		idx = append(idx, i)
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return out
	}
	o := cochange.Object{TypeName: r.typ, Schema: schema}
	if provs != nil {
		if p, err := provs.ConfiguredProvider(ctx, classifyProviderAddr(config, r.addr)); err == nil {
			o.Provider = p
		}
	}
	for j, proof := range cochange.UnreadPaths(ctx, o, r.before, r.after, paths) {
		out.Paths[idx[j]].Proven = proof.Proven
		out.Paths[idx[j]].Reason = proof.Reason
	}
	return out
}

// decodePlanPath is a show -json path (replace_paths' entries) as a cty
// path of a value of type ty: a string names an attribute of an object or
// a key of a map, a number indexes a list or tuple, and a set's step is
// the element's value.
func decodePlanPath(ty cty.Type, raw json.RawMessage) (cty.Path, error) {
	var steps []json.RawMessage
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, err
	}
	var path cty.Path
	for _, s := range steps {
		switch {
		case ty.IsObjectType():
			var name string
			if err := json.Unmarshal(s, &name); err != nil || !ty.HasAttribute(name) {
				return nil, fmt.Errorf("no attribute %s", s)
			}
			path = path.GetAttr(name)
			ty = ty.AttributeType(name)
		case ty.IsMapType():
			var key string
			if err := json.Unmarshal(s, &key); err != nil {
				return nil, err
			}
			path = path.Index(cty.StringVal(key))
			ty = ty.ElementType()
		case ty.IsListType() || ty.IsTupleType():
			n, err := strconv.ParseInt(string(bytes.TrimSpace(s)), 10, 64)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("no index %s", s)
			}
			path = path.Index(cty.NumberIntVal(n))
			if ty.IsTupleType() {
				if int(n) >= len(ty.TupleElementTypes()) {
					return nil, fmt.Errorf("no index %d", n)
				}
				ty = ty.TupleElementType(int(n))
			} else {
				ty = ty.ElementType()
			}
		case ty.IsSetType():
			key, err := ctyjson.Unmarshal(s, ty.ElementType())
			if err != nil {
				return nil, err
			}
			path = path.Index(key)
			ty = ty.ElementType()
		default:
			return nil, fmt.Errorf("a step into %s", ty.FriendlyName())
		}
	}
	if len(path) == 0 {
		return nil, fmt.Errorf("an empty path")
	}
	return path, nil
}

// rawPathString is a show -json path in reference syntax without its type:
// a string as an attribute, a number as an index, anything else as [...].
func rawPathString(raw json.RawMessage) string {
	var steps []json.RawMessage
	if err := json.Unmarshal(raw, &steps); err != nil {
		return string(raw)
	}
	var b strings.Builder
	for _, s := range steps {
		var name string
		if json.Unmarshal(s, &name) == nil {
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(name)
			continue
		}
		if n, err := strconv.ParseInt(string(bytes.TrimSpace(s)), 10, 64); err == nil {
			fmt.Fprintf(&b, "[%d]", n)
			continue
		}
		b.WriteString("[...]")
	}
	return b.String()
}

// planSteps is a show -json path with every value taken out: a string
// (an attribute or a map key) and a number (an index) stay, and a set
// element's step, which the plan gives as the element's whole value,
// becomes null. A reader matches its own plan's path the same way.
func planSteps(raw json.RawMessage) json.RawMessage {
	var steps []json.RawMessage
	if err := json.Unmarshal(raw, &steps); err != nil {
		return json.RawMessage("null")
	}
	out := make([]json.RawMessage, len(steps))
	for i, s := range steps {
		var name string
		_, num := strconv.ParseInt(string(bytes.TrimSpace(s)), 10, 64)
		if json.Unmarshal(s, &name) == nil || num == nil {
			var b bytes.Buffer
			if json.Compact(&b, s) == nil {
				out[i] = b.Bytes()
				continue
			}
		}
		out[i] = json.RawMessage("null")
	}
	b, err := json.Marshal(out)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

// markedAlong is whether v is marked sensitive anywhere along path or
// below its end: a sensitive block, a sensitive set holding the element,
// or the value. Other marks say nothing about sensitivity: the new
// runtime's planned object carries the engine's pending-change mark on
// the whole object.
func markedAlong(v cty.Value, path cty.Path) bool {
	for i := range path {
		if marks.Has(v, marks.Sensitive) {
			return true
		}
		next, ok := cochange.ValueAt(v, path[i:i+1])
		if !ok {
			return false
		}
		v = next
	}
	return marks.Contains(v, marks.Sensitive)
}

// sensitiveMarksOnly is v with its sensitive marks and no other, the
// marks show -json's before_sensitive and after_sensitive carry, so the
// -ids dry run's in-memory plan gives [replaceProof] the values
// -classify-plan gives it, whichever runtime made the plan.
func sensitiveMarksOnly(v cty.Value) cty.Value {
	if v == cty.NilVal {
		return v
	}
	u, pvms := v.UnmarkDeepWithPaths()
	var keep []cty.PathValueMarks
	for _, pvm := range pvms {
		if _, ok := pvm.Marks[marks.Sensitive]; ok {
			keep = append(keep, cty.PathValueMarks{Path: pvm.Path, Marks: cty.NewValueMarks(marks.Sensitive)})
		}
	}
	return u.MarkWithPaths(keep)
}

// schemaSensitiveAt is whether the schema marks an attribute along path
// sensitive.
func schemaSensitiveAt(block *configschema.Block, path cty.Path) bool {
	attrs := block.Attributes
	blocks := block.BlockTypes
	for _, step := range path {
		s, ok := step.(cty.GetAttrStep)
		if !ok {
			continue
		}
		if a, ok := attrs[s.Name]; ok {
			if a.Sensitive {
				return true
			}
			if a.NestedType == nil {
				return false
			}
			attrs, blocks = a.NestedType.Attributes, nil
			continue
		}
		if nb, ok := blocks[s.Name]; ok {
			attrs, blocks = nb.Block.Attributes, nb.Block.BlockTypes
			continue
		}
		return false
	}
	return false
}
