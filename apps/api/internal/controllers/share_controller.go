package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/security"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// Answers of the viewer routes. An unknown, expired and deleted vault share one; so do a wrong
// password, a wrong epoch and a malformed verifier.
const (
	messageShareUnavailable = "This link isn't available."
	messageWrongPassword    = "Wrong password."
	messageShareWait        = "Wait before the next attempt."
	messageShareLocked      = "Too many attempts. Try again later."
	messageSharePaused      = "This vault's password is being changed. Ask the sender for the new one."
	messageViewerRequired   = "Open the link again."
	messageShareSession     = "Enter the password to open this vault."
)

// ShareController serves the viewer routes of plan section 5: no account, addressed by tag,
// read-only. Nothing it receives or logs holds a vault ID or a password.
type ShareController struct {
	shares    services.ShareService
	files     services.FileService
	events    VaultEvents
	hasher    *security.KeyedHasher
	addresses *httpx.ClientAddressResolver
	validator *validation.Validator
	logger    *slog.Logger
}

// NewShareController returns the controller.
func NewShareController(shares services.ShareService, events VaultEvents, hasher *security.KeyedHasher,
	addresses *httpx.ClientAddressResolver, validator *validation.Validator, logger *slog.Logger) *ShareController {
	return &ShareController{shares: shares, events: events, hasher: hasher, addresses: addresses, validator: validator, logger: logger}
}

// pathTag reads the {tag} path value: the canonical base64url of 16 bytes.
func pathTag(r *http.Request) ([]byte, string, bool) {
	text := chi.URLParam(r, "tag")
	tag, err := validation.DecodeBase64URL(text)
	if err != nil || len(tag) != 16 || validation.EncodeBase64URL(tag) != text {
		return nil, "", false
	}
	return tag, text, true
}

func unavailable(w http.ResponseWriter) {
	httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, messageShareUnavailable)
}

// Hello answers POST /api/v1/share/{tag}/hello.
func (c *ShareController) Hello(w http.ResponseWriter, r *http.Request) {
	tag, _, ok := pathTag(r)
	if !ok {
		unavailable(w)
		return
	}
	out, err := c.shares.Hello(r.Context(), services.HelloInputs{
		Tag: tag, ViewerID: viewerIDFrom(c.hasher, r), ClientAddress: c.addresses.Resolve(r).String(),
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if out.Issued {
		setViewerCookie(w, c.hasher, out.ViewerID)
	}
	if !out.Found {
		unavailable(w)
		return
	}
	httpx.Success(w, http.StatusOK, HelloResponse{
		ShareSalt: validation.EncodeBase64URL(out.ShareSalt), PwEpoch: out.PwEpoch, Paused: out.Paused,
		AttemptStatePayload: toAttemptStatePayload(out.State),
	})
}

// Unlock answers POST /api/v1/share/{tag}/unlock.
func (c *ShareController) Unlock(w http.ResponseWriter, r *http.Request) {
	tag, tagText, ok := pathTag(r)
	if !ok {
		unavailable(w)
		return
	}
	var req UnlockRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	verifier, err := validation.DecodeBase64URL(req.Verifier)
	if err != nil {
		verifier = nil // a malformed verifier is a wrong password, counted the same way
	}
	out, err := c.shares.Unlock(r.Context(), services.UnlockInputs{
		Tag: tag, ViewerID: viewerIDFrom(c.hasher, r), PwEpoch: req.PwEpoch, Verifier: verifier,
		ClientAddress: c.addresses.Resolve(r).String(),
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	setShareSessionCookie(w, tagText, out.Token, out.ExpiresAt)
	httpx.Success(w, http.StatusOK, UnlockResponse{
		WrappedVKShare: validation.EncodeBase64URL(out.WrappedVKShare), ShareSalt: validation.EncodeBase64URL(out.ShareSalt), PwEpoch: out.PwEpoch,
	})
}

// session resolves the request's viewer session, answering 404 or 401 itself when there is none.
func (c *ShareController) session(w http.ResponseWriter, r *http.Request) (services.ViewerSession, bool) {
	tag, tagText, ok := pathTag(r)
	if !ok {
		unavailable(w)
		return services.ViewerSession{}, false
	}
	token := ""
	if cookie, err := r.Cookie(ShareSessionCookieName); err == nil {
		token = cookie.Value
	}
	session, err := c.shares.ResolveSession(r.Context(), tag, token)
	if err != nil {
		if errors.Is(err, services.ErrUnauthenticated) && token != "" {
			clearShareSessionCookie(w, tagText)
		}
		c.fail(w, r, err)
		return services.ViewerSession{}, false
	}
	return session, true
}

// Read answers GET /api/v1/share/{tag}: the vault's ciphertext and items.
func (c *ShareController) Read(w http.ResponseWriter, r *http.Request) {
	session, ok := c.session(w, r)
	if !ok {
		return
	}
	out, err := c.shares.Read(r.Context(), session)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, SharedVaultResponse{Vault: toSharedVaultPayload(out)})
}

// ReadItem answers GET /api/v1/share/{tag}/items/{itemId}.
func (c *ShareController) ReadItem(w http.ResponseWriter, r *http.Request) {
	session, ok := c.session(w, r)
	if !ok {
		return
	}
	var itemID pgtype.UUID
	if err := itemID.Scan(chi.URLParam(r, "itemId")); err != nil || !itemID.Valid {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such item.")
		return
	}
	out, err := c.shares.ReadItem(r.Context(), session, itemID)
	if err != nil {
		if errors.Is(err, services.ErrNotFound) {
			httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such item.")
			return
		}
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, ItemResponse{Item: toItemPayload(out)})
}

// Events answers GET /api/v1/share/{tag}/events — the viewer stream of plan section 7. Same frames
// as the owner stream; owner-only events are never sent. share.rotated (a rotation, manual or
// automatic, revoked the session) and vault.gone end the stream. While open, the stream is counted
// in "Viewing now".
func (c *ShareController) Events(w http.ResponseWriter, r *http.Request) {
	session, ok := c.session(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	sub := c.events.Subscribe(uuidText(session.VaultID))
	defer sub.Close()
	seq, err := c.shares.StreamState(ctx, session)
	if err != nil {
		httpx.Failure(w, http.StatusUnauthorized, httpx.CodeUnauthorized, messageShareSession)
		return
	}
	streamID, err := c.shares.OpenStream(ctx, session)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := c.shares.CloseStream(closeCtx, session, streamID); err != nil {
			httpx.LogFailure(closeCtx, c.logger, slog.LevelWarn, "viewer stream close failed", err)
		}
	}()

	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, "retry: 2000\n\n")
	vaultID := uuidText(session.VaultID)
	send := func(kind string, event services.VaultEvent) bool {
		event.Type, event.VaultID, event.Share = kind, vaultID, nil
		data, _ := json.Marshal(event)
		// nosemgrep: go.lang.security.audit.xss.no-fprintf-to-responsewriter.no-fprintf-to-responsewriter -- a text/event-stream frame (nosniff is set), not HTML: kind is one of the fixed event names and data is json.Marshal output
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Seq, kind, data); err != nil {
			return false
		}
		return controller.Flush() == nil
	}
	// end tells the viewer why its session no longer counts: the vault is gone, or a rotation.
	end := func() {
		if live, err := c.shares.VaultLive(ctx, session.VaultID); err == nil && !live {
			send(services.EventVaultGone, services.VaultEvent{})
			return
		}
		send(services.EventShareRotated, services.VaultEvent{})
	}
	if !send(eventHello, services.VaultEvent{Seq: seq}) {
		return
	}

	ticker := time.NewTicker(StreamCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-sub.Events():
			switch {
			case event.Type == services.EventShareRotated || event.Type == services.EventVaultGone:
				send(event.Type, event)
				return
			case event.Type == services.EventRotationRequired:
				// Automatic rotation pending: the server revoked every viewer session.
				if _, err := c.shares.StreamState(ctx, session); errors.Is(err, services.ErrNotFound) {
					end()
					return
				}
			case services.OwnerOnlyEvent(event.Type):
				// never sent to viewers
			default:
				if !send(event.Type, event) {
					return
				}
			}
		case <-sub.Resync():
			seq, err := c.shares.StreamState(ctx, session)
			if errors.Is(err, services.ErrNotFound) {
				end()
				return
			}
			if err == nil && !send(eventSync, services.VaultEvent{Seq: seq}) {
				return
			}
		case <-ticker.C:
			if _, err := c.shares.StreamState(ctx, session); errors.Is(err, services.ErrNotFound) {
				end()
				return
			}
			if err := c.shares.TouchStream(ctx, streamID); err != nil {
				httpx.LogFailure(ctx, c.logger, slog.LevelWarn, "viewer stream refresh failed", err)
			}
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || controller.Flush() != nil {
				return
			}
		}
	}
}

// fail maps each typed service error to its envelope.
func (c *ShareController) fail(w http.ResponseWriter, r *http.Request, err error) {
	var attempt *services.AttemptError
	switch {
	case errors.As(err, &attempt):
		state := toAttemptStatePayload(attempt.State)
		switch attempt.Kind {
		case services.AttemptWait:
			httpx.FailureWithData(w, http.StatusTooManyRequests, CodeShareWait, messageShareWait, state)
		case services.AttemptLocked:
			httpx.FailureWithData(w, http.StatusTooManyRequests, CodeShareLocked, messageShareLocked, state)
		default:
			httpx.FailureWithData(w, http.StatusUnauthorized, CodeWrongPassword, messageWrongPassword, state)
		}
	case errors.Is(err, services.ErrNotFound):
		unavailable(w)
	case errors.Is(err, services.ErrUnauthenticated):
		httpx.Failure(w, http.StatusUnauthorized, httpx.CodeUnauthorized, messageShareSession)
	case errors.Is(err, services.ErrSharePaused):
		httpx.Failure(w, http.StatusConflict, CodeSharePaused, messageSharePaused)
	case errors.Is(err, services.ErrViewerRequired):
		httpx.Failure(w, http.StatusBadRequest, CodeViewerRequired, messageViewerRequired)
	case errors.Is(err, services.ErrRateLimited):
		httpx.Failure(w, http.StatusTooManyRequests, httpx.CodeTooManyRequests, messageRateLimited)
	case errors.Is(err, services.ErrStorageUnavailable):
		httpx.LogFailure(r.Context(), c.logger, slog.LevelWarn, "chunk storage unavailable", err)
		fileFailure(w, err)
	default:
		httpx.LogFailure(r.Context(), c.logger, slog.LevelError, "share request failed", err)
		httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
	}
}
