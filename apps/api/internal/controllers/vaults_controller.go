package controllers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// MaxItemBody caps an item request: the base64url of the largest text item any setting allows
// (16 MiB) plus room for the rest of the JSON. A smaller setting is checked after decoding.
const MaxItemBody = (16*services.MiB+validation.SealedOverhead)*4/3 + 4096

// VaultEvents is what the owner stream needs from the live fan-out (services.EventHub).
type VaultEvents interface {
	Subscribe(vaultID string) *services.Subscription
}

// VaultsController serves the owner routes of plan section 5 (Vault-Read for reads, Vault-Write for
// changes, enforced at the route; ownership in the service — another person's vault is 404).
type VaultsController struct {
	vaults    services.VaultService
	settings  services.SettingsService
	events    VaultEvents
	files     services.FileService
	validator *validation.Validator
	logger    *slog.Logger
}

// NewVaultsController returns the controller.
func NewVaultsController(vaults services.VaultService, settings services.SettingsService, events VaultEvents, validator *validation.Validator, logger *slog.Logger) *VaultsController {
	return &VaultsController{vaults: vaults, settings: settings, events: events, validator: validator, logger: logger}
}

// List answers GET /api/v1/vaults.
func (c *VaultsController) List(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	vaults, err := c.vaults.List(r.Context(), principal.UserID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	out := make([]VaultSummaryPayload, 0, len(vaults))
	for _, v := range vaults {
		out = append(out, toVaultSummaryPayload(v))
	}
	httpx.Success(w, http.StatusOK, VaultListResponse{Vaults: out})
}

// Create answers POST /api/v1/vaults.
func (c *VaultsController) Create(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	var req CreateVaultRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.vaults.Create(r.Context(), services.CreateVaultInputs{
		Owner: principal.UserID, Tag: mustBytes(req.Tag), EncVaultID: mustBytes(req.EncVaultID),
		EncName: mustBytes(req.EncName), WrappedVKOwner: mustBytes(req.WrappedVKOwner),
		ShareSalt: mustBytes(req.ShareSalt), Verifier: mustBytes(req.Verifier),
		WrappedVKShare: mustBytes(req.WrappedVKShare), EncPassword: mustBytes(req.EncPassword),
		ExpiresInHours: req.ExpiresInHours,
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusCreated, VaultResponse{Vault: toVaultDetailPayload(out)})
}

// Get answers GET /api/v1/vaults/{id}: the vault with its items.
func (c *VaultsController) Get(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	out, err := c.vaults.Get(r.Context(), principal.UserID, id)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	payload := toVaultDetailPayload(out)
	if settings, err := c.settings.Settings(r.Context()); err == nil {
		payload.FileBytesLimit = min(settings.FileBytes, services.HardMaxFileBytes)
	}
	httpx.Success(w, http.StatusOK, VaultResponse{Vault: payload})
}

// Update answers PUT /api/v1/vaults/{id}: name and expiry together.
func (c *VaultsController) Update(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var req UpdateVaultRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.vaults.Update(r.Context(), services.UpdateVaultInputs{
		Owner: principal.UserID, ID: id, EncName: mustBytes(req.EncName), ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, VaultResponse{Vault: toVaultDetailPayload(out)})
}

// Delete answers DELETE /api/v1/vaults/{id}: the vault and its items, now.
func (c *VaultsController) Delete(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	if err := c.vaults.Delete(r.Context(), principal.UserID, id); err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, nil)
}

// GetItem answers GET /api/v1/vaults/{id}/items/{itemId}.
func (c *VaultsController) GetItem(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	itemID, ok := pathUUID(w, r, "itemId")
	if !ok {
		return
	}
	out, err := c.vaults.GetItem(r.Context(), principal.UserID, id, itemID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, ItemResponse{Item: toItemPayload(out)})
}

// CreateItem answers POST /api/v1/vaults/{id}/items.
func (c *VaultsController) CreateItem(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var req CreateItemRequest
	if !c.decodeItem(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	payload, ok := sealedPayload(w, req.EncPayload)
	if !ok {
		return
	}
	var itemID pgtype.UUID
	_ = itemID.Scan(req.ID) // validated as a UUID
	if req.Type == services.ItemTypeFile {
		c.createFileItem(w, r, principal.UserID, id, itemID, req, payload)
		return
	}
	out, err := c.vaults.CreateItem(r.Context(), services.CreateItemInputs{
		Owner: principal.UserID, VaultID: id, ItemID: itemID, EncPayload: payload,
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusCreated, ItemResponse{Item: toItemPayload(out.Item), Seq: out.Seq})
}

// UpdateItem answers PUT /api/v1/vaults/{id}/items/{itemId} (optimistic revision).
func (c *VaultsController) UpdateItem(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	itemID, ok := pathUUID(w, r, "itemId")
	if !ok {
		return
	}
	var req UpdateItemRequest
	if !c.decodeItem(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	payload, ok := sealedPayload(w, req.EncPayload)
	if !ok {
		return
	}
	out, err := c.vaults.UpdateItem(r.Context(), services.UpdateItemInputs{
		Owner: principal.UserID, VaultID: id, ItemID: itemID, BaseRev: req.BaseRev, EncPayload: payload,
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, ItemResponse{Item: toItemPayload(out.Item), Seq: out.Seq})
}

// DeleteItem answers DELETE /api/v1/vaults/{id}/items/{itemId}.
func (c *VaultsController) DeleteItem(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	itemID, ok := pathUUID(w, r, "itemId")
	if !ok {
		return
	}
	seq, err := c.vaults.DeleteItem(r.Context(), principal.UserID, id, itemID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, SeqResponse{Seq: seq})
}

// ReorderItems answers PUT /api/v1/vaults/{id}/items/order.
func (c *VaultsController) ReorderItems(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var req ReorderItemsRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	ids := make([]pgtype.UUID, len(req.ItemIDs))
	for i, s := range req.ItemIDs {
		_ = ids[i].Scan(s)
	}
	seq, err := c.vaults.ReorderItems(r.Context(), principal.UserID, id, ids)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, SeqResponse{Seq: seq})
}

// Rotate answers POST /api/v1/vaults/{id}/rotate: a new password generation, one click.
func (c *VaultsController) Rotate(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var req RotateRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.vaults.Rotate(r.Context(), services.RotateInputs{
		Owner: principal.UserID, ID: id, BasePwEpoch: req.PwEpoch, ShareSalt: mustBytes(req.ShareSalt),
		Verifier: mustBytes(req.Verifier), WrappedVKShare: mustBytes(req.WrappedVKShare), EncPassword: mustBytes(req.EncPassword),
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, VaultResponse{Vault: toVaultDetailPayload(out)})
}

// Ack answers POST /api/v1/vaults/{id}/ack: dismiss the failed-attempts warning or the automatic
// rotation notice.
func (c *VaultsController) Ack(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var req AckRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.vaults.Ack(r.Context(), principal.UserID, id, req.Kind)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, VaultResponse{Vault: toVaultDetailPayload(out)})
}

// decodeItem reads an item body under MaxItemBody; a larger body is a text over the limit.
func (c *VaultsController) decodeItem(w http.ResponseWriter, r *http.Request, dst any) bool {
	err := httpx.DecodeJSONLimit(w, r, dst, MaxItemBody)
	if err == nil {
		return true
	}
	if errors.Is(err, httpx.ErrBodyTooLarge) {
		limit := 16 * services.MiB
		if settings, serr := c.settings.Settings(r.Context()); serr == nil {
			limit = settings.TextItemBytes
		}
		c.fail(w, r, &services.LimitError{Kind: services.LimitTextItemBytes, Limit: limit})
		return false
	}
	httpx.Failure(w, http.StatusBadRequest, httpx.CodeBadRequest, "The request body is not valid JSON of the expected shape.")
	return false
}

// fail maps each typed service error to its envelope; anything else is an unexpected fault.
func (c *VaultsController) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, services.ErrStorageUnavailable) {
		httpx.LogFailure(r.Context(), c.logger, slog.LevelWarn, "chunk storage unavailable", err)
	}
	if fileFailure(w, err) {
		return
	}
	var limit *services.LimitError
	switch {
	case errors.As(err, &limit):
		code, message := limitFailure(limit)
		httpx.FailureWithData(w, http.StatusUnprocessableEntity, code, message, LimitData{Limit: limit.Limit})
	case errors.Is(err, services.ErrNotFound):
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such vault.")
	case errors.Is(err, context.Canceled):
		// the client went away (a cancelled upload or download): nothing to answer
		c.logger.DebugContext(r.Context(), "vault request cancelled by the client")
	case errors.Is(err, services.ErrTagTaken):
		httpx.Failure(w, http.StatusConflict, CodeTagTaken, "Another vault has this link. Draw another one.")
	case errors.Is(err, services.ErrItemExists):
		httpx.Failure(w, http.StatusConflict, CodeItemExists, "An item with this id exists already.")
	case errors.Is(err, services.ErrRevisionConflict):
		httpx.Failure(w, http.StatusConflict, CodeRevisionConflict, "This item changed meanwhile.")
	case errors.Is(err, services.ErrItemOrderMismatch):
		httpx.Failure(w, http.StatusConflict, CodeItemOrderMismatch, "The order must list every item of the vault once.")
	case errors.Is(err, services.ErrRotationConflict):
		httpx.Failure(w, http.StatusConflict, CodeRotationConflict, "The password was changed meanwhile.")
	case errors.Is(err, services.ErrExpiryInPast):
		httpx.Failure(w, http.StatusUnprocessableEntity, CodeExpiryInPast, "The expiry must be in the future.")
	default:
		httpx.LogFailure(r.Context(), c.logger, slog.LevelError, "vault request failed", err)
		httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
	}
}

func limitFailure(limit *services.LimitError) (string, string) {
	switch limit.Kind {
	case services.LimitTextItemBytes:
		return CodeTextTooLarge, fmt.Sprintf("A text block can hold at most %s.", formatBytes(limit.Limit))
	case services.LimitItemsPerVault:
		return CodeTooManyItems, fmt.Sprintf("A vault can hold at most %d items.", limit.Limit)
	case services.LimitFileBytes:
		return CodeFileTooLarge, fileLimitMessage(limit.Limit)
	case services.LimitVaultBytes:
		return CodeVaultTooLarge, fmt.Sprintf("A vault can hold at most %s in total.", formatBytes(limit.Limit))
	default:
		return CodeLifetimeTooLong, fmt.Sprintf("A vault can last at most %d hours after its creation.", limit.Limit)
	}
}

func formatBytes(n int64) string {
	switch {
	case n >= services.GiB && n%services.GiB == 0:
		return fmt.Sprintf("%d GiB", n/services.GiB)
	case n >= services.MiB && n%services.MiB == 0:
		return fmt.Sprintf("%d MiB", n/services.MiB)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// pathUUID reads a UUID path value; anything else is a resource that does not exist.
func pathUUID(w http.ResponseWriter, r *http.Request, name string) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if err := id.Scan(chi.URLParam(r, name)); err != nil || !id.Valid {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such vault.")
		return pgtype.UUID{}, false
	}
	return id, true
}

// sealedPayload decodes an item's ciphertext: base64url of at least a nonce and a tag.
func sealedPayload(w http.ResponseWriter, value string) ([]byte, bool) {
	payload, err := validation.DecodeBase64URL(value)
	if err != nil || len(payload) < validation.SealedOverhead {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, "encPayload is invalid (sealed).")
		return nil, false
	}
	return payload, true
}

// mustBytes decodes a value its validation rule already proved to be base64url.
func mustBytes(value string) []byte {
	b, _ := validation.DecodeBase64URL(value)
	return b
}
