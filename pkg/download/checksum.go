package download

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/github"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

var errUnknownChecksumFileType = errors.New("unknown checksum type")

type ChecksumDownloaderImpl struct {
	github    GitHub
	runtime   *runtime.Runtime
	http      HTTPDownloader
	ghRelease *GitHubReleaseDownloader
}

type GitHub interface {
	GetArchiveLink(ctx context.Context, owner, repo string, archiveformat github.ArchiveFormat, opts *github.RepositoryContentGetOptions, maxRedirects int) (*url.URL, *github.Response, error)
	GetReleaseByTag(ctx context.Context, owner, repoName, version string) (*github.RepositoryRelease, *github.Response, error)
	DownloadContents(ctx context.Context, owner, repo, filepath string, opts *github.RepositoryContentGetOptions) (io.ReadCloser, *github.Response, error)
	DownloadReleaseAsset(ctx context.Context, owner, repoName string, assetID int64, httpClient *http.Client) (io.ReadCloser, string, error)
}

func NewChecksumDownloader(gh GitHub, rt *runtime.Runtime, httpDownloader HTTPDownloader) *ChecksumDownloaderImpl {
	return &ChecksumDownloaderImpl{
		github:    gh,
		runtime:   rt,
		http:      httpDownloader,
		ghRelease: NewGitHubReleaseDownloader(gh, httpDownloader),
	}
}

type ChecksumDownloader interface {
	DownloadChecksum(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, pkg *config.Package) (io.ReadCloser, int64, error)
	// GetReleaseAssets retrieves all asset digests from a GitHub Release.
	GetReleaseAssets(ctx context.Context, logger *slog.Logger, pkg *config.Package) (domain.ReleaseAssets, error)
}

// DownloadChecksum downloads a package's checksum file and returns its body.
// If reading the body fails mid-way, the file is downloaded again (see retryReader).
func (dl *ChecksumDownloaderImpl) DownloadChecksum(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, pkg *config.Package) (io.ReadCloser, int64, error) {
	rc, length, err := dl.downloadChecksum(ctx, logger, rt, pkg)
	if err != nil {
		return rc, length, err
	}
	return withRetry(ctx, logger.With(checksumLogAttrs(rt, pkg)...), rc, func(ctx context.Context) (io.ReadCloser, error) {
		rc, _, err := dl.downloadChecksum(ctx, logger, rt, pkg)
		if err != nil {
			if rc != nil {
				rc.Close()
			}
			return nil, err
		}
		return rc, nil
	}), length, nil
}

// checksumLogAttrs returns what to log about a checksum file being downloaded.
func checksumLogAttrs(rt *runtime.Runtime, pkg *config.Package) []any {
	pkgInfo := pkg.PackageInfo
	file := &File{
		Type:      pkgInfo.Checksum.Type,
		RepoOwner: pkgInfo.RepoOwner,
		RepoName:  pkgInfo.RepoName,
		Version:   pkg.Package.Version,
	}
	if registry.OnInstanceType(pkgInfo.Checksum.Type) {
		file.Host = pkgInfo.GetHost()
	}
	// The download has already rendered these, so they don't fail here.
	if pkgInfo.Checksum.Type == config.PkgInfoTypeHTTP {
		u, _ := pkg.RenderChecksumURL(rt)
		file.URL = u
	} else {
		asset, _ := pkg.RenderChecksumFileName(rt)
		file.Asset = asset
	}
	return fileLogAttrs(file)
}

// GetReleaseAssets retrieves all asset digests from a GitHub Release.
// This only works for github_release type packages.
// Returns nil without error if the digest is not available.
func (dl *ChecksumDownloaderImpl) GetReleaseAssets(ctx context.Context, logger *slog.Logger, pkg *config.Package) (domain.ReleaseAssets, error) {
	pkgInfo := pkg.PackageInfo
	if pkgInfo.Type != config.PkgInfoTypeGitHubRelease {
		return nil, nil //nolint:nilnil
	}
	return dl.ghRelease.GetReleaseAssets(ctx, logger, pkgInfo.RepoOwner, pkgInfo.RepoName, pkg.Package.Version)
}

func (dl *ChecksumDownloaderImpl) downloadChecksum(ctx context.Context, logger *slog.Logger, rt *runtime.Runtime, pkg *config.Package) (io.ReadCloser, int64, error) {
	pkgInfo := pkg.PackageInfo
	if registry.OnInstanceType(pkg.PackageInfo.Checksum.Type) {
		return dl.downloadForgeChecksum(ctx, rt, pkg)
	}
	switch pkg.PackageInfo.Checksum.Type {
	case config.PkgInfoTypeGitHubRelease:
		asset, err := pkg.RenderChecksumFileName(rt)
		if err != nil {
			return nil, 0, fmt.Errorf("render a checksum file name: %w", err)
		}
		return dl.ghRelease.DownloadGitHubRelease(ctx, logger, &domain.DownloadGitHubReleaseParam{
			RepoOwner: pkgInfo.RepoOwner,
			RepoName:  pkgInfo.RepoName,
			Version:   pkg.Package.Version,
			Asset:     asset,
		})
	case config.PkgInfoTypeHTTP:
		u, err := pkg.RenderChecksumURL(rt)
		if err != nil {
			return nil, 0, fmt.Errorf("render a checksum file name: %w", err)
		}
		rc, code, err := dl.http.Download(ctx, u)
		if err != nil {
			return rc, code, fmt.Errorf("download a checksum file: %w", slogerr.With(err,
				"download_url", u))
		}
		return rc, code, nil
	default:
		return nil, 0, slogerr.With(errUnknownChecksumFileType, //nolint:wrapcheck
			"package_type", pkgInfo.Type)
	}
}

// downloadForgeChecksum fetches the checksum file published beside the asset in the same
// release on a forge instance.
//
// The type it builds the URL from is the checksum file's own, which is what the caller
// switched on. Validation holds the two to be the same, and honouring the one that was
// asked about is what stays right if a file is ever read some other way.
func (dl *ChecksumDownloaderImpl) downloadForgeChecksum(ctx context.Context, rt *runtime.Runtime, pkg *config.Package) (io.ReadCloser, int64, error) {
	pkgInfo := pkg.PackageInfo
	asset, err := pkg.RenderChecksumFileName(rt)
	if err != nil {
		return nil, 0, fmt.Errorf("render a checksum file name: %w", err)
	}
	u, err := forgeReleaseURL(pkgInfo.Checksum.Type, pkgInfo.GetHost(), pkgInfo.RepoOwner, pkgInfo.RepoName, pkg.Package.Version, asset)
	if err != nil {
		return nil, 0, fmt.Errorf("build the URL of the checksum file: %w", err)
	}
	rc, code, err := dl.http.Download(ctx, u)
	if err != nil {
		return rc, code, fmt.Errorf("download a checksum file: %w", slogerr.With(err,
			"download_url", u))
	}
	return rc, code, nil
}
