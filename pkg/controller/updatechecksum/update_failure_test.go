package updatechecksum_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	reader "github.com/aquaproj/aqua/v2/pkg/config-reader"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/controller/updatechecksum"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/download"
	rgst "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/google/go-cmp/cmp"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// urlDownloader fails to download URLs containing one of failures.
type urlDownloader struct {
	failures []string
}

func (d *urlDownloader) ReadCloser(_ context.Context, _ *slog.Logger, file *download.File) (io.ReadCloser, int64, error) {
	for _, f := range d.failures {
		if strings.Contains(file.URL, f) {
			return nil, 0, errors.New("download failed")
		}
	}
	return io.NopCloser(strings.NewReader(file.URL)), 0, nil
}

const (
	idFooLinux  = "http/example.com/foo-linux"
	idFooDarwin = "http/example.com/foo-darwin"
	idBarLinux  = "http/example.com/bar-linux"
	idBarDarwin = "http/example.com/bar-darwin"
	idUnused    = "http/example.com/unused"
)

// checksumFile returns the content of a checksum file having ids.
func checksumFile(t *testing.T, ids ...string) string {
	t.Helper()
	checksums := make([]map[string]string, len(ids))
	for i, id := range ids {
		checksums[i] = map[string]string{
			"id":        id,
			"checksum":  strings.Repeat("A", 64),
			"algorithm": "sha256",
		}
	}
	b, err := json.Marshal(map[string]any{"checksums": checksums})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// readChecksumIDs returns the IDs in a checksum file, which are sorted by aqua.
// It returns nil if the file doesn't exist.
func readChecksumIDs(t *testing.T, p string) []string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	f := struct {
		Checksums []struct {
			ID string `json:"id"`
		} `json:"checksums"`
	}{}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(f.Checksums))
	for i, c := range f.Checksums {
		ids[i] = c.ID
	}
	return ids
}

// failedConfigFiles returns config_file_paths of err as relative paths from dir.
func failedConfigFiles(t *testing.T, dir string, err error) []string {
	t.Helper()
	buf := &bytes.Buffer{}
	slogerr.WithError(slog.New(slog.NewJSONHandler(buf, nil)), err).Error("failed")
	entry := struct {
		Paths []string `json:"config_file_paths"`
	}{}
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Paths == nil {
		return nil
	}
	paths := make([]string, 0, len(entry.Paths))
	for _, p := range entry.Paths {
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	return paths
}

func httpPackage(name string) *registry.PackageInfo {
	return &registry.PackageInfo{
		Name:   name,
		Type:   "http",
		URL:    "https://example.com/" + name + "-{{.OS}}?version={{.Version}}",
		Format: "raw",
		// The order is kept: linux is processed first.
		SupportedEnvs: registry.SupportedEnvs{"linux/amd64", "darwin/arm64"},
	}
}

func TestController_UpdateChecksum_failure(t *testing.T) { //nolint:funlen,maintidx
	t.Parallel()
	const (
		foo     = "- name: foo@v1.0.0\n"
		bar     = "- name: bar@v1.0.0\n"
		unknown = "- name: unknown@v1.0.0\n"
		header  = "registries: []\npackages:\n"

		parentCfg      = "aqua.yaml"
		childCfg       = "child/aqua.yaml"
		globalCfg      = "global/aqua.yaml"
		parentChecksum = "aqua-checksums.json"
		childChecksum  = "child/aqua-checksums.json"
		globalChecksum = "global/aqua-checksums.json"
	)
	idsFoo := []string{idFooDarwin, idFooLinux}
	data := []struct {
		name  string
		files map[string]string
		// cfgFiles are the configuration files the finder returns.
		cfgFiles []string
		all      bool
		prune    bool
		// failures are parts of URLs which can't be downloaded.
		failures    []string
		registryErr error
		isErr       bool
		// expFailed is config_file_paths of the error.
		expFailed []string
		// expIDs is the IDs in each checksum file after the run.
		expIDs map[string][]string
	}{
		{
			name: "unresolved package with prune",
			files: map[string]string{
				parentCfg:      header + unknown + foo,
				parentChecksum: checksumFile(t, idBarLinux, idUnused),
			},
			cfgFiles:  []string{parentCfg},
			prune:     true,
			isErr:     true,
			expFailed: []string{parentCfg},
			expIDs: map[string][]string{
				parentChecksum: {idBarLinux, idFooDarwin, idFooLinux, idUnused},
			},
		},
		{
			name: "unresolved package without prune",
			files: map[string]string{
				parentCfg:      header + unknown + foo,
				parentChecksum: checksumFile(t, idBarLinux),
			},
			cfgFiles:  []string{parentCfg},
			isErr:     true,
			expFailed: []string{parentCfg},
			expIDs: map[string][]string{
				parentChecksum: {idBarLinux, idFooDarwin, idFooLinux},
			},
		},
		{
			name: "download failure with prune",
			files: map[string]string{
				parentCfg:      header + bar + foo,
				parentChecksum: checksumFile(t, idBarDarwin, idUnused),
			},
			cfgFiles:  []string{parentCfg},
			prune:     true,
			failures:  []string{"bar-linux"},
			isErr:     true,
			expFailed: []string{parentCfg},
			expIDs: map[string][]string{
				parentChecksum: {idBarDarwin, idFooDarwin, idFooLinux, idUnused},
			},
		},
		{
			name: "broken import file with prune",
			files: map[string]string{
				parentCfg:      header + "- import: bar.yaml\n" + foo,
				"bar.yaml":     "packages: [",
				parentChecksum: checksumFile(t, idBarLinux),
			},
			cfgFiles:  []string{parentCfg},
			prune:     true,
			isErr:     true,
			expFailed: []string{parentCfg},
			expIDs: map[string][]string{
				parentChecksum: {idBarLinux, idFooDarwin, idFooLinux},
			},
		},
		{
			name: "version_expr failure with prune",
			files: map[string]string{
				parentCfg:      header + "- name: bar\n  version_expr: readFile('not-found.txt')\n" + foo,
				parentChecksum: checksumFile(t, idBarLinux),
			},
			cfgFiles:  []string{parentCfg},
			prune:     true,
			isErr:     true,
			expFailed: []string{parentCfg},
			expIDs: map[string][]string{
				parentChecksum: {idBarLinux, idFooDarwin, idFooLinux},
			},
		},
		{
			name: "registry checksum failure with prune",
			files: map[string]string{
				parentCfg: `registries:
- name: custom
  type: github_content
  repo_owner: aquaproj
  repo_name: aqua-registry
  ref: v4.0.0
  path: registry.yaml
packages:
` + foo,
				parentChecksum: checksumFile(t, idUnused),
			},
			cfgFiles:    []string{parentCfg},
			prune:       true,
			registryErr: errors.New("download failed"),
			isErr:       true,
			expFailed:   []string{parentCfg},
			expIDs: map[string][]string{
				parentChecksum: {idFooDarwin, idFooLinux, idUnused},
			},
		},
		{
			name: "no failure with prune",
			files: map[string]string{
				parentCfg:      header + foo,
				parentChecksum: checksumFile(t, idFooLinux, idUnused),
			},
			cfgFiles: []string{parentCfg},
			prune:    true,
			expIDs: map[string][]string{
				parentChecksum: idsFoo,
			},
		},
		{
			name: "unresolved package doesn't stop the next file",
			files: map[string]string{
				childCfg:       header + unknown,
				childChecksum:  checksumFile(t, idUnused),
				parentCfg:      header + foo,
				parentChecksum: checksumFile(t, idUnused),
			},
			cfgFiles:  []string{childCfg, parentCfg},
			prune:     true,
			isErr:     true,
			expFailed: []string{childCfg},
			expIDs: map[string][]string{
				childChecksum:  {idUnused},
				parentChecksum: idsFoo,
			},
		},
		{
			name: "download failure doesn't stop the next file",
			files: map[string]string{
				childCfg:       header + bar,
				childChecksum:  checksumFile(t, idUnused),
				parentCfg:      header + foo,
				parentChecksum: checksumFile(t, idUnused),
			},
			cfgFiles:  []string{childCfg, parentCfg},
			prune:     true,
			failures:  []string{"bar-"},
			isErr:     true,
			expFailed: []string{childCfg},
			expIDs: map[string][]string{
				childChecksum:  {idUnused},
				parentChecksum: idsFoo,
			},
		},
		{
			name: "failure doesn't stop the global configuration file",
			files: map[string]string{
				parentCfg: header + unknown,
				globalCfg: header + foo,
			},
			cfgFiles:  []string{parentCfg},
			all:       true,
			isErr:     true,
			expFailed: []string{parentCfg},
			expIDs: map[string][]string{
				globalChecksum: idsFoo,
			},
		},
		{
			name: "failures in both of the local and global configuration files",
			files: map[string]string{
				parentCfg: header + unknown,
				globalCfg: header + unknown + foo,
			},
			cfgFiles:  []string{parentCfg},
			all:       true,
			isErr:     true,
			expFailed: []string{parentCfg, globalCfg},
			expIDs: map[string][]string{
				globalChecksum: idsFoo,
			},
		},
		{
			name: "unreadable configuration file stops the run",
			files: map[string]string{
				childCfg:  "packages: [",
				parentCfg: header + foo,
			},
			cfgFiles: []string{childCfg, parentCfg},
			isErr:    true,
			expIDs: map[string][]string{
				parentChecksum: nil,
			},
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, d.files)
			cfgFiles := make([]string, len(d.cfgFiles))
			for i, f := range d.cfgFiles {
				cfgFiles[i] = filepath.Join(dir, f)
			}
			param := &config.Param{
				CWD:                   dir,
				All:                   d.all,
				Prune:                 d.prune,
				GlobalConfigFilePaths: []string{filepath.Join(dir, globalCfg)},
			}
			ctrl := updatechecksum.New(
				param,
				&updatechecksum.MockConfigFinder{Files: cfgFiles},
				reader.New(param),
				&rgst.MockInstaller{
					M: map[string]*registry.Config{
						"standard": {
							PackageInfos: registry.PackageInfos{httpPackage("foo"), httpPackage("bar")},
						},
					},
				},
				&runtime.Runtime{GOOS: "linux", GOARCH: "amd64"},
				&download.MockChecksumDownloader{},
				&urlDownloader{failures: d.failures},
				&domain.MockGitHubContentFileDownloader{Err: d.registryErr},
				&updatechecksum.MockChecksumFileVerifier{},
			)
			err := ctrl.UpdateChecksum(t.Context(), slog.New(slog.DiscardHandler), param)
			if (err != nil) != d.isErr {
				t.Errorf("isErr: wanted %v, got %v", d.isErr, err)
			}
			if err != nil {
				if diff := cmp.Diff(d.expFailed, failedConfigFiles(t, dir, err)); diff != "" {
					t.Errorf("config_file_paths: %s", diff)
				}
			}
			for p, exp := range d.expIDs {
				if diff := cmp.Diff(exp, readChecksumIDs(t, filepath.Join(dir, p))); diff != "" {
					t.Errorf("%s: %s", p, diff)
				}
			}
		})
	}
}
