package download

import (
	"context"
	"fmt"
	"io"

	"github.com/aquaproj/aqua/v2/pkg/github"
)

func (dl *Downloader) getReadCloserFromGitHubArchive(ctx context.Context, file *File) (io.ReadCloser, int64, error) {
	rc, length, err := dl.http.Download(ctx, fmt.Sprintf("https://github.com/%s/%s/archive/refs/tags/%s.tar.gz", file.RepoOwner, file.RepoName, file.Version))
	if err == nil {
		return rc, length, nil
	}
	if rc != nil {
		rc.Close()
	}
	// e.g. https://github.com/anqiansong/github-compare/archive/3972625c74bf6a5da00beb0e17e30e3e8d0c0950.zip
	rc, length, err = dl.http.Download(ctx, fmt.Sprintf("https://github.com/%s/%s/archive/%s.tar.gz", file.RepoOwner, file.RepoName, file.Version))
	if err == nil {
		return rc, length, nil
	}
	if rc != nil {
		rc.Close()
	}
	u, _, err := dl.github.GetArchiveLink(ctx, file.RepoOwner, file.RepoName, github.Tarball, &github.RepositoryContentGetOptions{
		Ref: file.Version,
	}, 2) //nolint:mnd
	if err != nil {
		return nil, 0, fmt.Errorf("git an archive link with GitHub API: %w", err)
	}
	return dl.http.Download(ctx, u.String()) //nolint:wrapcheck
}
