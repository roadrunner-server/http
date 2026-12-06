package fcgi

import (
	stderr "errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/fcgi"
	"slices"
	"sync"
	"time"

	"github.com/roadrunner-server/http/v6/api"
	"github.com/roadrunner-server/http/v6/servers"
	"github.com/roadrunner-server/tcplisten"

	"github.com/roadrunner-server/errors"
)

type Server struct {
	cfg  *FCGI
	log  *slog.Logger
	fcgi *http.Server

	mu        sync.Mutex
	listeners []net.Listener
	stopped   bool
}

func NewFCGIServer(handler http.Handler, cfg *FCGI, log *slog.Logger, errLog *log.Logger) servers.InternalServer[any] {
	return &Server{
		cfg: cfg,
		log: log,
		fcgi: &http.Server{
			ReadHeaderTimeout: time.Minute * 5,
			Handler:           handler,
			ErrorLog:          errLog,
		},
	}
}

func (s *Server) Serve(mdwr map[string]api.Middleware, order []string) error {
	const op = errors.Op("serve_fcgi")

	if len(mdwr) > 0 {
		applyMiddleware(s.fcgi, mdwr, order, s.log)
	}

	listeners, err := tcplisten.CreateListenersWithOptions(s.cfg.Address.Slice(), s.cfg.UnixSocket)
	if err != nil {
		return errors.E(op, err)
	}

	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		closeListeners(listeners)
		return nil
	}
	s.listeners = listeners
	s.mu.Unlock()

	defer s.Stop()

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, l := range listeners {
		wg.Go(func() {
			errF := fcgi.Serve(l, s.fcgi.Handler)
			if errF != nil && !s.isStopped() && !stderr.Is(errF, net.ErrClosed) {
				errMu.Lock()
				if firstErr == nil {
					firstErr = errors.E(op, errF)
				}
				errMu.Unlock()
				s.Stop()
			}
		})
	}
	wg.Wait()

	return firstErr
}

func (s *Server) Server() any {
	return s.fcgi
}

func (s *Server) Stop() {
	s.mu.Lock()
	s.stopped = true
	listeners := s.listeners
	s.listeners = nil
	s.mu.Unlock()

	for _, l := range listeners {
		if err := l.Close(); err != nil && !stderr.Is(err, net.ErrClosed) {
			s.log.Error("fcgi shutdown", "error", err)
		}
	}
}

func (s *Server) isStopped() bool {
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	return stopped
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
