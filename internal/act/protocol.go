package act

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"sync"

	"github.com/bmaltais/omabrain/internal/brain"
)

// Protocol is the answer protocol as data, built from the kind table: the JSON
// schema of one answer, and each kind as a function. A brain whose server can
// enforce a format sends it (docs/brains.md, "Answer format"); the others
// ignore it. It is built once, and the same value goes with every request.
func Protocol() *brain.Protocol { return protocol() }

var protocol = sync.OnceValue(func() *brain.Protocol {
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	p := &brain.Protocol{JSONSystem: System, ToolsSystem: ToolsSystem}
	var variants []any
	for _, name := range names {
		spec := kinds[name]
		p.Tools = append(p.Tools, brain.Tool{Name: name, Description: spec.desc, Parameters: fieldsSchema(spec, nil)})
		variants = append(variants, fieldsSchema(spec, ordered{{"kind", ordered{{"type", "string"}, {"enum", []string{name}}}}}))
	}
	p.Schema = ordered{
		{"type", "object"},
		{"properties", ordered{
			{"say", ordered{{"type", "string"}}},
			{"actions", ordered{{"type", "array"}, {"items", ordered{{"anyOf", variants}}}}},
			{"more", ordered{{"type", "boolean"}}},
		}},
		{"required", []string{"say", "actions", "more"}},
		{"additionalProperties", false},
	}
	return p
})

// ordered is a JSON object whose keys keep the order they are written in. A
// model writes the fields of a constrained answer in the schema's order, so
// the order is part of the format: `say` comes before the actions it explains.
type ordered []member

type member struct {
	Key   string
	Value any
}

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(kv.Key)
		v, err := json.Marshal(kv.Value)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// fieldsSchema is the schema of the fields of one kind: first the leading
// fields, then the required ones in the table's order, then the optional ones.
func fieldsSchema(spec kindSpec, lead ordered) ordered {
	props := slices.Clone(lead)
	required := []string{}
	if len(lead) > 0 {
		required = append(required, lead[0].Key)
	}
	for i, f := range append(slices.Clone(spec.required), spec.optional...) {
		typ := "string"
		if slices.Contains(spec.integers, f) {
			typ = "integer"
		}
		p := ordered{{"type", typ}}
		if note := spec.notes[f]; note != "" {
			p = append(p, member{"description", note})
		}
		props = append(props, member{f, p})
		if i < len(spec.required) {
			required = append(required, f)
		}
	}
	return ordered{{"type", "object"}, {"properties", props}, {"required", required}, {"additionalProperties", false}}
}
