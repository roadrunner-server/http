package http

import (
	"net/http"
	"slices"

	"github.com/roadrunner-server/api-plugins/v6/status"
	"github.com/roadrunner-server/pool/v2/fsm"
	"github.com/roadrunner-server/pool/v2/worker"
)

// Status returns health status of the particular plugin.
func (p *Plugin) Status() (*status.Status, error) {
	return p.workerStatus(func(w *worker.Process) bool {
		return w.State().IsActive()
	}), nil
}

// Ready returns readiness status of the particular plugin.
func (p *Plugin) Ready() (*status.Status, error) {
	return p.workerStatus(func(w *worker.Process) bool {
		return w.State().Compare(fsm.StateReady)
	}), nil
}

func (p *Plugin) workerStatus(match func(*worker.Process) bool) *status.Status {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.pool == nil || !slices.ContainsFunc(p.pool.Workers(), match) {
		return &status.Status{
			Code: http.StatusServiceUnavailable,
		}
	}

	return &status.Status{
		Code: http.StatusOK,
	}
}
