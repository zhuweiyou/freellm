package archcheck

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const module = "github.com/zhuweiyou/freellm/"

// businessDomains lists the top-level business packages. A subpackage of a
// business package belongs to the same domain: imports inside one domain are
// allowed, cross-domain imports are not. Shared/utility packages (including
// internal/proxyparse) may not import any business domain either.
var businessDomains = []string{
	"internal/proxypool",
	"internal/opencode",
	"internal/kilo",
	"internal/gateway",
	"internal/sidecar",
}

// domainOf returns the business domain pkg belongs to ("" if none).
func domainOf(pkg string) string {
	for _, domain := range businessDomains {
		if pkg == domain || strings.HasPrefix(pkg, domain+"/") {
			return domain
		}
	}
	return ""
}

// TestBusinessPackagesDoNotImportEachOther enforces the module boundary:
// business and shared utility packages may never import a business package
// from another domain. Only cmd/* may assemble them.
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

	shared := map[string]bool{
		"internal/config":     true,
		"internal/model":      true,
		"internal/httpx":      true,
		"internal/catalog":    true,
		"internal/transport":  true,
		"internal/randid":     true,
		"internal/proxyparse": true,
	}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 {
			continue
		}
		pkg := strings.TrimPrefix(parts[0], module)
		from := domainOf(pkg)
		if from == "" && !shared[pkg] {
			continue
		}
		for _, imported := range strings.Fields(parts[1]) {
			imported = strings.TrimPrefix(imported, module)
			if to := domainOf(imported); to != "" && to != from {
				t.Errorf("%s must not import business package %s", pkg, imported)
			}
		}
	}
}
