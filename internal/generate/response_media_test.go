package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteResponseMediaDispatch(t *testing.T) {
	const fixture = `package busbar

import (
	"encoding/json"
	"net/http"
	"strings"
)

func request() {
	operationPath := busbarOperationPath("./status")
	_ = operationPath
	_ = json.Unmarshal(nil, nil)
}

func parseFixtureResponse(rsp *http.Response, abort context.CancelFunc) {
	status := snapshotResponseStatus(rsp)
	bodyBytes, contentType, isJSON, err := readResponseForParsing(rsp, abort)
	_, _ = bodyBytes, err
	switch {
	case rsp.StatusCode == 204:
		break // No content-type
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && rsp.StatusCode == 400:
		parse400()
	case rsp.Header.Get("Content-Type") == "application/vnd.busbar.entry+json" && rsp.StatusCode == 401:
		parseEntry()
	case rsp.Header.Get("Content-Type") == "application/vnd.busbar.batch+json" && rsp.StatusCode == 401:
		parseBatch()
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && rsp.StatusCode/100 == 4:
		parse4XX()
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && true:
		parseDefault()
	}
	switch {
	case status.code == 400:
		bindHeaders400()
	}
}

func parseSingleResponse(rsp *http.Response, abort context.CancelFunc) {
	bodyBytes, contentType, isJSON, err := readResponseForParsing(rsp, abort)
	_, _ = bodyBytes, err
	switch {
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && true:
		parseDefault()
	}
}

func parseXMLResponse(rsp *http.Response, abort context.CancelFunc) {
	bodyBytes, contentType, isJSON, err := readResponseForParsing(rsp, abort)
	_, _ = bodyBytes, err
	switch {
	case strings.Contains(rsp.Header.Get("Content-Type"), "xml") && true:
		parseXML()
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
	want := `func parseFixtureResponse(rsp *http.Response, abort context.CancelFunc) {
	status := snapshotResponseStatus(rsp)
	bodyBytes, contentType, isJSON, err := readResponseForParsing(rsp, abort)
	_, _ = bodyBytes, err
	switch {
	case status.code == 204:
		break // No content-type
	case isJSON && status.code == 400:
		parse400()
	case isJSON && contentType == "application/vnd.busbar.entry+json" && status.code == 401:
		parseEntry()
	case isJSON && contentType == "application/vnd.busbar.batch+json" && status.code == 401:
		parseBatch()
	case isJSON && status.code/100 == 4:
		parse4XX()
	case isJSON && true:
		parseDefault()
	}
	switch {
	case status.code == 400:
		bindHeaders400()
	}
}

func parseSingleResponse(rsp *http.Response, abort context.CancelFunc) {
	bodyBytes, _, isJSON, err := readResponseForParsing(rsp, abort)
	_, _ = bodyBytes, err
	switch {
	case isJSON && true:
		parseDefault()
	}
}

func parseXMLResponse(rsp *http.Response, abort context.CancelFunc) {
	bodyBytes, contentType, _, err := readResponseForParsing(rsp, abort)
	_, _ = bodyBytes, err
	switch {
	case strings.Contains(contentType, "xml") && true:
		parseXML()
	}
}
`
	if !strings.HasSuffix(string(output), want) {
		t.Fatalf("unexpected response dispatch:\n%s", output)
	}
	if !strings.Contains(string(output), `"strings"`) || strings.Contains(string(output), `"encoding/json"`) {
		t.Fatalf("unexpected imports:\n%s", output)
	}
}

func TestRewriteJSONOnlyResponsePrunesStringsImport(t *testing.T) {
	const fixture = `package busbar

import (
	"encoding/json"
	"net/http"
	"strings"
)

func operationPath() {
	operationPath := busbarOperationPath("./status")
	_ = operationPath
}

func parseStatusResponse(rsp *http.Response, abort context.CancelFunc) {
	bodyBytes, contentType, isJSON, err := readResponseForParsing(rsp, abort)
	_ = err
	switch {
	case strings.Contains(rsp.Header.Get("Content-Type"), "json") && true:
		_ = json.Unmarshal(bodyBytes, nil)
	}
}
`
	for _, tt := range []struct {
		name    string
		extra   string
		hasJSON bool
	}{
		{"no remaining selectors", "", false},
		{"remaining JSON type", "var _ json.Number", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "client.gen.go")
			if err := os.WriteFile(file, []byte(fixture+tt.extra), 0600); err != nil {
				t.Fatal(err)
			}
			if err := rewriteJSONDecoders(file); err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(output), `"strings"`) || strings.Contains(string(output), `"encoding/json"`) != tt.hasJSON {
				t.Fatalf("unexpected imports:\n%s", output)
			}
		})
	}
}
