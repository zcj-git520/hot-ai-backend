package handler

import (
	"encoding/json"
	"net/http"

	"hot-ai-backend/apps/course-import-svc/internal/source"
	"hot-ai-backend/apps/course-import-svc/internal/syncer"
)

// SyncHandler 触发同步
type SyncHandler struct {
	syncer   *syncer.Syncer
	registry *source.Registry
}

// NewSyncHandler 构造
func NewSyncHandler(s *syncer.Syncer, r *source.Registry) *SyncHandler {
	return &SyncHandler{syncer: s, registry: r}
}

type syncReq struct {
	SourceID string `json:"source_id"`
}

type syncErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    interface{} `json:"data"`
}

// Sync POST /api/course-import/sync  body: { source_id: "..." }
func (h *SyncHandler) Sync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, syncErr{Code: 405, Message: "method not allowed"})
		return
	}
	var req syncReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, syncErr{Code: 400, Message: "invalid body: " + err.Error()})
		return
	}
	if req.SourceID == "" {
		writeJSON(w, http.StatusBadRequest, syncErr{Code: 400, Message: "source_id required"})
		return
	}

	operator := r.Header.Get("X-Operator")
	if operator == "" {
		operator = "system"
	}

	res, err := h.syncer.Sync(r.Context(), req.SourceID, syncer.TriggerManual, operator)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, syncErr{
			Code: 500, Message: err.Error(),
			Data: res, // res 可能为 nil
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"code":    200,
		"message": "ok",
		"data":    res,
	})
}
