package p115

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/deadblue/elevengo"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

const (
	UploadMaxSampleSize int64 = 200 * 1024 * 1024       // 200 MiB
	UploadMaxTicketSize int64 = 5 * 1024 * 1024 * 1024  // 5 GiB
)

// Upload implements cloudfs.Uploader for Phase 1 (<=200 MiB UploadSample) and
// Phase 2 (<=5 GiB UploadCreateTicket via standard net/http PUT).
func (fs *FileSystem) Upload(ctx context.Context, parentID, name string, size int64, r io.Reader) (cloudfs.Entry, error) {
	if parentID == "" {
		parentID = fs.rootID
	}
	if size == 0 {
		return cloudfs.Entry{}, cloudfs.ErrUploadNothing
	}
	if size > UploadMaxTicketSize {
		return cloudfs.Entry{}, cloudfs.ErrUploadTooLarge
	}
	if err := fs.waitLimit(ctx); err != nil {
		return cloudfs.Entry{}, err
	}
	if size > 0 && size <= UploadMaxSampleSize {
		return fs.uploadSample(ctx, parentID, name, size, r)
	}
	seeker, ok := r.(io.ReadSeeker)
	if !ok {
		return cloudfs.Entry{}, fmt.Errorf("%w: upload larger than 200 MiB requires seekable reader", cloudfs.ErrUnsupported)
	}
	return fs.uploadViaTicket(ctx, parentID, name, size, seeker)
}

func recordUploadError(err error) error {
	norm := NormalizeError(err)
	var rlErr *RateLimitError
	if errors.As(norm, &rlErr) {
		wait := defaultThrottle.NoteRateLimited("fs.upload")
		rlErr.RetryAfterMs = wait.Milliseconds()
	}
	return mapError(norm)
}

func checkUploadPUTResponse(resp *http.Response) error {
	if resp.StatusCode == http.StatusTooManyRequests {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		wait := defaultThrottle.NoteRateLimited("fs.upload")
		return mapError(&RateLimitError{
			Err:          fmt.Errorf("upload PUT HTTP 429: %s", string(body)),
			RetryAfterMs: wait.Milliseconds(),
		})
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w: upload PUT HTTP %d: %s", cloudfs.ErrProviderFailure, resp.StatusCode, string(body))
	}
	return nil
}

func (fs *FileSystem) uploadSample(ctx context.Context, parentID, name string, size int64, r io.Reader) (cloudfs.Entry, error) {
	fileID, err := fs.agent.UploadSample(parentID, name, size, r)
	if err != nil {
		// Do not retry: the io.Reader may already have been consumed.
		return cloudfs.Entry{}, recordUploadError(err)
	}
	if fileID == "" {
		return fs.Lookup(ctx, parentID, name)
	}
	return fs.Stat(ctx, fileID)
}

func (fs *FileSystem) uploadViaTicket(ctx context.Context, parentID, name string, size int64, r io.ReadSeeker) (cloudfs.Entry, error) {
	var ticket elevengo.UploadTicket
	if err := fs.agent.UploadCreateTicket(parentID, name, r, &ticket); err != nil {
		return cloudfs.Entry{}, recordUploadError(err)
	}
	if ticket.Exist {
		// Fast upload hit: resolve entry by parent + name.
		return fs.Lookup(ctx, parentID, name)
	}
	resp, err := executeUploadPUT(ctx, nil, ticket, size, r)
	if err != nil {
		return cloudfs.Entry{}, mapError(err)
	}
	defer resp.Body.Close()
	if err := checkUploadPUTResponse(resp); err != nil {
		return cloudfs.Entry{}, err
	}
	var file elevengo.File
	if err := fs.agent.UploadParseResult(resp.Body, &file); err != nil {
		return cloudfs.Entry{}, recordUploadError(err)
	}
	if file.FileId == "" {
		return fs.Lookup(ctx, parentID, name)
	}
	if file.ParentId == "" {
		file.ParentId = parentID
	}
	return entryFromFile(&file), nil
}

// executeUploadPUT sends the OSS upload PUT for a ticket. It rewinds r to the
// start, sets an explicit Content-Length so net/http does not fall back to
// chunked transfer encoding, and copies ticket headers while skipping
// Content-Length and Host entries.
func executeUploadPUT(ctx context.Context, client *http.Client, ticket elevengo.UploadTicket, size int64, r io.ReadSeeker) (*http.Response, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("%w: seek back to start: %v", cloudfs.ErrProviderFailure, err)
	}
	method := ticket.Verb
	if method == "" {
		method = http.MethodPut
	}
	req, err := http.NewRequestWithContext(ctx, method, ticket.Url, r)
	if err != nil {
		return nil, fmt.Errorf("%w: build upload request: %v", cloudfs.ErrProviderFailure, err)
	}
	if size > 0 {
		req.ContentLength = size
	} else {
		for k, v := range ticket.Header {
			if !strings.EqualFold(k, "Content-Length") {
				continue
			}
			if parsed, parseErr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); parseErr == nil && parsed > 0 {
				req.ContentLength = parsed
			}
			break
		}
	}
	for k, v := range ticket.Header {
		switch {
		case strings.EqualFold(k, "Content-Length"):
			continue
		case strings.EqualFold(k, "Host"):
			req.Host = v
		default:
			req.Header.Set(k, v)
		}
	}
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}
