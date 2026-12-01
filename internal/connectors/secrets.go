package connectors

import (
	"os"
	"regexp"
	"slices"
	"strings"
)

// 平台只保存憑據「引用」，運行時才解析出明文，用完即棄，不落庫、不出現在響應中。
// 目前支持 env:VAR_NAME（容器 / K8s Secret 注入的環境變量）。

var (
	refPattern = regexp.MustCompile(`^(env):([A-Za-z_][A-Za-z0-9_]*)$`)
	// config 頂層禁止出現的鍵：憑據必須走 credential_ref
	secretKey = regexp.MustCompile(`(?i)pass(word)?|secret|token|api[_-]?key|credential|private[_-]?key`)
	// 額外涵蓋代理認證、Cookie 與供應商自訂的驗證標頭。
	authHeader = regexp.MustCompile(`(?i)authorization|authentication|cookie|^x-auth$|[-_](key|signature)$`)
	// URL 中的 user:password@ 一律脫敏
	urlPassword = regexp.MustCompile(`(://[^:/@\s]+:)[^@\s]+@`)
)

// ValidateRef 校驗憑據引用格式；nil 表示沒有憑據。
func ValidateRef(ref *string) error {
	if ref != nil && !refPattern.MatchString(*ref) {
		return Errorf("credential_ref 格式應為 env:VAR_NAME")
	}
	return nil
}

// ResolveCredential 解析憑據引用為明文；沒有引用時返回空串。
func ResolveCredential(ref *string) (string, error) {
	if ref == nil || *ref == "" {
		return "", nil
	}
	m := refPattern.FindStringSubmatch(*ref)
	if m == nil {
		return "", Errorf("credential_ref 格式應為 env:VAR_NAME")
	}
	v, ok := os.LookupEnv(m[2])
	if !ok {
		return "", Errorf("憑據環境變量未設置：%s", m[2])
	}
	return v, nil
}

// FindSecretKeys 返回 config 頂層疑似明文憑據的鍵名（按字母排序）；內聯 OpenAPI 文檔 spec 不檢查。
func FindSecretKeys(config map[string]any) []string {
	var out []string
	for k := range config {
		if k != "spec" && k != "password_ref" && secretKey.MatchString(k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// Redact 從錯誤信息中抹去憑據明文與 URL 中的密碼。
func Redact(text string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			text = strings.ReplaceAll(text, s, "***")
		}
	}
	return urlPassword.ReplaceAllString(text, "${1}***@")
}
