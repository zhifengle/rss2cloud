package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/p115"
	"github.com/zhifengle/rss2cloud/rsssite"
	"golang.org/x/term"
)

const (
	ExitOK                   = 0
	ExitGeneralError         = 1
	ExitInvalidArgs          = 2
	ExitAuthError            = 3
	ExitConflict             = 4
	ExitRateLimited          = 5
	ExitSecurityVerification = 6
)

var (
	globalJSON           bool
	globalConfigPath     string
	globalNonInteractive bool
	globalQuiet          bool

	activeOut io.Writer = os.Stdout
	activeErr io.Writer = os.Stderr
)

type jsonEnvelope struct {
	OK      bool           `json:"ok"`
	Command string         `json:"command"`
	Data    any            `json:"data,omitempty"`
	Error   *jsonErrorBody `json:"error,omitempty"`
}

type jsonErrorBody struct {
	Code         string         `json:"code"`
	Message      string         `json:"message"`
	Retryable    bool           `json:"retryable"`
	RetryAfterMs int64          `json:"retry_after_ms,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
}

type cliError struct {
	ExitCode     int
	Code         string
	Message      string
	Retryable    bool
	RetryAfterMs int64
	Details      map[string]any
	Err          error
}

func (e *cliError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *cliError) Unwrap() error {
	return e.Err
}

func newCLIError(exitCode int, code, message string, err error) *cliError {
	return &cliError{
		ExitCode: exitCode,
		Code:     code,
		Message:  message,
		Err:      err,
	}
}

func withPartialDetails(err error, partial map[string]any) error {
	if err == nil || len(partial) == 0 {
		return err
	}
	ce := classifyError(err)
	if ce.Details == nil {
		ce.Details = make(map[string]any)
	}
	ce.Details["partial"] = partial
	return ce
}

func isNonInteractive(_ *cobra.Command) bool {
	if globalNonInteractive {
		return true
	}
	if os.Stdin == nil {
		return true
	}
	return !term.IsTerminal(int(os.Stdin.Fd()))
}

func outWriter() io.Writer {
	if activeOut != nil {
		return activeOut
	}
	return os.Stdout
}

func errWriter() io.Writer {
	if activeErr != nil {
		return activeErr
	}
	return os.Stderr
}

func writeJSONEnvelope(w io.Writer, env jsonEnvelope) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(env)
}

func writeJSONSuccess(cmd *cobra.Command, data any) {
	writeJSONEnvelope(outWriter(), jsonEnvelope{
		OK:      true,
		Command: canonicalCommandName(cmd),
		Data:    data,
	})
}

func writeJSONError(command string, ce *cliError) {
	writeJSONEnvelope(outWriter(), jsonEnvelope{
		OK:      false,
		Command: command,
		Error: &jsonErrorBody{
			Code:         ce.Code,
			Message:      ce.Message,
			Retryable:    ce.Retryable,
			RetryAfterMs: ce.RetryAfterMs,
			Details:      ce.Details,
		},
	})
}

func canonicalCommandName(cmd *cobra.Command) string {
	if cmd == nil {
		return "rss2cloud"
	}
	var parts []string
	for cur := cmd; cur != nil; cur = cur.Parent() {
		if cur.Parent() == nil {
			break
		}
		parts = append([]string{cur.Name()}, parts...)
	}
	if len(parts) == 0 {
		return "rss2cloud"
	}
	return strings.Join(parts, ".")
}

func argsWantJSON(args []string) bool {
	want := false
	for _, a := range args {
		if a == "--" {
			break
		}
		switch a {
		case "--json", "--json=true":
			want = true
		case "--json=false":
			want = false
		}
	}
	return want
}

func isCobraParseError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.HasPrefix(msg, "unknown flag:") ||
		strings.HasPrefix(msg, "unknown shorthand flag:") ||
		strings.HasPrefix(msg, "unknown command ") ||
		strings.HasPrefix(msg, "flag needs an argument:") ||
		strings.HasPrefix(msg, "invalid argument ") ||
		strings.HasPrefix(msg, "accepts ") ||
		strings.HasPrefix(msg, "requires at least ") ||
		strings.HasPrefix(msg, "requires at most ")
}

func classifyError(err error) *cliError {
	if err == nil {
		return nil
	}
	var ce *cliError
	if errors.As(err, &ce) {
		return ce
	}

	var partial *cloudfs.PartialError
	var partialDetails map[string]any
	if errors.As(err, &partial) && len(partial.Applied) > 0 {
		applied := make([]entryJSON, len(partial.Applied))
		for i, e := range partial.Applied {
			applied[i] = toEntryJSON(e)
		}
		partialDetails = map[string]any{
			"applied":   applied,
			"failed_at": partial.FailedAt,
		}
	}

	attachPartial := func(out *cliError) *cliError {
		if len(partialDetails) > 0 {
			if out.Details == nil {
				out.Details = make(map[string]any)
			}
			out.Details["partial"] = partialDetails
		}
		return out
	}

	var secErr *p115.SecurityVerificationError
	if errors.As(err, &secErr) {
		details := map[string]any{"hint": secErr.Hint}
		if secErr.VerifyURL != "" {
			details["verify_url"] = secErr.VerifyURL
		}
		return attachPartial(&cliError{
			ExitCode:  ExitSecurityVerification,
			Code:      "SECURITY_VERIFICATION_REQUIRED",
			Message:   secErr.Error(),
			Retryable: false,
			Details:   details,
			Err:       err,
		})
	}
	if errors.Is(err, cloudfs.ErrSecurityVerification) {
		return attachPartial(&cliError{
			ExitCode:  ExitSecurityVerification,
			Code:      "SECURITY_VERIFICATION_REQUIRED",
			Message:   err.Error(),
			Retryable: false,
			Details: map[string]any{
				"hint": "Pause automation and ask the user to complete 115 security verification in browser or 115Life.",
			},
			Err: err,
		})
	}

	var rlErr *p115.RateLimitError
	if errors.As(err, &rlErr) {
		code := "RATE_LIMITED"
		if rlErr.IsWAF {
			code = "WAF_TIMEOUT"
		}
		return attachPartial(&cliError{
			ExitCode:     ExitRateLimited,
			Code:         code,
			Message:      rlErr.Error(),
			Retryable:    true,
			RetryAfterMs: rlErr.RetryAfterMs,
			Err:          err,
		})
	}
	if errors.Is(err, cloudfs.ErrRateLimited) {
		return attachPartial(&cliError{
			ExitCode:  ExitRateLimited,
			Code:      "RATE_LIMITED",
			Message:   err.Error(),
			Retryable: true,
			Err:       err,
		})
	}

	var conflictErr *cloudfs.MoveConflictError
	if errors.As(err, &conflictErr) {
		return attachPartial(&cliError{
			ExitCode: ExitConflict,
			Code:     "MOVE_CONFLICT",
			Message:  conflictErr.Error(),
			Details: map[string]any{
				"conflicts": conflictErr.Conflicts,
			},
			Err: err,
		})
	}
	switch {
	case errors.Is(err, errNonInteractiveShell):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "NON_INTERACTIVE_UNSUPPORTED",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrAuthRequired):
		return attachPartial(&cliError{
			ExitCode: ExitAuthError,
			Code:     "AUTH_REQUIRED",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrSessionKicked):
		return attachPartial(&cliError{
			ExitCode: ExitAuthError,
			Code:     "SESSION_KICKED",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrAuthExpired):
		return attachPartial(&cliError{
			ExitCode: ExitAuthError,
			Code:     "AUTH_EXPIRED",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrNotFound):
		return attachPartial(&cliError{
			ExitCode: ExitConflict,
			Code:     "NOT_FOUND",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrNotDirectory):
		return attachPartial(&cliError{
			ExitCode: ExitConflict,
			Code:     "NOT_DIRECTORY",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrAlreadyExists):
		return attachPartial(&cliError{
			ExitCode: ExitConflict,
			Code:     "ALREADY_EXISTS",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrAmbiguousPath):
		return attachPartial(&cliError{
			ExitCode: ExitConflict,
			Code:     "AMBIGUOUS_PATH",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrMoveConflict):
		return attachPartial(&cliError{
			ExitCode: ExitConflict,
			Code:     "MOVE_CONFLICT",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrInvalidPath):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "INVALID_PATH",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrInvalidName):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "INVALID_NAME",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrUploadNothing):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "UPLOAD_EMPTY",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, cloudfs.ErrUploadTooLarge):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "UPLOAD_TOO_LARGE",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, rsssite.ErrInvalidFilterRule):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "CONFIG_ERROR",
			Message:  err.Error(),
			Err:      err,
		})
	case errors.Is(err, rsssite.ErrUnsupportedSite):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "INVALID_ARGS",
			Message:  err.Error(),
			Err:      err,
		})
	case isCobraParseError(err):
		return attachPartial(&cliError{
			ExitCode: ExitInvalidArgs,
			Code:     "INVALID_ARGS",
			Message:  err.Error(),
			Err:      err,
		})
	default:
		return attachPartial(&cliError{
			ExitCode: ExitGeneralError,
			Code:     "PROVIDER_FAILURE",
			Message:  err.Error(),
			Err:      err,
		})
	}
}

func executeWith(args []string, stdout, stderr io.Writer) int {
	prevOut, prevErr := activeOut, activeErr
	activeOut, activeErr = stdout, stderr
	prevLogOut := log.Writer()
	log.SetOutput(stderr)
	defer func() {
		activeOut, activeErr = prevOut, prevErr
		log.SetOutput(prevLogOut)
	}()

	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)
	rootCmd.SetArgs(args)

	wantJSON := argsWantJSON(args)
	cmd, err := rootCmd.ExecuteC()
	if err == nil {
		return ExitOK
	}

	ce := classifyError(err)
	if globalJSON || wantJSON {
		writeJSONError(canonicalCommandName(cmd), ce)
	} else {
		fmt.Fprintf(stderr, "error: %v\n", ce.Message)
	}
	return ce.ExitCode
}
