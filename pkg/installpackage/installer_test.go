package installpackage_test

import (
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/ghattestation"
	"github.com/aquaproj/aqua/v2/pkg/installpackage"
	"github.com/aquaproj/aqua/v2/pkg/link"
	"github.com/aquaproj/aqua/v2/pkg/minisign"
	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/aquaproj/aqua/v2/pkg/packslip"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/aquaproj/aqua/v2/pkg/unarchive"
	"github.com/aquaproj/aqua/v2/pkg/vacuum"
)

func Test_installer_InstallPackages(t *testing.T) { //nolint:funlen,maintidx
	t.Parallel()
	data := []struct {
		name       string
		files      map[string]string
		links      map[string]string
		param      *config.Param
		rt         *runtime.Runtime
		cfg        *aqua.Config
		registries map[string]*registry.Config
		executor   installpackage.Executor
		binDir     string
		isErr      bool
		// errIs is the error the returned error must match with errors.Is.
		errIs error
		// errIsNot is an error the returned error must not match with errors.Is.
		errIsNot error
		// goInstallErr is the error go install fails with.
		goInstallErr error
	}{
		{
			name: errFileAlreadyExists,
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			param: &config.Param{
				CWD:            pathWorkspace,
				ConfigFilePath: fileAquaYaml,
				RootDir:        pathRoot,
				MaxParallelism: 5,
			},
			cfg: &aqua.Config{
				Registries: aqua.Registries{
					regTypeStandard: {
						Name:      regTypeStandard,
						Type:      pkgTypeGitHubContent,
						RepoOwner: regOwnerAquaproj,
						RepoName:  regNameAquaRegistry,
						Ref:       versionV215,
						Path:      regFileRegistryYaml,
					},
				},
				Packages: []*aqua.Package{
					{
						Name:     repoSuzukiShunsukeCiInfo,
						Registry: regTypeStandard,
						Version:  versionV203,
					},
				},
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoSuzukiShunsuke,
							RepoName:  repoNameCiInfo,
							Asset:     tmplCiInfoAsset,
						},
					},
				},
			},
			binDir: pathRootBin,
			files: map[string]string{
				pathCiInfoBinary: ``,
			},
			links: map[string]string{
				"../aqua-proxy": "/home/foo/.local/share/aquaproj-aqua/bin/ci-info",
			},
		},
		{
			name: "only link",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			param: &config.Param{
				CWD:            pathWorkspace,
				ConfigFilePath: fileAquaYaml,
				RootDir:        pathRoot,
				MaxParallelism: 5,
				OnlyLink:       true,
			},
			cfg: &aqua.Config{
				Registries: aqua.Registries{
					regTypeStandard: {
						Name:      regTypeStandard,
						Type:      pkgTypeGitHubContent,
						RepoOwner: regOwnerAquaproj,
						RepoName:  regNameAquaRegistry,
						Ref:       versionV215,
						Path:      regFileRegistryYaml,
					},
				},
				Packages: []*aqua.Package{
					{
						Name:     repoSuzukiShunsukeCiInfo,
						Registry: regTypeStandard,
						Version:  versionV203,
					},
				},
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoSuzukiShunsuke,
							RepoName:  repoNameCiInfo,
							Asset:     tmplCiInfoAsset,
						},
					},
				},
			},
			binDir: pathRootBin,
			files: map[string]string{
				pathCiInfoBinary: ``,
			},
			links: map[string]string{
				"../aqua-proxy": "/home/foo/.local/share/aquaproj-aqua/bin/ci-info",
			},
		},
		{
			name: "a package not found in the registry",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			param: &config.Param{
				CWD:            pathWorkspace,
				ConfigFilePath: fileAquaYaml,
				RootDir:        pathRoot,
				MaxParallelism: 5,
			},
			cfg: &aqua.Config{
				Registries: aqua.Registries{
					regTypeStandard: {
						Name:      regTypeStandard,
						Type:      pkgTypeGitHubContent,
						RepoOwner: regOwnerAquaproj,
						RepoName:  regNameAquaRegistry,
						Ref:       versionV215,
						Path:      regFileRegistryYaml,
					},
				},
				Packages: []*aqua.Package{
					{
						Name:     repoSuzukiShunsukeCiInfo,
						Registry: regTypeStandard,
						Version:  versionV203,
					},
					{
						Name:     "suzuki-shunsuke/not-found",
						Registry: regTypeStandard,
						Version:  versionV203,
					},
				},
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoSuzukiShunsuke,
							RepoName:  repoNameCiInfo,
							Asset:     tmplCiInfoAsset,
						},
					},
				},
			},
			binDir: pathRootBin,
			files: map[string]string{
				pathCiInfoBinary: ``,
			},
			isErr: true,
			errIs: installpackage.ErrPrepareFailure,
		},
		{
			name: "only link with a package not found in the registry",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			param: &config.Param{
				CWD:            pathWorkspace,
				ConfigFilePath: fileAquaYaml,
				RootDir:        pathRoot,
				MaxParallelism: 5,
				OnlyLink:       true,
			},
			cfg: &aqua.Config{
				Registries: aqua.Registries{
					regTypeStandard: {
						Name:      regTypeStandard,
						Type:      pkgTypeGitHubContent,
						RepoOwner: regOwnerAquaproj,
						RepoName:  regNameAquaRegistry,
						Ref:       versionV215,
						Path:      regFileRegistryYaml,
					},
				},
				Packages: []*aqua.Package{
					{
						Name:     repoSuzukiShunsukeCiInfo,
						Registry: regTypeStandard,
						Version:  versionV203,
					},
					{
						Name:     "suzuki-shunsuke/not-found",
						Registry: regTypeStandard,
						Version:  versionV203,
					},
				},
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoSuzukiShunsuke,
							RepoName:  repoNameCiInfo,
							Asset:     tmplCiInfoAsset,
						},
					},
				},
			},
			binDir: pathRootBin,
			isErr:  true,
			errIs:  installpackage.ErrPrepareFailure,
		},
		{
			name: "an install failure and a package not found in the registry",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			param: &config.Param{
				CWD:            pathWorkspace,
				ConfigFilePath: fileAquaYaml,
				RootDir:        pathRoot,
				MaxParallelism: 5,
			},
			cfg: &aqua.Config{
				Registries: aqua.Registries{
					regTypeStandard: {
						Name:      regTypeStandard,
						Type:      pkgTypeGitHubContent,
						RepoOwner: regOwnerAquaproj,
						RepoName:  regNameAquaRegistry,
						Ref:       versionV215,
						Path:      regFileRegistryYaml,
					},
				},
				Packages: []*aqua.Package{
					{
						Name:     "suzuki-shunsuke/go-tool",
						Registry: regTypeStandard,
						Version:  versionV203,
					},
					{
						Name:     "suzuki-shunsuke/not-found",
						Registry: regTypeStandard,
						Version:  versionV203,
					},
				},
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      "go_install",
							RepoOwner: repoSuzukiShunsuke,
							RepoName:  "go-tool",
						},
					},
				},
			},
			binDir:       pathRootBin,
			goInstallErr: errors.New("go install failed"),
			isErr:        true,
			errIsNot:     installpackage.ErrPrepareFailure,
		},
		{
			name: "no package",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			param: &config.Param{
				CWD:            pathWorkspace,
				ConfigFilePath: fileAquaYaml,
				RootDir:        pathRoot,
				MaxParallelism: 5,
			},
			cfg: &aqua.Config{
				Registries: aqua.Registries{
					regTypeStandard: {
						Name:      regTypeStandard,
						Type:      pkgTypeGitHubContent,
						RepoOwner: regOwnerAquaproj,
						RepoName:  regNameAquaRegistry,
						Ref:       versionV215,
						Path:      regFileRegistryYaml,
					},
				},
				Packages: []*aqua.Package{},
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{},
				},
			},
			binDir: pathRootBin,
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			dir := t.TempDir()
			var dirs []string
			if goruntime.GOOS == "windows" && len(d.links) > 0 {
				d.rt, d.files = toWindows(d.files)
				d.links = nil
				// The symbolic links created the bin directory, where the hard links go.
				dirs = append(dirs, d.binDir)
			}
			testutil.WriteFiles(t, dir, d.files, dirs...)
			testutil.RootParam(dir, d.param)
			linker := link.New()
			for dest, src := range d.links {
				src = testutil.Abs(dir, src)
				if err := osfile.MkdirAll(filepath.Dir(src)); err != nil {
					t.Fatal(err)
				}
				if err := linker.Symlink(dest, src); err != nil {
					t.Fatal(err)
				}
			}
			downloader := download.NewDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
			vacuumMock := vacuum.NewMock(d.param.RootDir, nil, nil)
			ctrl := installpackage.New(d.param, downloader, d.rt, linker, nil, &checksum.Calculator{}, unarchive.New(d.executor), &cosign.MockVerifier{}, &slsa.MockVerifier{}, &minisign.MockVerifier{}, &packslip.MockVerifier{}, &ghattestation.MockVerifier{}, &installpackage.MockGoInstallInstaller{Err: d.goInstallErr}, &installpackage.MockGoBuildInstaller{}, &installpackage.MockCargoPackageInstaller{}, vacuumMock)
			err := ctrl.InstallPackages(ctx, logger, &installpackage.ParamInstallPackages{
				Config:         d.cfg,
				Registries:     d.registries,
				ConfigFilePath: d.param.ConfigFilePath,
			})
			checkErr(t, err, d.isErr, d.errIs, d.errIsNot)
		})
	}
}

// checkErr checks the error InstallPackages returns. errIs and errIsNot are skipped if nil.
func checkErr(t *testing.T, err error, isErr bool, errIs, errIsNot error) {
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
	if errIsNot != nil && errors.Is(err, errIsNot) {
		t.Fatalf("the error must not be %v: %v", errIsNot, err)
	}
}

func Test_installer_InstallPackage(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		name     string
		files    map[string]string
		param    *config.Param
		rt       *runtime.Runtime
		pkg      *config.Package
		executor installpackage.Executor
		isTest   bool
		isErr    bool
		errMsg   string
	}{
		{
			name: "invalid version",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      pkgTypeGitHubRelease,
					RepoOwner: repoSuzukiShunsuke,
					RepoName:  repoNameCiInfo,
					Asset:     tmplCiInfoAsset,
				},
				Package: &aqua.Package{
					Name:     repoSuzukiShunsukeCiInfo,
					Registry: regTypeStandard,
					Version:  "../../../../../attacker/evil/releases/download/v1/pwn.tar.gz?x=",
				},
			},
			param: &config.Param{
				RootDir: pathRoot,
			},
			isErr:  true,
			errMsg: "the package version must not contain '..'",
		},
		{
			name: "invalid command alias",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      pkgTypeGitHubRelease,
					RepoOwner: repoSuzukiShunsuke,
					RepoName:  repoNameCiInfo,
					Asset:     tmplCiInfoAsset,
				},
				Package: &aqua.Package{
					Name:     repoSuzukiShunsukeCiInfo,
					Registry: regTypeStandard,
					Version:  versionV203,
					CommandAliases: []*aqua.CommandAlias{
						{Command: repoNameCiInfo, Alias: "../../../../.bashrc"},
					},
				},
			},
			param: &config.Param{
				RootDir: pathRoot,
			},
			isErr:  true,
			errMsg: "the command name must be a file name",
		},
		{
			name: "cargo version starting with a hyphen",
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Name:  "crates.io/foo",
					Type:  "cargo",
					Crate: "foo",
					Files: []*registry.File{{Name: "foo"}},
				},
				Package: &aqua.Package{
					Name:     "crates.io/foo",
					Registry: regTypeStandard,
					Version:  "v-foo",
				},
				Registry: &aqua.Registry{
					Name:      regTypeStandard,
					Type:      pkgTypeGitHubContent,
					RepoOwner: regOwnerAquaproj,
					RepoName:  regNameAquaRegistry,
					Ref:       versionV215,
					Path:      regFileRegistryYaml,
				},
			},
			param: &config.Param{
				RootDir: pathRoot,
			},
			isErr:  true,
			errMsg: "the version passed to cargo must not start with '-'",
		},
		{
			name: errFileAlreadyExists,
			rt: &runtime.Runtime{
				GOOS:   osLinux,
				GOARCH: archAmd64,
			},
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      pkgTypeGitHubRelease,
					RepoOwner: repoSuzukiShunsuke,
					RepoName:  repoNameCiInfo,
					Asset:     tmplCiInfoAsset,
				},
				Package: &aqua.Package{
					Name:     repoSuzukiShunsukeCiInfo,
					Registry: regTypeStandard,
					Version:  versionV203,
				},
				Registry: &aqua.Registry{
					Name:      regTypeStandard,
					Type:      pkgTypeGitHubContent,
					RepoOwner: regOwnerAquaproj,
					RepoName:  regNameAquaRegistry,
					Ref:       versionV215,
					Path:      regFileRegistryYaml,
				},
			},
			param: &config.Param{
				RootDir: pathRoot,
			},
			files: map[string]string{
				pathCiInfoBinary: ``,
			},
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, d.files)
			testutil.RootParam(dir, d.param)
			downloader := download.NewDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
			vacuumMock := vacuum.NewMock(d.param.RootDir, nil, nil)
			ctrl := installpackage.New(d.param, downloader, d.rt, nil, nil, &checksum.Calculator{}, unarchive.New(d.executor), &cosign.MockVerifier{}, &slsa.MockVerifier{}, &minisign.MockVerifier{}, &packslip.MockVerifier{}, &ghattestation.MockVerifier{}, &installpackage.MockGoInstallInstaller{}, &installpackage.MockGoBuildInstaller{}, &installpackage.MockCargoPackageInstaller{}, vacuumMock)
			if err := ctrl.InstallPackage(ctx, logger, &installpackage.ParamInstallPackage{
				Pkg: d.pkg,
			}); err != nil {
				if d.isErr {
					if d.errMsg != "" && !strings.Contains(err.Error(), d.errMsg) {
						t.Fatalf("the error %q doesn't contain %q", err, d.errMsg)
					}
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must be returned")
			}
		})
	}
}

// toWindows converts a test case for Linux that links commands to Windows.
// On Windows aqua links a command with a hard link bin/<command>.exe to
// aqua-proxy.exe whatever the runtime it is given, so the case runs with the
// Windows runtime, whose asset and file names differ, and with aqua-proxy.exe.
// The symbolic links for Linux aren't needed.
func toWindows(files map[string]string) (*runtime.Runtime, map[string]string) {
	winFiles := make(map[string]string, len(files)+1)
	for k, v := range files {
		winFiles[strings.Replace(k, "_linux_amd64.tar.gz/ci-info", "_windows_amd64.tar.gz/ci-info.exe", 1)] = v
	}
	winFiles[pathRoot+"/internal/pkgs/github_release/github.com/aquaproj/aqua-proxy/"+installpackage.ProxyVersion+"/aqua-proxy_windows_amd64.tar.gz/aqua-proxy.exe"] = ""
	return &runtime.Runtime{GOOS: "windows", GOARCH: archAmd64}, winFiles
}
