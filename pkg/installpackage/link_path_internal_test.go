package installpackage

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/link"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

// newLinkPathTestDir creates a root directory with bin in it, and a file outside the
// root that a command name must not reach.
func newLinkPathTestDir(t *testing.T) (string, string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("symbolic links are tested on Unix-like systems")
	}
	dir := t.TempDir()
	rootDir := filepath.Join(dir, "root")
	if err := os.MkdirAll(filepath.Join(rootDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	return rootDir, victim
}

// checkVictim checks that the file outside the root is still the regular file it was.
func checkVictim(t *testing.T, victim string) {
	t.Helper()
	info, err := os.Lstat(victim)
	if err != nil {
		t.Fatalf("the file outside the root is gone: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("the file outside the root was replaced: %s", info.Mode())
	}
}

func TestInstaller_createLinks_outsideBin(t *testing.T) {
	t.Parallel()
	data := []struct {
		name    string
		files   []*registry.File
		aliases []*aqua.CommandAlias
	}{
		{
			name:    "alias",
			files:   []*registry.File{{Name: "tool"}},
			aliases: []*aqua.CommandAlias{{Command: "tool", Alias: "../../victim.txt"}},
		},
		{
			name:  "file name",
			files: []*registry.File{{Name: "../../victim.txt"}},
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			rootDir, victim := newLinkPathTestDir(t)
			rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
			is := &Installer{
				rootDir:     rootDir,
				runtime:     rt,
				realRuntime: rt,
				linker:      link.New(),
			}
			pkgs := []*config.Package{
				{
					Package: &aqua.Package{
						Name:           "example/tool",
						Version:        "v1.0.0",
						CommandAliases: d.aliases,
					},
					PackageInfo: &registry.PackageInfo{
						Type:      "github_release",
						RepoOwner: "example",
						RepoName:  "tool",
						Asset:     "tool",
						Files:     d.files,
					},
				},
			}
			if failed := is.createLinks(slog.New(slog.DiscardHandler), pkgs); !failed {
				t.Error("creating a link outside the bin directory should fail")
			}
			checkVictim(t, victim)
		})
	}
}

func TestInstaller_checkAndCopyFile_outsideCopyDir(t *testing.T) {
	t.Parallel()
	rootDir, victim := newLinkPathTestDir(t)
	copyDir := filepath.Join(filepath.Dir(rootDir), "dist")
	if err := os.MkdirAll(copyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
	is := &Installer{
		rootDir:     rootDir,
		runtime:     rt,
		realRuntime: rt,
		linker:      link.New(),
		copyDir:     copyDir + "/",
	}
	file := &registry.File{Name: "tool"}
	pkg := &config.Package{
		Package: &aqua.Package{
			Name:    "example/tool",
			Version: "v1.0.0",
			CommandAliases: []*aqua.CommandAlias{
				{Command: "tool", Alias: "../victim.txt"},
			},
		},
		PackageInfo: &registry.PackageInfo{
			Type:      "github_release",
			RepoOwner: "example",
			RepoName:  "tool",
			Asset:     "tool",
			Format:    "raw",
			Files:     []*registry.File{file},
		},
	}
	exePath, err := pkg.ExePath(rootDir, file, rt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(exePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exePath, []byte("binary"), 0o755); err != nil { //nolint:gosec
		t.Fatal(err)
	}
	if err := is.checkAndCopyFile(context.Background(), slog.New(slog.DiscardHandler), pkg, file); err == nil {
		t.Error("copying a file outside the copy directory should fail")
	}
	checkVictim(t, victim)
	if b, err := os.ReadFile(victim); err != nil || string(b) != "secret" {
		t.Errorf("the file outside the copy directory was changed: %q, %v", b, err)
	}
	// Without the alias, the command is copied into the copy directory, which is written
	// as the user may write it, with a trailing slash.
	pkg.Package.CommandAliases = nil
	if err := is.checkAndCopyFile(context.Background(), slog.New(slog.DiscardHandler), pkg, file); err != nil {
		t.Fatalf("copying the command should succeed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(copyDir, "tool")); err != nil {
		t.Errorf("the command should be copied: %v", err)
	}
}
