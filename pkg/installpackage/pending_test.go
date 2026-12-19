package installpackage_test

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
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
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/minisign"
	"github.com/aquaproj/aqua/v2/pkg/packslip"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/unarchive"
	"github.com/aquaproj/aqua/v2/pkg/vacuum"
)

// A package the registry has no build of for this machine yet gets the links of its
// commands, so that running one reaches aqua and says so. It fails the install the way a
// package that can't be resolved or linked does: the other packages are installed, and the
// error tells the caller to go on to the other configuration files. A package that fails
// to be installed still takes precedence and stops the run.
func TestInstaller_InstallPackages_pending(t *testing.T) { //nolint:funlen,cyclop
	t.Parallel()
	errGoInstall := errors.New("go install failed")
	data := []struct {
		name string
		// onlyLink is -l.
		onlyLink bool
		// other adds a package installed with go install, beside the pending one.
		other bool
		// installed creates the executable of the other package, so that it is taken
		// as installed and nothing is run.
		installed bool
		// goInstallErr is the error go install fails with.
		goInstallErr error
		// prepareFailure is whether the error must be ErrPrepareFailure. The error must
		// be another one otherwise.
		prepareFailure bool
	}{
		{
			name:           "only the pending package",
			prepareFailure: true,
		},
		{
			name:           "only link",
			onlyLink:       true,
			other:          true,
			prepareFailure: true,
		},
		{
			name:           "another package is installed",
			other:          true,
			installed:      true,
			prepareFailure: true,
		},
		{
			name:         "another package fails to be installed",
			other:        true,
			goInstallErr: errGoInstall,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			logger := slog.New(slog.DiscardHandler)
			rootDir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(rootDir, "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			param := &config.Param{RootDir: rootDir, MaxParallelism: 5, OnlyLink: d.onlyLink}
			rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
			registries := aqua.Registries{"standard": {Name: "standard", Type: "github_content", RepoOwner: "aquaproj", RepoName: "aqua-registry", Ref: "v4.0.0", Path: "registry.yaml"}}
			cfg := &aqua.Config{
				Registries: registries,
				Packages:   []*aqua.Package{{Name: "cli/cli", Version: "v2.1.0", Registry: "standard"}},
			}
			lf := &lockfile.LockFile{Packages: []*lockfile.Entry{
				{Name: "cli/cli", Version: "v2.1.0", OS: "linux", Arch: "amd64", Commands: []string{"gh"}, PendingUntil: "2026-12-13T23:42:00Z"},
			}}
			locked, _, err := installpackage.SplitByLockFile(logger, lf, cfg, rt)
			if err != nil {
				t.Fatal(err)
			}

			// The package that doesn't come from the lock file.
			rest := &aqua.Config{Registries: registries}
			if d.other {
				rest.Packages = []*aqua.Package{{Name: "suzuki-shunsuke/go-tool", Version: "v2.0.3", Registry: "standard"}}
			}
			if d.installed {
				exePath := filepath.Join(rootDir, "pkgs", "go_install", "github.com", "suzuki-shunsuke", "go-tool", "v2.0.3", "bin", "go-tool")
				if err := os.MkdirAll(filepath.Dir(exePath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(exePath, nil, 0o755); err != nil { //nolint:gosec
					t.Fatal(err)
				}
			}

			downloader := download.NewDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
			ctrl := installpackage.New(param, downloader, rt, link.New(), nil, &checksum.Calculator{}, unarchive.New(nil), &cosign.MockVerifier{}, &slsa.MockVerifier{}, &minisign.MockVerifier{}, &packslip.MockVerifier{}, &ghattestation.MockVerifier{}, &installpackage.MockGoInstallInstaller{Err: d.goInstallErr}, &installpackage.MockGoBuildInstaller{}, &installpackage.MockCargoPackageInstaller{}, vacuum.NewMock(rootDir, nil, nil))
			err = ctrl.InstallPackages(t.Context(), logger, &installpackage.ParamInstallPackages{
				Config: rest,
				Registries: map[string]*registry.Config{
					"standard": {PackageInfos: registry.PackageInfos{
						{Type: "go_install", RepoOwner: "suzuki-shunsuke", RepoName: "go-tool"},
					}},
				},
				LockedPackages: locked,
			})
			if err == nil {
				t.Fatal("a package with no build for this machine yet must fail the install")
			}
			if got := errors.Is(err, installpackage.ErrPrepareFailure); got != d.prepareFailure {
				t.Errorf("errors.Is(%v, ErrPrepareFailure) = %v, want %v", err, got, d.prepareFailure)
			}
			if _, err := os.Lstat(filepath.Join(rootDir, "bin", "gh")); err != nil {
				t.Errorf("the link of gh must be created: %v", err)
			}
		})
	}
}
