package types

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// Response 统一响应结构
type Response struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

// Success 成功响应
func Success(data interface{}) *Response {
	return &Response{
		Code:    200,
		Message: "success",
		Data:    data,
	}
}

// SuccessWithMessage 带消息的成功响应
func SuccessWithMessage(message string, data interface{}) *Response {
	return &Response{
		Code:    200,
		Message: message,
		Data:    data,
	}
}

// Error 错误响应
func Error(code int, message string) *Response {
	return &Response{
		Code:    code,
		Message: message,
		Data:    nil,
	}
}

// BadRequest 400 错误
func BadRequest(message string) *Response {
	return &Response{
		Code:    400,
		Message: message,
		Data:    nil,
	}
}

// Unauthorized 401 错误
func Unauthorized(message string) *Response {
	return &Response{
		Code:    401,
		Message: message,
		Data:    nil,
	}
}

// Forbidden 403 错误
func Forbidden(message string) *Response {
	return &Response{
		Code:    403,
		Message: message,
		Data:    nil,
	}
}

// NotFound 404 错误
func NotFound(message string) *Response {
	return &Response{
		Code:    404,
		Message: message,
		Data:    nil,
	}
}

// InternalServerError 500 错误
func InternalServerError(message string) *Response {
	return &Response{
		Code:    500,
		Message: message,
		Data:    nil,
	}
}

// TooManyRequests 429 错误
func TooManyRequests(message string) *Response {
	return &Response{
		Code:    429,
		Message: message,
		Data:    nil,
	}
}

// ErrorStatusAndBody 把 error 映射为统一的 JSON 错误响应（HTTP 状态码 + {code,message}）。
//
// 规则（PRD 工具模块 §7.3）：
//   - *APIError（含 fmt.Errorf("%w") 包装）：使用其 Code 作为 HTTP 状态码、Message 作为提示；
//   - 其他未分类错误：统一 500 + "internal server error"，不向客户端泄露 SQL / 内部错误文本
//     （原始错误由调用方记日志）。
func ErrorStatusAndBody(err error) (int, *Response) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		status := apiErr.Code
		if status < 400 || status > 599 {
			status = http.StatusInternalServerError
		}
		msg := apiErr.Message
		if msg == "" {
			msg = http.StatusText(status)
		}
		return status, Error(status, msg)
	}
	return http.StatusInternalServerError, Error(http.StatusInternalServerError, "internal server error")
}

// NewInvalidParamError 构造参数非法（400）错误：message 统一为 "invalid <param> value"。
func NewInvalidParamError(param string) error {
	return &APIError{
		Code:    http.StatusBadRequest,
		Message: fmt.Sprintf("invalid %s value", param),
	}
}

// ValidateEnum 校验枚举参数：value 不在 allowed 中时返回 400 APIError（invalid <param> value）。
// 是否允许缺省值（空串）由调用方先把默认值填好再调用。
func ValidateEnum(param, value string, allowed ...string) error {
	for _, v := range allowed {
		if value == v {
			return nil
		}
	}
	return NewInvalidParamError(param)
}

// ParseQueryInt 解析 query 中的整数参数；缺省（未传或空串）返回 defaultVal，
// 非整数返回 400 APIError（invalid <name> value）。
func ParseQueryInt(r *http.Request, name string, defaultVal int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return defaultVal, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, NewInvalidParamError(name)
	}
	return v, nil
}

// ParseQueryInt64 解析 query 中的 int64 参数；缺省（未传或空串）返回 defaultVal，
// 非整数返回 400 APIError（invalid <name> value）。
func ParseQueryInt64(r *http.Request, name string, defaultVal int64) (int64, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return defaultVal, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, NewInvalidParamError(name)
	}
	return v, nil
}

// ParseQueryPositiveInt64 解析 query 中的正整数参数；缺省（未传或空串）返回 defaultVal，
// 非整数或 <= 0 返回 400 APIError（invalid <name> value）。
func ParseQueryPositiveInt64(r *http.Request, name string, defaultVal int64) (int64, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return defaultVal, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		return 0, NewInvalidParamError(name)
	}
	return v, nil
}
