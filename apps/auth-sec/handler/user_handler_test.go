package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	authmiddleware "hot-ai-backend/apps/auth-sec/middleware"
	"hot-ai-backend/internal/models"
	"hot-ai-backend/internal/repository"
	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/utils/jwtutil"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

const testSecret = "unit-test-secret"

// fakeFavoriteRepo 内存版 FavoriteRepository，模拟真实仓储的分页/统计行为。
type fakeFavoriteRepo struct {
	items map[string]*models.Favorite
}

func newFakeFavoriteRepo() *fakeFavoriteRepo {
	return &fakeFavoriteRepo{items: map[string]*models.Favorite{}}
}

func (f *fakeFavoriteRepo) Create(_ context.Context, fav *models.Favorite) error {
	cp := *fav
	f.items[fav.ID] = &cp
	return nil
}

func (f *fakeFavoriteRepo) GetByID(_ context.Context, id string) (*models.Favorite, error) {
	fav, ok := f.items[id]
	if !ok {
		return nil, nil
	}
	cp := *fav
	return &cp, nil
}

func (f *fakeFavoriteRepo) Delete(_ context.Context, id string) error {
	delete(f.items, id)
	return nil
}

func (f *fakeFavoriteRepo) BatchDelete(_ context.Context, ids []string) error {
	for _, id := range ids {
		delete(f.items, id)
	}
	return nil
}

func (f *fakeFavoriteRepo) ListByUserID(_ context.Context, userID string, offset, limit int, favType *string) ([]*models.Favorite, int64, error) {
	var all []*models.Favorite
	for _, fav := range f.items {
		if fav.UserID != userID {
			continue
		}
		if favType != nil && *favType != "" && fav.Type != *favType {
			continue
		}
		all = append(all, fav)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	total := int64(len(all))
	if offset >= len(all) {
		return nil, total, nil
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	out := make([]*models.Favorite, 0, end-offset)
	for _, fav := range all[offset:end] {
		cp := *fav
		out = append(out, &cp)
	}
	return out, total, nil
}

func (f *fakeFavoriteRepo) FindByTarget(_ context.Context, userID, targetType, targetID string) (*models.Favorite, error) {
	for _, fav := range f.items {
		if fav.UserID == userID && fav.Type == targetType && fav.TargetID == targetID {
			cp := *fav
			return &cp, nil
		}
	}
	return nil, nil
}

func (f *fakeFavoriteRepo) GetStats(_ context.Context, userID string) (*repository.FavoriteStats, error) {
	stats := &repository.FavoriteStats{}
	for _, fav := range f.items {
		if fav.UserID != userID {
			continue
		}
		switch fav.Type {
		case "article":
			stats.Articles++
		case "profession":
			stats.Professions++
		case "learningPath":
			stats.LearningPaths++
		case "tool":
			stats.Tools++
		}
	}
	return stats, nil
}

func newTestHandler(repo *fakeFavoriteRepo) (*UserHandler, *authmiddleware.AuthMiddleware) {
	svc := service.NewFavoriteService(repo)
	return NewUserHandler(nil, svc), authmiddleware.NewAuthMiddleware(testSecret, 3600)
}

func issueToken(t *testing.T, userID string) string {
	t.Helper()
	pair, err := jwtutil.GenerateTokenPair(jwtutil.Config{
		Secret:        testSecret,
		AccessExpire:  time.Hour,
		RefreshExpire: time.Hour,
		Issuer:        "hot-ai-platform",
	}, userID, []string{"user"}, 1)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	return pair.AccessToken
}

func doRequest(t *testing.T, mw *authmiddleware.AuthMiddleware, h http.HandlerFunc, method, path, body, token string, vars map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if vars != nil {
		req = pathvar.WithVars(req, vars)
	}
	rec := httptest.NewRecorder()
	mw.Handle(h)(rec, req)
	return rec
}

type favListEnvelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Items []struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			TargetID string `json:"target_id"`
		} `json:"items"`
		Page       int64 `json:"page"`
		PageSize   int64 `json:"page_size"`
		Total      int64 `json:"total"`
		TotalPages int64 `json:"total_pages"`
		Stats      struct {
			Tools int64 `json:"tools"`
		} `json:"stats"`
	} `json:"data"`
}

type errorEnvelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, v interface{}) {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json (body=%s)", ct, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("response is not JSON: %v (body=%s)", err, rec.Body.String())
	}
}

func seedToolFavorites(repo *fakeFavoriteRepo, userID string, n int) []string {
	ids := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		id := "fav-" + string(rune('0'+i))
		ids = append(ids, id)
		repo.items[id] = &models.Favorite{
			ID:          id,
			UserID:      userID,
			Type:        "tool",
			TargetID:    "tool-" + string(rune('0'+i)),
			TargetTitle: "Tool",
			CreatedAt:   time.Now(),
		}
	}
	return ids
}

func TestGetFavoritesPagination(t *testing.T) {
	SetupErrorHandler()
	defer httpx.SetErrorHandlerCtx(nil)

	repo := newFakeFavoriteRepo()
	seedToolFavorites(repo, "user-1", 6)
	h, mw := newTestHandler(repo)
	token := issueToken(t, "user-1")

	t.Run("default page 1 page_size 20", func(t *testing.T) {
		rec := doRequest(t, mw, h.GetFavorites, http.MethodGet, "/api/user/favorites", "", token, nil)
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var env favListEnvelope
		decodeJSON(t, rec, &env)
		if len(env.Data.Items) != 6 || env.Data.Page != 1 || env.Data.PageSize != 20 ||
			env.Data.Total != 6 || env.Data.TotalPages != 1 || env.Data.Stats.Tools != 6 {
			t.Errorf("unexpected page data: %+v", env.Data)
		}
	})

	t.Run("page 2 page_size 5", func(t *testing.T) {
		rec := doRequest(t, mw, h.GetFavorites, http.MethodGet, "/api/user/favorites?type=tool&page=2&page_size=5", "", token, nil)
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var env favListEnvelope
		decodeJSON(t, rec, &env)
		if len(env.Data.Items) != 1 || env.Data.Items[0].ID != "fav-6" {
			t.Errorf("items = %+v, want [fav-6]", env.Data.Items)
		}
		if env.Data.Page != 2 || env.Data.PageSize != 5 || env.Data.Total != 6 || env.Data.TotalPages != 2 {
			t.Errorf("unexpected page data: %+v", env.Data)
		}
	})

	t.Run("page out of range returns empty items, total unchanged", func(t *testing.T) {
		rec := doRequest(t, mw, h.GetFavorites, http.MethodGet, "/api/user/favorites?page=3&page_size=5", "", token, nil)
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var env favListEnvelope
		decodeJSON(t, rec, &env)
		if len(env.Data.Items) != 0 || env.Data.Total != 6 || env.Data.TotalPages != 2 || env.Data.Page != 3 {
			t.Errorf("unexpected page data: %+v", env.Data)
		}
		if !strings.Contains(rec.Body.String(), `"items":[]`) {
			t.Errorf("items should be [] not null: %s", rec.Body.String())
		}
	})

	t.Run("invalid page or page_size -> 400 JSON", func(t *testing.T) {
		for _, q := range []string{"page=abc", "page=0", "page=-1", "page_size=0", "page_size=-5", "page_size=1.5"} {
			rec := doRequest(t, mw, h.GetFavorites, http.MethodGet, "/api/user/favorites?"+q, "", token, nil)
			if rec.Code != 400 {
				t.Errorf("%s: status = %d, want 400 (body=%s)", q, rec.Code, rec.Body.String())
				continue
			}
			var env errorEnvelope
			decodeJSON(t, rec, &env)
			if env.Code != 400 || !strings.HasPrefix(env.Message, "invalid ") {
				t.Errorf("%s: body = %+v", q, env)
			}
		}
	})
}

func TestAddFavoriteIdempotent(t *testing.T) {
	SetupErrorHandler()
	defer httpx.SetErrorHandlerCtx(nil)

	repo := newFakeFavoriteRepo()
	h, mw := newTestHandler(repo)
	token := issueToken(t, "user-1")
	body := `{"type":"tool","target_id":"7","target_title":"Midjourney"}`

	type addEnvelope struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Success  bool `json:"success"`
			Favorite struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				TargetID string `json:"target_id"`
			} `json:"favorite"`
		} `json:"data"`
	}

	rec1 := doRequest(t, mw, h.AddFavorite, http.MethodPost, "/api/user/favorites", body, token, nil)
	if rec1.Code != 200 {
		t.Fatalf("first add: status = %d, body=%s", rec1.Code, rec1.Body.String())
	}
	var env1 addEnvelope
	decodeJSON(t, rec1, &env1)
	if !env1.Data.Success || env1.Data.Favorite.ID == "" || env1.Data.Favorite.TargetID != "7" {
		t.Fatalf("first add body = %+v", env1)
	}

	rec2 := doRequest(t, mw, h.AddFavorite, http.MethodPost, "/api/user/favorites", body, token, nil)
	if rec2.Code != 200 {
		t.Fatalf("duplicate add: status = %d, want 200, body=%s", rec2.Code, rec2.Body.String())
	}
	var env2 addEnvelope
	decodeJSON(t, rec2, &env2)
	if !env2.Data.Success || env2.Data.Favorite.ID != env1.Data.Favorite.ID {
		t.Errorf("duplicate add should return existing row: first=%+v second=%+v", env1.Data.Favorite, env2.Data.Favorite)
	}
	if len(repo.items) != 1 {
		t.Errorf("repo rows = %d, want 1 (no duplicate insert)", len(repo.items))
	}
}

func TestDeleteFavorite(t *testing.T) {
	SetupErrorHandler()
	defer httpx.SetErrorHandlerCtx(nil)

	repo := newFakeFavoriteRepo()
	repo.items["fav-mine"] = &models.Favorite{ID: "fav-mine", UserID: "user-1", Type: "tool", TargetID: "1", TargetTitle: "Mine"}
	repo.items["fav-other"] = &models.Favorite{ID: "fav-other", UserID: "user-2", Type: "tool", TargetID: "2", TargetTitle: "Other"}
	h, mw := newTestHandler(repo)
	token1 := issueToken(t, "user-1")

	t.Run("delete own favorite via pathvar", func(t *testing.T) {
		rec := doRequest(t, mw, h.DeleteFavorite, http.MethodDelete, "/api/user/favorites/fav-mine", "", token1, map[string]string{"id": "fav-mine"})
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Code int `json:"code"`
			Data struct {
				Success bool `json:"success"`
			} `json:"data"`
		}
		decodeJSON(t, rec, &env)
		if env.Code != 200 || !env.Data.Success {
			t.Errorf("body = %s", rec.Body.String())
		}
		if _, ok := repo.items["fav-mine"]; ok {
			t.Error("favorite row should be deleted")
		}
	})

	t.Run("fallback to last URL segment when pathvar missing", func(t *testing.T) {
		repo.items["fav-tail"] = &models.Favorite{ID: "fav-tail", UserID: "user-1", Type: "tool", TargetID: "3", TargetTitle: "Tail"}
		rec := doRequest(t, mw, h.DeleteFavorite, http.MethodDelete, "/api/user/favorites/fav-tail", "", token1, nil)
		if rec.Code != 200 {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if _, ok := repo.items["fav-tail"]; ok {
			t.Error("favorite row should be deleted via last-segment fallback")
		}
	})

	t.Run("delete another user's favorite -> 403 JSON", func(t *testing.T) {
		// user-1 试图删除 user-2 的收藏
		rec := doRequest(t, mw, h.DeleteFavorite, http.MethodDelete, "/api/user/favorites/fav-other", "", token1, map[string]string{"id": "fav-other"})
		if rec.Code != 403 {
			t.Fatalf("status = %d, want 403, body=%s", rec.Code, rec.Body.String())
		}
		var env errorEnvelope
		decodeJSON(t, rec, &env)
		if env.Code != 403 {
			t.Errorf("code = %d, want 403", env.Code)
		}
		if _, ok := repo.items["fav-other"]; !ok {
			t.Error("other user's favorite must not be deleted")
		}
	})

	t.Run("not found -> 404 JSON", func(t *testing.T) {
		rec := doRequest(t, mw, h.DeleteFavorite, http.MethodDelete, "/api/user/favorites/nope", "", token1, map[string]string{"id": "nope"})
		if rec.Code != 404 {
			t.Fatalf("status = %d, want 404, body=%s", rec.Code, rec.Body.String())
		}
		var env errorEnvelope
		decodeJSON(t, rec, &env)
		if env.Code != 404 || env.Message != "favorite not found" {
			t.Errorf("body = %+v", env)
		}
	})
}

func TestFavoritesUnauthorizedJSON(t *testing.T) {
	SetupErrorHandler()
	defer httpx.SetErrorHandlerCtx(nil)

	repo := newFakeFavoriteRepo()
	h, mw := newTestHandler(repo)

	cases := []struct {
		name   string
		h      http.HandlerFunc
		method string
		path   string
		body   string
	}{
		{"get", h.GetFavorites, http.MethodGet, "/api/user/favorites", ""},
		{"post", h.AddFavorite, http.MethodPost, "/api/user/favorites", `{"type":"tool","target_id":"1","target_title":"x"}`},
		{"delete", h.DeleteFavorite, http.MethodDelete, "/api/user/favorites/abc", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name+" without token", func(t *testing.T) {
			rec := doRequest(t, mw, tc.h, tc.method, tc.path, tc.body, "", map[string]string{"id": "abc"})
			if rec.Code != 401 {
				t.Fatalf("status = %d, want 401, body=%s", rec.Code, rec.Body.String())
			}
			var env errorEnvelope
			decodeJSON(t, rec, &env)
			if env.Code != 401 || env.Message != "missing authorization header" {
				t.Errorf("body = %+v", env)
			}
		})
	}

	t.Run("invalid token -> 401 JSON", func(t *testing.T) {
		rec := doRequest(t, mw, h.GetFavorites, http.MethodGet, "/api/user/favorites", "", "not-a-jwt", nil)
		if rec.Code != 401 {
			t.Fatalf("status = %d, want 401, body=%s", rec.Code, rec.Body.String())
		}
		var env errorEnvelope
		decodeJSON(t, rec, &env)
		if env.Code != 401 {
			t.Errorf("code = %d, want 401", env.Code)
		}
	})

	t.Run("post missing required field -> 400 JSON", func(t *testing.T) {
		token := issueToken(t, "user-1")
		rec := doRequest(t, mw, h.AddFavorite, http.MethodPost, "/api/user/favorites", `{"type":"tool"}`, token, nil)
		if rec.Code != 400 {
			t.Fatalf("status = %d, want 400, body=%s", rec.Code, rec.Body.String())
		}
		var env errorEnvelope
		decodeJSON(t, rec, &env)
		if env.Code != 400 {
			t.Errorf("code = %d, want 400", env.Code)
		}
	})
}

func TestGetPathValue(t *testing.T) {
	req := httptest.NewRequest(http.MethodDelete, "/api/user/favorites/fav-1", nil)
	if got := getPathValue(req, "id"); got != "fav-1" {
		t.Errorf("last-segment fallback = %q, want fav-1", got)
	}

	req2 := pathvar.WithVars(req, map[string]string{"id": "from-pathvar"})
	if got := getPathValue(req2, "id"); got != "from-pathvar" {
		t.Errorf("pathvar = %q, want from-pathvar", got)
	}

	req3 := httptest.NewRequest(http.MethodDelete, "/api/user/favorites/fav-2", nil)
	req3.SetPathValue("id", "from-pathvalue")
	if got := getPathValue(req3, "id"); got != "from-pathvalue" {
		t.Errorf("PathValue = %q, want from-pathvalue", got)
	}
}

// failingFavoriteRepo 模拟数据库报错，用于验证 favorites 组 500 不泄露 SQL 文本。
type failingFavoriteRepo struct{}

func (failingFavoriteRepo) Create(context.Context, *models.Favorite) error { return errDB }
func (failingFavoriteRepo) GetByID(context.Context, string) (*models.Favorite, error) {
	return nil, errDB
}
func (failingFavoriteRepo) Delete(context.Context, string) error        { return errDB }
func (failingFavoriteRepo) BatchDelete(context.Context, []string) error { return errDB }
func (failingFavoriteRepo) ListByUserID(context.Context, string, int, int, *string) ([]*models.Favorite, int64, error) {
	return nil, 0, errDB
}
func (failingFavoriteRepo) FindByTarget(context.Context, string, string, string) (*models.Favorite, error) {
	return nil, errDB
}
func (failingFavoriteRepo) GetStats(context.Context, string) (*repository.FavoriteStats, error) {
	return nil, errDB
}

var errDB = errors.New("Error 1146: Table 'hot_ai.favorites' doesn't exist")

func TestFavoritesInternalErrorIsGenericJSON500(t *testing.T) {
	SetupErrorHandler()
	defer httpx.SetErrorHandlerCtx(nil)

	svc := service.NewFavoriteService(failingFavoriteRepo{})
	h := NewUserHandler(nil, svc)
	mw := authmiddleware.NewAuthMiddleware(testSecret, 3600)
	token := issueToken(t, "user-1")

	rec := doRequest(t, mw, h.GetFavorites, http.MethodGet, "/api/user/favorites", "", token, nil)
	if rec.Code != 500 {
		t.Fatalf("status = %d, want 500, body=%s", rec.Code, rec.Body.String())
	}
	var env errorEnvelope
	decodeJSON(t, rec, &env)
	if env.Code != 500 || env.Message != "internal server error" {
		t.Errorf("body = %+v", env)
	}
	if strings.Contains(rec.Body.String(), "1146") || strings.Contains(rec.Body.String(), "hot_ai") {
		t.Errorf("response leaks DB error text: %s", rec.Body.String())
	}

	recDel := doRequest(t, mw, h.DeleteFavorite, http.MethodDelete, "/api/user/favorites/fav-x", "", token, map[string]string{"id": "fav-x"})
	if recDel.Code != 500 {
		t.Fatalf("delete status = %d, want 500, body=%s", recDel.Code, recDel.Body.String())
	}
	if strings.Contains(recDel.Body.String(), "1146") {
		t.Errorf("delete response leaks DB error text: %s", recDel.Body.String())
	}
}
