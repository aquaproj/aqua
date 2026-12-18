package domain

import (
	"context"
	"log/slog"
	"sync/atomic"
)

type MockGitHubContentFileDownloader struct {
	File *GitHubContentFile
	Err  error
	// Calls is the number of calls of DownloadGitHubContentFile.
	Calls atomic.Int32
}

func (m *MockGitHubContentFileDownloader) DownloadGitHubContentFile(ctx context.Context, logger *slog.Logger, param *GitHubContentFileParam) (*GitHubContentFile, error) {
	m.Calls.Add(1)
	return m.File, m.Err
}
