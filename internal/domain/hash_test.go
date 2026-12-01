package domain

import (
	"encoding/json"
	"testing"
)

// TestCanonicalHash 驗證鍵序與稽核時間不影響摘要，大整數、業務欄位與陣列順序仍有區別。
func TestCanonicalHash(t *testing.T) {
	hash := func(s string) string {
		t.Helper()
		v, err := CanonicalHash(json.RawMessage(s))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	a := hash(`{"version":1,"updated_at":"today","a":[9007199254740993,2],"extra":{"version":4}}`)
	if a != hash(`{"extra":{"version":4},"a":[9007199254740993,2],"version":9}`) {
		t.Fatal("相同內容的摘要不同")
	}
	for _, b := range []string{`{"a":[9007199254740992,2],"extra":{"version":4}}`, `{"a":[2,9007199254740993],"extra":{"version":4}}`, `{"a":[9007199254740993,2],"extra":{"version":5}}`} {
		if a == hash(b) {
			t.Fatal("摘要遺漏內容差異")
		}
	}
}
