// Package config 從環境變量讀取 Go 核心的配置。變量名與 Python 核心共用（SEMNEXUS_ 前綴），
// 遷移期間兩個實現可以使用同一份部署配置。
package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// KeyInfo 是一個 API Key 對應的角色與名稱。
type KeyInfo struct {
	Role string
	Name string
}

// Config 是 Go 核心的運行配置。
type Config struct {
	Addr          string             // HTTP 監聽地址
	DatabaseURL   string             // PostgreSQL 連接串
	APIKeys       map[string]KeyInfo // API Key → 角色 / 名稱
	EngineAddr    string             // 智能語義引擎 gRPC 地址
	EngineTimeout time.Duration      // 引擎調用超時
}

// Load 讀取環境變量並填充默認值。
func Load() Config {
	timeout, err := strconv.ParseFloat(env("SEMNEXUS_ENGINE_TIMEOUT", "10"), 64)
	if err != nil || timeout <= 0 {
		timeout = 10
	}
	return Config{
		Addr:          env("SEMNEXUS_CORE_ADDR", ":8080"),
		DatabaseURL:   NormalizeDatabaseURL(env("SEMNEXUS_DATABASE_URL", "postgres://semnexus:semnexus@localhost:5432/semnexus")),
		APIKeys:       ParseAPIKeys(env("SEMNEXUS_API_KEYS", "dev-admin-key:admin:dev-admin")),
		EngineAddr:    env("SEMNEXUS_ENGINE_ADDR", "localhost:50051"),
		EngineTimeout: time.Duration(timeout * float64(time.Second)),
	}
}

// env 讀取環境變量，未設置或為空時返回默認值。
func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// NormalizeDatabaseURL 把 SQLAlchemy 風格的 postgresql+psycopg:// 轉成 pgx 可用的 postgres://，
// 這樣 Go 與 Python 可以共用同一個 SEMNEXUS_DATABASE_URL。
func NormalizeDatabaseURL(url string) string {
	for _, prefix := range []string{"postgresql+psycopg://", "postgresql+psycopg2://", "postgresql+asyncpg://"} {
		if strings.HasPrefix(url, prefix) {
			return "postgres://" + strings.TrimPrefix(url, prefix)
		}
	}
	return url
}

// ParseAPIKeys 解析 "key:role[:name],..."，格式與 Python 核心完全一致：
// role 缺省為 reader，name 缺省為 key-<前 4 位>。
func ParseAPIKeys(spec string) map[string]KeyInfo {
	out := map[string]KeyInfo{}
	for _, item := range strings.Split(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		parts := strings.Split(item, ":")
		key := parts[0]
		info := KeyInfo{Role: "reader", Name: "key-" + key[:min(4, len(key))]}
		if len(parts) > 1 {
			info.Role = parts[1]
		}
		if len(parts) > 2 {
			info.Name = parts[2]
		}
		out[key] = info
	}
	return out
}
