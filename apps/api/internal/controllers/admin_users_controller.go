package controllers

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// AdminUsersController serves the user administration routes of plan section 5 (Global-ReadWrite,
// enforced at the route). No response carries key material: the browser that sent it already has
// it, and nobody else may.
type AdminUsersController struct {
	users     services.UserAdminService
	validator *validation.Validator
	logger    *slog.Logger
}

// NewAdminUsersController returns the controller.
func NewAdminUsersController(users services.UserAdminService, validator *validation.Validator, logger *slog.Logger) *AdminUsersController {
	return &AdminUsersController{users: users, validator: validator, logger: logger}
}

// List answers GET /api/v1/admin/users?status=&skip=&take= — pending registrations first.
func (c *AdminUsersController) List(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	status := query.Get("status")
	switch status {
	case "", services.StatusPending, services.StatusActive, services.StatusDisabled:
	default:
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, "status must be pending, active or disabled.")
		return
	}
	skip, okSkip := intParam(query.Get("skip"), 0)
	take, okTake := intParam(query.Get("take"), defaultPageSize)
	if !okSkip || !okTake || skip < 0 || take < 1 {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, "skip and take must be non-negative whole numbers.")
		return
	}
	take = min(take, maxPageSize)

	out, err := c.users.List(r.Context(), services.ListUsersInputs{Status: status, Skip: skip, Take: take})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	items := make([]AdminUserListItem, 0, len(out.Items))
	for _, u := range out.Items {
		items = append(items, toAdminUserListItem(u))
	}
	httpx.SuccessPaged(w, items, httpx.Page{Skip: skip, Take: take, Total: out.Total})
}

// Create answers POST /api/v1/admin/users: an active account that must change its temporary
// password at first sign-in.
func (c *AdminUsersController) Create(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	var req CreateUserRequest
	if !decodeBody(w, r, &req) {
		return
	}
	req.Email = normalizeEmail(req.Email)
	if !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.users.Create(r.Context(), services.CreateUserInputs{
		Actor: principal.UserID,
		Email: req.Email,
		Role:  req.Role,
		Keys:  newKeyMaterial(req.AuthKey, req.KdfSalt, req.KdfParams, req.WrappedAccountKey),
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusCreated, AdminUserResponse{User: toAdminUserListItem(out)})
}

// Update answers PUT /api/v1/admin/users/{id}: email, role and status together.
func (c *AdminUsersController) Update(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := c.userID(w, r)
	if !ok {
		return
	}
	var req UpdateUserRequest
	if !decodeBody(w, r, &req) {
		return
	}
	req.Email = normalizeEmail(req.Email)
	if !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.users.Update(r.Context(), services.UpdateUserInputs{
		Actor: principal.UserID, ID: id, Email: req.Email, Role: req.Role, Status: req.Status,
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, AdminUserResponse{User: toAdminUserListItem(out)})
}

// Approve answers POST /api/v1/admin/users/{id}/approve.
func (c *AdminUsersController) Approve(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := c.userID(w, r)
	if !ok {
		return
	}
	out, err := c.users.Approve(r.Context(), principal.UserID, id)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, AdminUserResponse{User: toAdminUserListItem(out)})
}

// Delete answers DELETE /api/v1/admin/users/{id} — also the "Reject" of a registration.
func (c *AdminUsersController) Delete(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := c.userID(w, r)
	if !ok {
		return
	}
	if err := c.users.Delete(r.Context(), principal.UserID, id); err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, nil)
}

// ResetPassword answers POST /api/v1/admin/users/{id}/reset-password.
func (c *AdminUsersController) ResetPassword(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := c.userID(w, r)
	if !ok {
		return
	}
	var req ResetPasswordRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.users.ResetPassword(r.Context(), services.ResetPasswordInputs{
		Actor: principal.UserID,
		ID:    id,
		Keys:  newKeyMaterial(req.AuthKey, req.KdfSalt, req.KdfParams, req.WrappedAccountKey),
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, AdminUserResponse{User: toAdminUserListItem(out)})
}

// userID reads the {id} path value; anything that is not a UUID is a resource that does not exist.
func (c *AdminUsersController) userID(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if err := id.Scan(chi.URLParam(r, "id")); err != nil || !id.Valid {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such account.")
		return pgtype.UUID{}, false
	}
	return id, true
}

// fail maps each typed service error to its envelope; anything else is an unexpected fault.
func (c *AdminUsersController) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, services.ErrNotFound):
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such account.")
	case errors.Is(err, services.ErrEmailTaken):
		httpx.Failure(w, http.StatusConflict, CodeEmailTaken, "Another account already has this email.")
	case errors.Is(err, services.ErrLastAdministrator):
		httpx.Failure(w, http.StatusConflict, CodeLastAdministrator, "This is the last active SuperAdmin: it cannot be demoted, disabled or deleted.")
	case errors.Is(err, services.ErrSelfAction):
		httpx.Failure(w, http.StatusConflict, CodeOwnAccount, "You cannot delete, disable or reset your own account here.")
	case errors.Is(err, services.ErrNotPending):
		httpx.Failure(w, http.StatusConflict, CodeNotPending, "This account is not waiting for approval.")
	case errors.Is(err, services.ErrAccountPending):
		httpx.Failure(w, http.StatusConflict, CodeAccountPending, "Approve or reject this registration first.")
	case errors.Is(err, services.ErrNotPasswordAccount):
		httpx.Failure(w, http.StatusConflict, CodeNotPasswordAccount, "This account does not sign in with a password.")
	default:
		c.logger.ErrorContext(r.Context(), "user administration failed", slog.String("error", err.Error()))
		httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
	}
}

func intParam(value string, fallback int) (int, bool) {
	if value == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(value)
	return n, err == nil
}

func formatOptionalTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}
