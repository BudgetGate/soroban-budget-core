// Package fixtureschema validates fixture JSON against schema/fixture.schema.json using only the
// standard library. It implements the JSON Schema keywords that the fixture schema uses; it is
// not a general-purpose JSON Schema engine.
package fixtureschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Validate checks data against the JSON Schema in schemaJSON. Each error names the entry and the
// field that is wrong. It returns nil when data is valid. Unknown fields are allowed, matching
// core's JSON decoder, which ignores them.
func Validate(schemaJSON, data []byte) []string {
	var schema map[string]any
	if err := decode(schemaJSON, &schema); err != nil {
		return []string{"schema: " + err.Error()}
	}
	var value any
	if err := decode(data, &value); err != nil {
		return []string{"root: " + err.Error()}
	}
	var errs []string
	validateValue(schema, value, "", &errs)
	return errs
}

// ValidateFixture runs Validate and then checks the rule JSON Schema cannot express: fixture
// names must be unique, because core matches a baseline function by name and rejects repeats.
func ValidateFixture(schemaJSON, data []byte) []string {
	errs := Validate(schemaJSON, data)
	if len(errs) > 0 {
		return errs
	}
	var entries []map[string]any
	if err := decode(data, &entries); err != nil {
		return errs
	}
	seen := map[string]int{}
	for i, entry := range entries {
		// An entry has one of two forms, which the schema cannot require: xdr, or a plain-JSON
		// call with contract, function and source.
		xdr, _ := entry["xdr"].(string)
		hasCall := false
		for _, k := range []string{"contract", "function", "source", "args"} {
			if _, ok := entry[k]; ok {
				hasCall = true
			}
		}
		switch {
		case xdr != "" && hasCall:
			errs = append(errs, fmt.Sprintf("entry %d field %q: give either xdr or contract, function and source, not both", i, "xdr"))
		case xdr == "" && !hasCall:
			errs = append(errs, fmt.Sprintf("entry %d field %q: required unless contract, function and source describe the call", i, "xdr"))
		}
		name, _ := entry["name"].(string)
		if first, ok := seen[name]; ok {
			errs = append(errs, fmt.Sprintf("entry %d field %q: duplicate name %q (already used by entry %d; names must be unique)", i, "name", name, first))
			continue
		}
		seen[name] = i
	}
	return errs
}

func decode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	return nil
}

func validateValue(schema map[string]any, value any, path string, errs *[]string) {
	if want, ok := schema["type"].(string); ok && !hasType(value, want) {
		*errs = append(*errs, fmt.Sprintf("%s: expected %s, got %s", label(path), want, typeName(value)))
		return
	}
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, v := range enum {
			if fmt.Sprint(v) == fmt.Sprint(value) {
				found = true
				break
			}
		}
		if !found {
			*errs = append(*errs, fmt.Sprintf("%s: must be one of %v", label(path), enum))
		}
	}
	if c, ok := schema["const"]; ok && fmt.Sprint(c) != fmt.Sprint(value) {
		*errs = append(*errs, fmt.Sprintf("%s: must be %v", label(path), c))
	}

	switch v := value.(type) {
	case string:
		if minLen, ok := schema["minLength"].(json.Number); ok {
			if n, err := minLen.Int64(); err == nil && int64(len([]rune(v))) < n {
				*errs = append(*errs, fmt.Sprintf("%s: must be at least %d character(s) long", label(path), n))
			}
		}
	case []any:
		if minItems, ok := schema["minItems"].(json.Number); ok {
			if n, err := minItems.Int64(); err == nil && int64(len(v)) < n {
				*errs = append(*errs, fmt.Sprintf("%s: must have at least %d item(s)", label(path), n))
			}
		}
		if items, ok := schema["items"].(map[string]any); ok {
			for i, item := range v {
				child := fmt.Sprintf("entry %d", i)
				if path != "" {
					child = path + "/" + child
				}
				validateValue(items, item, child, errs)
			}
		}
	case map[string]any:
		if required, ok := schema["required"].([]any); ok {
			for _, r := range required {
				field, ok := r.(string)
				if !ok {
					continue
				}
				if _, present := v[field]; !present {
					*errs = append(*errs, fmt.Sprintf("%s field %q: required", label(path), field))
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fieldSchema, known := props[k].(map[string]any)
			if !known {
				if additional, ok := schema["additionalProperties"].(bool); ok && !additional {
					*errs = append(*errs, fmt.Sprintf("%s field %q: unknown field", label(path), k))
				}
				continue
			}
			child := k
			if path != "" {
				child = path + "." + k
			}
			validateValue(fieldSchema, v[k], child, errs)
		}
	}
}

func label(path string) string {
	if path == "" {
		return "root"
	}
	if strings.HasPrefix(path, "entry ") && !strings.Contains(path, ".") && !strings.Contains(path, "\"") {
		return path
	}
	if i := strings.LastIndex(path, "."); i >= 0 {
		return fmt.Sprintf("%s field %q", path[:i], path[i+1:])
	}
	return path
}

func typeName(v any) string {
	switch v := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number:
		if strings.ContainsAny(string(v), ".eE") {
			return "number"
		}
		return "integer"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func hasType(v any, want string) bool {
	switch want {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "number":
		_, ok := v.(json.Number)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		_, err := n.Int64()
		return err == nil
	}
	return true
}
