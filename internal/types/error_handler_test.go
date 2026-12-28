package types

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/httpx"
)

func TestSetupErrorHandlerWritesJSON(t *testing.T) {
	SetupErrorHandler("test-svc")
	defer httpx.SetErrorHandlerCtx(nil)

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantMsg    string
	}{
		{"bad request", NewBadRequestError("invalid sort_by value"), 400, "invalid sort_by value"},
		{"not found", NewNotFoundError("tool not found"), 404, "tool not found"},
		{"conflict", &APIError{Code: 409, Message: "slug exists"}, 409, "slug exists"},
		{"plain error", errors.New("Error 1054: Unknown column 'popularity' in 'field list'"), 500, "internal server error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/tools", nil)
			httpx.ErrorCtx(req.Context(), rec, tt.err)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			ct := rec.Header().Get("Content-Type")
			if !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			var body struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body is not JSON: %v (%s)", err, rec.Body.String())
			}
			if body.Code != tt.wantStatus || body.Message != tt.wantMsg {
				t.Errorf("body = %+v, want code=%d message=%q", body, tt.wantStatus, tt.wantMsg)
			}
			if strings.Contains(rec.Body.String(), "Unknown column") {
				t.Errorf("response leaks SQL text: %s", rec.Body.String())
			}
		})
	}
}
