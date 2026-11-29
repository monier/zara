package controllers

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// AdminUsersController serves the user administration routes (Global-ReadWrite). This draft has
// the list; the rest of plan section 5's administration arrives with the administration work.
type AdminUsersController struct {
	users  services.UserAdminService
	logger *slog.Logger
}

// NewAdminUsersController returns the controller.
func NewAdminUsersController(users services.UserAdminService, logger *slog.Logger) *AdminUsersController {
	return &AdminUsersController{users: users, logger: logger}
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
		c.logger.ErrorContext(r.Context(), "list users failed", slog.String("error", err.Error()))
		httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
		return
	}
	items := make([]AdminUserListItem, 0, len(out.Items))
	for _, u := range out.Items {
		items = append(items, AdminUserListItem{
			ID: u.ID, Email: u.Email, Role: u.Role, Status: u.Status, AuthMethod: u.AuthMethod,
			CreatedAt: u.CreatedAt.UTC().Format(time.RFC3339), LastSignInAt: formatOptionalTime(u.LastSignInAt),
		})
	}
	httpx.SuccessPaged(w, items, httpx.Page{Skip: skip, Take: take, Total: out.Total})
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
