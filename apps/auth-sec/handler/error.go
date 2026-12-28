package handler

import (
	"context"
	"errors"
	"net/http"

	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// SetupErrorHandler 注册 auth-sec 的全局 JSON 错误回调（httpx.SetErrorHandlerCtx）。
//
//   - *types.APIError（含包装）：按其 Code 作为 HTTP 状态码，返回 {"code":..,"message":..}；
//   - 其他普通错误：保持 auth-sec 存量接口「400 + 原始 message」的语义，仅把响应体
//     从 go-zero 默认的纯文本改为 JSON，避免影响登录/注册等前端提示。
//
// 收藏组（GET/POST/DELETE /api/user/favorites）的 service 错误已全部为 *types.APIError，
// 内部错误统一 500 + "internal server error"，不会泄露 SQL。
func SetupErrorHandler() {
	httpx.SetErrorHandlerCtx(func(ctx context.Context, err error) (int, any) {
		var apiErr *types.APIError
		if errors.As(err, &apiErr) {
			return types.ErrorStatusAndBody(err)
		}
		return http.StatusBadRequest, types.Error(http.StatusBadRequest, err.Error())
	})
}
