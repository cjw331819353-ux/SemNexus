// Package domain 定義平台的領域規則：錯誤類型、角色權限、術語生命週期與取值枚舉。
// 本包不依賴數據庫、網絡或 HTTP，可被任何上層復用。
package domain

import (
	"fmt"
	"net/http"
)

// Error 是帶 HTTP 語義的業務錯誤，API 層會把它渲染成 RFC 9457 Problem Details。
type Error struct {
	Status int    // HTTP 狀態碼
	Title  string // 標準狀態標題，如 "Not Found"
	Detail string // 給調用方看的可讀信息
}

// Error 實現 error 接口，返回可讀信息。
func (e *Error) Error() string { return e.Detail }

// newError 按狀態碼構造錯誤，標題取標準 HTTP 狀態文本。
func newError(status int, format string, args ...any) *Error {
	return &Error{Status: status, Title: http.StatusText(status), Detail: fmt.Sprintf(format, args...)}
}

// NotFound 資源不存在（404）。
func NotFound(format string, args ...any) *Error {
	return newError(http.StatusNotFound, format, args...)
}

// Conflict 狀態衝突或重複（409）。
func Conflict(format string, args ...any) *Error {
	return newError(http.StatusConflict, format, args...)
}

// Invalid 參數校驗失敗（422）。
func Invalid(format string, args ...any) *Error {
	return newError(http.StatusUnprocessableEntity, format, args...)
}

// Forbidden 權限不足（403）。
func Forbidden(format string, args ...any) *Error {
	return newError(http.StatusForbidden, format, args...)
}

// Unauthorized 未認證（401）。
func Unauthorized(format string, args ...any) *Error {
	return newError(http.StatusUnauthorized, format, args...)
}

// Unavailable 依賴服務不可用（503），例如智能語義引擎。
func Unavailable(format string, args ...any) *Error {
	return newError(http.StatusServiceUnavailable, format, args...)
}
