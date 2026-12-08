package handler

import (
	"context"
	stderr "errors"
	"html/template"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/roadrunner-server/http/v6/api"

	httpV1proto "github.com/roadrunner-server/api-go/v6/http/v1"
	"github.com/roadrunner-server/errors"
	"github.com/roadrunner-server/goridge/v4/pkg/frame"
	"github.com/roadrunner-server/http/v6/config"
	"github.com/roadrunner-server/pool/v2/payload"
)

const (
	noWorkers string = "No-Workers"
	trueStr   string = "true"
)

var _ http.Handler = (*Handler)(nil)

type uploads struct {
	dir    string
	allow  map[string]struct{}
	forbid map[string]struct{}
}

// Handler serves http connections to underlying PHP application using PSR-7 protocol. Context will include request headers,
// parsed files and query, payload will include parsed form dataTree (if any).
type Handler struct {
	uploads     *uploads
	log         *slog.Logger
	pool        api.Pool
	internalCtx context.Context

	internalHTTPCode uint64
	sendRawBody      bool
	debugMode        bool

	// permissions
	uid int
	gid int

	// internal
	reqPool       sync.Pool
	protoRespPool sync.Pool
	protoReqPool  sync.Pool
	pldPool       sync.Pool
	stopChPool    sync.Pool
}

// NewHandler return 'handler' interface implementation
func NewHandler(cfg *config.Config, pool api.Pool, log *slog.Logger) (*Handler, error) {
	return &Handler{
		uploads: &uploads{
			dir:    cfg.Uploads.Dir,
			allow:  cfg.Uploads.Allowed,
			forbid: cfg.Uploads.Forbidden,
		},
		pool:             pool,
		debugMode:        checkDebug(cfg),
		log:              log,
		internalHTTPCode: cfg.InternalErrorCode,
		sendRawBody:      cfg.RawBody,
		internalCtx:      context.Background(),

		// permissions
		uid: cfg.UID,
		gid: cfg.GID,

		stopChPool: sync.Pool{
			New: func() any {
				return make(chan struct{}, 1)
			},
		},
		reqPool: sync.Pool{
			New: func() any {
				return &Request{
					Attributes: make(map[string][]string),
					Cookies:    make(map[string]string),
					body:       nil,
				}
			},
		},
		protoRespPool: sync.Pool{
			New: func() any {
				return &httpV1proto.Response{
					Headers: make(map[string]*httpV1proto.HeaderValue),
					Status:  -1,
				}
			},
		},
		protoReqPool: sync.Pool{
			New: func() any {
				return &httpV1proto.Request{}
			},
		},
		pldPool: sync.Pool{
			New: func() any {
				return &payload.Payload{
					Body:    make([]byte, 0, 100),
					Context: make([]byte, 0, 100),
					Codec:   frame.CodecProto,
				}
			},
		},
	}, nil
}

// ServeHTTP transform the original request to the PSR-7 passed then to the underlying application. Attempts to serve static files first if enabled.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const op = errors.Op("serve_http")
	start := time.Now()

	req := h.getReq(r)
	err := request(r, req, h.uid, h.gid, h.sendRawBody)
	if err != nil {
		// if the pipe is broken, there is no sense to write the header
		// in this case, we just report about error
		if stderr.Is(err, errEPIPE) {
			req.Close(h.log, r)
			h.putReq(req)
			h.log.Error(
				"write response error",
				"start", start,
				"elapsed", time.Since(start).Milliseconds(),
				"error", err,
			)
			return
		}

		req.Close(h.log, r)
		h.putReq(req)
		// a request-forming error is a bad request, not a server fault:
		// request() only touches client-supplied bytes. Default to 400 and let
		// the size-limit branch bump it to 413.
		status := http.StatusBadRequest
		if _, ok := stderr.AsType[*http.MaxBytesError](err); ok {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, errors.E(op, err).Error(), status)
		h.log.Error(
			"request forming error",
			"start", start,
			"elapsed", time.Since(start).Milliseconds(),
			"error", err,
		)
		return
	}

	req.Open(h.log, h.uploads.dir, h.uploads.forbid, h.uploads.allow)
	// get payload from the pool
	pld := h.getPld()
	// get proto request from the pool
	reqproto := h.getProtoReq(req)
	err = req.Payload(pld, h.sendRawBody, reqproto)
	h.putProtoReq(reqproto)
	if err != nil {
		req.Close(h.log, r)
		h.putReq(req)
		h.putPld(pld)
		// client-supplied values that cannot be encoded (invalid UTF-8 in form values, upload names, URI or
		// headers) are a bad request, as in request(); any other payload failure stays a server fault.
		if errors.Is(errors.Encode, err) {
			http.Error(w, errors.E(op, err).Error(), http.StatusBadRequest)
		} else {
			h.handleError(w, err)
		}
		h.log.Error(
			"payload forming error",
			"start", start,
			"elapsed", time.Since(start).Milliseconds(),
			"error", err,
		)
		return
	}

	stopCh := h.getCh()
	wResp, err := h.pool.Exec(h.internalCtx, pld, stopCh)
	if err != nil {
		req.Close(h.log, r)
		h.putReq(req)
		h.putPld(pld)
		h.putCh(stopCh)
		h.handleError(w, err)
		h.log.Error("execute", "start", start, "elapsed", time.Since(start).Milliseconds(), "error", err)
		return
	}
	// return payload to the pool
	h.putPld(pld)

	for recv := range wResp {
		if recv.Error() != nil {
			req.Close(h.log, r)
			h.putReq(req)
			h.putCh(stopCh)
			w.WriteHeader(int(h.internalHTTPCode)) //nolint:gosec
			h.log.Error("read stream",
				"start", start,
				"elapsed", time.Since(start).Milliseconds(),
				"error", recv.Error())
			return
		}

		err = h.Write(recv.Payload(), w)
		if err != nil {
			// send a stop signal to the worker pool
			select {
			case stopCh <- struct{}{}:
			default:
			}

			// we should not exit from the loop here, since after sending close signal, it should be closed from the SDK side
			h.log.Error("write response (chunk) error",
				"start", start,
				"elapsed", time.Since(start).Milliseconds(),
				"error", err)
		}
	}

	req.Close(h.log, r)
	h.putReq(req)
	h.putCh(stopCh)
}

// handleError will handle internal RR errors and return 500
func (h *Handler) handleError(w http.ResponseWriter, err error) {
	// if there are no free workers -> write a special header
	if errors.Is(errors.NoFreeWorkers, err) {
		// set header for the prometheus
		w.Header().Set(noWorkers, trueStr)
	}

	// write an internal server error
	w.WriteHeader(int(h.internalHTTPCode)) //nolint:gosec

	// in debug mode, write all output into the browser/curl/any_tool
	if h.debugMode {
		template.HTMLEscape(w, []byte(err.Error()))
	}
}
