package account

import (
	"context"
	"crypto/rand"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/logging"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/httpx"
)

type fakeAPI struct{ loggedOut string }

func (f *fakeAPI) Register(_ context.Context, req proto.RegisterRequest) (proto.AuthResponse, error) {
	if req.Username == "taken" {
		return proto.AuthResponse{}, proto.ErrConflict
	}
	return proto.AuthResponse{Token: "mst_t", User: proto.User{ID: "u1", Username: req.Username}}, nil
}

func (f *fakeAPI) Login(_ context.Context, req proto.LoginRequest) (proto.AuthResponse, error) {
	if req.Password != "right" {
		return proto.AuthResponse{}, proto.ErrUnauthorized
	}
	return proto.AuthResponse{Token: "mst_t"}, nil
}

func (f *fakeAPI) Logout(_ context.Context, sid string) error { f.loggedOut = sid; return nil }

func TestHandlers(t *testing.T) {
	api := &fakeAPI{}
	clk := clock.NewFake(epoch)
	rt := httpx.NewRouter(httpx.RouterConfig{
		Auth: httpx.AuthFunc(func(context.Context, string) (httpx.Principal, error) {
			return httpx.Principal{UserID: "u1", SessionID: "s1"}, nil
		}),
		Limiter: httpx.NewRateLimiter(clk, 600, 100), Logger: logging.Discard(), Clock: clk, Rand: rand.Reader,
	})
	Register(rt, api)
	h := rt.Handler()
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/v1/register", `{"username":"alice","password":"x","bundle":{}}`, 201},
		{"POST", "/v1/register", `{"username":"taken","password":"x","bundle":{}}`, 409},
		{"POST", "/v1/register", `{"username":"alice","extra":1}`, 400},
		{"POST", "/v1/login", `{"username":"alice","password":"right"}`, 200},
		{"POST", "/v1/login", `{"username":"alice","password":"wrong"}`, 401},
		{"POST", "/v1/login", `[`, 400},
		{"POST", "/v1/logout", ``, 204},
		{"GET", "/v1/login", ``, 404}, // the JSON catch-all answers unknown method+path pairs
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer mst_x")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s %s %s: got %d want %d (%s)", c.method, c.path, c.body, rec.Code, c.want, rec.Body)
		}
	}
	if api.loggedOut != "s1" {
		t.Errorf("logout session = %q", api.loggedOut)
	}
}
