package httpapi

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

func (a *API) handleListLabels(w http.ResponseWriter, r *http.Request) {
	labels, err := a.store.ListLabels(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, labels)
}

type labelCreateRequest struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

func (a *API) handleCreateLabel(w http.ResponseWriter, r *http.Request) {
	var req labelCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	l, err := a.store.CreateLabel(r.Context(), teamIDFrom(r.Context()), req.Name, req.Color)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, http.StatusConflict, "a label with that name already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, l)
}

func (a *API) handleDeleteLabel(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteLabel(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
