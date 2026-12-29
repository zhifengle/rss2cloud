package cloudfs

import (
	"context"
	"fmt"
	"io"
)

// GetLink resolves target (must be a file) and fetches a ticket/URL from LinkProvider.
func (s *Session) GetLink(ctx context.Context, target string, kind LinkKind) (Entry, LinkResult, error) {
	lp, ok := s.driver.(LinkProvider)
	if !ok {
		return Entry{}, LinkResult{}, ErrUnsupported
	}
	entry, _, err := s.Resolve(ctx, target)
	if err != nil {
		return Entry{}, LinkResult{}, err
	}
	if entry.IsDir() {
		return Entry{}, LinkResult{}, fmt.Errorf("%w: cannot create link for directory", ErrInvalidPath)
	}
	res, err := lp.GetLink(ctx, entry, kind)
	if err != nil {
		return Entry{}, LinkResult{}, err
	}
	return entry, res, nil
}

// Upload uploads a stream into targetDir under basename name and invalidates cache.
func (s *Session) Upload(ctx context.Context, targetDir, name string, size int64, r io.Reader) (Entry, error) {
	uploader, ok := s.driver.(Uploader)
	if !ok {
		return Entry{}, ErrUnsupported
	}
	dir, err := s.resolveTargetDir(ctx, targetDir)
	if err != nil {
		return Entry{}, err
	}
	if err := validateBaseName(name); err != nil {
		return Entry{}, err
	}
	if size == 0 {
		return Entry{}, ErrUploadNothing
	}
	entry, err := uploader.Upload(ctx, dir.ID, name, size, r)
	if err != nil {
		return Entry{}, err
	}
	s.invalidateCachedDirs(dir.ID)
	return entry, nil
}
