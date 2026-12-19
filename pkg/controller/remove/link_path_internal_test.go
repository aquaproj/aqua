package remove

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
)

func TestController_removePackage_invalidFileName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootDir := filepath.Join(dir, "root")
	pkgDir := filepath.Join(rootDir, "pkgs", "github_release", "github.com", "example", "tool")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rootDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(rootDir, "bin", "tool")
	if err := os.WriteFile(link, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Controller{mode: &config.RemoveMode{Link: true, Package: true}}
	pkg := &registry.PackageInfo{
		Type:      "github_release",
		RepoOwner: "example",
		RepoName:  "tool",
		Asset:     "tool",
		Files:     []*registry.File{{Name: "tool"}, {Name: "../../victim.txt"}},
	}
	if err := c.removePackage(slog.New(slog.DiscardHandler), rootDir, pkg); err == nil {
		t.Fatal("removing a package with an invalid file name should fail")
	}
	// Nothing of the package is removed, not even its valid link or its directory.
	for _, p := range []string{victim, link, pkgDir} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s should be left: %v", p, err)
		}
	}
}
