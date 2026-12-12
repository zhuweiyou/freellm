package archcheck

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const module = "github.com/zhuweiyou/freellm/"

// TestBusinessPackagesDoNotImportEachOther enforces the module boundary:
// business and shared utility packages may never import a business package.
// Only cmd/* may assemble them.
func TestBusinessPackagesDoNotImportEachOther(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("go", "list", "-f", `{{.ImportPath}}|{{join .Imports " "}}`, "./internal/...", "./cmd/...")
	command.Dir = root
	output, err := command.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}

	business := map[string]bool{
		"internal/proxypool": true,
		"internal/opencode":  true,
		"internal/kilo":      true,
		"internal/gateway":   true,
		"internal/sidecar":   true,
	}
	shared := map[string]bool{
		"internal/config":    true,
		"internal/model":     true,
		"internal/httpx":     true,
		"internal/catalog":   true,
		"internal/transport": true,
		"internal/randid":    true,
	}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 {
			continue
		}
		pkg := strings.TrimPrefix(parts[0], module)
		if !business[pkg] && !shared[pkg] {
			continue
		}
		for _, imported := range strings.Fields(parts[1]) {
			imported = strings.TrimPrefix(imported, module)
			if business[imported] && imported != pkg {
				t.Errorf("%s must not import business package %s", pkg, imported)
			}
		}
	}
}
