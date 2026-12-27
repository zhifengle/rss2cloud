package p115

import (
	"context"
	"fmt"
	"io"
	"net/http"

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

func (fs *FileSystem) uploadSample(ctx context.Context, parentID, name string, size int64, r io.Reader) (cloudfs.Entry, error) {
	fileID, err := fs.agent.UploadSample(parentID, name, size, r)
	if err != nil {
		return cloudfs.Entry{}, mapError(err)
	}
	if fileID == "" {
		return fs.Lookup(ctx, parentID, name)
	}
	return fs.Stat(ctx, fileID)
}

func (fs *FileSystem) uploadViaTicket(ctx context.Context, parentID, name string, _ int64, r io.ReadSeeker) (cloudfs.Entry, error) {
	var ticket elevengo.UploadTicket
	if err := fs.agent.UploadCreateTicket(parentID, name, r, &ticket); err != nil {
		return cloudfs.Entry{}, mapError(err)
	}
	if ticket.Exist {
		// Fast upload hit: resolve entry by parent + name.
		return fs.Lookup(ctx, parentID, name)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return cloudfs.Entry{}, fmt.Errorf("%w: seek back to start: %v", cloudfs.ErrProviderFailure, err)
	}
	method := ticket.Verb
	if method == "" {
		method = http.MethodPut
	}
	req, err := http.NewRequestWithContext(ctx, method, ticket.Url, r)
	if err != nil {
		return cloudfs.Entry{}, fmt.Errorf("%w: build upload request: %v", cloudfs.ErrProviderFailure, err)
	}
	for k, v := range ticket.Header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return cloudfs.Entry{}, mapError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return cloudfs.Entry{}, fmt.Errorf("%w: upload PUT HTTP %d: %s", cloudfs.ErrProviderFailure, resp.StatusCode, string(body))
	}
	var file elevengo.File
	if err := fs.agent.UploadParseResult(resp.Body, &file); err != nil {
		return cloudfs.Entry{}, mapError(err)
	}
	if file.FileId == "" {
		return fs.Lookup(ctx, parentID, name)
	}
	if file.ParentId == "" {
		file.ParentId = parentID
	}
	return entryFromFile(&file), nil
}
