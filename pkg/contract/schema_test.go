package contract

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSchemaMatchesManifest keeps schema.json in step with the Manifest types: every object of the schema has
// exactly the fields of its Go struct.
func TestSchemaMatchesManifest(t *testing.T) {
	data, err := os.ReadFile("schema.json")
	require.NoError(t, err)
	var schema map[string]any
	require.NoError(t, json.Unmarshal(data, &schema))

	defs, _ := schema["$defs"].(map[string]any)
	// resolve follows a "$ref" to "#/$defs/<name>" (its siblings only narrow it, and name no other field).
	resolve := func(node map[string]any) map[string]any {
		if ref, ok := node["$ref"].(string); ok {
			name, found := strings.CutPrefix(ref, "#/$defs/")
			require.True(t, found, "a $ref outside $defs: %s", ref)
			node, _ = defs[name].(map[string]any)
			require.NotNil(t, node, "no $defs entry %s", name)
		}
		return node
	}

	var walk func(path string, node map[string]any, typ reflect.Type)
	walk = func(path string, node map[string]any, typ reflect.Type) {
		node = resolve(node)
		for typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			switch typ.Kind() {
			case reflect.Slice:
				if typ.Elem().Kind() != reflect.Struct && typ.Elem().Kind() != reflect.Map {
					return
				}
				node, _ = node["items"].(map[string]any)
			case reflect.Map:
				if typ.Elem().Kind() != reflect.Struct {
					return
				}
				node, _ = node["additionalProperties"].(map[string]any)
			}
			require.NotNil(t, node, path)
			node = resolve(node)
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct {
			return
		}
		props, _ := node["properties"].(map[string]any)
		require.NotNil(t, props, "%s has no properties", path)
		assert.Equal(t, false, node["additionalProperties"], "%s must forbid unknown fields", path)

		var fields []string
		for f := range typ.Fields() {
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if name == "-" {
				continue // not in the YAML (Manifest.Icon comes from icon.png)
			}
			fields = append(fields, name)
			sub, _ := props[name].(map[string]any)
			require.NotNil(t, sub, "%s.%s is missing from schema.json", path, name)
			walk(path+"."+name, sub, f.Type)
		}
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		slices.Sort(fields)
		slices.Sort(keys)
		assert.Equal(t, fields, keys, "%s: schema.json and the Go type differ", path)
	}
	walk("manifest", schema, reflect.TypeFor[Manifest]())
}
