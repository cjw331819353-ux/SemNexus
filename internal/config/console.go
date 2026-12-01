package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

// Console 設定瀏覽器的公開來源以及單一信任的 OIDC 提供者。
type Console struct {
	Origin, Issuer, ClientID, ClientSecret string
}

// LoadConsole 固定公開網址以產生回呼與 Cookie；OIDC 的選配設定必須成組提供。
func LoadConsole() (Console, error) {
	c := Console{
		Origin:       strings.TrimSuffix(env("SEMNEXUS_CONSOLE_ORIGIN", "http://localhost:8080"), "/"),
		Issuer:       strings.TrimSpace(os.Getenv("SEMNEXUS_OIDC_ISSUER")),
		ClientID:     strings.TrimSpace(os.Getenv("SEMNEXUS_OIDC_CLIENT_ID")),
		ClientSecret: os.Getenv("SEMNEXUS_OIDC_CLIENT_SECRET"),
	}
	if !trustedURL(c.Origin, true) {
		return c, fmt.Errorf("SEMNEXUS_CONSOLE_ORIGIN 必須是 HTTPS 來源，本機可使用 HTTP")
	}
	if c.Issuer == "" && c.ClientID == "" && c.ClientSecret == "" {
		return c, nil
	}
	if !trustedURL(c.Issuer, false) || c.ClientID == "" {
		return c, fmt.Errorf("OIDC 需要有效的 SEMNEXUS_OIDC_ISSUER 與 SEMNEXUS_OIDC_CLIENT_ID")
	}
	return c, nil
}

// trustedURL 容許 HTTPS 與本機回環開發網址；公開來源不能含路徑，issuer 可含租戶路徑。
func trustedURL(raw string, origin bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (origin && u.Path != "") {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())
}

// SecureCookie 依公開來源設定 Secure 屬性，兼容前方負責 TLS 的反向代理。
func (c Console) SecureCookie() bool { return strings.HasPrefix(c.Origin, "https://") }
