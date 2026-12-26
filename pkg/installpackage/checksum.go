package installpackage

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
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// hasChecksumSignatureVerification returns true if the checksum has signature verification configured
// (Cosign, Minisign, or GitHubArtifactAttestations).
func hasChecksumSignatureVerification(chksum *registry.Checksum) bool {
	if chksum == nil {
		return false
	}
	return chksum.GetCosign() != nil || chksum.GetMinisign() != nil || chksum.GetGitHubArtifactAttestations() != nil
}

func (is *Installer) newChecksumVerifiers(pkg *config.Package, assetName string) []FileVerifier {
	pkgInfo := pkg.PackageInfo
	return []FileVerifier{
		&gitHubArtifactAttestationsVerifier{
			disabled:    is.gaaDisabled,
			gaa:         pkgInfo.Checksum.GetGitHubArtifactAttestations(),
			pkg:         pkg,
			ghInstaller: is.ghInstaller,
			ghVerifier:  is.ghVerifier,
		},
		&cosignVerifier{
			disabled:  is.cosignDisabled,
			cosign:    pkgInfo.Checksum.GetCosign(),
			pkg:       pkg,
			installer: is.cosignInstaller,
			verifier:  is.cosign,
			runtime:   is.runtime,
			asset:     assetName,
		},
		&minisignVerifier{
			pkg:         pkg,
			minisign:    pkgInfo.Checksum.GetMinisign(),
			installer:   is.minisignInstaller,
			verifier:    is.minisignVerifier,
			runtime:     is.runtime,
			realRuntime: is.realRuntime,
			asset:       assetName,
		},
	}
}

func (is *Installer) filterVerifiers(logger *slog.Logger, verifiers []FileVerifier) ([]FileVerifier, error) {
	arr := make([]FileVerifier, 0, len(verifiers))
	for _, verifier := range verifiers {
		a, err := verifier.Enabled(logger)
		if err != nil {
			return nil, fmt.Errorf("check if the verifier is enabled: %w", err)
		}
		if !a {
			continue
		}
		arr = append(arr, verifier)
	}
	return arr, nil
}

// dlAndExtractChecksum downloads the checksum file, verifies its signatures and
// returns the asset's checksum in it, with the kinds verified.
func (is *Installer) dlAndExtractChecksum(ctx context.Context, logger *slog.Logger, pkg *config.Package, assetName string) (string, []string, error) {
	file, _, err := is.checksumDownloader.DownloadChecksum(ctx, logger, is.runtime, pkg)
	if err != nil {
		return "", nil, fmt.Errorf("download a checksum file: %w", err)
	}
	defer file.Close()

	b, err := io.ReadAll(file)
	if err != nil {
		return "", nil, fmt.Errorf("read a checksum file: %w", err)
	}

	kinds, err := is.VerifyChecksumFileContent(ctx, logger, pkg, assetName, b)
	if err != nil {
		return "", nil, fmt.Errorf("verify the checksum file: %w", err)
	}

	chk, err := checksum.GetChecksumOfVersion(logger, assetName, string(b), pkg.PackageInfo.Checksum, checksum.PackageVersion(pkg.Package))
	if err != nil {
		return "", nil, err //nolint:wrapcheck
	}
	return chk, kinds, nil
}

// VerifyChecksumFileContent verifies the signatures over a checksum file and returns
// the kinds verified, e.g. "checksum.cosign".
func (is *Installer) VerifyChecksumFileContent(ctx context.Context, logger *slog.Logger, pkg *config.Package, assetName string, content []byte) ([]string, error) {
	verifiers, err := is.filterVerifiers(logger, is.newChecksumVerifiers(pkg, assetName))
	if err != nil {
		return nil, fmt.Errorf("filter verifiers: %w", err)
	}
	if err := is.verifyChecksumFile(ctx, logger, content, verifiers); err != nil {
		return nil, err
	}
	return checksumFileKinds(verifiers), nil
}

// checksumFileKinds names the kinds of the checksum file's verifiers as
// aqua-checksums.json records them: "checksum." and the kind, which tells them apart
// from the same kind of signature over the asset.
func checksumFileKinds(verifiers []FileVerifier) []string {
	if len(verifiers) == 0 {
		return nil
	}
	kinds := make([]string, len(verifiers))
	for i, verifier := range verifiers {
		kinds[i] = "checksum." + verifier.Kind()
	}
	return kinds
}

func (is *Installer) verifyChecksumFile(ctx context.Context, logger *slog.Logger, b []byte, verifiers []FileVerifier) error {
	if len(verifiers) == 0 {
		return nil
	}
	f, err := os.CreateTemp("", "")
	if err != nil {
		return fmt.Errorf("create a temporary file: %w", err)
	}
	tempFilePath := f.Name()
	// Close before removing: deferred calls run in reverse order, and Windows
	// refuses to remove a file that is still open.
	defer func() {
		if err := f.Close(); err != nil {
			slogerr.WithError(logger, err).Warn("close a temporary file")
		}
		if err := os.Remove(tempFilePath); err != nil {
			slogerr.WithError(logger, err).Warn("remove a temporary file")
		}
	}()
	if _, err := f.Write(b); err != nil {
		return fmt.Errorf("write a checksum to a temporary file: %w", err)
	}
	for _, verifier := range verifiers {
		if err := verifier.Verify(ctx, logger, tempFilePath); err != nil {
			return fmt.Errorf("verify the checksum file: %w", err)
		}
	}
	return nil
}

type ParamVerifyChecksum struct {
	ChecksumID      string
	Checksum        *checksum.Checksum
	Checksums       *checksum.Checksums
	Pkg             *config.Package
	AssetName       string
	TempFilePath    string
	SkipSetChecksum bool
	// Verified is the kinds of signature verification the asset passed. A checksum
	// newly recorded from this asset records them.
	Verified []string
}

func (is *Installer) verifyChecksumWrap(ctx context.Context, logger *slog.Logger, param *DownloadParam, bodyFile *download.DownloadedFile, verified []string) error {
	if param.Checksum == nil && param.Checksums == nil {
		return nil
	}
	ppkg := param.Package
	tempFilePath, err := bodyFile.Path()
	if err != nil {
		return fmt.Errorf("get a temporary file path: %w", err)
	}
	paramVerifyChecksum := &ParamVerifyChecksum{
		Checksum:        param.Checksum,
		Checksums:       param.Checksums,
		Pkg:             ppkg,
		AssetName:       param.Asset,
		TempFilePath:    tempFilePath,
		SkipSetChecksum: true,
		Verified:        verified,
	}

	if param.Checksum == nil {
		paramVerifyChecksum.SkipSetChecksum = false
		cid, err := ppkg.ChecksumID(is.runtime)
		if err != nil {
			return err //nolint:wrapcheck
		}
		paramVerifyChecksum.ChecksumID = cid
		// Even if SLSA Provenance is enabled checksum verification is run
		paramVerifyChecksum.Checksum = param.Checksums.Get(cid)
		if paramVerifyChecksum.Checksum == nil && param.RequireChecksum {
			return slogerr.With(errChecksumIsRequired, //nolint:wrapcheck
				"doc", "https://aquaproj.github.io/docs/reference/codes/001")
		}
	}

	if err := is.verifyChecksum(ctx, logger, paramVerifyChecksum); err != nil {
		return err
	}
	return nil
}

// getChecksumFromSource retrieves the checksum from GitHub API or checksum file.
// It tries GitHub API first if no signature verification is configured, then falls back to checksum file.
func (is *Installer) getChecksumFromSource(ctx context.Context, logger *slog.Logger, pkg *config.Package, assetName, checksumID string) (*checksum.Checksum, error) {
	pkgInfo := pkg.PackageInfo
	hasSignatureVerification := hasChecksumSignatureVerification(pkgInfo.Checksum)

	// If no signature verification and it's a github_release type, try GitHub API first
	if !hasSignatureVerification && pkgInfo.Type == config.PkgInfoTypeGitHubRelease {
		releaseAssets, err := is.checksumDownloader.GetReleaseAssets(ctx, logger, pkg)
		if err != nil {
			slogerr.WithError(logger, err).Debug("failed to get release assets from GitHub API")
		} else if releaseAssets != nil {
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
	}

	// Fall back to checksum file download
	logger.Info("downloading a checksum file")
	// For github_content, use the base name
	dlAssetName := assetName
	if dlAssetName != "" {
		dlAssetName = filepath.Base(dlAssetName)
	}
	c, kinds, err := is.dlAndExtractChecksum(ctx, logger, pkg, dlAssetName)
	if err != nil {
		if errors.Is(err, checksum.ErrNoChecksumInJSON) {
			// A JSON checksum file may list only some versions, typically the
			// latest. The asset's checksum is then calculated, as it would be with
			// no checksum file.
			logger.Debug("the JSON checksum file doesn't list the asset for the version", "asset_name", dlAssetName)
			return nil, nil //nolint:nilnil
		}
		return nil, slogerr.With(err, "asset_name", dlAssetName) //nolint:wrapcheck
	}
	return &checksum.Checksum{
		ID:        checksumID,
		Checksum:  c,
		Algorithm: pkgInfo.Checksum.GetAlgorithm(),
		Verified:  kinds,
	}, nil
}

func (is *Installer) verifyChecksum(ctx context.Context, logger *slog.Logger, param *ParamVerifyChecksum) error {
	pkg := param.Pkg
	pkgInfo := pkg.PackageInfo
	checksums := param.Checksums
	chksum := param.Checksum
	checksumID := param.ChecksumID
	tempFilePath := param.TempFilePath
	// A checksum already recorded keeps what it records. Only a checksum recorded
	// here, from this asset, can say which signatures this asset passed.
	recorded := chksum != nil

	// A checksum taken from its source is recorded only once the asset matches it below,
	// so a checksum the asset doesn't match isn't left in aqua-checksums.json.
	if chksum == nil && pkgInfo.Checksum.GetEnabled() {
		var err error
		chksum, err = is.getChecksumFromSource(ctx, logger, pkg, param.AssetName, checksumID)
		if err != nil {
			return err
		}
	}

	algorithm := "sha256"
	if chksum != nil {
		algorithm = chksum.Algorithm
	}
	calculatedSum, err := is.checksumCalculator.Calculate(tempFilePath, algorithm)
	if err != nil {
		return fmt.Errorf("calculate a checksum of downloaded file: %w", slogerr.With(err,
			"temp_file", tempFilePath))
	}

	if chksum != nil && !strings.EqualFold(calculatedSum, chksum.Checksum) {
		return slogerr.With(errInvalidChecksum, //nolint:wrapcheck
			"actual_checksum", strings.ToUpper(calculatedSum),
			"expected_checksum", strings.ToUpper(chksum.Checksum))
	}

	if chksum == nil {
		logger.Debug("set a calculated checksum",
			"checksum_id", checksumID,
			"checksum", calculatedSum)
		// The checksum calculated is recorded with the algorithm it was calculated
		// with. A JSON checksum file that doesn't list the asset leaves the checksum
		// configuration enabled, whose algorithm may be another.
		chksum = &checksum.Checksum{
			ID:        checksumID,
			Checksum:  calculatedSum,
			Algorithm: algorithm,
		}
	}
	if !param.SkipSetChecksum {
		recordChecksum(checksums, checksumID, chksum, recorded, param.Verified)
	}
	return nil
}

// recordChecksum records the checksum the asset matched.
//
// It is recorded only once the asset matches it: the signatures were verified
// against this asset, so recording them for a checksum the asset doesn't have would
// vouch for something else. A checksum that was already recorded keeps what it
// records.
//
// verified is what the asset passed. A checksum taken from a signed checksum file
// already carries the checksum file's kinds, and records both.
func recordChecksum(checksums *checksum.Checksums, checksumID string, chksum *checksum.Checksum, recorded bool, verified []string) {
	if !recorded {
		chksum.Verified = slices.Concat(verified, chksum.Verified)
	}
	checksums.Set(checksumID, chksum)
}
