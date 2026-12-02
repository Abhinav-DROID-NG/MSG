package httpx

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// Decode reads a JSON body of at most maxBytes into v, rejecting unknown
// fields and trailing data.
func Decode(w http.ResponseWriter, r *http.Request, v any, maxBytes int64) error {
	body := http.MaxBytesReader(w, r.Body, maxBytes)
	if err := proto.DecodeStrict(body, v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return proto.ErrTooLarge
		}
		return err
	}
	return nil
}

// ReadBody reads a raw body of at most maxBytes.
func ReadBody(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return nil, proto.ErrTooLarge
		}
		return nil, proto.Invalidf("cannot read body")
	}
	return b, nil
}

// WriteJSON writes v as JSON with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	b, err := proto.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":{"code":"internal","message":"encoding failed"}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// RetryAfter is implemented by errors that carry a retry delay.
type RetryAfter interface {
	RetryAfter() time.Duration
}

// StatusFor maps an error to its HTTP status and wire code.
func StatusFor(err error) (int, string) {
	code := proto.CodeFor(err)
	switch code {
	case proto.CodeBadRequest:
		return http.StatusBadRequest, code
	case proto.CodeUnauthorized:
		return http.StatusUnauthorized, code
	case proto.CodeForbidden:
		return http.StatusForbidden, code
	case proto.CodeNotFound:
		return http.StatusNotFound, code
	case proto.CodeConflict:
		return http.StatusConflict, code
	case proto.CodeRateLimited:
		return http.StatusTooManyRequests, code
	case proto.CodeTooLarge:
		return http.StatusRequestEntityTooLarge, code
	}
	return http.StatusInternalServerError, proto.CodeInternal
}

// WriteError writes err as {"error":{"code","message"}}. Internal errors are
// logged and reported with a generic message. Nothing is written if the
// client has already gone away.
func WriteError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		return
	}
	status, code := StatusFor(err)
	msg := err.Error()
	if status == http.StatusInternalServerError {
		log.ErrorContext(r.Context(), "internal error", "err", err, "request_id", RequestID(r.Context()))
		msg = "internal error"
	}
	var ra RetryAfter
	if errors.As(err, &ra) {
		secs := int(ra.RetryAfter().Round(time.Second) / time.Second)
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}
	WriteJSON(w, status, proto.ErrorResponse{Error: proto.ErrorBody{Code: code, Message: msg}})
}
