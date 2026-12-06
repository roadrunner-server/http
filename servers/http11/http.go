package http

import (
	stderr "errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/roadrunner-server/tcplisten"

	"github.com/roadrunner-server/http/v6/api"
	"github.com/roadrunner-server/http/v6/servers"

	"github.com/roadrunner-server/errors"
	"github.com/roadrunner-server/http/v6/config"
	"github.com/roadrunner-server/http/v6/middleware"
	"github.com/roadrunner-server/http/v6/servers/proxyprotocol"
)

type Server struct {
	log           *slog.Logger
	http          *http.Server
	addresses     []string
	unixSocket    *tcplisten.UnixSocketOptions
	redirect      bool
	redirectPort  int
	proxyProtocol *proxyprotocol.Config
}

func NewHTTPServer(handler http.Handler, cfg *config.Config, errLog *log.Logger, log *slog.Logger) servers.InternalServer[any] {
	var redirect bool
	var redirectPort int

	if cfg.SSLConfig != nil {
		redirect = cfg.SSLConfig.Redirect
		redirectPort = cfg.SSLConfig.Port
	}

	srv := &Server{
		log:           log,
		redirect:      redirect,
		redirectPort:  redirectPort,
		addresses:     cfg.Address.Slice(),
		unixSocket:    cfg.UnixSocket,
		proxyProtocol: cfg.ProxyProtocol,
		http: &http.Server{
			ReadTimeout:       time.Minute * 5,
			WriteTimeout:      time.Minute * 5,
			IdleTimeout:       time.Hour,
			ReadHeaderTimeout: time.Minute * 5,
			Handler:           handler,
			ErrorLog:          errLog,
		},
	}
	if cfg.HTTP2Config != nil && cfg.HTTP2Config.H2C {
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetUnencryptedHTTP2(true)
		srv.http.Protocols = protocols
		srv.http.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: int(cfg.HTTP2Config.MaxConcurrentStreams)}
	}

	return srv
}

// Serve is a blocking function.
func (s *Server) Serve(mdwr map[string]api.Middleware, order []string) error {
	const op = errors.Op("serveHTTP")

	if len(mdwr) > 0 {
		applyMiddleware(s.http, mdwr, order, s.log)
	}

	// Apply redirect middleware first when redirect is enabled.
	if s.redirect {
		s.http.Handler = middleware.Redirect(s.http.Handler, s.redirectPort)
	}

	raw, err := tcplisten.CreateListenersWithOptions(s.addresses, s.unixSocket)
	if err != nil {
		return errors.E(op, err)
	}
	defer closeListeners(raw)

	listeners := make([]net.Listener, len(raw))
	for i, l := range raw {
		listeners[i], err = s.proxyProtocol.Wrap(l)
		if err != nil {
			return errors.E(op, err)
		}
	}

	s.log.Debug("http server was started", "address", strings.Join(s.addresses, ", "))

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, listener := range listeners {
		wg.Go(func() {
			errS := s.http.Serve(listener)
			if errS != nil && !stderr.Is(errS, http.ErrServerClosed) {
				errMu.Lock()
				if firstErr == nil {
					firstErr = errors.E(op, errS)
				}
				errMu.Unlock()
				_ = s.http.Close()
			}
		})
	}
	wg.Wait()

	return firstErr
}

func (s *Server) Server() any {
	return s.http
}

func (s *Server) Stop() {
	err := s.http.Close()
	if err != nil && !stderr.Is(err, http.ErrServerClosed) {
		s.log.Error("http shutdown", "error", err)
	}
}

func closeListeners(listeners []net.Listener) {
	for _, l := range listeners {
		_ = l.Close()
	}
}

func applyMiddleware(server *http.Server, middleware map[string]api.Middleware, order []string, log *slog.Logger) {
	for _, name := range slices.Backward(order) {
		if mdwr, ok := middleware[name]; ok {
			server.Handler = mdwr.Middleware(server.Handler)
		} else {
			log.Warn("requested middleware does not exist", "requested", name)
		}
	}
}
