package contacts

import (
	"context"
	"net/http"

	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/httpx"
)

// API is the part of Service the HTTP handlers use.
type API interface {
	Find(ctx context.Context, username string) (proto.PublicUser, error)
	Add(ctx context.Context, userID, username string) (proto.PublicUser, error)
	List(ctx context.Context, userID string) ([]proto.PublicUser, error)
}

// Register adds the contacts routes to r.
func Register(r *httpx.Router, svc API) {
	h := handler{svc: svc, r: r}
	r.Private("GET /v1/users/{username}", h.find)
	r.Private("GET /v1/contacts", h.list)
	r.Private("PUT /v1/contacts/{username}", h.add)
}

type handler struct {
	svc API
	r   *httpx.Router
}

func (h handler) find(w http.ResponseWriter, r *http.Request) {
	u, err := h.svc.Find(r.Context(), r.PathValue("username"))
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, u)
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	list, err := h.svc.List(r.Context(), p.UserID)
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proto.ContactsResponse{Contacts: list})
}

func (h handler) add(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	u, err := h.svc.Add(r.Context(), p.UserID, r.PathValue("username"))
	if err != nil {
		httpx.WriteError(w, r, h.r.Logger(), err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, u)
}
