package updatechecksum

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	finder "github.com/aquaproj/aqua/v2/pkg/config-finder"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// UpdateChecksum updates the checksum files of the configuration files.
// Failures to read or resolve packages or to get checksums don't stop the other
// configuration files, but fail the run at the end.
func (c *Controller) UpdateChecksum(ctx context.Context, logger *slog.Logger, param *config.Param) error {
	var failedCfgFilePaths []string
	for _, cfgFilePath := range c.listConfigFiles(param) {
		if err := c.updateChecksum(ctx, logger, cfgFilePath); err != nil {
			if !errors.Is(err, errFailedToUpdateChecksum) {
				return err
			}
			failedCfgFilePaths = append(failedCfgFilePaths, cfgFilePath)
		}
	}
	if len(failedCfgFilePaths) != 0 {
		return slogerr.With(errFailedToUpdateChecksum, "config_file_paths", failedCfgFilePaths) //nolint:wrapcheck
	}
	return nil
}

// listConfigFiles returns the configuration files to process. The global
// configuration files are included only if param.All is true and they exist.
func (c *Controller) listConfigFiles(param *config.Param) []string {
	cfgFilePaths := slices.Clone(c.configFinder.Finds(param.CWD, param.ConfigFilePath))
	if !param.All {
		return cfgFilePaths
	}
	for _, cfgFilePath := range param.GlobalConfigFilePaths {
		if _, err := os.Stat(cfgFilePath); err != nil {
			continue
		}
		cfgFilePaths = append(cfgFilePaths, cfgFilePath)
	}
	return cfgFilePaths
}

// updateChecksum updates the checksum file of a configuration file.
// It returns errFailedToUpdateChecksum only if some packages or registries failed
// and the others were processed.
func (c *Controller) updateChecksum(ctx context.Context, logger *slog.Logger, cfgFilePath string) (namedErr error) { //nolint:cyclop
	cfg := &aqua.Config{}
	if cfgFilePath == "" {
		return finder.ErrConfigFileNotFound
	}
	if err := c.configReader.Read(logger, cfgFilePath, cfg); err != nil {
		return err //nolint:wrapcheck
	}

	checksums := checksum.New()
	checksums.EnableOutput()
	checksumFilePath, err := checksum.GetChecksumFilePathFromConfigFilePath(cfgFilePath)
	if err != nil {
		return err //nolint:wrapcheck
	}
	if err := checksums.ReadFile(checksumFilePath); err != nil {
		return fmt.Errorf("read a checksum JSON: %w", err)
	}

	registryContents, err := c.registryInstaller.InstallRegistries(ctx, logger, cfg, cfgFilePath, checksums)
	if err != nil {
		return err //nolint:wrapcheck
	}
	pkgs, failed := config.ListPackagesNotOverride(logger, cfg, registryContents)
	if cfg.PackageReadFailed {
		failed = true
	}
	defer func() {
		// Checksums of packages that failed aren't looked up, so they can't be
		// distinguished from unused ones.
		if c.prune && !failed {
			checksums.Prune()
		}
		if err := checksums.UpdateFile(checksumFilePath); err != nil {
			namedErr = fmt.Errorf("update a checksum file: %w", err)
		}
	}()

	var supportedEnvs []string
	if cfg.Checksum != nil {
		supportedEnvs = cfg.Checksum.SupportedEnvs
	}

	for _, rgst := range cfg.Registries {
		if err := c.updateRegistry(ctx, logger, checksums, rgst); err != nil {
			failed = true
			slogerr.WithError(logger, err).Error("update checksums")
		}
	}

	for _, pkg := range pkgs {
		logger := logger.With(
			"package_name", pkg.Package.Name,
			"package_version", pkg.Package.Version,
			"package_registry", pkg.Package.Registry,
		)
		if err := c.updatePackage(ctx, logger, checksums, pkg, supportedEnvs); err != nil {
			failed = true
			slogerr.WithError(logger, err).Error("update checksums")
		}
	}
	if failed {
		return errFailedToUpdateChecksum
	}
	return nil
}

func (c *Controller) updateRegistry(ctx context.Context, logger *slog.Logger, checksums *checksum.Checksums, rgst *aqua.Registry) error {
	if rgst.Type != "github_content" {
		return nil
	}
	rgstID := checksum.RegistryID(rgst)
	chksum := checksums.Get(rgstID)
	if chksum != nil {
		return nil
	}
	// Validate the registry before downloading it.
	// A registry without the name isn't validated when the registries are installed.
	if err := rgst.Validate(); err != nil {
		return fmt.Errorf("validate the registry: %w", err)
	}
	ghContentFile, err := c.registryDownloader.DownloadGitHubContentFile(ctx, logger, &domain.GitHubContentFileParam{
		RepoOwner: rgst.RepoOwner,
		RepoName:  rgst.RepoName,
		Ref:       rgst.Ref,
		Path:      rgst.Path,
	})
	if err != nil {
		return err //nolint:wrapcheck
	}
	defer ghContentFile.Close()
	content := ghContentFile.Reader()
	algorithm := "sha256"
	chk, err := checksum.CalculateReader(content, algorithm)
	if err != nil {
		return fmt.Errorf("calculate a checksum of Registry: %w", err)
	}
	checksums.Set(rgstID, &checksum.Checksum{
		ID:        rgstID,
		Algorithm: algorithm,
		Checksum:  chk,
	})
	return nil
}

func (c *Controller) updatePackage(ctx context.Context, logger *slog.Logger, checksums *checksum.Checksums, pkg *config.Package, supportedEnvs []string) error {
	logger.Info("updating a package checksum")
	rts, err := checksum.GetRuntimesFromSupportedEnvs(supportedEnvs, pkg.PackageInfo.SupportedEnvs)
	if err != nil {
		return fmt.Errorf("get supported platforms: %w", err)
	}

	// Expand base runtimes by variant value combinations declared in the
	// package's Overrides. Without this, a package with multiple Overrides
	// for the same (GOOS, GOARCH) differing only by variants (e.g.
	// libc=musl vs libc=glibc) would have only one of its assets checksummed.
	rts = expandRuntimesByVariants(pkg.PackageInfo, rts)

	pkgs, assetNames, err := c.getPkgs(pkg, rts)
	if err != nil {
		return err
	}

	// If every per-runtime checksum is already recorded, there is nothing to do.
	// This skips both the GitHub API pre-fetch below and the per-runtime loop.
	if allChecksumsCached(checksums, pkgs, rts) {
		return nil
	}

	releaseAssets := c.prefetchReleaseAssets(ctx, logger, pkgs, rts)

	checksumFiles := map[string]struct{}{}
	for _, rt := range rts {
		logger := logger.With(
			"checksum_env", rt.Env(),
		)
		if rt.LibC != "" {
			logger = logger.With("checksum_libc", rt.LibC)
		}
		pkg, ok := pkgs[runtimeKey(rt)]
		if !ok {
			continue
		}
		if err := c.updatePackageByRuntime(ctx, logger, checksums, pkg, checksumFiles, rt, assetNames, releaseAssets); err != nil {
			return err
		}
	}
	return nil
}

// runtimeKey returns a unique map key for rt that includes variant axes, so
// runtimes differing only by variant (e.g. libc) do not collide.
func runtimeKey(rt *runtime.Runtime) string {
	return rt.GOOS + "/" + rt.GOARCH + "/" + rt.LibC
}

func (c *Controller) getPkgs(pkg *config.Package, rts []*runtime.Runtime) (map[string]*config.Package, map[string]struct{}, error) {
	pkgs := make(map[string]*config.Package, len(rts))
	assets := make(map[string]struct{}, len(rts))
	for _, rt := range rts {
		pkgInfo := pkg.PackageInfo
		pkgInfo = pkgInfo.Copy()
		pkgInfo.OverrideByRuntime(rt)
		switch pkgInfo.Type {
		case "cargo", "go_install":
			// Skip updating checksums of these packages
			continue
		}
		pkgWithEnv := &config.Package{
			Package:     pkg.Package,
			PackageInfo: pkgInfo,
		}
		asset, err := pkgWithEnv.RenderAsset(rt)
		if err != nil {
			return nil, nil, fmt.Errorf("render an asset: %w", err)
		}
		assets[asset] = struct{}{}
		pkgs[runtimeKey(rt)] = pkgWithEnv
	}
	return pkgs, assets, nil
}

// allChecksumsCached reports whether every per-runtime checksum for this
// package is already present in checksums. When true, the caller can skip
// all remaining work for this package (GitHub API pre-fetch, per-runtime
// download/verify, etc.).
//
// An empty checksum ID or an error from ChecksumID is treated as "not cached"
// so the regular path runs and the same error (if any) surfaces with full
// context in updatePackageByRuntime.
func allChecksumsCached(checksums *checksum.Checksums, pkgs map[string]*config.Package, rts []*runtime.Runtime) bool {
	for _, rt := range rts {
		p, ok := pkgs[runtimeKey(rt)]
		if !ok {
			continue
		}
		id, err := p.ChecksumID(rt)
		if err != nil || id == "" {
			return false
		}
		if checksums.Get(id) == nil {
			return false
		}
	}
	return true
}

// prefetchReleaseAssets returns the GitHub Release Asset digests for pkgs if
// any per-runtime config qualifies (github_release type with no checksum-file
// signature verification). RepoOwner/RepoName/Version cannot be overridden per
// runtime, so one API call serves every matching runtime. Returns nil when no
// runtime can use the API or when the API call fails.
func (c *Controller) prefetchReleaseAssets(ctx context.Context, logger *slog.Logger, pkgs map[string]*config.Package, rts []*runtime.Runtime) domain.ReleaseAssets {
	for _, rt := range rts {
		p, ok := pkgs[runtimeKey(rt)]
		if !ok {
			continue
		}
		if p.PackageInfo.Type != config.PkgInfoTypeGitHubRelease ||
			hasChecksumSignatureVerification(p.PackageInfo.Checksum) {
			continue
		}
		releaseAssets, err := c.chkDL.GetReleaseAssets(ctx, logger, p)
		if err != nil {
			slogerr.WithError(logger, err).Debug("failed to get release assets from GitHub API")
			return nil
		}
		return releaseAssets
	}
	return nil
}

// hasChecksumSignatureVerification returns true if the checksum has signature verification configured
// (Cosign, Minisign, or GitHubArtifactAttestations).
func hasChecksumSignatureVerification(chksum *registry.Checksum) bool {
	if chksum == nil {
		return false
	}
	return chksum.GetCosign() != nil || chksum.GetMinisign() != nil || chksum.GetGitHubArtifactAttestations() != nil
}

func (c *Controller) getChecksums(ctx context.Context, logger *slog.Logger, pkg *config.Package, checksumFiles map[string]struct{}, rt *runtime.Runtime, assetNames map[string]struct{}, checksumID string, releaseAssets domain.ReleaseAssets) ([]*checksum.Checksum, error) {
	if !pkg.PackageInfo.Checksum.GetEnabled() {
		cs, err := c.dlAssetAndGetChecksum(ctx, logger, pkg, rt, releaseAssets)
		if err != nil {
			return nil, err
		}
		return []*checksum.Checksum{cs}, nil
	}

	// If release assets were pre-fetched, try to get the digest from them.
	// Re-check the per-runtime config: another runtime may have triggered the
	// pre-fetch, but this runtime might have a per-runtime override that adds
	// signature verification or changes the type. Skipping this check would
	// bypass the signature verification of the checksum file.
	if releaseAssets != nil &&
		pkg.PackageInfo.Type == config.PkgInfoTypeGitHubRelease &&
		!hasChecksumSignatureVerification(pkg.PackageInfo.Checksum) {
		assetName, err := pkg.RenderAsset(rt)
		if err != nil {
			return nil, fmt.Errorf("render an asset: %w", err)
		}
		if digest := releaseAssets.GetDigest(assetName); digest != nil {
			logger.Debug("got digest from GitHub API",
				"checksum_id", checksumID,
				"checksum", digest.Digest)
			return []*checksum.Checksum{{
				ID:        checksumID,
				Checksum:  digest.Digest,
				Algorithm: digest.Algorithm,
			}}, nil
		}
	}

	checksumFileID, err := pkg.RenderChecksumFileID(rt)
	if err != nil {
		return nil, fmt.Errorf("render a checksum file ID: %w", err)
	}
	if _, ok := checksumFiles[checksumFileID]; ok {
		return nil, nil
	}
	checksumFiles[checksumFileID] = struct{}{}
	return c.dlAndVerifyChecksumFile(ctx, logger, pkg, rt, assetNames, checksumID)
}

func (c *Controller) dlAndVerifyChecksumFile(ctx context.Context, logger *slog.Logger, pkg *config.Package, rt *runtime.Runtime, assetNames map[string]struct{}, checksumID string) ([]*checksum.Checksum, error) {
	logger.Debug("downloading a checksum file")
	file, _, err := c.chkDL.DownloadChecksum(ctx, logger, rt, pkg)
	if err != nil {
		return nil, fmt.Errorf("download a checksum file: %w", err)
	}
	if file == nil {
		return nil, nil
	}
	defer file.Close()
	b, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("read a checksum file: %w", err)
	}
	assetName, err := pkg.RenderAsset(rt)
	if err != nil {
		return nil, fmt.Errorf("render an asset name: %w", err)
	}
	if assetName != "" {
		assetName = filepath.Base(assetName)
	}
	if err := c.checksumFileVerifier.VerifyChecksumFileContent(ctx, logger, pkg, assetName, b); err != nil {
		return nil, fmt.Errorf("verify the checksum file: %w", err)
	}
	return c.getChecksumsFromChecksumFile(pkg, assetNames, checksumID, assetName, strings.TrimSpace(string(b)))
}

// getChecksumsFromChecksumFile returns the checksums a checksum file gives for the
// package's assets. Each is checked to be a hex digest of the algorithm's length before
// it is returned, so nothing of a file giving a broken value is recorded. Lines no asset
// is looked up on aren't checked. fileAssetName is the asset of the runtime the file was
// downloaded for, which a file of a single checksum gives.
func (c *Controller) getChecksumsFromChecksumFile(pkg *config.Package, assetNames map[string]struct{}, checksumID, fileAssetName, checksumFile string) ([]*checksum.Checksum, error) {
	pkgInfo := pkg.PackageInfo
	algorithm := pkgInfo.Checksum.GetAlgorithm()
	m, s, err := checksum.ParseChecksumFile(checksumFile, pkgInfo.Checksum)
	if err != nil {
		return nil, fmt.Errorf("parse a checksum file: %w", err)
	}
	if s != "" {
		if err := checksum.ValidateChecksum(s, algorithm); err != nil {
			return nil, fmt.Errorf("validate a checksum in the checksum file: %w", slogerr.With(err, "asset_name", fileAssetName))
		}
		return []*checksum.Checksum{
			{
				ID:        checksumID,
				Checksum:  s,
				Algorithm: algorithm,
			},
		}, nil
	}
	// Each asset is looked up the way installing one does, so the checksum is recorded
	// under the asset aqua will then ask for: an asset named by a path is one entry of
	// the file, whether the file wrote that path or only the file name.
	arr := make([]*checksum.Checksum, 0, len(assetNames))
	for assetName := range assetNames {
		chksum, ok := checksum.FindChecksum(m, assetName)
		if !ok {
			continue
		}
		if err := checksum.ValidateChecksum(chksum, algorithm); err != nil {
			return nil, fmt.Errorf("validate a checksum in the checksum file: %w", slogerr.With(err, "asset_name", assetName))
		}
		checksumID, err := pkg.ChecksumIDFromAsset(assetName)
		if err != nil {
			return nil, fmt.Errorf("get a checksum id from asset: %w", err)
		}
		arr = append(arr, &checksum.Checksum{
			ID:        checksumID,
			Checksum:  chksum,
			Algorithm: algorithm,
		})
	}
	return arr, nil
}

func (c *Controller) updatePackageByRuntime(ctx context.Context, logger *slog.Logger, checksums *checksum.Checksums, pkg *config.Package, checksumFiles map[string]struct{}, rt *runtime.Runtime, assetNames map[string]struct{}, releaseAssets domain.ReleaseAssets) error {
	checksumID, err := pkg.ChecksumID(rt)
	if err != nil {
		return fmt.Errorf("get a checksum id: %w", err)
	}

	if a := checksums.Get(checksumID); a != nil {
		return nil
	}

	cs, err := c.getChecksums(ctx, logger, pkg, checksumFiles, rt, assetNames, checksumID, releaseAssets)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if a := checksums.Get(c.ID); a != nil {
			continue
		}
		checksums.Set(c.ID, c)
	}
	return nil
}

func (c *Controller) dlAssetAndGetChecksum(ctx context.Context, logger *slog.Logger, pkg *config.Package, rt *runtime.Runtime, releaseAssets domain.ReleaseAssets) (*checksum.Checksum, error) {
	attrs := slogerr.NewAttrs(1)
	checksumID, err := pkg.ChecksumID(rt)
	if err != nil {
		return nil, fmt.Errorf("get a checksum id: %w", err)
	}
	assetName, err := pkg.RenderAsset(rt)
	if err != nil {
		return nil, fmt.Errorf("get an asset name: %w", err)
	}
	logger = attrs.Add(logger, "asset_name", assetName)

	// Try to get the digest from pre-fetched release assets.
	if releaseAssets != nil {
		if digest := releaseAssets.GetDigest(assetName); digest != nil {
			logger.Debug("got digest from GitHub API",
				"checksum_id", checksumID,
				"checksum", digest.Digest)
			return &checksum.Checksum{
				ID:        checksumID,
				Checksum:  digest.Digest,
				Algorithm: digest.Algorithm,
			}, nil
		}
	}

	logger.Info("downloading an asset to calculate the checksum")
	f, err := download.ConvertPackageToFile(pkg, assetName, rt)
	if err != nil {
		return nil, attrs.With(err) //nolint:wrapcheck
	}
	file, _, err := c.downloader.ReadCloser(ctx, logger, f)
	if err != nil {
		return nil, fmt.Errorf("download an asset: %w", attrs.With(err))
	}
	defer file.Close()
	algorithm := "sha256"
	chk, err := checksum.CalculateReader(file, algorithm)
	if err != nil {
		return nil, fmt.Errorf("calculate an asset: %w", slogerr.With(attrs.With(err), "algorithm", algorithm))
	}
	return &checksum.Checksum{
		ID:        checksumID,
		Checksum:  chk,
		Algorithm: algorithm,
	}, nil
}
