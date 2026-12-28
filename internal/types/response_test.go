package types

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestErrorStatusAndBody(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantMsg    string
	}{
		{"bad request", NewBadRequestError("invalid is_free value"), 400, "invalid is_free value"},
		{"unauthorized", NewUnauthorizedError("unauthorized"), 401, "unauthorized"},
		{"forbidden", NewForbiddenError("permission denied"), 403, "permission denied"},
		{"not found", NewNotFoundError("tool not found"), 404, "tool not found"},
		{"conflict", &APIError{Code: 409, Message: "slug exists"}, 409, "slug exists"},
		{"internal", NewInternalServerError("internal server error"), 500, "internal server error"},
		{"wrapped api error", fmt.Errorf("ctx: %w", NewNotFoundError("favorite not found")), 404, "favorite not found"},
		{"invalid code falls back to 500", &APIError{Code: 200, Message: "oops"}, 500, "oops"},
		{"empty message gets status text", &APIError{Code: 404}, 404, http.StatusText(404)},
		{
			"plain error is 500 and does not leak SQL",
			errors.New("Error 1146: Table 'hot_ai.tools' doesn't exist"),
			500,
			"internal server error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := ErrorStatusAndBody(tt.err)
			if status != tt.wantStatus {
				t.Fatalf("status = %d, want %d", status, tt.wantStatus)
			}
			if body == nil {
				t.Fatal("body is nil")
			}
			if body.Code != tt.wantStatus {
				t.Errorf("body.Code = %d, want %d", body.Code, tt.wantStatus)
			}
			if body.Message != tt.wantMsg {
				t.Errorf("body.Message = %q, want %q", body.Message, tt.wantMsg)
			}
			if body.Data != nil {
				t.Errorf("body.Data = %#v, want nil", body.Data)
			}
		})
	}
}

func TestNewInvalidParamError(t *testing.T) {
	err := NewInvalidParamError("is_free")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("want *APIError, got %T", err)
	}
	if apiErr.Code != 400 || apiErr.Message != "invalid is_free value" {
		t.Errorf("got %+v", apiErr)
	}
}

func TestValidateEnum(t *testing.T) {
	allowed := []string{"hot", "name", "rating", "created_at"}
	if err := ValidateEnum("sort_by", "name", allowed...); err != nil {
		t.Errorf("name should be allowed, got %v", err)
	}
	err := ValidateEnum("sort_by", "popularity", allowed...)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 400 || apiErr.Message != "invalid sort_by value" {
		t.Errorf("want 400 invalid sort_by value, got %#v", err)
	}
}

func TestParseQueryIntHelpers(t *testing.T) {
	newReq := func(query string) *http.Request {
		return httptest.NewRequest(http.MethodGet, "/x?"+query, nil)
	}

	if v, err := ParseQueryInt(newReq(""), "page", 1); err != nil || v != 1 {
		t.Errorf("missing page: v=%d err=%v", v, err)
	}
	if v, err := ParseQueryInt(newReq("page=3"), "page", 1); err != nil || v != 3 {
		t.Errorf("page=3: v=%d err=%v", v, err)
	}
	if _, err := ParseQueryInt(newReq("page=abc"), "page", 1); err == nil {
		t.Error("page=abc should fail")
	} else if code := GetErrorCode(err); code != 400 {
		t.Errorf("page=abc code = %d, want 400", code)
	}

	if v, err := ParseQueryInt64(newReq("category_id=7"), "category_id", 0); err != nil || v != 7 {
		t.Errorf("category_id=7: v=%d err=%v", v, err)
	}
	if v, err := ParseQueryInt64(newReq(""), "category_id", 9); err != nil || v != 9 {
		t.Errorf("category_id missing: v=%d err=%v", v, err)
	}
	if _, err := ParseQueryInt64(newReq("category_id=1.5"), "category_id", 0); err == nil {
		t.Error("category_id=1.5 should fail")
	}

	if v, err := ParseQueryPositiveInt64(newReq(""), "page_size", 20); err != nil || v != 20 {
		t.Errorf("missing page_size: v=%d err=%v", v, err)
	}
	if v, err := ParseQueryPositiveInt64(newReq("page_size=5"), "page_size", 20); err != nil || v != 5 {
		t.Errorf("page_size=5: v=%d err=%v", v, err)
	}
	for _, raw := range []string{"0", "-1", "abc", "1.5", "99999999999999999999999"} {
		_, err := ParseQueryPositiveInt64(newReq("page="+raw), "page", 1)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != 400 || apiErr.Message != "invalid page value" {
			t.Errorf("page=%s: want 400 invalid page value, got %#v", raw, err)
		}
	}
}
