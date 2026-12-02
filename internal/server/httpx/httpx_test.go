package httpx

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func newTestRouter(t *testing.T, logBuf *bytes.Buffer) (*Router, *clock.Fake) {
	t.Helper()
	clk := clock.NewFake(epoch)
	log := slog.New(slog.NewTextHandler(logBuf, nil))
	auth := AuthFunc(func(_ context.Context, token string) (Principal, error) {
		if token == "mst_good" {
			return Principal{UserID: "u1", SessionID: "s1"}, nil
		}
		return Principal{}, proto.ErrUnauthorized
	})
	rt := NewRouter(RouterConfig{
		Auth: auth, Limiter: NewRateLimiter(clk, 60, 2), Logger: log, Clock: clk,
		Rand: rand.Reader, TrustedHeader: "X-Real-Ip", TLS: true,
	})
	return rt, clk
}

func do(h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var er proto.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &er); err != nil {
		t.Fatalf("not an error body: %q", rec.Body.String())
	}
	return er.Error.Code
}

func TestRouterAuthAndLogging(t *testing.T) {
	var logs bytes.Buffer
	rt, _ := newTestRouter(t, &logs)
	rt.Private("GET /v1/me", func(w http.ResponseWriter, r *http.Request) {
		p, ok := PrincipalFrom(r.Context())
		if !ok {
			t.Error("no principal")
		}
		WriteJSON(w, http.StatusOK, map[string]string{"user": p.UserID})
	})
	rt.Public("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := PrincipalFrom(r.Context()); ok {
			t.Error("principal on public route")
		}
		WriteJSON(w, http.StatusOK, proto.HealthResponse{Status: "ok"})
	})
	h := rt.Handler()

	rec := do(h, "GET", "/v1/me", "", map[string]string{"Authorization": "Bearer mst_good"})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "u1") {
		t.Fatalf("authorized: %d %s", rec.Code, rec.Body)
	}
	for _, hdr := range []map[string]string{nil, {"Authorization": "Basic x"}, {"Authorization": "Bearer mst_bad"}} {
		rec := do(h, "GET", "/v1/me", "", hdr)
		if rec.Code != 401 || errCode(t, rec) != proto.CodeUnauthorized {
			t.Errorf("%v: got %d", hdr, rec.Code)
		}
	}
	rec = do(h, "GET", "/healthz", "", nil)
	for _, name := range []string{"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy", "Strict-Transport-Security", "X-Request-Id", "Cache-Control"} {
		if rec.Header().Get(name) == "" {
			t.Errorf("missing header %s", name)
		}
	}
	if rec := do(h, "GET", "/nope", "", nil); rec.Code != 404 || errCode(t, rec) != proto.CodeNotFound {
		t.Errorf("unknown route: %d", rec.Code)
	}
	out := logs.String()
	if !strings.Contains(out, "route=\"GET /v1/me\"") || !strings.Contains(out, "user_id=u1") || !strings.Contains(out, "status=401") {
		t.Errorf("access log missing fields:\n%s", out)
	}
	if strings.Contains(out, "mst_good") || strings.Contains(out, "mst_bad") {
		t.Errorf("token leaked into logs:\n%s", out)
	}
}

func TestRecoverer(t *testing.T) {
	var logs bytes.Buffer
	rt, _ := newTestRouter(t, &logs)
	rt.Public("GET /boom", func(http.ResponseWriter, *http.Request) { panic("kaboom") })
	rec := do(rt.Handler(), "GET", "/boom", "", nil)
	if rec.Code != 500 || errCode(t, rec) != proto.CodeInternal || strings.Contains(rec.Body.String(), "kaboom") {
		t.Fatalf("panic response: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "kaboom") {
		t.Error("panic not logged")
	}
}

func TestRateLimitedRoute(t *testing.T) {
	var logs bytes.Buffer
	rt, clk := newTestRouter(t, &logs)
	rt.Limited("POST /v1/login", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := rt.Handler()
	ip := map[string]string{"X-Real-Ip": "203.0.113.7"}
	for i := 0; i < 2; i++ {
		if rec := do(h, "POST", "/v1/login", "", ip); rec.Code != 204 {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	rec := do(h, "POST", "/v1/login", "", ip)
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "1" || errCode(t, rec) != proto.CodeRateLimited {
		t.Fatalf("over limit: %d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := do(h, "POST", "/v1/login", "", map[string]string{"X-Real-Ip": "203.0.113.8"}); rec.Code != 204 {
		t.Fatalf("other IP limited: %d", rec.Code)
	}
	clk.Advance(time.Second)
	if rec := do(h, "POST", "/v1/login", "", ip); rec.Code != 204 {
		t.Fatalf("after refill: %d", rec.Code)
	}
}

func TestRateLimiterPrune(t *testing.T) {
	clk := clock.NewFake(epoch)
	l := NewRateLimiter(clk, 60, 1)
	for i := 0; i < maxBuckets; i++ {
		l.Allow(fmt.Sprint(i))
	}
	clk.Advance(time.Minute)
	l.Allow("new")
	if n := len(l.buckets); n != 1 {
		t.Fatalf("buckets after prune = %d", n)
	}
	e := &RateLimitedError{Wait: 1500 * time.Millisecond}
	if !errors.Is(e, proto.ErrRateLimited) || !strings.Contains(e.Error(), "2s") {
		t.Fatalf("RateLimitedError = %v", e)
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "198.51.100.1:5555"
	if ip := ClientIP(r, ""); ip != "198.51.100.1" {
		t.Errorf("RemoteAddr: %s", ip)
	}
	r.Header.Set("X-Forwarded-For", " 203.0.113.1 , 10.0.0.1")
	if ip := ClientIP(r, "X-Forwarded-For"); ip != "203.0.113.1" {
		t.Errorf("trusted header: %s", ip)
	}
	if ip := ClientIP(r, ""); ip != "198.51.100.1" {
		t.Errorf("untrusted header used: %s", ip)
	}
	r.Header.Set("X-Forwarded-For", " , x")
	if ip := ClientIP(r, "X-Forwarded-For"); ip != "198.51.100.1" {
		t.Errorf("empty header entry: %s", ip)
	}
	r.RemoteAddr = "pipe"
	if ip := ClientIP(r, ""); ip != "pipe" {
		t.Errorf("bad RemoteAddr: %s", ip)
	}
}

func TestDecodeAndReadBody(t *testing.T) {
	var v struct {
		A int `json:"a"`
	}
	cases := []struct {
		body string
		want error
	}{
		{`{"a":1}`, nil},
		{`{"a":1,"b":2}`, proto.ErrInvalid},
		{`{"a":1}{}`, proto.ErrInvalid},
		{`{"a":` + strings.Repeat("1", 100) + `}`, proto.ErrTooLarge},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		err := Decode(rec, httptest.NewRequest("POST", "/", strings.NewReader(c.body)), &v, 50)
		if !errors.Is(err, c.want) && !(c.want == nil && err == nil) {
			t.Errorf("Decode(%.20q) = %v, want %v", c.body, err, c.want)
		}
	}
	rec := httptest.NewRecorder()
	if _, err := ReadBody(rec, httptest.NewRequest("POST", "/", strings.NewReader("12345")), 4); !errors.Is(err, proto.ErrTooLarge) {
		t.Errorf("ReadBody oversize: %v", err)
	}
	if b, err := ReadBody(rec, httptest.NewRequest("POST", "/", strings.NewReader("1234")), 4); err != nil || string(b) != "1234" {
		t.Errorf("ReadBody: %q %v", b, err)
	}
	if _, err := ReadBody(rec, httptest.NewRequest("POST", "/", errBody{}), 4); !errors.Is(err, proto.ErrInvalid) {
		t.Errorf("ReadBody read error: %v", err)
	}
}

type errBody struct{}

func (errBody) Read([]byte) (int, error) { return 0, errors.New("broken") }

func TestStatusForAndWriteError(t *testing.T) {
	want := map[error]int{
		proto.ErrInvalid: 400, proto.ErrUnauthorized: 401, proto.ErrForbidden: 403,
		proto.ErrNotFound: 404, proto.ErrConflict: 409, proto.ErrTooLarge: 413,
		proto.ErrRateLimited: 429, errors.New("db down"): 500,
	}
	for err, status := range want {
		if got, _ := StatusFor(fmt.Errorf("wrap: %w", err)); got != status {
			t.Errorf("StatusFor(%v) = %d, want %d", err, got, status)
		}
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	rec := httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest("GET", "/", nil), log, errors.New("secret detail"))
	if strings.Contains(rec.Body.String(), "secret detail") || !strings.Contains(logs.String(), "secret detail") {
		t.Errorf("internal error not masked: %s", rec.Body)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec = httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest("GET", "/", nil).WithContext(ctx), log, context.Canceled)
	if rec.Body.Len() != 0 {
		t.Errorf("wrote to departed client: %s", rec.Body)
	}
	rec = httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest("GET", "/", nil), log, &RateLimitedError{Wait: time.Millisecond})
	if rec.Header().Get("Retry-After") != "1" {
		t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	rec = httptest.NewRecorder()
	WriteJSON(rec, 200, make(chan int))
	if rec.Code != 500 {
		t.Errorf("unencodable value: %d", rec.Code)
	}
}

func TestStatusRecorderDefaults(t *testing.T) {
	rec := &statusRecorder{ResponseWriter: httptest.NewRecorder()}
	_, _ = rec.Write([]byte("x"))
	rec.WriteHeader(500)
	if rec.status != 200 || rec.Unwrap() == nil {
		t.Fatalf("status = %d", rec.status)
	}
	setLogUser(context.Background(), "ignored") // no logInfo: must not panic
	if RequestID(context.Background()) != "" {
		t.Fatal("request id on empty context")
	}
}
