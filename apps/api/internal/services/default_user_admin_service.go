package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
	"zara/api/internal/framework/blobs"
	"zara/api/internal/framework/security"
)

// DefaultUserAdminService implements UserAdminService over PostgreSQL.
type DefaultUserAdminService struct {
	pool  *pgxpool.Pool
	blobs blobs.Store
	// expiry removes the pending expiry jobs of the vaults an account takes with it.
	expiry VaultExpiryPlanner
	logger *slog.Logger
}

// NewUserAdminService returns the user administration service.
func NewUserAdminService(pool *pgxpool.Pool, logger *slog.Logger) *DefaultUserAdminService {
	return &DefaultUserAdminService{pool: pool, logger: logger}
}

// WithBlobs sets the chunk store: deleting or resetting an account removes its vaults' chunks.
func (s *DefaultUserAdminService) WithBlobs(store blobs.Store) *DefaultUserAdminService {
	s.blobs = store
	return s
}

// WithExpiry sets the planner whose pending per-vault expiry jobs a deletion removes.
func (s *DefaultUserAdminService) WithExpiry(planner VaultExpiryPlanner) *DefaultUserAdminService {
	s.expiry = planner
	return s
}

// List implements UserAdminService.
func (s *DefaultUserAdminService) List(ctx context.Context, in ListUsersInputs) (ListUsersOutputs, error) {
	q := db.New(s.pool)
	status := pgtype.Text{String: in.Status, Valid: in.Status != ""}
	total, err := q.CountUsers(ctx, status)
	if err != nil {
		return ListUsersOutputs{}, fmt.Errorf("count users: %w", err)
	}
	rows, err := q.ListUsers(ctx, db.ListUsersParams{Status: status, Skip: int32(in.Skip), Take: int32(in.Take)})
	if err != nil {
		return ListUsersOutputs{}, fmt.Errorf("list users: %w", err)
	}
	admins, err := q.CountActiveAdministrators(ctx)
	if err != nil {
		return ListUsersOutputs{}, fmt.Errorf("count administrators: %w", err)
	}
	grants := map[string]bool{}
	out := ListUsersOutputs{Items: make([]UserSummary, 0, len(rows)), Total: int(total)}
	for _, row := range rows {
		admin, err := s.isActiveAdministrator(ctx, q, row, grants)
		if err != nil {
			return ListUsersOutputs{}, err
		}
		out.Items = append(out.Items, summarize(row, admin && admins == 1))
	}
	return out, nil
}

// Create implements UserAdminService.
func (s *DefaultUserAdminService) Create(ctx context.Context, in CreateUserInputs) (UserSummary, error) {
	authHash, params, err := hashKeyMaterial(in.Keys)
	if err != nil {
		return UserSummary{}, err
	}
	id, err := newUUID()
	if err != nil {
		return UserSummary{}, err
	}
	user, err := db.New(s.pool).InsertAdministeredUser(ctx, db.InsertAdministeredUserParams{
		ID:                id,
		Email:             in.Email,
		RoleCode:          in.Role,
		AuthHash:          pgtype.Text{String: authHash, Valid: true},
		KdfSalt:           in.Keys.KdfSalt,
		KdfParams:         params,
		WrappedAccountKey: in.Keys.WrappedAccountKey,
		Actor:             uuidString(in.Actor),
	})
	if isUniqueViolation(err) {
		return UserSummary{}, ErrEmailTaken
	}
	if err != nil {
		return UserSummary{}, fmt.Errorf("create user: %w", err)
	}
	s.logger.InfoContext(ctx, "account created by an administrator", slog.String("userId", uuidString(user.ID)),
		slog.String("role", user.RoleCode), slog.String("actor", uuidString(in.Actor)))
	return summarize(user, false), nil
}

// Update implements UserAdminService.
func (s *DefaultUserAdminService) Update(ctx context.Context, in UpdateUserInputs) (UserSummary, error) {
	var out UserSummary
	err := s.inTx(ctx, func(q *db.Queries) error {
		if err := q.LockAdministratorGuard(ctx); err != nil {
			return fmt.Errorf("administrator guard: %w", err)
		}
		user, err := lockUser(ctx, q, in.ID)
		if err != nil {
			return err
		}
		if user.Status == StatusPending {
			return ErrAccountPending
		}
		if err := s.guardLastAdministrator(ctx, q, user, in.Role, in.Status); err != nil {
			return err
		}
		if sameID(in.Actor, in.ID) && in.Status == StatusDisabled {
			return ErrSelfAction
		}
		updated, err := q.UpdateUserProfile(ctx, db.UpdateUserProfileParams{
			ID: in.ID, Email: in.Email, RoleCode: in.Role, Status: in.Status, Actor: uuidString(in.Actor),
		})
		if isUniqueViolation(err) {
			return ErrEmailTaken
		}
		if err != nil {
			return fmt.Errorf("update user: %w", err)
		}
		if updated.Status == StatusDisabled {
			// A disabled account keeps no session, on any instance (plan section 6.1).
			if err := q.DeleteUserSessions(ctx, in.ID); err != nil {
				return fmt.Errorf("revoke sessions: %w", err)
			}
		}
		last, err := s.isLastAdministrator(ctx, q, updated)
		if err != nil {
			return err
		}
		out = summarize(updated, last)
		return nil
	})
	if err != nil {
		return UserSummary{}, err
	}
	s.logger.InfoContext(ctx, "account changed by an administrator", slog.String("userId", out.ID),
		slog.String("role", out.Role), slog.String("status", out.Status), slog.String("actor", uuidString(in.Actor)))
	return out, nil
}

// Approve implements UserAdminService.
func (s *DefaultUserAdminService) Approve(ctx context.Context, actor, id pgtype.UUID) (UserSummary, error) {
	q := db.New(s.pool)
	user, err := q.ApproveUser(ctx, db.ApproveUserParams{ID: id, Actor: uuidString(actor)})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, gerr := q.GetUserByID(ctx, id); errors.Is(gerr, pgx.ErrNoRows) {
			return UserSummary{}, ErrNotFound
		}
		return UserSummary{}, ErrNotPending
	}
	if err != nil {
		return UserSummary{}, fmt.Errorf("approve user: %w", err)
	}
	s.logger.InfoContext(ctx, "registration approved", slog.String("userId", uuidString(id)), slog.String("actor", uuidString(actor)))
	return summarize(user, false), nil
}

// Delete implements UserAdminService.
func (s *DefaultUserAdminService) Delete(ctx context.Context, actor, id pgtype.UUID) error {
	var removed []pgtype.UUID
	err := inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockAdministratorGuard(ctx); err != nil {
			return fmt.Errorf("administrator guard: %w", err)
		}
		user, err := lockUser(ctx, q, id)
		if err != nil {
			return err
		}
		if err := s.guardLastAdministrator(ctx, q, user, "", ""); err != nil {
			return err
		}
		if sameID(actor, id) {
			return ErrSelfAction
		}
		// The account's vaults go first, so their open streams are told (vault.gone); sessions go
		// with the row (ON DELETE CASCADE). Their chunks are removed once this commits.
		ids, err := deleteVaultsOfOwner(ctx, tx, q, s.expiry, id)
		if err != nil {
			return err
		}
		removed = ids
		if err := q.DeleteUser(ctx, id); err != nil {
			return fmt.Errorf("delete user: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	removeBlobs(ctx, s.blobs, s.logger, removed, pgtype.UUID{}, pgtype.UUID{})
	s.logger.InfoContext(ctx, "account deleted by an administrator", slog.String("userId", uuidString(id)), slog.String("actor", uuidString(actor)))
	return nil
}

// ResetPassword implements UserAdminService.
func (s *DefaultUserAdminService) ResetPassword(ctx context.Context, in ResetPasswordInputs) (UserSummary, error) {
	authHash, params, err := hashKeyMaterial(in.Keys)
	if err != nil {
		return UserSummary{}, err
	}
	var out UserSummary
	var removed []pgtype.UUID
	err = inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
		user, err := lockUser(ctx, q, in.ID)
		if err != nil {
			return err
		}
		switch {
		case user.Status == StatusPending:
			return ErrAccountPending
		case user.AuthMethod != AuthMethodPassword:
			return ErrNotPasswordAccount
		case sameID(in.Actor, in.ID):
			return ErrSelfAction
		}
		updated, err := q.ResetUserKeys(ctx, db.ResetUserKeysParams{
			ID:                in.ID,
			AuthHash:          pgtype.Text{String: authHash, Valid: true},
			KdfSalt:           in.Keys.KdfSalt,
			KdfParams:         params,
			WrappedAccountKey: in.Keys.WrappedAccountKey,
			Actor:             uuidString(in.Actor),
		})
		if err != nil {
			return fmt.Errorf("reset keys: %w", err)
		}
		if err := q.DeleteUserSessions(ctx, in.ID); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}
		// The old account key is gone, so nothing wrapped under it can be opened again: the
		// account's vaults are deleted (plan assumption A-4).
		ids, err := deleteVaultsOfOwner(ctx, tx, q, s.expiry, in.ID)
		if err != nil {
			return err
		}
		removed = ids
		last, err := s.isLastAdministrator(ctx, q, updated)
		if err != nil {
			return err
		}
		out = summarize(updated, last)
		return nil
	})
	if err != nil {
		return UserSummary{}, err
	}
	removeBlobs(ctx, s.blobs, s.logger, removed, pgtype.UUID{}, pgtype.UUID{})
	s.logger.InfoContext(ctx, "password reset by an administrator", slog.String("userId", out.ID), slog.String("actor", uuidString(in.Actor)))
	return out, nil
}

// guardLastAdministrator refuses a change that leaves no active Global-ReadWrite account. role and
// status are the account's values after the change; empty values mean the account is deleted.
// The caller holds LockAdministratorGuard, so the count cannot change underneath.
func (s *DefaultUserAdminService) guardLastAdministrator(ctx context.Context, q *db.Queries, user db.User, role, status string) error {
	wasAdmin, err := s.isActiveAdministrator(ctx, q, user, nil)
	if err != nil || !wasAdmin {
		return err
	}
	staysAdmin := false
	if status == StatusActive {
		if staysAdmin, err = q.RoleGrants(ctx, db.RoleGrantsParams{RoleCode: role, PermissionCode: PermissionGlobalReadWrite}); err != nil {
			return fmt.Errorf("role permissions: %w", err)
		}
	}
	if staysAdmin {
		return nil
	}
	others, err := q.CountOtherActiveAdministrators(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("count administrators: %w", err)
	}
	if others == 0 {
		return ErrLastAdministrator
	}
	return nil
}

func (s *DefaultUserAdminService) isLastAdministrator(ctx context.Context, q *db.Queries, user db.User) (bool, error) {
	admin, err := s.isActiveAdministrator(ctx, q, user, nil)
	if err != nil || !admin {
		return false, err
	}
	others, err := q.CountOtherActiveAdministrators(ctx, user.ID)
	if err != nil {
		return false, fmt.Errorf("count administrators: %w", err)
	}
	return others == 0, nil
}

// isActiveAdministrator reports whether user is active with a role granting Global-ReadWrite.
// grants, when given, memoises the role lookups of one call.
func (s *DefaultUserAdminService) isActiveAdministrator(ctx context.Context, q *db.Queries, user db.User, grants map[string]bool) (bool, error) {
	if user.Status != StatusActive {
		return false, nil
	}
	if grants != nil {
		if g, ok := grants[user.RoleCode]; ok {
			return g, nil
		}
	}
	g, err := q.RoleGrants(ctx, db.RoleGrantsParams{RoleCode: user.RoleCode, PermissionCode: PermissionGlobalReadWrite})
	if err != nil {
		return false, fmt.Errorf("role permissions: %w", err)
	}
	if grants != nil {
		grants[user.RoleCode] = g
	}
	return g, nil
}

func (s *DefaultUserAdminService) inTx(ctx context.Context, fn func(q *db.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(db.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func lockUser(ctx context.Context, q *db.Queries, id pgtype.UUID) (db.User, error) {
	user, err := q.GetUserByIDForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, ErrNotFound
	}
	if err != nil {
		return db.User{}, fmt.Errorf("read user: %w", err)
	}
	return user, nil
}

func hashKeyMaterial(keys NewKeyMaterial) (string, []byte, error) {
	authHash, err := security.HashAuthKey(keys.AuthKey)
	if err != nil {
		return "", nil, err
	}
	params, err := json.Marshal(keys.KdfParams)
	if err != nil {
		return "", nil, fmt.Errorf("kdf params: %w", err)
	}
	return authHash, params, nil
}

func summarize(user db.User, lastAdministrator bool) UserSummary {
	summary := UserSummary{
		ID:                 uuidString(user.ID),
		Email:              user.Email,
		Role:               user.RoleCode,
		Status:             user.Status,
		AuthMethod:         user.AuthMethod,
		MustChangePassword: user.MustChangePassword,
		LastAdministrator:  lastAdministrator,
		CreatedAt:          user.CreatedAt.Time,
	}
	if user.LastSignInAt.Valid {
		t := user.LastSignInAt.Time
		summary.LastSignInAt = &t
	}
	return summary
}

func sameID(a, b pgtype.UUID) bool {
	return a.Valid && b.Valid && a.Bytes == b.Bytes
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}
