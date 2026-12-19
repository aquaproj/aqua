package download

import (
	"log/slog"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/google/go-cmp/cmp"
)

func TestGitHubReleaseDownloader_escapeURL(t *testing.T) {
	t.Parallel()
	data := []struct {
		title   string
		version string
		asset   string
		wantURL string
	}{
		{
			title:   "normal",
			version: "v2.40.0",
			asset:   "gh_2.40.0_linux_amd64.tar.gz",
			wantURL: "https://github.com/cli/cli/releases/download/v2.40.0/gh_2.40.0_linux_amd64.tar.gz",
		},
		{
			title:   "a version with a slash, @ and +",
			version: "@biomejs/biome@1.9.4+x",
			asset:   "biome-linux-x64",
			wantURL: "https://github.com/cli/cli/releases/download/@biomejs/biome@1.9.4+x/biome-linux-x64",
		},
		{
			title:   "a version with a query",
			version: "v1?x=",
			asset:   "gh.tar.gz",
			wantURL: "https://github.com/cli/cli/releases/download/v1%3Fx=/gh.tar.gz",
		},
		{
			title:   "a version with a fragment and a percent",
			version: "v1#%2e",
			asset:   "gh.tar.gz",
			wantURL: "https://github.com/cli/cli/releases/download/v1%23%252e/gh.tar.gz",
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			httpDL := &fakeArchiveHTTP{results: map[string]*archiveResult{
				d.wantURL: {body: newArchiveBody(d.wantURL)},
			}}
			dl := NewGitHubReleaseDownloader(&fakeArchiveGitHub{}, httpDL)
			rc, _, err := dl.DownloadGitHubRelease(t.Context(), slog.New(slog.DiscardHandler), &domain.DownloadGitHubReleaseParam{
				RepoOwner: "cli",
				RepoName:  "cli",
				Version:   d.version,
				Asset:     d.asset,
			})
			if err != nil {
				t.Fatalf("requested %v: %v", httpDL.requested, err)
			}
			checkReturnedArchiveBody(t, rc, d.wantURL)
		})
	}
}

func TestDownloader_getReadCloserFromGitHubArchive_escapeURL(t *testing.T) {
	t.Parallel()
	tagURL := "https://github.com/aquaproj/aqua/archive/refs/tags/v1%3Fx=.tar.gz"
	refURL := "https://github.com/aquaproj/aqua/archive/v1%3Fx=.tar.gz"
	httpDL := &fakeArchiveHTTP{results: map[string]*archiveResult{
		tagURL: {err: errInvalidHTTPStatusCode},
		refURL: {body: newArchiveBody(refURL)},
	}}
	dl := NewDownloader(&fakeArchiveGitHub{}, httpDL)
	rc, _, err := dl.getReadCloserFromGitHubArchive(t.Context(), &File{
		RepoOwner: "aquaproj",
		RepoName:  "aqua",
		Version:   "v1?x=",
	})
	if err != nil {
		t.Fatal(err)
	}
	checkReturnedArchiveBody(t, rc, refURL)
	if diff := cmp.Diff([]string{tagURL, refURL}, httpDL.requested); diff != "" {
		t.Fatal(diff)
	}
}
