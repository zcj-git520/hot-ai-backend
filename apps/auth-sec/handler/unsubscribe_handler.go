package handler

import (
	"errors"
	"html"
	"net/http"
	"strings"

	"hot-ai-backend/internal/service"
	"hot-ai-backend/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// UnsubscribeHandler 退订处理器。
//
// 退订入口是**免登录**的：用户点邮件里的链接时没有登录态，
// 身份靠 token 自证（HMAC 签名 + 过期时间）。
//
// 按 RFC 8058 支持 GET 与 POST 两个入口：
//   - GET  ：浏览器点链接 → 返回 HTML 确认页（人能看懂）
//   - POST ：邮件客户端的一键退订 → 返回 200 JSON，不做交互
//
// 两个入口都走同一个 service，行为一致。
type UnsubscribeHandler struct {
	unsubscribeService *service.UnsubscribeService
}

// NewUnsubscribeHandler 创建退订处理器实例
func NewUnsubscribeHandler(unsubscribeService *service.UnsubscribeService) *UnsubscribeHandler {
	return &UnsubscribeHandler{unsubscribeService: unsubscribeService}
}

// Unsubscribe 退订（GET 入口，返回 HTML 确认页）
func (h *UnsubscribeHandler) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewBadRequestError("missing token"))
		return
	}

	scope, err := h.unsubscribeService.UnsubscribeByToken(r.Context(), token)
	if err != nil {
		h.writeUnsubscribeError(w, r, err)
		return
	}

	writeUnsubscribeHTML(w, scope)
}

// writeUnsubscribeError 把退订错误映射成合适的 HTTP 状态码。
//
//   - token 无效/过期 → 400
//   - token 指向的用户不存在 → 404
//   - 其它 → 500
func (h *UnsubscribeHandler) writeUnsubscribeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidUnsubscribeToken):
		httpx.ErrorCtx(r.Context(), w, types.NewBadRequestError("invalid or expired token"))
	case errors.Is(err, service.ErrUnsubscribeUserNotFound):
		httpx.ErrorCtx(r.Context(), w, types.NewNotFoundError("user not found"))
	default:
		httpx.ErrorCtx(r.Context(), w, err)
	}
}

// UnsubscribeOneClick 退订（POST 入口，RFC 8058 一键退订）
//
// 一键退订的语义要求：免登录、无验证码、不跳转、返回 2xx。
// 所以这里不返回 HTML，只返回 JSON。
func (h *UnsubscribeHandler) UnsubscribeOneClick(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		// RFC 8058 也允许把 token 放在请求体里
		if err := r.ParseForm(); err == nil {
			token = r.PostFormValue("token")
		}
	}
	if token == "" {
		httpx.ErrorCtx(r.Context(), w, types.NewBadRequestError("missing token"))
		return
	}

	scope, err := h.unsubscribeService.UnsubscribeByToken(r.Context(), token)
	if err != nil {
		h.writeUnsubscribeError(w, r, err)
		return
	}

	httpx.OkJsonCtx(r.Context(), w, types.Success(map[string]interface{}{
		"success": true,
		"scope":   scope,
	}))
}

// writeUnsubscribeHTML 写退订确认页。
//
// 重复点同一条链接也返回成功（幂等）—— 退订记录的唯一键
// uk_user_scope 保证一个用户一个 scope 只有一行。
func writeUnsubscribeHTML(w http.ResponseWriter, scope string) {
	var page strings.Builder
	page.WriteString(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>已退订 · Hot AI</title>
    <style>
        body { font-family: Arial, sans-serif; line-height: 1.7; color: #333;
               background: #f7f7f9; margin: 0; padding: 40px 20px; }
        .card { max-width: 520px; margin: 0 auto; background: #fff;
                border-radius: 10px; padding: 40px 32px;
                box-shadow: 0 2px 12px rgba(0,0,0,.06); }
        h1 { font-size: 20px; margin: 0 0 12px; }
        p { margin: 8px 0; color: #555; }
        .scope { color: #888; font-size: 13px; }
        a { color: #667eea; }
    </style>
</head>
<body>
    <div class="card">
        <h1>✅ 已退订</h1>
        <p>你已成功退订，我们不会再发送这一类的邮件。</p>
        <p class="scope">退订范围：`)
	page.WriteString(html.EscapeString(scope))
	page.WriteString(`</p>
        <p>如果还想重新订阅，可以在「个人中心 → 通知设置」里重新打开开关。</p>
        <p><a href="/">返回首页</a></p>
    </div>
</body>
</html>`)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(page.String()))
}
