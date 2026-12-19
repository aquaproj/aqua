package download

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/aquaproj/aqua/v2/pkg/github"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// HTTPDownloader downloads a file over HTTP.
//
// Download returns the response body and its Content-Length. When it returns an
// error it returns no body: a body of a response with an error status is closed
// before Download returns, so callers don't have to close it.
type HTTPDownloader interface {
	Download(ctx context.Context, u string) (io.ReadCloser, int64, error)
}

// errorBodyReadLimit is how much of the body of a response with an error status is
// read before it's closed. Reading it lets the connection be used for the next
// request on HTTP/1.1. It's the same limit go-retryablehttp reads before a retry.
const errorBodyReadLimit = 4096

func NewHTTPDownloader(logger *slog.Logger, httpClient *http.Client) HTTPDownloader {
	return &httpDownloader{
		client: github.MakeRetryable(httpClient, logger),
	}
}

type httpDownloader struct {
	client *http.Client
}

func (dl *httpDownloader) Download(ctx context.Context, u string) (io.ReadCloser, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("create a http request: %w", err)
	}
	resp, err := dl.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("send http request: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		discardBody(resp.Body)
		err := errInvalidHTTPStatusCode
		if resp.StatusCode == http.StatusNotFound {
			err = errNotFound
		}
		return nil, 0, slogerr.With(err, //nolint:wrapcheck
			"http_status_code", resp.StatusCode)
	}
	return resp.Body, resp.ContentLength, nil
}

// discardBody reads up to errorBodyReadLimit bytes of a body that isn't used and
// closes it. A failure to read it is ignored: the body is thrown away anyway, and
// the error worth returning is the one that made it unused.
func discardBody(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, errorBodyReadLimit))
	body.Close()
}
