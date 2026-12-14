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
		name string
		body string
		pass bool
	}{
		{"marker inside multiline comment", "<!--\n" + marker + "-->\n", false},
		{"marker inside single-line comment", "<!-- " + strings.TrimSpace(marker) + " -->\n", false},
		{"heading inside comment", "<!--\n## History\n-->\n" + marker, true},
		{"fence inside comment", "<!--\n```\n-->\n" + marker, true},
		{"comment inside fence", "```md\n<!--\n" + marker + "```\n" + marker, true},
		{"commented history heading cannot hide stale version", marker + "<!--\n### History\n-->\nBuilt for 1.5.0.\n", false},
		{"closing hashes on history heading exempt old versions", marker + "\n### History ###\n\nPreviously 1.5.0.\n", true},
		{"indented heading ends history section", marker + "\n### History\n\nPreviously 1.5.0.\n\n ## Usage\n\nUse Engine 1.5.0.\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(filepath.Join(root, "README.md"), []byte("## Versioning\n\n"+tc.body))
			output, err := exec.Command("sh", scriptPath).CombinedOutput()
			if tc.pass {
				if err != nil {
					t.Fatalf("visible marker rejected: %v\n%s", err, output)
				}
			} else if err == nil || (!strings.Contains(string(output), "missing the marker under Versioning") && !strings.Contains(string(output), "outside the History section")) {
				t.Fatalf("hidden marker or stale version did not trigger the expected failure: %v\n%s", err, output)
			}
		})
	}
}
