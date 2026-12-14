package main

import (
	"bytes"
	"fmt"
	"go/ast"

	"go/token"
)

// The generator's templates expose the underlying schema type, which can
// omit the pointer used for nullable map elements. Bind the template marker
// to the actual element type in the generated struct.
func resolveAdditionalPropertyTypes(file *ast.File, positions *token.File, source []byte) ([]byte, error) {
	const marker = "busbarAdditionalPropertyValue"
	elements := make(map[string][]byte)
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range group.Specs {
			model, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			structure, ok := model.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, field := range structure.Fields.List {
				if len(field.Names) == 1 && field.Names[0].Name == "AdditionalProperties" {
					if mapping, ok := field.Type.(*ast.MapType); ok {
						elements[model.Name.Name] = source[positions.Offset(mapping.Value.Pos()):positions.Offset(mapping.Value.End())]
					}
				}
			}
		}
	}
	var output bytes.Buffer
	last := 0
	for _, decl := range file.Decls {
		method, ok := decl.(*ast.FuncDecl)
		if !ok || method.Recv == nil {
			continue
		}
		receiver := method.Recv.List[0].Type
		if pointer, ok := receiver.(*ast.StarExpr); ok {
			receiver = pointer.X
		}
		var element []byte
		if name, ok := receiver.(*ast.Ident); ok {
			element = elements[name.Name]
		}
		var missing bool
		ast.Inspect(method, func(node ast.Node) bool {
			name, ok := node.(*ast.Ident)
			if !ok || name.Name != marker {
				return true
			}
			if element == nil {
				missing = true
				return false
			}
			output.Write(source[last:positions.Offset(name.Pos())])
			output.Write(element)
			last = positions.Offset(name.End())
			return false
		})
		if missing {
			return nil, fmt.Errorf("missing additional properties map for %s", method.Name)
		}
	}
	if last == 0 {
		return nil, nil
	}
	output.Write(source[last:])
	return output.Bytes(), nil
}
