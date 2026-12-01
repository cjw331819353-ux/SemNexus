package connectors

import (
	"encoding/json"
	"net/url"
)

// Built 是構造好的連接器，以及錯誤脫敏時需要抹去的敏感值。
type Built struct {
	Connector Connector
	Secrets   []string // 憑據明文及其中的密碼，用於 Redact
}

// Build 按數據源類型構造連接器；憑據在此刻才解析為明文，且不會離開本次調用。
// configJSON 是數據源 config 的原始 JSON（OpenAPI 解析需要保留鍵順序）。
func Build(kind string, configJSON []byte, credentialRef *string) (*Built, error) {
	secret, err := ResolveCredential(credentialRef)
	if err != nil {
		return nil, err
	}
	b := &Built{Secrets: secretsOf(secret)}
	switch kind {
	case "sql":
		if secret == "" {
			return b, Errorf("sql 數據源需要 credential_ref（指向完整連接 URL 的環境變量）")
		}
		var cfg map[string]any
		_ = json.Unmarshal(configJSON, &cfg)
		c, err := NewSQL(secret, cfg)
		if err != nil {
			return b, err
		}
		b.Connector = c
	case "openapi":
		c, err := NewOpenAPI(configJSON, secret)
		if err != nil {
			return b, err
		}
		b.Connector = c
	default:
		return b, Errorf("不支持的數據源類型：%s", kind)
	}
	return b, nil
}

// secretsOf 返回需要脫敏的值：憑據本身，以及憑據為 URL 時其中的密碼。
func secretsOf(secret string) []string {
	if secret == "" {
		return nil
	}
	out := []string{secret}
	if u, err := url.Parse(secret); err == nil && u.User != nil {
		if pwd, ok := u.User.Password(); ok && pwd != "" {
			out = append(out, pwd, url.QueryEscape(pwd))
		}
	}
	return out
}
