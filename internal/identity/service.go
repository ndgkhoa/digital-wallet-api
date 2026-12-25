// Package identity holds users, their wallets, sessions and roles.
package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ndgkhoa/digital-wallet-api/internal/audit"
	"github.com/ndgkhoa/digital-wallet-api/internal/ledger"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/clock"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/ids"
	"github.com/ndgkhoa/digital-wallet-api/internal/platform/postgres"
)

const (
	detailSessionID = "session_id"
	detailReason    = "reason"
)

type Config struct {
	PrivacyPolicyVersion string
	SessionTTL           time.Duration
}

type Deps struct {
	DB           *postgres.DB
	Ledger       *ledger.Service
	Hasher       *PasswordHasher
	PINHasher    *PINHasher
	AccessTokens *AccessTokens
	Audit        *audit.Log
	Clock        clock.Clock
}

type Service struct {
	cfg  Config
	deps Deps
	repo *repository
	// decoy keeps unknown-phone logins as slow as real ones.
	decoy string
}

func NewService(ctx context.Context, cfg Config, deps Deps) (*Service, error) {
	if deps.DB == nil || deps.Ledger == nil || deps.Hasher == nil || deps.PINHasher == nil || deps.AccessTokens == nil || deps.Audit == nil || deps.Clock == nil {
		return nil, errors.New("identity service needs a database, the ledger, password and PIN hashers, access tokens, the audit log and a clock")
	}
	if cfg.PrivacyPolicyVersion == "" || cfg.SessionTTL <= 0 {
		return nil, errors.New("identity service needs a privacy policy version and a session TTL")
	}
	decoy, err := deps.Hasher.Hash(ctx, ids.New().String())
	if err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, deps: deps, repo: newRepository(deps.DB.Pool()), decoy: decoy}, nil
}

// Register creates a customer and their VND wallet, a ledger liability.
func (s *Service) Register(ctx context.Context, cmd RegisterCommand) (Profile, error) {
	return s.CreateUser(ctx, cmd, RoleCustomer)
}

// CreateUser is Register with any role, for seeding and staff tooling.
func (s *Service) CreateUser(ctx context.Context, cmd RegisterCommand, role Role) (Profile, error) {
	phone, err := cmd.validate()
	if err != nil {
		return Profile{}, err
	}
	if !role.Valid() {
		return Profile{}, fmt.Errorf("%w: role %q", ErrInvalidRegistration, role)
	}
	if cmd.PrivacyPolicyVersion != s.cfg.PrivacyPolicyVersion {
		return Profile{}, ErrPrivacyPolicyOutdated
	}
	hash, err := s.deps.Hasher.Hash(ctx, cmd.Password)
	if err != nil {
		return Profile{}, err
	}
	userID, err := postgres.InTxValue(ctx, s.deps.DB, func(tx pgx.Tx) (uuid.UUID, error) {
		repo := s.repo.WithTx(tx)
		userID, err := repo.insertUser(ctx, newUser{
			phoneNumber:          phone,
			fullName:             cmd.FullName,
			passwordHash:         hash,
			role:                 role,
			privacyPolicyVersion: cmd.PrivacyPolicyVersion,
			consentedAt:          s.deps.Clock.Now(),
		})
		if err != nil {
			return uuid.Nil, err
		}
		account, err := s.deps.Ledger.OpenAccount(ctx, tx, ledger.OpenAccountCommand{Type: ledger.Liability, Currency: money.VND})
		if err != nil {
			return uuid.Nil, err
		}
		walletID, err := repo.insertWallet(ctx, userID, account.ID(), money.VND)
		if err != nil {
			return uuid.Nil, err
		}
		if role != RoleMerchant {
			return userID, nil
		}
		return userID, s.openReceiptAccounts(ctx, tx, walletID, money.VND)
	})
	if err != nil {
		return Profile{}, fmt.Errorf("register user: %w", err)
	}
	return s.repo.profile(ctx, userID)
}

func (s *Service) Login(ctx context.Context, cmd LoginCommand) (Session, error) {
	creds, err := s.credentials(ctx, cmd.PhoneNumber)
	if errors.Is(err, ErrUserNotFound) {
		_, _ = s.deps.Hasher.Verify(ctx, cmd.Password, s.decoy)
		return Session{}, ErrInvalidCredentials
	}
	if err != nil {
		return Session{}, err
	}
	ok, err := s.deps.Hasher.Verify(ctx, cmd.Password, creds.passwordHash)
	if err != nil {
		return Session{}, err
	}
	if !ok {
		refused := audit.Record{ActorID: creds.userID, Action: "user.login_refused", SubjectID: creds.userID}
		return Session{}, errors.Join(ErrInvalidCredentials, s.deps.Audit.WriteAlone(ctx, s.deps.DB, refused))
	}
	actor := Actor{UserID: creds.userID, SessionID: ids.New(), Role: creds.role}
	expiresAt := s.deps.Clock.Now().Add(s.cfg.SessionTTL)
	refresh, digest := newRefreshToken()
	err = s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		if err := repo.insertSession(ctx, actor.SessionID, actor.UserID, expiresAt); err != nil {
			return err
		}
		if err := repo.insertRefreshToken(ctx, actor.SessionID, digest); err != nil {
			return err
		}
		return s.deps.Audit.Write(ctx, tx, audit.Record{
			ActorID: actor.UserID, Action: "user.logged_in", SubjectID: actor.UserID,
			Details: map[string]string{detailSessionID: actor.SessionID.String()},
		})
	})
	if err != nil {
		return Session{}, fmt.Errorf("start session: %w", err)
	}
	return s.session(actor, refresh, expiresAt)
}

// Refresh rotates the token pair; reusing an old token revokes the session.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (Session, error) {
	var (
		actor     Actor
		expiresAt time.Time
		reused    bool
	)
	next, digest := newRefreshToken()
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		repo := s.repo.WithTx(tx)
		state, err := repo.lockRefreshToken(ctx, refreshTokenDigest(refreshToken))
		if err != nil {
			return err
		}
		now := s.deps.Clock.Now()
		if state.revoked || !now.Before(state.expiresAt) {
			return ErrInvalidRefreshToken
		}
		if reused = state.used; reused {
			if err := repo.revokeSession(ctx, state.sessionID, revokedOnTokenReuse, now); err != nil {
				return err
			}
			return s.deps.Audit.Write(ctx, tx, audit.Record{
				ActorID: state.userID, Action: "session.revoked", SubjectID: state.userID,
				Details: map[string]string{detailSessionID: state.sessionID.String(), detailReason: revokedOnTokenReuse},
			})
		}
		if err := repo.markRefreshTokenUsed(ctx, state.id, now); err != nil {
			return err
		}
		actor = Actor{UserID: state.userID, SessionID: state.sessionID, Role: state.role}
		expiresAt = state.expiresAt
		return repo.insertRefreshToken(ctx, state.sessionID, digest)
	})
	switch {
	case err != nil:
		return Session{}, fmt.Errorf("refresh session: %w", err)
	case reused:
		return Session{}, ErrRefreshTokenReused
	}
	return s.session(actor, next, expiresAt)
}

func (s *Service) Logout(ctx context.Context, actor Actor) error {
	err := s.deps.DB.InTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.WithTx(tx).revokeSession(ctx, actor.SessionID, revokedOnLogout, s.deps.Clock.Now()); err != nil {
			return err
		}
		return s.deps.Audit.Write(ctx, tx, audit.Record{
			ActorID: actor.UserID, Action: "user.logged_out", SubjectID: actor.UserID,
			Details: map[string]string{detailSessionID: actor.SessionID.String()},
		})
	})
	if err != nil {
		return fmt.Errorf("log out: %w", err)
	}
	return nil
}

func (s *Service) Profile(ctx context.Context, actor Actor) (Profile, error) {
	return s.repo.profile(ctx, actor.UserID)
}

func (s *Service) credentials(ctx context.Context, phoneNumber string) (credentials, error) {
	phone, err := ParsePhoneNumber(phoneNumber)
	if err != nil {
		return credentials{}, ErrUserNotFound
	}
	return s.repo.credentials(ctx, phone)
}

func (s *Service) session(actor Actor, refreshToken string, expiresAt time.Time) (Session, error) {
	access, err := s.deps.AccessTokens.Issue(actor)
	if err != nil {
		return Session{}, err
	}
	return Session{ID: actor.SessionID, AccessToken: access, RefreshToken: refreshToken, ExpiresAt: expiresAt}, nil
}
