package download

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/github"
)

const (
	archiveTagURL  = "https://github.com/aquaproj/aqua/archive/refs/tags/v1.0.0.tar.gz"
	archiveRefURL  = "https://github.com/aquaproj/aqua/archive/v1.0.0.tar.gz"
	archiveLinkURL = "https://codeload.github.com/aquaproj/aqua/legacy.tar.gz/v1.0.0"
)

var errUnexpectedCall = errors.New("unexpected call")

// archiveBody is a response body that records whether it was closed.
type archiveBody struct {
	io.Reader

	url    string
	closed bool
}

func (b *archiveBody) Close() error {
	b.closed = true
	return nil
}

// archiveResult is what fakeArchiveHTTP returns for a URL.
type archiveResult struct {
	// body is returned as the response body if err is nil.
	// Like HTTPDownloader, no body is returned with an error.
	body *archiveBody
	err  error
}

// fakeArchiveHTTP returns a result decided per URL, and records the URLs requested.
type fakeArchiveHTTP struct {
	results   map[string]*archiveResult
	requested []string
}

func (f *fakeArchiveHTTP) Download(_ context.Context, u string) (io.ReadCloser, int64, error) {
	f.requested = append(f.requested, u)
	r, ok := f.results[u]
	if !ok {
		return nil, 0, errUnexpectedCall
	}
	if r.err != nil {
		return nil, 0, r.err
	}
	return r.body, 0, nil
}

// fakeArchiveGitHub implements only GetArchiveLink.
type fakeArchiveGitHub struct{}

func (f *fakeArchiveGitHub) GetArchiveLink(context.Context, string, string, github.ArchiveFormat, *github.RepositoryContentGetOptions, int) (*url.URL, *github.Response, error) {
	return &url.URL{Scheme: "https", Host: "codeload.github.com", Path: "/aquaproj/aqua/legacy.tar.gz/v1.0.0"}, nil, nil
}

func (f *fakeArchiveGitHub) GetReleaseByTag(context.Context, string, string, string) (*github.RepositoryRelease, *github.Response, error) {
	return nil, nil, errUnexpectedCall
}

func (f *fakeArchiveGitHub) DownloadContents(context.Context, string, string, string, *github.RepositoryContentGetOptions) (io.ReadCloser, *github.Response, error) {
	return nil, nil, errUnexpectedCall
}

func (f *fakeArchiveGitHub) DownloadReleaseAsset(context.Context, string, string, int64, *http.Client) (io.ReadCloser, string, error) {
	return nil, "", errUnexpectedCall
}

func newArchiveBody(u string) *archiveBody {
	return &archiveBody{Reader: strings.NewReader(u), url: u}
}

// checkReturnedArchiveBody checks that rc is the body of wantURL and isn't closed.
func checkReturnedArchiveBody(t *testing.T, rc io.ReadCloser, wantURL string) {
	t.Helper()
	body, ok := rc.(*archiveBody)
	if !ok {
		t.Fatalf("unexpected body: %T", rc)
	}
	if body.url != wantURL {
		t.Fatalf("the body of %s should be returned, but got the body of %s", wantURL, body.url)
	}
	if body.closed {
		t.Fatal("the returned body must not be closed")
	}
}

func TestDownloader_getReadCloserFromGitHubArchive(t *testing.T) {
	t.Parallel()
	data := []struct {
		title string
		// failed lists the URLs whose download fails.
		failed        []string
		wantURL       string
		wantRequested []string
	}{
		{
			title:         "the tag URL succeeds",
			wantURL:       archiveTagURL,
			wantRequested: []string{archiveTagURL},
		},
		{
			title:         "the tag URL fails",
			failed:        []string{archiveTagURL},
			wantURL:       archiveRefURL,
			wantRequested: []string{archiveTagURL, archiveRefURL},
		},
		{
			title:         "both URLs fail",
			failed:        []string{archiveTagURL, archiveRefURL},
			wantURL:       archiveLinkURL,
			wantRequested: []string{archiveTagURL, archiveRefURL, archiveLinkURL},
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			results := map[string]*archiveResult{}
			for _, u := range []string{archiveTagURL, archiveRefURL, archiveLinkURL} {
				results[u] = &archiveResult{body: newArchiveBody(u)}
			}
			for _, u := range d.failed {
				results[u] = &archiveResult{err: errInvalidHTTPStatusCode}
			}
			httpDL := &fakeArchiveHTTP{results: results}
			dl := NewDownloader(&fakeArchiveGitHub{}, httpDL)
			rc, _, err := dl.getReadCloserFromGitHubArchive(t.Context(), &File{
				RepoOwner: "aquaproj",
				RepoName:  "aqua",
				Version:   "v1.0.0",
			})
			if err != nil {
				t.Fatal(err)
			}
			checkReturnedArchiveBody(t, rc, d.wantURL)
			if strings.Join(httpDL.requested, "\n") != strings.Join(d.wantRequested, "\n") {
				t.Fatalf("wanted requests %v, got %v", d.wantRequested, httpDL.requested)
			}
		})
	}
}
