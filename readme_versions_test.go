package busbar

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadmeVersionMarkerIgnoresHTMLComments(t *testing.T) {
	for _, tool := range []string{"sh", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("README version check requires %s", tool)
		}
	}
	const marker = "- **Generated from:** busbar OpenAPI `info.version` `1.6.0`\n"
	script, err := os.ReadFile("scripts/check-readme-versions.sh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	scripts := filepath.Join(root, "scripts")
	if err := os.Mkdir(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(scripts, "check-readme-versions.sh")
	write := func(path string, contents []byte) {
		t.Helper()
		if err := os.WriteFile(path, contents, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(scriptPath, script)
	write(filepath.Join(root, "openapi.json"), []byte(`{"info":{"version":"1.6.0"}}`))

	for _, tc := range []struct {
		name    string
		body    string
		wantErr string
	}{
		{"marker inside multiline comment", "<!--\n" + marker + "-->\n", "missing the marker under Versioning"},
		{"marker inside single-line comment", "<!-- " + strings.TrimSpace(marker) + " -->\n", "missing the marker under Versioning"},
		{"heading inside comment", "<!--\n## History\n-->\n" + marker, ""},
		{"fence inside comment", "<!--\n```\n-->\n" + marker, ""},
		{"comment inside fence", "```md\n<!--\n" + marker + "```\n" + marker, ""},
		{"commented history heading cannot hide stale version", marker + "<!--\n### History\n-->\nBuilt for 1.5.0.\n", "outside the History section"},
		{"closing hashes on history heading exempt old versions", marker + "\n### History ###\n\nPreviously 1.5.0.\n", ""},
		{"indented heading ends history section", marker + "\n### History\n\nPreviously 1.5.0.\n\n ## Usage\n\nUse Engine 1.5.0.\n", "outside the History section"},
		{"underlined heading ends history section", marker + "\n### History\n\nPreviously 1.5.0.\n\nUsage\n-----\n\nUse Engine 1.5.0.\n", "outside the History section"},
		{"extra closing backtick on marker is rejected", strings.TrimSuffix(marker, "\n") + "`\n", "missing the marker under Versioning"},
		{"thematic break after blockquote keeps history section open", marker + "\n### History\n\n> Historical note\n---\n\nPreviously 1.5.0.\n", ""},
		{"fence between Versioning text and thematic break does not open Versioning", "### History\n\nVersioning\n```txt\nexample\n```\n---\n\n" + marker, "missing the marker under Versioning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(filepath.Join(root, "README.md"), []byte("## Versioning\n\n"+tc.body))
			output, err := exec.Command("sh", scriptPath).CombinedOutput()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("visible marker rejected: %v\n%s", err, output)
				}
			} else if err == nil || !strings.Contains(string(output), tc.wantErr) {
				t.Fatalf("expected error containing %q, got err=%v\n%s", tc.wantErr, err, output)
			}
		})
	}
}
