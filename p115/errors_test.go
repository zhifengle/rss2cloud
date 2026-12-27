package p115

import (
	"errors"
	"testing"

	llErrors "github.com/deadblue/elevengo/lowlevel/errors"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

func TestNormalizeErrorMapsCaptchaToSecurityVerification(t *testing.T) {
	err := NormalizeError(llErrors.ErrCaptchaRequired)
	if !errors.Is(err, cloudfs.ErrSecurityVerification) {
		t.Fatalf("expected ErrSecurityVerification, got %v", err)
	}
	var secErr *SecurityVerificationError
	if !errors.As(err, &secErr) {
		t.Fatalf("expected *SecurityVerificationError, got %T", err)
	}
	if secErr.Hint == "" {
		t.Fatal("expected non-empty hint")
	}
}

func TestNormalizeErrorMapsAuthAndSessionErrors(t *testing.T) {
	if err := NormalizeError(llErrors.ErrNotLogin); !errors.Is(err, cloudfs.ErrAuthExpired) {
		t.Fatalf("expected ErrAuthExpired for ErrNotLogin, got %v", err)
	}
	if err := NormalizeError(llErrors.ErrCredentialInvalid); !errors.Is(err, cloudfs.ErrAuthExpired) {
		t.Fatalf("expected ErrAuthExpired for ErrCredentialInvalid, got %v", err)
	}
	if err := NormalizeError(llErrors.ErrSessionExited); !errors.Is(err, cloudfs.ErrSessionKicked) {
		t.Fatalf("expected ErrSessionKicked for ErrSessionExited, got %v", err)
	}
}

func TestNormalizeErrorMapsRateLimitAndWAF(t *testing.T) {
	err := NormalizeError(&llErrors.ApiError{Code: 429, Message: "too many requests"})
	if !errors.Is(err, cloudfs.ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfterMs <= 0 {
		t.Fatalf("expected RateLimitError with RetryAfterMs > 0, got %#v", err)
	}

	msgErr := NormalizeError(errors.New("操作过于频繁，请稍后再试"))
	if !errors.Is(msgErr, cloudfs.ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited for Chinese frequent message, got %v", msgErr)
	}

	wafErr := NormalizeError(errors.New("transient WAF timeout"))
	if !errors.As(wafErr, &rl) || !rl.IsWAF {
		t.Fatalf("expected WAF RateLimitError, got %#v", wafErr)
	}
}
