package p115

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/deadblue/elevengo"
	llErrors "github.com/deadblue/elevengo/lowlevel/errors"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

func TestFileSystemWithOptionPreservesAllOptionalInterfaces(t *testing.T) {
	ag := &Agent{Agent: &elevengo.Agent{}}
	driver := ag.FileSystemWithOption(FileSystemOption{
		OperationLimiter: cloudfs.NewCooldownLimiter(time.Millisecond, time.Millisecond),
	})
	if _, ok := driver.(cloudfs.Searcher); !ok {
		t.Fatal("driver lost cloudfs.Searcher")
	}
	if _, ok := driver.(cloudfs.BatchRenamer); !ok {
		t.Fatal("driver lost cloudfs.BatchRenamer")
	}
	if _, ok := driver.(cloudfs.Starrer); !ok {
		t.Fatal("driver lost cloudfs.Starrer")
	}
	if _, ok := driver.(cloudfs.Labeler); !ok {
		t.Fatal("driver lost cloudfs.Labeler")
	}
	if _, ok := driver.(cloudfs.LinkProvider); !ok {
		t.Fatal("driver lost cloudfs.LinkProvider")
	}
	if _, ok := driver.(cloudfs.Uploader); !ok {
		t.Fatal("driver lost cloudfs.Uploader")
	}
}

func TestLabelColorRoundTripAndValidation(t *testing.T) {
	c, err := parseLabelColor("purple")
	if err != nil || formatLabelColor(c) != "purple" {
		t.Fatalf("unexpected color mapping: %v %v", c, err)
	}
	if _, err := parseLabelColor("neon"); err == nil {
		t.Fatal("expected error for invalid label color")
	}
}

func TestUploadErrorMappingAndValidation(t *testing.T) {
	if !errors.Is(mapError(llErrors.ErrUploadNothing), cloudfs.ErrUploadNothing) {
		t.Fatal("expected ErrUploadNothing")
	}
	if !errors.Is(mapError(llErrors.ErrUploadTooLarge), cloudfs.ErrUploadTooLarge) {
		t.Fatal("expected ErrUploadTooLarge")
	}

	fs := NewFileSystem(&elevengo.Agent{})
	if _, err := fs.Upload(context.Background(), "0", "empty.txt", 0, bytes.NewReader(nil)); !errors.Is(err, cloudfs.ErrUploadNothing) {
		t.Fatalf("expected ErrUploadNothing for size 0, got %v", err)
	}
	if _, err := fs.Upload(context.Background(), "0", "huge.bin", UploadMaxTicketSize+1, bytes.NewReader(nil)); !errors.Is(err, cloudfs.ErrUploadTooLarge) {
		t.Fatalf("expected ErrUploadTooLarge, got %v", err)
	}
	nonSeekable := io.NopCloser(bytes.NewReader([]byte("x")))
	if _, err := fs.Upload(context.Background(), "0", "big.bin", UploadMaxSampleSize+1, nonSeekable); !errors.Is(err, cloudfs.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for non-seekable large upload, got %v", err)
	}
}
