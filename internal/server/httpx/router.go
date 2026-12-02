package httpx

import (
	"io"
	"log/slog"
	"net/http"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// RouterConfig holds the Router's dependencies.
type RouterConfig struct {
	Auth          Authenticator
	Limiter       *RateLimiter // used by Limited routes
	Logger        *slog.Logger
	Clock         clock.Clock
	Rand          io.Reader // request IDs
	TrustedHeader string    // client IP header set by a trusted proxy, or ""
	TLS           bool      // adds Strict-Transport-Security
}

// Router is the ServeMux that feature packages register routes on.
type Router struct {
	mux *http.ServeMux
	cfg RouterConfig
}

// NewRouter returns an empty Router.
func NewRouter(cfg RouterConfig) *Router {
	return &Router{mux: http.NewServeMux(), cfg: cfg}
}

// Logger returns the router's logger for handlers that report errors.
func (rt *Router) Logger() *slog.Logger { return rt.cfg.Logger }

// Public registers a route without authentication.
func (rt *Router) Public(pattern string, h http.HandlerFunc) {
	rt.mux.Handle(pattern, h)
}

// Limited registers a public route behind the per-IP rate limiter.
func (rt *Router) Limited(pattern string, h http.HandlerFunc) {
	rt.mux.Handle(pattern, rt.rateLimit(h))
}

// Private registers a route that requires a valid bearer token.
func (rt *Router) Private(pattern string, h http.HandlerFunc) {
	rt.mux.Handle(pattern, rt.auth(h))
}

// Handler returns the full handler: request id, panic recovery, security
// headers and access log around the mux.
func (rt *Router) Handler() http.Handler {
	rt.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, rt.cfg.Logger, proto.ErrNotFound)
	})
	return Chain(rt.mux,
		requestIDs(rt.cfg.Rand),
		recoverer(rt.cfg.Logger),
		securityHeaders(rt.cfg.TLS),
		accessLog(rt.cfg.Logger, rt.cfg.Clock),
	)
}

func (rt *Router) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := rt.cfg.Limiter.Allow(ClientIP(r, rt.cfg.TrustedHeader)); !ok {
			WriteError(w, r, rt.cfg.Logger, &RateLimitedError{Wait: wait})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (rt *Router) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r.Header.Get("Authorization"))
		if token == "" {
			WriteError(w, r, rt.cfg.Logger, proto.ErrUnauthorized)
			return
		}
		p, err := rt.cfg.Auth.Authenticate(r.Context(), token)
		if err != nil {
			WriteError(w, r, rt.cfg.Logger, err)
			return
		}
		setLogUser(r.Context(), p.UserID)
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}
