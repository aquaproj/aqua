package reader_test

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	reader "github.com/aquaproj/aqua/v2/pkg/config-reader"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/google/go-cmp/cmp"
)

func Test_configReader_Read(t *testing.T) { //nolint:funlen
	t.Parallel()
	// The keys of files and configFilePath are relative to a directory created
	// for each test case, which is also passed to exp so that it can build the
	// absolute paths the reader returns.
	data := []struct {
		name           string
		exp            func(dir string) *aqua.Config
		isErr          bool
		files          map[string]string
		configFilePath string
		homeDir        string
	}{
		{
			name:           "file isn't found",
			configFilePath: fileAquaYaml,
			isErr:          true,
		},
		{
			name: "normal",
			files: map[string]string{
				fileAquaYaml: `registries:
- type: standard
  ref: v2.5.0
- type: local
  name: local
  path: registry.yaml
packages:`,
			},
			configFilePath: fileAquaYaml,
			exp: func(dir string) *aqua.Config {
				return &aqua.Config{
					Registries: aqua.Registries{
						regTypeStandard: {
							Type:      pkgTypeGitHubContent,
							Name:      regTypeStandard,
							Ref:       "v2.5.0",
							RepoOwner: regOwnerAquaproj,
							RepoName:  regNameAquaRegistry,
							Path:      regFileRegistryYaml,
						},
						regTypeLocal: {
							Type: regTypeLocal,
							Name: regTypeLocal,
							Path: filepath.Join(dir, regFileRegistryYaml),
						},
					},
					Packages: []*aqua.Package{},
				}
			},
		},
		{
			name: "import package",
			files: map[string]string{
				fileAquaYaml: `registries:
- type: standard
  ref: v2.5.0
packages:
- name: suzuki-shunsuke/ci-info@v1.0.0
- import: aqua-installer.yaml
`,
				fileAquaInstallerYaml: `packages:
- name: aquaproj/aqua-installer@v1.0.0
`,
			},
			configFilePath: fileAquaYaml,
			exp: func(dir string) *aqua.Config {
				return &aqua.Config{
					Registries: aqua.Registries{
						regTypeStandard: {
							Type:      pkgTypeGitHubContent,
							Name:      regTypeStandard,
							Ref:       "v2.5.0",
							RepoOwner: regOwnerAquaproj,
							RepoName:  regNameAquaRegistry,
							Path:      regFileRegistryYaml,
						},
					},
					Packages: []*aqua.Package{
						{
							Name:     "suzuki-shunsuke/ci-info",
							Registry: regTypeStandard,
							Version:  versionV1,
							FilePath: filepath.Join(dir, fileAquaYaml),
						},
						{
							Name:     "aquaproj/aqua-installer",
							Registry: regTypeStandard,
							Version:  versionV1,
							FilePath: filepath.Join(dir, fileAquaInstallerYaml),
						},
					},
				}
			},
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, d.files)
			reader := reader.New(&config.Param{
				HomeDir: d.homeDir,
			})
			cfg := &aqua.Config{}
			if err := reader.Read(logger, filepath.Join(dir, d.configFilePath), cfg); err != nil {
				if d.isErr {
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must be returned")
			}
			if diff := cmp.Diff(d.exp(dir), cfg); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func Test_configReader_Read_packageReadFailed(t *testing.T) { //nolint:funlen
	t.Parallel()
	const pkgFoo = "- name: foo@v1.0.0\n"
	data := []struct {
		name  string
		files map[string]string
		exp   bool
	}{
		{
			name: "no failure",
			files: map[string]string{
				fileAquaYaml: "import_dir: imports\npackages:\n" + pkgFoo + "- import: bar.yaml\n",
				"bar.yaml":   "packages:\n",
			},
		},
		{
			name: "no file matches the import",
			files: map[string]string{
				fileAquaYaml: "packages:\n" + pkgFoo + "- import: bar.yaml\n",
			},
		},
		{
			name: "broken import file",
			files: map[string]string{
				fileAquaYaml: "packages:\n- import: bar.yaml\n" + pkgFoo,
				"bar.yaml":   "packages: [",
			},
			exp: true,
		},
		{
			name: "empty import file",
			files: map[string]string{
				fileAquaYaml: "packages:\n- import: bar.yaml\n" + pkgFoo,
				"bar.yaml":   "# - name: bar@v1.0.0\n",
			},
			exp: true,
		},
		{
			name: "failure in a nested import file",
			files: map[string]string{
				fileAquaYaml: "packages:\n- import: bar.yaml\n" + pkgFoo,
				"bar.yaml":   "packages:\n- import: baz.yaml\n",
				"baz.yaml":   "packages: [",
			},
			exp: true,
		},
		{
			name: "broken yml file in import_dir",
			files: map[string]string{
				fileAquaYaml:      "import_dir: imports\npackages:\n" + pkgFoo,
				"imports/bar.yml": "packages: [",
			},
			exp: true,
		},
		{
			name: "broken yaml file in import_dir",
			files: map[string]string{
				fileAquaYaml:       "import_dir: imports\npackages:\n" + pkgFoo,
				"imports/bar.yaml": "packages: [",
			},
			exp: true,
		},
		{
			name: "invalid glob of import",
			files: map[string]string{
				fileAquaYaml: "packages:\n- import: '[.yaml'\n" + pkgFoo,
			},
			exp: true,
		},
		{
			name: "invalid glob of import_dir",
			files: map[string]string{
				fileAquaYaml: "import_dir: '['\npackages:\n" + pkgFoo,
			},
			exp: true,
		},
		{
			name: "version_expr fails",
			files: map[string]string{
				fileAquaYaml: "packages:\n- name: bar\n  version_expr: readFile('not-found.txt')\n" + pkgFoo,
			},
			exp: true,
		},
		{
			name: "go_version_file fails",
			files: map[string]string{
				fileAquaYaml: "packages:\n- name: bar\n  go_version_file: not-found.mod\n" + pkgFoo,
			},
			exp: true,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, d.files)
			cfg := &aqua.Config{}
			if err := reader.New(&config.Param{}).Read(slog.New(slog.DiscardHandler), filepath.Join(dir, fileAquaYaml), cfg); err != nil {
				t.Fatal(err)
			}
			if cfg.PackageReadFailed != d.exp {
				t.Errorf("PackageReadFailed: wanted %v, got %v", d.exp, cfg.PackageReadFailed)
			}
			names := make([]string, len(cfg.Packages))
			for i, pkg := range cfg.Packages {
				names[i] = pkg.Name
			}
			if diff := cmp.Diff([]string{"foo"}, names); diff != "" {
				t.Error(diff)
			}
		})
	}
}
