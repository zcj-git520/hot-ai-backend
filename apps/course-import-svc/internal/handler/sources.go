package handler

import (
	"net/http"
	"time"

	"hot-ai-backend/apps/course-import-svc/internal/source"

	"hot-ai-backend/internal/database"
)

// SourcesHandler 列出源的处理器
type SourcesHandler struct {
	registry *source.Registry
}

// NewSourcesHandler 构造
func NewSourcesHandler(reg *source.Registry) *SourcesHandler {
	return &SourcesHandler{registry: reg}
}

type sourceView struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	Enabled     bool    `json:"enabled"`
	Owner       string  `json:"owner,omitempty"`
	Repo        string  `json:"repo,omitempty"`
	Branch      string  `json:"branch,omitempty"`
	Schedule    string  `json:"schedule,omitempty"`
	LastSynced  *string `json:"last_synced_at,omitempty"`
	Description string  `json:"description,omitempty"`
}

// List GET /api/course-import/sources
func (h *SourcesHandler) List(w http.ResponseWriter, r *http.Request) {
	sources := h.registry.All()
	lastSynced := loadAllLastSynced()

	views := make([]sourceView, 0, len(sources))
	for _, s := range sources {
		branch := s.BranchOrDefault()
		v := sourceView{
			ID:          s.Source.ID,
			Name:        s.Source.Name,
			Type:        s.Source.Type,
			Enabled:     s.Source.Enabled,
			Owner:       s.Github.Owner,
			Repo:        s.Github.Repo,
			Branch:      branch,
			Schedule:    s.Sync.Schedule,
			Description: s.Path.Description,
		}
		if t, ok := lastSynced[s.Source.ID]; ok {
			str := t.Format(time.RFC3339)
			v.LastSynced = &str
		}
		views = append(views, v)
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"code":    200,
		"message": "ok",
		"data":    views,
	})
}

func loadAllLastSynced() map[string]time.Time {
	out := make(map[string]time.Time)
	if database.GetDB() == nil {
		return out
	}
	type row struct {
		SourceID    string
		LastSynced  *time.Time
	}
	var rows []row
	_ = database.GetDB().Raw(`SELECT source_id, last_synced_at FROM learning_paths
	    WHERE source_id IS NOT NULL`).Scan(&rows).Error
	for _, r := range rows {
		if r.LastSynced != nil {
			out[r.SourceID] = *r.LastSynced
		}
	}
	return out
}
