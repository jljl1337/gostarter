package note

import (
	"context"
	"strings"
	"time"

	"github.com/jljl1337/gostarter/pkg/generator"
	"github.com/jljl1337/gostarter/pkg/log"
	"github.com/jljl1337/gostarter/pkg/repository"
	"github.com/jljl1337/gostarter/pkg/service"
)

type Note struct {
	ID         string `json:"id"`
	AccountID  string `json:"accountID"`
	Body       string `json:"body"`
	Positivity int    `json:"positivity"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

type enqueue func(context.Context, string) error

type Service struct {
	db                *repository.Database
	enqueuePositivity enqueue
	newRepository     NewRepository
	newRepositoryTx   NewRepositoryTx
	newID             func() string
}

func NewService(db *repository.Database, enqueuePositivity enqueue) *Service {
	return &Service{
		db:                db,
		enqueuePositivity: enqueuePositivity,
		newRepository:     newDefaultRepository,
		newRepositoryTx:   newDefaultRepositoryTx,
		newID:             generator.NewULID,
	}
}

func (s *Service) CreateNote(ctx context.Context, accountID string) error {
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	now := generator.NowISO8601()

	note := note{
		ID:         s.newID(),
		AccountID:  accountID,
		Body:       "This is a new note.",
		Positivity: 0,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	err = repo.CreateNote(ctx, note)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create note: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}

func (s *Service) GetNotesByAccountID(ctx context.Context, accountID string) ([]Note, error) {
	repo, err := s.newRepository(s.db)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to create repo: %w", err)
	}

	noteList, err := repo.GetNoteByAccountID(ctx, accountID)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to get notes by account ID: %w", err)
	}

	publicNoteList := make([]Note, len(noteList))
	for i, note := range noteList {
		publicNoteList[i] = note.ToPublic()
	}

	return publicNoteList, nil
}

func (s *Service) UpdateNotePositivityByID(ctx context.Context, noteID string) error {
	time.Sleep(1 * time.Second) // Simulate some processing time

	var positiveWords = []string{"good", "great", "excellent", "awesome", "fantastic", "amazing", "wonderful", "positive", "happy", "joyful"}
	var negativeWords = []string{"bad", "terrible", "awful", "horrible", "negative", "sad", "unhappy", "angry", "frustrated", "disappointed"}

	repo, err := s.newRepository(s.db)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo: %w", err)
	}

	note, err := repo.GetNoteByID(ctx, noteID)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to get note by ID: %w", err)
	}

	if note == nil {
		// Note can be deleted by user before the background job runs, so we
		// just return nil here.
		return nil
	}

	positivity := 0
	noteBody := strings.ToLower(note.Body)
	for _, word := range positiveWords {
		positivity += strings.Count(noteBody, word)
	}

	for _, word := range negativeWords {
		positivity -= strings.Count(noteBody, word)
	}

	updateArg := updateNoteParams{
		ID:         noteID,
		Positivity: &positivity,
		UpdatedAt:  generator.NowISO8601(),
	}

	err = repo.UpdateNoteByID(ctx, updateArg)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to update note positivity by ID: %w", err)
	}

	return nil
}

type UpdateNoteParams struct {
	ID string
	// Optional: If provided, will check if the note belongs to this account.
	// It must be provided if the note is being updated by a user.
	AccountID  *string
	Body       *string
	Positivity *int
}

func (s *Service) UpdateNoteByID(ctx context.Context, arg UpdateNoteParams) error {
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	note, err := repo.GetNoteByID(ctx, arg.ID)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to get note by ID: %w", err)
	}

	if note == nil {
		return service.NewErrorf(service.ErrTypeNotFound, "note not found")
	}

	if arg.AccountID != nil && note.AccountID != *arg.AccountID {
		return service.NewErrorf(service.ErrTypeNotFound, "note not found")
	}

	updateArg := updateNoteParams{
		ID:         arg.ID,
		Body:       arg.Body,
		Positivity: arg.Positivity,
		UpdatedAt:  generator.NowISO8601(),
	}

	err = repo.UpdateNoteByID(ctx, updateArg)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to update note by ID: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	if arg.Body != nil {
		// Enqueue the note for positivity calculation
		err := s.enqueuePositivity(ctx, arg.ID)
		if err != nil {
			log.Errorf("failed to enqueue note for positivity calculation: %v", err)
		}
	}

	return nil
}

func (s *Service) DeleteNoteByID(ctx context.Context, accountID, noteID string) error {
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	note, err := repo.GetNoteByID(ctx, noteID)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to get note by ID: %w", err)
	}

	if note == nil {
		return service.NewErrorf(service.ErrTypeNotFound, "note not found")
	}

	if note.AccountID != accountID {
		return service.NewErrorf(service.ErrTypeNotFound, "note not found")
	}

	err = repo.DeleteNoteByID(ctx, noteID)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to delete note by ID: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}
