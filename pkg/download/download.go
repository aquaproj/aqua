package download

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

type File struct {
	Type      string
	RepoOwner string
	RepoName  string
	// Host is the instance the release is on, for the types that are on one. It is
	// empty for every other type, whose host is github.com or is part of URL.
	Host    string
	Version string
	Asset   string
	URL     string
	Path    string
	Private bool
}

type Downloader struct {
	github    GitHub
	http      HTTPDownloader
	ghContent domain.GitHubContentFileDownloader
	ghRelease domain.GitHubReleaseDownloader
}

func NewDownloader(gh GitHub, httpDownloader HTTPDownloader) *Downloader {
	return &Downloader{
		github:    gh,
		http:      httpDownloader,
		ghContent: NewGitHubContentFileDownloader(gh, httpDownloader),
		ghRelease: NewGitHubReleaseDownloader(gh, httpDownloader),
	}
}

type ClientAPI interface {
	ReadCloser(ctx context.Context, logger *slog.Logger, file *File) (io.ReadCloser, int64, error)
}

// ReadCloser downloads a file and returns its body.
// If reading the body fails mid-way, the file is downloaded again (see retryReader).
func (dl *Downloader) ReadCloser(ctx context.Context, logger *slog.Logger, file *File) (io.ReadCloser, int64, error) {
	rc, length, err := dl.readCloser(ctx, logger, file)
	if err != nil {
		return rc, length, err
	}
	if file.Type == config.PkgInfoTypeGitHubContent {
		// DownloadGitHubContentFile retries the body itself.
		return rc, length, nil
	}
	return withRetry(ctx, logger.With(fileLogAttrs(file)...), rc, func(ctx context.Context) (io.ReadCloser, error) {
		rc, _, err := dl.readCloser(ctx, logger, file)
		if err != nil {
			if rc != nil {
				rc.Close()
			}
			return nil, err
		}
		return rc, nil
	}), length, nil
}

func (dl *Downloader) readCloser(ctx context.Context, logger *slog.Logger, file *File) (io.ReadCloser, int64, error) {
	if registry.OnInstanceType(file.Type) {
		u, err := forgeReleaseURL(file.Type, file.Host, file.RepoOwner, file.RepoName, file.Version, file.Asset)
		if err != nil {
			return nil, 0, fmt.Errorf("build the download URL: %w", err)
		}
		return dl.downloadURL(ctx, u)
	}
	switch file.Type {
	case config.PkgInfoTypeGitHubRelease:
		return dl.ghRelease.DownloadGitHubRelease(ctx, logger, &domain.DownloadGitHubReleaseParam{ //nolint:wrapcheck
			RepoOwner: file.RepoOwner,
			RepoName:  file.RepoName,
			Version:   file.Version,
			Asset:     file.Asset,
			Private:   file.Private,
		})
	case config.PkgInfoTypeGitHubContent:
		file, err := dl.ghContent.DownloadGitHubContentFile(ctx, logger, &domain.GitHubContentFileParam{
			RepoOwner: file.RepoOwner,
			RepoName:  file.RepoName,
			Ref:       file.Version,
			Path:      file.Path,
			Private:   file.Private,
		})
		if err != nil {
			return nil, 0, fmt.Errorf("download a package from GitHub Content: %w", err)
		}
		if file.ReadCloser != nil {
			return file.ReadCloser, 0, nil
		}
		return io.NopCloser(strings.NewReader(file.String)), 0, nil
	case config.PkgInfoTypeGitHubArchive:
		return dl.getReadCloserFromGitHubArchive(ctx, file)
	case config.PkgInfoTypeHTTP:
		return dl.downloadURL(ctx, file.URL)
	default:
		return nil, 0, slogerr.With(errInvalidPackageType, //nolint:wrapcheck
			"file_type", file.Type)
	}
}

// downloadURL fetches a package from a URL, which is what both the types that name
// one where it is are read through.
func (dl *Downloader) downloadURL(ctx context.Context, u string) (io.ReadCloser, int64, error) {
	rc, code, err := dl.http.Download(ctx, u)
	if err != nil {
		return rc, code, fmt.Errorf("download a package: %w", slogerr.With(err,
			"download_url", u))
	}
	return rc, code, nil
}
