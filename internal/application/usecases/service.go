// Package usecases is material-flow-control's application layer: one Service whose every write runs in one unit
// of work under the flow lock, and whose subsystem calls are queued as commands (ADR 0002).
package usecases

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/domain/layout"
	"github.com/IQVO/material-flow-control/internal/domain/transportrequest"
)

var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrRequestConflict    = errors.New("the transport_request_id was used with another request")
	ErrRequestNotFound    = errors.New("transport request not found")
	ErrTrackNotFound      = errors.New("container track not found")
	ErrStationNotFound    = errors.New("station not found")
	ErrAsrsNotFound       = errors.New("AS/RS not found") // carry (Task 20 review): EquipmentUnits names a layout AS/RS
	ErrUnknownLocation    = errors.New("the location is not a place of this automation")
	ErrTransportEnded     = errors.New("the transport has ended")
	ErrNotCancellable     = errors.New("the transport cannot be cancelled now")
	ErrNotInClarification = errors.New("the container is not in clarification")
	// ErrTransportExpired: ruling P4-R22, an ACCEPTED request whose order the retention purged (ADR 0008). FINAL: the
	// record is kept, so the id never becomes new again and a retry never re-executes.
	ErrTransportExpired = errors.New("the transport request has expired: its order was purged after the retention window")

	// The area restriction errors; the HTTP catalogue maps them by identity.
	ErrInvalidRestriction    = errors.New("invalid area restriction")
	ErrUnknownArea           = errors.New("unknown automation area")
	ErrAreaAlreadyRestricted = errors.New("the automation area already has an open restriction")
	ErrRestrictionConflict   = errors.New("the restriction_id was used with another request")
	ErrRestrictionNotFound   = errors.New("area restriction not found")
)

// RejectedError is a transport rejection. Its record and TransportRejected are committed (replay class OUTCOME).
type RejectedError struct {
	RequestID string
	Reason    transportrequest.Reason
	Detail    string
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("transport request %s rejected: %s (%s)", e.RequestID, e.Reason, e.Detail)
}

// Config holds the use-case tunables (cmd/api reads them from the environment).
type Config struct {
	LegRetryLimit      int
	LegRequestDeadline time.Duration
	LegTimeout         time.Duration
	RetryInitial       time.Duration
	RetryMax           time.Duration
	DispatchBatch      int
	HistoryLimit       int
	// AreaCommandRetry spaces the calls that close and reopen an automation area and the re-check of a held leg.
	AreaCommandRetry time.Duration
	// AreaCloseDeadline is how long a restriction with no accepted close may stay REQUESTED before it is stalled.
	AreaCloseDeadline time.Duration
}

// DefaultConfig is decisions D13, D14 and D16.
func DefaultConfig() Config {
	return Config{LegRetryLimit: 2, LegRequestDeadline: 300 * time.Second, LegTimeout: 900 * time.Second,
		RetryInitial: time.Second, RetryMax: 30 * time.Second, DispatchBatch: 16, HistoryLimit: 20,
		AreaCommandRetry: 5 * time.Second, AreaCloseDeadline: 60 * time.Second}
}

// Deps are the Service's ports. Asrs, Amr, Metrics and Kick may be nil (the read-only binaries).
type Deps struct {
	UoW          ports.UnitOfWork
	Lock         ports.FlowLock
	Requests     ports.TransportRequests
	Orders       ports.TransportOrders
	Tracks       ports.ContainerTracks
	Stations     ports.StationQueues
	Capacities   ports.Capacities
	Units        ports.EquipmentUnits
	Commands     ports.Commands
	Restrictions ports.Restrictions
	Inbox        ports.ProcessedEvents
	Sink         ports.EventSink
	Asrs         ports.AsrsClient
	Amr          ports.AmrClient
	Clock        ports.Clock
	IDs          ports.IDs
	Metrics      ports.TransportMetrics
	Kick         ports.Kicker
	Log          *slog.Logger
}

// Service is the application.
type Service struct {
	l   *layout.Layout
	cfg Config
	d   Deps
}

// NewService checks the required dependencies.
func NewService(l *layout.Layout, cfg Config, d Deps) (*Service, error) {
	if l == nil {
		return nil, errors.New("usecases: a layout is required")
	}
	required := []struct {
		name string
		v    any
	}{{"UoW", d.UoW}, {"Lock", d.Lock}, {"Requests", d.Requests}, {"Orders", d.Orders}, {"Tracks", d.Tracks},
		{"Stations", d.Stations}, {"Capacities", d.Capacities}, {"Units", d.Units}, {"Commands", d.Commands}, {"Restrictions", d.Restrictions},
		{"Inbox", d.Inbox}, {"Sink", d.Sink}, {"Clock", d.Clock}, {"IDs", d.IDs}}
	for _, r := range required {
		if r.v == nil {
			return nil, fmt.Errorf("usecases: dependency %s is required", r.name)
		}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{l: l, cfg: cfg, d: d}, nil
}

// Layout is the loaded material-flow layout.
func (s *Service) Layout() *layout.Layout { return s.l }

func (s *Service) now() time.Time { return s.d.Clock.Now().UTC().Truncate(time.Microsecond) }

// write runs fn in one unit of work under the flow lock and kicks the dispatcher after commit.
func (s *Service) write(ctx context.Context, fn func(ctx context.Context) error) error {
	return s.d.UoW.Do(ctx, func(ctx context.Context) error {
		if err := s.d.Lock.Lock(ctx); err != nil {
			return err
		}
		if err := fn(ctx); err != nil {
			return err
		}
		if s.d.Kick != nil {
			s.d.UoW.AfterCommit(ctx, s.d.Kick.Kick)
		}
		return nil
	})
}

// consume applies one Kafka fact: the inbox claim and every effect in one unit of work (checklist item 3).
func (s *Service) consume(ctx context.Context, eventID, eventType string, fn func(ctx context.Context) error) error {
	return s.write(ctx, func(ctx context.Context) error {
		fresh, err := s.d.Inbox.Claim(ctx, eventID, eventType, s.now())
		if err != nil || !fresh {
			return err
		}
		return fn(ctx)
	})
}
