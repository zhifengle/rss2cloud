package p115

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/deadblue/elevengo"
	llErrors "github.com/deadblue/elevengo/lowlevel/errors"
	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/store"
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
	if _, ok := driver.(cloudfs.BatchDeleter); !ok {
		t.Fatal("driver lost cloudfs.BatchDeleter")
	}
	if _, ok := driver.(cloudfs.BatchMover); !ok {
		t.Fatal("driver lost cloudfs.BatchMover")
	}
	if _, ok := driver.(cloudfs.BatchCopier); !ok {
		t.Fatal("driver lost cloudfs.BatchCopier")
	}
	if _, ok := driver.(cloudfs.LinkProvider); !ok {
		t.Fatal("driver lost cloudfs.LinkProvider")
	}
	if _, ok := driver.(cloudfs.Uploader); !ok {
		t.Fatal("driver lost cloudfs.Uploader")
	}
}

func TestResolveAppVersionCachesInSQLite(t *testing.T) {
	st, err := store.NewWithPath(filepath.Join(t.TempDir(), "ver.sqlite"))
	if err != nil {
		t.Fatalf("NewWithPath: %v", err)
	}
	defer st.Close()

	prev := fetchAppVersionFunc
	defer func() { fetchAppVersionFunc = prev }()

	calls := 0
	fetchAppVersionFunc = func() (string, error) {
		calls++
		return "27.0.9", nil
	}

	if got := resolveAppVersion(st, false); got != "27.0.9" || calls != 1 {
		t.Fatalf("first resolve = (%q, calls=%d), want (27.0.9, 1)", got, calls)
	}
	if got := resolveAppVersion(st, false); got != "27.0.9" || calls != 1 {
		t.Fatalf("cached resolve = (%q, calls=%d), want (27.0.9, 1)", got, calls)
	}
	if got := resolveAppVersion(st, true); got != "27.0.9" || calls != 2 {
		t.Fatalf("skipCache resolve = (%q, calls=%d), want (27.0.9, 2)", got, calls)
	}

	// skipCache must neither read nor write app_meta.
	st2, err := store.NewWithPath(filepath.Join(t.TempDir(), "ver-nocache.sqlite"))
	if err != nil {
		t.Fatalf("NewWithPath st2: %v", err)
	}
	defer st2.Close()
	if got := resolveAppVersion(st2, true); got != "27.0.9" || calls != 3 {
		t.Fatalf("skipCache fresh resolve = (%q, calls=%d), want (27.0.9, 3)", got, calls)
	}
	if val, ok, err := st2.GetMeta(appVersionCacheKey); err != nil || ok || val != "" {
		t.Fatalf("expected skipCache not to write app_meta, got val=%q ok=%v err=%v", val, ok, err)
	}
}

func TestNewAgentRejectsMissingCookieFieldsBeforeDBOrFetch(t *testing.T) {
	prevDB := databasePath
	prevFetch := fetchAppVersionFunc
	defer func() {
		databasePath = prevDB
		fetchAppVersionFunc = prevFetch
	}()

	dbPath := filepath.Join(t.TempDir(), "sub", "should-not-exist.sqlite")
	databasePath = dbPath
	fetchCalls := 0
	fetchAppVersionFunc = func() (string, error) {
		fetchCalls++
		return "99.0.0", nil
	}

	if _, err := NewAgent("UID=123456_A1"); !errors.Is(err, cloudfs.ErrAuthRequired) {
		t.Fatalf("expected ErrAuthRequired, got %v", err)
	}
	if fetchCalls != 0 {
		t.Fatalf("expected no app version fetch, got %d", fetchCalls)
	}
	if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected DB file not created, stat err=%v", err)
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
