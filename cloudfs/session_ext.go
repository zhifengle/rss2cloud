package cloudfs

import (
	"context"
	"fmt"
	"io"
)

// SetStar adds or removes the star marker on one or more resolved paths.
func (s *Session) SetStar(ctx context.Context, star bool, targets ...string) ([]Entry, error) {
	starrer, ok := s.driver.(Starrer)
	if !ok {
		return nil, ErrUnsupported
	}
	applied := make([]Entry, 0, len(targets))
	affectedDirs := make(map[string]struct{})
	defer func() {
		if len(affectedDirs) > 0 {
			s.invalidateCachedDirSet(affectedDirs)
		}
	}()
	for _, target := range targets {
		entry, _, err := s.Resolve(ctx, target)
		if err != nil {
			if len(applied) > 0 {
				return applied, &PartialError{Err: err, FailedAt: target, Applied: applied}
			}
			return applied, err
		}
		if err := starrer.SetStar(ctx, entry.ID, star); err != nil {
			if len(applied) > 0 {
				return applied, &PartialError{Err: err, FailedAt: target, Applied: applied}
			}
			return applied, err
		}
		applied = append(applied, entry)
		affectedDirs[entry.ParentID] = struct{}{}
	}
	return applied, nil
}

// ListStarred lists starred entries from the provider.
func (s *Session) ListStarred(ctx context.Context) ([]Entry, error) {
	starrer, ok := s.driver.(Starrer)
	if !ok {
		return nil, ErrUnsupported
	}
	return starrer.ListStarred(ctx)
}

func (s *Session) resolveLabel(ctx context.Context, labeler Labeler, idOrName string) (Label, error) {
	labels, err := labeler.ListLabels(ctx)
	if err != nil {
		return Label{}, err
	}
	return resolveLabelFromList(labels, idOrName)
}

func resolveLabelFromList(labels []Label, idOrName string) (Label, error) {
	for _, l := range labels {
		if l.ID == idOrName {
			return l, nil
		}
	}
	var matched *Label
	for _, l := range labels {
		if l.Name == idOrName {
			if matched != nil {
				return Label{}, ErrAmbiguousPath
			}
			cp := l
			matched = &cp
		}
	}
	if matched == nil {
		return Label{}, fmt.Errorf("%w: label %q", ErrNotFound, idOrName)
	}
	return *matched, nil
}

// ListLabels returns all labels defined on the provider.
func (s *Session) ListLabels(ctx context.Context) ([]Label, error) {
	labeler, ok := s.driver.(Labeler)
	if !ok {
		return nil, ErrUnsupported
	}
	return labeler.ListLabels(ctx)
}

// CreateLabel creates a new label with name and optional color.
func (s *Session) CreateLabel(ctx context.Context, name, color string) (Label, error) {
	labeler, ok := s.driver.(Labeler)
	if !ok {
		return Label{}, ErrUnsupported
	}
	if err := validateBaseName(name); err != nil {
		return Label{}, err
	}
	return labeler.CreateLabel(ctx, name, color)
}

// DeleteLabel deletes a label identified by ID or exact name.
func (s *Session) DeleteLabel(ctx context.Context, idOrName string) (Label, error) {
	labeler, ok := s.driver.(Labeler)
	if !ok {
		return Label{}, ErrUnsupported
	}
	lbl, err := s.resolveLabel(ctx, labeler, idOrName)
	if err != nil {
		return Label{}, err
	}
	if err := labeler.DeleteLabel(ctx, lbl.ID); err != nil {
		return Label{}, err
	}
	return lbl, nil
}

// SetLabels sets (or clears when labelRefs is empty) labels on target.
// Each ref may be a label ID or exact label name.
func (s *Session) SetLabels(ctx context.Context, target string, labelRefs []string) (Entry, []Label, error) {
	labeler, ok := s.driver.(Labeler)
	if !ok {
		return Entry{}, nil, ErrUnsupported
	}
	entry, _, err := s.Resolve(ctx, target)
	if err != nil {
		return Entry{}, nil, err
	}
	resolved := make([]Label, 0, len(labelRefs))
	ids := make([]string, 0, len(labelRefs))
	if len(labelRefs) > 0 {
		labels, err := labeler.ListLabels(ctx)
		if err != nil {
			return Entry{}, nil, err
		}
		for _, ref := range labelRefs {
			lbl, rErr := resolveLabelFromList(labels, ref)
			if rErr != nil {
				return Entry{}, nil, rErr
			}
			resolved = append(resolved, lbl)
			ids = append(ids, lbl.ID)
		}
	}
	if err := labeler.SetLabels(ctx, entry.ID, ids); err != nil {
		return Entry{}, nil, err
	}
	s.invalidateCachedDirs(entry.ParentID)
	return entry, resolved, nil
}

// ListByLabel returns entries associated with a label identified by ID or exact name.
func (s *Session) ListByLabel(ctx context.Context, idOrName string) (Label, []Entry, error) {
	labeler, ok := s.driver.(Labeler)
	if !ok {
		return Label{}, nil, ErrUnsupported
	}
	lbl, err := s.resolveLabel(ctx, labeler, idOrName)
	if err != nil {
		return Label{}, nil, err
	}
	entries, err := labeler.ListByLabel(ctx, lbl.ID)
	if err != nil {
		return Label{}, nil, err
	}
	return lbl, entries, nil
}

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
