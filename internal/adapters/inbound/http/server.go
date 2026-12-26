package http

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/riandyrn/otelchi"
	otelchimetric "github.com/riandyrn/otelchi/metric"

	"github.com/IQVO/material-flow-control/internal/adapters/inbound/requestlog"
	"github.com/IQVO/material-flow-control/internal/application/errdesc"
	"github.com/IQVO/material-flow-control/internal/application/usecases"
)

// DefaultServiceName is the otelchi server name when Server.ServiceName is empty.
const DefaultServiceName = "material-flow-control"

// Server is the relationship-1 Open Host Service (ADR 0005).
type Server struct {
	Service     *usecases.Service
	Idempotency func(http.Handler) http.Handler
	Readiness   *Readiness
	ServiceName string
	// CaughtUp is nil once the subsystem consumers applied every fact published before boot (ruling P4-R20); until
	// then no POST is decided. A nil CaughtUp means no gate.
	CaughtUp func() error
}

// NewRouter builds the chi router: Tier 1 telemetry, the request log, panic recovery, then the routes; every POST
// runs inside the Idempotency middleware's unit of work.
func NewRouter(s *Server, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	name := s.ServiceName
	if name == "" {
		name = DefaultServiceName
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	// Probe endpoints (/healthz, /readyz) fire every few seconds per pod; excluding them
	// from otelchi spans and the otelchimetric RED histogram keeps dashboards and
	// traces free of health-check noise.
	r.Use(otelchi.Middleware(name, otelchi.WithChiRoutes(r),
		otelchi.WithFilter(func(r *http.Request) bool { return !requestlog.IsProbe(r.URL.Path) })))
	requestDuration := otelchimetric.NewServerRequestDuration(otelchimetric.NewBaseConfig(name))
	r.Use(func(next http.Handler) http.Handler {
		instrumented := requestDuration(next)
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if requestlog.IsProbe(req.URL.Path) {
				next.ServeHTTP(w, req)
				return
			}
			instrumented.ServeHTTP(w, req)
		})
	})
	r.Use(requestlog.RequestLogger(logger))
	r.Use(recoverPanic)
	r.Get("/healthz", handleHealthz)
	r.Get("/readyz", s.handleReadyz)
	r.Get("/transport-requests/{transportRequestId}", s.handleGetTransport)
	r.Get("/container-tracks/{containerId}", s.handleGetTrack)
	r.Get("/stations/{stationId}", s.handleGetStation)
	r.Get("/subsystems", s.handleSubsystems)
	r.Get("/area-restrictions/{restrictionId}", s.handleGetRestriction)
	r.Get("/area-restrictions", s.handleListRestrictions)
	r.Group(func(r chi.Router) {
		r.Use(s.decideAfterCatchUp)
		if s.Idempotency != nil {
			r.Use(s.Idempotency)
		}
		r.Post("/transport-requests", s.handleRequestTransport)
		r.Post("/transport-requests/{transportRequestId}/cancellation", s.handleCancel)
		r.Post("/container-tracks/{containerId}/clarification-resolution", s.handleResolve)
		r.Post("/area-restrictions", s.handleRequestRestriction)
		r.Post("/area-restrictions/{restrictionId}/lifting", s.handleLiftRestriction)
	})
	return r
}

// catchUpDetail is the 503 detail of a POST refused by decideAfterCatchUp.
const catchUpDetail = "not ready to decide: the subsystem facts published before boot are still being applied; retry later"

// decideAfterCatchUp answers every POST 503 dependency-unavailable (RETRYABLE) while the subsystem facts published
// before boot are still being applied: a request decided on that state could be refused for good (decision D7). It
// runs before the Idempotency middleware, so a refused attempt reserves and stores no key. ruling P4-R20
func (s *Server) decideAfterCatchUp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.CaughtUp != nil {
			if err := s.CaughtUp(); err != nil {
				// carry (Task 26 review): the caller gets a generic detail; the gate's error (topics, lag, a broker
				// address) goes to the log only.
				slog.WarnContext(r.Context(), "not ready to decide", "error", logSafe(errdesc.Text(err)), "path", logSafe(r.URL.Path))
				writeProblem(w, r, dependencyUnavailable, catchUpDetail)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
