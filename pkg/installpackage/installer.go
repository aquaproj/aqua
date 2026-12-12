package installpackage

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/ghattestation"
	"github.com/aquaproj/aqua/v2/pkg/minisign"
	"github.com/aquaproj/aqua/v2/pkg/packslip"
	"github.com/aquaproj/aqua/v2/pkg/policy"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/template"
	"github.com/aquaproj/aqua/v2/pkg/unarchive"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
	"golang.org/x/sync/errgroup"
)

const (
	proxyName        = "aqua-proxy"
	maxRetryDownload = 1
)

type Installer struct {
	downloader            download.ClientAPI
	checksumDownloader    download.ChecksumDownloader
	checksumCalculator    ChecksumCalculator
	linker                Linker
	unarchiver            Unarchiver
	cosign                CosignVerifier
	slsaVerifier          SLSAVerifier
	minisignVerifier      MinisignVerifier
	packslipVerifier      PackslipVerifier
	ghVerifier            GitHubArtifactAttestationsVerifier
	cosignInstaller       *DedicatedInstaller
	slsaVerifierInstaller *DedicatedInstaller
	minisignInstaller     *DedicatedInstaller
	packslipInstaller     *DedicatedInstaller
	ghInstaller           *DedicatedInstaller
	goInstallInstaller    GoInstallInstaller
	goBuildInstaller      GoBuildInstaller
	cargoPackageInstaller CargoPackageInstaller
	runtime               *runtime.Runtime
	realRuntime           *runtime.Runtime
	rootDir               string
	copyDir               string
	maxParallelism        int
	progressBar           bool
	onlyLink              bool
	cosignDisabled        bool
	slsaDisabled          bool
	gaaDisabled           bool
	verifySignatures      bool
	vacuum                Vacuum
}

type Vacuum interface {
	Update(pkgPath string, timestamp time.Time) error
}

func New(param *config.Param, downloader download.ClientAPI, rt *runtime.Runtime, linker Linker, chkDL download.ChecksumDownloader, chkCalc ChecksumCalculator, unarchiver Unarchiver, cosignVerifier CosignVerifier, slsaVerifier SLSAVerifier, minisignVerifier MinisignVerifier, packslipVerifier PackslipVerifier, ghVerifier GitHubArtifactAttestationsVerifier, goInstallInstaller GoInstallInstaller, goBuildInstaller GoBuildInstaller, cargoPackageInstaller CargoPackageInstaller, vacuum Vacuum) *Installer {
	// realRT is the actual host runtime, shared across the main installer and
	// the dedicated verifier installers below. Computing it once avoids
	// repeating libc detection (file stats and a possible `ldd --version`
	// invocation) for every dedicated installer.
	realRT := runtime.NewR(context.Background())
	ni := func(rt *runtime.Runtime) *Installer {
		return newInstaller(param, downloader, rt, realRT, linker, chkDL, chkCalc, unarchiver, cosignVerifier, slsaVerifier, minisignVerifier, packslipVerifier, ghVerifier, goInstallInstaller, goBuildInstaller, cargoPackageInstaller, vacuum)
	}
	installer := ni(rt)
	installer.cosignInstaller = newDedicatedInstaller(
		ni(realRT),
		cosign.Package,
		cosign.Checksums(),
	)
	installer.slsaVerifierInstaller = newDedicatedInstaller(
		ni(realRT),
		slsa.Package,
		slsa.Checksums(),
	)
	installer.minisignInstaller = newDedicatedInstaller(
		ni(realRT),
		minisign.Package,
		minisign.Checksums(),
	)
	installer.packslipInstaller = newDedicatedInstaller(
		ni(realRT),
		packslip.Package,
		packslip.Checksums(),
	)
	installer.ghInstaller = newDedicatedInstaller(
		ni(realRT),
		ghattestation.Package,
		ghattestation.Checksums(),
	)
	return installer
}

func newInstaller(param *config.Param, downloader download.ClientAPI, rt, realRT *runtime.Runtime, linker Linker, chkDL download.ChecksumDownloader, chkCalc ChecksumCalculator, unarchiver Unarchiver, cosignVerifier CosignVerifier, slsaVerifier SLSAVerifier, minisignVerifier MinisignVerifier, packslipVerifier PackslipVerifier, ghVerifier GitHubArtifactAttestationsVerifier, goInstallInstaller GoInstallInstaller, goBuildInstaller GoBuildInstaller, cargoPackageInstaller CargoPackageInstaller, vacuum Vacuum) *Installer {
	return &Installer{
		rootDir:               param.RootDir,
		maxParallelism:        param.MaxParallelism,
		downloader:            downloader,
		checksumDownloader:    chkDL,
		checksumCalculator:    chkCalc,
		runtime:               rt,
		realRuntime:           realRT,
		linker:                linker,
		progressBar:           param.ProgressBar,
		onlyLink:              param.OnlyLink,
		cosignDisabled:        param.CosignDisabled,
		slsaDisabled:          param.SLSADisabled,
		gaaDisabled:           param.GitHubArtifactAttestationDisabled,
		verifySignatures:      param.VerifySignatures,
		copyDir:               param.Dest,
		unarchiver:            unarchiver,
		cosign:                cosignVerifier,
		slsaVerifier:          slsaVerifier,
		minisignVerifier:      minisignVerifier,
		packslipVerifier:      packslipVerifier,
		ghVerifier:            ghVerifier,
		goInstallInstaller:    goInstallInstaller,
		goBuildInstaller:      goBuildInstaller,
		cargoPackageInstaller: cargoPackageInstaller,
		vacuum:                vacuum,
	}
}

type Linker interface {
	Lstat(s string) (os.FileInfo, error)
	Symlink(dest, src string) error
	Hardlink(dest, src string) error
	Readlink(src string) (string, error)
}

type SLSAVerifier interface {
	Verify(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, sp *registry.SLSAProvenance, art *template.Artifact, file *download.File, param *slsa.ParamVerify) error
}

type MinisignVerifier interface {
	Verify(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, m *registry.Minisign, art *template.Artifact, file *download.File, param *minisign.ParamVerify) error
}

type PackslipVerifier interface {
	Verify(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, ps *registry.Packslip, art *template.Artifact, file *download.File, artifactPath, assetName string) error
}

type GitHubArtifactAttestationsVerifier interface {
	Verify(ctx context.Context, logger *slog.Logger, param *ghattestation.ParamVerify) error
}

type CosignVerifier interface {
	Supported() bool
	Verify(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, file *download.File, cos *registry.Cosign, art *template.Artifact, verifiedFilePath string) error
	VerifyDigest(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, file *download.File, cos *registry.Cosign, art *template.Artifact, digest string) (bool, error)
}

type Unarchiver interface {
	Unarchive(ctx context.Context, logger *slog.Logger, src *unarchive.File, dest string) error
}

type ParamInstallPackages struct {
	ConfigFilePath string
	Config         *aqua.Config
	Registries     map[string]*registry.Config
	// LockedPackages are the packages from the lock file. They carry their entry,
	// and LockSource reads the definition of the ones that are actually installed.
	LockedPackages []*Target
	LockSource     LockSource
	Tags           map[string]struct{}
	ExcludedTags   map[string]struct{}
	// Names filters installed packages by command names or package names.
	// If Names is empty, packages aren't filtered.
	Names map[string]struct{}
	// FoundNames is filled with names in Names matching packages.
	FoundNames      map[string]struct{}
	PolicyConfigs   []*policy.Config
	Checksums       *checksum.Checksums
	SkipLink        bool
	RequireChecksum bool
	DisablePolicy   bool
}

type ParamInstallPackage struct {
	Pkg             *config.Package
	Checksums       *checksum.Checksums
	Locked          bool
	RequireChecksum bool
	PolicyConfigs   []*policy.Config
	DisablePolicy   bool
	ConfigFileDir   string
	CosignExePath   string
	Checksum        *checksum.Checksum
}

type ChecksumCalculator interface {
	Calculate(filename, algorithm string) (string, error)
}

func (is *Installer) SetCopyDir(copyDir string) {
	is.copyDir = copyDir
}

type DownloadParam struct {
	Package         *config.Package
	Checksums       *checksum.Checksums
	Checksum        *checksum.Checksum
	Dest            string
	Asset           string
	Locked          bool
	RequireChecksum bool
}

// InstallPackages links and installs the packages of a configuration.
//
// The cyclop exception is temporary: merging main added a branch for a package that failed
// to be resolved or linked beside the one for a package with no build for this machine
// yet, and treating the latter as the former removes that branch and the exception.
func (is *Installer) InstallPackages(ctx context.Context, logger *slog.Logger, param *ParamInstallPackages) error { //nolint:cyclop
	targets, failed := is.listTargets(logger, param)
	targets, pending, failedLocked := is.resolveLockedTargets(ctx, logger, targets, param)
	failed = failed || failedLocked
	// A package the registry has no build of for this machine yet gets its links, and
	// is installed no further.
	pkgs := targetPackages(slices.Concat(targets, pending))

	if !param.SkipLink {
		if failedCreateLinks := is.createLinks(logger, pkgs); failedCreateLinks {
			failed = failedCreateLinks
		}
	}

	// Filtered before the onlyLink check, so that the names are validated even when
	// nothing is downloaded. The targets are filtered rather than the packages,
	// because installing reads the targets: a package filtered out of a list nothing
	// installs from would have been installed anyway.
	targets = filterTargetsByNames(logger, targets, param.Names, param.FoundNames)

	if is.onlyLink {
		logger.Debug("skip downloading the package",
			"only_link", true)
		if failed {
			return ErrPrepareFailure
		}
		return nil
	}

	if len(targets) == 0 {
		if failed {
			return ErrPrepareFailure
		}
		return nil
	}

	if err := is.installTargets(ctx, logger, targets, param); err != nil {
		return err
	}
	// The other packages are installed first, the way a package with no build for
	// this machine doesn't stop them, but a package that can't be used yet fails the
	// run.
	if len(pending) > 0 {
		return errInstallFailure
	}
	// A package that failed before being installed doesn't stop the others, but fails
	// the run once they are installed.
	if failed {
		return ErrPrepareFailure
	}
	return nil
}

func (is *Installer) InstallPackage(ctx context.Context, logger *slog.Logger, param *ParamInstallPackage) error {
	pkg := param.Pkg
	logger.Debug("installing the package")

	if err := is.validatePackage(logger, param); err != nil {
		return err
	}

	assetName, err := pkg.RenderAsset(is.runtime)
	if err != nil {
		return fmt.Errorf("render the asset name: %w", err)
	}

	pkgPath, err := pkg.AbsPkgPath(is.rootDir, is.runtime)
	if err != nil {
		return fmt.Errorf("get the package install path: %w", err)
	}

	if err := is.downloadWithRetry(ctx, logger, &DownloadParam{
		Package:         pkg,
		Dest:            pkgPath,
		Asset:           assetName,
		Checksums:       param.Checksums,
		RequireChecksum: param.RequireChecksum,
		Checksum:        param.Checksum,
		Locked:          param.Locked,
	}); err != nil {
		return err
	}

	return is.checkFilesWrap(ctx, logger, param, pkgPath)
}

// installTargets installs what the targets say, as many at a time as the parallelism
// allows.
func (is *Installer) installTargets(ctx context.Context, logger *slog.Logger, targets []*Target, param *ParamInstallPackages) error {
	eg := &errgroup.Group{}
	eg.SetLimit(is.maxParallelism)

	for _, t := range targets {
		pkg := t.Pkg
		logger := logger.With(
			"package_name", pkg.Package.Name,
			"package_version", pkg.Package.Version,
			"registry", pkg.Package.Registry,
		)
		if !aqua.FilterPackageByTag(pkg.Package, param.Tags, param.ExcludedTags) {
			logger.Debug("skip installing the package because package tags are unmatched")
			continue
		}
		eg.Go(func() error {
			if err := is.InstallPackage(ctx, logger, &ParamInstallPackage{
				Pkg:             pkg,
				Checksum:        t.Checksum,
				Locked:          t.Locked,
				Checksums:       param.Checksums,
				RequireChecksum: param.RequireChecksum,
				PolicyConfigs:   param.PolicyConfigs,
				DisablePolicy:   param.DisablePolicy,
			}); err != nil {
				slogerr.WithError(logger, err).Error("install the package")
				return err
			}
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return errInstallFailure
	}
	return nil
}
