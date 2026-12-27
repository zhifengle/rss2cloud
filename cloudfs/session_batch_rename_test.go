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
