// Package m01 is M01: the plugin manager, itself a kernel plugin.
// Endpoints: list plugins, enable/disable/uninstall, get/set config,
// circuit-breaker status.
package m01

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"system-base/internal/contract"
	"system-base/internal/kernel"
)

type Plugin struct{ K *kernel.Kernel }

func (p *Plugin) Manifest() kernel.Manifest {
	return kernel.Manifest{ID: "m01-pluginmgr", Version: "1.0.0", KernelRange: ">=1.0.0",
		Permissions: []string{"plugin.manage"}}
}
func (p *Plugin) Init(context.Context) error      { return nil }
func (p *Plugin) Start(context.Context) error     { return nil }
func (p *Plugin) Stop(context.Context) error      { return nil }
func (p *Plugin) Uninstall(context.Context) error { return nil }

func (p *Plugin) Routes() []kernel.Route {
	return []kernel.Route{
		{Method: "GET", Pattern: "/api/plugins", Handler: p.list},
		{Method: "POST", Pattern: "/api/plugins/{id}/enable", Handler: p.enable},
		{Method: "POST", Pattern: "/api/plugins/{id}/disable", Handler: p.disable},
		{Method: "POST", Pattern: "/api/plugins/{id}/uninstall", Handler: p.uninstall},
		{Method: "GET", Pattern: "/api/plugins/{id}/config", Handler: p.getConfig},
		{Method: "PUT", Pattern: "/api/plugins/{id}/config", Handler: p.setConfig},
		{Method: "GET", Pattern: "/api/plugins/{id}/circuit", Handler: p.circuit},
	}
}

func (p *Plugin) list(w http.ResponseWriter, r *http.Request) {
	var out []map[string]any
	for _, it := range p.K.List() {
		out = append(out, map[string]any{
			"id": it.Manifest.ID, "version": it.Manifest.Version,
			"dependencies": it.Manifest.Dependencies, "state": string(it.State),
			"consecutive_panics": it.Panics,
		})
	}
	contract.WriteOK(w, out)
}

func (p *Plugin) enable(w http.ResponseWriter, r *http.Request) {
	id := kernel.PathValue(r, "id")
	if err := p.K.Enable(r.Context(), id); err != nil {
		contract.WriteError(w, r, http.StatusBadRequest, &contract.AppError{Code: 1006, Target: id, Params: map[string]any{"detail": err.Error()}})
		return
	}
	contract.WriteOK(w, map[string]any{"id": id, "state": "enabled"})
}

func (p *Plugin) disable(w http.ResponseWriter, r *http.Request) {
	id := kernel.PathValue(r, "id")
	err := p.K.Disable(r.Context(), id)
	var depErr *kernel.DependentsError
	if errors.As(err, &depErr) {
		contract.WriteError(w, r, http.StatusConflict, &contract.AppError{
			Code: 1005, Target: id,
			Params: map[string]any{"affected": strings.Join(depErr.Affected, ",")},
		})
		return
	}
	if err != nil {
		contract.WriteError(w, r, http.StatusBadRequest, &contract.AppError{Code: 1006, Target: id})
		return
	}
	contract.WriteOK(w, map[string]any{"id": id, "state": "disabled"})
}

func (p *Plugin) uninstall(w http.ResponseWriter, r *http.Request) {
	id := kernel.PathValue(r, "id")
	var body struct {
		Purge bool `json:"purge"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	err := p.K.Uninstall(r.Context(), id, body.Purge)
	var depErr *kernel.DependentsError
	if errors.As(err, &depErr) {
		contract.WriteError(w, r, http.StatusConflict, &contract.AppError{
			Code: 1005, Target: id,
			Params: map[string]any{"affected": strings.Join(depErr.Affected, ",")},
		})
		return
	}
	if err != nil {
		contract.WriteError(w, r, http.StatusBadRequest, &contract.AppError{Code: 1006, Target: id})
		return
	}
	contract.WriteOK(w, map[string]any{"id": id, "state": "uninstalled"})
}

func (p *Plugin) getConfig(w http.ResponseWriter, r *http.Request) {
	cfg, ok := p.K.GetConfig(kernel.PathValue(r, "id"))
	if !ok {
		contract.WriteError(w, r, http.StatusNotFound, &contract.AppError{Code: 1003})
		return
	}
	contract.WriteOK(w, cfg)
}

func (p *Plugin) setConfig(w http.ResponseWriter, r *http.Request) {
	var cfg map[string]any
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		contract.WriteError(w, r, http.StatusBadRequest, &contract.AppError{Code: 1006})
		return
	}
	if err := p.K.SetConfig(kernel.PathValue(r, "id"), cfg); err != nil {
		contract.WriteError(w, r, http.StatusBadRequest, &contract.AppError{Code: 1006})
		return
	}
	contract.WriteOK(w, cfg)
}

func (p *Plugin) circuit(w http.ResponseWriter, r *http.Request) {
	panics, disabled, ok := p.K.CircuitStatus(kernel.PathValue(r, "id"))
	if !ok {
		contract.WriteError(w, r, http.StatusNotFound, &contract.AppError{Code: 1003})
		return
	}
	contract.WriteOK(w, map[string]any{"consecutive_panics": panics, "auto_disabled": disabled, "threshold": kernel.CircuitBreakerThreshold})
}
