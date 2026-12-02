package messaging

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/httpx"
)

// Default long-poll parameters.
const defaultWaitSeconds = 25

// API is the part of Service the HTTP handlers use.
type API interface {
	Send(ctx context.Context, senderID string, raw []byte) (string, error)
	Inbox(ctx context.Context, userID string, wait time.Duration, limit int) ([]proto.InboxItem, error)
	Ack(ctx context.Context, userID string, ids []string) (int, error)
}

// Register adds the messaging routes to r.
func Register(r *httpx.Router, svc API) {
	h := handler{svc: svc, r: r}
	r.Private("POST /v1/messages", h.send)
	r.Private("GET /v1/inbox", h.inbox)
	r.Private("POST /v1/inbox/ack", h.ack)
}

type handler struct {
	svc API
	r   *httpx.Router
}

func (h handler) send(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	raw, err := httpx.ReadBody(w, r, proto.MaxEnvelopeBytes)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	result, err := h.svc.Send(r.Context(), p.UserID, raw)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	status := http.StatusAccepted
	if result == proto.ResultDuplicate {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, proto.SendResponse{Result: result})
}

func (h handler) inbox(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	wait, err := intParam(r, "wait", defaultWaitSeconds, proto.MaxWaitSeconds)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	limit, err := intParam(r, "limit", proto.MaxInboxLimit, proto.MaxInboxLimit)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	items, err := h.svc.Inbox(r.Context(), p.UserID, time.Duration(wait)*time.Second, limit)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proto.InboxResponse{Messages: items})
}

func (h handler) ack(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	var req proto.AckRequest
	if err := httpx.Decode(w, r, &req, proto.MaxRequestBytes); err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	n, err := h.svc.Ack(r.Context(), p.UserID, req.MessageIDs)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proto.AckResponse{Acked: n})
}

// intParam parses a non-negative integer query parameter, clamped to max.
func intParam(r *http.Request, name string, def, max int) (int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return def, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 0 {
		return 0, proto.Invalidf("%s must be a non-negative integer", name)
	}
	return min(v, max), nil
}
