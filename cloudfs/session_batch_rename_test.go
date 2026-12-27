package cloudfs

import (
	"context"
	"errors"
	"testing"
)

type batchRenameFakeDriver struct {
	*fakeDriver
	calls []map[string]string
}

func (d *batchRenameFakeDriver) BatchRename(_ context.Context, nameMap map[string]string) error {
	cp := make(map[string]string, len(nameMap))
	for k, v := range nameMap {
		cp[k] = v
	}
	d.calls = append(d.calls, cp)
	for id, newName := range nameMap {
		e, ok := d.entries[id]
		if !ok {
			return ErrNotFound
		}
		e.Name = newName
		d.entries[id] = e
	}
	return nil
}

func TestMkdirAllCreatesNestedAndReusesExisting(t *testing.T) {
	ctx := context.Background()
	d := newFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	entry, err := s.MkdirAll(ctx, "/anime/2026/winter")
	if err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if entry.Name != "winter" || !entry.IsDir() {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	again, err := s.MkdirAll(ctx, "/anime/2026/winter")
	if err != nil || again.ID != entry.ID {
		t.Fatalf("expected idempotent reuse, got %+v err=%v", again, err)
	}
	if _, err := s.MkdirAll(ctx, "/notes.txt/child"); !errors.Is(err, ErrNotDirectory) {
		t.Fatalf("expected ErrNotDirectory, got %v", err)
	}
}

func TestPlanMvClassifiesConflicts(t *testing.T) {
	ctx := context.Background()
	d := newFakeDriver()
	// Add /notes.txt inside /anime as a directory to trigger file_dir conflict.
	d.entries["10"] = Entry{ID: "10", ParentID: "1", Name: "notes.txt", Type: EntryTypeDirectory}
	d.children["1"] = append(d.children["1"], "10")
	d.children["10"] = []string{}

	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	plan, err := s.PlanMv(ctx, "/anime", "/notes.txt")
	if err != nil {
		t.Fatalf("PlanMv: %v", err)
	}
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].ConflictKind != ConflictFileFolder {
		t.Fatalf("expected file_dir conflict, got %+v", plan.Conflicts)
	}

	_, err = s.Mv(ctx, "/anime", "/notes.txt")
	if !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("expected ErrMoveConflict, got %v", err)
	}
}

func TestBatchRenameConflictsExcludedFromPlanAndRollback(t *testing.T) {
	ctx := context.Background()
	fd := newFakeDriver()
	fd.entries["20"] = Entry{ID: "20", ParentID: "1", Name: "a.mkv", Type: EntryTypeFile}
	fd.entries["21"] = Entry{ID: "21", ParentID: "1", Name: "b.mkv", Type: EntryTypeFile}
	fd.entries["22"] = Entry{ID: "22", ParentID: "1", Name: "c.mkv", Type: EntryTypeFile}
	fd.entries["23"] = Entry{ID: "23", ParentID: "1", Name: "e.mkv", Type: EntryTypeFile}
	fd.entries["24"] = Entry{ID: "24", ParentID: "1", Name: "g.mkv", Type: EntryTypeFile}
	fd.entries["25"] = Entry{ID: "25", ParentID: "1", Name: "h.mkv", Type: EntryTypeFile}
	fd.children["1"] = append(fd.children["1"], "20", "21", "22", "23", "24", "25")
	d := &batchRenameFakeDriver{fakeDriver: fd}

	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	inputs := []BatchRenameInput{
		{Path: "/anime/a.mkv", NewName: "b.mkv"}, // cycle with b.mkv
		{Path: "/anime/b.mkv", NewName: "a.mkv"}, // cycle with a.mkv
		{Path: "/anime/c.mkv", NewName: "z.mkv"}, // valid
		{Path: "/anime/e.mkv", NewName: "z.mkv"}, // duplicate target name
		{Path: "/anime/g.mkv", NewName: "h.mkv"}, // target already exists
	}

	dry, err := s.BatchRename(ctx, inputs, true)
	if err != nil {
		t.Fatalf("dry-run BatchRename: %v", err)
	}
	if len(d.calls) != 0 {
		t.Fatalf("dry-run should not call driver, calls=%d", len(d.calls))
	}
	if len(dry.Conflicts) != 4 {
		t.Fatalf("expected 4 conflicts, got %+v", dry.Conflicts)
	}
	if len(dry.Planned) != 1 || dry.Planned[0].ID != "22" {
		t.Fatalf("expected only non-conflicting item planned, got %+v", dry.Planned)
	}
	if len(dry.Rollback) != 1 || dry.Rollback["22"] != "c.mkv" {
		t.Fatalf("expected only non-conflicting item in rollback, got %+v", dry.Rollback)
	}
	for _, item := range dry.Planned {
		if item.ID != "22" {
			t.Fatalf("conflicting item leaked into planned: %+v", item)
		}
	}

	allConflicting := []BatchRenameInput{
		{Path: "/anime/a.mkv", NewName: "b.mkv"},
		{Path: "/anime/b.mkv", NewName: "a.mkv"},
	}
	res, err := s.BatchRename(ctx, allConflicting, false)
	if !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("expected ErrMoveConflict, got %v", err)
	}
	if len(d.calls) != 0 {
		t.Fatalf("conflicting batch should not call driver, calls=%d", len(d.calls))
	}
	if len(res.Planned) != 0 || len(res.Rollback) != 0 {
		t.Fatalf("expected no planned/rollback items, got planned=%+v rollback=%+v", res.Planned, res.Rollback)
	}
}

type searchCountingFakeDriver struct {
	*fakeDriver
	searchCalls int
}

func (d *searchCountingFakeDriver) Search(ctx context.Context, dirID, keyword string, opts SearchOptions) ([]Entry, error) {
	d.searchCalls++
	return d.fakeDriver.Search(ctx, dirID, keyword, opts)
}

func TestApplySearchMovePlanExecutesWithoutResearch(t *testing.T) {
	ctx := context.Background()
	d := &searchCountingFakeDriver{fakeDriver: newFakeDriver()}
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	plan, err := s.PlanSearchMove(ctx, "/anime", "episode", "/", SearchOptions{})
	if err != nil {
		t.Fatalf("PlanSearchMove: %v", err)
	}
	if len(plan.Planned) != 2 || d.searchCalls != 1 {
		t.Fatalf("unexpected plan=%+v searchCalls=%d", plan, d.searchCalls)
	}

	moved, err := s.ApplySearchMovePlan(ctx, plan)
	if err != nil {
		t.Fatalf("ApplySearchMovePlan: %v", err)
	}
	if len(moved) != 2 {
		t.Fatalf("expected 2 moved entries, got %+v", moved)
	}
	if d.searchCalls != 1 {
		t.Fatalf("ApplySearchMovePlan re-searched: %d calls", d.searchCalls)
	}
	for _, entry := range moved {
		if entry.ParentID != "0" {
			t.Fatalf("expected moved entry under root, got %+v", entry)
		}
	}
}

func TestApplySearchMovePlanRejectsConflicts(t *testing.T) {
	ctx := context.Background()
	fd := newFakeDriver()
	fd.entries["6"] = Entry{ID: "6", ParentID: "0", Name: "episode.mkv", Type: EntryTypeFile}
	fd.children["0"] = append(fd.children["0"], "6")
	d := &searchCountingFakeDriver{fakeDriver: fd}
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	plan, err := s.PlanSearchMove(ctx, "/anime", "episode", "/", SearchOptions{})
	if err != nil {
		t.Fatalf("PlanSearchMove: %v", err)
	}
	if len(plan.Conflicts) == 0 {
		t.Fatalf("expected conflicts, got plan=%+v", plan)
	}
	moved, err := s.ApplySearchMovePlan(ctx, plan)
	if !errors.Is(err, ErrMoveConflict) || len(moved) != 0 {
		t.Fatalf("expected ErrMoveConflict with no moves, moved=%+v err=%v", moved, err)
	}
	if d.searchCalls != 1 {
		t.Fatalf("ApplySearchMovePlan re-searched: %d calls", d.searchCalls)
	}
}

func TestMkdirAllReusesCachedListCalls(t *testing.T) {
	ctx := context.Background()
	d := newCountingFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	if _, err := s.MkdirAll(ctx, "/anime/2026/winter"); err != nil {
		t.Fatalf("MkdirAll winter: %v", err)
	}
	if got := d.listCalls["0"]; got != 1 {
		t.Fatalf("expected root list once via cache, got %d", got)
	}
	if _, err := s.MkdirAll(ctx, "/anime/2026/spring"); err != nil {
		t.Fatalf("MkdirAll spring: %v", err)
	}
	if got := d.listCalls["0"]; got != 1 {
		t.Fatalf("expected root list reused from cache, got %d", got)
	}

	animeBefore := d.listCalls["1"]
	if _, err := s.Ls(ctx, "/anime"); err != nil {
		t.Fatalf("Ls(/anime): %v", err)
	}
	if got := d.listCalls["1"]; got != animeBefore {
		t.Fatalf("expected /anime listing reused from cache, before=%d after=%d", animeBefore, got)
	}
}

func TestBatchRenameDryRunCycleAndRollback(t *testing.T) {
	ctx := context.Background()
	fd := newFakeDriver()
	fd.entries["20"] = Entry{ID: "20", ParentID: "1", Name: "a.mkv", Type: EntryTypeFile}
	fd.entries["21"] = Entry{ID: "21", ParentID: "1", Name: "b.mkv", Type: EntryTypeFile}
	fd.children["1"] = append(fd.children["1"], "20", "21")
	d := &batchRenameFakeDriver{fakeDriver: fd}

	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	// Cycle detection: a.mkv -> b.mkv, b.mkv -> a.mkv.
	cycleInputs := []BatchRenameInput{
		{Path: "/anime/a.mkv", NewName: "b.mkv"},
		{Path: "/anime/b.mkv", NewName: "a.mkv"},
	}
	res, err := s.BatchRename(ctx, cycleInputs, false)
	if !errors.Is(err, ErrMoveConflict) || len(res.Conflicts) == 0 || len(d.calls) != 0 {
		t.Fatalf("expected cycle conflict without driver call, res=%+v err=%v calls=%d", res, err, len(d.calls))
	}

	// Normal rename + rollback.
	inputs := []BatchRenameInput{
		{Path: "/anime/a.mkv", NewName: "ep01.mkv"},
		{ID: "21", NewName: "ep02.mkv"},
		{Path: "/anime/episode.mkv", NewName: "episode.mkv"}, // unchanged -> skipped
	}
	dry, err := s.BatchRename(ctx, inputs, true)
	if err != nil || len(dry.Planned) != 2 || len(dry.Skipped) != 1 || len(d.calls) != 0 {
		t.Fatalf("unexpected dry-run result: %+v err=%v calls=%d", dry, err, len(d.calls))
	}

	applied, err := s.BatchRename(ctx, inputs, false)
	if err != nil || len(applied.Applied) != 2 || len(d.calls) != 1 {
		t.Fatalf("unexpected apply result: %+v err=%v calls=%d", applied, err, len(d.calls))
	}
	if applied.Rollback["20"] != "a.mkv" || applied.Rollback["21"] != "b.mkv" {
		t.Fatalf("unexpected rollback map: %+v", applied.Rollback)
	}
}
