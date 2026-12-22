package auth

import (
	"context"
	"fmt"
	"regexp"

	"github.com/jljl1337/gostarter/pkg/crypto"
	"github.com/jljl1337/gostarter/pkg/generator"
	"github.com/jljl1337/gostarter/pkg/log"
	"github.com/jljl1337/gostarter/pkg/repository"
	"github.com/jljl1337/gostarter/pkg/service"
)

const (
	alphanumericCharset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
)

const (
	DefaultUsernameRegex                     = "^[a-zA-Z0-9_]{3,20}$"
	DefaultPasswordRegex                     = "^[A-Za-z0-9!@#$%^&*]{8,64}$"
	DefaultArgon2idMemory             uint32 = 64 * 1024
	DefaultArgon2idIterations         uint32 = 3
	DefaultArgon2idParallelism        uint8  = 1
	DefaultArgon2idSaltLength         uint32 = 16
	DefaultArgon2idKeyLength          uint32 = 32
	DefaultUserRole                          = "user"
	DefaultSessionTokenLength                = 32
	DefaultSessionTokenCharset               = alphanumericCharset
	DefaultSessionLifetimeMin                = 60 * 24 * 7 // 7 days
	DefaultSessionRefreshThresholdMin        = 60 * 24     // 1 day
	DefaultPreSessionLifetimeMin             = 15
	DefaultCSRFTokenLength                   = 32
	DefaultCSRFTokenCharset                  = alphanumericCharset
)

var (
	ErrUnauthorized       = service.NewErrorf(service.ErrTypeUnauthorized, "unauthorized")
	ErrUsernameTaken      = service.NewErrorf(service.ErrTypeConflict, "username already exists")
	ErrInvalidCredentials = service.NewErrorf(service.ErrTypeUnauthorized, "invalid credentials")
)

type Account struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

type Session struct {
	ID        string  `json:"id"`
	AccountID *string `json:"accountID"`
	ExpiresAt string  `json:"expiresAt"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
}

type Service struct {
	db              *repository.Database
	newRepository   NewRepository
	newRepositoryTx NewRepositoryTx

	newID          func() string
	usernameRegex  *regexp.Regexp
	passwordRegex  *regexp.Regexp
	hashingManager *crypto.HashingManager

	roleLevelByName map[string]int
	topRole         string
	bottomRole      string

	sessionTokenLength  int
	sessionTokenCharset string
	sessionLifetimeMin  int
	// Refresh the session if it has less than this number of minutes remaining
	// before expiration.
	sessionRefreshThresholdMin int
	preSessionLifetimeMin      int
	csrfTokenLength            int
	csrfTokenCharset           string
}

// NewService returns [*Service] with the given [*repository.Database]
func NewService(db *repository.Database, options ...ServiceOption) (*Service, error) {
	usernameRegex, err := regexp.Compile(DefaultUsernameRegex)
	if err != nil {
		return nil, fmt.Errorf("failed to compile default username regex: %w", err)
	}

	passwordRegex, err := regexp.Compile(DefaultPasswordRegex)
	if err != nil {
		return nil, fmt.Errorf("failed to compile default password regex: %w", err)
	}

	argon2idhasher := &crypto.Argon2idHasher{
		Memory:      DefaultArgon2idMemory,
		Iterations:  DefaultArgon2idIterations,
		Parallelism: DefaultArgon2idParallelism,
		SaltLength:  DefaultArgon2idSaltLength,
		KeyLength:   DefaultArgon2idKeyLength,
	}

	hashingManager, err := crypto.NewHashingManager(argon2idhasher)
	if err != nil {
		return nil, fmt.Errorf("failed to create hashing manager: %w", err)
	}

	roleLevelByName := make(map[string]int)
	roleLevelByName[DefaultUserRole] = 1

	service := &Service{
		db:                         db,
		newRepository:              newDefaultRepository,
		newRepositoryTx:            newDefaultRepositoryTx,
		newID:                      generator.NewULID,
		usernameRegex:              usernameRegex,
		passwordRegex:              passwordRegex,
		hashingManager:             hashingManager,
		roleLevelByName:            roleLevelByName,
		topRole:                    DefaultUserRole,
		bottomRole:                 DefaultUserRole,
		sessionTokenLength:         DefaultSessionTokenLength,
		sessionTokenCharset:        DefaultSessionTokenCharset,
		sessionLifetimeMin:         DefaultSessionLifetimeMin,
		sessionRefreshThresholdMin: DefaultSessionRefreshThresholdMin,
		preSessionLifetimeMin:      DefaultPreSessionLifetimeMin,
		csrfTokenLength:            DefaultCSRFTokenLength,
		csrfTokenCharset:           DefaultCSRFTokenCharset,
	}

	for _, option := range options {
		if err := option(service); err != nil {
			return nil, fmt.Errorf("failed to apply auth service option: %w", err)
		}
	}

	return service, nil
}

// TODO: Complete Options

type ServiceOption func(*Service) error

func WithRole(roles ...string) ServiceOption {
	return func(s *Service) error {
		if len(roles) == 0 {
			log.Warnf("Given roles is empty, this option is no-op and the default role %s will be used.", DefaultUserRole)
			return nil
		}

		s.roleLevelByName = make(map[string]int)

		roleCount := len(roles)
		for i, role := range roles {
			s.roleLevelByName[role] = roleCount - i
		}

		s.topRole = roles[0]
		s.bottomRole = roles[roleCount-1]

		return nil
	}
}

func (s *Service) FindAllAccounts(ctx context.Context) ([]Account, error) {
	repo, err := s.newRepository(s.db)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to create repo: %w", err)
	}

	accounts, err := repo.FindAllAccounts(ctx)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to find all accounts: %w", err)
	}

	publicAccounts := make([]Account, len(accounts))
	for i, account := range accounts {
		publicAccounts[i] = account.ToPublic()
	}

	return publicAccounts, nil
}

func (s *Service) FindAccountByID(ctx context.Context, accountID string) (*Account, error) {
	repo, err := s.newRepository(s.db)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to create repo: %w", err)
	}

	account, err := repo.FindAccountByID(ctx, accountID)
	if err != nil {
		return nil, service.NewErrorf(service.ErrTypeInternal, "failed to find account by ID: %w", err)
	}

	if account == nil {
		return nil, nil
	}

	publicAccount := account.ToPublic()
	return &publicAccount, nil
}

// VerifySession verifies the session token and CSRF token, and returns the
// associated account and session if valid respectively.
//
// The [CSRFToken] parameter can be an empty string, in which case the CSRF
// token will not be verified, as GET requests do not require CSRF protection.
// Other requests that modify state (POST, PUT, DELETE, etc.) without a CSRF
// token must be rejected before this function is called.
//
// Note that a pre-session is also considered valid if the session token and
// CSRF token match, and the pre-session has not expired. In this case, the
// returned account will be [nil], and the session will be a pre-session.
//
// A session is refreshed only if it has less than
// [Service.sessionRefreshThresholdMin] minutes remaining before expiration,
// and the session is not a pre-session.
//
// If the (pre-)session is invalid, [ErrUnauthorized] is returned.
func (s *Service) VerifySession(ctx context.Context, sessionToken, CSRFToken string) (*Account, *Session, error) {
	readRepo, err := s.newRepository(s.db)
	if err != nil {
		return nil, nil, service.NewErrorf(service.ErrTypeInternal, "failed to create repo: %w", err)
	}

	session, err := readRepo.FindSessionByToken(ctx, sessionToken)
	if err != nil {
		return nil, nil, service.NewErrorf(service.ErrTypeInternal, "failed to find session by token: %w", err)
	}

	if session == nil {
		return nil, nil, ErrUnauthorized
	}

	// CSRF token does not match
	if CSRFToken != "" && session.CSRFToken != CSRFToken {
		return nil, nil, ErrUnauthorized
	}

	// Check if session expired
	now := generator.NowISO8601()
	if session.ExpiresAt < now {
		return nil, nil, ErrUnauthorized
	}

	publicSession := session.ToPublic()

	// If the session is not associated with an account, return the session only.
	if session.AccountID == nil {
		return nil, &publicSession, nil
	}

	refreshIfAfterExpiresAt := generator.MinutesFromNowISO8601(s.sessionRefreshThresholdMin)
	if session.ExpiresAt < refreshIfAfterExpiresAt {
		// Refresh the session
		writeRepo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
		if err != nil {
			return nil, nil, service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
		}
		defer rollback()

		newExpiresAt := generator.MinutesFromNowISO8601(s.sessionLifetimeMin)
		err = writeRepo.UpdateSessionByToken(ctx, session.Token, newExpiresAt, now)
		if err != nil {
			return nil, nil, service.NewErrorf(service.ErrTypeInternal, "failed to update session expiration: %w", err)
		}

		if err := commit(); err != nil {
			return nil, nil, service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
		}
	}

	account, err := readRepo.FindAccountByID(ctx, *session.AccountID)
	if err != nil {
		return nil, nil, service.NewErrorf(service.ErrTypeInternal, "failed to find account by ID: %w", err)
	}

	if account == nil {
		return nil, nil, service.NewErrorf(service.ErrTypeInternal, "account %s not found for session %s", *session.AccountID, session.ID)
	}

	publicAccount := account.ToPublic()

	return &publicAccount, &publicSession, nil
}

// SignUp creates a new account with the given username and password.
// The first account created is assigned the top role.
// It returns nil on success, or [ErrUsernameTaken] if the username is
// already taken.
func (s *Service) SignUp(ctx context.Context, username, password string) error {
	usernameValid := s.usernameRegex.MatchString(username)
	if !usernameValid {
		return service.NewErrorf(service.ErrTypeUnprocessable, "invalid username format")
	}

	passwordValid := s.passwordRegex.MatchString(password)
	if !passwordValid {
		return service.NewErrorf(service.ErrTypeUnprocessable, "invalid password format")
	}

	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	user, err := repo.FindAccountByUsername(ctx, username)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to find user by username: %w", err)
	}

	if user != nil {
		return ErrUsernameTaken
	}

	passwordHash, err := s.hashingManager.HashPassword(password)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to hash password: %w", err)
	}

	now := generator.NowISO8601()

	// The very first account is promoted to the top role, so a fresh install
	// always ends up with a top role account.
	topRoleCount, err := repo.FindAccountCountByRole(ctx, s.TopRole())
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to get top role account count: %w", err)
	}

	accountRole := s.BottomRole()
	if topRoleCount < 1 {
		accountRole = s.TopRole()
	}

	if err = repo.InsertAccount(ctx, account{
		ID:           s.newID(),
		Username:     username,
		PasswordHash: passwordHash,
		Role:         accountRole,
		CreatedAt:    now,
		UpdatedAt:    now,
	}); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create user: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}

// CreatePreSession creates a pre-session with no associated user.
// It returns a non-empty session token and CSRF token.
func (s *Service) CreatePreSession(ctx context.Context) (string, string, error) {
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	sessionID := s.newID()
	sessionToken := generator.NewToken(s.sessionTokenLength, s.sessionTokenCharset)
	CSRFToken := generator.NewToken(s.csrfTokenLength, s.csrfTokenCharset)
	currentTime := generator.NowISO8601()
	expiresAt := generator.MinutesFromNowISO8601(s.preSessionLifetimeMin)

	if err := repo.InsertSession(ctx, session{
		ID:        sessionID,
		AccountID: nil,
		Token:     sessionToken,
		CSRFToken: CSRFToken,
		ExpiresAt: expiresAt,
		CreatedAt: currentTime,
		UpdatedAt: currentTime,
	}); err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to create pre-session: %w", err)
	}

	if err := commit(); err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return sessionToken, CSRFToken, nil
}

type SignInParams struct {
	PreSessionToken     string
	PreSessionCSRFToken string
	Username            string
	Password            string
}

// SignIn authenticates a user and creates a new session.
// It returns non-empty session token and CSRF token if the credentials are valid.
func (s *Service) SignIn(ctx context.Context, arg SignInParams) (string, string, error) {
	if arg.Username == "" {
		return "", "", service.NewErrorf(service.ErrTypeUnprocessable, "username is required")
	}

	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	// Validate pre-session
	preSession, err := repo.FindSessionByToken(ctx, arg.PreSessionToken)

	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to find pre-session by token: %w", err)
	}

	if preSession == nil {
		log.Debug("Session not found")
		return "", "", service.NewErrorf(service.ErrTypeUnauthorized, "invalid pre-session")
	}

	// Check if the pre-session is already associated with a user
	if preSession.AccountID != nil {
		log.Debug("Session is is not a pre-session")
		return "", "", service.NewErrorf(service.ErrTypeUnauthorized, "invalid pre-session")
	}

	// CSRF token does not match
	if preSession.CSRFToken != arg.PreSessionCSRFToken {
		log.Debug("CSRF token does not match")
		return "", "", service.NewErrorf(service.ErrTypeUnauthorized, "CSRF token does not match")
	}

	// Pre-session expired
	now := generator.NowISO8601()
	if preSession.ExpiresAt < now {
		return "", "", service.NewErrorf(service.ErrTypeUnauthorized, "pre-session expired")
	}

	// Validate credentials
	account, err := repo.FindAccountByUsername(ctx, arg.Username)
	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to find account by username: %w", err)
	}

	if account == nil {
		log.Debug("Account not found")
		return "", "", ErrInvalidCredentials
	}

	valid, err := s.hashingManager.ComparePassword(account.PasswordHash, arg.Password)
	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to compare password: %w", err)
	}

	if !valid {
		log.Debug("Invalid password")
		return "", "", ErrInvalidCredentials
	}

	// Rehash password if needed
	needsRehash, err := s.hashingManager.CheckIfNeedsRehash(account.PasswordHash)
	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to check if password needs rehash: %w", err)
	}

	if needsRehash {
		newHash, err := s.hashingManager.HashPassword(arg.Password)
		if err != nil {
			return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to rehash password: %w", err)
		}

		err = repo.UpdateAccount(ctx, updateAccountParams{
			ID:           account.ID,
			PasswordHash: &newHash,
			UpdatedAt:    now,
		})
		if err != nil {
			return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to update account password hash: %w", err)
		}
	}

	// Deactivate the pre-session

	err = repo.UpdateSessionByToken(ctx, preSession.Token, now, now)
	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to deactivate pre-session: %w", err)
	}

	// Create a new session associated with the user

	sessionID := s.newID()
	sessionToken := generator.NewToken(s.sessionTokenLength, s.sessionTokenCharset)
	CSRFToken := generator.NewToken(s.csrfTokenLength, s.csrfTokenCharset)
	expiresAt := generator.MinutesFromNowISO8601(s.sessionLifetimeMin)

	err = repo.InsertSession(ctx, session{
		ID:        sessionID,
		AccountID: &account.ID,
		Token:     sessionToken,
		CSRFToken: CSRFToken,
		ExpiresAt: expiresAt,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to create session: %w", err)
	}

	if err := commit(); err != nil {
		return "", "", service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return sessionToken, CSRFToken, nil
}

func (s *Service) SignOut(ctx context.Context, sessionToken string) error {
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	now := generator.NowISO8601()
	err = repo.UpdateSessionByToken(ctx, sessionToken, now, now)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to sign out session: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}

func (s *Service) SignOutAllSession(ctx context.Context, accountID string) error {
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	now := generator.NowISO8601()
	rows, err := repo.UpdateSessionByAccountID(ctx, accountID, now)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to sign out all sessions: %w", err)
	}

	if rows < 1 {
		return service.NewErrorf(service.ErrTypeInternal, "no sessions deleted")
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}

func (s *Service) FindCSRFToken(ctx context.Context, sessionToken string) (string, error) {
	repo, err := s.newRepository(s.db)
	if err != nil {
		return "", service.NewErrorf(service.ErrTypeInternal, "failed to create repo: %w", err)
	}

	session, err := repo.FindSessionByToken(ctx, sessionToken)

	if err != nil {
		return "", service.NewErrorf(service.ErrTypeInternal, "failed to find session by token: %w", err)
	}

	if session == nil {
		return "", service.NewErrorf(service.ErrTypeUnauthorized, "unauthorized")
	}

	// Check if pre-session is expired
	if session.ExpiresAt < generator.NowISO8601() {
		return "", service.NewErrorf(service.ErrTypeUnauthorized, "unauthorized")
	}

	return session.CSRFToken, nil
}

func (s *Service) UpdateUsername(ctx context.Context, account Account, newUsername string) error {
	// Validate new username
	newUsernameValid := s.usernameRegex.MatchString(newUsername)
	if !newUsernameValid {
		return service.NewErrorf(service.ErrTypeUnprocessable, "invalid new username format")
	}

	if account.Username == newUsername {
		return service.NewErrorf(service.ErrTypeUnprocessable, "new username must be different from the old username")
	}

	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	// Check if new username is the same as the old one or already taken
	accountWithNewUsername, err := repo.FindAccountByUsername(ctx, newUsername)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to find account by username: %w", err)
	}

	if accountWithNewUsername != nil {
		return ErrUsernameTaken
	}

	err = repo.UpdateAccount(ctx, updateAccountParams{
		ID:        account.ID,
		Username:  &newUsername,
		UpdatedAt: generator.NowISO8601(),
	})
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to update username: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}

func (s *Service) UpdatePassword(ctx context.Context, account Account, oldPassword, newPassword string) error {
	return s.UpdatePasswordByID(ctx, account.ID, oldPassword, newPassword)
}

func (s *Service) UpdatePasswordByID(ctx context.Context, accountID, oldPassword, newPassword string) error {
	repo, err := s.newRepository(s.db)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo: %w", err)
	}

	account, err := repo.FindAccountByID(ctx, accountID)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to find account by ID: %w", err)
	}

	if account == nil {
		return service.NewErrorf(service.ErrTypeNotFound, "account not found")
	}

	return s.updatePassword(ctx, *account, oldPassword, newPassword)
}

func (s *Service) updatePassword(ctx context.Context, account account, oldPassword, newPassword string) error {
	newPasswordValid := s.passwordRegex.MatchString(newPassword)
	if !newPasswordValid {
		return service.NewErrorf(service.ErrTypeUnprocessable, "invalid new password format")
	}

	if oldPassword == newPassword {
		return service.NewErrorf(service.ErrTypeUnprocessable, "new password must be different from the old password")
	}

	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	valid, err := s.hashingManager.ComparePassword(account.PasswordHash, oldPassword)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to compare passwords: %w", err)
	}
	if !valid {
		return service.NewErrorf(service.ErrTypeUnprocessable, "old password is incorrect")
	}

	// Update password hash
	passwordHash, err := s.hashingManager.HashPassword(newPassword)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to hash password: %w", err)
	}

	err = repo.UpdateAccount(ctx, updateAccountParams{
		PasswordHash: &passwordHash,
		UpdatedAt:    generator.NowISO8601(),
		ID:           account.ID,
	})
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to update password: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}

func (s *Service) UpdateRole(ctx context.Context, account Account, newRole string) error {
	if account.Role == newRole {
		return service.NewErrorf(service.ErrTypeUnprocessable, "new role must be different from the old role")
	}

	if !s.HasRole(newRole) {
		return service.NewErrorf(service.ErrTypeUnprocessable, "invalid role: %s", newRole)
	}

	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	err = repo.UpdateAccount(ctx, updateAccountParams{
		ID:        account.ID,
		Role:      &newRole,
		UpdatedAt: generator.NowISO8601(),
	})
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to update role: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	difference, err := s.CompareRoles(newRole, account.Role)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to compare roles: %w", err)
	}

	if difference < 0 {
		if err = s.SignOutAllSession(ctx, account.ID); err != nil {
			return service.NewErrorf(service.ErrTypeInternal, "failed to sign out all sessions: %w", err)
		}
	}

	return nil
}

func (s *Service) DeleteAccountByID(ctx context.Context, accountID string) error {
	// Delete user record
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	err = repo.DeleteAccount(ctx, accountID)
	if err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to delete account: %w", err)
	}

	if err := commit(); err != nil {
		return service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return nil
}

func (s *Service) SessionCleanupCron(ctx context.Context) error {
	sessionsDeleted, err := s.DeleteExpiredSessions(ctx)
	if err != nil {
		log.Errorf("Session cleanup cron failed: %v", err)
		return err
	}

	log.Infof("Session cleanup cron completed, deleted %d expired sessions", sessionsDeleted)
	return nil
}

func (s *Service) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	repo, rollback, commit, err := s.newRepositoryTx(ctx, s.db, nil)
	if err != nil {
		return 0, service.NewErrorf(service.ErrTypeInternal, "failed to create repo with transaction: %w", err)
	}
	defer rollback()

	now := generator.NowISO8601()
	deleted, err := repo.DeleteSessionByExpiration(ctx, now)
	if err != nil {
		return 0, service.NewErrorf(service.ErrTypeInternal, "failed to delete expired sessions: %w", err)
	}

	if err := commit(); err != nil {
		return 0, service.NewErrorf(service.ErrTypeInternal, "failed to commit transaction: %w", err)
	}

	return deleted, nil
}

// HasMultipleRoles checks if there are more than one role.
func (s *Service) HasMultipleRoles() bool {
	return len(s.roleLevelByName) > 1
}

// TopRole returns the role with the highest level.
func (s *Service) TopRole() string {
	return s.topRole
}

// BottomRole returns the role with the lowest level.
func (s *Service) BottomRole() string {
	return s.bottomRole
}

// HasRole checks if a role exists.
func (s *Service) HasRole(role string) bool {
	_, exists := s.roleLevelByName[role]
	return exists
}

// CompareRoles compares the levels of two roles by subtracting the level of
// [role1] by that of [role2]. It returns the difference in levels, where a
// positive value indicates that [role1] is higher than [role2], a negative
// value indicates that [role1] is lower than [role2], and [0] indicates that
// both roles are equal in level.
//
// If any role does not exist, it returns an error.
func (s *Service) CompareRoles(role1, role2 string) (int, error) {
	if !s.HasRole(role1) || !s.HasRole(role2) {
		return 0, fmt.Errorf("one or both roles not found")
	}
	return s.roleLevelByName[role1] - s.roleLevelByName[role2], nil
}
