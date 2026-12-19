package note

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jljl1337/gostarter/pkg/repository"
)

type note struct {
	ID         string `db:"id"`
	AccountID  string `db:"account_id"`
	Body       string `db:"body"`
	Positivity int    `db:"positivity"`
	CreatedAt  string `db:"created_at"`
	UpdatedAt  string `db:"updated_at"`
}

func (n note) ToPublic() Note {
	return Note(n)
}

type updateNoteParams struct {
	ID         string  `db:"id"`
	Body       *string `db:"body"`
	Positivity *int    `db:"positivity"`
	UpdatedAt  string  `db:"updated_at"`
}

type NewRepository func(*repository.Database) (Repository, error)

type NewRepositoryTx func(context.Context, *repository.Database, *sql.TxOptions) (Repository, repository.RollbackFunc, repository.CommitFunc, error)

type Repository interface {
	CreateNote(ctx context.Context, note note) error

	GetNoteByID(ctx context.Context, id string) (*note, error)

	GetNoteByAccountID(ctx context.Context, accountID string) ([]note, error)

	UpdateNoteByID(ctx context.Context, arg updateNoteParams) error

	DeleteNoteByID(ctx context.Context, id string) error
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

func (r *defaultRepository) CreateNote(ctx context.Context, note note) error {
	const statement = `
		INSERT INTO
			note (
				id,
				account_id,
				body,
				positivity,
				created_at,
				updated_at
			) VALUES (
				:id,
				:account_id,
				:body,
				:positivity,
				:created_at,
				:updated_at
			)
	`

	return r.queryer.NamedExecOneRowContext(ctx, statement, note)
}

func (r *defaultRepository) GetNoteByID(ctx context.Context, id string) (*note, error) {
	const statement = `
		SELECT
			*
		FROM
			note
		WHERE
			id = :id
	`

	type params struct {
		ID string `db:"id"`
	}

	var noteList []note
	err := r.queryer.NamedSelectContext(ctx, &noteList, statement, params{ID: id})
	if err != nil {
		return nil, err
	}

	if len(noteList) == 0 {
		return nil, nil
	}

	return &noteList[0], nil
}

func (r *defaultRepository) GetNoteByAccountID(ctx context.Context, accountID string) ([]note, error) {
	const statement = `
		SELECT
			*
		FROM
			note
		WHERE
			account_id = :account_id
		ORDER BY
			updated_at DESC,
			created_at DESC,
			id DESC
	`

	type params struct {
		AccountID string `db:"account_id"`
	}

	var noteList []note
	err := r.queryer.NamedSelectContext(ctx, &noteList, statement, params{AccountID: accountID})
	if err != nil {
		return nil, err
	}

	return noteList, nil
}

func (r *defaultRepository) UpdateNoteByID(ctx context.Context, arg updateNoteParams) error {
	const statement = `
		UPDATE
			note
		SET
			body = COALESCE(:body, body),
			positivity = COALESCE(:positivity, positivity),
			updated_at = :updated_at
		WHERE
			id = :id
	`

	return r.queryer.NamedExecOneRowContext(ctx, statement, arg)
}

func (r *defaultRepository) DeleteNoteByID(ctx context.Context, id string) error {
	const statement = `
		DELETE FROM
			note
		WHERE
			id = :id
	`

	type params struct {
		ID string `db:"id"`
	}

	return r.queryer.NamedExecOneRowContext(ctx, statement, params{ID: id})
}
