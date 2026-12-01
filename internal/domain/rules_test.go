package domain

import (
	"errors"
	"testing"
)

// TestLifecycleHappyPath 驗證 draft → in_review → published → deprecated 的完整路徑。
func TestLifecycleHappyPath(t *testing.T) {
	s := "draft"
	for _, step := range []struct{ action, want string }{
		{"submit", "in_review"}, {"approve", "published"}, {"deprecate", "deprecated"},
	} {
		next, err := NextStatus(s, step.action)
		if err != nil || next != step.want {
			t.Fatalf("%s: got %q, %v; want %q", step.action, next, err, step.want)
		}
		s = next
	}
}

// TestLifecycleIllegal 驗證非法轉換返回 409 且信息與 Python 版一致。
func TestLifecycleIllegal(t *testing.T) {
	_, err := NextStatus("draft", "approve")
	var de *Error
	if !errors.As(err, &de) || de.Status != 409 {
		t.Fatalf("want 409, got %v", err)
	}
	if de.Detail != "狀態 draft 不能執行 approve（允許的源狀態：in_review）" {
		t.Fatalf("unexpected detail: %s", de.Detail)
	}
	if _, err := NextStatus("draft", "explode"); err == nil {
		t.Fatal("unknown action should fail")
	}
}

// TestPrincipalRoles 驗證角色等級的包含關係。
func TestPrincipalRoles(t *testing.T) {
	admin := Principal{Name: "a", Role: "admin"}
	writer := Principal{Name: "w", Role: "writer"}
	if !admin.Has("reviewer") || writer.Has("reviewer") || !writer.Has("reader") {
		t.Fatal("role hierarchy broken")
	}
	if err := writer.Require("reviewer"); err == nil || err.Error() != "需要 reviewer 權限（當前 writer）" {
		t.Fatalf("unexpected: %v", err)
	}
	if (Principal{Role: "unknown"}).Has("reader") {
		t.Fatal("unknown role must have no permission")
	}
}

// TestPatterns 驗證編碼格式約束。
func TestPatterns(t *testing.T) {
	for _, c := range []string{"ecommerce", "b2b", "a_1"} {
		if !CodePattern.MatchString(c) {
			t.Errorf("%s should match", c)
		}
	}
	for _, c := range []string{"Bad", "1abc", "a-b", ""} {
		if CodePattern.MatchString(c) {
			t.Errorf("%s should not match", c)
		}
	}
	if !TermCodePattern.MatchString("time.last_month") || TermCodePattern.MatchString("Rev") {
		t.Error("term code pattern broken")
	}
}
