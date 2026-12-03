package controllers

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// File routes (plan sections 3.4 and 5). Chunk bodies are raw ciphertext
// (application/octet-stream), never JSON: they are streamed to the blob store and from it, never
// held in memory. A chunk is at most 4 MiB + 16 bytes; a reverse proxy in front of the API must
// accept bodies of that size (e.g. nginx `client_max_body_size 5m`).

// UploadStatePayload is the data of the upload routes: which chunks the server holds.
type UploadStatePayload struct {
	ItemID     string  `json:"itemId"`
	State      string  `json:"state"`
	ChunkCount int32   `json:"chunkCount"`
	Received   []int32 `json:"received"`
}

// UploadResponse wraps UploadStatePayload.
type UploadResponse struct {
	Upload UploadStatePayload `json:"upload"`
}

func toUploadPayload(s services.UploadState) UploadStatePayload {
	received := s.Received
	if received == nil {
		received = []int32{}
	}
	return UploadStatePayload{ItemID: s.ItemID, State: s.State, ChunkCount: s.ChunkCount, Received: received}
}

// WithFiles gives the controller the file service (file items, chunks).
func (c *VaultsController) WithFiles(files services.FileService) *VaultsController {
	c.files = files
	return c
}

// WithFiles gives the controller the file service (viewer chunk downloads).
func (c *ShareController) WithFiles(files services.FileService) *ShareController {
	c.files = files
	return c
}

// pathIndex reads the {n} chunk index; anything else is a chunk that does not exist.
func pathIndex(w http.ResponseWriter, r *http.Request) (int, bool) {
	text := chi.URLParam(r, "n")
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 || n > 1<<20 || strconv.Itoa(n) != text {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such chunk.")
		return 0, false
	}
	return n, true
}

func ownerItemPath(w http.ResponseWriter, r *http.Request) (pgtype.UUID, pgtype.UUID, bool) {
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return id, id, false
	}
	itemID, ok := pathUUID(w, r, "itemId")
	return id, itemID, ok
}

// createFileItem answers POST /api/v1/vaults/{id}/items for type "file": the sealed manifest and
// the declared size and chunk count, checked against the limits before any byte is sent.
func (c *VaultsController) createFileItem(w http.ResponseWriter, r *http.Request, owner, vaultID, itemID pgtype.UUID, req CreateItemRequest, payload []byte) {
	if c.files == nil || req.Size == nil || req.ChunkCount == nil {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, "size and chunkCount are required for a file.")
		return
	}
	if len(payload) > services.MaxManifestBytes {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, "encPayload is too large for a file manifest.")
		return
	}
	out, err := c.files.CreateFile(r.Context(), services.CreateFileInputs{
		Owner: owner, VaultID: vaultID, ItemID: itemID, EncPayload: payload, Size: *req.Size, ChunkCount: *req.ChunkCount,
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusCreated, ItemResponse{Item: toItemPayload(out.Item), Seq: out.Seq})
}

// PutChunk answers PUT /api/v1/vaults/{id}/items/{itemId}/chunks/{n}: one chunk's ciphertext. The
// checks that need no body (ownership, state, index, room in the vault, declared length) run
// first; the body is then streamed to storage with a cap of its exact length.
func (c *VaultsController) PutChunk(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, itemID, ok := ownerItemPath(w, r)
	if !ok {
		return
	}
	n, ok := pathIndex(w, r)
	if !ok {
		return
	}
	slot, err := c.files.PrepareChunk(r.Context(), principal.UserID, id, itemID, n)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	if !slot.Received && r.ContentLength >= 0 && r.ContentLength != slot.Size {
		c.fail(w, r, services.ErrChunkSize)
		return
	}
	state, err := c.files.StoreChunk(r.Context(), slot, http.MaxBytesReader(w, r.Body, slot.Size+1))
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, UploadResponse{Upload: toUploadPayload(state)})
}

// Upload answers GET /api/v1/vaults/{id}/items/{itemId}/upload: the received chunks (resume).
func (c *VaultsController) Upload(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, itemID, ok := ownerItemPath(w, r)
	if !ok {
		return
	}
	state, err := c.files.Upload(r.Context(), principal.UserID, id, itemID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, UploadResponse{Upload: toUploadPayload(state)})
}

// Complete answers POST /api/v1/vaults/{id}/items/{itemId}/complete: the file becomes downloadable.
func (c *VaultsController) Complete(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, itemID, ok := ownerItemPath(w, r)
	if !ok {
		return
	}
	out, err := c.files.Complete(r.Context(), principal.UserID, id, itemID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, ItemResponse{Item: toItemPayload(out.Item), Seq: out.Seq})
}

// GetChunk answers GET /api/v1/vaults/{id}/items/{itemId}/chunks/{n}: the owner downloads a chunk
// of a complete file.
func (c *VaultsController) GetChunk(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, itemID, ok := ownerItemPath(w, r)
	if !ok {
		return
	}
	n, ok := pathIndex(w, r)
	if !ok {
		return
	}
	body, size, err := c.files.OpenOwnerChunk(r.Context(), principal.UserID, id, itemID, n)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	serveChunk(w, body, size)
}

// Chunk answers GET /api/v1/share/{tag}/items/{itemId}/chunks/{n}: a viewer downloads a chunk of a
// complete file of the vault its session opens. Another vault's item is 404.
func (c *ShareController) Chunk(w http.ResponseWriter, r *http.Request) {
	session, ok := c.session(w, r)
	if !ok {
		return
	}
	var itemID pgtype.UUID
	if err := itemID.Scan(chi.URLParam(r, "itemId")); err != nil || !itemID.Valid {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such item.")
		return
	}
	n, ok := pathIndex(w, r)
	if !ok {
		return
	}
	body, size, err := c.files.OpenViewerChunk(r.Context(), session, itemID, n)
	if errors.Is(err, services.ErrNotFound) {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such item.")
		return
	}
	if err != nil {
		c.fail(w, r, err)
		return
	}
	serveChunk(w, body, size)
}

// serveChunk streams a stored chunk: its exact length, opaque bytes.
func serveChunk(w http.ResponseWriter, body io.ReadCloser, size int64) {
	defer func() { _ = body.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

// fileFailure maps the file errors; ok is false for any other error.
func fileFailure(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, services.ErrBadFileLayout):
		httpx.Failure(w, http.StatusUnprocessableEntity, CodeFileLayout, "The chunk count does not match the file size (4 MiB chunks).")
	case errors.Is(err, services.ErrChunkSize):
		httpx.Failure(w, http.StatusUnprocessableEntity, CodeChunkSize, "The chunk does not have the length its index requires.")
	case errors.Is(err, services.ErrUploadIncomplete):
		httpx.Failure(w, http.StatusConflict, CodeUploadIncomplete, "Some chunks of this file have not arrived yet.")
	case errors.Is(err, services.ErrUploadFinished):
		httpx.Failure(w, http.StatusConflict, CodeUploadFinished, "This file is complete already.")
	case errors.Is(err, services.ErrFileNotReady):
		httpx.Failure(w, http.StatusConflict, CodeFileNotReady, "This file is still uploading.")
	case errors.Is(err, services.ErrStorageUnavailable):
		w.Header().Set("Retry-After", "5")
		httpx.Failure(w, http.StatusServiceUnavailable, CodeStorageUnavailable, "File storage is unavailable right now. Try again in a moment.")
	default:
		return false
	}
	return true
}

func fileLimitMessage(limit int64) string {
	return fmt.Sprintf("A file can be at most %s.", formatBytes(limit))
}
