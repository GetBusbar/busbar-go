package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func readCanonicalSchema(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGenerateRefusesProtectedDiagnosticAliases(t *testing.T) {
	input := readCanonicalSchema(t)
	for _, protected := range []string{"openapi.json", "custom-template.tmpl"} {
		for _, kind := range []string{"direct", "symlink", "hardlink"} {
			t.Run(protected+"/"+kind, func(t *testing.T) {
				t.Chdir(t.TempDir())
				writeDiagnosticFixtures(t, input)
				installFakeGo(t, "#!/bin/sh\nprintf called > runner-called\nexit 1\n")

				original, err := os.ReadFile(protected)
				if err != nil {
					t.Fatal(err)
				}
				output := protected
				if kind != "direct" {
					output = "diagnostic.json"
					if kind == "symlink" {
						err = os.Symlink(protected, output)
					} else {
						err = os.Link(protected, output)
					}
					requireAvailableLink(t, kind, err)
				}
				t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", output)
				if err := generate(); err == nil || !strings.Contains(err.Error(), "derived schema output aliases protected file "+protected) {
					t.Fatalf("expected alias rejection, got %v", err)
				}
				if _, err := os.Stat("runner-called"); !os.IsNotExist(err) {
					t.Fatalf("generator ran: %v", err)
				}
				got, err := os.ReadFile(protected)
				if err != nil || !bytes.Equal(got, original) {
					t.Fatalf("protected input changed: %q (%v)", got, err)
				}
			})
		}
	}
}

func TestGenerateExportsDerivedSchemaAndRunsStagedTool(t *testing.T) {
	input := readCanonicalSchema(t)
	t.Chdir(t.TempDir())
	writeDiagnosticFixtures(t, input)
	installFakeGo(t, stagedToolFixture)
	t.Setenv("BUSBAR_GO_DERIVED_SCHEMA", "diagnostic.json")
	// The fake host query briefly leaves stdout open in a descendant.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := generateContext(ctx); err != nil {
		t.Fatal(err)
	}
	want, err := deriveSchema(input)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("diagnostic.json")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("diagnostic = %q, want %q (%v)", got, want, err)
	}
	if _, err := os.Stat("client.gen.go"); err != nil {
		t.Fatal(err)
	}
	assertNoGenerationTemps(t, ".")
}

func installFakeGo(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake executable requires a Unix shell")
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

func writeDiagnosticFixtures(t *testing.T, input []byte) {
	t.Helper()
	for name, content := range map[string]string{
		"openapi.json":         string(input),
		"oapi-codegen.yaml":    "output-options:\n  user-templates:\n    client.tmpl: custom-template.tmpl\n",
		"custom-template.tmpl": "template fixture",
	} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

const stagedToolFixture = `#!/bin/sh
set -eu
case "$1" in
env)
	/bin/sleep 1 &
	printf '%s\n' linux amd64
	;;
build)
	[ "$2" = "-o" ]
	[ "$4" = "github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen" ]
	[ "$GOOS" = linux ]
	[ "$GOARCH" = amd64 ]
	[ "$GOTMPDIR" = "${3%/*}/gotmp" ]
	[ "$TMPDIR" = "$GOTMPDIR" ]
	[ -d "$GOTMPDIR" ]
	/bin/cat > "$3" <<'TOOL'
#!/bin/sh
set -eu
[ "$1" = "--config=oapi-codegen.yaml" ]
[ "$2" = "-o" ]
[ "${0%/*}" = "${3%/*}" ]
[ -f "$4" ]
[ -f diagnostic.json ]
/bin/cat > "$3" <<'CLIENT'
` + generatedClientFixture + `
CLIENT
TOOL
	/bin/chmod +x "$3"
	;;
*)
	exit 1
	;;
esac
`
