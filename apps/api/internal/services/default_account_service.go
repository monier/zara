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
	"zara/api/internal/framework/security"
)

const uniqueViolation = "23505"

// DefaultAccountService implements AccountService over PostgreSQL.
type DefaultAccountService struct {
	pool     *pgxpool.Pool
	sessions SessionService
	limiter  RateLimiter
	policy   RegistrationPolicy
	hasher   *security.KeyedHasher
	logger   *slog.Logger
}

// NewAccountService returns the account service.
func NewAccountService(pool *pgxpool.Pool, sessions SessionService, limiter RateLimiter, policy RegistrationPolicy,
	hasher *security.KeyedHasher, logger *slog.Logger) *DefaultAccountService {
	return &DefaultAccountService{pool: pool, sessions: sessions, limiter: limiter, policy: policy, hasher: hasher, logger: logger}
}

// Prelogin implements AccountService.
func (s *DefaultAccountService) Prelogin(ctx context.Context, email, clientAddress string) (PreloginOutputs, error) {
	allowed, err := s.limiter.Take(ctx, PreloginRule, s.clientKey(clientAddress))
	if err != nil {
		return PreloginOutputs{}, err
	}
	if !allowed {
		return PreloginOutputs{}, ErrRateLimited
	}
	user, err := db.New(s.pool).GetUserByEmail(ctx, email)
	if err == nil && user.AuthMethod == AuthMethodPassword && len(user.KdfSalt) > 0 {
		params, perr := decodeKdfParams(user.KdfParams)
		if perr != nil {
			return PreloginOutputs{}, perr
		}
		return PreloginOutputs{KdfSalt: user.KdfSalt, KdfParams: params}, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return PreloginOutputs{}, fmt.Errorf("prelogin: %w", err)
	}
	// Unknown email: the same shape, stable across calls and instances, derived from APP_SECRET.
	return PreloginOutputs{KdfSalt: s.hasher.Hash(security.PurposePreloginSalt, []byte(email))[:16], KdfParams: DefaultKdfParams}, nil
}

// Register implements AccountService.
func (s *DefaultAccountService) Register(ctx context.Context, in RegisterInputs) (SignInOutputs, error) {
	allowed, err := s.limiter.Take(ctx, RegisterRule, s.clientKey(in.ClientAddress))
	if err != nil {
		return SignInOutputs{}, err
	}
	if !allowed {
		return SignInOutputs{}, ErrRateLimited
	}

	authHash, err := security.HashAuthKey(in.AuthKey)
	if err != nil {
		return SignInOutputs{}, err
	}
	params, err := json.Marshal(in.KdfParams)
	if err != nil {
		return SignInOutputs{}, fmt.Errorf("kdf params: %w", err)
	}
	autoApprove, err := s.policy.AutoApprove(ctx)
	if err != nil {
		return SignInOutputs{}, fmt.Errorf("registration policy: %w", err)
	}
	id, err := newUUID()
	if err != nil {
		return SignInOutputs{}, err
	}

	user, err := s.insertUser(ctx, db.InsertPasswordUserParams{
		ID:                id,
		Email:             in.Email,
		AuthHash:          pgtype.Text{String: authHash, Valid: true},
		KdfSalt:           in.KdfSalt,
		KdfParams:         params,
		WrappedAccountKey: in.WrappedAccountKey,
		Actor:             uuidString(id),
	}, autoApprove)
	if err != nil {
		return SignInOutputs{}, err
	}
	s.logger.InfoContext(ctx, "account registered", slog.String("userId", uuidString(user.ID)),
		slog.String("role", user.RoleCode), slog.String("status", user.Status))
	return s.startSession(ctx, user)
}

// insertUser decides the role and status and inserts the account in one transaction under an
// advisory lock, so two simultaneous first registrations cannot both become SuperAdmin.
func (s *DefaultAccountService) insertUser(ctx context.Context, params db.InsertPasswordUserParams, autoApprove bool) (db.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return db.User{}, fmt.Errorf("register: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := db.New(tx)

	if err := q.LockFirstAccountDecision(ctx); err != nil {
		return db.User{}, fmt.Errorf("register lock: %w", err)
	}
	exists, err := q.AnyUserExists(ctx)
	if err != nil {
		return db.User{}, fmt.Errorf("register: %w", err)
	}
	switch {
	case !exists:
		params.RoleCode, params.Status = RoleSuperAdmin, StatusActive
	case autoApprove:
		params.RoleCode, params.Status = RoleStandard, StatusActive
	default:
		params.RoleCode, params.Status = RoleStandard, StatusPending
	}
	if params.Status == StatusActive {
		// Approved by the instance itself: the first-account rule or automatic approval.
		params.ValidatedBy = pgtype.Text{String: "system", Valid: true}
		params.ValidatedAt = pgtype.Timestamptz{Time: timeNow(), Valid: true}
	}

	user, err := q.InsertPasswordUser(ctx, params)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return db.User{}, ErrEmailTaken
	}
	if err != nil {
		return db.User{}, fmt.Errorf("insert user: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return db.User{}, fmt.Errorf("register commit: %w", err)
	}
	return user, nil
}

// SignIn implements AccountService.
func (s *DefaultAccountService) SignIn(ctx context.Context, in SignInInputs) (SignInOutputs, error) {
	key := s.clientKey(in.ClientAddress)
	exceeded, err := s.limiter.Exceeded(ctx, SignInFailureRule, key)
	if err != nil {
		return SignInOutputs{}, err
	}
	if exceeded {
		return SignInOutputs{}, ErrRateLimited
	}

	user, err := db.New(s.pool).GetUserByEmail(ctx, in.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		security.BurnAuthKeyCheck(in.AuthKey)
		return SignInOutputs{}, s.failSignIn(ctx, key)
	}
	if err != nil {
		return SignInOutputs{}, fmt.Errorf("sign in: %w", err)
	}
	if !user.AuthHash.Valid || user.AuthMethod != AuthMethodPassword {
		security.BurnAuthKeyCheck(in.AuthKey)
		return SignInOutputs{}, s.failSignIn(ctx, key)
	}
	ok, err := security.VerifyAuthKey(user.AuthHash.String, in.AuthKey)
	if err != nil {
		return SignInOutputs{}, fmt.Errorf("sign in: %w", err)
	}
	if !ok || user.Status == StatusDisabled {
		return SignInOutputs{}, s.failSignIn(ctx, key)
	}

	if err := db.New(s.pool).RecordSignIn(ctx, user.ID); err != nil {
		return SignInOutputs{}, fmt.Errorf("sign in: %w", err)
	}
	return s.startSession(ctx, user)
}

func (s *DefaultAccountService) failSignIn(ctx context.Context, key []byte) error {
	if err := s.limiter.Record(ctx, SignInFailureRule, key); err != nil {
		return err
	}
	return ErrInvalidCredentials
}

// SignOut implements AccountService.
func (s *DefaultAccountService) SignOut(ctx context.Context, sessionID pgtype.UUID) error {
	return s.sessions.End(ctx, sessionID)
}

// Account implements AccountService.
func (s *DefaultAccountService) Account(ctx context.Context, userID pgtype.UUID) (AccountOutputs, error) {
	q := db.New(s.pool)
	user, err := q.GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountOutputs{}, ErrNotFound
	}
	if err != nil {
		return AccountOutputs{}, fmt.Errorf("account: %w", err)
	}
	return s.describe(ctx, q, user)
}

// ChangeKeys implements AccountService.
func (s *DefaultAccountService) ChangeKeys(ctx context.Context, in ChangeKeysInputs) (AccountOutputs, error) {
	key := s.clientKey(in.ClientAddress)
	exceeded, err := s.limiter.Exceeded(ctx, SignInFailureRule, key)
	if err != nil {
		return AccountOutputs{}, err
	}
	if exceeded {
		return AccountOutputs{}, ErrRateLimited
	}

	q := db.New(s.pool)
	user, err := q.GetUserByID(ctx, in.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountOutputs{}, ErrNotFound
	}
	if err != nil {
		return AccountOutputs{}, fmt.Errorf("change keys: %w", err)
	}
	if user.AuthHash.Valid {
		ok, verr := security.VerifyAuthKey(user.AuthHash.String, in.CurrentAuthKey)
		if verr != nil {
			return AccountOutputs{}, fmt.Errorf("change keys: %w", verr)
		}
		if !ok {
			if err := s.limiter.Record(ctx, SignInFailureRule, key); err != nil {
				return AccountOutputs{}, err
			}
			return AccountOutputs{}, ErrCurrentKeyIncorrect
		}
	}

	authHash, err := security.HashAuthKey(in.AuthKey)
	if err != nil {
		return AccountOutputs{}, err
	}
	params, err := json.Marshal(in.KdfParams)
	if err != nil {
		return AccountOutputs{}, fmt.Errorf("kdf params: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AccountOutputs{}, fmt.Errorf("change keys: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tq := db.New(tx)
	if err := tq.UpdateUserKeys(ctx, db.UpdateUserKeysParams{
		ID:                in.UserID,
		AuthHash:          pgtype.Text{String: authHash, Valid: true},
		KdfSalt:           in.KdfSalt,
		KdfParams:         params,
		WrappedAccountKey: in.WrappedAccountKey,
		Actor:             uuidString(in.UserID),
	}); err != nil {
		return AccountOutputs{}, fmt.Errorf("change keys: %w", err)
	}
	if err := tq.DeleteOtherSessions(ctx, db.DeleteOtherSessionsParams{UserID: in.UserID, KeepID: in.SessionID}); err != nil {
		return AccountOutputs{}, fmt.Errorf("change keys: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AccountOutputs{}, fmt.Errorf("change keys commit: %w", err)
	}
	return s.Account(ctx, in.UserID)
}

func (s *DefaultAccountService) startSession(ctx context.Context, user db.User) (SignInOutputs, error) {
	account, err := s.describe(ctx, db.New(s.pool), user)
	if err != nil {
		return SignInOutputs{}, err
	}
	session, err := s.sessions.Start(ctx, user.ID)
	if err != nil {
		return SignInOutputs{}, err
	}
	return SignInOutputs{Account: account, Session: session}, nil
}

func (s *DefaultAccountService) describe(ctx context.Context, q *db.Queries, user db.User) (AccountOutputs, error) {
	permissions, err := effectivePermissions(ctx, q, user.ID)
	if err != nil {
		return AccountOutputs{}, err
	}
	params := DefaultKdfParams
	if len(user.KdfParams) > 0 {
		if params, err = decodeKdfParams(user.KdfParams); err != nil {
			return AccountOutputs{}, err
		}
	}
	return AccountOutputs{
		ID:                 uuidString(user.ID),
		Email:              user.Email,
		Role:               user.RoleCode,
		Status:             user.Status,
		AuthMethod:         user.AuthMethod,
		MustChangePassword: user.MustChangePassword,
		Permissions:        permissions,
		KdfSalt:            user.KdfSalt,
		KdfParams:          params,
		WrappedAccountKey:  user.WrappedAccountKey,
	}, nil
}

func (s *DefaultAccountService) clientKey(address string) []byte {
	return s.hasher.Hash(security.PurposeClientAddress, []byte(address))
}

func decodeKdfParams(raw []byte) (KdfParams, error) {
	var params KdfParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return KdfParams{}, fmt.Errorf("stored kdf params: %w", err)
	}
	return params, nil
}
