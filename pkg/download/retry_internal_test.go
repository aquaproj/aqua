package download

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/github"
	"github.com/suzuki-shunsuke/go-retryablehttp"
)

var errNetwork = errors.New("read: connection reset by peer")

// failingBody returns content up to failAt bytes and then fails.
// With withData, the failing Read returns its last bytes together with the error.
type failingBody struct {
	r        io.Reader
	withData bool
	closed   bool
}

func newFailingBody(content string, failAt int, withData bool) *failingBody {
	return &failingBody{
		r:        io.MultiReader(strings.NewReader(content[:failAt]), &errReader{}),
		withData: withData,
	}
}

type errReader struct{}

func (e *errReader) Read([]byte) (int, error) {
	return 0, errNetwork
}

func (b *failingBody) Read(p []byte) (int, error) {
	if !b.withData {
		return b.r.Read(p) //nolint:wrapcheck
	}
	// Read everything left in one call so the data and the error come together.
	n, err := io.ReadFull(b.r, p)
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return n, errNetwork
	}
	if err != nil {
		return n, err //nolint:wrapcheck
	}
	return n, nil
}

func (b *failingBody) Close() error {
	b.closed = true
	return nil
}

func noWait(context.Context, *slog.Logger, int, error) error {
	return nil
}

// openers returns an opener that returns the bodies in order, then the last one forever.
func openers(bodies ...func() io.ReadCloser) (opener, *int) {
	calls := 0
	return func(context.Context) (io.ReadCloser, error) {
		i := min(calls, len(bodies)-1)
		calls++
		return bodies[i](), nil
	}, &calls
}

func full(content string) func() io.ReadCloser {
	return func() io.ReadCloser {
		return io.NopCloser(strings.NewReader(content))
	}
}

func failing(content string, failAt int) func() io.ReadCloser {
	return func() io.ReadCloser {
		return newFailingBody(content, failAt, false)
	}
}

func Test_retryReader(t *testing.T) { //nolint:funlen
	t.Parallel()
	const content = "0123456789abcdefghijklmnopqrstuvwxyz"
	data := []struct {
		name      string
		first     io.ReadCloser
		bodies    []func() io.ReadCloser
		openErr   error
		cancel    bool
		bufSize   int
		want      string
		wantErr   error
		wantOpens int
	}{
		{
			name:      "no failure",
			first:     io.NopCloser(strings.NewReader(content)),
			bodies:    []func() io.ReadCloser{full(content)},
			want:      content,
			wantOpens: 0,
		},
		{
			name:      "fails once mid-way",
			first:     newFailingBody(content, 10, false),
			bodies:    []func() io.ReadCloser{full(content)},
			want:      content,
			wantOpens: 1,
		},
		{
			name:      "data and error in the same Read",
			first:     newFailingBody(content, 10, true),
			bodies:    []func() io.ReadCloser{full(content)},
			bufSize:   64,
			want:      content,
			wantOpens: 1,
		},
		{
			name:  "fails again after the retry",
			first: newFailingBody(content, 5, false),
			bodies: []func() io.ReadCloser{
				failing(content, 20),
				full(content),
			},
			want:      content,
			wantOpens: 2,
		},
		{
			name:      "fails while skipping",
			first:     newFailingBody(content, 20, false),
			bodies:    []func() io.ReadCloser{failing(content, 10), full(content)},
			want:      content,
			wantOpens: 2,
		},
		{
			name:      "the file changed",
			first:     newFailingBody(content, 15, false),
			bodies:    []func() io.ReadCloser{full(strings.ToUpper(content))},
			wantErr:   errFileChanged,
			wantOpens: 1,
		},
		{
			name:      "the new file is shorter than what was read",
			first:     newFailingBody(content, 10, false),
			bodies:    []func() io.ReadCloser{full(content[:5])},
			wantErr:   errFileChanged,
			wantOpens: 1,
		},
		{
			name:      "gives up after four retries",
			first:     newFailingBody(content, 10, false),
			bodies:    []func() io.ReadCloser{failing(content, 10)},
			wantErr:   errNetwork,
			wantOpens: maxRetryRead,
		},
		{
			name:      "open fails",
			first:     newFailingBody(content, 10, false),
			bodies:    []func() io.ReadCloser{full(content)},
			openErr:   errInvalidHTTPStatusCode,
			wantErr:   errInvalidHTTPStatusCode,
			wantOpens: 1,
		},
		{
			name:      "the context ended",
			first:     newFailingBody(content, 10, false),
			bodies:    []func() io.ReadCloser{full(content)},
			cancel:    true,
			wantErr:   errNetwork,
			wantOpens: 0,
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if d.cancel {
				cancel()
			}
			open, calls := openers(d.bodies...)
			if d.openErr != nil {
				open = func(context.Context) (io.ReadCloser, error) {
					*calls++
					return nil, d.openErr
				}
			}
			r := newRetryReader(ctx, logger, d.first, open)
			r.wait = noWait
			bufSize := d.bufSize
			if bufSize == 0 {
				bufSize = 3
			}
			got, err := readAllWithBuffer(r, bufSize)
			if d.wantErr != nil {
				if !errors.Is(err, d.wantErr) {
					t.Fatalf("wanted error %v, got %v", d.wantErr, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if got != d.want {
					t.Fatalf("wanted %q, got %q", d.want, got)
				}
			}
			if *calls != d.wantOpens {
				t.Fatalf("wanted %d opens, got %d", d.wantOpens, *calls)
			}
		})
	}
}

func Test_retryReader_errorIsSticky(t *testing.T) {
	t.Parallel()
	const content = "0123456789abcdefghijklmnopqrstuvwxyz"
	logger := slog.New(slog.DiscardHandler)
	open, _ := openers(full(strings.ToUpper(content)))
	r := newRetryReader(t.Context(), logger, newFailingBody(content, 15, false), open)
	r.wait = noWait
	if _, err := readAllWithBuffer(r, 3); !errors.Is(err, errFileChanged) {
		t.Fatalf("wanted %v, got %v", errFileChanged, err)
	}
	// Reading on must not return the rest of the new version of the file.
	n, err := r.Read(make([]byte, 10))
	if n != 0 || !errors.Is(err, errFileChanged) {
		t.Fatalf("wanted 0 bytes and %v, got %d bytes and %v", errFileChanged, n, err)
	}
}

// readAllWithBuffer reads r with a buffer of the given size, like io.Copy does with its own.
func readAllWithBuffer(r io.Reader, size int) (string, error) {
	var out bytes.Buffer
	buf := make([]byte, size)
	for {
		n, err := r.Read(buf)
		out.Write(buf[:n])
		if errors.Is(err, io.EOF) {
			return out.String(), nil
		}
		if err != nil {
			return out.String(), err
		}
	}
}

func Test_redactQuery(t *testing.T) {
	t.Parallel()
	got := redactQuery("https://user:pass@example.com/foo/bar.tar.gz?X-Amz-Signature=xxx&token=yyy#frag")
	if want := "https://example.com/foo/bar.tar.gz"; got != want {
		t.Fatalf("wanted %s, got %s", want, got)
	}
}

// truncatingServer serves content, but cuts the connection after half of it on
// the first failures requests.
func truncatingServer(t *testing.T, content string, failures int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := requests.Add(1)
		if n > failures {
			_, _ = io.WriteString(w, content)
			return
		}
		w.Header().Set("Content-Length", "1000000")
		_, _ = io.WriteString(w, content[:len(content)/2])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestDownloader_ReadCloser_retry(t *testing.T) {
	t.Parallel()
	content := strings.Repeat("aqua", 4096)
	srv, requests := truncatingServer(t, content, 1)
	logger := slog.New(slog.DiscardHandler)
	dl := NewDownloader(nil, NewHTTPDownloader(logger, srv.Client()))
	rc, _, err := dl.ReadCloser(t.Context(), logger, &File{
		Type: config.PkgInfoTypeHTTP,
		URL:  srv.URL + "/foo.tar.gz",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != content {
		t.Fatalf("the downloaded content differs: got %d bytes, wanted %d bytes", len(b), len(content))
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("wanted 2 requests, got %d", n)
	}
}

// fakeReleaseAPI makes the GitHub API path of a release asset: the anonymous
// download fails, and the API redirects to redirectURL.
type fakeReleaseAPI struct {
	redirectURL string
}

func (f *fakeReleaseAPI) GetReleaseByTag(context.Context, string, string, string) (*github.RepositoryRelease, *github.Response, error) {
	return &github.RepositoryRelease{
		Assets: []*github.ReleaseAsset{{Name: new("foo.tar.gz"), ID: new(int64(1))}},
	}, nil, nil
}

func (f *fakeReleaseAPI) DownloadReleaseAsset(ctx context.Context, _, _ string, _ int64, client *http.Client) (io.ReadCloser, string, error) {
	// Follow the redirect with the client given, as go-github does.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.redirectURL, nil)
	if err != nil {
		return nil, "", err //nolint:wrapcheck
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err //nolint:wrapcheck
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", errInvalidHTTPStatusCode
	}
	return resp.Body, "", nil
}

func TestGitHubReleaseDownloader_redirect(t *testing.T) {
	t.Parallel()
	const content = "asset"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, content)
	}))
	t.Cleanup(srv.Close)
	logger := slog.New(slog.DiscardHandler)
	dl := NewGitHubReleaseDownloader(&fakeReleaseAPI{redirectURL: srv.URL + "/asset?X-Amz-Signature=xxx"}, NewHTTPDownloader(logger, srv.Client()))
	// Make the retry quick.
	transport, ok := dl.redirectClient.Transport.(*retryablehttp.RoundTripper)
	if !ok {
		t.Fatalf("the redirect client isn't retryable: %T", dl.redirectClient.Transport)
	}
	if transport.Client.Logger != nil {
		t.Fatal("the redirect client must not log, because the URL is pre-signed")
	}
	transport.Client.RetryWaitMin = 0
	transport.Client.RetryWaitMax = 0
	rc, _, err := dl.DownloadGitHubRelease(t.Context(), logger, &domain.DownloadGitHubReleaseParam{
		RepoOwner: "aquaproj", RepoName: "aqua", Version: "v1.0.0", Asset: "foo.tar.gz", Private: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != content {
		t.Fatalf("wanted %q, got %q", content, string(b))
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("wanted 2 requests, got %d", n)
	}
}
