package p115

import (
	"errors"
	"fmt"
	"strings"

	llErrors "github.com/deadblue/elevengo/lowlevel/errors"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

// SecurityVerificationError indicates 115 requires human security verification
// (for example error code 911 / ErrCaptchaRequired). Callers must halt
// automation and must not retry automatically.
type SecurityVerificationError struct {
	Err       error
	Hint      string
	VerifyURL string
}

func (e *SecurityVerificationError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("115 security verification required: %v", e.Err)
	}
	return "115 security verification required"
}

func (e *SecurityVerificationError) Unwrap() error {
	return cloudfs.ErrSecurityVerification
}

// RateLimitError indicates 115 rate-limited or transiently WAF-timed-out a request.
type RateLimitError struct {
	Err          error
	RetryAfterMs int64
	IsWAF        bool
}

func (e *RateLimitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.IsWAF {
		return "115 WAF timeout"
	}
	return "115 rate limited"
}

func (e *RateLimitError) Unwrap() error {
	return cloudfs.ErrRateLimited
}

const defaultSecurityVerificationHint = "Pause automation and ask the user to complete 115 security verification in browser or 115Life."

// NormalizeError maps elevengo / 115 errors into stable cloudfs sentinel errors
// and typed errors (SecurityVerificationError, RateLimitError).
func NormalizeError(err error) error {
	if err == nil {
		return nil
	}

	// Preserve already-normalized errors.
	var secErr *SecurityVerificationError
	if errors.As(err, &secErr) {
		return err
	}
	var rlErr *RateLimitError
	if errors.As(err, &rlErr) {
		return err
	}

	switch {
	case errors.Is(err, llErrors.ErrCaptchaRequired):
		return &SecurityVerificationError{
			Err:  err,
			Hint: defaultSecurityVerificationHint,
		}
	case errors.Is(err, llErrors.ErrSessionExited):
		return fmt.Errorf("%w: %v", cloudfs.ErrSessionKicked, err)
	case errors.Is(err, llErrors.ErrNotLogin), errors.Is(err, llErrors.ErrCredentialInvalid):
		return fmt.Errorf("%w: %v", cloudfs.ErrAuthExpired, err)
	case errors.Is(err, llErrors.ErrNotExist):
		return fmt.Errorf("%w: %v", cloudfs.ErrNotFound, err)
	case errors.Is(err, llErrors.ErrExist):
		return fmt.Errorf("%w: %v", cloudfs.ErrAlreadyExists, err)
	case errors.Is(err, llErrors.ErrInvalidOperation):
		return fmt.Errorf("%w: %v", cloudfs.ErrNotDirectory, err)
	case errors.Is(err, llErrors.ErrInvalidParameters):
		return fmt.Errorf("%w: %v", cloudfs.ErrInvalidName, err)
	case errors.Is(err, llErrors.ErrUploadNothing):
		return fmt.Errorf("%w: %v", cloudfs.ErrUploadNothing, err)
	case errors.Is(err, llErrors.ErrUploadTooLarge):
		return fmt.Errorf("%w: %v", cloudfs.ErrUploadTooLarge, err)
	}

	var apiErr *llErrors.ApiError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case 911:
			return &SecurityVerificationError{
				Err:  err,
				Hint: defaultSecurityVerificationHint,
			}
		case 99, 990001, 40101032:
			return fmt.Errorf("%w: %v", cloudfs.ErrAuthExpired, err)
		case 40101037:
			return fmt.Errorf("%w: %v", cloudfs.ErrSessionKicked, err)
		case 20004, 21003:
			return fmt.Errorf("%w: %v", cloudfs.ErrAlreadyExists, err)
		case 50003:
			return fmt.Errorf("%w: %v", cloudfs.ErrNotFound, err)
		case 20022:
			return fmt.Errorf("%w: %v", cloudfs.ErrNotDirectory, err)
		case 429:
			return &RateLimitError{
				Err:          err,
				RetryAfterMs: defaultThrottleBaseMs,
			}
		}
	}

	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(err.Error(), "频繁"),
		strings.Contains(lower, "too many requests"),
		strings.Contains(lower, "rate limit"),
		strings.Contains(lower, "http 429"),
		strings.Contains(lower, "status 429"):
		return &RateLimitError{
			Err:          err,
			RetryAfterMs: defaultThrottleBaseMs,
		}
	case strings.Contains(lower, "waf") && strings.Contains(lower, "timeout"):
		return &RateLimitError{
			Err:          err,
			RetryAfterMs: defaultThrottleBaseMs,
			IsWAF:        true,
		}
	}

	return err
}
