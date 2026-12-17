package main

import (
	"go/ast"
	"go/token"
	"strconv"

	"github.com/oapi-codegen/oapi-codegen/v2/pkg/util"
	"golang.org/x/tools/go/ast/astutil"
)

// Use the pre-close snapshots for upstream dispatch predicates in our parsers.
func rewriteResponseJSONChecks(function *ast.FuncDecl, sourceFile *token.File, source []byte) int {
	if function.Recv != nil || function.Body == nil {
		return 0
	}

	var contentType, isJSON *ast.Ident
	var usesJSON bool
	rewritten := 0
	sourceOf := func(expr ast.Expr) string {
		return string(source[sourceFile.Offset(expr.Pos()):sourceFile.Offset(expr.End())])
	}
	const header = `rsp.Header.Get("Content-Type")`
	for _, statement := range function.Body.List {
		if assign, ok := statement.(*ast.AssignStmt); ok && len(assign.Lhs) == 4 && len(assign.Rhs) == 1 {
			if call, ok := assign.Rhs[0].(*ast.CallExpr); ok {
				switch sourceOf(call.Fun) {
				case "readResponseForParsing", "readStreamResponseForParsing":
					contentType, _ = assign.Lhs[1].(*ast.Ident)
					isJSON, _ = assign.Lhs[2].(*ast.Ident)
				}
			}
		}
		dispatch, ok := statement.(*ast.SwitchStmt)
		if !ok || contentType == nil || isJSON == nil || dispatch.Init != nil || dispatch.Tag != nil {
			continue
		}
		for _, statement := range dispatch.Body.List {
			clause := statement.(*ast.CaseClause)
			// Rewrite top-level response JSON unmarshals inside parse*Response switch
			// arms so JSON `null` cannot silently produce a populated typed response.
			ast.Inspect(clause, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 2 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Unmarshal" {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "json" && sourceOf(call.Args[0]) == "bodyBytes" {
					call.Fun = ast.NewIdent("unmarshalJSONResponse")
					rewritten++
				}
				return true
			})
			for i, expression := range clause.List {
				clause.List[i] = astutil.Apply(expression, func(cursor *astutil.Cursor) bool {
					if selector, ok := cursor.Node().(*ast.SelectorExpr); ok && sourceOf(selector) == "rsp.StatusCode" {
						cursor.Replace(&ast.SelectorExpr{
							X:   ast.NewIdent("status"),
							Sel: ast.NewIdent("code"),
						})
						return false
					}
					return true
				}, nil).(ast.Expr)
				condition, ok := expression.(*ast.BinaryExpr)
				if !ok || condition.Op != token.LAND {
					continue
				}
				switch check := condition.X.(type) {
				case *ast.CallExpr:
					if len(check.Args) != 2 || sourceOf(check.Fun) != "strings.Contains" || sourceOf(check.Args[0]) != header {
						continue
					}
					if sourceOf(check.Args[1]) == `"json"` {
						condition.X = &ast.Ident{NamePos: check.Pos(), Name: isJSON.Name}
						usesJSON = true
					} else {
						check.Args[0] = &ast.Ident{NamePos: check.Args[0].Pos(), Name: contentType.Name}
					}
				case *ast.BinaryExpr:
					if check.Op != token.EQL || sourceOf(check.X) != header {
						continue
					}
					mediaType, err := strconv.Unquote(sourceOf(check.Y))
					if err != nil {
						continue
					}
					check.X = &ast.Ident{NamePos: check.X.Pos(), Name: contentType.Name}
					if mediaType == "text/x-json" || util.IsMediaTypeJson(mediaType) {
						flag := &ast.Ident{NamePos: check.Pos(), Name: isJSON.Name}
						condition.X = &ast.BinaryExpr{X: flag, Op: token.LAND, Y: check}
						usesJSON = true
					}
				}
			}
		}
	}
	if contentType != nil {
		used := false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok && ident != contentType && ident.Name == contentType.Name {
				used = true
			}
			return !used
		})
		if !used {
			contentType.Name = "_"
		}
	}
	if isJSON != nil && !usesJSON {
		isJSON.Name = "_"
	}
	return rewritten
}
