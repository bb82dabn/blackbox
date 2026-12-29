package server

import (
	"net/http"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
)

func (s *Server) handleListQuietHours(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.ListQuietHours(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"quiet_hours": items})
}

func (s *Server) handleCreateQuietHours(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StartMinute int    `json:"start_minute"`
		EndMinute   int    `json:"end_minute"`
		Timezone    string `json:"timezone"`
		UserID      string `json:"user_id"`
		Enabled     *bool  `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	q := model.QuietHours{
		StartMinute: req.StartMinute, EndMinute: req.EndMinute, Timezone: req.Timezone, UserID: req.UserID,
		Enabled: req.Enabled == nil || *req.Enabled,
	}
	if err := s.st.CreateQuietHours(r.Context(), &q); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "quiet_hours_created", q.ID, strings.TrimSpace(q.Timezone), s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"quiet_hours": q})
}

func (s *Server) handleDeleteQuietHours(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if err := s.st.DeleteQuietHours(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
