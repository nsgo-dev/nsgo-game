package analytics

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

// TokenVerifier verifies a bearer account token. *authtoken.Verifier implements it.
type TokenVerifier interface {
	Verify(token string) (authtoken.Claims, error)
}

// ServiceOptions configures an analytics collector Service.
type ServiceOptions struct {
	// Sink persists validated events and per-account profiles. Required.
	Sink Sink
	// Catalog validates incoming event names, property types and size caps.
	// When nil, unknown events are accepted under DefaultLimits().
	Catalog *Catalog
	// Tokens verifies optional or required Authorization: Bearer account tokens.
	Tokens TokenVerifier
	// RequireAuth refuses unauthenticated POST /v1/events requests when true.
	// When false, unauthenticated events are accepted anonymously while any
	// Authorization header that is present is still strictly verified.
	RequireAuth bool
	// MaxBatchBytes caps the uncompressed POST /v1/events body (DefaultMaxBatchBytes when <= 0).
	MaxBatchBytes int
	// MaxBatchEvents caps events in one POST /v1/events batch (DefaultMaxBatchEvents when <= 0).
	MaxBatchEvents int
	// AllowedOrigins sets browser CORS origins permitted by Handler().
	AllowedOrigins []string
	// Now overrides the collector clock for tests (defaults to time.Now).
	Now func() time.Time
}

// IngestResult reports how many events in a batch were persisted vs dropped as duplicates.
type IngestResult struct {
	Accepted   int `json:"accepted"`
	Duplicates int `json:"duplicates"`
}

// Service validates, deduplicates and persists client batches, server-side
// events and per-account custom properties through a Sink.
type Service struct {
	sink           Sink
	catalog        *Catalog
	tokens         TokenVerifier
	requireAuth    bool
	maxBatchBytes  int
	maxBatchEvents int
	allowedOrigins []string
	now            func() time.Time
}

// NewService constructs a collector Service backed by opts.Sink.
func NewService(opts ServiceOptions) (*Service, error) {
	if opts.Sink == nil {
		return nil, errors.New("analytics: ServiceOptions.Sink is required")
	}
	if opts.RequireAuth && opts.Tokens == nil {
		return nil, errors.New("analytics: RequireAuth needs ServiceOptions.Tokens")
	}
	if opts.Catalog != nil {
		if err := opts.Catalog.Validate(); err != nil {
			return nil, err
		}
	}
	maxBytes := opts.MaxBatchBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBatchBytes
	}
	maxEvents := opts.MaxBatchEvents
	if maxEvents <= 0 {
		maxEvents = DefaultMaxBatchEvents
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		sink:           opts.Sink,
		catalog:        opts.Catalog,
		tokens:         opts.Tokens,
		requireAuth:    opts.RequireAuth,
		maxBatchBytes:  maxBytes,
		maxBatchEvents: maxEvents,
		allowedOrigins: append([]string(nil), opts.AllowedOrigins...),
		now:            now,
	}, nil
}

// Ingest validates a batch of client events, writes non-duplicate records to
// the sink and updates the authenticated account's first-seen/last-seen window.
func (s *Service) Ingest(ctx context.Context, account string, events []Event) (IngestResult, error) {
	if len(events) == 0 {
		return IngestResult{}, nil
	}
	if len(events) > s.maxBatchEvents {
		return IngestResult{}, fmt.Errorf("analytics: batch has %d events, max %d", len(events), s.maxBatchEvents)
	}
	received := s.now().UTC()
	records := make([]Record, len(events))
	var earliest, latest time.Time
	for i, ev := range events {
		if err := s.validateEvent(ev); err != nil {
			return IngestResult{}, fmt.Errorf("event[%d]: %w", i, err)
		}
		ts := ev.Time.UTC()
		if ts.IsZero() {
			ts = received
		}
		ev.Time = ts
		records[i] = Record{
			V:          RecordVersion,
			ReceivedAt: received,
			Account:    account,
			Source:     SourceClient,
			Event:      ev,
		}
		if earliest.IsZero() || ts.Before(earliest) {
			earliest = ts
		}
		if latest.IsZero() || ts.After(latest) {
			latest = ts
		}
	}
	accepted, err := s.sink.WriteEvents(ctx, records)
	if err != nil {
		return IngestResult{}, err
	}
	if account != "" {
		if _, err := s.sink.UpdateProfile(ctx, account, earliest, nil); err != nil {
			return IngestResult{}, err
		}
		if !latest.Equal(earliest) {
			if _, err := s.sink.UpdateProfile(ctx, account, latest, nil); err != nil {
				return IngestResult{}, err
			}
		}
	}
	return IngestResult{
		Accepted:   accepted,
		Duplicates: len(records) - accepted,
	}, nil
}

// Emit validates and records a single server-side event (such as a match result
// or granted purchase) through the same catalog and sink as client batches.
func (s *Service) Emit(ctx context.Context, account string, ev Event) error {
	if err := s.validateEvent(ev); err != nil {
		return err
	}
	received := s.now().UTC()
	ts := ev.Time.UTC()
	if ts.IsZero() {
		ts = received
	}
	ev.Time = ts
	rec := Record{
		V:          RecordVersion,
		ReceivedAt: received,
		Account:    account,
		Source:     SourceServer,
		Event:      ev,
	}
	if _, err := s.sink.WriteEvents(ctx, []Record{rec}); err != nil {
		return err
	}
	if account != "" {
		if _, err := s.sink.UpdateProfile(ctx, account, ts, nil); err != nil {
			return err
		}
	}
	return nil
}

// UpdateProperties validates and merges per-account custom scalar properties
// while updating the account's first-seen and last-seen timestamps.
func (s *Service) UpdateProperties(ctx context.Context, account string, props map[string]any) (AccountProfile, error) {
	if account == "" {
		return AccountProfile{}, ErrInvalidAccount
	}
	if err := ValidateProperties(props, s.limits()); err != nil {
		return AccountProfile{}, err
	}
	return s.sink.UpdateProfile(ctx, account, s.now().UTC(), props)
}

// Profile returns the stored AccountProfile for account, or ErrProfileNotFound.
func (s *Service) Profile(ctx context.Context, account string) (AccountProfile, error) {
	if account == "" {
		return AccountProfile{}, ErrInvalidAccount
	}
	return s.sink.Profile(ctx, account)
}

func (s *Service) limits() Limits {
	if s.catalog != nil {
		return s.catalog.Limits()
	}
	return DefaultLimits()
}

func (s *Service) validateEvent(ev Event) error {
	if s.catalog != nil {
		return s.catalog.ValidateEvent(ev)
	}
	return ValidateEvent(ev, DefaultLimits())
}
