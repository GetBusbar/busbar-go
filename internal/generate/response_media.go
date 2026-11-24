package main

import (
	"go/ast"
	"go/token"
	"strings"
)

// Reuse oapi-codegen's JSON predicate across cases within one response switch.
// Keep explicit, ranged, fallback, and bodyless status cases in upstream order.
func cacheResponseJSONChecks(function *ast.FuncDecl, sourceFile *token.File, source []byte) {
	if function.Recv != nil || function.Body == nil ||
		!strings.HasPrefix(function.Name.Name, "Parse") || !strings.HasSuffix(function.Name.Name, "Response") {
		return
	}

	const check = `strings.Contains(rsp.Header.Get("Content-Type"), "json")`
	for _, statement := range function.Body.List {
		dispatch, ok := statement.(*ast.SwitchStmt)
		if !ok || dispatch.Init != nil || dispatch.Tag != nil {
			continue
		}
		var conditions []*ast.BinaryExpr
		for _, statement := range dispatch.Body.List {
			clause := statement.(*ast.CaseClause)
			for _, expression := range clause.List {
				condition, ok := expression.(*ast.BinaryExpr)
				if ok && condition.Op == token.LAND &&
					string(source[sourceFile.Offset(condition.X.Pos()):sourceFile.Offset(condition.X.End())]) == check {
					conditions = append(conditions, condition)
				}
			}
		}
		if len(conditions) < 2 {
			continue
		}

		// Build the initializer without source positions so comments from earlier
		// cases (such as "No content-type") stay with their original cases.
		dispatch.Init = &ast.AssignStmt{
			Lhs: []ast.Expr{ast.NewIdent("isJSON")},
			Tok: token.DEFINE,
			Rhs: []ast.Expr{responseJSONCheck()},
		}
		for _, condition := range conditions {
			condition.X = &ast.Ident{NamePos: condition.X.Pos(), Name: "isJSON"}
		}
	}
}

func responseJSONCheck() ast.Expr {
	header := &ast.SelectorExpr{X: ast.NewIdent("rsp"), Sel: ast.NewIdent("Header")}
	contentType := &ast.CallExpr{
		Fun:  &ast.SelectorExpr{X: header, Sel: ast.NewIdent("Get")},
		Args: []ast.Expr{&ast.BasicLit{Kind: token.STRING, Value: `"Content-Type"`}},
	}
	return &ast.CallExpr{
		Fun:  &ast.SelectorExpr{X: ast.NewIdent("strings"), Sel: ast.NewIdent("Contains")},
		Args: []ast.Expr{contentType, &ast.BasicLit{Kind: token.STRING, Value: `"json"`}},
	}
}
