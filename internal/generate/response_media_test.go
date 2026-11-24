package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteResponseMediaDispatch(t *testing.T) {
	const fixture = `package busbar

func request() {
	operationPath := busbarOperationPath("./status")
	_ = operationPath
	_ = json.Unmarshal(nil, nil)
}

func ParseFixtureResponse(rsp *http.Response) {
	rsp = responseForJSONParsing(rsp)
	switch {
	case rsp.StatusCode == 204:
		break // No content-type
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && rsp.StatusCode == 400:
		parse400()
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && rsp.StatusCode/100 == 4:
		parse4XX()
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && true:
		parseDefault()
	}
	switch {
	case rsp.StatusCode == 400:
		bindHeaders400()
	}
}

func ParseSingleResponse(rsp *http.Response) {
	switch {
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && true:
		parseDefault()
	}
}
`
	file := filepath.Join(t.TempDir(), "client.gen.go")
	if err := os.WriteFile(file, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rewriteJSONDecoders(file); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := `	switch isJSON := strings.Contains(rsp.Header.Get("Content-Type"), "json"); {
	case rsp.StatusCode == 204:
		break // No content-type
	case isJSON && rsp.StatusCode == 400:
		parse400()
	case isJSON && rsp.StatusCode/100 == 4:
		parse4XX()
	case isJSON && true:
		parseDefault()
	}
	switch {
	case rsp.StatusCode == 400:
		bindHeaders400()
	}
}

func ParseSingleResponse(rsp *http.Response) {
	switch {
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && true:
		parseDefault()
	}
}
`
	if !strings.HasSuffix(string(output), want) {
		t.Fatalf("unexpected response dispatch:\n%s", output)
	}
}
