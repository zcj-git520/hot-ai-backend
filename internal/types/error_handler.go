package types

import (
	"context"
	"net/http"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// SetupErrorHandler 注册 go-zero 的全局错误回调（httpx.SetErrorHandlerCtx），
// 让 handler 通过 httpx.Error/httpx.ErrorCtx 抛出的错误统一输出为 JSON：
//
//	HTTP 状态码 400/401/403/404/409/429/500 + body {"code":<status>,"message":"..."}
//	Content-Type: application/json; charset=utf-8
//
// 约定：业务代码用 NewBadRequestError / NewNotFoundError / NewForbiddenError /
// NewInternalServerError 等 *APIError 构造函数显式声明状态码；其余未分类错误一律按 500
// 处理，只记录日志，不把 SQL / 内部错误文本返回给客户端。
func SetupErrorHandler(serviceName string) {
	httpx.SetErrorHandlerCtx(func(ctx context.Context, err error) (int, any) {
		status, body := ErrorStatusAndBody(err)
		if status >= http.StatusInternalServerError {
			logx.WithContext(ctx).Errorf("[%s] internal error: %v", serviceName, err)
		}
		return status, body
	})
}
