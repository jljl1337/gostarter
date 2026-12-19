package note

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jljl1337/gostarter/pkg/transport"
)

type AuthController interface {
	VerifyAuthenticatedFunc(next http.HandlerFunc) http.HandlerFunc
	GetAccountIDFromContext(ctx context.Context) string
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
	mux := http.NewServeMux()
	mux.HandleFunc("POST /notes", c.authController.VerifyAuthenticatedFunc(c.createNote))
	mux.HandleFunc("GET /notes", c.authController.VerifyAuthenticatedFunc(c.getNotesOfAccount))

	slashMux := http.NewServeMux()
	slashMux.HandleFunc("PUT /notes/{id}", c.authController.VerifyAuthenticatedFunc(c.updateNoteByID))
	slashMux.HandleFunc("DELETE /notes/{id}", c.authController.VerifyAuthenticatedFunc(c.deleteNoteByID))

	return []transport.Route{
		{Pattern: "/notes", Handler: mux},
		{Pattern: "/notes/", Handler: slashMux},
	}
}

func (c *Controller) createNote(w http.ResponseWriter, r *http.Request) {
	// Process the request
	accountID := c.authController.GetAccountIDFromContext(r.Context())
	if accountID == "" {
		transport.WriteInternalErrorf(w, "failed to get account ID from context")
		return
	}

	if err := c.service.CreateNote(r.Context(), accountID); err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to client
	transport.WriteMessagef(w, http.StatusCreated, "Note created successfully")
}

func (c *Controller) getNotesOfAccount(w http.ResponseWriter, r *http.Request) {
	// Process the request
	accountID := c.authController.GetAccountIDFromContext(r.Context())
	if accountID == "" {
		transport.WriteInternalErrorf(w, "failed to get account ID from context")
		return
	}

	noteList, err := c.service.GetNotesByAccountID(r.Context(), accountID)
	if err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to client
	transport.WriteJSON(w, http.StatusOK, noteList)
}

func (c *Controller) updateNoteByID(w http.ResponseWriter, r *http.Request) {
	// Input validation
	noteID := r.PathValue("id")
	if noteID == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "Note ID is required")
		return
	}

	var req struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		transport.WriteMessagef(w, http.StatusBadRequest, "Invalid request body: %v", err)
		return
	}

	// Process the request
	accountID := c.authController.GetAccountIDFromContext(r.Context())
	if accountID == "" {
		transport.WriteInternalErrorf(w, "failed to get account ID from context")
		return
	}

	err := c.service.UpdateNoteByID(r.Context(), UpdateNoteParams{
		ID:        noteID,
		AccountID: &accountID,
		Body:      &req.Body,
	})
	if err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to client
	transport.WriteMessagef(w, http.StatusOK, "Note updated successfully")
}

func (c *Controller) deleteNoteByID(w http.ResponseWriter, r *http.Request) {
	// Input validation
	noteID := r.PathValue("id")
	if noteID == "" {
		transport.WriteMessagef(w, http.StatusBadRequest, "Note ID is required")
		return
	}

	// Process the request
	accountID := c.authController.GetAccountIDFromContext(r.Context())
	if accountID == "" {
		transport.WriteInternalErrorf(w, "failed to get account ID from context")
		return
	}

	err := c.service.DeleteNoteByID(r.Context(), accountID, noteID)
	if err != nil {
		c.writeServiceError(w, err)
		return
	}

	// Respond to client
	transport.WriteMessagef(w, http.StatusOK, "Note deleted successfully")
}

func (c *Controller) writeServiceError(w http.ResponseWriter, err error) {
	transport.WriteServiceError(w, nil, err)
}
