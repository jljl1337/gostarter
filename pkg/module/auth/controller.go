package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jljl1337/gostarter/pkg/service"
	"github.com/jljl1337/gostarter/pkg/transport"
)

type (
	accountKey struct{}
	sessionKey struct{}
)

const (
	DefaultSessionCookieName     = "session_token"
	DefaultSessionCookiePath     = "/"
	DefaultSessionCookieSecure   = true
	DefaultSessionCookieHTTPOnly = true
	DefaultSessionCookieSameSite = http.SameSiteLaxMode
	DefaultCSRFTokenHeaderName   = "X-CSRF-Token"
)

var (
	jsonCodeByError = map[*service.Error]string{
		ErrUsernameTaken:      "auth.username_taken",
		ErrInvalidCredentials: "auth.invalid_credentials",
	}
)

type csrfTokenResponse struct {
	CSRFToken string `json:"csrfToken"`
}

type Controller struct {
	service         *Service
	jsonCodeByError map[*service.Error]string

	sessionCookieName     string
	sessionCookiePath     string
	sessionCookieSecure   bool
	sessionCookieHTTPOnly bool
	sessionCookieSameSite http.SameSite
	csrfTokenHeaderName   string
}

func NewController(service *Service) *Controller {
	return &Controller{
		service:               service,
		jsonCodeByError:       jsonCodeByError,
		sessionCookieName:     DefaultSessionCookieName,
		sessionCookiePath:     DefaultSessionCookiePath,
		sessionCookieSecure:   DefaultSessionCookieSecure,
		sessionCookieHTTPOnly: DefaultSessionCookieHTTPOnly,
		sessionCookieSameSite: DefaultSessionCookieSameSite,
		csrfTokenHeaderName:   DefaultCSRFTokenHeaderName,
	}
}

func (c *Controller) Route() []transport.Route {
	authMux := http.NewServeMux()
	authMux.HandleFunc("POST /auth/sign-up", c.signUp)
	authMux.HandleFunc("POST /auth/pre-session", c.preSession)
	authMux.HandleFunc("POST /auth/sign-in", c.signIn)
	authMux.HandleFunc("POST /auth/sign-out", c.AuthenticateFunc(c.signOut))
	authMux.HandleFunc("POST /auth/sign-out-all", c.AuthenticateFunc(c.signOutAll))
	authMux.HandleFunc("GET /auth/csrf-token", c.csrfToken)

	accountMux := http.NewServeMux()
	accountMux.HandleFunc("GET /accounts/me", c.AuthenticateFunc(c.findCurrentAccount))
	accountMux.HandleFunc("PATCH /accounts/me/username", c.AuthenticateFunc(c.updateUsername))
	accountMux.HandleFunc("PATCH /accounts/me/password", c.AuthenticateFunc(c.updatePassword))
	accountMux.HandleFunc("DELETE /accounts/me", c.AuthenticateFunc(c.deleteCurrentAccount))

	return []transport.Route{
		{Pattern: "/auth/", Handler: authMux},
		{Pattern: "/accounts/", Handler: accountMux},
	}
}

func (c *Controller) AuthorizeRoleByPath(next http.Handler) http.Handler {
	return c.AuthorizeRoleByPathFunc(next.ServeHTTP)
}

func (c *Controller) AuthorizeRoleByPathFunc(next http.HandlerFunc) http.HandlerFunc {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		segments := strings.Split(strings.Trim(r.URL.Path, "/"), "/")

		if len(segments) == 0 {
			c.AuthenticateFunc(next)(w, r)
			return
		}

		segment := segments[0]

		c.AuthorizeRoleFunc(next.ServeHTTP, segment)(w, r)
	})
}

func (c *Controller) AuthorizeRole(next http.Handler, role string) http.Handler {
	return c.AuthorizeRoleFunc(next.ServeHTTP, role)
}

func (c *Controller) AuthorizeRoleFunc(next http.HandlerFunc, role string) http.HandlerFunc {
	// If if the service does not have multiple roles or the role is not valid,
	// just authenticate the user without checking the role
	if !c.service.HasMultipleRoles() || !c.service.HasRole(role) {
		return c.AuthenticateFunc(next)
	}

	check := func(w http.ResponseWriter, r *http.Request) {
		accountRole, ok := c.RoleFromContext(r.Context())
		if !ok {
			transport.WriteMessagef(w, http.StatusForbidden, "Forbidden")
			return
		}

		difference, err := c.service.CompareRoles(accountRole, role)
		if err != nil || difference < 0 {
			transport.WriteMessagef(w, http.StatusForbidden, "Forbidden")
			return
		}

		next(w, r)
	}

	return c.AuthenticateFunc(check)
}

func (c *Controller) Authenticate(next http.Handler) http.Handler {
	return c.AuthenticateFunc(next.ServeHTTP)
}

func (c *Controller) AuthenticateFunc(next http.HandlerFunc) http.HandlerFunc {
	check := func(w http.ResponseWriter, r *http.Request) {
		_, ok := c.AccountFromContext(r.Context())
		if !ok {
			transport.WriteMessagef(w, http.StatusUnauthorized, "Unauthorized")
			return
		}

		next(w, r)
	}

	return c.VerifySessionFunc(check)
}

func (c *Controller) VerifySession(next http.Handler) http.Handler {
	return c.VerifySessionFunc(next.ServeHTTP)
}

func (c *Controller) VerifySessionFunc(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(c.sessionCookieName)
		if err != nil {
			transport.WriteMessagef(w, http.StatusUnauthorized, "Unauthorized")
			return
		}

		// Get CSRF token from header
		CSRFToken := r.Header.Get(c.csrfTokenHeaderName)

		if CSRFToken == "" && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			transport.WriteMessagef(w, http.StatusUnauthorized, "CSRF token is required")
			return
		}

		// Validate session token (and CSRF token)
		account, session, err := c.service.VerifySession(r.Context(), cookie.Value, CSRFToken)
		if err != nil && !errors.Is(err, ErrUnauthorized) {
			c.writeServiceError(w, err)
			return
		}

		// Add account and session to context
		ctx := context.WithValue(r.Context(), accountKey{}, account)
		ctx = context.WithValue(ctx, sessionKey{}, session)

		next(w, r.WithContext(ctx))
	}
}

func (c *Controller) AccountIDFromContext(ctx context.Context) (string, bool) {
	account, ok := c.AccountFromContext(ctx)
	if !ok {
		return "", false
	}

	return account.ID, true
}

func (c *Controller) UsernameFromContext(ctx context.Context) (string, bool) {
	account, ok := c.AccountFromContext(ctx)
	if !ok {
		return "", false
	}

	return account.Username, true
}

func (c *Controller) RoleFromContext(ctx context.Context) (string, bool) {
	account, ok := c.AccountFromContext(ctx)
	if !ok {
		return "", false
	}

	return account.Role, true
}

func (c *Controller) AccountFromContext(ctx context.Context) (*Account, bool) {
	account, ok := ctx.Value(accountKey{}).(*Account)
	if !ok || account == nil {
		return nil, false
	}

	return account, true
}

func (c *Controller) SessionIDFromContext(ctx context.Context) (string, bool) {
	session, ok := c.SessionFromContext(ctx)
	if !ok {
		return "", false
	}

	return session.ID, true
}

func (c *Controller) SessionFromContext(ctx context.Context) (*Session, bool) {
	session, ok := ctx.Value(sessionKey{}).(*Session)
	if !ok || session == nil {
		return nil, false
	}

	return session, true
}

func (c *Controller) signUp(w http.ResponseWriter, r *http.Request) {
	// Input validation
	type jsonBody struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}

	var req jsonBody
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		transport.WriteMessagef(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	if req.Username == "" || req.Password == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "Username and password are required")
		return
	}

	if err := c.service.SignUp(r.Context(), req.Username, req.Password); err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	transport.WriteMessagef(w, http.StatusCreated, "Account signed up successfully")
}

func (c *Controller) preSession(w http.ResponseWriter, r *http.Request) {
	// Process the request
	sessionToken, CSRFToken, err := c.service.CreatePreSession(r.Context())
	if err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	http.SetCookie(w, c.newActiveSessionCookie(sessionToken))

	transport.WriteJSON(w, http.StatusOK, csrfTokenResponse{
		CSRFToken: CSRFToken,
	})
}

func (c *Controller) signIn(w http.ResponseWriter, r *http.Request) {
	// Input validation
	preSessionToken, err := r.Cookie(c.sessionCookieName)
	if err != nil {
		transport.WriteMessagef(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	preSessionCSRFToken := r.Header.Get(c.csrfTokenHeaderName)
	if preSessionCSRFToken == "" {
		transport.WriteMessagef(w, http.StatusUnauthorized, "CSRF token is required")
		return
	}

	type jsonBody struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}

	var req jsonBody
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		transport.WriteMessagef(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	if req.Password == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "Password is required")
		return
	}

	// Process the request
	sessionToken, CSRFToken, err := c.service.SignIn(r.Context(), SignInParams{
		PreSessionToken:     preSessionToken.Value,
		PreSessionCSRFToken: preSessionCSRFToken,
		Username:            req.Username,
		Password:            req.Password,
	})
	if err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	http.SetCookie(w, c.newActiveSessionCookie(sessionToken))

	transport.WriteJSON(w, http.StatusOK, csrfTokenResponse{
		CSRFToken: CSRFToken,
	})
}

func (c *Controller) signOut(w http.ResponseWriter, r *http.Request) {
	// Input validation
	sessionToken, err := r.Cookie(c.sessionCookieName)
	if err != nil {
		transport.WriteMessagef(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	// Process the request
	if err := c.service.SignOut(r.Context(), sessionToken.Value); err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	http.SetCookie(w, c.newInactiveSessionCookie())

	transport.WriteMessagef(w, http.StatusOK, "Account logged out successfully")
}

func (c *Controller) signOutAll(w http.ResponseWriter, r *http.Request) {
	// Process the request
	ctx := r.Context()
	accountID, ok := c.AccountIDFromContext(ctx)
	if !ok {
		transport.WriteInternalErrorf(w, "failed to get account ID from context")
		return
	}

	if err := c.service.SignOutAllSession(r.Context(), accountID); err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	http.SetCookie(w, c.newInactiveSessionCookie())

	transport.WriteMessagef(w, http.StatusOK, "Account logged out from all sessions successfully")
}

func (c *Controller) csrfToken(w http.ResponseWriter, r *http.Request) {
	// Input validation
	sessionToken, err := r.Cookie(c.sessionCookieName)
	if err != nil {
		transport.WriteMessagef(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	// Process the request
	CSRFToken, err := c.service.FindCSRFToken(r.Context(), sessionToken.Value)
	if err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	transport.WriteJSON(w, http.StatusOK, csrfTokenResponse{
		CSRFToken: CSRFToken,
	})
}

func (c *Controller) findCurrentAccount(w http.ResponseWriter, r *http.Request) {
	// Process the request
	account, ok := c.AccountFromContext(r.Context())
	if !ok {
		transport.WriteInternalErrorf(w, "failed to get account from context")
		return
	}

	// Respond to the client
	transport.WriteJSON(w, http.StatusOK, account)
}

func (c *Controller) updateUsername(w http.ResponseWriter, r *http.Request) {
	// Input validation
	var req struct {
		NewUsername string `json:"newUsername"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		transport.WriteMessagef(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.NewUsername == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "New username is required")
		return
	}

	// Process the request
	account, ok := c.AccountFromContext(r.Context())
	if !ok {
		transport.WriteInternalErrorf(w, "failed to get account from context")
		return
	}

	if err := c.service.UpdateUsername(r.Context(), *account, req.NewUsername); err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	transport.WriteMessagef(w, http.StatusOK, "Username updated successfully")
}

func (c *Controller) updatePassword(w http.ResponseWriter, r *http.Request) {
	// Input validation
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		transport.WriteMessagef(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.NewPassword == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "New password is required")
		return
	}

	// Process the request
	account, ok := c.AccountFromContext(r.Context())
	if !ok {
		transport.WriteInternalErrorf(w, "failed to get account from context")
		return
	}

	if err := c.service.UpdatePasswordByID(r.Context(), account.ID, req.OldPassword, req.NewPassword); err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	transport.WriteMessagef(w, http.StatusOK, "Password updated successfully")
}

func (c *Controller) deleteCurrentAccount(w http.ResponseWriter, r *http.Request) {
	// Process the request
	account, ok := c.AccountFromContext(r.Context())
	if !ok {
		transport.WriteInternalErrorf(w, "failed to get account from context")
		return
	}

	if err := c.service.DeleteAccountByID(r.Context(), account.ID); err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to the client
	http.SetCookie(w, c.newInactiveSessionCookie())

	transport.WriteMessagef(w, http.StatusOK, "Account deleted successfully")
}

func (c *Controller) writeServiceError(w http.ResponseWriter, err error) {
	transport.WriteServiceError(w, c.jsonCodeByError, err)
}

func (c *Controller) newActiveSessionCookie(sessionToken string) *http.Cookie {
	return &http.Cookie{
		Name:     c.sessionCookieName,
		Value:    sessionToken,
		Path:     c.sessionCookiePath,
		Secure:   c.sessionCookieSecure,
		HttpOnly: c.sessionCookieHTTPOnly,
		SameSite: c.sessionCookieSameSite,
	}
}

func (c *Controller) newInactiveSessionCookie() *http.Cookie {
	return &http.Cookie{
		Name:     c.sessionCookieName,
		Value:    "",
		Path:     c.sessionCookiePath,
		Secure:   c.sessionCookieSecure,
		HttpOnly: c.sessionCookieHTTPOnly,
		SameSite: c.sessionCookieSameSite,
		MaxAge:   -1, // Expire the cookie immediately
	}
}
