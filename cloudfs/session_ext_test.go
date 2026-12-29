package cloudfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

type extFakeDriver struct {
	*fakeDriver
	uploaded   []Entry
	linkResult LinkResult
}

func newExtFakeDriver() *extFakeDriver {
	return &extFakeDriver{
		fakeDriver: newFakeDriver(),
		linkResult: LinkResult{
			Kind:           LinkKindDownload,
			URL:            "https://cdn.example.com/file",
			Headers:        map[string]string{"User-Agent": "ua", "Cookie": "UID=secret"},
			RequiresCookie: true,
		},
	}
}

func (d *extFakeDriver) GetLink(_ context.Context, entry Entry, kind LinkKind) (LinkResult, error) {
	res := d.linkResult
	res.Kind = kind
	res.FileName = entry.Name
	return res, nil
}

func (d *extFakeDriver) Upload(_ context.Context, parentID, name string, size int64, r io.Reader) (Entry, error) {
	data, _ := io.ReadAll(r)
	e := Entry{ID: "u1", ParentID: parentID, Name: name, Type: EntryTypeFile, Size: int64(len(data))}
	d.entries[e.ID] = e
	d.children[parentID] = append(d.children[parentID], e.ID)
	d.uploaded = append(d.uploaded, e)
	return e, nil
}

func TestSessionExtCapabilities(t *testing.T) {
	ctx := context.Background()
	d := newExtFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	// Link rejects directory
	if _, _, err := s.GetLink(ctx, "/anime", LinkKindDownload); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for dir link, got %v", err)
	}
	_, link, err := s.GetLink(ctx, "/notes.txt", LinkKindDownload)
	if err != nil || link.URL == "" {
		t.Fatalf("GetLink: %+v err=%v", link, err)
	}

	// Upload rejects empty and succeeds for non-empty
	if _, err := s.Upload(ctx, "/anime", "empty.txt", 0, bytes.NewReader(nil)); !errors.Is(err, ErrUploadNothing) {
		t.Fatalf("expected ErrUploadNothing, got %v", err)
	}
	entry, err := s.Upload(ctx, "/anime", "new.txt", 5, bytes.NewReader([]byte("hello")))
	if err != nil || entry.Name != "new.txt" || entry.Size != 5 {
		t.Fatalf("Upload: %+v err=%v", entry, err)
	}
}

type batchFakeDriver struct {
	*fakeDriver
	deleteBatches [][]string
	moveBatches   [][]string
	copyBatches   [][]string
	statCalls     int
	listCalls     map[string]int
	failBatchAt   int
}

func newBatchFakeDriver() *batchFakeDriver {
	return &batchFakeDriver{
		fakeDriver: newFakeDriver(),
		listCalls:  make(map[string]int),
	}
}

func (d *batchFakeDriver) Stat(ctx context.Context, id string) (Entry, error) {
	d.statCalls++
	return d.fakeDriver.Stat(ctx, id)
}

func (d *batchFakeDriver) List(ctx context.Context, dirID string) ([]Entry, error) {
	d.listCalls[dirID]++
	return d.fakeDriver.List(ctx, dirID)
}

func (d *batchFakeDriver) DeleteBatch(_ context.Context, ids []string) error {
	cp := append([]string(nil), ids...)
	d.deleteBatches = append(d.deleteBatches, cp)
	if d.failBatchAt > 0 && len(d.deleteBatches) == d.failBatchAt {
		return ErrProviderFailure
	}
	for _, id := range ids {
		e, ok := d.entries[id]
		if !ok {
			continue
		}
		delete(d.entries, id)
		d.children[e.ParentID] = removeID(d.children[e.ParentID], id)
	}
	return nil
}

func (d *batchFakeDriver) MoveBatch(_ context.Context, targetDirID string, ids []string) error {
	cp := append([]string(nil), ids...)
	d.moveBatches = append(d.moveBatches, cp)
	for _, id := range ids {
		e, ok := d.entries[id]
		if !ok {
			return ErrNotFound
		}
		d.children[e.ParentID] = removeID(d.children[e.ParentID], id)
		d.children[targetDirID] = append(d.children[targetDirID], id)
		e.ParentID = targetDirID
		d.entries[id] = e
	}
	return nil
}

func (d *batchFakeDriver) CopyBatch(_ context.Context, _ string, ids []string) error {
	cp := append([]string(nil), ids...)
	d.copyBatches = append(d.copyBatches, cp)
	for _, id := range ids {
		if _, ok := d.entries[id]; !ok {
			return ErrNotFound
		}
	}
	return nil
}

func TestParseEntryIDRef(t *testing.T) {
	if id, ok := ParseEntryIDRef("id:12345"); !ok || id != "12345" {
		t.Fatalf("expected (12345, true), got (%q, %v)", id, ok)
	}
	for _, bad := range []string{"id:", "id:abc", "/id:123", "./id:123", "123"} {
		if _, ok := ParseEntryIDRef(bad); ok {
			t.Fatalf("expected false for %q", bad)
		}
	}
}

func TestRmBatchResolvesFirstChunkingAndPartialError(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	// Missing last path must abort BEFORE deleting anything.
	if _, err := s.RmEntries(ctx, "/notes.txt", "/missing.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if len(d.deleteBatches) != 0 {
		t.Fatalf("expected zero delete batches on pre-resolve failure, got %v", d.deleteBatches)
	}

	// Direct id:<fid> delete skips both List and Stat.
	d.statCalls = 0
	if _, err := s.RmEntries(ctx, "id:2", "id:4"); err != nil {
		t.Fatalf("RmEntries id refs: %v", err)
	}
	if d.statCalls != 0 || len(d.deleteBatches) != 1 || len(d.deleteBatches[0]) != 2 {
		t.Fatalf("unexpected direct id delete: statCalls=%d batches=%v", d.statCalls, d.deleteBatches)
	}

	// Chunking >50 items and PartialError on batch 2.
	d2 := newBatchFakeDriver()
	d2.failBatchAt = 2
	targets := make([]string, 0, 55)
	for i := 0; i < 55; i++ {
		id := fmt.Sprintf("%d", 1000+i)
		d2.entries[id] = Entry{ID: id, ParentID: "1", Name: fmt.Sprintf("f%d.mkv", i), Type: EntryTypeFile}
		d2.children["1"] = append(d2.children["1"], id)
		targets = append(targets, "id:"+id)
	}
	s2, _ := NewSession(ctx, d2)
	deleted, err := s2.RmEntries(ctx, targets...)
	var pe *PartialError
	if !errors.As(err, &pe) {
		t.Fatalf("expected PartialError, got %v", err)
	}
	if len(deleted) != 50 || len(d2.deleteBatches) != 2 || len(d2.deleteBatches[0]) != 50 || len(d2.deleteBatches[1]) != 5 {
		t.Fatalf("unexpected chunked partial delete: deleted=%d batches=%d", len(deleted), len(d2.deleteBatches))
	}
}

func TestMvCpAndFlattenUseBatchWithoutExtraStats(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	d.entries["10"] = Entry{ID: "10", ParentID: "1", Name: "ep1.mkv", Type: EntryTypeFile}
	d.entries["11"] = Entry{ID: "11", ParentID: "1", Name: "ep2.mkv", Type: EntryTypeFile}
	d.entries["12"] = Entry{ID: "12", ParentID: "3", Name: "ep3.mkv", Type: EntryTypeFile}
	d.children["1"] = append(d.children["1"], "10", "11")
	d.children["3"] = append(d.children["3"], "12")
	s, _ := NewSession(ctx, d)

	// Batch Cp with id:<fid> avoids Stat.
	if err := s.Cp(ctx, "id:0", "id:10", "id:11"); err != nil {
		t.Fatalf("Cp batch: %v", err)
	}
	if d.statCalls != 0 || len(d.copyBatches) != 1 || len(d.copyBatches[0]) != 2 {
		t.Fatalf("unexpected Cp batch: stat=%d batches=%v", d.statCalls, d.copyBatches)
	}

	// Batch Mv avoids extra Stat calls.
	moved, err := s.Mv(ctx, "/", "/anime/ep1.mkv", "/anime/ep2.mkv")
	if err != nil || len(moved) != 2 {
		t.Fatalf("Mv batch: moved=%+v err=%v", moved, err)
	}
	if d.statCalls != 0 || len(d.moveBatches) != 1 || len(d.moveBatches[0]) != 2 {
		t.Fatalf("unexpected Mv batch: stat=%d batches=%v", d.statCalls, d.moveBatches)
	}

	// Flatten moves files in batch and deletes emptied dirs in batch.
	d.moveBatches = nil
	d.deleteBatches = nil
	res, err := s.Flatten(ctx, "/anime", FlattenOptions{})
	if err != nil {
		t.Fatalf("Flatten batch: %v", err)
	}
	if len(res.Moved) != 2 || len(d.moveBatches) != 1 || len(d.moveBatches[0]) != 2 {
		t.Fatalf("unexpected Flatten move batches: moved=%d batches=%v", len(res.Moved), d.moveBatches)
	}
	if len(res.RemovedDirs) != 1 || len(d.deleteBatches) != 1 {
		t.Fatalf("unexpected Flatten delete batches: removed=%d batches=%v", len(res.RemovedDirs), d.deleteBatches)
	}
}

type memDirCacheItem struct {
	entries   []Entry
	updatedAt time.Time
	expiresAt time.Time
}

type memDirCacheStore struct {
	data map[string]map[string]memDirCacheItem
	now  func() time.Time
}

func newMemDirCacheStore() *memDirCacheStore {
	return &memDirCacheStore{
		data: make(map[string]map[string]memDirCacheItem),
		now:  time.Now,
	}
}

func (m *memDirCacheStore) GetDir(scope, dirID string) (CachedDirListing, bool) {
	sc, ok := m.data[scope]
	if !ok {
		return CachedDirListing{}, false
	}
	item, ok := sc[dirID]
	if !ok || !m.now().Before(item.expiresAt) {
		return CachedDirListing{}, false
	}
	return CachedDirListing{
		Entries:   cloneEntries(item.entries),
		UpdatedAt: item.updatedAt,
		ExpiresAt: item.expiresAt,
	}, true
}

func (m *memDirCacheStore) SetDir(scope, dirID string, entries []Entry, ttl time.Duration) {
	if ttl <= 0 {
		m.InvalidateDirs(scope, dirID)
		return
	}
	if _, ok := m.data[scope]; !ok {
		m.data[scope] = make(map[string]memDirCacheItem)
	}
	now := m.now()
	m.data[scope][dirID] = memDirCacheItem{
		entries:   cloneEntries(entries),
		updatedAt: now,
		expiresAt: now.Add(ttl),
	}
}

func (m *memDirCacheStore) InvalidateDirs(scope string, dirIDs ...string) {
	sc := m.data[scope]
	for _, id := range dirIDs {
		delete(sc, id)
	}
}

func (m *memDirCacheStore) ClearScope(scope string) {
	delete(m.data, scope)
}

func (m *memDirCacheStore) FindEntryByID(scope, entryID string, maxAge time.Duration) (Entry, bool) {
	if maxAge <= 0 {
		return Entry{}, false
	}
	now := m.now()
	for _, item := range m.data[scope] {
		if !now.Before(item.expiresAt) {
			continue
		}
		if item.updatedAt.IsZero() || !now.Before(item.updatedAt.Add(maxAge)) {
			continue
		}
		for _, e := range item.entries {
			if e.ID == entryID {
				return e, true
			}
		}
	}
	return Entry{}, false
}

func TestSessionDirCacheStoreCrossSessionHitAndInvalidation(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	store := newMemDirCacheStore()

	s1, _ := NewSession(ctx, d)
	s1.SetDirCacheStore(store, "115:u1:0")
	if _, err := s1.Ls(ctx, "/anime"); err != nil {
		t.Fatalf("s1.Ls: %v", err)
	}
	if d.listCalls["0"] != 1 || d.listCalls["1"] != 1 {
		t.Fatalf("unexpected initial list calls: %v", d.listCalls)
	}

	// Second fresh session reuses persisted cache with 0 API calls.
	s2, _ := NewSession(ctx, d)
	s2.SetDirCacheStore(store, "115:u1:0")
	if _, err := s2.Ls(ctx, "/anime"); err != nil {
		t.Fatalf("s2.Ls: %v", err)
	}
	if d.listCalls["0"] != 1 || d.listCalls["1"] != 1 {
		t.Fatalf("expected cross-session cache hit, got %v", d.listCalls)
	}

	// id:<fid> resolves from persisted cache with 0 Stat calls.
	e, _, err := s2.Resolve(ctx, "id:2")
	if err != nil || e.Name != "notes.txt" || d.statCalls != 0 {
		t.Fatalf("expected cached id resolve, entry=%+v err=%v statCalls=%d", e, err, d.statCalls)
	}

	// Refresh clears persisted cache scope.
	s2.Refresh()
	if _, err := s2.Ls(ctx, "/"); err != nil {
		t.Fatalf("s2.Ls after refresh: %v", err)
	}
	if d.listCalls["0"] != 2 {
		t.Fatalf("expected root reload after Refresh, got %v", d.listCalls)
	}
}

func TestCdRejectsIDRefAndTracksCwdChainOnMutations(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	if _, err := s.Cd(ctx, "/anime/sub"); err != nil {
		t.Fatalf("Cd(/anime/sub): %v", err)
	}
	if _, err := s.Cd(ctx, "id:1"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for Cd(id:1), got %v", err)
	}
	if s.Pwd() != "/anime/sub" {
		t.Fatalf("Pwd changed after rejected Cd(id:1): %q", s.Pwd())
	}

	// Rename ancestor and cwd by id:<fid>.
	if _, err := s.Rename(ctx, "id:1", "shows"); err != nil {
		t.Fatalf("Rename(id:1): %v", err)
	}
	if s.Pwd() != "/shows/sub" {
		t.Fatalf("expected /shows/sub after renaming ancestor by id, got %q", s.Pwd())
	}
	if _, err := s.Rename(ctx, "id:3", "s2"); err != nil {
		t.Fatalf("Rename(id:3): %v", err)
	}
	if s.Pwd() != "/shows/s2" || s.Cwd().Name != "s2" {
		t.Fatalf("expected /shows/s2 (name s2), got pwd=%q cwd=%+v", s.Pwd(), s.Cwd())
	}

	// Move cwd itself by id:<fid> resets cwd to root.
	if _, err := s.Mv(ctx, "/", "id:3"); err != nil {
		t.Fatalf("Mv(/, id:3): %v", err)
	}
	if s.Pwd() != "/" || s.Cwd().ID != "0" {
		t.Fatalf("expected reset to / after moving cwd by id, got pwd=%q cwd=%+v", s.Pwd(), s.Cwd())
	}

	// Delete ancestor by id:<fid> resets cwd to root.
	d2 := newBatchFakeDriver()
	s2, _ := NewSession(ctx, d2)
	if _, err := s2.Cd(ctx, "/anime/sub"); err != nil {
		t.Fatalf("s2.Cd(/anime/sub): %v", err)
	}
	if _, err := s2.RmEntries(ctx, "id:1"); err != nil {
		t.Fatalf("s2.RmEntries(id:1): %v", err)
	}
	if s2.Pwd() != "/" || s2.Cwd().ID != "0" {
		t.Fatalf("expected reset to / after deleting ancestor by id, got pwd=%q cwd=%+v", s2.Pwd(), s2.Cwd())
	}
}

func TestRootProtectionAcrossMutations(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	for _, target := range []string{"/", "id:0"} {
		if _, err := s.Rename(ctx, target, "renamed"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Rename(%s): expected ErrInvalidPath, got %v", target, err)
		}
		if _, err := s.PlanMv(ctx, "/anime", target); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("PlanMv(%s): expected ErrInvalidPath, got %v", target, err)
		}
		if _, err := s.Mv(ctx, "/anime", target); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Mv(%s): expected ErrInvalidPath, got %v", target, err)
		}
		if err := s.Cp(ctx, "/anime", target); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Cp(%s): expected ErrInvalidPath, got %v", target, err)
		}
		if _, err := s.PlanRm(ctx, target); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("PlanRm(%s): expected ErrInvalidPath, got %v", target, err)
		}
		if _, err := s.RmEntries(ctx, target); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("RmEntries(%s): expected ErrInvalidPath, got %v", target, err)
		}
	}
}

func TestPlanRmDeduplicatesAndMatchesRmEntries(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	planned, err := s.PlanRm(ctx, "/notes.txt", "id:2", "/notes.txt", "/anime/episode.mkv")
	if err != nil {
		t.Fatalf("PlanRm: %v", err)
	}
	if len(planned) != 2 || planned[0].ID != "2" || planned[1].ID != "4" {
		t.Fatalf("unexpected planned: %+v", planned)
	}
	if len(d.deleteBatches) != 0 {
		t.Fatalf("PlanRm must not delete, got batches=%v", d.deleteBatches)
	}
}

func TestRmDirectoryInvalidatesCachedDescendantDirs(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	store := newMemDirCacheStore()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	s.SetDirCacheStore(store, "115:u1:0")

	// Warm cache for /, /anime (id:1), and /anime/sub (id:3).
	if _, err := s.Ls(ctx, "/anime/sub"); err != nil {
		t.Fatalf("Ls(/anime/sub): %v", err)
	}
	if _, err := s.RmEntries(ctx, "/anime"); err != nil {
		t.Fatalf("RmEntries(/anime): %v", err)
	}
	// Simulate provider-side recursive delete so Stat("3") returns ErrNotFound.
	delete(d.entries, "3")
	beforeStats := d.statCalls
	// Cached descendant entry must no longer resolve from memory or persisted cache.
	if _, _, err := s.Resolve(ctx, "id:3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for deleted descendant id:3, got %v", err)
	}
	if d.statCalls != beforeStats+1 {
		t.Fatalf("expected cache miss calling Stat for id:3, before=%d after=%d", beforeStats, d.statCalls)
	}
	if _, ok := store.GetDir("115:u1:0", "3"); ok {
		t.Fatal("expected persisted cache for deleted descendant dir 3 to be cleared")
	}
}

func TestListDirCachedPreservesPersistedExpiry(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	now := time.Now()
	store := newMemDirCacheStore()
	store.now = func() time.Time { return now }

	s1, _ := NewSession(ctx, d)
	s1.now = func() time.Time { return now }
	s1.SetListCacheTTL(30 * time.Second)
	s1.SetDirCacheStore(store, "115:u1:0")
	if _, err := s1.Ls(ctx, "/"); err != nil {
		t.Fatalf("s1.Ls: %v", err)
	}
	if d.listCalls["0"] != 1 {
		t.Fatalf("expected 1 list call, got %d", d.listCalls["0"])
	}

	// Advance clock by 25s; persisted entry has only 5s left.
	now = now.Add(25 * time.Second)
	s2, _ := NewSession(ctx, d)
	s2.now = func() time.Time { return now }
	s2.SetListCacheTTL(30 * time.Second)
	s2.SetDirCacheStore(store, "115:u1:0")
	if _, err := s2.Ls(ctx, "/"); err != nil {
		t.Fatalf("s2.Ls hit: %v", err)
	}
	if d.listCalls["0"] != 1 {
		t.Fatalf("expected persisted cache hit at +25s, got %d", d.listCalls["0"])
	}

	// Advance another 6s (+31s total): memory entry imported from store must expire!
	now = now.Add(6 * time.Second)
	if _, err := s2.Ls(ctx, "/"); err != nil {
		t.Fatalf("s2.Ls after expiry: %v", err)
	}
	if d.listCalls["0"] != 2 {
		t.Fatalf("expected memory entry to expire with persisted TTL at +31s, got %d", d.listCalls["0"])
	}
}

func TestListDirAndIDResolveRespectShorterReaderTTL(t *testing.T) {
	ctx := context.Background()
	d := newBatchFakeDriver()
	t0 := time.Now()
	now := t0
	store := newMemDirCacheStore()
	store.now = func() time.Time { return now }

	// Session 1 populates cache with a 10m TTL.
	s1, _ := NewSession(ctx, d)
	s1.now = func() time.Time { return now }
	s1.SetListCacheTTL(10 * time.Minute)
	s1.SetDirCacheStore(store, "115:u1:0")
	rootEntries, err := s1.Ls(ctx, "/")
	if err != nil {
		t.Fatalf("s1.Ls: %v", err)
	}
	if d.listCalls["0"] != 1 {
		t.Fatalf("expected 1 list call, got %d", d.listCalls["0"])
	}

	// At T0+6s, a 5s reader must miss both Resolve(id:2) and Ls("/").
	now = t0.Add(6 * time.Second)
	s2, _ := NewSession(ctx, d)
	s2.now = func() time.Time { return now }
	s2.SetListCacheTTL(5 * time.Second)
	s2.SetDirCacheStore(store, "115:u1:0")
	if _, _, err := s2.Resolve(ctx, "id:2"); err != nil {
		t.Fatalf("s2.Resolve(id:2): %v", err)
	}
	if d.statCalls != 1 {
		t.Fatalf("expected Resolve(id:2) cache miss at +6s with 5s TTL, statCalls=%d", d.statCalls)
	}
	if _, err := s2.Ls(ctx, "/"); err != nil {
		t.Fatalf("s2.Ls: %v", err)
	}
	if d.listCalls["0"] != 2 {
		t.Fatalf("expected Ls(/) cache miss at +6s with 5s TTL, listCalls=%d", d.listCalls["0"])
	}

	// Partial remaining lifetime: reset with 10m TTL at t1, read at t1+3s with 5s TTL.
	t1 := now
	s1.now = func() time.Time { return t1 }
	store.SetDir("115:u1:0", "0", rootEntries, 10*time.Minute)

	now = t1.Add(3 * time.Second)
	s3, _ := NewSession(ctx, d)
	s3.now = func() time.Time { return now }
	s3.SetListCacheTTL(5 * time.Second)
	s3.SetDirCacheStore(store, "115:u1:0")
	if _, err := s3.Ls(ctx, "/"); err != nil {
		t.Fatalf("s3.Ls hit at +3s: %v", err)
	}
	if d.listCalls["0"] != 2 {
		t.Fatalf("expected cache hit at +3s with 5s TTL, listCalls=%d", d.listCalls["0"])
	}

	// At t1+5s (no sliding renewal), both s3's memory cache and a fresh s4 must miss.
	now = t1.Add(5 * time.Second)
	if _, err := s3.Ls(ctx, "/"); err != nil {
		t.Fatalf("s3.Ls miss at +5s: %v", err)
	}
	if d.listCalls["0"] != 3 {
		t.Fatalf("expected s3 memory cache miss at +5s without sliding renewal, listCalls=%d", d.listCalls["0"])
	}
	// Reset store entry to t1 so s4 verifies persisted-cache expiry independently of s3's rewrite.
	s3Item := store.data["115:u1:0"]["0"]
	s3Item.updatedAt = t1
	store.data["115:u1:0"]["0"] = s3Item
	s4, _ := NewSession(ctx, d)
	s4.now = func() time.Time { return now }
	s4.SetListCacheTTL(5 * time.Second)
	s4.SetDirCacheStore(store, "115:u1:0")
	if _, err := s4.Ls(ctx, "/"); err != nil {
		t.Fatalf("s4.Ls miss at +5s: %v", err)
	}
	if d.listCalls["0"] != 4 {
		t.Fatalf("expected s4 miss at +5s with 5s TTL, listCalls=%d", d.listCalls["0"])
	}

	// Legacy entry with zero UpdatedAt must be treated as a miss.
	item := store.data["115:u1:0"]["0"]
	item.updatedAt = time.Time{}
	store.data["115:u1:0"]["0"] = item
	s5, _ := NewSession(ctx, d)
	s5.now = func() time.Time { return now }
	s5.SetListCacheTTL(10 * time.Minute)
	s5.SetDirCacheStore(store, "115:u1:0")
	if _, err := s5.Ls(ctx, "/"); err != nil {
		t.Fatalf("s5.Ls legacy miss: %v", err)
	}
	if d.listCalls["0"] != 5 {
		t.Fatalf("expected cache miss for zero UpdatedAt entry, listCalls=%d", d.listCalls["0"])
	}
}
