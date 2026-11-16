package main

import (
	"fmt"
	"strconv"
	"strings"
)

// walkSchemaDocument follows OpenAPI containers, then only JSON Schema keywords.
// Examples, defaults, extensions, and names in schema maps are literal data.
func walkSchemaDocument(value any) error {
	root, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	if _, openapi := root["openapi"]; !openapi {
		// Also accept standalone schema fixtures and documents with only components.
		if _, components := root["components"]; !components {
			return walkSchema(value, "")
		}
	}
	return walkOpenAPI(root, "", "document")
}

func pointer(parent, key string) string {
	return parent + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func walkOpenAPI(value any, path, kind string) error {
	node, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	single := func(key, target string) error {
		child, exists := node[key]
		if !exists {
			return nil
		}
		return walkOpenAPI(child, pointer(path, key), target)
	}
	mapping := func(key, target string) error {
		values, _ := node[key].(map[string]any)
		if len(values) == 0 {
			return nil
		}
		mapPath := pointer(path, key)
		for name, child := range values {
			if (kind == "document" && key == "paths" || kind == "operation" && key == "responses") && strings.HasPrefix(name, "x-") {
				continue
			}
			if err := walkOpenAPI(child, pointer(mapPath, name), target); err != nil {
				return err
			}
		}
		return nil
	}
	list := func(key, target string) error {
		values, _ := node[key].([]any)
		if len(values) == 0 {
			return nil
		}
		listPath := pointer(path, key)
		for i, child := range values {
			if err := walkOpenAPI(child, pointer(listPath, strconv.Itoa(i)), target); err != nil {
				return err
			}
		}
		return nil
	}
	switch kind {
	case "document":
		for key, target := range map[string]string{"components": "components", "paths": "path", "webhooks": "path"} {
			var err error
			if key == "components" {
				err = single(key, target)
			} else {
				err = mapping(key, target)
			}
			if err != nil {
				return err
			}
		}
	case "components":
		for key, target := range map[string]string{"schemas": "schema", "parameters": "parameter", "headers": "parameter", "requestBodies": "body", "responses": "response", "callbacks": "callback", "pathItems": "path"} {
			if err := mapping(key, target); err != nil {
				return err
			}
		}
	case "path":
		if err := list("parameters", "parameter"); err != nil {
			return err
		}
		for _, key := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace", "query"} {
			if err := single(key, "operation"); err != nil {
				return err
			}
		}
	case "operation":
		if err := list("parameters", "parameter"); err != nil {
			return err
		}
		if err := single("requestBody", "body"); err != nil {
			return err
		}
		if err := mapping("responses", "response"); err != nil {
			return err
		}
		return mapping("callbacks", "callback")
	case "callback":
		for key, child := range node {
			if key != "$ref" && !strings.HasPrefix(key, "x-") {
				if err := walkOpenAPI(child, pointer(path, key), "path"); err != nil {
					return err
				}
			}
		}
	case "response":
		if err := mapping("headers", "parameter"); err != nil {
			return err
		}
		return mapping("content", "media")
	case "parameter":
		if err := single("schema", "schema"); err != nil {
			return err
		}
		return mapping("content", "media")
	case "body":
		return mapping("content", "media")
	case "media":
		if err := single("schema", "schema"); err != nil {
			return err
		}
		return mapping("encoding", "encoding")
	case "encoding":
		return mapping("headers", "parameter")
	case "schema":
		return walkSchema(value, path)
	}
	return nil
}

func walkSchema(value any, path string) error {
	node, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	if _, typed := node["type"]; !typed {
		switch node["const"].(type) {
		case string:
			node["type"] = "string"
		case bool:
			node["type"] = "boolean"
			// A plain bool avoids an exported enum constant for a single literal.
			setGoType(node, "bool")
		}
		if values, ok := node["enum"].([]any); ok && len(values) > 0 {
			allStrings := true
			for _, item := range values {
				if _, ok := item.(string); !ok {
					allStrings = false
					break
				}
			}
			if allStrings {
				node["type"] = "string"
			}
		}
	}
	if err := adaptExactNumber(node); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if scale, annotated := node["x-busbar-count-scale"]; annotated {
		if scale != countScale {
			return fmt.Errorf("%s: unsupported x-busbar-count-scale: %v", path, scale)
		}
		if !schemaHasType(node, "number") {
			return fmt.Errorf("%s: count schema must retain numeric JSON wire type", path)
		}
		setGoType(node, "json.Number")
	}
	for _, key := range []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas"} {
		children, _ := node[key].(map[string]any)
		if len(children) == 0 {
			continue
		}
		mapPath := pointer(path, key)
		for name, child := range children {
			if err := walkSchema(child, pointer(mapPath, name)); err != nil {
				return err
			}
		}
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		children, _ := node[key].([]any)
		if len(children) == 0 {
			continue
		}
		listPath := pointer(path, key)
		for i, child := range children {
			if err := walkSchema(child, pointer(listPath, strconv.Itoa(i))); err != nil {
				return err
			}
		}
	}
	for _, key := range []string{"items", "additionalItems", "additionalProperties", "unevaluatedItems", "unevaluatedProperties", "contains", "propertyNames", "not", "if", "then", "else", "contentSchema"} {
		child, exists := node[key]
		if !exists {
			continue
		}
		if children, ok := child.([]any); ok && key == "items" {
			if len(children) == 0 {
				continue
			}
			listPath := pointer(path, key)
			for i, child := range children {
				if err := walkSchema(child, pointer(listPath, strconv.Itoa(i))); err != nil {
					return err
				}
			}
		} else if err := walkSchema(child, pointer(path, key)); err != nil {
			return err
		}
	}
	// Draft-07 dependencies may contain either schemas or literal name arrays.
	children, _ := node["dependencies"].(map[string]any)
	if len(children) == 0 {
		return nil
	}
	mapPath := pointer(path, "dependencies")
	for name, child := range children {
		if err := walkSchema(child, pointer(mapPath, name)); err != nil {
			return err
		}
	}
	return nil
}
