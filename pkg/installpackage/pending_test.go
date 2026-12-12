package installpackage_test

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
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
// commands, so that running one reaches aqua and says so, and the install fails.
func TestInstaller_InstallPackages_pending(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	rootDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	param := &config.Param{RootDir: rootDir, MaxParallelism: 5}
	rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
	cfg := &aqua.Config{
		Registries: aqua.Registries{"standard": {Name: "standard", Type: "github_content", RepoOwner: "aquaproj", RepoName: "aqua-registry", Ref: "v4.0.0", Path: "registry.yaml"}},
		Packages:   []*aqua.Package{{Name: "cli/cli", Version: "v2.1.0", Registry: "standard"}},
	}
	lf := &lockfile.LockFile{Packages: []*lockfile.Entry{
		{Name: "cli/cli", Version: "v2.1.0", OS: "linux", Arch: "amd64", Commands: []string{"gh"}, PendingUntil: "2026-12-13T23:42:00Z"},
	}}
	locked, _, err := installpackage.SplitByLockFile(logger, lf, cfg, rt)
	if err != nil {
		t.Fatal(err)
	}

	downloader := download.NewDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
	ctrl := installpackage.New(param, downloader, rt, link.New(), nil, &checksum.Calculator{}, unarchive.New(nil), &cosign.MockVerifier{}, &slsa.MockVerifier{}, &minisign.MockVerifier{}, &packslip.MockVerifier{}, &ghattestation.MockVerifier{}, &installpackage.MockGoInstallInstaller{}, &installpackage.MockGoBuildInstaller{}, &installpackage.MockCargoPackageInstaller{}, vacuum.NewMock(rootDir, nil, nil))
	err = ctrl.InstallPackages(t.Context(), logger, &installpackage.ParamInstallPackages{
		Config:         &aqua.Config{Registries: cfg.Registries},
		LockedPackages: locked,
	})
	if err == nil {
		t.Error("a package with no build for this machine yet must fail the install")
	}
	if _, err := os.Lstat(filepath.Join(rootDir, "bin", "gh")); err != nil {
		t.Errorf("the link of gh must be created: %v", err)
	}
}
