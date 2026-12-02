package api

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// body 是一個 JSON 對象請求體的校驗器：記錄字段是否出現（用於 PATCH 語義），
// 並累積所有校驗錯誤，最後一次性返回 422。
type body struct {
	m    map[string]json.RawMessage
	errs []string
}

// readBody 解析請求體為 JSON 對象；allowEmpty 時空請求體視為 {}。
func readBody(r *http.Request, allowEmpty bool) (*body, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return nil, domain.Invalid("無法讀取請求體")
	}
	b := &body{m: map[string]json.RawMessage{}}
	if len(strings.TrimSpace(string(raw))) == 0 {
		if allowEmpty {
			return b, nil
		}
		return nil, domain.Invalid("請求體不能為空")
	}
	if err := json.Unmarshal(raw, &b.m); err != nil {
		return nil, domain.Invalid("請求體必須是 JSON 對象")
	}
	return b, nil
}

// fail 記錄一條字段錯誤。
func (b *body) fail(key, format string, args ...any) {
	b.errs = append(b.errs, key+": "+fmt.Sprintf(format, args...))
}

// err 返回累積的校驗錯誤（沒有則為 nil）。
func (b *body) err() error {
	if len(b.errs) == 0 {
		return nil
	}
	return domain.Invalid("%s", strings.Join(b.errs, "; "))
}

// has 判斷字段是否出現在請求中（null 也算出現）。
func (b *body) has(key string) bool { _, ok := b.m[key]; return ok }

// isNull 判斷字段是否顯式為 null。
func (b *body) isNull(key string) bool { return string(b.m[key]) == "null" }

// str 讀取字符串字段。required 時必須出現且非 null；nullable 時允許 null（返回 nil）。
// minLen / maxLen 按字符數校驗（0 表示不限）。
func (b *body) str(key string, required, nullable bool, minLen, maxLen int) *string {
	if !b.has(key) {
		if required {
			b.fail(key, "必填")
		}
		return nil
	}
	if b.isNull(key) {
		if required || !nullable {
			b.fail(key, "不能為 null")
		}
		return nil
	}
	var s string
	if err := json.Unmarshal(b.m[key], &s); err != nil {
		b.fail(key, "必須是字符串")
		return nil
	}
	n := utf8.RuneCountInString(s)
	if minLen > 0 && n < minLen {
		b.fail(key, "長度不能少於 %d", minLen)
	}
	if maxLen > 0 && n > maxLen {
		b.fail(key, "長度不能超過 %d", maxLen)
	}
	return &s
}

// pattern 讀取必須匹配正則的字符串字段。
func (b *body) pattern(key string, required bool, re *regexp.Regexp) *string {
	s := b.str(key, required, false, 0, 0)
	if s != nil && !re.MatchString(*s) {
		b.fail(key, "格式不正確（%s）", re.String())
	}
	return s
}

// createCode 保留呼叫端指定的公開編碼。省略時依資源種類產生可在並行建立時安全使用的永久識別碼。
func (b *body) createCode(prefix string, pattern *regexp.Regexp) string {
	if b.has("code") {
		return deref(b.pattern("code", true, pattern))
	}
	return prefix + "_" + strings.ToLower(rand.Text()[:16])
}

// enum 讀取必須屬於給定集合的字符串字段。
func (b *body) enum(key string, required bool, allowed []string) *string {
	s := b.str(key, required, false, 0, 0)
	if s != nil && !slices.Contains(allowed, *s) {
		b.fail(key, "取值必須是 %s 之一", strings.Join(allowed, " / "))
	}
	return s
}

// integer 讀取整數字段；nullable 時允許 null。
func (b *body) integer(key string, required, nullable bool) *int64 {
	if !b.has(key) {
		if required {
			b.fail(key, "必填")
		}
		return nil
	}
	if b.isNull(key) {
		if required || !nullable {
			b.fail(key, "不能為 null")
		}
		return nil
	}
	var f float64
	if err := json.Unmarshal(b.m[key], &f); err != nil || f != float64(int64(f)) {
		b.fail(key, "必須是整數")
		return nil
	}
	v := int64(f)
	return &v
}

// number 讀取數值字段並校驗範圍。
func (b *body) number(key string, lo, hi float64) *float64 {
	if !b.has(key) || b.isNull(key) {
		return nil
	}
	var f float64
	if err := json.Unmarshal(b.m[key], &f); err != nil {
		b.fail(key, "必須是數值")
		return nil
	}
	if f < lo || f > hi {
		b.fail(key, "必須在 %g ~ %g 之間", lo, hi)
	}
	return &f
}

// boolean 讀取布爾字段。
func (b *body) boolean(key string, required bool) *bool {
	if !b.has(key) || b.isNull(key) {
		if required {
			b.fail(key, "必填")
		}
		return nil
	}
	var v bool
	if err := json.Unmarshal(b.m[key], &v); err != nil {
		b.fail(key, "必須是布爾值")
		return nil
	}
	return &v
}

// object 讀取 JSON 對象字段；nullable=false 時 null 視為錯誤。
func (b *body) object(key string, nullable bool) map[string]any {
	if !b.has(key) {
		return nil
	}
	if b.isNull(key) {
		if !nullable {
			b.fail(key, "不能為 null")
		}
		return nil
	}
	var v map[string]any
	if err := json.Unmarshal(b.m[key], &v); err != nil {
		b.fail(key, "必須是對象")
		return nil
	}
	return v
}

// list 讀取數組字段，每個元素交給 each 用子校驗器處理。
func (b *body) list(key string, each func(i int, item *body)) {
	if !b.has(key) || b.isNull(key) {
		return
	}
	var items []json.RawMessage
	if err := json.Unmarshal(b.m[key], &items); err != nil {
		b.fail(key, "必須是數組")
		return
	}
	for i, raw := range items {
		sub := &body{m: map[string]json.RawMessage{}}
		if err := json.Unmarshal(raw, &sub.m); err != nil {
			b.fail(fmt.Sprintf("%s[%d]", key, i), "必須是對象")
			continue
		}
		each(i, sub)
		for _, e := range sub.errs {
			b.errs = append(b.errs, fmt.Sprintf("%s[%d].%s", key, i, e))
		}
	}
}

// ---------------- 查詢參數 ----------------

// queryInt 讀取整數查詢參數並校驗範圍。
func queryInt(r *http.Request, key string, def, lo, hi int) (int, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < lo || v > hi {
		return 0, domain.Invalid("%s: 必須是 %d ~ %d 之間的整數", key, lo, hi)
	}
	return v, nil
}

// queryBool 讀取布爾查詢參數（接受 true/false/1/0/yes/no/on/off，與 FastAPI 一致）。
func queryBool(r *http.Request, key string) (bool, error) {
	switch strings.ToLower(r.URL.Query().Get(key)) {
	case "", "false", "0", "no", "off":
		return false, nil
	case "true", "1", "yes", "on":
		return true, nil
	}
	return false, domain.Invalid("%s: 必須是布爾值", key)
}

// queryEnum 讀取枚舉查詢參數（空表示不過濾）。
func queryEnum(r *http.Request, key string, allowed []string) (string, error) {
	v := r.URL.Query().Get(key)
	if v != "" && !slices.Contains(allowed, v) {
		return "", domain.Invalid("%s: 取值必須是 %s 之一", key, strings.Join(allowed, " / "))
	}
	return v, nil
}

// parseRef 解析 "123" 或 "123:action" 形式的路徑段。
func parseRef(ref string) (id int64, action string, ok bool) {
	idPart, action, _ := strings.Cut(ref, ":")
	id, err := strconv.ParseInt(idPart, 10, 64)
	return id, action, err == nil && id > 0
}

// ---------------- 數據綁定層用到的擴展 ----------------

// rawList 讀取數組字段的原始元素；required 時必須出現且非 null，minLen / maxLen 約束長度（0 表示不限）。
func (b *body) rawList(key string, required bool, minLen, maxLen int) ([]json.RawMessage, bool) {
	if !b.has(key) || b.isNull(key) {
		if required {
			b.fail(key, "必填")
		}
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(b.m[key], &items); err != nil {
		b.fail(key, "必須是數組")
		return nil, false
	}
	if minLen > 0 && len(items) < minLen {
		b.fail(key, "至少需要 %d 項", minLen)
	}
	if maxLen > 0 && len(items) > maxLen {
		b.fail(key, "最多 %d 項", maxLen)
	}
	return items, true
}

// intList 讀取整數數組。
func (b *body) intList(key string, required bool, minLen, maxLen int) []int64 {
	items, ok := b.rawList(key, required, minLen, maxLen)
	if !ok {
		return nil
	}
	out := make([]int64, 0, len(items))
	for i, raw := range items {
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil || f != float64(int64(f)) {
			b.fail(fmt.Sprintf("%s[%d]", key, i), "必須是整數")
			continue
		}
		out = append(out, int64(f))
	}
	return out
}

// anyList 讀取任意類型元素的數組（保留 JSON 原值）。
func (b *body) anyList(key string, required bool, minLen int) []any {
	items, ok := b.rawList(key, required, minLen, 0)
	if !ok {
		return nil
	}
	out := make([]any, 0, len(items))
	for _, raw := range items {
		var v any
		_ = json.Unmarshal(raw, &v)
		out = append(out, v)
	}
	return out
}

// bodyFromBytes 從 JSON 對象字節構造校驗器（YAML 清單轉成 JSON 後使用）。
func bodyFromBytes(raw []byte) (*body, error) {
	b := &body{m: map[string]json.RawMessage{}}
	if err := json.Unmarshal(raw, &b.m); err != nil {
		return nil, domain.Invalid("請求體必須是 JSON 對象")
	}
	return b, nil
}

// readArray 解析請求體為 JSON 對象數組，每個元素一個校驗器。
func readArray(r *http.Request) ([]*body, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return nil, domain.Invalid("無法讀取請求體")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, domain.Invalid("請求體必須是 JSON 數組")
	}
	out := make([]*body, 0, len(items))
	for i, it := range items {
		b, err := bodyFromBytes(it)
		if err != nil {
			return nil, domain.Invalid("[%d]: 必須是對象", i)
		}
		out = append(out, b)
	}
	return out, nil
}
