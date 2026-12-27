package p115

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestExecuteUploadPUTSetsContentLengthForOSFile(t *testing.T) {
	payload := []byte("hello upload content length")
	f, err := os.CreateTemp(t.TempDir(), "upload-*.bin")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	defer f.Close()
	if _, err := f.Write(payload); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	if _, err := f.Seek(int64(len(payload)/2), io.SeekStart); err != nil {
		t.Fatalf("seek temp file: %v", err)
	}

	var (
		gotLen  int64
		gotTE   []string
		gotAuth string
		gotBody []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLen = r.ContentLength
		gotTE = append([]string(nil), r.TransferEncoding...)
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":true,"file_id":"1","file_name":"a.bin","parent_id":"0"}`))
	}))
	defer srv.Close()

	ticket := elevengo.UploadTicket{
		Url:  srv.URL,
		Verb: http.MethodPut,
		Header: map[string]string{
			"Authorization":  "Bearer test-token",
			"Content-Length": "999",
			"Host":           "oss.example.invalid",
		},
	}
	resp, err := executeUploadPUT(context.Background(), srv.Client(), ticket, int64(len(payload)), f)
	if err != nil {
		t.Fatalf("executeUploadPUT: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if gotLen != int64(len(payload)) {
		t.Fatalf("ContentLength = %d, want %d", gotLen, len(payload))
	}
	if len(gotTE) != 0 {
		t.Fatalf("expected no Transfer-Encoding, got %v", gotTE)
	}
	if gotAuth != "Bearer test-token" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer test-token")
	}
	if !bytes.Equal(gotBody, payload) {
		t.Fatalf("body = %q, want %q", gotBody, payload)
	}
}

func TestFileSystemRunThrottledBackoff(t *testing.T) {
	prev := defaultThrottle
	throttle := NewAdaptiveThrottle()
	throttle.base = 5 * time.Millisecond
	throttle.max = 20 * time.Millisecond
	throttle.randFn = func() float64 { return 0.5 }
	defaultThrottle = throttle
	defer func() { defaultThrottle = prev }()

	fs := NewFileSystem(&elevengo.Agent{})
	attempts := 0
	err := fs.runThrottled(context.Background(), "fs.stat", func() error {
		attempts++
		return &RateLimitError{Err: errors.New("rate limited")}
	})
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("expected *RateLimitError, got %v", err)
	}
	if rlErr.RetryAfterMs <= 0 {
		t.Fatalf("RetryAfterMs = %d, want > 0", rlErr.RetryAfterMs)
	}
	if attempts != defaultMaxRetryAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, defaultMaxRetryAttempts)
	}
}

func TestFileSystemRunThrottledMutationSkipsWAFRetry(t *testing.T) {
	prev := defaultThrottle
	throttle := NewAdaptiveThrottle()
	throttle.base = 5 * time.Millisecond
	throttle.max = 20 * time.Millisecond
	throttle.randFn = func() float64 { return 0.5 }
	defaultThrottle = throttle
	defer func() { defaultThrottle = prev }()

	fs := NewFileSystem(&elevengo.Agent{})

	attempts := 0
	err := fs.runThrottledMutation(context.Background(), "fs.copy", func() error {
		attempts++
		return &RateLimitError{Err: errors.New("rate limited")}
	})
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) || rlErr.RetryAfterMs <= 0 {
		t.Fatalf("explicit 429 mutation err = %v, want *RateLimitError with RetryAfterMs > 0", err)
	}
	if attempts != defaultMaxRetryAttempts {
		t.Fatalf("explicit 429 mutation attempts = %d, want %d", attempts, defaultMaxRetryAttempts)
	}

	wafAttempts := 0
	wafErr := fs.runThrottledMutation(context.Background(), "fs.mkdir", func() error {
		wafAttempts++
		return &RateLimitError{Err: errors.New("waf timeout"), IsWAF: true}
	})
	var gotWAF *RateLimitError
	if !errors.As(wafErr, &gotWAF) || !gotWAF.IsWAF || gotWAF.RetryAfterMs <= 0 {
		t.Fatalf("waf mutation err = %v, want WAF *RateLimitError with RetryAfterMs > 0", wafErr)
	}
	if wafAttempts != 1 {
		t.Fatalf("waf mutation attempts = %d, want 1", wafAttempts)
	}
}

func TestUploadRateLimitHelpersRecordRetryAfter(t *testing.T) {
	prev := defaultThrottle
	throttle := NewAdaptiveThrottle()
	throttle.base = 5 * time.Millisecond
	throttle.max = 20 * time.Millisecond
	throttle.randFn = func() float64 { return 0.5 }
	defaultThrottle = throttle
	defer func() { defaultThrottle = prev }()

	err := recordUploadError(errors.New("HTTP 429 too many requests"))
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) || rlErr.RetryAfterMs <= 0 {
		t.Fatalf("recordUploadError = %v, want *RateLimitError with RetryAfterMs > 0", err)
	}

	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Body:       io.NopCloser(bytes.NewBufferString("slow down")),
	}
	putErr := checkUploadPUTResponse(resp)
	var putRL *RateLimitError
	if !errors.As(putErr, &putRL) || putRL.RetryAfterMs <= 0 {
		t.Fatalf("checkUploadPUTResponse(429) = %v, want *RateLimitError with RetryAfterMs > 0", putErr)
	}
}
