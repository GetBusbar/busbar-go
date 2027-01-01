// Command generate derives Go exact-number mappings without changing openapi.json.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
	"golang.org/x/tools/go/ast/astutil"
)

const (
	exactIntegerBits  json.Number = "64"
	countMantissaBits json.Number = "128"
	countScale        json.Number = "6"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := generateContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate() error {
	return generateContext(context.Background())
}

var defaultGeneratorRunner generatorRunner = runGenerator

func generateContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	input, err := os.ReadFile("openapi.json")
	if err != nil {
		return err
	}
	derived, err := deriveSchema(input)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if output := os.Getenv("BUSBAR_GO_DERIVED_SCHEMA"); output != "" {
		protected, err := protectedGeneratorInputs()
		if err != nil {
			return err
		}
		if err := exportDerived(output, derived, protected...); err != nil {
			return err
		}
	}
	return generateOutput(ctx, ".", sha256.Sum256(input), derived, defaultGeneratorRunner)
}

func deriveSchema(input []byte) ([]byte, error) {
	return deriveSchemaWith(input, func(schema any) error {
		if err := annotateUnsignedParameters(schema); err != nil {
			return err
		}
		if err := annotateNumericModels(schema); err != nil {
			return err
		}
		if err := adaptViewFilters(schema); err != nil {
			return err
		}
		if err := adaptHookAttachmentPreconditions(schema); err != nil {
			return err
		}
		if err := adaptKeyGrantMaps(schema); err != nil {
			return err
		}
		if err := adaptAuditEntry(schema); err != nil {
			return err
		}
		return adaptCounts(schema)
	})
}

func deriveSchemaWith(input []byte, adapt func(any) error) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(input))
	// Schema bounds and examples must retain their exact decimal spelling too.
	decoder.UseNumber()
	var schema any
	if err := decoder.Decode(&schema); err != nil {
		return nil, err
	}
	switch err := decoder.Decode(new(any)); err {
	case io.EOF:
	case nil:
		return nil, fmt.Errorf("expected one OpenAPI JSON document")
	default:
		return nil, fmt.Errorf("expected one OpenAPI JSON document: %w", err)
	}
	if err := adapt(schema); err != nil {
		return nil, err
	}
	return json.Marshal(schema)
}

func protectedGeneratorInputs() ([]string, error) {
	const config = "oapi-codegen.yaml"
	data, err := os.ReadFile(config)
	if err != nil {
		return nil, err
	}
	var options struct {
		Output struct {
			Templates map[string]string `yaml:"user-templates"`
		} `yaml:"output-options"`
	}
	if err := yaml.Unmarshal(data, &options); err != nil {
		return nil, fmt.Errorf("read generator configuration: %w", err)
	}
	templates := make([]string, 0, len(options.Output.Templates))
	for _, path := range options.Output.Templates {
		if !strings.Contains(path, "\n") {
			templates = append(templates, path)
		}
	}
	slices.Sort(templates)
	return append([]string{"openapi.json", "client.gen.go", config, "go.mod", "go.sum", publicationLockName}, templates...), nil
}

const (
	instanceViewPath   = "/api/v1/admin/kinds/{kind}/instances/{id}/views/{view}"
	hookPath           = "/api/v1/admin/hooks/{name}"
	hookAttachmentPath = hookPath + "/attachments/{target}"
)

func isIfMatchHeader(parameter any) bool {
	param, ok := parameter.(map[string]any)
	return ok && param["in"] == "header" && param["name"] == "If-Match"
}

func cloneJSONValue(value any) (any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var cloned any
	if err := decoder.Decode(&cloned); err != nil {
		return nil, err
	}
	return cloned, nil
}

// The pinned engine enforces If-Match on hook attachment writes and documents
// its 400 and 409 failures, but its schema omits the header parameter there.
// Reuse the hook's own definition; a schema that already declares the header
// is left unchanged.
func adaptHookAttachmentPreconditions(document any) error {
	root, _ := document.(map[string]any)
	paths, _ := root["paths"].(map[string]any)
	attachment, _ := paths[hookAttachmentPath].(map[string]any)
	hook, _ := paths[hookPath].(map[string]any)
	for _, method := range []string{"put", "delete"} {
		operation, ok := attachment[method].(map[string]any)
		if !ok {
			continue
		}
		parameters, _ := operation["parameters"].([]any)
		if slices.ContainsFunc(parameters, isIfMatchHeader) {
			continue
		}
		hookOp, _ := hook[method].(map[string]any)
		hookParams, _ := hookOp["parameters"].([]any)
		standardIdx := slices.IndexFunc(hookParams, isIfMatchHeader)
		if standardIdx < 0 {
			return fmt.Errorf("missing If-Match definition on %s %s", strings.ToUpper(method), hookPath)
		}
		cloned, err := cloneJSONValue(hookParams[standardIdx])
		if err != nil {
			return fmt.Errorf("clone If-Match definition for %s %s: %w", strings.ToUpper(method), hookAttachmentPath, err)
		}
		insertAt := slices.IndexFunc(parameters, func(parameter any) bool {
			param, ok := parameter.(map[string]any)
			return ok && param["in"] == "header"
		})
		if insertAt < 0 {
			insertAt = len(parameters)
		}
		operation["parameters"] = slices.Insert(parameters, insertAt, cloned)
	}
	return nil
}

func annotateUnsignedParameters(document any) error {
	root, _ := document.(map[string]any)
	paths, _ := root["paths"].(map[string]any)
	for _, target := range []struct {
		path, location string
		names          []string
	}{
		{"/api/v1/admin/audit/range", "query", []string{"from", "to"}},
		{"/api/v1/admin/config/diff", "query", []string{"from", "to"}},
		{"/api/v1/admin/config/versions/{v}", "path", []string{"v"}},
		{"/api/v1/admin/records", "query", []string{"from_ms", "to_ms"}},
		{"/api/v1/admin/records/stream", "query", []string{"from_ms", "to_ms"}},
		{instanceViewPath, "query", []string{"from_ms", "to_ms", "step_s"}},
	} {
		path, _ := paths[target.path].(map[string]any)
		get, _ := path["get"].(map[string]any)
		parameters, _ := get["parameters"].([]any)
		found := make(map[string]bool, len(target.names))
		for _, value := range parameters {
			parameter, _ := value.(map[string]any)
			name, _ := parameter["name"].(string)
			if parameter["in"] != target.location || !slices.Contains(target.names, name) {
				continue
			}
			schema, _ := parameter["schema"].(map[string]any)
			if !schemaHasType(schema, "integer") {
				return fmt.Errorf("GET %s %s parameter %q requires an integer schema for the uint64 override", target.path, target.location, name)
			}
			setGoType(schema, "uint64")
			found[name] = true
		}
		for _, name := range target.names {
			if !found[name] {
				return fmt.Errorf("GET %s missing %s parameter %q for the uint64 override", target.path, target.location, name)
			}
		}
	}
	return nil
}

func adaptViewFilters(document any) error {
	root, _ := document.(map[string]any)
	paths, _ := root["paths"].(map[string]any)
	view, _ := paths[instanceViewPath].(map[string]any)
	get, _ := view["get"].(map[string]any)
	parameters, _ := get["parameters"].([]any)
	rewritten := 0
	for _, value := range parameters {
		parameter, _ := value.(map[string]any)
		if parameter["in"] != "query" || parameter["name"] != "filter" {
			continue
		}
		schema, _ := parameter["schema"].(map[string]any)
		switch {
		case schemaHasType(schema, "string"):
			parameter["schema"] = map[string]any{"type": "array", "items": schema}
		case schemaHasType(schema, "array"):
			items, _ := schema["items"].(map[string]any)
			if !schemaHasType(items, "string") {
				return fmt.Errorf("GET %s query parameter %q requires a string or string-array schema for the repeatable filter override", instanceViewPath, "filter")
			}
		default:
			return fmt.Errorf("GET %s query parameter %q requires a string or string-array schema for the repeatable filter override", instanceViewPath, "filter")
		}
		parameter["style"] = "form"
		parameter["explode"] = true
		rewritten++
	}
	if rewritten != 1 {
		return fmt.Errorf("GET %s requires exactly one query parameter %q for the repeatable filter override, found %d", instanceViewPath, "filter", rewritten)
	}
	return nil
}

func annotateNumericModels(document any) error {
	root, _ := document.(map[string]any)
	components, _ := root["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	for _, target := range []struct {
		path             []string
		wireType, goType string
	}{
		{[]string{"InstancesPage", "properties", "items", "items", "properties", "state", "properties", "since"}, "integer", "uint64"},
		{[]string{"KindsPage", "properties", "items", "items", "properties", "instance_count"}, "integer", "uint64"},
		{[]string{"MetricSample", "properties", "value"}, "number", "float64"},
		{[]string{"MetricHistogram", "properties", "buckets", "items", "properties", "count"}, "number", "float64"},
		{[]string{"MetricHistogram", "properties", "count"}, "number", "float64"},
		{[]string{"MetricHistogram", "properties", "sum"}, "number", "float64"},
		{[]string{"ViewPage", "properties", "as_of"}, "integer", "uint64"},
		{[]string{"ConfigTreeView", "properties", "config_generation"}, "integer", "uint64"},
		{[]string{"ConfigTreeView", "properties", "config_version"}, "integer", "uint64"},
		{[]string{"Describe", "properties", "health", "items", "properties", "observed_at"}, "integer", "uint64"},
		{[]string{"Describe", "properties", "runtime", "properties", "plane", "properties", "data_routes", "items", "properties", "route"}, "integer", "uint64"},
		{[]string{"Describe", "properties", "runtime", "properties", "plane", "properties", "routes", "items", "properties", "route"}, "integer", "uint64"},
	} {
		schema := schemas
		for _, key := range target.path {
			schema, _ = schema[key].(map[string]any)
		}
		if !schemaHasType(schema, target.wireType) {
			return fmt.Errorf("/components/schemas/%s requires a %s schema for the %s override", strings.Join(target.path, "/"), target.wireType, target.goType)
		}
		setGoType(schema, target.goType)
	}
	return nil
}

// Preserve the scheme-4 fields named by the audit hash recipe.
func adaptAuditEntry(document any) error {
	root, _ := document.(map[string]any)
	components, _ := root["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	entry, ok := schemas["AuditEntry"].(map[string]any)
	if !ok {
		return fmt.Errorf("missing AuditEntry schema for scheme-4 field adaptation")
	}
	properties, ok := entry["properties"].(map[string]any)
	if !ok {
		return fmt.Errorf("AuditEntry missing properties for scheme-4 field adaptation")
	}
	for _, name := range []string{"on_behalf_of", "before_digest", "after_digest"} {
		if _, exists := properties[name]; !exists {
			properties[name] = map[string]any{"type": []any{"string", "null"}}
		}
	}
	return nil
}

// oapi-codegen has no struct field for patternProperties. Use its extension
// map for the key write schemas and validate names in the generated codec.
func adaptKeyGrantMaps(document any) error {
	root, ok := document.(map[string]any)
	if !ok {
		return fmt.Errorf("expected OpenAPI document object")
	}
	components, ok := root["components"].(map[string]any)
	if !ok {
		return fmt.Errorf("missing components in OpenAPI document")
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return fmt.Errorf("missing components.schemas in OpenAPI document")
	}
	for _, name := range []string{"CreateKeyReq", "UpdateKeyReq"} {
		schema, ok := schemas[name].(map[string]any)
		if !ok {
			return fmt.Errorf("missing %s schema for key grant adaptation", name)
		}
		patterns, ok := schema["patternProperties"].(map[string]any)
		if !ok {
			return fmt.Errorf("%s missing patternProperties for key grant adaptation", name)
		}
		grant, ok := patterns[keyGrantPattern].(map[string]any)
		if !ok {
			return fmt.Errorf("%s missing patternProperties[%q]", name, keyGrantPattern)
		}
		schema["additionalProperties"] = grant
	}
	return nil
}

const keyGrantPattern = "^allowed_[a-z][a-z0-9_]*$"

func adaptCounts(value any) error {
	return walkSchemaDocument(value)
}

// adaptExactNumber follows the server's lossless-number-token-v1 metadata.
// Builtin 64-bit integers remain numeric JSON; exact Count numeric arms use
// json.Number, including the legacy numeric arm of a string-or-number union.
func adaptExactNumber(node map[string]any) error {
	value, annotated := node["x-busbar-exact-number"]
	if !annotated {
		return nil
	}
	metadata, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("x-busbar-exact-number must be an object")
	}
	if format, present := metadata["integer_format"]; present {
		if !schemaHasType(node, "integer") {
			return fmt.Errorf("exact integer metadata requires an integer JSON wire type")
		}
		switch format {
		case "uint64", "uint":
			setGoType(node, "uint64")
		case "int64":
			setGoType(node, "int64")
		default:
			return fmt.Errorf("unsupported exact integer format: %v", format)
		}
		return nil
	}
	if bits, present := metadata["bits"]; present {
		if bits != exactIntegerBits || !schemaHasType(node, "integer") {
			return fmt.Errorf("unsupported exact integer width or wire type: %v", bits)
		}
		switch metadata["signed"] {
		case true:
			setGoType(node, "int64")
		case false:
			setGoType(node, "uint64")
		default:
			return fmt.Errorf("exact integer signedness must be a boolean")
		}
		return nil
	}
	if bits, present := metadata["mantissa_bits"]; present {
		if bits != countMantissaBits || metadata["scale"] != countScale || metadata["signed"] != true {
			return fmt.Errorf("unsupported exact Count range or scale")
		}
		if schemaHasType(node, "number") {
			setGoType(node, "json.Number")
			return nil
		}
		if schemaHasType(node, "string") {
			return nil
		}
		found := false
		for _, keyword := range []string{"anyOf", "oneOf"} {
			if branches, ok := node[keyword].([]any); ok {
				for _, branch := range branches {
					if child, ok := branch.(map[string]any); ok && schemaHasType(child, "number") {
						setGoType(child, "json.Number")
						found = true
					}
				}
			}
		}
		if found {
			return nil
		}
		return fmt.Errorf("exact Count metadata requires a number, string, or numeric union")
	}
	return fmt.Errorf("unsupported x-busbar-exact-number metadata")
}

func schemaHasType(node map[string]any, wanted string) bool {
	if node["type"] == wanted {
		return true
	}
	if types, ok := node["type"].([]any); ok {
		found := false
		for _, value := range types {
			if value == wanted {
				found = true
			} else if value != "null" {
				return false
			}
		}
		return found
	}
	return false
}

func setGoType(node map[string]any, name string) {
	node["x-go-type"] = name
	if name == "uint64" || name == "int64" {
		node["format"] = name
	}
	// All generated clients already import encoding/json for their parsers.
	// Explicit x-go-type-import would duplicate that import in oapi-codegen v2.8.
	delete(node, "x-go-type-import")
}

// Rewrite decoder calls in the owning generation recipe so union accessors,
// additional-property models and response parsers share the same lossless JSON
// behavior. Concrete numeric destination types retain encoding/json semantics.
func rewriteJSONDecoders(path string) error {
	input, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	positions := token.NewFileSet()
	file, err := parser.ParseFile(positions, path, input, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	sourceFile := positions.File(file.Pos())
	resolved, err := resolveAdditionalPropertyTypes(file, sourceFile, input)
	if err != nil {
		return err
	}
	if resolved != nil {
		input = resolved
		positions = token.NewFileSet()
		file, err = parser.ParseFile(positions, path, input, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		sourceFile = positions.File(file.Pos())
	}
	replaced, paths := 0, 0
	var usesJSON, usesStrings bool
	var failure error
	ast.Inspect(file, func(node ast.Node) bool {
		if failure != nil {
			return false
		}
		if function, ok := node.(*ast.FuncDecl); ok {
			replaced += rewriteResponseJSONChecks(function, sourceFile, input)
		}
		if assign, ok := node.(*ast.AssignStmt); ok {
			changed, err := rewriteOperationPath(assign)
			if err != nil {
				failure = err
				return false
			}
			if changed {
				paths++
			}
		}
		// Inspect visits child selectors after their owning calls and functions
		// have been rewritten. Count any matching qualifier conservatively.
		if selector, ok := node.(*ast.SelectorExpr); ok {
			if name, ok := selector.X.(*ast.Ident); ok {
				switch name.Name {
				case "json":
					usesJSON = true
				case "strings":
					usesStrings = true
				}
			}
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Unmarshal" {
			return true
		}
		if name, ok := selector.X.(*ast.Ident); ok && name.Name == "json" {
			call.Fun = ast.NewIdent("unmarshalJSONExact")
			replaced++
		}
		return true
	})
	if failure != nil {
		return failure
	}
	if replaced == 0 {
		return fmt.Errorf("generator emitted no JSON decoder calls to adapt")
	}
	if paths == 0 {
		return fmt.Errorf("generator emitted no operation paths to adapt")
	}
	// DeleteImport only removes unnamed imports, preserving explicit aliases.
	if !usesJSON {
		astutil.DeleteImport(positions, file, "encoding/json")
	}
	if !usesStrings {
		astutil.DeleteImport(positions, file, "strings")
	}
	var output bytes.Buffer
	if err := format.Node(&output, positions, file); err != nil {
		return err
	}
	return os.WriteFile(path, output.Bytes(), 0644)
}
