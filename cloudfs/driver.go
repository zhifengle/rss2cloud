package cloudfs

import (
	"context"
	"io"
)

type EntryType string

const (
	EntryTypeFile      EntryType = "file"
	EntryTypeDirectory EntryType = "directory"
)

type Entry struct {
	ID       string
	ParentID string
	Name     string
	Type     EntryType
	Size     int64
	PickCode string
}

func (e Entry) IsDir() bool {
	return e.Type == EntryTypeDirectory
}

type SearchOptions struct {
	FileType           int
	ExtName            string
	IncludeDirectories bool
}

type Reader interface {
	Provider() string
	Root(ctx context.Context) (Entry, error)
	Stat(ctx context.Context, entryID string) (Entry, error)
	List(ctx context.Context, dirID string) ([]Entry, error)
	Lookup(ctx context.Context, parentID, name string) (Entry, error)
}

type Mkdirer interface {
	Mkdir(ctx context.Context, parentID, name string) (Entry, error)
}

type Renamer interface {
	Rename(ctx context.Context, entryID, newName string) (Entry, error)
}

type Mover interface {
	Move(ctx context.Context, targetDirID, entryID string) (Entry, error)
}

type Copier interface {
	Copy(ctx context.Context, targetDirID, entryID string) error
}

type Remover interface {
	Delete(ctx context.Context, entryID string) error
}

type Searcher interface {
	Search(ctx context.Context, dirID, keyword string, opts SearchOptions) ([]Entry, error)
}

type BatchRenamer interface {
	BatchRename(ctx context.Context, nameMap map[string]string) error
}

// Label describes a cloud file label/tag.
type Label struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

// LinkKind selects the ticket/URL type returned by LinkProvider.
type LinkKind string

const (
	LinkKindDownload LinkKind = "download"
	LinkKindVideo    LinkKind = "video"
	LinkKindImage    LinkKind = "image"
)

// LinkResult holds a resolved download, video play, or image URL ticket.
type LinkResult struct {
	Kind           LinkKind          `json:"kind"`
	URL            string            `json:"url"`
	Headers        map[string]string `json:"headers,omitempty"`
	RequiresCookie bool              `json:"requires_cookie"`
	FileName       string            `json:"file_name,omitempty"`
	FileSize       int64             `json:"file_size,omitempty"`
	Duration       float64           `json:"duration,omitempty"`
	Width          int               `json:"width,omitempty"`
	Height         int               `json:"height,omitempty"`
}

type Starrer interface {
	SetStar(ctx context.Context, entryID string, star bool) error
	ListStarred(ctx context.Context) ([]Entry, error)
}

type Labeler interface {
	ListLabels(ctx context.Context) ([]Label, error)
	CreateLabel(ctx context.Context, name, color string) (Label, error)
	DeleteLabel(ctx context.Context, labelID string) error
	SetLabels(ctx context.Context, entryID string, labelIDs []string) error
	ListByLabel(ctx context.Context, labelID string) ([]Entry, error)
}

type LinkProvider interface {
	GetLink(ctx context.Context, entry Entry, kind LinkKind) (LinkResult, error)
}

type Uploader interface {
	Upload(ctx context.Context, parentID, name string, size int64, r io.Reader) (Entry, error)
}

// Driver is the aggregate facade combining all capability interfaces.
type Driver interface {
	Reader
	Mkdirer
	Renamer
	Mover
	Copier
	Remover
}
