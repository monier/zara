package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// StreamCheckInterval is how often an open stream re-checks its session and vault in the database
// and sends a keep-alive comment.
var StreamCheckInterval = 20 * time.Second

// Stream-only event types: hello opens every stream with the current seq; sync tells the client
// that events may have been missed (it compares seq and reloads).
const (
	eventHello = "hello"
	eventSync  = "sync"
)

// Events answers GET /api/v1/vaults/{id}/events — the owner stream of plan section 7, as
// server-sent events. Each event is `id: <seq>`, `event: <type>`, `data: {vaultId, seq, type,
// itemId?}`: ids and seq, never content. On (re)connect, to any instance, the stream starts with
// `hello` carrying the vault's seq from the database; a client whose last seq differs reloads.
func (c *VaultsController) Events(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	// Subscribe before reading the seq, so nothing committed in between is lost.
	sub := c.events.Subscribe(uuidText(id))
	defer sub.Close()

	ctx := r.Context()
	seq, err := c.vaults.StreamState(ctx, principal, id)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "retry: 2000\n\n")
	send := func(kind string, event services.VaultEvent) bool {
		event.Type = kind
		data, _ := json.Marshal(event)
		// nosemgrep: go.lang.security.audit.xss.no-fprintf-to-responsewriter.no-fprintf-to-responsewriter -- a text/event-stream frame (nosniff is set), not HTML: kind is one of the fixed event names and data is json.Marshal output
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Seq, kind, data); err != nil {
			return false
		}
		return controller.Flush() == nil
	}
	current := func(kind string) bool {
		seq, err := c.vaults.StreamState(ctx, principal, id)
		if errors.Is(err, services.ErrNotFound) {
			send(services.EventVaultGone, services.VaultEvent{VaultID: uuidText(id), Seq: seq})
			return false
		}
		if err != nil {
			httpx.LogFailure(ctx, c.logger, slog.LevelWarn, "vault stream check failed", err)
			return true
		}
		return send(kind, services.VaultEvent{VaultID: uuidText(id), Seq: seq})
	}
	// Owner-only events carry the fresh share counters, read here (NOTIFY carries ids only).
	lastViewers := int32(-1)
	sendShare := func(kind string) bool {
		counters, seq, err := c.vaults.ShareCounters(ctx, principal, id)
		if err != nil {
			return true // the next check decides whether the vault is gone
		}
		lastViewers = counters.Viewers
		return send(kind, services.VaultEvent{VaultID: uuidText(id), Seq: seq, Share: &counters})
	}
	if !send(eventHello, services.VaultEvent{VaultID: uuidText(id), Seq: seq}) {
		return
	}
	if counters, _, err := c.vaults.ShareCounters(ctx, principal, id); err == nil {
		lastViewers = counters.Viewers
	}

	ticker := time.NewTicker(StreamCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-sub.Events():
			if services.OwnerOnlyEvent(event.Type) {
				if !sendShare(event.Type) {
					return
				}
				continue
			}
			if !send(event.Type, event) || event.Type == services.EventVaultGone {
				return
			}
		case <-sub.Resync():
			if !current(eventSync) {
				return
			}
		case <-ticker.C:
			// The session may have ended or the vault expired meanwhile (a paused retention job
			// never keeps an expired vault visible).
			if _, err := c.vaults.StreamState(ctx, principal, id); errors.Is(err, services.ErrNotFound) {
				send(services.EventVaultGone, services.VaultEvent{VaultID: uuidText(id)})
				return
			}
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || controller.Flush() != nil {
				return
			}
			// A viewer stream on an instance that stopped refreshing its row drops out of the
			// count without any event: re-read it here.
			if counters, _, err := c.vaults.ShareCounters(ctx, principal, id); err == nil && counters.Viewers != lastViewers {
				if !sendShare(services.EventViewersChanged) {
					return
				}
			}
		}
	}
}

// uuidText is the canonical text of a UUID, as events and subscriptions name vaults.
func uuidText(id pgtype.UUID) string {
	v, _ := id.Value()
	s, _ := v.(string)
	return s
}
