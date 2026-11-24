package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// rewriteOperationPaths is also used by the focused path regression tests.
func rewriteOperationPaths(file *ast.File) (int, error) {
	count := 0
	var failure error
	ast.Inspect(file, func(node ast.Node) bool {
		if failure != nil {
			return false
		}
		if assign, ok := node.(*ast.AssignStmt); ok {
			changed, err := rewriteOperationPath(assign)
			failure = err
			if changed {
				count++
			}
		}
		return failure == nil
	})
	return count, failure
}

// The template marker carries the raw path and explicit OpenAPI name bindings.
// Percent escapes remain literal, and repeated placeholders reuse their binding.
func rewriteOperationPath(assign *ast.AssignStmt) (bool, error) {
	if len(assign.Rhs) != 1 {
		return false, nil
	}
	call, ok := assign.Rhs[0].(*ast.CallExpr)
	if !ok {
		return false, nil
	}
	name, ok := call.Fun.(*ast.Ident)
	if !ok || name.Name != "busbarOperationPath" {
		return false, nil
	}
	invalid := func() (bool, error) { return false, fmt.Errorf("invalid operation path marker") }
	if len(assign.Lhs) != 1 || assign.Tok != token.DEFINE || call.Ellipsis.IsValid() {
		return invalid()
	}
	target, ok := assign.Lhs[0].(*ast.Ident)
	if !ok || target.Name != "operationPath" || len(call.Args)%2 != 1 {
		return invalid()
	}
	literal := func(expr ast.Expr) (string, error) {
		value, ok := expr.(*ast.BasicLit)
		if !ok || value.Kind != token.STRING {
			return "", fmt.Errorf("expected string literal")
		}
		return strconv.Unquote(value.Value)
	}
	path, err := literal(call.Args[0])
	if err != nil || !strings.HasPrefix(path, "./") {
		return invalid()
	}
	bindings := map[string]ast.Expr{}
	for i := 1; i < len(call.Args); i += 2 {
		key, err := literal(call.Args[i])
		if err != nil || key == "" || bindings[key] != nil {
			return invalid()
		}
		bindings[key] = call.Args[i+1]
	}
	var operands []ast.Expr
	used := map[string]bool{}
	appendLiteral := func(value string) {
		if value != "" {
			operands = append(operands, &ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(value)})
		}
	}
	for {
		start := strings.IndexByte(path, '{')
		if start < 0 {
			if strings.Contains(path, "}") {
				return invalid()
			}
			appendLiteral(path)
			break
		}
		if strings.Contains(path[:start], "}") {
			return invalid()
		}
		appendLiteral(path[:start])
		end := strings.IndexByte(path[start+1:], '}')
		if end < 0 {
			return invalid()
		}
		end += start + 1
		// oapi-codegen groups simple, label, matrix and exploded parameters
		// under their original parameter name when it builds .PathParams.
		key := strings.TrimSuffix(path[start+1:end], "*")
		if key != "" && strings.ContainsRune(".;?", rune(key[0])) {
			key = key[1:]
		}
		binding := bindings[key]
		if binding == nil {
			return invalid()
		}
		used[key] = true
		operands = append(operands, binding)
		path = path[end+1:]
	}
	if len(used) != len(bindings) {
		return invalid()
	}
	if len(operands) == 0 {
		return invalid()
	}
	expression := operands[0]
	for _, operand := range operands[1:] {
		expression = &ast.BinaryExpr{X: expression, Op: token.ADD, Y: operand}
	}
	assign.Rhs[0] = expression
	return true, nil
}
