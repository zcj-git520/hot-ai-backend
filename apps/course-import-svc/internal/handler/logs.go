package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"hot-ai-backend/internal/database"
)

// LogsHandler 同步日志查询
type LogsHandler struct{}

// NewLogsHandler 构造
func NewLogsHandler() *LogsHandler { return &LogsHandler{} }

type logRow struct {
	ID           int64           `json:"id"`
	SourceID     string          `json:"source_id"`
	TriggerType  string          `json:"trigger_type"`
	Status       string          `json:"status"`
	StartedAt    time.Time       `json:"started_at"`
	FinishedAt   *time.Time      `json:"finished_at,omitempty"`
	DurationMs   *int            `json:"duration_ms,omitempty"`
	Stats        json.RawMessage `json:"stats,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	Operator     string          `json:"operator,omitempty"`
}

// List GET /api/course-import/logs?page=1&page_size=20&source_id=xxx
func (h *LogsHandler) List(w http.ResponseWriter, r *http.Request) {
	page := atoiOr(r.URL.Query().Get("page"), 1)
	pageSize := atoiOr(r.URL.Query().Get("page_size"), 20)
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	sourceID := r.URL.Query().Get("source_id")

	type row struct {
		ID           int64
		SourceID     string
		TriggerType  string
		Status       string
		StartedAt    time.Time
		FinishedAt   *time.Time
		DurationMs   *int
		Stats        []byte
		ErrorMessage *string
		Operator     *string
	}
	args := []interface{}{}
	where := ""
	if sourceID != "" {
		where = " WHERE source_id = ? "
		args = append(args, sourceID)
	}
	q := `SELECT id, source_id, trigger_type, status, started_at, finished_at, duration_ms, stats, error_message, operator
	    FROM course_sync_log` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)

	var rows []row
	if err := database.GetDB().Raw(q, args...).Scan(&rows).Error; err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]interface{}{
			"code": 500, "message": "query logs failed: " + err.Error(),
		})
		return
	}

	out := make([]logRow, 0, len(rows))
	for _, r := range rows {
		lr := logRow{
			ID: r.ID, SourceID: r.SourceID, TriggerType: r.TriggerType,
			Status: r.Status, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
			DurationMs: r.DurationMs,
		}
		if len(r.Stats) > 0 {
			lr.Stats = json.RawMessage(r.Stats)
		}
		if r.ErrorMessage != nil {
			lr.ErrorMessage = *r.ErrorMessage
		}
		if r.Operator != nil {
			lr.Operator = *r.Operator
		}
		out = append(out, lr)
	}

	var total int64
	database.GetDB().Raw("SELECT COUNT(*) FROM course_sync_log"+where, args[:len(args)-2]...).Scan(&total)

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"code": 200, "message": "ok",
		"data": map[string]interface{}{
			"list":  out,
			"total": total,
			"page":  page,
		},
	})
}

// Get GET /api/course-import/logs/:id
func (h *LogsHandler) Get(w http.ResponseWriter, r *http.Request) {
	idStr := r.URL.Path
	// /api/course-import/logs/:id
	idx := lastSegment(idStr)
	id, err := strconv.ParseInt(idx, 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{"code": 400, "message": "invalid id"})
		return
	}
	type row struct {
		ID           int64
		SourceID     string
		TriggerType  string
		Status       string
		StartedAt    time.Time
		FinishedAt   *time.Time
		DurationMs   *int
		Stats        []byte
		ErrorMessage *string
		Operator     *string
	}
	var one row
	err = database.GetDB().Raw(`SELECT id, source_id, trigger_type, status, started_at, finished_at, duration_ms, stats, error_message, operator
	    FROM course_sync_log WHERE id = ?`, id).Scan(&one).Error
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"code": 404, "message": "not found"})
		return
	}
	lr := logRow{
		ID: one.ID, SourceID: one.SourceID, TriggerType: one.TriggerType,
		Status: one.Status, StartedAt: one.StartedAt, FinishedAt: one.FinishedAt,
		DurationMs: one.DurationMs,
	}
	if len(one.Stats) > 0 {
		lr.Stats = json.RawMessage(one.Stats)
	}
	if one.ErrorMessage != nil {
		lr.ErrorMessage = *one.ErrorMessage
	}
	if one.Operator != nil {
		lr.Operator = *one.Operator
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"code": 200, "message": "ok", "data": lr})
}

func atoiOr(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func lastSegment(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}
