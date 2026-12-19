package management

import (
	"context"

	"github.com/jljl1337/gostarter/pkg/module/auth"
	"github.com/jljl1337/gostarter/pkg/service"
)

type authService interface {
	GetAllAccount(ctx context.Context) ([]auth.Account, error)
	GetAccountByID(ctx context.Context, id string) (*auth.Account, error)
	UpdateRole(ctx context.Context, account auth.Account, newRole string) error
	DeleteAccountByID(ctx context.Context, id string) error
	HasRole(role string) bool
	CompareRoles(currentRole, newRole string) (int, error)
}

type Service struct {
	authService authService
}

func NewService(authService authService) *Service {
	return &Service{
		authService: authService,
	}
}

func (s *Service) getAllAccount(ctx context.Context) ([]auth.Account, error) {
	accounts, err := s.authService.GetAllAccount(ctx)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to get all accounts: %w", err)
	}

	return accounts, nil
}

func (s *Service) updateRole(ctx context.Context, actor auth.Account, targetAccountID string, newRole string) error {
	targetAccount, err := s.getManagedAccountByID(ctx, actor, targetAccountID)
	if err != nil {
		return err
	}

	return s.authService.UpdateRole(ctx, *targetAccount, newRole)
}

func (s *Service) deleteAccount(ctx context.Context, actor auth.Account, targetAccountID string) error {
	targetAccount, err := s.getManagedAccountByID(ctx, actor, targetAccountID)
	if err != nil {
		return err
	}

	return s.authService.DeleteAccountByID(ctx, targetAccount.ID)
}

func (s *Service) getManagedAccountByID(ctx context.Context, actor auth.Account, accountID string) (*auth.Account, error) {
	account, err := s.authService.GetAccountByID(ctx, accountID)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to get account by ID: %w", err)
	}

	if account == nil {
		return nil, service.NewErrorf(service.ErrTypeNotFound, "account not found")
	}

	difference, err := s.authService.CompareRoles(actor.Role, account.Role)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to compare roles: %w", err)
	}

	if difference <= 0 {
		return nil, service.NewErrorf(service.ErrTypeForbidden, "must have a higher role than the target account to manage it")
	}

	return account, nil
}
