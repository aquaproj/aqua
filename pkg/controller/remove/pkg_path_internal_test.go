package remove

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
)

func mkdirFile(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "important.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertExists(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s should be left: %v", p, err)
		}
	}
}

func assertNotExist(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s should be removed", p)
		}
	}
}

func TestController_removePackage_invalidPkgPath(t *testing.T) {
	t.Parallel()
	data := []struct {
		title string
		pkg   *registry.PackageInfo
	}{
		{
			title: "github_release owner",
			pkg: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "../../../../..", RepoName: "victim", Asset: "x",
				Files: []*registry.File{{Name: "tool"}},
			},
		},
		{
			title: "cargo crate",
			pkg: &registry.PackageInfo{
				Type: "cargo", Crate: "../../../../victim",
				Files: []*registry.File{{Name: "tool"}},
			},
		},
		{
			title: "go_install path",
			pkg: &registry.PackageInfo{
				Type: "go_install", Path: "../../../victim",
				Files: []*registry.File{{Name: "tool"}},
			},
		},
		{
			title: "http url",
			pkg: &registry.PackageInfo{
				Type: "http", URL: "https://example.com/../../../../victim",
				Files: []*registry.File{{Name: "tool"}},
			},
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			rootDir := filepath.Join(dir, "root")
			victim := filepath.Join(dir, "victim")
			mkdirFile(t, victim)
			if err := os.MkdirAll(filepath.Join(rootDir, "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(rootDir, "bin", "tool")
			if err := os.WriteFile(link, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			c := &Controller{mode: &config.RemoveMode{Link: true, Package: true}}
			if err := c.removePackage(slog.New(slog.DiscardHandler), rootDir, d.pkg); err == nil {
				t.Fatal("removing a package with an invalid path should fail")
			}
			// Nothing of the package is removed, not even its link.
			assertExists(t, filepath.Join(victim, "important.txt"), link)
		})
	}
}

func TestController_removePackage_valid(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootDir := filepath.Join(dir, "root")
	pkgDir := filepath.Join(rootDir, "pkgs", "github_release", "github.com", "example", "tool")
	metadataDir := filepath.Join(rootDir, "metadata", "pkgs", "github_release", "github.com", "example", "tool")
	other := filepath.Join(rootDir, "pkgs", "github_release", "github.com", "example", "other")
	mkdirFile(t, filepath.Join(pkgDir, "v1.0.0"))
	mkdirFile(t, metadataDir)
	mkdirFile(t, other)
	c := &Controller{mode: &config.RemoveMode{Package: true}}
	pkg := &registry.PackageInfo{
		Type: "github_release", RepoOwner: "example", RepoName: "tool", Asset: "x",
	}
	if err := c.removePackage(slog.New(slog.DiscardHandler), rootDir, pkg); err != nil {
		t.Fatal(err)
	}
	assertNotExist(t, pkgDir, metadataDir)
	assertExists(t, other)
}

// An installed archive may hold a link to outside the root directory. A path through it is
// under the packages directory as a string, but not where it is removed.
func TestController_removePackage_throughLink(t *testing.T) {
	t.Parallel()
	for _, url := range []string{
		"https://example.com/tool/v1.0.0/tool.tar.gz/out/victim",
		"https://example.com/tool/{{.Version}}/tool.tar.gz/out/victim",
		"https://*/*/*/*/*/victim",
	} {
		t.Run(url, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			rootDir := filepath.Join(dir, "root")
			outside := filepath.Join(dir, "outside")
			mkdirFile(t, filepath.Join(outside, "victim"))
			extracted := filepath.Join(rootDir, "pkgs", "http", "example.com", "tool", "v1.0.0", "tool.tar.gz")
			if err := os.MkdirAll(extracted, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(extracted, "out")); err != nil {
				t.Skipf("a symbolic link can't be created: %v", err)
			}
			c := &Controller{mode: &config.RemoveMode{Package: true}}
			pkg := &registry.PackageInfo{Type: "http", URL: url}
			if err := c.removePackage(slog.New(slog.DiscardHandler), rootDir, pkg); err == nil {
				t.Fatal("removing a path through a link should fail")
			}
			assertExists(t, filepath.Join(outside, "victim", "important.txt"))
		})
	}
}

// The path removed may itself be a link: the link is removed, and what it points to is left.
func TestRemovePaths_link(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	base := filepath.Join(dir, "root", "pkgs")
	outside := filepath.Join(dir, "outside")
	mkdirFile(t, outside)
	parent := filepath.Join(base, "github_release", "github.com", "example")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "tool")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("a symbolic link can't be created: %v", err)
	}
	if err := removePaths(slog.New(slog.DiscardHandler), base, filepath.Join("github_release", "github.com", "example", "tool")); err != nil {
		t.Fatal(err)
	}
	assertNotExist(t, link)
	assertExists(t, filepath.Join(outside, "important.txt"))
}

// The last line of defence, for a path no check of the values has seen.
func TestRemovePaths_outside(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		filepath.Join("..", "..", "victim"),
		"..",
		".",
	} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			base := filepath.Join(dir, "root", "pkgs")
			victim := filepath.Join(dir, "victim")
			mkdirFile(t, victim)
			mkdirFile(t, base)
			if err := removePaths(slog.New(slog.DiscardHandler), base, path); err == nil {
				t.Fatal("removing a path out of the base should fail")
			}
			assertExists(t, filepath.Join(victim, "important.txt"), filepath.Join(base, "important.txt"))
		})
	}
}
