package download

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"time"

	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// maxRetryRead is how many times a file whose body failed mid-read is downloaded again.
// It matches the retries of the request stage, which go-retryablehttp does.
const maxRetryRead = 4

// errFileChanged says a file downloaded again isn't the file that was being read.
//
// The part already read is compared with the same part of the new download, and
// joining the two only holds if they are the same file. A temporary failure would
// be retried; this one wouldn't get better, so it isn't.
var errFileChanged = errors.New("the file changed while it was being downloaded again")

// opener downloads a file again from the start, the same way the first download did.
//
// Going the same way matters for the URLs that expire: a pre-signed URL of a release
// asset or an archive link from the GitHub API is fetched again too.
type opener func(ctx context.Context) (io.ReadCloser, error)

// waitFunc waits before a retry. It's replaced in tests.
type waitFunc func(ctx context.Context, logger *slog.Logger, retryCount int, err error) error

// retryReader is a body that downloads the file again when reading it fails
// mid-way, and carries on from where the failure left off.
//
// A body read fails only for network reasons -- a dropped connection, a timeout,
// a body shorter than its Content-Length -- because an HTTP status error comes
// before the body is read. So any read error other than io.EOF is retried, unless
// the context ended.
//
// The new download is read from the start: the part already returned is hashed and
// compared with the same part of what was returned before, then skipped. A mismatch
// means the file changed on the server, and the download fails instead of joining
// two versions of the file.
type retryReader struct {
	ctx     context.Context //nolint:containedctx // Read has no context, and the retry needs one.
	logger  *slog.Logger
	open    opener
	wait    waitFunc
	body    io.ReadCloser
	read    int64
	hash    hash.Hash
	retries int
	// pending is a read error that came with data. It's handled on the next Read.
	pending error
	// err is the error that ended the download. Every later Read returns it, so
	// that a caller reading on never gets bytes of another version of the file or
	// an io.EOF that makes a truncated file look complete.
	err error
}

func newRetryReader(ctx context.Context, logger *slog.Logger, body io.ReadCloser, open opener) *retryReader {
	return &retryReader{
		ctx:    ctx,
		logger: logger,
		open:   open,
		wait:   waitRetry,
		body:   body,
		hash:   sha256.New(),
	}
}

func (r *retryReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	for {
		var n int
		err := r.pending
		r.pending = nil
		if err == nil {
			n, err = r.body.Read(p)
		}
		if n > 0 {
			r.hash.Write(p[:n])
			r.read += int64(n)
		}
		if err == nil || errors.Is(err, io.EOF) {
			return n, err //nolint:wrapcheck
		}
		if n > 0 {
			// Retrying here would read into p again and overwrite the bytes just read.
			// The next Read retries.
			r.pending = err
			return n, nil
		}
		if rErr := r.retry(err); rErr != nil {
			r.err = rErr
			return 0, rErr
		}
	}
}

func (r *retryReader) Close() error {
	return r.body.Close() //nolint:wrapcheck
}

// retry downloads the file again and skips the part already read.
// It returns nil when the body is ready to be read again, and the error to return
// from Read otherwise.
func (r *retryReader) retry(readErr error) error {
	sum := r.hash.Sum(nil)
	for {
		if r.ctx.Err() != nil || r.retries >= maxRetryRead {
			return readErr
		}
		r.retries++
		if err := r.body.Close(); err != nil {
			slogerr.WithError(r.logger, err).Debug("close the body of a failed download")
		}
		r.body = io.NopCloser(bytes.NewReader(nil))
		if err := r.wait(r.ctx, r.logger, r.retries, readErr); err != nil {
			return readErr
		}
		body, err := r.open(r.ctx)
		if err != nil {
			// The request stage already retried temporary failures inside open.
			return fmt.Errorf("download a file again: %w", err)
		}
		r.body = body
		skipErr := r.skip(sum)
		if skipErr == nil {
			return nil
		}
		if errors.Is(skipErr, errFileChanged) {
			return skipErr
		}
		readErr = skipErr
	}
}

// skip reads the part of the new body that was already read and checks it is the same.
func (r *retryReader) skip(sum []byte) error {
	h := sha256.New()
	n, err := io.CopyN(h, r.body, r.read)
	if err != nil {
		if errors.Is(err, io.EOF) {
			// The new file is shorter than what was already read.
			return slogerr.With(errFileChanged, "read_bytes", r.read, "new_bytes", n) //nolint:wrapcheck
		}
		return err //nolint:wrapcheck
	}
	if !bytes.Equal(h.Sum(nil), sum) {
		return errFileChanged
	}
	return nil
}

func waitTime(retryCount int) time.Duration {
	// 1, 2, 4, 8 seconds, with up to a second of jitter so that parallel downloads
	// that failed together don't retry on the same beat.
	return time.Duration(1<<(retryCount-1))*time.Second + time.Duration(rand.IntN(1000))*time.Millisecond //nolint:gosec,mnd
}

func waitRetry(ctx context.Context, logger *slog.Logger, retryCount int, err error) error {
	wait := waitTime(retryCount)
	slogerr.WithError(logger, err).Info("downloading a file failed temporarily, retrying",
		"retry_count", retryCount,
		"wait", wait)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err() //nolint:wrapcheck
	}
}

// withRetry wraps a body so that a failure mid-read downloads the file again with open.
// It leaves a nil body alone.
func withRetry(ctx context.Context, logger *slog.Logger, body io.ReadCloser, open opener) io.ReadCloser {
	if body == nil {
		return nil
	}
	return newRetryReader(ctx, logger, body, open)
}

// fileLogAttrs returns what to log about a file being downloaded.
// It never returns a URL's query, which can hold a signature or a token.
func fileLogAttrs(file *File) []any {
	if file.URL != "" {
		return []any{"download_url", redactQuery(file.URL)}
	}
	attrs := []any{"repo", file.RepoOwner + "/" + file.RepoName, "version", file.Version}
	switch {
	case file.Asset != "":
		attrs = append(attrs, "file", file.Asset)
	case file.Path != "":
		attrs = append(attrs, "file", file.Path)
	}
	if file.Host != "" {
		attrs = append(attrs, "host", file.Host)
	}
	return attrs
}

func redactQuery(u string) string {
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	parsed.User = nil
	return parsed.String()
}
