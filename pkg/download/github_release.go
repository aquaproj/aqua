package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/github"
	"github.com/suzuki-shunsuke/go-retryablehttp"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

type GitHubReleaseDownloader struct {
	github GitHubReleaseAPI
	http   HTTPDownloader
	// redirectClient downloads an asset from the URL the GitHub API redirects to.
	redirectClient *http.Client
}

type GitHubReleaseAPI interface {
	GetReleaseByTag(ctx context.Context, owner, repoName, version string) (*github.RepositoryRelease, *github.Response, error)
	DownloadReleaseAsset(ctx context.Context, owner, repoName string, assetID int64, httpClient *http.Client) (io.ReadCloser, string, error)
}

func NewGitHubReleaseDownloader(gh GitHubReleaseAPI, httpDL HTTPDownloader) *GitHubReleaseDownloader {
	return &GitHubReleaseDownloader{
		github:         gh,
		http:           httpDL,
		redirectClient: newRedirectClient(),
	}
}

// newRedirectClient returns the client that downloads an asset from the URL the
// GitHub API redirects to. It retries connection failures, 5xx and 429 like the
// other requests, and sends no GitHub token, like http.DefaultClient.
//
// It logs nothing. The URL is pre-signed, and go-retryablehttp logs the whole URL,
// query included, before every request with its default logger.
func newRedirectClient() *http.Client {
	c := retryablehttp.NewClient()
	c.HTTPClient = http.DefaultClient
	c.Logger = nil
	return c.StandardClient()
}

func (dl *GitHubReleaseDownloader) DownloadGitHubRelease(ctx context.Context, logger *slog.Logger, param *domain.DownloadGitHubReleaseParam) (io.ReadCloser, int64, error) {
	if !param.Private {
		// I have tested if downloading assets from public repository's GitHub Releases anonymously is rate limited.
		// As a result of test, it seems not to be limited.
		// So at first aqua tries to download assets without GitHub API.
		// And if it failed, aqua tries again with GitHub API.
		// It avoids the rate limit of the access token.
		// Each value is escaped by segment, so that a value can't change where the
		// path ends (a '?' or '#') or which repository the URL points at.
		b, length, err := dl.http.Download(ctx, fmt.Sprintf(
			"https://github.com/%s/%s/releases/download/%s/%s",
			escapePath(param.RepoOwner), escapePath(param.RepoName), escapePath(param.Version), escapePath(param.Asset),
		))
		if err == nil {
			return b, length, nil
		}
		slogerr.WithError(logger, err).Debug("failed to download an asset from GitHub Release without GitHub API. Try again with GitHub API",
			"repo_owner", param.RepoOwner,
			"repo_name", param.RepoName,
			"asset_version", param.Version,
			"asset_name", param.Asset)
	}

	release, _, err := dl.github.GetReleaseByTag(ctx, param.RepoOwner, param.RepoName, param.Version)
	if err != nil {
		return nil, 0, fmt.Errorf("get the GitHub Release by Tag: %w", err)
	}
	assetID, err := getAssetIDFromAssets(release.Assets, param.Asset)
	if err != nil {
		return nil, 0, err
	}
	body, redirectURL, err := dl.github.DownloadReleaseAsset(ctx, param.RepoOwner, param.RepoName, assetID, dl.redirectClient)
	if err != nil {
		return nil, 0, fmt.Errorf("download the release asset (asset id: %d): %w", assetID, err)
	}
	if body != nil {
		// DownloadReleaseAsset doesn't return a http.Response, so the content length is zero.
		return body, 0, nil
	}
	b, length, err := dl.http.Download(ctx, redirectURL)
	if err != nil {
		return nil, 0, fmt.Errorf("download asset from redirect URL: %w", err)
	}
	return b, length, nil
}

func getAssetIDFromAssets(assets []*github.ReleaseAsset, assetName string) (int64, error) {
	for _, asset := range assets {
		if asset.GetName() == assetName {
			return asset.GetID(), nil
		}
	}
	return 0, fmt.Errorf("the asset isn't found: %s", assetName)
}

// releaseAssetsImpl implements domain.ReleaseAssets
type releaseAssetsImpl struct {
	assets map[string]*domain.AssetDigest // assetName -> digest
}

func (r *releaseAssetsImpl) GetDigest(assetName string) *domain.AssetDigest {
	return r.assets[assetName]
}

// GetReleaseAssets retrieves all asset digests from a GitHub Release.
// Returns nil without error if the release has no digest-enabled assets.
// Any error from the GitHub API (including 404 Not Found) is returned to the caller.
func (dl *GitHubReleaseDownloader) GetReleaseAssets(ctx context.Context, logger *slog.Logger, owner, repo, version string) (domain.ReleaseAssets, error) {
	release, _, err := dl.github.GetReleaseByTag(ctx, owner, repo, version)
	if err != nil {
		return nil, fmt.Errorf("get the GitHub Release by Tag: %w", err)
	}
	assets := make(map[string]*domain.AssetDigest, len(release.Assets))
	for _, asset := range release.Assets {
		name := asset.GetName()
		digest := asset.GetDigest()
		if digest == "" {
			continue
		}
		if parsed := parseDigest(logger, digest); parsed != nil {
			assets[name] = parsed
		}
	}
	if len(assets) == 0 {
		return nil, nil //nolint:nilnil
	}
	return &releaseAssetsImpl{assets: assets}, nil
}

// parseDigest parses a digest string in the format "algorithm:hex".
// Currently only sha256 is supported.
// Returns nil if the format is unsupported.
func parseDigest(logger *slog.Logger, digest string) *domain.AssetDigest {
	algorithm, digestHex, found := strings.Cut(digest, ":")
	if !found {
		logger.Debug("unsupported digest format", "digest", digest)
		return nil
	}
	if algorithm != "sha256" {
		logger.Debug("unsupported digest algorithm", "algorithm", algorithm)
		return nil
	}
	if len(digestHex) != sha256.Size*2 {
		logger.Debug("invalid sha256 digest length", "length", len(digestHex))
		return nil
	}
	if _, err := hex.DecodeString(digestHex); err != nil {
		logger.Debug("invalid sha256 digest hex", "error", err)
		return nil
	}
	return &domain.AssetDigest{
		Digest:    strings.ToUpper(digestHex),
		Algorithm: algorithm,
	}
}
