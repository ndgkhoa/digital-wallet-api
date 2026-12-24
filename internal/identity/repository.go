package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ndgkhoa/digital-wallet-api/internal/identity/store"
	"github.com/ndgkhoa/digital-wallet-api/internal/money"
)

const (
	uniqueViolation     = "23505"
	phoneNumberKey      = "users_phone_number_key"
	checkViolation      = "23514"
	moneyInFlight       = "wallets_closed_without_money_in_flight"
	revokedOnLogout     = "logout"
	revokedOnTokenReuse = "refresh_reuse"
)

type repository struct {
	q *store.Queries
}

type credentials struct {
	userID       uuid.UUID
	passwordHash string
	role         Role
}

type refreshTokenState struct {
	id        uuid.UUID
	used      bool
	sessionID uuid.UUID
	userID    uuid.UUID
	role      Role
	expiresAt time.Time
	revoked   bool
}

type pinState struct {
	hash     string
	attempts pinAttempts
}

// pinAttempts counts wrong PINs since the last right one; lockouts counts the locks they caused in a row.
type pinAttempts struct {
	failedAttempts int
	lockouts       int
	lockedUntil    time.Time
}

type newUser struct {
	phoneNumber          PhoneNumber
	fullName             string
	passwordHash         string
	role                 Role
	privacyPolicyVersion string
	consentedAt          time.Time
}

func (r *repository) WithTx(tx pgx.Tx) *repository {
	return &repository{q: r.q.WithTx(tx)}
}

func (r *repository) insertUser(ctx context.Context, u newUser) (uuid.UUID, error) {
	phone := u.phoneNumber.String()
	row, err := r.q.InsertUser(ctx, store.InsertUserParams{
		PhoneNumber:          &phone,
		FullName:             u.fullName,
		PasswordHash:         u.passwordHash,
		Role:                 string(u.role),
		PrivacyPolicyVersion: u.privacyPolicyVersion,
		ConsentedAt:          u.consentedAt,
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == phoneNumberKey {
		return uuid.Nil, ErrPhoneNumberTaken
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert user: %w", err)
	}
	return row.ID, nil
}

func (r *repository) insertWallet(ctx context.Context, userID, accountID uuid.UUID, currency money.Currency) (uuid.UUID, error) {
	id, err := r.q.InsertWallet(ctx, store.InsertWalletParams{UserID: userID, AccountID: accountID, Currency: string(currency)})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert wallet: %w", err)
	}
	return id, nil
}

func (r *repository) credentials(ctx context.Context, phone PhoneNumber) (credentials, error) {
	p := phone.String()
	row, err := r.q.GetCredentials(ctx, &p)
	if errors.Is(err, pgx.ErrNoRows) {
		return credentials{}, ErrUserNotFound
	}
	if err != nil {
		return credentials{}, fmt.Errorf("get credentials: %w", err)
	}
	return credentials{userID: row.ID, passwordHash: row.PasswordHash, role: Role(row.Role)}, nil
}

func (r *repository) profile(ctx context.Context, userID uuid.UUID) (Profile, error) {
	row, err := r.q.GetProfile(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrUserNotFound
	}
	if err != nil {
		return Profile{}, fmt.Errorf("get profile %s: %w", userID, err)
	}
	var phone PhoneNumber
	if row.PhoneNumber != nil {
		phone = PhoneNumber(*row.PhoneNumber)
	}
	return Profile{
		UserID:      row.ID,
		PhoneNumber: phone,
		FullName:    row.FullName,
		Role:        Role(row.Role),
		Status:      UserStatus(row.Status),
		WalletID:    row.WalletID,
		CreatedAt:   row.CreatedAt.UTC(),
	}, nil
}

func (r *repository) insertSession(ctx context.Context, id, userID uuid.UUID, expiresAt time.Time) error {
	if err := r.q.InsertSession(ctx, store.InsertSessionParams{ID: id, UserID: userID, ExpiresAt: expiresAt}); err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

func (r *repository) insertRefreshToken(ctx context.Context, sessionID uuid.UUID, digest []byte) error {
	if err := r.q.InsertRefreshToken(ctx, sessionID, digest); err != nil {
		return fmt.Errorf("insert refresh token: %w", err)
	}
	return nil
}

// LockRefreshToken serialises refreshes of one session.
func (r *repository) lockRefreshToken(ctx context.Context, digest []byte) (refreshTokenState, error) {
	row, err := r.q.LockRefreshToken(ctx, digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return refreshTokenState{}, ErrInvalidRefreshToken
	}
	if err != nil {
		return refreshTokenState{}, fmt.Errorf("lock refresh token: %w", err)
	}
	return refreshTokenState{
		id:        row.ID,
		used:      row.UsedAt != nil,
		sessionID: row.SessionID,
		userID:    row.UserID,
		role:      Role(row.Role),
		expiresAt: row.ExpiresAt.UTC(),
		revoked:   row.RevokedAt != nil,
	}, nil
}

func (r *repository) markRefreshTokenUsed(ctx context.Context, id uuid.UUID, at time.Time) error {
	if err := r.q.MarkRefreshTokenUsed(ctx, &at, id); err != nil {
		return fmt.Errorf("mark refresh token used: %w", err)
	}
	return nil
}

func (r *repository) revokeSession(ctx context.Context, id uuid.UUID, reason string, at time.Time) error {
	if err := r.q.RevokeSession(ctx, store.RevokeSessionParams{ID: id, RevokedAt: &at, RevokeReason: &reason}); err != nil {
		return fmt.Errorf("revoke session %s: %w", id, err)
	}
	return nil
}

func (r *repository) activeRole(ctx context.Context, userID uuid.UUID) (Role, error) {
	role, err := r.q.GetActiveRole(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUserNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get active role: %w", err)
	}
	return Role(role), nil
}

func (r *repository) passwordHash(ctx context.Context, userID uuid.UUID) (string, error) {
	hash, err := r.q.GetPasswordHash(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUserNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get password hash: %w", err)
	}
	return hash, nil
}

func (r *repository) upsertPIN(ctx context.Context, userID uuid.UUID, pinHash string) error {
	if err := r.q.UpsertPIN(ctx, userID, pinHash); err != nil {
		return fmt.Errorf("save PIN: %w", err)
	}
	return nil
}

func (r *repository) lockPIN(ctx context.Context, userID uuid.UUID) (pinState, error) {
	row, err := r.q.LockPIN(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return pinState{}, ErrPINNotSet
	}
	if err != nil {
		return pinState{}, fmt.Errorf("lock PIN: %w", err)
	}
	if UserStatus(row.Status) != UserActive {
		return pinState{}, ErrUserNotFound
	}
	state := pinState{hash: row.PinHash, attempts: pinAttempts{failedAttempts: int(row.FailedAttempts), lockouts: int(row.Lockouts)}}
	if row.LockedUntil != nil {
		state.attempts.lockedUntil = row.LockedUntil.UTC()
	}
	return state, nil
}

// SavePINAttempts stores the counts and the lock; a zero lockedUntil clears the lock.
func (r *repository) savePINAttempts(ctx context.Context, userID uuid.UUID, a pinAttempts) error {
	params := store.SavePINAttemptsParams{UserID: userID, FailedAttempts: int64(a.failedAttempts), Lockouts: int64(a.lockouts)}
	if !a.lockedUntil.IsZero() {
		params.LockedUntil = &a.lockedUntil
	}
	if err := r.q.SavePINAttempts(ctx, params); err != nil {
		return fmt.Errorf("save PIN attempts: %w", err)
	}
	return nil
}

func (r *repository) consent(ctx context.Context, userID uuid.UUID) (string, time.Time, error) {
	row, err := r.q.GetConsent(ctx, userID)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("get consent: %w", err)
	}
	return row.PrivacyPolicyVersion, row.ConsentedAt.UTC(), nil
}

func (r *repository) wallet(ctx context.Context, userID uuid.UUID) (ExportedWallet, error) {
	row, err := r.q.GetWallet(ctx, userID)
	if err != nil {
		return ExportedWallet{}, fmt.Errorf("get wallet: %w", err)
	}
	return ExportedWallet{ID: row.ID, Currency: row.Currency, Status: row.Status, CreatedAt: row.CreatedAt.UTC()}, nil
}

func (r *repository) sessions(ctx context.Context, userID uuid.UUID) ([]ExportedSession, error) {
	rows, err := r.q.ListSessions(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	sessions := make([]ExportedSession, len(rows))
	for i, row := range rows {
		sessions[i] = ExportedSession{ID: row.ID, CreatedAt: row.CreatedAt.UTC(), ExpiresAt: row.ExpiresAt.UTC()}
		if row.RevokedAt != nil {
			revokedAt := row.RevokedAt.UTC()
			sessions[i].RevokedAt = &revokedAt
		}
		if row.RevokeReason != nil {
			sessions[i].RevokeReason = *row.RevokeReason
		}
	}
	return sessions, nil
}

func (r *repository) lockWallet(ctx context.Context, userID uuid.UUID) (walletID, accountID uuid.UUID, status WalletStatus, err error) {
	row, err := r.q.LockWallet(ctx, userID)
	if err != nil {
		return uuid.Nil, uuid.Nil, "", fmt.Errorf("lock wallet: %w", err)
	}
	return row.ID, row.AccountID, WalletStatus(row.Status), nil
}

func (r *repository) lockWalletByID(ctx context.Context, id uuid.UUID) (Wallet, error) {
	row, err := r.q.LockWalletByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Wallet{}, ErrWalletUnknown
	}
	return toWallet(row, err)
}

func (r *repository) setWalletStatus(ctx context.Context, id uuid.UUID, status WalletStatus, at time.Time) (time.Time, error) {
	updatedAt, err := r.q.SetWalletStatus(ctx, store.SetWalletStatusParams{Status: string(status), UpdatedAt: at, ID: id})
	if err != nil {
		return time.Time{}, fmt.Errorf("set wallet status: %w", err)
	}
	return updatedAt, nil
}

func (r *repository) closeUser(ctx context.Context, userID, walletID uuid.UUID) error {
	if err := r.q.CloseUser(ctx, userID); err != nil {
		return fmt.Errorf("pseudonymise user: %w", err)
	}
	if err := r.q.CloseWallet(ctx, walletID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == checkViolation && pgErr.ConstraintName == moneyInFlight {
			return ErrBalanceNotZero
		}
		return fmt.Errorf("close wallet: %w", err)
	}
	if err := r.q.ClearPIN(ctx, userID); err != nil {
		return fmt.Errorf("clear PIN: %w", err)
	}
	return nil
}

func (r *repository) revokeUserSessions(ctx context.Context, userID uuid.UUID, at time.Time) error {
	if err := r.q.RevokeUserSessions(ctx, &at, userID); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return nil
}

func (r *repository) walletByUser(ctx context.Context, userID uuid.UUID) (Wallet, error) {
	return toWallet(r.q.GetWalletByUser(ctx, userID))
}

func (r *repository) walletByID(ctx context.Context, id uuid.UUID) (Wallet, error) {
	return toWallet(r.q.GetWalletByID(ctx, id))
}

func (r *repository) walletByPhone(ctx context.Context, phone PhoneNumber) (Wallet, error) {
	number := phone.String()
	row, err := r.q.GetWalletByPhone(ctx, &number)
	return toWallet(row.Wallet, err)
}

func (r *repository) walletStatuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]WalletStatus, error) {
	rows, err := r.q.GetWalletStatuses(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("get wallet statuses: %w", err)
	}
	statuses := make(map[uuid.UUID]WalletStatus, len(rows))
	for _, row := range rows {
		statuses[row.ID] = WalletStatus(row.Status)
	}
	return statuses, nil
}

func newRepository(db store.DBTX) *repository {
	return &repository{q: store.New(db)}
}

func (r *repository) insertReceiptAccount(ctx context.Context, walletID uuid.UUID, shard int, accountID uuid.UUID, currency money.Currency) error {
	err := r.q.InsertReceiptAccount(ctx, store.InsertReceiptAccountParams{
		WalletID: walletID, Shard: int64(shard), AccountID: accountID, Currency: string(currency),
	})
	if err != nil {
		return fmt.Errorf("insert receipt account: %w", err)
	}
	return nil
}

func (r *repository) receiptAccounts(ctx context.Context, accountID uuid.UUID) (ReceiptAccounts, error) {
	ids, err := r.q.GetReceiptAccounts(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("get receipt accounts: %w", err)
	}
	return ids, nil
}

func toWallet(row store.Wallet, err error) (Wallet, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Wallet{}, ErrWalletNotFound
	}
	if err != nil {
		return Wallet{}, fmt.Errorf("get wallet: %w", err)
	}
	currency, err := money.ParseCurrency(row.Currency)
	if err != nil {
		return Wallet{}, err
	}
	return Wallet{ID: row.ID, UserID: row.UserID, AccountID: row.AccountID, Currency: currency, Status: WalletStatus(row.Status)}, nil
}

func (r *repository) insertMerchant(ctx context.Context, userID uuid.UUID, clientIdentity string, at time.Time) error {
	err := r.q.InsertMerchant(ctx, store.InsertMerchantParams{UserID: userID, ClientIdentity: clientIdentity, CreatedAt: at})
	if err != nil {
		return fmt.Errorf("register merchant: %w", err)
	}
	return nil
}

func (r *repository) merchantWallet(ctx context.Context, clientIdentity string) (Wallet, error) {
	row, err := r.q.GetMerchantWallet(ctx, clientIdentity)
	if errors.Is(err, pgx.ErrNoRows) {
		return Wallet{}, ErrMerchantNotFound
	}
	if err != nil {
		return Wallet{}, fmt.Errorf("find merchant: %w", err)
	}
	return toWallet(row.Wallet, nil)
}
