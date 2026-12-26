package download

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/github"
)

type GitHubContentFileDownloader struct {
	github GitHubContentAPI
	http   HTTPDownloader
}

type GitHubContentAPI interface {
	DownloadContents(ctx context.Context, owner, repo, filepath string, opts *github.RepositoryContentGetOptions) (io.ReadCloser, *github.Response, error)
}

func NewGitHubContentFileDownloader(gh GitHubContentAPI, httpDL HTTPDownloader) *GitHubContentFileDownloader {
	return &GitHubContentFileDownloader{
		github: gh,
		http:   httpDL,
	}
}

// DownloadGitHubContentFile downloads a file in a GitHub repository.
// If reading the body fails mid-way, the file is downloaded again (see retryReader).
func (dl *GitHubContentFileDownloader) DownloadGitHubContentFile(ctx context.Context, logger *slog.Logger, param *domain.GitHubContentFileParam) (*domain.GitHubContentFile, error) {
	file, err := dl.downloadGitHubContentFile(ctx, param)
	if err != nil || file.ReadCloser == nil {
		return file, err
	}
	retryLogger := logger.With(
		"repo", param.RepoOwner+"/"+param.RepoName,
		"version", param.Ref,
		"file", param.Path,
	)
	file.ReadCloser = withRetry(ctx, retryLogger, file.ReadCloser, func(ctx context.Context) (io.ReadCloser, error) {
		file, err := dl.downloadGitHubContentFile(ctx, param)
		if err != nil {
			return nil, err
		}
		if file.ReadCloser == nil {
			return io.NopCloser(strings.NewReader(file.String)), nil
		}
		return file.ReadCloser, nil
	})
	return file, nil
}

func (dl *GitHubContentFileDownloader) downloadGitHubContentFile(ctx context.Context, param *domain.GitHubContentFileParam) (*domain.GitHubContentFile, error) {
	if !param.Private {
		// https://github.com/aquaproj/aqua/issues/391
		body, _, err := dl.http.Download(ctx, rawGitHubContentURL(param))
		if err == nil {
			return &domain.GitHubContentFile{
				ReadCloser: body,
			}, nil
		}
		if param.Public && errors.Is(err, errNotFound) {
			return nil, fmt.Errorf("download a file from raw.githubusercontent.com: %w", domain.ErrGitHubContentNotFound)
		}
	}

	file, resp, err := dl.github.DownloadContents(ctx, param.RepoOwner, param.RepoName, param.Path, &github.RepositoryContentGetOptions{
		Ref: param.Ref,
	})
	if err != nil {
		return nil, fmt.Errorf("get a file by Get GitHub Content API: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		file.Close()
		return nil, fmt.Errorf("get a file by Get GitHub Content API: status code %d", resp.StatusCode)
	}
	return &domain.GitHubContentFile{
		ReadCloser: file,
	}, nil
}

// rawGitHubContentURL returns the URL of a file on raw.githubusercontent.com.
// Each segment of the fields is escaped, so a field can't change the structure of the URL,
// for instance by starting the query with '?'.
func rawGitHubContentURL(param *domain.GitHubContentFileParam) string {
	return "https://raw.githubusercontent.com/" + strings.Join([]string{
		escapePathSegments(param.RepoOwner),
		escapePathSegments(param.RepoName),
		escapePathSegments(param.Ref),
		escapePathSegments(param.Path),
	}, "/")
}

// escapePathSegments escapes each '/' separated segment of p as a URL path segment.
// '/' is kept, so a ref or a path with directories maps to the same URL as before.
func escapePathSegments(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}
