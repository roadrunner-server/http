package https

import (
	"crypto/tls"
	"crypto/x509"
	stderr "errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/roadrunner-server/tcplisten"

	"github.com/roadrunner-server/http/v6/acme"
	"github.com/roadrunner-server/http/v6/api"
	"github.com/roadrunner-server/http/v6/servers"
	"github.com/roadrunner-server/http/v6/tlsconf"

	"github.com/mholt/acmez"
	"github.com/roadrunner-server/errors"
)

type Server struct {
	cfg   *SSL
	log   *slog.Logger
	https *http.Server
}

func NewHTTPSServer(handler http.Handler, cfg *SSL, cfgHTTP2 *HTTP2, errLog *log.Logger, logger *slog.Logger) (servers.InternalServer[any], error) {
	httpsServer := initTLS(handler, errLog, cfg.Address.First(), cfg.Port)

	if cfg.RootCA != "" {
		pool, err := createCertPool(cfg.RootCA)
		if err != nil {
			return nil, err
		}

		if pool != nil {
			httpsServer.TLSConfig.ClientCAs = pool
			// auth type used only for the CA
			switch cfg.AuthType {
			case NoClientCert:
				httpsServer.TLSConfig.ClientAuth = tls.NoClientCert
			case RequestClientCert:
				httpsServer.TLSConfig.ClientAuth = tls.RequestClientCert
			case RequireAnyClientCert:
				httpsServer.TLSConfig.ClientAuth = tls.RequireAnyClientCert
			case VerifyClientCertIfGiven:
				httpsServer.TLSConfig.ClientAuth = tls.VerifyClientCertIfGiven
			case RequireAndVerifyClientCert:
				httpsServer.TLSConfig.ClientAuth = tls.RequireAndVerifyClientCert
			default:
				httpsServer.TLSConfig.ClientAuth = tls.NoClientCert
			}
		}
	}

	if cfg.EnableACME() {
		tlsCfg, err := acme.IssueCertificates(
			cfg.Acme.CacheDir,
			cfg.Acme.Email,
			cfg.Acme.ChallengeType,
			cfg.Acme.Domains,
			cfg.Acme.UseProductionEndpoint,
			cfg.Acme.AltHTTPPort,
			cfg.Acme.AltTLSALPNPort,
			logger,
		)
		if err != nil {
			return nil, err
		}

		httpsServer.TLSConfig.GetCertificate = tlsCfg.GetCertificate
		httpsServer.TLSConfig.NextProtos = append(httpsServer.TLSConfig.NextProtos, acmez.ACMETLS1Protocol)
	}

	if cfgHTTP2 != nil && cfgHTTP2.EnableHTTP2() {
		var p http.Protocols
		p.SetHTTP1(true)
		p.SetHTTP2(true)
		httpsServer.Protocols = &p
		httpsServer.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: int(cfgHTTP2.MaxConcurrentStreams)}
	}

	return &Server{
		cfg:   cfg,
		log:   logger,
		https: httpsServer,
	}, nil
}

func (s *Server) Serve(mdwr map[string]api.Middleware, order []string) error {
	const op = errors.Op("serveHTTPS")
	if len(mdwr) > 0 {
		applyMiddleware(s.https, mdwr, order, s.log)
	}

	raw, err := tcplisten.CreateListeners(s.cfg.Address.Slice())
	if err != nil {
		return errors.E(op, err)
	}
	defer closeListeners(raw)

	listeners := make([]net.Listener, len(raw))
	for i, l := range raw {
		listeners[i], err = s.cfg.ProxyProtocol.Wrap(l)
		if err != nil {
			return errors.E(op, err)
		}
	}

	if s.cfg.EnableACME() {
		s.log.Debug("https(acme) server was started", "address", s.cfg.Address)
	} else {
		cert, errCert := tls.LoadX509KeyPair(s.cfg.Cert, s.cfg.Key)
		if errCert != nil {
			return errors.E(op, errCert)
		}
		tlsCfg := s.https.TLSConfig.Clone()
		tlsCfg.Certificates = []tls.Certificate{cert}
		s.https.TLSConfig = tlsCfg
		s.log.Debug("https server was started", "address", s.cfg.Address)
	}

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for _, listener := range listeners {
		wg.Go(func() {
			errS := s.https.ServeTLS(listener, "", "")
			if errS != nil && !stderr.Is(errS, http.ErrServerClosed) {
				errMu.Lock()
				if firstErr == nil {
					firstErr = errors.E(op, errS)
				}
				errMu.Unlock()
				_ = s.https.Close()
			}
		})
	}
	wg.Wait()

	return firstErr
}

func (s *Server) Server() any {
	return s.https
}

func (s *Server) Stop() {
	err := s.https.Close()
	if err != nil && !stderr.Is(err, http.ErrServerClosed) {
		s.log.Error("https shutdown", "error", err)
	}
}

func closeListeners(listeners []net.Listener) {
	for _, l := range listeners {
		_ = l.Close()
	}
}

// append RootCA to the https server TLS config
func createCertPool(rootCa string) (*x509.CertPool, error) {
	const op = errors.Op("http_plugin_append_root_ca")
	rootCAs, err := x509.SystemCertPool()
	if err != nil {
		return nil, nil
	}
	if rootCAs == nil {
		rootCAs = x509.NewCertPool()
	}

	CA, err := os.ReadFile(rootCa)
	if err != nil {
		return nil, err
	}

	// should append our CA cert
	ok := rootCAs.AppendCertsFromPEM(CA)
	if !ok {
		return nil, errors.E(op, errors.Str("could not append Certs from PEM"))
	}

	return rootCAs, nil
}

// Init https server
func initTLS(handler http.Handler, errLog *log.Logger, addr string, port int) *http.Server {
	sslServer := &http.Server{
		Addr:              tlsAddr(addr, true, port),
		Handler:           handler,
		ErrorLog:          errLog,
		ReadHeaderTimeout: time.Minute * 5,
		TLSConfig:         tlsconf.DefaultTLSConfig(),
	}

	return sslServer
}

// tlsAddr replaces listen or host port with port configured by SSLConfig config.
func tlsAddr(host string, forcePort bool, sslPort int) string {
	if u, err := url.Parse("//" + host); err == nil {
		host = u.Hostname()
	}

	if forcePort || sslPort != 443 {
		return net.JoinHostPort(host, strconv.Itoa(sslPort))
	}

	// url.URL.Host requires bracketed IPv6 literals even without a port.
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}

	return host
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
