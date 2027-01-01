package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"text/template"
)

func TestDeriveCountSchema(t *testing.T) {
	input := []byte(`{"components":{"schemas":{"Usage":{"properties":{"count":{"type":"number","x-busbar-count-scale":6,"x-go-type-import":{"path":"encoding/json"},"maximum":170141183460469231731687303715884.105727},"ratio":{"type":"number"},"requests":{"type":"integer"},"nested":{"items":{"type":"number","x-busbar-count-scale":6}}}}}}}`)
	original := bytes.Clone(input)
	derived, err := deriveSchemaWith(input, adaptCounts)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(input, original) {
		t.Fatal("canonical schema input was modified")
	}
	if !bytes.Contains(derived, []byte(`170141183460469231731687303715884.105727`)) {
		t.Fatalf("schema bound lost precision: %s", derived)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					GoType   string            `json:"x-go-type"`
					GoImport map[string]string `json:"x-go-type-import"`
					Items    struct {
						GoType string `json:"x-go-type"`
					} `json:"items"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(derived, &doc); err != nil {
		t.Fatal(err)
	}
	properties := doc.Components.Schemas["Usage"].Properties
	if properties["count"].GoType != "json.Number" || properties["count"].GoImport != nil {
		t.Fatalf("Count mapping missing: %+v", properties["count"])
	}
	for _, name := range []string{"ratio", "requests"} {
		if properties[name].GoType != "" || properties[name].GoImport != nil {
			t.Fatalf("unannotated property %s was changed", name)
		}
	}
	if properties["nested"].Items.GoType != "json.Number" {
		t.Fatal("nested Count mapping missing")
	}
	repeated, err := deriveSchemaWith(derived, adaptCounts)
	if err != nil || !bytes.Equal(derived, repeated) {
		t.Fatalf("adapter is not deterministic/idempotent: %v", err)
	}
}

func TestDeriveCountSchemaRejectsUnknownScale(t *testing.T) {
	for _, scale := range []string{`7`, `"6"`, `null`} {
		_, err := deriveSchemaWith([]byte(`{"type":"number","x-busbar-count-scale":`+scale+`}`), adaptCounts)
		if err == nil || !strings.Contains(err.Error(), "unsupported x-busbar-count-scale") {
			t.Fatalf("scale %s: %v", scale, err)
		}
	}
}

func TestDeriveCountSchemaRejectsNonnumericWireType(t *testing.T) {
	if _, err := deriveSchemaWith([]byte(`{"type":"string","x-busbar-count-scale":6}`), adaptCounts); err == nil {
		t.Fatal("Count annotation must not change the numeric wire contract")
	}
}

func TestDeriveCountSchemaRejectsInvalidJSON(t *testing.T) {
	for _, input := range []string{`{`, `{} {}`, `{} garbage`} {
		if _, err := deriveSchemaWith([]byte(input), adaptCounts); err == nil {
			t.Fatalf("accepted invalid document %q", input)
		}
	}
}

func TestDeriveCountSchemaPreservesTrailingJSONErrors(t *testing.T) {
	_, err := deriveSchemaWith([]byte(`{} garbage`), adaptCounts)
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("expected trailing syntax error, got %v", err)
	}
	_, err = deriveSchemaWith([]byte(`{} {`), adaptCounts)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected truncated trailing document error, got %v", err)
	}
}

func TestDeriveCountSchemaExactNumberMetadata(t *testing.T) {
	input := []byte(`{"properties":{"unsigned":{"type":"integer","x-busbar-exact-number":{"bits":64,"signed":false}},"nullable":{"type":["integer","null"],"format":"uint","x-busbar-exact-number":{"integer_format":"uint"}},"signed":{"type":"integer","x-busbar-exact-number":{"integer_format":"int64"}},"count":{"anyOf":[{"type":"string"},{"type":"number"}],"x-busbar-exact-number":{"mantissa_bits":128,"signed":true,"scale":6}},"ratio":{"type":"number"}}}`)
	original := bytes.Clone(input)
	derived, err := deriveSchemaWith(input, adaptCounts)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(input, original) {
		t.Fatal("canonical exact-number schema was modified")
	}
	var document struct {
		Properties map[string]struct {
			GoType string `json:"x-go-type"`
			AnyOf  []struct {
				GoType string `json:"x-go-type"`
				Type   string `json:"type"`
			} `json:"anyOf"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(derived, &document); err != nil {
		t.Fatal(err)
	}
	for property, wanted := range map[string]string{"unsigned": "uint64", "nullable": "uint64", "signed": "int64", "ratio": ""} {
		if got := document.Properties[property].GoType; got != wanted {
			t.Errorf("%s maps to %q, want %q", property, got, wanted)
		}
	}
	branches := document.Properties["count"].AnyOf
	if len(branches) != 2 || branches[0].Type != "string" || branches[0].GoType != "" || branches[1].Type != "number" || branches[1].GoType != "json.Number" {
		t.Fatalf("Count string/numeric representations changed or remained lossy: %+v", branches)
	}
	repeated, err := deriveSchemaWith(derived, adaptCounts)
	if err != nil || !bytes.Equal(repeated, derived) {
		t.Fatalf("exact-number mappings are not idempotent: %v", err)
	}
}

func TestDeriveCountSchemaRejectsExactNumberMetadataMismatch(t *testing.T) {
	for _, input := range []string{
		`{"type":"integer","x-busbar-exact-number":{"bits":32,"signed":false}}`,
		`{"type":"integer","x-busbar-exact-number":{"bits":64,"signed":"false"}}`,
		`{"type":"integer","x-busbar-exact-number":{"integer_format":"uint128"}}`,
		`{"type":"number","x-busbar-exact-number":{"integer_format":"uint64"}}`,
		`{"type":"number","x-busbar-exact-number":{"mantissa_bits":128,"signed":true,"scale":7}}`,
		`{"type":"number","x-busbar-exact-number":"invalid"}`,
		`{"type":["integer","string"],"x-busbar-exact-number":{"integer_format":"uint64"}}`,
	} {
		if _, err := deriveSchemaWith([]byte(input), adaptCounts); err == nil {
			t.Errorf("accepted unsupported or mismatched exact-number metadata: %s", input)
		}
	}
}

func TestRewriteOperationPathsRawNames(t *testing.T) {
	source := `package p
func f(pathParam0, pathParam1 string) {
 operationPath := busbarOperationPath("./a/{id}/%2F/{id}/{other-name}", "id", pathParam0, "other-name", pathParam1)
 _ = operationPath
}`
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, "p.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	count, err := rewriteOperationPaths(file)
	if err != nil || count != 1 {
		t.Fatalf("rewrote %d: %v", count, err)
	}
	var output bytes.Buffer
	if err := format.Node(&output, positions, file); err != nil {
		t.Fatal(err)
	}
	want := `operationPath := "./a/" + pathParam0 + "/%2F/" + pathParam0 + "/" + pathParam1`
	if !strings.Contains(output.String(), want) {
		t.Fatalf("missing %s in %s", want, output.String())
	}
}

func TestRewriteOperationPathsRejectsInvalidMarker(t *testing.T) {
	for _, expression := range []string{
		`busbarOperationPath("./{missing}", "id", pathParam0)`,
		`busbarOperationPath("./{id}", "id")`,
		`busbarOperationPath("./{id}", "id", pathParam0, "id", pathParam1)`,
		`busbarOperationPath("./{id")`,
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "p.go", "package p; func f() { operationPath := "+expression+"; _ = operationPath }", parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rewriteOperationPaths(file); err == nil {
			t.Errorf("accepted %s", expression)
		}
	}
}

func TestOperationPathTemplateToRequestURL(t *testing.T) {
	data, err := os.ReadFile("../../templates/client.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	var line string
	for _, candidate := range strings.Split(string(data), "\n") {
		if strings.Contains(candidate, "operationPath :=") {
			line = candidate
			break
		}
	}
	if line == "" {
		t.Fatal("path template missing")
	}
	tmpl, err := template.New("path").Parse(line)
	if err != nil {
		t.Fatal(err)
	}
	var rendered bytes.Buffer
	err = tmpl.Execute(&rendered, map[string]any{
		"Path":       "/{some-name}/%2F/{;some-name*}",
		"PathParams": []map[string]string{{"ParamName": "some-name"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "p.go", "package p; func f() {"+rendered.String()+"}", parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := rewriteOperationPaths(file); err != nil || count != 1 {
		t.Fatalf("rewrite: %d, %v", count, err)
	}
	var evaluate func(ast.Expr) string
	evaluate = func(expr ast.Expr) string {
		switch value := expr.(type) {
		case *ast.BasicLit:
			result, err := strconv.Unquote(value.Value)
			if err != nil {
				t.Fatal(err)
			}
			return result
		case *ast.Ident:
			if value.Name != "pathParam0" {
				t.Fatalf("unexpected binding %s", value.Name)
			}
			return "one%2Ftwo"
		case *ast.BinaryExpr:
			return evaluate(value.X) + evaluate(value.Y)
		default:
			t.Fatalf("unexpected expression %T", expr)
			return ""
		}
	}
	assignment := file.Decls[0].(*ast.FuncDecl).Body.List[0].(*ast.AssignStmt)
	server, err := url.Parse("https://example.test/base/")
	if err != nil {
		t.Fatal(err)
	}
	requestURL, err := server.Parse(evaluate(assignment.Rhs[0]))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := requestURL.EscapedPath(), "/base/one%2Ftwo/%2F/one%2Ftwo"; got != want {
		t.Fatalf("path %q, want %q", got, want)
	}
}

func TestDeriveSchemaMapsUnsignedParameters(t *testing.T) {
	const input = `{"paths":{
		"/api/v1/admin/audit/range":{"get":{"parameters":[
			{"in":"query","name":"from","schema":{"type":"integer","minimum":0}},
			{"in":"query","name":"to","schema":{"type":"integer","minimum":0}},
			{"in":"query","name":"limit","schema":{"type":"integer"}}
		]}},
		"/api/v1/admin/config/diff":{"get":{"parameters":[
			{"in":"query","name":"from","schema":{"type":"integer"}},
			{"in":"query","name":"to","schema":{"type":"integer"}}
		]}},
		"/api/v1/admin/config/versions/{v}":{"get":{"parameters":[
			{"in":"path","name":"v","schema":{"type":"integer"}}
		]}},
		"/api/v1/admin/records":{"get":{"parameters":[
			{"in":"query","name":"from_ms","schema":{"type":"integer"}},
			{"in":"query","name":"to_ms","schema":{"type":"integer"}}
		]}},
		"/api/v1/admin/records/stream":{"get":{"parameters":[
			{"in":"query","name":"from_ms","schema":{"type":"integer"}},
			{"in":"query","name":"to_ms","schema":{"type":"integer"}}
		]}},
		"` + instanceViewPath + `":{"get":{"parameters":[
			{"in":"query","name":"from_ms","schema":{"type":"integer"}},
			{"in":"query","name":"to_ms","schema":{"type":"integer"}},
			{"in":"query","name":"step_s","schema":{"type":"integer"}}
		]}},
		"/other":{"get":{"parameters":[{"in":"query","name":"from","schema":{"type":"integer"}}]}}
	}}`
	data, err := deriveSchemaWith([]byte(input), annotateUnsignedParameters)
	if err != nil {
		t.Fatal(err)
	}
	type schema struct {
		Format string `json:"format"`
		GoType string `json:"x-go-type"`
	}
	var derived struct {
		Paths map[string]struct {
			Get struct {
				Parameters []struct {
					Name   string `json:"name"`
					Schema schema `json:"schema"`
				} `json:"parameters"`
			} `json:"get"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(data, &derived); err != nil {
		t.Fatal(err)
	}
	uint64Schema := schema{Format: "uint64", GoType: "uint64"}
	expected := map[string]map[string]schema{
		"/api/v1/admin/audit/range":         {"from": uint64Schema, "to": uint64Schema, "limit": {}},
		"/api/v1/admin/config/diff":         {"from": uint64Schema, "to": uint64Schema},
		"/api/v1/admin/config/versions/{v}": {"v": uint64Schema},
		"/api/v1/admin/records":             {"from_ms": uint64Schema, "to_ms": uint64Schema},
		"/api/v1/admin/records/stream":      {"from_ms": uint64Schema, "to_ms": uint64Schema},
		instanceViewPath:                    {"from_ms": uint64Schema, "to_ms": uint64Schema, "step_s": uint64Schema},
		"/other":                            {"from": {}},
	}
	if len(derived.Paths) != len(expected) {
		t.Fatalf("derived paths: got %d, want %d", len(derived.Paths), len(expected))
	}
	for path, parameters := range expected {
		operation, ok := derived.Paths[path]
		if !ok {
			t.Fatalf("missing derived path %s", path)
		}
		for _, param := range operation.Get.Parameters {
			want, ok := parameters[param.Name]
			if !ok {
				t.Fatalf("%s: unexpected or duplicate parameter %q", path, param.Name)
			}
			if param.Schema != want {
				t.Fatalf("%s %s: got %+v, want %+v", path, param.Name, param.Schema, want)
			}
			delete(parameters, param.Name)
		}
		if len(parameters) != 0 {
			t.Fatalf("%s: missing parameters %v", path, parameters)
		}
	}
}

func TestDeriveSchemaRejectsMissingNumericOverrides(t *testing.T) {
	input := readCanonicalSchema(t)
	for _, tc := range []struct {
		name, old, replacement, wantError string
	}{
		{"parameter path", `"/api/v1/admin/audit/range":`, `"/renamed-audit-range":`, `missing query parameter "from"`},
		{"model path", `"MetricSample":`, `"RenamedMetricSample":`, "/components/schemas/MetricSample/properties/value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modified := bytes.Replace(input, []byte(tc.old), []byte(tc.replacement), 1)
			if bytes.Equal(modified, input) {
				t.Fatal("canonical fixture is missing the target")
			}
			output, err := deriveSchema(modified)
			if output != nil || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected missing target error containing %q, got %v", tc.wantError, err)
			}
		})
	}
}

func TestGenerateOutputPublishesClientWithMode0644(t *testing.T) {
	dir := t.TempDir()
	schema := []byte(`{"openapi":"3.1.0"}`)
	if err := os.WriteFile(filepath.Join(dir, "openapi.json"), schema, 0644); err != nil {
		t.Fatal(err)
	}
	stub := func(_ context.Context, _, output string) error {
		return os.WriteFile(output, []byte(generatedClientFixture), 0600)
	}
	if err := generateOutput(t.Context(), dir, sha256.Sum256(schema), schema, stub); err != nil {
		t.Fatalf("generateOutput failed: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "client.gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if got := info.Mode().Perm(); got != 0666 {
			t.Fatalf("published client.gen.go mode = %04o, want 0666 on windows", got)
		}
	} else if got := info.Mode().Perm(); got != 0644 {
		t.Fatalf("published client.gen.go mode = %04o, want 0644", got)
	}
}

func TestDeriveSchemaFailsClosedOnAdapterDrift(t *testing.T) {
	input := readCanonicalSchema(t)
	for _, tc := range []struct {
		name, old, replacement, wantError string
	}{
		{"view filter renamed", `"name": "filter"`, `"name": "filters"`, `exactly one query parameter "filter"`},
		{"audit entry renamed", `"AuditEntry": {`, `"RenamedAuditEntry": {`, "missing AuditEntry schema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modified := bytes.Replace(input, []byte(tc.old), []byte(tc.replacement), 1)
			if bytes.Equal(modified, input) {
				t.Fatal("canonical fixture is missing the target")
			}
			output, err := deriveSchema(modified)
			if output != nil || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected adapter drift error containing %q, got %v", tc.wantError, err)
			}
		})
	}
}

func TestAdaptViewFiltersFailsClosedOnDrift(t *testing.T) {
	document := func(parameters ...any) map[string]any {
		return map[string]any{"paths": map[string]any{
			instanceViewPath: map[string]any{"get": map[string]any{"parameters": parameters}},
		}}
	}
	filter := func(schema map[string]any) map[string]any {
		return map[string]any{"in": "query", "name": "filter", "schema": schema}
	}
	for _, tc := range []struct {
		name      string
		document  map[string]any
		wantError string
	}{
		{"missing path", map[string]any{"paths": map[string]any{}}, "found 0"},
		{"ref parameter", document(map[string]any{"$ref": "#/components/parameters/ViewFilter"}), "found 0"},
		{"non-string schema", document(filter(map[string]any{"type": "integer"})), "requires a string"},
		{"non-string array items", document(filter(map[string]any{"type": "array", "items": map[string]any{"type": "integer"}})), "requires a string"},
		{"duplicate", document(filter(map[string]any{"type": "string"}), filter(map[string]any{"type": "string"})), "found 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := adaptViewFilters(tc.document); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("adaptViewFilters = %v, want error containing %q", err, tc.wantError)
			}
		})
	}

	parameter := filter(map[string]any{"type": "string"})
	if err := adaptViewFilters(document(parameter)); err != nil {
		t.Fatal(err)
	}
	schema, _ := parameter["schema"].(map[string]any)
	if schema["type"] != "array" || parameter["style"] != "form" || parameter["explode"] != true {
		t.Fatalf("filter parameter not rewritten to a repeatable array: %v", parameter)
	}

	nativeArray := filter(map[string]any{"type": "array", "items": map[string]any{"type": "string"}})
	if err := adaptViewFilters(document(nativeArray)); err != nil {
		t.Fatal(err)
	}
	nativeSchema, _ := nativeArray["schema"].(map[string]any)
	if nativeSchema["type"] != "array" || nativeArray["style"] != "form" || nativeArray["explode"] != true {
		t.Fatalf("native array filter parameter not preserved as repeatable array: %v", nativeArray)
	}
}

func TestAdaptAuditEntryFailsClosedOnDrift(t *testing.T) {
	for _, tc := range []struct {
		name      string
		schemas   map[string]any
		wantError string
	}{
		{"missing schema", map[string]any{}, "missing AuditEntry schema"},
		{"allOf without properties", map[string]any{"AuditEntry": map[string]any{
			"allOf": []any{map[string]any{"$ref": "#/components/schemas/AuditEntryBase"}},
		}}, "AuditEntry missing properties"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			document := map[string]any{"components": map[string]any{"schemas": tc.schemas}}
			if err := adaptAuditEntry(document); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("adaptAuditEntry = %v, want error containing %q", err, tc.wantError)
			}
		})
	}

	properties := map[string]any{}
	document := map[string]any{"components": map[string]any{"schemas": map[string]any{
		"AuditEntry": map[string]any{"properties": properties},
	}}}
	if err := adaptAuditEntry(document); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"on_behalf_of", "before_digest", "after_digest"} {
		if _, ok := properties[name]; !ok {
			t.Fatalf("AuditEntry missing injected %s property", name)
		}
	}
}

func TestAdaptHookAttachmentPreconditions(t *testing.T) {
	ifMatchParam := func() map[string]any {
		return map[string]any{
			"in":          "header",
			"name":        "If-Match",
			"required":    false,
			"description": "ETag precondition",
			"schema":      map[string]any{"type": "string"},
		}
	}
	idemParam := func() map[string]any {
		return map[string]any{
			"in":       "header",
			"name":     "Idempotency-Key",
			"required": false,
			"schema":   map[string]any{"type": "string"},
		}
	}
	pathParam := func(name string) map[string]any {
		return map[string]any{
			"in":       "path",
			"name":     name,
			"required": true,
			"schema":   map[string]any{"type": "string"},
		}
	}

	doc := map[string]any{
		"paths": map[string]any{
			hookPath: map[string]any{
				"put":    map[string]any{"parameters": []any{pathParam("name"), ifMatchParam(), idemParam()}},
				"delete": map[string]any{"parameters": []any{pathParam("name"), ifMatchParam(), idemParam()}},
			},
			hookAttachmentPath: map[string]any{
				"put":    map[string]any{"parameters": []any{pathParam("name"), pathParam("target"), idemParam()}},
				"delete": map[string]any{"parameters": []any{pathParam("name"), pathParam("target"), idemParam()}},
			},
		},
	}

	if err := adaptHookAttachmentPreconditions(doc); err != nil {
		t.Fatalf("adaptHookAttachmentPreconditions: %v", err)
	}
	attachment := doc["paths"].(map[string]any)[hookAttachmentPath].(map[string]any)
	for _, method := range []string{"put", "delete"} {
		params := attachment[method].(map[string]any)["parameters"].([]any)
		if len(params) != 4 {
			t.Fatalf("%s parameters len = %d, want 4", method, len(params))
		}
		if !isIfMatchHeader(params[2]) {
			t.Fatalf("%s expected If-Match inserted before Idempotency-Key, got %#v", method, params[2])
		}
	}

	// Idempotent when If-Match is already present.
	if err := adaptHookAttachmentPreconditions(doc); err != nil {
		t.Fatalf("second adaptHookAttachmentPreconditions: %v", err)
	}
	for _, method := range []string{"put", "delete"} {
		params := attachment[method].(map[string]any)["parameters"].([]any)
		if len(params) != 4 {
			t.Fatalf("%s duplicated If-Match: len = %d", method, len(params))
		}
	}

	// Fails when hook operation itself lacks If-Match.
	missingDoc := map[string]any{
		"paths": map[string]any{
			hookPath: map[string]any{
				"put": map[string]any{"parameters": []any{pathParam("name")}},
			},
			hookAttachmentPath: map[string]any{
				"put": map[string]any{"parameters": []any{pathParam("name"), pathParam("target")}},
			},
		},
	}
	if err := adaptHookAttachmentPreconditions(missingDoc); err == nil || !strings.Contains(err.Error(), "missing If-Match") {
		t.Fatalf("expected missing If-Match error, got %v", err)
	}
}
