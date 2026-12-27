package cloudfs

import (
	"context"
	"errors"
	"testing"
)

func TestRmEntriesReturnsPartialError(t *testing.T) {
	ctx := context.Background()
	d := newFakeDriver()

	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	deleted, err := s.RmEntries(ctx, "/notes.txt", "/missing.txt")
	if err == nil {
		t.Fatal("expected error for missing second target")
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	var partial *PartialError
	if !errors.As(err, &partial) {
		t.Fatalf("expected PartialError, got %T: %v", err, err)
	}
	if partial.FailedAt != "/missing.txt" || len(partial.Applied) != 1 || len(deleted) != 1 || deleted[0].Name != "notes.txt" {
		t.Fatalf("unexpected partial error: %+v deleted=%+v", partial, deleted)
	}
}

type failOnSecondMoveDriver struct {
	*fakeDriver
	moves int
}

func (d *failOnSecondMoveDriver) Move(ctx context.Context, targetDirID, entryID string) (Entry, error) {
	d.moves++
	if d.moves == 2 {
		return Entry{}, ErrProviderFailure
	}
	return d.fakeDriver.Move(ctx, targetDirID, entryID)
}

func TestMvReturnsPartialError(t *testing.T) {
	ctx := context.Background()
	fd := newFakeDriver()
	fd.entries["20"] = Entry{ID: "20", ParentID: "0", Name: "extra.txt", Type: EntryTypeFile}
	fd.children["0"] = append(fd.children["0"], "20")
	d := &failOnSecondMoveDriver{fakeDriver: fd}

	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	moved, err := s.Mv(ctx, "/anime", "/notes.txt", "/extra.txt")
	if err == nil {
		t.Fatal("expected error for second move failure")
	}
	if !errors.Is(err, ErrProviderFailure) {
		t.Fatalf("expected ErrProviderFailure, got %v", err)
	}
	var partial *PartialError
	if !errors.As(err, &partial) {
		t.Fatalf("expected PartialError, got %T: %v", err, err)
	}
	if partial.FailedAt != "/extra.txt" || len(partial.Applied) != 1 || len(moved) != 1 {
		t.Fatalf("unexpected partial error: %+v moved=%+v", partial, moved)
	}
}
