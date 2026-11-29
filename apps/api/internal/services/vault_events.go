package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
)

// Live-update event types (plan section 7). Events carry ids and seq, never content: the client
// fetches what changed.
const (
	EventItemUpserted   = "item.upserted"
	EventItemDeleted    = "item.deleted"
	EventItemsReordered = "items.reordered"
	EventVaultUpdated   = "vault.updated"
	EventVaultGone      = "vault.gone"
	// EventShareRotated: a new password generation; viewer sessions of the old one are revoked.
	// It bumps seq like any change.
	EventShareRotated = "share.rotated"
	// EventFileProgress: a chunk of an unfinished file arrived. It carries the vault's current seq
	// without bumping it (clients never reload for it) and the upload's counters; the item itself
	// changes (item.upserted, seq bumped) when it starts and when it completes.
	EventFileProgress = "file.progress"
)

// FileProgress is how far an upload is: counters only.
type FileProgress struct {
	Received   int32 `json:"received"`
	ChunkCount int32 `json:"chunkCount"`
}

// Owner-stream-only events (plan section 7). They carry the vault's current seq without bumping
// it (nothing a viewer reads changed), and the owner stream adds the fresh share counters.
const (
	EventAttemptsChanged  = "attempts.changed"
	EventRotationRequired = "rotation.required"
	EventViewersChanged   = "viewers.changed"
)

// OwnerOnlyEvent reports whether kind is sent to the owner stream only, never to viewers.
func OwnerOnlyEvent(kind string) bool {
	return kind == EventAttemptsChanged || kind == EventRotationRequired || kind == EventViewersChanged
}

// ShareCounters is what the owner sees of a vault's sharing: counters only.
type ShareCounters struct {
	Viewers         int32  `json:"viewers"`
	FailedTotal     int32  `json:"failedTotal"`
	FailedAck       int32  `json:"failedAck"`
	FailedOnEpoch   int32  `json:"failedOnEpoch"`
	PwEpoch         int32  `json:"pwEpoch"`
	RotationPending bool   `json:"rotationPending"`
	AutoRotatedAt   string `json:"autoRotatedAt,omitempty"`
}

// VaultEvent is one change of a vault, as NOTIFY carries it between instances.
type VaultEvent struct {
	VaultID string `json:"vaultId"`
	Seq     int64  `json:"seq"`
	Type    string `json:"type"`
	ItemID  string `json:"itemId,omitempty"`
	// Share is added by the owner stream to owner-only events; NOTIFY never carries it.
	Share *ShareCounters `json:"share,omitempty"`
	// Progress accompanies file.progress.
	Progress *FileProgress `json:"progress,omitempty"`
}

// vaultEventChannel is the NOTIFY channel of a schema: instances on other schemas of the same
// database never receive it. NotifyVaultEvent builds the same name with current_schema().
func vaultEventChannel(schema string) string { return schema + ".vault_events" }

// notifyVault queues a vault event on q's transaction; PostgreSQL delivers it to every listening
// instance when the transaction commits, and never if it rolls back.
func notifyVault(ctx context.Context, q *db.Queries, vaultID pgtype.UUID, seq int64, kind string, itemID pgtype.UUID) error {
	payload, err := json.Marshal(VaultEvent{VaultID: uuidString(vaultID), Seq: seq, Type: kind, ItemID: uuidString(itemID)})
	if err != nil {
		return fmt.Errorf("event payload: %w", err)
	}
	if err := q.NotifyVaultEvent(ctx, string(payload)); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	return nil
}

// notifyFileProgress queues a file.progress event (current seq, not bumped).
func notifyFileProgress(ctx context.Context, q *db.Queries, vaultID pgtype.UUID, seq int64, itemID pgtype.UUID, progress FileProgress) error {
	payload, err := json.Marshal(VaultEvent{VaultID: uuidString(vaultID), Seq: seq, Type: EventFileProgress, ItemID: uuidString(itemID), Progress: &progress})
	if err != nil {
		return fmt.Errorf("event payload: %w", err)
	}
	if err := q.NotifyVaultEvent(ctx, string(payload)); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	return nil
}

// Subscription receives the events of one vault. When it falls behind, or the hub lost its
// listening connection for a moment, Resync fires instead: the stream re-reads the seq from the
// database and lets the client reload.
type Subscription struct {
	vaultID string
	events  chan VaultEvent
	resync  chan struct{}
	hub     *EventHub
	once    sync.Once
}

// Events delivers the vault's events in commit order.
func (s *Subscription) Events() <-chan VaultEvent { return s.events }

// Resync fires when events may have been missed.
func (s *Subscription) Resync() <-chan struct{} { return s.resync }

// Close stops the subscription.
func (s *Subscription) Close() { s.once.Do(func() { s.hub.unsubscribe(s) }) }

func (s *Subscription) signalResync() {
	select {
	case s.resync <- struct{}{}:
	default:
	}
}

// EventHub is an instance's end of the live fan-out (plan section 7): one connection LISTENs on
// the schema's channel and hands each notification to this instance's open streams of that vault.
// It holds no state another instance needs — only which local streams are open; the truth (seq,
// content) stays in PostgreSQL, and a lost connection makes every stream resync from it.
type EventHub struct {
	pool    *pgxpool.Pool
	channel string
	logger  *slog.Logger

	mu    sync.Mutex
	subs  map[string]map[*Subscription]struct{}
	ready chan struct{}
	once  sync.Once
}

// NewEventHub returns a hub for schema; Run starts listening.
func NewEventHub(pool *pgxpool.Pool, schema string, logger *slog.Logger) *EventHub {
	return &EventHub{
		pool:    pool,
		channel: vaultEventChannel(schema),
		logger:  logger,
		subs:    map[string]map[*Subscription]struct{}{},
		ready:   make(chan struct{}),
	}
}

// Ready is closed once the hub listens for the first time (tests wait on it).
func (h *EventHub) Ready() <-chan struct{} { return h.ready }

// Subscribe opens a subscription to vaultID's events. Close it when the stream ends.
func (h *EventHub) Subscribe(vaultID string) *Subscription {
	s := &Subscription{vaultID: vaultID, events: make(chan VaultEvent, 64), resync: make(chan struct{}, 1), hub: h}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[vaultID] == nil {
		h.subs[vaultID] = map[*Subscription]struct{}{}
	}
	h.subs[vaultID][s] = struct{}{}
	return s
}

func (h *EventHub) unsubscribe(s *Subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs[s.vaultID], s)
	if len(h.subs[s.vaultID]) == 0 {
		delete(h.subs, s.vaultID)
	}
}

func (h *EventHub) dispatch(event VaultEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[event.VaultID] {
		select {
		case s.events <- event:
		default:
			s.signalResync() // too slow a reader: it reloads from the database instead
		}
	}
}

func (h *EventHub) resyncAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.subs {
		for s := range subs {
			s.signalResync()
		}
	}
}

// Run listens until ctx ends, reconnecting with a growing pause after any failure. After a
// reconnection every open stream resyncs, since notifications sent meanwhile were not received.
func (h *EventHub) Run(ctx context.Context) {
	pause := 500 * time.Millisecond
	for ctx.Err() == nil {
		err := h.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		h.logger.WarnContext(ctx, "live updates: listener lost, reconnecting", slog.String("error", err.Error()))
		h.resyncAll()
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, 10*time.Second)
	}
}

func (h *EventHub) listen(ctx context.Context) error {
	acquired, err := h.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire: %w", err)
	}
	// The listening connection leaves the pool for good: it is busy waiting for notifications.
	conn := acquired.Hijack()
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{h.channel}.Sanitize()); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	h.once.Do(func() { close(h.ready) })
	// Anything that happened before LISTEN took effect is recovered by a resync.
	h.resyncAll()
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			return fmt.Errorf("wait: %w", err)
		}
		var event VaultEvent
		if err := json.Unmarshal([]byte(notification.Payload), &event); err != nil || event.VaultID == "" {
			h.logger.WarnContext(ctx, "live updates: malformed notification ignored")
			continue
		}
		h.dispatch(event)
	}
}
