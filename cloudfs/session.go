package cloudfs

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

const (
	DefaultListCacheTTL   = 30 * time.Second
	DefaultBatchChunkSize = 50
)

type listCacheEntry struct {
	entries   []Entry
	expiresAt time.Time
}

type Session struct {
	driver       Driver
	root         Entry
	cwd          Entry
	cwdPath      string
	cwdChain     []string
	listCache    map[string]listCacheEntry
	listCacheTTL time.Duration
	cacheStore   DirCacheStore
	cacheScope   string
	now          func() time.Time
}

func NewSession(ctx context.Context, driver Driver) (*Session, error) {
	if driver == nil {
		return nil, errors.New("cloudfs: nil driver")
	}
	root, err := driver.Root(ctx)
	if err != nil {
		return nil, err
	}
	return &Session{
		driver:       driver,
		root:         root,
		cwd:          root,
		cwdPath:      "/",
		listCache:    make(map[string]listCacheEntry),
		listCacheTTL: DefaultListCacheTTL,
		now:          time.Now,
	}, nil
}

func (s *Session) Provider() string {
	return s.driver.Provider()
}

func (s *Session) Pwd() string {
	return s.cwdPath
}

func (s *Session) Cwd() Entry {
	return s.cwd
}

func (s *Session) ListCacheTTL() time.Duration {
	return s.listCacheTTL
}

func (s *Session) SetListCacheTTL(ttl time.Duration) {
	if ttl < 0 {
		ttl = 0
	}
	s.listCacheTTL = ttl
	s.Refresh()
}

// SetDirCacheStore attaches an optional cross-process directory listing cache.
func (s *Session) SetDirCacheStore(store DirCacheStore, scope string) {
	s.cacheStore = store
	s.cacheScope = scope
}

func (s *Session) Refresh() {
	s.listCache = make(map[string]listCacheEntry)
	if s.cacheStore != nil && s.cacheScope != "" {
		s.cacheStore.ClearScope(s.cacheScope)
	}
}

// ParseEntryIDRef reports whether target uses the explicit id:<digits> syntax.
func ParseEntryIDRef(target string) (string, bool) {
	if !strings.HasPrefix(target, "id:") {
		return "", false
	}
	id := target[len("id:"):]
	if id == "" {
		return "", false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return "", false
		}
	}
	return id, true
}

func (s *Session) findCachedEntryByID(entryID string) (Entry, bool) {
	for _, cached := range s.listCache {
		if !s.cacheEntryValid(cached) {
			continue
		}
		for _, e := range cached.entries {
			if e.ID == entryID {
				return e, true
			}
		}
	}
	if s.listCacheTTL > 0 && s.cacheStore != nil && s.cacheScope != "" {
		return s.cacheStore.FindEntryByID(s.cacheScope, entryID, s.listCacheTTL)
	}
	return Entry{}, false
}

func (s *Session) resolvePathWithChain(ctx context.Context, target string) (Entry, string, []string, error) {
	absPath := s.absPath(target)
	if absPath == "/" {
		return s.root, absPath, nil, nil
	}

	segments := splitAbsPath(absPath)
	chain := make([]string, 0, len(segments))
	current := s.root
	for _, segment := range segments {
		// Resolve path segments from cached directory listings when available so
		// interactive shell navigation and completion do not re-list the same dir.
		if !current.IsDir() {
			return Entry{}, "", nil, ErrNotDirectory
		}
		next, err := s.lookupChild(ctx, current, segment)
		if err != nil {
			return Entry{}, "", nil, err
		}
		chain = append(chain, next.ID)
		current = next
	}
	return current, absPath, chain, nil
}

func (s *Session) Resolve(ctx context.Context, target string) (Entry, string, error) {
	if id, ok := ParseEntryIDRef(target); ok {
		if id == s.root.ID {
			return s.root, "/", nil
		}
		if e, hit := s.findCachedEntryByID(id); hit {
			return e, "id:" + id, nil
		}
		e, err := s.driver.Stat(ctx, id)
		if err != nil {
			return Entry{}, "", err
		}
		return e, "id:" + id, nil
	}

	entry, absPath, _, err := s.resolvePathWithChain(ctx, target)
	return entry, absPath, err
}

func (s *Session) Cd(ctx context.Context, target string) (Entry, error) {
	if _, ok := ParseEntryIDRef(target); ok {
		return Entry{}, fmt.Errorf("%w: cd requires a directory path, not an id reference", ErrInvalidPath)
	}
	entry, absPath, chain, err := s.resolvePathWithChain(ctx, target)
	if err != nil {
		return Entry{}, err
	}
	if !entry.IsDir() {
		return Entry{}, ErrNotDirectory
	}
	s.cwd = entry
	s.cwdPath = absPath
	s.cwdChain = chain
	return entry, nil
}

func (s *Session) Stat(ctx context.Context, target string) (Entry, error) {
	entry, _, err := s.Resolve(ctx, target)
	return entry, err
}

func (s *Session) Ls(ctx context.Context, target string) ([]Entry, error) {
	entry, _, err := s.Resolve(ctx, target)
	if err != nil {
		return nil, err
	}
	if !entry.IsDir() {
		return []Entry{entry}, nil
	}
	return s.listDirCached(ctx, entry)
}

func (s *Session) Mkdir(ctx context.Context, target string) (Entry, error) {
	// Validate the raw basename before path.Clean swallows special segments.
	// We check the raw segment (without trimming trailing slashes) to catch "."
	// and ".." which Clean would normalise away.
	// A trailing slash is treated as a path normalisation hint (equivalent to
	// removing it), so "/anime/newdir/" is valid and equivalent to "/anime/newdir".
	rawName := rawBaseName(target)
	if rawName == "." || rawName == ".." {
		return Entry{}, ErrInvalidName
	}
	absPath := s.absPath(target)
	parentPath, name := splitParent(absPath)
	if err := validateBaseName(name); err != nil {
		return Entry{}, err
	}

	parent, _, err := s.Resolve(ctx, parentPath)
	if err != nil {
		return Entry{}, err
	}
	if !parent.IsDir() {
		return Entry{}, ErrNotDirectory
	}
	entry, err := s.driver.Mkdir(ctx, parent.ID, name)
	if err != nil {
		return Entry{}, err
	}
	s.invalidateCachedDirs(parent.ID)
	return entry, nil
}

// MkdirAll ensures target and all missing parent directories exist.
// Existing directories are reused; existing non-directory segments return ErrNotDirectory.
func (s *Session) MkdirAll(ctx context.Context, target string) (Entry, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(target), "/")
	if trimmed == "" || target == "/" {
		return s.root, nil
	}
	rawName := rawBaseName(target)
	if rawName == "." || rawName == ".." {
		return Entry{}, ErrInvalidName
	}

	absPath := s.absPath(target)
	if absPath == "/" {
		return s.root, nil
	}
	segments := strings.Split(strings.TrimPrefix(absPath, "/"), "/")
	current := s.root
	currentPath := "/"
	for _, seg := range segments {
		if err := validateBaseName(seg); err != nil {
			return Entry{}, err
		}
		nextPath := path.Join(currentPath, seg)
		next, err := s.lookupChild(ctx, current, seg)
		if err == nil {
			if !next.IsDir() {
				return Entry{}, ErrNotDirectory
			}
			current = next
			currentPath = nextPath
			continue
		}
		if !errors.Is(err, ErrNotFound) {
			return Entry{}, err
		}
		created, mkdirErr := s.driver.Mkdir(ctx, current.ID, seg)
		if mkdirErr != nil {
			return Entry{}, mkdirErr
		}
		s.invalidateCachedDirs(current.ID)
		current = created
		currentPath = nextPath
	}
	return current, nil
}

func (s *Session) Rename(ctx context.Context, target, newName string) (Entry, error) {
	if err := validateBaseName(newName); err != nil {
		return Entry{}, err
	}
	entry, entryPath, err := s.Resolve(ctx, target)
	if err != nil {
		return Entry{}, err
	}
	if entry.ID == s.root.ID {
		return Entry{}, ErrInvalidPath
	}
	result, err := s.driver.Rename(ctx, entry.ID, newName)
	if err != nil {
		return Entry{}, err
	}
	s.invalidateCachedDirs(entry.ParentID)
	// If cwd or any ancestor was renamed, refresh the session path.
	s.refreshCwdAfterRename(entry.ID, entryPath, newName)
	return result, nil
}

// ConflictKind classifies a name/type collision on move or rename operations.
type ConflictKind string

const (
	ConflictFileFile     ConflictKind = "file_file"
	ConflictFolderFolder ConflictKind = "dir_dir"
	ConflictFileFolder   ConflictKind = "file_dir"
	ConflictFolderFile   ConflictKind = "dir_file"
)

func classifyConflict(src, existing Entry) ConflictKind {
	switch {
	case src.IsDir() && existing.IsDir():
		return ConflictFolderFolder
	case src.IsDir() && !existing.IsDir():
		return ConflictFolderFile
	case !src.IsDir() && existing.IsDir():
		return ConflictFileFolder
	default:
		return ConflictFileFile
	}
}

// MoveConflict describes a single conflict detected before moving/renaming.
type MoveConflict struct {
	Source       Entry        `json:"source"`
	Existing     *Entry       `json:"existing,omitempty"`
	ConflictKind ConflictKind `json:"conflict_kind"`
	Reason       string       `json:"reason,omitempty"`
}

// MoveConflictError reports preflight conflicts before any mutation is applied.
type MoveConflictError struct {
	Conflicts []MoveConflict
}

func (e *MoveConflictError) Error() string {
	return ErrMoveConflict.Error()
}

func (e *MoveConflictError) Unwrap() error {
	return ErrMoveConflict
}

// Is keeps backwards compatibility with callers checking ErrAlreadyExists.
func (e *MoveConflictError) Is(target error) bool {
	return target == ErrMoveConflict || target == ErrAlreadyExists
}

// MovePlan holds resolved target, planned sources, and preflight conflicts for Mv.
type MovePlan struct {
	Target    Entry
	Planned   []Entry
	Conflicts []MoveConflict
}

type resolvedSource struct {
	entry Entry
	path  string
}

func (s *Session) planMvResolved(ctx context.Context, targetDir string, sources ...string) (MovePlan, []resolvedSource, error) {
	target, err := s.resolveTargetDir(ctx, targetDir)
	if err != nil {
		return MovePlan{}, nil, err
	}
	targetEntries, err := s.listDirCached(ctx, target)
	if err != nil {
		return MovePlan{}, nil, err
	}
	existingByName := make(map[string]Entry, len(targetEntries))
	for _, e := range targetEntries {
		existingByName[e.Name] = e
	}

	plan := MovePlan{
		Target:  target,
		Planned: make([]Entry, 0, len(sources)),
	}
	resolved := make([]resolvedSource, 0, len(sources))
	seenByName := make(map[string]Entry, len(sources))

	for _, src := range sources {
		srcEntry, srcPath, err := s.Resolve(ctx, src)
		if err != nil {
			return MovePlan{}, nil, err
		}
		if srcEntry.ID == s.root.ID {
			return MovePlan{}, nil, ErrInvalidPath
		}
		if srcEntry.ParentID != target.ID {
			if existing, ok := existingByName[srcEntry.Name]; ok {
				existingCopy := existing
				plan.Conflicts = append(plan.Conflicts, MoveConflict{
					Source:       srcEntry,
					Existing:     &existingCopy,
					ConflictKind: classifyConflict(srcEntry, existing),
					Reason:       "target already contains an entry with the same name",
				})
				continue
			}
		}
		if prev, ok := seenByName[srcEntry.Name]; ok {
			prevCopy := prev
			plan.Conflicts = append(plan.Conflicts, MoveConflict{
				Source:       srcEntry,
				Existing:     &prevCopy,
				ConflictKind: classifyConflict(srcEntry, prev),
				Reason:       "duplicate source basename in batch",
			})
			continue
		}
		seenByName[srcEntry.Name] = srcEntry
		plan.Planned = append(plan.Planned, srcEntry)
		resolved = append(resolved, resolvedSource{entry: srcEntry, path: srcPath})
	}
	return plan, resolved, nil
}

// PlanMv validates sources against targetDir and reports conflicts without mutating.
func (s *Session) PlanMv(ctx context.Context, targetDir string, sources ...string) (MovePlan, error) {
	plan, _, err := s.planMvResolved(ctx, targetDir, sources...)
	return plan, err
}

func (s *Session) Mv(ctx context.Context, targetDir string, sources ...string) ([]Entry, error) {
	plan, resolved, err := s.planMvResolved(ctx, targetDir, sources...)
	if err != nil {
		return nil, err
	}
	if len(plan.Conflicts) > 0 {
		return nil, &MoveConflictError{Conflicts: plan.Conflicts}
	}

	results := make([]Entry, 0, len(resolved))
	affectedDirIDs := make(map[string]struct{})
	defer func() {
		if len(affectedDirIDs) > 0 {
			s.invalidateCachedDirSet(affectedDirIDs)
		}
	}()

	if bm, ok := s.driver.(BatchMover); ok {
		for start := 0; start < len(resolved); start += DefaultBatchChunkSize {
			end := start + DefaultBatchChunkSize
			if end > len(resolved) {
				end = len(resolved)
			}
			chunk := resolved[start:end]
			ids := make([]string, len(chunk))
			for i, r := range chunk {
				ids[i] = r.entry.ID
			}
			if err := bm.MoveBatch(ctx, plan.Target.ID, ids); err != nil {
				if len(results) > 0 {
					return results, &PartialError{Err: err, FailedAt: chunk[0].path, Applied: results}
				}
				return results, err
			}
			for _, r := range chunk {
				moved := r.entry
				moved.ParentID = plan.Target.ID
				affectedDirIDs[r.entry.ParentID] = struct{}{}
				affectedDirIDs[plan.Target.ID] = struct{}{}
				results = append(results, moved)
				s.invalidateCwdIfAffected(r.entry.ID, r.path)
			}
		}
		return results, nil
	}

	for _, r := range resolved {
		moved, err := s.driver.Move(ctx, plan.Target.ID, r.entry.ID)
		if err != nil {
			if len(results) > 0 {
				return results, &PartialError{Err: err, FailedAt: r.path, Applied: results}
			}
			return results, err
		}
		affectedDirIDs[r.entry.ParentID] = struct{}{}
		affectedDirIDs[plan.Target.ID] = struct{}{}
		results = append(results, moved)
		// If cwd or an ancestor was moved, invalidate to root.
		s.invalidateCwdIfAffected(r.entry.ID, r.path)
	}
	return results, nil
}

func (s *Session) Cp(ctx context.Context, targetDir string, sources ...string) error {
	target, err := s.resolveTargetDir(ctx, targetDir)
	if err != nil {
		return err
	}

	type resolvedCopyTarget struct {
		raw   string
		entry Entry
	}
	resolved := make([]resolvedCopyTarget, 0, len(sources))
	for _, src := range sources {
		if id, ok := ParseEntryIDRef(src); ok {
			if id == s.root.ID {
				return ErrInvalidPath
			}
			if e, hit := s.findCachedEntryByID(id); hit {
				resolved = append(resolved, resolvedCopyTarget{raw: src, entry: e})
			} else {
				resolved = append(resolved, resolvedCopyTarget{raw: src, entry: Entry{ID: id}})
			}
			continue
		}
		srcEntry, _, err := s.Resolve(ctx, src)
		if err != nil {
			return err
		}
		if srcEntry.ID == s.root.ID {
			return ErrInvalidPath
		}
		resolved = append(resolved, resolvedCopyTarget{raw: src, entry: srcEntry})
	}

	copied := make([]Entry, 0, len(resolved))
	affectedDirIDs := make(map[string]struct{})
	defer func() {
		if len(affectedDirIDs) > 0 {
			s.invalidateCachedDirSet(affectedDirIDs)
		}
	}()

	if bc, ok := s.driver.(BatchCopier); ok {
		for start := 0; start < len(resolved); start += DefaultBatchChunkSize {
			end := start + DefaultBatchChunkSize
			if end > len(resolved) {
				end = len(resolved)
			}
			chunk := resolved[start:end]
			ids := make([]string, len(chunk))
			for i, item := range chunk {
				ids[i] = item.entry.ID
			}
			if err := bc.CopyBatch(ctx, target.ID, ids); err != nil {
				if len(copied) > 0 {
					return &PartialError{Err: err, FailedAt: chunk[0].raw, Applied: copied}
				}
				return err
			}
			for _, item := range chunk {
				copied = append(copied, item.entry)
			}
			affectedDirIDs[target.ID] = struct{}{}
		}
		return nil
	}

	for _, item := range resolved {
		if err := s.driver.Copy(ctx, target.ID, item.entry.ID); err != nil {
			if len(copied) > 0 {
				return &PartialError{Err: err, FailedAt: item.raw, Applied: copied}
			}
			return err
		}
		copied = append(copied, item.entry)
		affectedDirIDs[target.ID] = struct{}{}
	}
	return nil
}

type resolvedRmTarget struct {
	raw   string
	path  string
	entry Entry
}

func (s *Session) resolveRmTargets(ctx context.Context, statUncachedIDs bool, targets ...string) ([]resolvedRmTarget, bool, error) {
	seen := make(map[string]struct{}, len(targets))
	resolved := make([]resolvedRmTarget, 0, len(targets))
	needClearScope := false

	for _, target := range targets {
		if id, ok := ParseEntryIDRef(target); ok {
			if id == s.root.ID {
				return nil, false, ErrInvalidPath
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			if e, hit := s.findCachedEntryByID(id); hit {
				resolved = append(resolved, resolvedRmTarget{raw: target, path: "id:" + id, entry: e})
			} else if statUncachedIDs {
				e, err := s.driver.Stat(ctx, id)
				if err != nil {
					return nil, false, err
				}
				resolved = append(resolved, resolvedRmTarget{raw: target, path: "id:" + id, entry: e})
			} else {
				resolved = append(resolved, resolvedRmTarget{raw: target, path: "id:" + id, entry: Entry{ID: id}})
				needClearScope = true
			}
			continue
		}
		entry, entryPath, err := s.Resolve(ctx, target)
		if err != nil {
			return nil, false, err
		}
		if entry.ID == s.root.ID {
			return nil, false, ErrInvalidPath
		}
		if _, dup := seen[entry.ID]; dup {
			continue
		}
		seen[entry.ID] = struct{}{}
		resolved = append(resolved, resolvedRmTarget{raw: target, path: entryPath, entry: entry})
	}
	return resolved, needClearScope, nil
}

// PlanRm resolves and deduplicates deletion targets without mutating.
func (s *Session) PlanRm(ctx context.Context, targets ...string) ([]Entry, error) {
	resolved, _, err := s.resolveRmTargets(ctx, true, targets...)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(resolved))
	for _, item := range resolved {
		entries = append(entries, item.entry)
	}
	return entries, nil
}

func (s *Session) RmEntries(ctx context.Context, targets ...string) ([]Entry, error) {
	// Phase 1: resolve all targets before mutating so a late invalid path
	// aborts with zero side effects and cached listings do not expire mid-delete.
	resolved, needClearScope, err := s.resolveRmTargets(ctx, false, targets...)
	if err != nil {
		return nil, err
	}

	deleted := make([]Entry, 0, len(resolved))
	affectedDirIDs := make(map[string]struct{})
	defer func() {
		if len(deleted) == 0 {
			return
		}
		if needClearScope {
			s.Refresh()
			return
		}
		if len(affectedDirIDs) > 0 {
			s.invalidateCachedDirSet(affectedDirIDs)
		}
	}()

	if bd, ok := s.driver.(BatchDeleter); ok {
		for start := 0; start < len(resolved); start += DefaultBatchChunkSize {
			end := start + DefaultBatchChunkSize
			if end > len(resolved) {
				end = len(resolved)
			}
			chunk := resolved[start:end]
			ids := make([]string, len(chunk))
			for i, item := range chunk {
				ids[i] = item.entry.ID
			}
			if err := bd.DeleteBatch(ctx, ids); err != nil {
				if len(deleted) > 0 {
					return deleted, &PartialError{Err: err, FailedAt: chunk[0].raw, Applied: deleted}
				}
				return deleted, err
			}
			for _, item := range chunk {
				affectedDirIDs[item.entry.ParentID] = struct{}{}
				affectedDirIDs[item.entry.ID] = struct{}{}
				if item.entry.IsDir() {
					needClearScope = true
				}
				deleted = append(deleted, item.entry)
				s.invalidateCwdIfAffected(item.entry.ID, item.path)
			}
		}
		return deleted, nil
	}

	for _, item := range resolved {
		if err := s.driver.Delete(ctx, item.entry.ID); err != nil {
			if len(deleted) > 0 {
				return deleted, &PartialError{Err: err, FailedAt: item.raw, Applied: deleted}
			}
			return deleted, err
		}
		affectedDirIDs[item.entry.ParentID] = struct{}{}
		affectedDirIDs[item.entry.ID] = struct{}{}
		if item.entry.IsDir() {
			needClearScope = true
		}
		deleted = append(deleted, item.entry)
		// If cwd or an ancestor was deleted, fall back to root.
		s.invalidateCwdIfAffected(item.entry.ID, item.path)
	}
	return deleted, nil
}

func (s *Session) Rm(ctx context.Context, targets ...string) error {
	_, err := s.RmEntries(ctx, targets...)
	return err
}

// resolveTargetDir resolves a path and ensures it is a directory.
func (s *Session) resolveTargetDir(ctx context.Context, target string) (Entry, error) {
	entry, _, err := s.Resolve(ctx, target)
	if err != nil {
		return Entry{}, err
	}
	if !entry.IsDir() {
		return Entry{}, ErrNotDirectory
	}
	return entry, nil
}

// refreshCwdAfterRename updates cwdPath (and cwd.Name if needed) when the
// renamed entry is cwd itself or an ancestor of cwd.
func (s *Session) refreshCwdAfterRename(renamedID, renamedPath, newName string) {
	if renamedID != "" && len(s.cwdChain) > 0 {
		for idx, id := range s.cwdChain {
			if id != renamedID {
				continue
			}
			segments := splitAbsPath(s.cwdPath)
			if idx < len(segments) {
				segments[idx] = newName
				s.cwdPath = "/" + strings.Join(segments, "/")
				if idx == len(segments)-1 {
					s.cwd.Name = newName
				}
			}
			return
		}
	}
	if renamedPath == "" || renamedPath == "/" || strings.HasPrefix(renamedPath, "id:") {
		return
	}
	isCwdItself := s.cwdPath == renamedPath
	isAncestor := strings.HasPrefix(s.cwdPath, renamedPath+"/")
	if !isCwdItself && !isAncestor {
		return
	}

	parentPath, _ := splitParent(renamedPath)
	var newBase string
	if parentPath == "/" {
		newBase = "/" + newName
	} else {
		newBase = parentPath + "/" + newName
	}
	s.cwdPath = newBase + strings.TrimPrefix(s.cwdPath, renamedPath)

	// Sync cwd.Name only when cwd itself was renamed (check before cwdPath update).
	if isCwdItself {
		s.cwd.Name = newName
	}
}

// invalidateCwdIfAffected resets cwd to root when the affected entry is cwd or an ancestor.
func (s *Session) invalidateCwdIfAffected(affectedID, affectedPath string) {
	if affectedID != "" {
		if affectedID == s.root.ID {
			return
		}
		if s.cwd.ID == affectedID {
			s.cwd = s.root
			s.cwdPath = "/"
			s.cwdChain = nil
			return
		}
		for _, id := range s.cwdChain {
			if id == affectedID {
				s.cwd = s.root
				s.cwdPath = "/"
				s.cwdChain = nil
				return
			}
		}
	}
	if affectedPath == "" || affectedPath == "/" || strings.HasPrefix(affectedPath, "id:") {
		return
	}
	if s.cwdPath == affectedPath || strings.HasPrefix(s.cwdPath, affectedPath+"/") {
		s.cwd = s.root
		s.cwdPath = "/"
		s.cwdChain = nil
	}
}

// validateBaseName checks that name is a valid single-segment basename.
func validateBaseName(name string) error {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return ErrInvalidName
	}
	return nil
}

func (s *Session) lookupChild(ctx context.Context, parent Entry, name string) (Entry, error) {
	entries, err := s.listDirCached(ctx, parent)
	if err != nil {
		return Entry{}, err
	}
	var matched *Entry
	for _, entry := range entries {
		if entry.Name != name {
			continue
		}
		if matched != nil {
			return Entry{}, ErrAmbiguousPath
		}
		copy := entry
		matched = &copy
	}
	if matched == nil {
		return Entry{}, ErrNotFound
	}
	return *matched, nil
}

func (s *Session) listDirCached(ctx context.Context, dir Entry) ([]Entry, error) {
	if !dir.IsDir() {
		return nil, ErrNotDirectory
	}
	if cached, ok := s.listCache[dir.ID]; ok && s.cacheEntryValid(cached) {
		return cloneEntries(cached.entries), nil
	}
	if s.listCacheTTL > 0 && s.cacheStore != nil && s.cacheScope != "" {
		if persisted, ok := s.cacheStore.GetDir(s.cacheScope, dir.ID); ok && !persisted.UpdatedAt.IsZero() {
			now := s.now()
			effectiveExpiry := persisted.UpdatedAt.Add(s.listCacheTTL)
			if nowMax := now.Add(s.listCacheTTL); effectiveExpiry.After(nowMax) {
				effectiveExpiry = nowMax
			}
			if !persisted.ExpiresAt.IsZero() && persisted.ExpiresAt.Before(effectiveExpiry) {
				effectiveExpiry = persisted.ExpiresAt
			}
			if now.Before(effectiveExpiry) {
				s.listCache[dir.ID] = listCacheEntry{
					entries:   cloneEntries(persisted.Entries),
					expiresAt: effectiveExpiry,
				}
				return cloneEntries(persisted.Entries), nil
			}
		}
	}
	entries, err := s.driver.List(ctx, dir.ID)
	if err != nil {
		return nil, err
	}
	if s.listCacheTTL > 0 {
		now := s.now()
		s.listCache[dir.ID] = listCacheEntry{
			entries:   cloneEntries(entries),
			expiresAt: now.Add(s.listCacheTTL),
		}
		if s.cacheStore != nil && s.cacheScope != "" {
			s.cacheStore.SetDir(s.cacheScope, dir.ID, cloneEntries(entries), s.listCacheTTL)
		}
	}
	return cloneEntries(entries), nil
}

func (s *Session) cacheEntryValid(entry listCacheEntry) bool {
	if s.listCacheTTL <= 0 {
		return false
	}
	return s.now().Before(entry.expiresAt)
}

func (s *Session) invalidateCachedDirs(dirIDs ...string) {
	var valid []string
	for _, dirID := range dirIDs {
		if dirID == "" {
			continue
		}
		delete(s.listCache, dirID)
		valid = append(valid, dirID)
	}
	if len(valid) > 0 && s.cacheStore != nil && s.cacheScope != "" {
		s.cacheStore.InvalidateDirs(s.cacheScope, valid...)
	}
}

func (s *Session) invalidateCachedDirSet(dirIDs map[string]struct{}) {
	var valid []string
	for dirID := range dirIDs {
		if dirID == "" {
			continue
		}
		delete(s.listCache, dirID)
		valid = append(valid, dirID)
	}
	if len(valid) > 0 && s.cacheStore != nil && s.cacheScope != "" {
		s.cacheStore.InvalidateDirs(s.cacheScope, valid...)
	}
}

func cloneEntries(entries []Entry) []Entry {
	cloned := make([]Entry, len(entries))
	copy(cloned, entries)
	return cloned
}

func (s *Session) absPath(input string) string {
	if input == "" {
		return s.cwdPath
	}
	if strings.HasPrefix(input, "/") {
		return cleanPath(input)
	}
	return cleanPath(path.Join(s.cwdPath, input))
}

func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	p = path.Clean("/" + strings.TrimPrefix(p, "/"))
	if p == "." {
		return "/"
	}
	return p
}

func splitAbsPath(absPath string) []string {
	if absPath == "/" {
		return nil
	}
	return strings.Split(strings.Trim(absPath, "/"), "/")
}

func splitParent(absPath string) (string, string) {
	parent := path.Dir(absPath)
	if parent == "." {
		parent = "/"
	}
	return cleanPath(parent), path.Base(absPath)
}

// rawBaseName extracts the last path segment from the raw (uncleaned) input,
// without trimming trailing slashes. Used to detect "", ".", ".." before
// path.Clean normalises them away.
func rawBaseName(p string) string {
	idx := strings.LastIndex(p, "/")
	if idx < 0 {
		return p
	}
	return p[idx+1:]
}
