package connectors

import (
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// sqlConnection 保存分欄的連線參數。密碼引用只在建立連線時解析。
type sqlConnection struct {
	Driver      string  `json:"driver"`
	Host        string  `json:"host"`
	Port        int     `json:"port"`
	Database    string  `json:"database"`
	Username    string  `json:"username"`
	PasswordRef *string `json:"password_ref"`
}

// readSQLConnection 辨別完整 URL 引用與分欄設定，驗證位址並補上方言的預設埠。
func readSQLConnection(cfg map[string]any, ref *string) (*sqlConnection, error) {
	if cfg["auth"] != nil {
		return nil, Errorf("config.auth 僅適用於 OpenAPI")
	}
	if _, ok := cfg["headers"]; ok {
		return nil, Errorf("config.headers 只適用於 OpenAPI 文件請求")
	}
	if schema, ok := cfg["schema"]; ok {
		s, valid := schema.(string)
		if !valid || strings.TrimSpace(s) == "" || cfg["schemas"] != nil {
			return nil, Errorf("請填單一 config.schema 或多個 config.schemas")
		}
	}
	if schemas := cfg["schemas"]; schemas != nil {
		items, valid := schemas.([]any)
		if !valid {
			return nil, Errorf("config.schemas 必須是 Schema 名稱陣列")
		}
		for _, item := range items {
			if name, ok := item.(string); !ok || strings.TrimSpace(name) == "" {
				return nil, Errorf("config.schemas 不能包含空白名稱")
			}
		}
	}
	structured := false
	for _, key := range []string{"driver", "host", "port", "database", "username", "password_ref"} {
		if _, ok := cfg[key]; ok {
			structured = true
			break
		}
	}
	if !structured {
		if ref == nil {
			return nil, Errorf("SQL 需要 driver、host、username，或完整連線 URL 的 credential_ref")
		}
		return nil, ValidateRef(ref)
	}
	if ref != nil {
		return nil, Errorf("分欄連線請使用 config.password_ref，完整 URL 模式才使用 credential_ref")
	}
	raw, err := json.Marshal(cfg)
	var c sqlConnection
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return nil, Errorf("SQL 連線欄位必須是字串，port 必須是 1 到 65535 的整數")
	}
	c.Driver = strings.ToLower(strings.TrimSpace(c.Driver))
	defaultPort, ok := map[string]int{"mysql": 3306, "starrocks": 9030, "oracle": 1521}[c.Driver]
	if !ok {
		return nil, Errorf("config.driver 請選 mysql、starrocks 或 oracle")
	}
	if _, present := cfg["port"]; !present {
		c.Port = defaultPort
	} else if c.Port < 1 || c.Port > 65535 {
		return nil, Errorf("config.port 必須是 1 到 65535 的整數")
	}
	c.Host = strings.TrimSpace(c.Host)
	if strings.HasPrefix(c.Host, "[") && strings.HasSuffix(c.Host, "]") && net.ParseIP(c.Host[1:len(c.Host)-1]) != nil {
		c.Host = c.Host[1 : len(c.Host)-1]
	}
	if c.Host == "" || (net.ParseIP(c.Host) == nil && strings.ContainsAny(c.Host, ":/@?#[]%\\")) ||
		strings.IndexFunc(c.Host, unicode.IsSpace) >= 0 || strings.IndexFunc(c.Host, unicode.IsControl) >= 0 {
		return nil, Errorf("config.host 請填主機名稱或 IP，埠號請填在 port")
	}
	if strings.TrimSpace(c.Username) == "" {
		return nil, Errorf("請填 config.username")
	}
	if c.Driver == "oracle" && strings.TrimSpace(c.Database) == "" {
		return nil, Errorf("Oracle 的 config.database 請填服務名")
	}
	if err := ValidateRef(c.PasswordRef); err != nil {
		return nil, Errorf("config.password_ref 請填 env:VAR_NAME 引用")
	}
	return &c, nil
}

// endpoint 交由 URL 型別組裝認證、IPv6 與庫名，使特殊字元保留原意。
func (c sqlConnection) endpoint(password string) *url.URL {
	return &url.URL{Scheme: c.Driver, User: url.UserPassword(c.Username, password),
		Host: net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), Path: "/" + c.Database}
}

// ValidateConfig 在新增或更新時驗證連線欄位及引用語法，此階段不讀環境變數或連接外部服務。
func ValidateConfig(kind string, cfg map[string]any, ref *string) error {
	if bad := FindSecretKeys(cfg); len(bad) > 0 {
		return Errorf("config 中不能包含憑據明文（%s），請改用憑據引用 password_ref 或 credential_ref", strings.Join(bad, ", "))
	}
	if err := ValidateRef(ref); err != nil {
		return err
	}
	switch kind {
	case "sql":
		_, err := readSQLConnection(cfg, ref)
		return err
	case "openapi":
		if _, exists := cfg["password_ref"]; exists {
			return Errorf("OpenAPI 認證請使用 headers 或 credential_ref")
		}
		spec, _ := cfg["spec"].(map[string]any)
		endpoints, manual := cfg["endpoints"]
		if manual {
			if _, err := manualSpec(endpoints, cfg["base_url"], cfg["spec"] != nil || cfg["spec_url"] != nil); err != nil {
				return err
			}
		}
		_, err := readDocumentConfig(manual || len(spec) > 0, cfg["spec_url"], cfg["base_url"], cfg["headers"], cfg["auth"], ref != nil)
		return err
	default:
		return Errorf("不支持的數據源類型：%s", kind)
	}
}
