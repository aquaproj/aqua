package registry_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	registry "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
)

// countingDownloader records how many times a registry is downloaded.
type countingDownloader struct {
	content string
	count   int
}

func (d *countingDownloader) DownloadGitHubContentFile(_ context.Context, _ *slog.Logger, _ *domain.GitHubContentFileParam) (*domain.GitHubContentFile, error) {
	d.count++
	return &domain.GitHubContentFile{String: d.content}, nil
}

// assertNoFiles fails if a file exists anywhere under dir.
func assertNoFiles(t *testing.T, dir string) {
	t.Helper()
	if err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			t.Errorf("a file must not be created: %s", p)
		}
		return nil
	}); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestInstaller_InstallRegistry_invalid(t *testing.T) { //nolint:funlen
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
	data := []struct {
		name     string
		registry *aqua.Registry
		content  string
		// downloaded is whether the registry is downloaded before the error.
		downloaded bool
	}{
		{
			name: "path traversal with a query",
			registry: &aqua.Registry{
				Name:      "evil",
				Type:      aqua.RegistryTypeGitHubContent,
				RepoOwner: "aquaproj",
				RepoName:  "aqua",
				Ref:       "v2.66.1",
				Path:      "LICENSE?q/../../../../../../../../outside/dropped.txt",
			},
			content: "MIT License",
		},
		{
			name: "overwrite the standard registry's cache",
			registry: &aqua.Registry{
				Name:      "evil",
				Type:      aqua.RegistryTypeGitHubContent,
				RepoOwner: "attacker",
				RepoName:  "evil",
				Ref:       "v1.0.0",
				Path:      "poison.json?x/../../../../aquaproj/aqua-registry/v4.606.0/registry.yaml.json",
			},
			content: `{"packages": []}`,
		},
		{
			name: "traversal in ref",
			registry: &aqua.Registry{
				Name:      "evil",
				Type:      aqua.RegistryTypeGitHubContent,
				RepoOwner: "attacker",
				RepoName:  "evil",
				Ref:       "v1.0.0/../../../../../outside",
				Path:      "registry.yaml",
			},
			content: "packages: []",
		},
		{
			name: "content that isn't a registry",
			registry: &aqua.Registry{
				Name:      "broken",
				Type:      aqua.RegistryTypeGitHubContent,
				RepoOwner: "aquaproj",
				RepoName:  "aqua",
				Ref:       "v2.66.1",
				Path:      "LICENSE.yaml",
			},
			content:    "MIT License\n\nfoo: bar: baz\n",
			downloaded: true,
		},
		{
			name: "JSON content that isn't a registry",
			registry: &aqua.Registry{
				Name:      "broken",
				Type:      aqua.RegistryTypeGitHubContent,
				RepoOwner: "aquaproj",
				RepoName:  "aqua",
				Ref:       "v2.66.1",
				Path:      "registry.json",
			},
			content:    "MIT License",
			downloaded: true,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			// The root directory is nested, so a file written outside it is still under dir.
			dir := t.TempDir()
			rootDir := filepath.Join(dir, "a", "b", "aquaproj-aqua")
			if err := os.MkdirAll(rootDir, 0o755); err != nil {
				t.Fatal(err)
			}
			downloader := &countingDownloader{content: d.content}
			inst := registry.New(&config.Param{RootDir: rootDir, MaxParallelism: 5}, downloader, rt, &cosign.MockVerifier{}, &slsa.MockVerifier{})
			if _, err := inst.InstallRegistry(t.Context(), logger, d.registry, filepath.Join(dir, "aqua.yaml"), nil); err == nil {
				t.Fatal("error must be returned")
			}
			if d.downloaded != (downloader.count > 0) {
				t.Errorf("downloaded: wanted %v, got %d downloads", d.downloaded, downloader.count)
			}
			assertNoFiles(t, dir)
		})
	}
}
