// Package api 是 Go 核心的 HTTP 層：路由、鑑權、請求校驗、響應渲染。
// 對外契約與 Python 核心一致（路徑、狀態碼、響應字段、Problem Details 錯誤）。
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// writeJSON 輸出 JSON；不轉義 HTML 字符，中文原樣輸出。
func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		slog.Error("encode response", "err", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// writeProblem 輸出 RFC 9457 Problem Details（與 Python 核心格式一致）。
func writeProblem(w http.ResponseWriter, r *http.Request, status int, title, detail string) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{
		"type": "about:blank", "title": title, "status": status, "detail": detail, "instance": r.URL.Path,
	})
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// writeError 把錯誤渲染成 Problem Details：業務錯誤按其狀態碼，其餘一律 500 並記錄日誌。
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var de *domain.Error
	if errors.As(err, &de) {
		writeProblem(w, r, de.Status, de.Title, de.Detail)
		return
	}
	slog.Error("unhandled error", "method", r.Method, "path", r.URL.Path, "err", err)
	writeProblem(w, r, http.StatusInternalServerError, "Internal Server Error", "服務內部錯誤")
}
