package management

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jljl1337/gostarter/pkg/module/auth"
	"github.com/jljl1337/gostarter/pkg/transport"
)

type AuthController interface {
	VerifyAuthenticatedFunc(next http.HandlerFunc) http.HandlerFunc
	GetAccountFromContext(ctx context.Context) *auth.Account
}

type Controller struct {
	service        *Service
	authController AuthController
}

func NewController(service *Service, authController AuthController) *Controller {
	return &Controller{
		service:        service,
		authController: authController,
	}
}

func (c *Controller) Route() []transport.Route {
	return []transport.Route{
		{Pattern: "GET /moderator/accounts", Handler: http.HandlerFunc(c.authController.VerifyAuthenticatedFunc(c.getAccounts))},
		{Pattern: "PATCH /owner/accounts/{id}/role", Handler: http.HandlerFunc(c.authController.VerifyAuthenticatedFunc(c.updateAccountRoleByID))},
		{Pattern: "DELETE /moderator/accounts/{id}", Handler: http.HandlerFunc(c.authController.VerifyAuthenticatedFunc(c.deleteAccountByID))},
	}
}

func (c *Controller) getAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := c.service.getAllAccount(r.Context())
	if err != nil {
		c.writeServiceError(w, err)
		return
	}

	transport.WriteJSON(w, http.StatusOK, accounts)
}

func (c *Controller) updateAccountRoleByID(w http.ResponseWriter, r *http.Request) {
	accountID := r.PathValue("id")
	if accountID == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "Account ID is required")
		return
	}

	account := c.authController.GetAccountFromContext(r.Context())
	if account == nil {
		transport.WriteInternalErrorf(w, "failed to get account from context")
		return
	}

	var req struct {
		Role string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		transport.WriteMessagef(w, http.StatusBadRequest, "Invalid request body: %v", err)
		return
	}

	if err := c.service.updateRole(r.Context(), *account, accountID, req.Role); err != nil {
		c.writeServiceError(w, err)
		return
	}

	transport.WriteMessagef(w, http.StatusOK, "Account role updated successfully")
}

func (c *Controller) deleteAccountByID(w http.ResponseWriter, r *http.Request) {
	accountID := r.PathValue("id")
	if accountID == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "Account ID is required")
		return
	}

	account := c.authController.GetAccountFromContext(r.Context())
	if account == nil {
		transport.WriteInternalErrorf(w, "failed to get account from context")
	}

	if err := c.service.deleteAccount(r.Context(), *account, accountID); err != nil {
		c.writeServiceError(w, err)
		return
	}

	transport.WriteMessagef(w, http.StatusOK, "Account deleted successfully")
}

func (c *Controller) writeServiceError(w http.ResponseWriter, err error) {
	transport.WriteServiceError(w, nil, err)
}
