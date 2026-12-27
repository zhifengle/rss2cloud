package cloudfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

type extFakeDriver struct {
	*fakeDriver
	stars      map[string]bool
	labels     []Label
	nextLblID  int
	entryLbls  map[string][]string
	uploaded   []Entry
	linkResult LinkResult

	listLabelsCalls int
}

func newExtFakeDriver() *extFakeDriver {
	return &extFakeDriver{
		fakeDriver: newFakeDriver(),
		stars:      make(map[string]bool),
		labels:     []Label{{ID: "l1", Name: "keep", Color: "red"}},
		nextLblID:  2,
		entryLbls:  make(map[string][]string),
		linkResult: LinkResult{
			Kind:           LinkKindDownload,
			URL:            "https://cdn.example.com/file",
			Headers:        map[string]string{"User-Agent": "ua", "Cookie": "UID=secret"},
			RequiresCookie: true,
		},
	}
}

func (d *extFakeDriver) SetStar(_ context.Context, id string, star bool) error {
	d.stars[id] = star
	return nil
}

func (d *extFakeDriver) ListStarred(_ context.Context) ([]Entry, error) {
	var out []Entry
	for id, ok := range d.stars {
		if ok {
			out = append(out, d.entries[id])
		}
	}
	return out, nil
}

func (d *extFakeDriver) ListLabels(_ context.Context) ([]Label, error) {
	d.listLabelsCalls++
	return append([]Label(nil), d.labels...), nil
}

func (d *extFakeDriver) CreateLabel(_ context.Context, name, color string) (Label, error) {
	lbl := Label{ID: "l2", Name: name, Color: color}
	d.nextLblID++
	d.labels = append(d.labels, lbl)
	return lbl, nil
}

func (d *extFakeDriver) DeleteLabel(_ context.Context, id string) error {
	out := d.labels[:0]
	for _, l := range d.labels {
		if l.ID != id {
			out = append(out, l)
		}
	}
	d.labels = out
	return nil
}

func (d *extFakeDriver) SetLabels(_ context.Context, entryID string, labelIDs []string) error {
	d.entryLbls[entryID] = append([]string(nil), labelIDs...)
	return nil
}

func (d *extFakeDriver) ListByLabel(_ context.Context, labelID string) ([]Entry, error) {
	var out []Entry
	for eid, ids := range d.entryLbls {
		for _, id := range ids {
			if id == labelID {
				out = append(out, d.entries[eid])
			}
		}
	}
	return out, nil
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

	// Star add / list
	if _, err := s.SetStar(ctx, true, "/notes.txt"); err != nil {
		t.Fatalf("SetStar: %v", err)
	}
	starred, err := s.ListStarred(ctx)
	if err != nil || len(starred) != 1 || starred[0].Name != "notes.txt" {
		t.Fatalf("ListStarred: %+v err=%v", starred, err)
	}

	// Label create / tag / list files / delete by name
	created, err := s.CreateLabel(ctx, "watch", "blue")
	if err != nil || created.ID != "l2" {
		t.Fatalf("CreateLabel: %+v err=%v", created, err)
	}
	if _, lbls, err := s.SetLabels(ctx, "/notes.txt", []string{"watch"}); err != nil || len(lbls) != 1 {
		t.Fatalf("SetLabels: %+v err=%v", lbls, err)
	}
	if _, files, err := s.ListByLabel(ctx, "watch"); err != nil || len(files) != 1 {
		t.Fatalf("ListByLabel: %+v err=%v", files, err)
	}
	if _, err := s.DeleteLabel(ctx, "watch"); err != nil {
		t.Fatalf("DeleteLabel: %v", err)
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

func TestSetLabelsListsLabelsOnce(t *testing.T) {
	ctx := context.Background()
	d := newExtFakeDriver()
	s, err := NewSession(ctx, d)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if _, err := s.CreateLabel(ctx, "watch", "blue"); err != nil {
		t.Fatalf("CreateLabel: %v", err)
	}

	entry, lbls, err := s.SetLabels(ctx, "/notes.txt", []string{"keep", "watch"})
	if err != nil {
		t.Fatalf("SetLabels: %v", err)
	}
	if entry.ID != "2" || len(lbls) != 2 {
		t.Fatalf("unexpected SetLabels result: entry=%+v labels=%+v", entry, lbls)
	}
	if d.listLabelsCalls != 1 {
		t.Fatalf("expected ListLabels to be called once, got %d", d.listLabelsCalls)
	}
	got := d.entryLbls["2"]
	if len(got) != 2 || got[0] != "l1" || got[1] != "l2" {
		t.Fatalf("unexpected entry labels: %+v", got)
	}
}
