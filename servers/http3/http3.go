package http3

import (
	"context"
	"crypto/tls"
	stderr "errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"sync"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/roadrunner-server/errors"
	"github.com/roadrunner-server/http/v6/acme"
	"github.com/roadrunner-server/http/v6/tlsconf"

	"github.com/roadrunner-server/http/v6/api"
	"github.com/roadrunner-server/http/v6/servers"
)

const ACMETLS1Protocol string = "acme-tls/1"

type Server struct {
	server *http3.Server
	log    *slog.Logger
	cfg    *Config

	mu      sync.Mutex
	conns   []net.PacketConn
	stopped bool
}

func NewHTTP3server(handler http.Handler, acmeCfg *acme.Config, cfg *Config, log *slog.Logger) (servers.InternalServer[any], error) {
	http3Srv := &Server{
		log: log,
		cfg: cfg,
		server: &http3.Server{
			Addr:       cfg.Address.First(),
			Handler:    handler,
			QUICConfig: &quic.Config{},
			TLSConfig:  tlsconf.DefaultTLSConfig(),
		},
	}

	if acmeCfg != nil {
		tlsCfg, err := acme.IssueCertificates(
			acmeCfg.CacheDir,
			acmeCfg.Email,
			acmeCfg.ChallengeType,
			acmeCfg.Domains,
			acmeCfg.UseProductionEndpoint,
			acmeCfg.AltHTTPPort,
			acmeCfg.AltTLSALPNPort,
			log,
		)

		if err != nil {
			return nil, err
		}

		http3Srv.server.TLSConfig.GetCertificate = tlsCfg.GetCertificate
		http3Srv.server.TLSConfig.NextProtos = append(http3Srv.server.TLSConfig.NextProtos, ACMETLS1Protocol)
	}

	return http3Srv, nil
}

func (s *Server) Serve(mdwr map[string]api.Middleware, order []string) error {
	const op = errors.Op("serve_HTTP3")

	if len(mdwr) > 0 {
		applyMiddleware(s.server, mdwr, order, s.log)
	}

	if s.server.TLSConfig.GetCertificate == nil {
		cert, err := tls.LoadX509KeyPair(s.cfg.Cert, s.cfg.Key)
		if err != nil {
			return errors.E(op, err)
		}
		s.server.TLSConfig.Certificates = []tls.Certificate{cert}
	}

	conns, err := listenPacketAll(s.cfg.Address.Slice())
	if err != nil {
		return errors.E(op, err)
	}

	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		closePacketConns(conns)
		return nil
	}
	s.conns = conns
	s.mu.Unlock()

	defer s.Stop()

	s.log.Debug("http3 server was started", "address", s.cfg.Address)

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, conn := range conns {
		wg.Go(func() {
			errS := s.server.Serve(conn)
			if errS != nil && !s.isStopped() && !stderr.Is(errS, http.ErrServerClosed) && !stderr.Is(errS, quic.ErrServerClosed) {
				errMu.Lock()
				if firstErr == nil {
					firstErr = errors.E(op, errS)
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
	return s.server
}

func (s *Server) Stop() {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()

	if err := s.server.Close(); err != nil {
		s.log.Error("http3 server shutdown", "error", err)
	}
	for _, conn := range conns {
		if err := conn.Close(); err != nil && !stderr.Is(err, net.ErrClosed) {
			s.log.Error("http3 packet conn close", "error", err)
		}
	}
}

func (s *Server) isStopped() bool {
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	return stopped
}

func listenPacketAll(addresses []string) ([]net.PacketConn, error) {
	lc := new(net.ListenConfig)
	conns := make([]net.PacketConn, 0, len(addresses))
	for _, addr := range addresses {
		conn, err := lc.ListenPacket(context.Background(), "udp", addr)
		if err != nil {
			closePacketConns(conns)
			return nil, err
		}
		conns = append(conns, conn)
	}
	return conns, nil
}

func closePacketConns(conns []net.PacketConn) {
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func applyMiddleware(server *http3.Server, middleware map[string]api.Middleware, order []string, log *slog.Logger) {
	for _, name := range slices.Backward(order) {
		if mdwr, ok := middleware[name]; ok {
			server.Handler = mdwr.Middleware(server.Handler)
		} else {
			log.Warn("requested middleware does not exist", "requested", name)
		}
	}
}
