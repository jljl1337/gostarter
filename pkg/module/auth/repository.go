package auth

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jljl1337/gostarter/pkg/repository"
)

type account struct {
	ID           string `db:"id"`
	Username     string `db:"username"`
	PasswordHash string `db:"password_hash"`
	Role         string `db:"role"`
	CreatedAt    string `db:"created_at"`
	UpdatedAt    string `db:"updated_at"`
}

func (a account) ToPublic() Account {
	return Account{
		ID:        a.ID,
		Username:  a.Username,
		Role:      a.Role,
		CreatedAt: a.CreatedAt,
		UpdatedAt: a.UpdatedAt,
	}
}

type session struct {
	ID        string  `db:"id"`
	AccountID *string `db:"account_id"`
	Token     string  `db:"token"`
	CSRFToken string  `db:"csrf_token"`
	ExpiresAt string  `db:"expires_at"`
	CreatedAt string  `db:"created_at"`
	UpdatedAt string  `db:"updated_at"`
}

func (s session) ToPublic() Session {
	return Session{
		ID:        s.ID,
		AccountID: s.AccountID,
		ExpiresAt: s.ExpiresAt,
		CreatedAt: s.CreatedAt,
		UpdatedAt: s.UpdatedAt,
	}
}

type updateAccountParams struct {
	ID           string  `db:"id"`
	Username     *string `db:"username"`
	PasswordHash *string `db:"password_hash"`
	Role         *string `db:"role"`
	UpdatedAt    string  `db:"updated_at"`
}

type NewRepository func(*repository.Database) (Repository, error)

type NewRepositoryTx func(context.Context, *repository.Database, *sql.TxOptions) (Repository, repository.RollbackFunc, repository.CommitFunc, error)

type Repository interface {
	// CreateAccount persists a new account.
	CreateAccount(ctx context.Context, account account) error

	// GetAllAccount retrieves all accounts.
	GetAllAccount(ctx context.Context) ([]account, error)

	// GetAccountCountByRole retrieves the count of accounts by role.
	GetAccountCountByRole(ctx context.Context, role string) (int, error)

	// GetAccountByID retrieves an account by its ID.
	GetAccountByID(ctx context.Context, id string) (*account, error)

	// GetAccountByUsername retrieves an account by its username.
	GetAccountByUsername(ctx context.Context, username string) (*account, error)

	// UpdateAccount updates an account's information.
	UpdateAccount(ctx context.Context, params updateAccountParams) error

	// DeleteAccount deletes an account by its ID.
	DeleteAccount(ctx context.Context, id string) error

	// CreateSession persists a new session.
	CreateSession(ctx context.Context, session session) error

	// GetSessionByToken retrieves a session by its token.
	GetSessionByToken(ctx context.Context, token string) (*session, error)

	// UpdateSessionByToken updates a session's expiration time by its token.
	UpdateSessionByToken(ctx context.Context, token, expiresAt, now string) error

	// UpdateSessionByAccountID updates the expiration time of all sessions
	// associated with a specific account ID of the given session with current
	// time.
	UpdateSessionByAccountID(ctx context.Context, accountID, now string) (int64, error)

	// DeleteSessionByExpiration deletes sessions by expiration time.
	DeleteSessionByExpiration(ctx context.Context, expiresAt string) (int64, error)
}

type defaultRepository struct {
	queryer *repository.Queryer
}

func newDefaultRepository(db *repository.Database) (Repository, error) {
	queryer, err := repository.NewQueryer(db)
	if err != nil {
		return nil, fmt.Errorf("failed to create queryer: %w", err)
	}

	return &defaultRepository{
		queryer: queryer,
	}, nil
}

func newDefaultRepositoryTx(ctx context.Context, db *repository.Database, opts *sql.TxOptions) (Repository, repository.RollbackFunc, repository.CommitFunc, error) {
	queryer, rollback, commit, err := repository.NewQueryerTx(ctx, db, opts)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to create queryer with transaction: %w", err)
	}

	repository := &defaultRepository{
		queryer: queryer,
	}

	return repository, rollback, commit, nil
}

func (r *defaultRepository) CreateAccount(ctx context.Context, account account) error {
	const statement = `
		INSERT INTO
			gs_account (
				id,
				username,
				password_hash,
				role,
				created_at,
				updated_at
			) VALUES (
				:id,
				:username,
				:password_hash,
				:role,
				:created_at,
				:updated_at
			)
	`

	return r.queryer.NamedExecOneRowContext(ctx, statement, account)
}

func (r *defaultRepository) GetAllAccount(ctx context.Context) ([]account, error) {
	const statement = `
		SELECT
			*
		FROM
			gs_account
	`

	var accountList []account
	err := r.queryer.SelectContext(ctx, &accountList, statement)
	if err != nil {
		return nil, err
	}

	return accountList, nil
}

func (r *defaultRepository) GetAccountCountByRole(ctx context.Context, role string) (int, error) {
	const statement = `
		SELECT
			COUNT(id) AS count
		FROM
			gs_account
		WHERE
			role = :role
	`

	type params struct {
		Role string `db:"role"`
	}

	var count int
	err := r.queryer.NamedGetContext(ctx, &count, statement, params{Role: role})
	if err != nil {
		return 0, err
	}

	return count, nil
}

func (r *defaultRepository) GetAccountByID(ctx context.Context, id string) (*account, error) {
	const statement = `
		SELECT
			*
		FROM
			gs_account
		WHERE
			id = :id
	`

	type params struct {
		ID string `db:"id"`
	}

	var accountList []account
	err := r.queryer.NamedSelectContext(ctx, &accountList, statement, params{ID: id})
	if err != nil {
		return nil, err
	}

	if len(accountList) == 0 {
		return nil, nil
	}

	return &accountList[0], nil
}

func (r *defaultRepository) GetAccountByUsername(ctx context.Context, username string) (*account, error) {
	const statement = `
		SELECT
			*
		FROM
			gs_account
		WHERE
			username = :username
	`

	type params struct {
		Username string `db:"username"`
	}

	var accountList []account
	err := r.queryer.NamedSelectContext(ctx, &accountList, statement, params{Username: username})
	if err != nil {
		return nil, err
	}

	if len(accountList) == 0 {
		return nil, nil
	}

	return &accountList[0], nil
}

func (r *defaultRepository) UpdateAccount(ctx context.Context, params updateAccountParams) error {
	const statement = `
		UPDATE
			gs_account
		SET
			username = COALESCE(:username, username),
			password_hash = COALESCE(:password_hash, password_hash),
			role = COALESCE(:role, role),
			updated_at = :updated_at
		WHERE
			id = :id
	`

	return r.queryer.NamedExecOneRowContext(ctx, statement, params)
}

func (r *defaultRepository) DeleteAccount(ctx context.Context, id string) error {
	const statement = `
		DELETE FROM
			gs_account
		WHERE
			id = :id
	`

	type params struct {
		ID string `db:"id"`
	}

	return r.queryer.NamedExecOneRowContext(ctx, statement, params{ID: id})
}

func (r *defaultRepository) CreateSession(ctx context.Context, session session) error {
	const statement = `
		INSERT INTO
			gs_session (
				id,
				account_id,
				token,
				csrf_token,
				expires_at,
				created_at,
				updated_at
			) VALUES (
				:id,
				:account_id,
				:token,
				:csrf_token,
				:expires_at,
				:created_at,
				:updated_at
			)
	`

	return r.queryer.NamedExecOneRowContext(ctx, statement, session)
}

func (r *defaultRepository) GetSessionByToken(ctx context.Context, token string) (*session, error) {
	const statement = `
		SELECT
			*
		FROM
			gs_session
		WHERE
			token = :token
	`

	type params struct {
		Token string `db:"token"`
	}

	var sessionList []session
	err := r.queryer.NamedSelectContext(ctx, &sessionList, statement, params{Token: token})
	if err != nil {
		return nil, err
	}

	if len(sessionList) == 0 {
		return nil, nil
	}

	return &sessionList[0], nil
}

func (r *defaultRepository) UpdateSessionByToken(ctx context.Context, token, expiresAt, now string) error {
	const statement = `
		UPDATE
			gs_session
		SET
			expires_at = :expires_at,
			updated_at = :updated_at
		WHERE
			token = :token
	`

	type params struct {
		Token     string `db:"token"`
		ExpiresAt string `db:"expires_at"`
		UpdatedAt string `db:"updated_at"`
	}

	return r.queryer.NamedExecOneRowContext(ctx, statement, params{
		Token:     token,
		ExpiresAt: expiresAt,
		UpdatedAt: now,
	})
}

func (r *defaultRepository) UpdateSessionByAccountID(ctx context.Context, accountID, now string) (int64, error) {
	const statement = `
		UPDATE
			gs_session
		SET
			expires_at = :expires_at,
			updated_at = :updated_at
		WHERE
			account_id = :account_id
	`

	type params struct {
		AccountID string `db:"account_id"`
		ExpiresAt string `db:"expires_at"`
		UpdatedAt string `db:"updated_at"`
	}

	return r.queryer.NamedExecRowsAffectedContext(ctx, statement, params{
		AccountID: accountID,
		ExpiresAt: now,
		UpdatedAt: now,
	})
}

func (r *defaultRepository) DeleteSessionByExpiration(ctx context.Context, expiresAt string) (int64, error) {
	const statement = `
		DELETE FROM
			gs_session
		WHERE
			expires_at <= :expires_at
	`

	type params struct {
		ExpiresAt string `db:"expires_at"`
	}

	return r.queryer.NamedExecRowsAffectedContext(ctx, statement, params{ExpiresAt: expiresAt})
}
