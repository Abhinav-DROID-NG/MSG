package server

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/mcrypto"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/platform/sqlite"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/account"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/contacts"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/httpx"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/janitor"
	"github.com/Abhinav-DROID-NG/MSG/internal/server/messaging"
)

// HTTP server limits.
const (
	ShutdownTimeout   = 20 * time.Second
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 40 * time.Second // longer than the longest long-poll
	idleTimeout       = 120 * time.Second
	maxHeaderBytes    = 16 << 10
	authPerMinute     = 10 // register/login refill rate per client IP
	authBurst         = 20
)

// Deps are the relay's injected dependencies.
type Deps struct {
	DB     *sqlite.Pair
	Clock  clock.Clock
	Rand   io.Reader
	Logger *slog.Logger
	// PasswordIterations overrides the PBKDF2 iteration count (tests only);
	// zero means mcrypto.DefaultIterations.
	PasswordIterations int
	// JanitorInterval overrides janitor.DefaultInterval when non-zero.
	JanitorInterval time.Duration
}

// App is a fully wired relay.
type App struct {
	cfg       Config
	log       *slog.Logger
	handler   http.Handler
	messaging *messaging.Service
	janitor   *janitor.Janitor
}

// New builds the relay: stores, services, routes and middleware.
func New(cfg Config, d Deps) (*App, error) {
	acct, err := account.NewService(account.NewSQLStore(d.DB), account.Config{
		SessionTTL: cfg.SessionTTL,
		Hasher:     mcrypto.Hasher{Iterations: d.PasswordIterations, Rand: d.Rand},
		Clock:      d.Clock, Rand: d.Rand, Logger: d.Logger,
	})
	if err != nil {
		return nil, err
	}
	msgSvc := messaging.NewService(messaging.NewSQLStore(d.DB), messaging.NewNotifier(), d.Clock)
	rt := httpx.NewRouter(httpx.RouterConfig{
		Auth: httpx.AuthFunc(func(ctx context.Context, token string) (httpx.Principal, error) {
			uid, sid, err := acct.Authenticate(ctx, token)
			return httpx.Principal{UserID: uid, SessionID: sid}, err
		}),
		Limiter:       httpx.NewRateLimiter(d.Clock, authPerMinute, authBurst),
		Logger:        d.Logger,
		Clock:         d.Clock,
		Rand:          d.Rand,
		TrustedHeader: cfg.TrustedProxyHeader,
		TLS:           cfg.TLS(),
	})
	rt.Public("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, proto.HealthResponse{Status: "ok"})
	})
	// Every feature registers its own routes; add new features here.
	account.Register(rt, acct)
	contacts.Register(rt, contacts.NewService(contacts.NewSQLStore(d.DB), d.Clock))
	messaging.Register(rt, msgSvc)

	return &App{
		cfg: cfg, log: d.Logger, handler: rt.Handler(), messaging: msgSvc,
		janitor: janitor.New(janitor.NewSQLStore(d.DB), d.Clock, d.JanitorInterval, d.Logger),
	}, nil
}

// Handler returns the relay's root HTTP handler.
func (a *App) Handler() http.Handler { return a.handler }

// Close wakes all waiting long-polls. Serve calls it during shutdown;
// tests that use Handler directly call it themselves.
func (a *App) Close() { a.messaging.Close() }

func (a *App) httpServer() *http.Server {
	return &http.Server{
		Handler:           a.handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
		ErrorLog:          slog.NewLogLogger(a.log.Handler(), slog.LevelWarn),
	}
}

// Serve runs the relay on ln and the janitor in the background until ctx is
// cancelled, then shuts down gracefully within ShutdownTimeout: waiting
// long-polls are woken, in-flight requests finish and the janitor stops.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	srv := a.httpServer()
	jctx, stopJanitor := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); a.janitor.Run(jctx) }()

	errc := make(chan error, 1)
	go func() {
		if a.cfg.TLS() {
			errc <- srv.ServeTLS(ln, a.cfg.TLSCert, a.cfg.TLSKey)
		} else {
			errc <- srv.Serve(ln)
		}
	}()
	a.log.Info("listening", "addr", ln.Addr().String(), "tls", a.cfg.TLS())

	var err error
	select {
	case err = <-errc:
	case <-ctx.Done():
		a.log.Info("shutting down")
		a.Close()
		sctx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		err = srv.Shutdown(sctx)
		cancel()
		if err != nil {
			_ = srv.Close()
		}
		<-errc
	}
	stopJanitor()
	wg.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}
