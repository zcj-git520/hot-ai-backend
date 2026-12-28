package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/pathvar"
)

// getPathValue 获取 go-zero 路由解析出的路径参数（与 auth-sec / learning-path-svc 写法一致）。
// go-zero 的 rest 路由不会填 r.PathValue（那是 Go 1.22 ServeMux 的约定），
// 具名参数放在 request context 里，需要用 pathvar.Vars(r) 读取 —— 多参数路由
// （如 /api/admin/tools/:id/articles/:article_id/confirm）只能靠它，否则会取错值。
func getPathValue(r *http.Request, name string) string {
	if vars := pathvar.Vars(r); vars != nil {
		if val, ok := vars[name]; ok && val != "" {
			return val
		}
	}
	// 退回到 Go 1.22+ PathValue（标准库 ServeMux / httptest 直接调用时可用）
	if val := r.PathValue(name); val != "" {
		return val
	}
	// 最后兜底：取 URL path 最后一段（仅单参数路由正确）
	path := r.URL.Path
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[i+1:]
		}
	}
	return path
}
