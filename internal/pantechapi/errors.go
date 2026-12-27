package pantechapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// FieldError is one entry of a VALIDATION_FAILED problem.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// APIError is an error response from the API (an RFC 9457 problem document).
// Only the documented, customer-safe fields are kept.
type APIError struct {
	Status     int
	Code       string
	Title      string
	Detail     string
	RequestID  string
	Errors     []FieldError
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Pantech API error (HTTP %d", e.Status)
	if e.Code != "" {
		fmt.Fprintf(&b, ", %s", e.Code)
	}
	b.WriteString(")")
	if e.Detail != "" {
		fmt.Fprintf(&b, ": %s", e.Detail)
	} else if e.Title != "" {
		fmt.Fprintf(&b, ": %s", e.Title)
	}
	for _, fe := range e.Errors {
		fmt.Fprintf(&b, "; %s: %s", fe.Field, fe.Message)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, " (request id %s)", e.RequestID)
	}
	return b.String()
}

type problem struct {
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Code      string       `json:"code"`
	Detail    string       `json:"detail"`
	RequestID string       `json:"request_id"`
	Errors    []FieldError `json:"errors"`
}

func readProblem(resp *http.Response) *APIError {
	e := &APIError{
		Status:     resp.StatusCode,
		RequestID:  safeHeader(resp.Header.Get("X-Request-Id")),
		RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	var p problem
	if len(data) > 0 && json.Unmarshal(data, &p) == nil {
		e.Code = clean(p.Code, 64)
		e.Title = clean(p.Title, 200)
		e.Detail = clean(p.Detail, 1000)
		if p.RequestID != "" {
			e.RequestID = clean(p.RequestID, 128)
		}
		if len(p.Errors) > 20 {
			p.Errors = p.Errors[:20]
		}
		for _, fe := range p.Errors {
			e.Errors = append(e.Errors, FieldError{
				Field:   clean(fe.Field, 100),
				Code:    clean(fe.Code, 64),
				Message: clean(fe.Message, 300),
			})
		}
	}
	if e.Title == "" && e.Detail == "" {
		e.Title = http.StatusText(resp.StatusCode)
	}
	return e
}

// clean strips control characters and truncates s, so API text cannot
// forge log lines or terminal escape sequences.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
	if len(s) > limit {
		cut := limit
		for cut > 0 && !utf8Start(s[cut]) {
			cut--
		}
		s = s[:cut] + "..."
	}
	return strings.TrimSpace(s)
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// IsNotFound reports whether err is an API 404.
func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// HasCode reports whether err is an API error with the given code.
func HasCode(err error, code string) bool {
	var e *APIError
	return errors.As(err, &e) && e.Code == code
}

// StatusOf returns the HTTP status of an API error, or 0.
func StatusOf(err error) int {
	var e *APIError
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// RetryAfterOf returns the Retry-After of an API error, or 0.
func RetryAfterOf(err error) time.Duration {
	var e *APIError
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

// OperationError is returned when an asynchronous operation fails.
type OperationError struct {
	OperationID string
	Kind        string
	Code        string
	Reason      string
}

func (e *OperationError) Error() string {
	msg := fmt.Sprintf("operation %s failed", e.OperationID)
	if e.Kind != "" {
		msg = fmt.Sprintf("operation %s (%s) failed", e.OperationID, e.Kind)
	}
	if e.Code != "" {
		msg += ": " + e.Code
	}
	if e.Reason != "" {
		msg += ": " + e.Reason
	}
	return msg
}
