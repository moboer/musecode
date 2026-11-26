package m12

import (
	"context"

	"system-base/internal/kernel"
)

type Plugin struct{ H *Health }

func (p *Plugin) Manifest() kernel.Manifest {
	return kernel.Manifest{ID: "m12-health", Version: "1.0.0", KernelRange: ">=1.0.0"}
}
func (p *Plugin) Init(context.Context) error      { return nil }
func (p *Plugin) Start(context.Context) error     { return nil }
func (p *Plugin) Stop(context.Context) error      { return nil }
func (p *Plugin) Uninstall(context.Context) error { return nil }
func (p *Plugin) Routes() []kernel.Route {
	return []kernel.Route{
		{Method: "GET", Pattern: "/health/live", Handler: p.H.Live},
		{Method: "GET", Pattern: "/health/ready", Handler: p.H.Ready},
		{Method: "GET", Pattern: "/health/diag", Handler: p.H.Diag},
	}
}
