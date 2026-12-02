package account

import (
	"context"
	"net/http"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/httpx"
)

// API is the part of Service the HTTP handlers use.
type API interface {
	Register(ctx context.Context, req proto.RegisterRequest) (proto.AuthResponse, error)
	Login(ctx context.Context, req proto.LoginRequest) (proto.AuthResponse, error)
	Logout(ctx context.Context, sessionID string) error
}

// Register adds the account routes to r.
func Register(r *httpx.Router, svc API) {
	h := handler{svc: svc, r: r}
	r.Limited("POST /v1/register", h.register)
	r.Limited("POST /v1/login", h.login)
	r.Private("POST /v1/logout", h.logout)
}

type handler struct {
	svc API
	r   *httpx.Router
}

func (h handler) register(w http.ResponseWriter, r *http.Request) {
	var req proto.RegisterRequest
	if err := httpx.Decode(w, r, &req, proto.MaxRequestBytes); err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	resp, err := h.svc.Register(r.Context(), req)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

func (h handler) login(w http.ResponseWriter, r *http.Request) {
	var req proto.LoginRequest
	if err := httpx.Decode(w, r, &req, proto.MaxRequestBytes); err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	resp, err := h.svc.Login(r.Context(), req)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (h handler) logout(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if err := h.svc.Logout(r.Context(), p.SessionID); err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
