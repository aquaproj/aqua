package install_test

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	finder "github.com/aquaproj/aqua/v2/pkg/config-finder"
	reader "github.com/aquaproj/aqua/v2/pkg/config-reader"
	"github.com/aquaproj/aqua/v2/pkg/controller/install"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/ghattestation"
	registry "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/installpackage"
	"github.com/aquaproj/aqua/v2/pkg/link"
	"github.com/aquaproj/aqua/v2/pkg/minisign"
	"github.com/aquaproj/aqua/v2/pkg/osexec"
	"github.com/aquaproj/aqua/v2/pkg/packslip"
	"github.com/aquaproj/aqua/v2/pkg/policy"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/aquaproj/aqua/v2/pkg/unarchive"
	"github.com/aquaproj/aqua/v2/pkg/vacuum"
)

func TestController_Install(t *testing.T) { //nolint:funlen
	t.Parallel()
	// The paths of files, dirs, and links are relative to a home directory
	// created for each test case.
	const (
		workspace = "workspace"
		rootDir   = ".local/share/aquaproj-aqua"
	)
	// The path of aqua-proxy relative to the root directory.
	proxyPath := fmt.Sprintf("internal/pkgs/github_release/github.com/aquaproj/aqua-proxy/%s/aqua-proxy_linux_amd64.tar.gz/aqua-proxy", installpackage.ProxyVersion)
	files := map[string]string{
		workspace + "/aqua.yaml": `registries:
- type: local
  name: standard
  path: registry.yaml
packages:
- name: aquaproj/aqua-installer@v1.0.0
`,
		workspace + "/aqua-policy.yaml": `registries:
- type: local
  name: standard
  path: registry.yaml
packages:
- registry: standard
`,
		workspace + "/registry.yaml": `packages:
- type: github_content
  repo_owner: aquaproj
  repo_name: aqua-installer
  path: aqua-installer
`,
		rootDir + "/pkgs/github_content/github.com/aquaproj/aqua-installer/v1.0.0/aqua-installer/aqua-installer": ``,
		rootDir + "/" + proxyPath: ``,
		rootDir + "/aqua-proxy":   ``,
	}
	dirs := []string{
		workspace + "/.git",
		rootDir + "/bin",
	}
	links := map[string]string{
		rootDir + "/bin/aqua-installer": "../aqua-proxy",
		rootDir + "/bin/aqua-proxy":     "../" + proxyPath,
	}
	// filesPrepareFailure adds a package the registry doesn't have to aqua.yaml, and a
	// global configuration file whose package is installed but has no link yet. The
	// link shows that the global configuration file is processed after aqua.yaml fails.
	filesPrepareFailure := maps.Clone(files)
	filesPrepareFailure[workspace+"/aqua.yaml"] = `registries:
- type: local
  name: standard
  path: registry.yaml
packages:
- name: aquaproj/aqua-installer@v1.0.0
- name: aquaproj/not-found@v1.0.0
`
	filesPrepareFailure[workspace+"/registry.yaml"] = `packages:
- type: github_content
  repo_owner: aquaproj
  repo_name: aqua-installer
  path: aqua-installer
- type: github_content
  repo_owner: aquaproj
  repo_name: foo
  path: foo
`
	// In the workspace, so that it shares the policy file and the registry, but under
	// a name the config finder doesn't pick up.
	filesPrepareFailure[workspace+"/global.yaml"] = `registries:
- type: local
  name: standard
  path: registry.yaml
packages:
- name: aquaproj/foo@v1.0.0
`
	filesPrepareFailure[rootDir+"/pkgs/github_content/github.com/aquaproj/foo/v1.0.0/foo/foo"] = ``
	data := []struct {
		name              string
		files             map[string]string
		dirs              []string
		links             map[string]string
		param             *config.Param
		rt                *runtime.Runtime
		registryInstaller install.RegistryInstaller
		isErr             bool
		// errIs is the error the returned error must match with errors.Is.
		errIs error
		// globalConfigs are the paths of global configuration files relative to the home directory.
		globalConfigs []string
		// wantLinks are the paths of links relative to the home directory that must exist after installing.
		wantLinks []string
	}{
		{
			name: "normal",
			rt: &runtime.Runtime{
				GOOS:   "linux",
				GOARCH: "amd64",
			},
			param: &config.Param{
				ConfigFilePath: "aqua.yaml",
				MaxParallelism: 5,
			},
			files: files,
			dirs:  dirs,
			links: links,
		},
		{
			name: "command name",
			rt: &runtime.Runtime{
				GOOS:   "linux",
				GOARCH: "amd64",
			},
			param: &config.Param{
				ConfigFilePath: "aqua.yaml",
				MaxParallelism: 5,
				Args:           []string{"aqua-installer"},
			},
			files: files,
			dirs:  dirs,
			links: links,
		},
		{
			name: "package name",
			rt: &runtime.Runtime{
				GOOS:   "linux",
				GOARCH: "amd64",
			},
			param: &config.Param{
				ConfigFilePath: "aqua.yaml",
				MaxParallelism: 5,
				Args:           []string{"aquaproj/aqua-installer"},
			},
			files: files,
			dirs:  dirs,
			links: links,
		},
		{
			name: "not found",
			rt: &runtime.Runtime{
				GOOS:   "linux",
				GOARCH: "amd64",
			},
			param: &config.Param{
				ConfigFilePath: "aqua.yaml",
				MaxParallelism: 5,
				Args:           []string{"aqua-installer", "foo"},
			},
			files: files,
			dirs:  dirs,
			links: links,
			isErr: true,
		},
		{
			name: "a package not found in the registry doesn't stop the other configuration files",
			rt: &runtime.Runtime{
				GOOS:   "linux",
				GOARCH: "amd64",
			},
			param: &config.Param{
				ConfigFilePath: "aqua.yaml",
				MaxParallelism: 5,
				All:            true,
			},
			files:         filesPrepareFailure,
			dirs:          dirs,
			links:         links,
			globalConfigs: []string{workspace + "/global.yaml"},
			wantLinks:     []string{rootDir + "/bin/foo"},
			isErr:         true,
			errIs:         installpackage.ErrPrepareFailure,
		},
		{
			name: "a package not found in the registry and a name not found",
			rt: &runtime.Runtime{
				GOOS:   "linux",
				GOARCH: "amd64",
			},
			param: &config.Param{
				ConfigFilePath: "aqua.yaml",
				MaxParallelism: 5,
				All:            true,
				Args:           []string{"aqua-installer", "bar"},
			},
			files:         filesPrepareFailure,
			dirs:          dirs,
			links:         links,
			globalConfigs: []string{workspace + "/global.yaml"},
			wantLinks:     []string{rootDir + "/bin/foo"},
			isErr:         true,
			errIs:         installpackage.ErrPrepareFailure,
		},
	}
	logger := slog.New(slog.DiscardHandler)
	registryDownloader := download.NewGitHubContentFileDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			home := t.TempDir()
			files, links, wantLinks := d.files, d.links, d.wantLinks
			if goruntime.GOOS == "windows" {
				d.rt, files, wantLinks = toWindows(files, wantLinks)
				links = nil
			}
			testutil.WriteFiles(t, home, files, d.dirs...)
			linker := link.New()
			for src, dest := range links {
				if err := linker.Symlink(dest, filepath.Join(home, filepath.FromSlash(src))); err != nil {
					t.Fatal(err)
				}
			}
			d.param.CWD = filepath.Join(home, workspace)
			d.param.RootDir = filepath.Join(home, filepath.FromSlash(rootDir))
			d.param.GlobalConfigFilePaths = nil
			for _, p := range d.globalConfigs {
				d.param.GlobalConfigFilePaths = append(d.param.GlobalConfigFilePaths, filepath.Join(home, filepath.FromSlash(p)))
			}

			downloader := download.NewDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
			executor := &osexec.Mock{}
			vacuumMock := vacuum.NewMock(d.param.RootDir, nil, nil)
			pkgInstaller := installpackage.New(d.param, downloader, d.rt, linker, nil, &checksum.Calculator{}, unarchive.New(executor), &cosign.MockVerifier{}, &slsa.MockVerifier{}, &minisign.MockVerifier{}, &packslip.MockVerifier{}, &ghattestation.MockVerifier{}, &installpackage.MockGoInstallInstaller{}, &installpackage.MockGoBuildInstaller{}, &installpackage.MockCargoPackageInstaller{}, vacuumMock)
			policyFinder := policy.NewConfigFinder()
			policyReader := policy.NewReader(&policy.MockValidator{}, policyFinder, policy.NewConfigReader())
			ctrl := install.New(d.param, finder.NewConfigFinder(), reader.New(d.param), registry.New(d.param, registryDownloader, d.rt, &cosign.MockVerifier{}, &slsa.MockVerifier{}), pkgInstaller, d.rt, policyReader, nil)
			err := ctrl.Install(ctx, logger, d.param)
			checkLinks(t, home, wantLinks)
			checkErr(t, err, d.isErr, d.errIs)
		})
	}
}

// toWindows converts a test case for Linux to Windows. On Windows aqua links a
// command with a hard link bin/<command>.exe to aqua-proxy.exe whatever the
// runtime it is given, so the case runs with the Windows runtime, whose asset
// of aqua-proxy and file names of github_content packages differ: aqua appends
// .sh to the latter. The symbolic links for Linux aren't needed.
func toWindows(files map[string]string, wantLinks []string) (*runtime.Runtime, map[string]string, []string) {
	r := strings.NewReplacer(
		"aqua-proxy_linux_amd64.tar.gz/aqua-proxy", "aqua-proxy_windows_amd64.tar.gz/aqua-proxy.exe",
		"/aqua-installer/aqua-installer", "/aqua-installer/aqua-installer.sh",
		"/foo/foo", "/foo/foo.sh",
	)
	winFiles := make(map[string]string, len(files))
	for k, v := range files {
		winFiles[r.Replace(k)] = v
	}
	winLinks := make([]string, len(wantLinks))
	for i, p := range wantLinks {
		winLinks[i] = p + ".exe"
	}
	return &runtime.Runtime{GOOS: "windows", GOARCH: "amd64"}, winFiles, winLinks
}

// checkLinks checks that the links exist. The paths are relative to the home directory.
func checkLinks(t *testing.T, home string, paths []string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(filepath.Join(home, filepath.FromSlash(p))); err != nil {
			t.Errorf("the link %s must be created: %v", p, err)
		}
	}
}

// checkErr checks the error Install returns. errIs is skipped if nil.
func checkErr(t *testing.T, err error, isErr bool, errIs error) {
	t.Helper()
	if err == nil {
		if isErr {
			t.Fatal("error must be returned")
		}
		return
	}
	if !isErr {
		t.Fatal(err)
	}
	if errIs != nil && !errors.Is(err, errIs) {
		t.Fatalf("the error must be %v: %v", errIs, err)
	}
}
