package download

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/suzuki-shunsuke/flute/v2/flute"
)

func Test_fromURL(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		title      string
		url        string
		httpClient *http.Client
		isErr      bool
		body       string
	}{
		{
			title: "normal",
			url:   "http://example.com/v0.1.0/foo",
			body:  "xxxxxx",
			httpClient: &http.Client{
				Transport: &flute.Transport{
					Services: []flute.Service{
						{
							Endpoint: "http://example.com",
							Routes: []flute.Route{
								{
									Name: "download an asset",
									Matcher: &flute.Matcher{
										Method: "GET",
										Path:   "/v0.1.0/foo",
									},
									Response: &flute.Response{
										Base: http.Response{
											StatusCode: http.StatusOK,
										},
										BodyString: "xxxxxx",
									},
								},
							},
						},
					},
				},
			},
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			logger := slog.New(slog.DiscardHandler)
			httpDownloader := NewHTTPDownloader(logger, d.httpClient)
			readCloser, _, err := httpDownloader.Download(ctx, d.url)
			if readCloser != nil {
				defer readCloser.Close()
			}
			if d.isErr {
				if err != nil {
					t.Fatal("error should be returned")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(readCloser)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != d.body {
				t.Fatalf("wanted %s, got %s", d.body, string(b))
			}
		})
	}
}

var errBodyRead = errors.New("the connection was reset")

// errorStatusBody is the body of a response with an error status. It records how
// much of it was read and whether it was closed.
type errorStatusBody struct {
	r       io.Reader
	readErr error
	read    int
	closed  bool
}

func (b *errorStatusBody) Read(p []byte) (int, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}
	n, err := b.r.Read(p)
	b.read += n
	return n, err //nolint:wrapcheck
}

func (b *errorStatusBody) Close() error {
	b.closed = true
	return nil
}

// errorStatusTransport returns a response with the status and the body it's given,
// and counts the requests.
type errorStatusTransport struct {
	status   int
	body     *errorStatusBody
	requests int
}

func (t *errorStatusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.requests++
	return &http.Response{
		StatusCode: t.status,
		Body:       t.body,
		Request:    req,
	}, nil
}

func TestHTTPDownloader_Download_errorStatus(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		title    string
		status   int
		body     string
		readErr  error
		wantRead int
	}{
		{
			title:    "the body is read to the end and closed",
			status:   http.StatusNotFound,
			body:     "Not Found",
			wantRead: len("Not Found"),
		},
		{
			title:    "a body longer than the limit is read up to the limit",
			status:   http.StatusNotFound,
			body:     strings.Repeat("x", errorBodyReadLimit*2),
			wantRead: errorBodyReadLimit,
		},
		{
			title:    "501 isn't retried and its body is closed too",
			status:   http.StatusNotImplemented,
			body:     "Not Implemented",
			wantRead: len("Not Implemented"),
		},
		{
			title:   "a failure to read the body is ignored",
			status:  http.StatusNotFound,
			body:    "Not Found",
			readErr: errBodyRead,
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			body := &errorStatusBody{r: strings.NewReader(d.body), readErr: d.readErr}
			transport := &errorStatusTransport{status: d.status, body: body}
			logger := slog.New(slog.DiscardHandler)
			dl := NewHTTPDownloader(logger, &http.Client{Transport: transport})
			rc, length, err := dl.Download(t.Context(), "http://example.com/v0.1.0/foo")
			if !errors.Is(err, errInvalidHTTPStatusCode) {
				t.Fatalf("the error of the status should be returned, got %v", err)
			}
			if rc != nil {
				t.Fatal("no body should be returned with an error")
			}
			if length != 0 {
				t.Fatalf("the length should be 0, got %d", length)
			}
			if transport.requests != 1 {
				t.Fatalf("the request should be sent once, got %d", transport.requests)
			}
			if !body.closed {
				t.Fatal("the body must be closed")
			}
			if body.read != d.wantRead {
				t.Fatalf("wanted %d bytes of the body to be read, got %d", d.wantRead, body.read)
			}
		})
	}
}
