package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestSchemaWalkPreservesLiteralData(t *testing.T) {
	input := []byte(`{"openapi":"3.1.0","components":{"schemas":{"Object":{"properties":{"enum":{"type":"number","x-busbar-count-scale":6}},"example":{"type":"number","x-busbar-count-scale":7},"default":{"enum":["a"]},"x-extra":{"const":"x"}}}},"info":{"const":"literal"}}`)
	output, err := deriveSchemaWith(input, adaptCounts)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(output, &doc); err != nil {
		t.Fatal(err)
	}
	schema := doc["components"].(map[string]any)["schemas"].(map[string]any)["Object"].(map[string]any)
	for _, key := range []string{"example", "default", "x-extra"} {
		if _, changed := schema[key].(map[string]any)["x-go-type"]; changed {
			t.Fatalf("literal %s changed", key)
		}
		if _, changed := schema[key].(map[string]any)["type"]; changed && key != "example" {
			t.Fatalf("literal %s acquired type", key)
		}
	}
	if schema["properties"].(map[string]any)["enum"].(map[string]any)["x-go-type"] != "json.Number" {
		t.Fatal("property named enum was skipped")
	}
	if bytes.Contains(output, []byte(`"info":{"const":"literal","type"`)) {
		t.Fatal("info was adapted")
	}
}

func TestSchemaWalkOpenAPIPositions(t *testing.T) {
	schema := map[string]any{"type": "number", "x-busbar-count-scale": 6}
	media := map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	parameter := map[string]any{"schema": schema}
	operation := map[string]any{"parameters": []any{parameter}, "requestBody": media, "responses": map[string]any{"200": map[string]any{"headers": map[string]any{"X": parameter}, "content": media["content"]}}}
	path := map[string]any{"parameters": []any{parameter}, "post": operation}
	operation["callbacks"] = map[string]any{"event": map[string]any{"{$request.body#/url}": map[string]any{"get": map[string]any{"responses": map[string]any{"200": media}}}}}
	doc := map[string]any{"openapi": "3.1.0", "paths": map[string]any{"/a": path}, "webhooks": map[string]any{"event": path}, "components": map[string]any{"schemas": map[string]any{"A": schema}, "parameters": map[string]any{"A": parameter}, "headers": map[string]any{"A": parameter}, "requestBodies": map[string]any{"A": media}, "responses": map[string]any{"x-template": media}, "callbacks": map[string]any{"A": map[string]any{"event": path}}, "pathItems": map[string]any{"A": path}}}
	input, _ := json.Marshal(doc)
	output, err := deriveSchemaWith(input, adaptCounts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(output), `"x-go-type":"json.Number"`) != strings.Count(string(input), `"x-busbar-count-scale":6`) {
		t.Fatalf("schema positions skipped: %s", output)
	}
}

func TestSchemaWalkNullableAndOneOfCounts(t *testing.T) {
	for _, input := range []string{
		`{"type":["number","null"],"x-busbar-count-scale":6}`,
		`{"oneOf":[{"type":"string"},{"type":["number","null"]}],"x-busbar-exact-number":{"mantissa_bits":128,"scale":6,"signed":true}}`,
	} {
		output, err := deriveSchemaWith([]byte(input), adaptCounts)
		if err != nil || !bytes.Contains(output, []byte(`"x-go-type":"json.Number"`)) {
			t.Fatalf("%s: %s, %v", input, output, err)
		}
	}
}

func TestSchemaWalkErrorPointer(t *testing.T) {
	input := []byte(`{"components":{"schemas":{"a/b~c":{"properties":{"bad":{"type":"number","x-busbar-count-scale":7}}}}}}`)
	original := bytes.Clone(input)
	output, err := deriveSchemaWith(input, adaptCounts)
	if err == nil || !strings.Contains(err.Error(), "/components/schemas/a~1b~0c/properties/bad") {
		t.Fatalf("missing pointer: %v", err)
	}
	if output != nil || !bytes.Equal(input, original) {
		t.Fatal("error returned partial output or changed input")
	}
}

func TestSchemaWalkSchemaKeywords(t *testing.T) {
	schema := map[string]any{"type": "number", "x-busbar-count-scale": 6}
	root := map[string]any{}
	for _, key := range []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas", "dependencies"} {
		root[key] = map[string]any{"type": schema}
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		root[key] = []any{schema}
	}
	for _, key := range []string{"items", "additionalItems", "additionalProperties", "unevaluatedItems", "unevaluatedProperties", "contains", "propertyNames", "not", "if", "then", "else", "contentSchema"} {
		root[key] = schema
	}
	input, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	output, err := deriveSchemaWith(input, adaptCounts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(output), `"x-go-type":"json.Number"`) != strings.Count(string(input), `"x-busbar-count-scale":6`) {
		t.Fatalf("schema keyword skipped: %s", output)
	}
}

func TestSchemaWalkTypesBooleanConstants(t *testing.T) {
	output, err := deriveSchemaWith([]byte(`{"properties":{"recoverable":{"const":false}}}`), adaptCounts)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"properties":{"recoverable":{"const":false,"type":"boolean","x-go-type":"bool"}}}`
	if string(output) != want {
		t.Fatalf("derived schema = %s, want %s", output, want)
	}
}
