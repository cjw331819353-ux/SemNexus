// Package config 從環境變量讀取 Go 核心的配置。變量名與 Python 核心共用（SEMNEXUS_ 前綴），
// 遷移期間兩個實現可以使用同一份部署配置。
package config

import (
	"math"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Alpine 映像也可解析配置的 IANA 時區。
)

// KeyInfo 是一個 API Key 對應的角色與名稱。
type KeyInfo struct {
	Role string
	Name string
}

// Search 是查詢端與索引端共用的檢索配置。
type Search struct {
	CommonDomain                                      string
	Timezone                                          *time.Location
	RRFK, PerChannelK                                 int
	WeightDict, WeightBM25, WeightVector, CommonBoost float64
	IterativeScan                                     bool
}

// Config 是 Go 核心的運行配置。
type Config struct {
	Addr          string             // HTTP 監聽地址
	DatabaseURL   string             // pgx 連線字串，省略的參數由 PostgreSQL 環境變數提供
	InternalToken string             // 引擎讀取內部詞典快照的共享憑據
	APIKeys       map[string]KeyInfo // API Key → 角色 / 名稱
	EngineAddr    string             // 智能語義引擎 gRPC 地址
	EngineTimeout time.Duration      // 引擎調用超時
	Search        Search
	EmbeddingDim  int
	IndexSync     bool
}

// Load 讀取環境變量並填充默認值。
func Load() Config {
	timeout, err := strconv.ParseFloat(env("SEMNEXUS_ENGINE_TIMEOUT", "10"), 64)
	if err != nil || timeout <= 0 {
		timeout = 10
	}
	zone, err := time.LoadLocation(env("SEMNEXUS_TIMEZONE", "Asia/Shanghai"))
	if err != nil {
		panic("無效的 SEMNEXUS_TIMEZONE: " + err.Error())
	}
	return Config{
		Search: Search{
			CommonDomain: env("SEMNEXUS_COMMON_DOMAIN_CODE", "common"), Timezone: zone,
			RRFK: intSetting("SEMNEXUS_RRF_K", 60), PerChannelK: intSetting("SEMNEXUS_PER_CHANNEL_K", 50),
			WeightDict: weight("SEMNEXUS_WEIGHT_DICT", 1.5), WeightBM25: weight("SEMNEXUS_WEIGHT_BM25", 1),
			WeightVector: weight("SEMNEXUS_WEIGHT_VECTOR", 1), CommonBoost: weight("SEMNEXUS_COMMON_DOMAIN_BOOST", .9),
			IterativeScan: boolSetting("SEMNEXUS_VECTOR_ITERATIVE_SCAN", true),
		},
		EmbeddingDim: intSetting("SEMNEXUS_EMBEDDING_DIM", 1024), IndexSync: boolSetting("SEMNEXUS_INDEX_SYNC", true),
		InternalToken: os.Getenv("SEMNEXUS_INTERNAL_TOKEN"),
		Addr:          env("SEMNEXUS_CORE_ADDR", ":8080"),
		DatabaseURL:   databaseDSN(),
		APIKeys:       ParseAPIKeys(os.Getenv("SEMNEXUS_API_KEYS")),
		EngineAddr:    env("SEMNEXUS_ENGINE_ADDR", "localhost:50051"),
		EngineTimeout: time.Duration(timeout * float64(time.Second)),
	}
}

// databaseDSN 優先採用完整連線字串。分項設定交由 pgx 直接讀取 PG* 環境變數，
// 保留密碼與庫名的原始字元，只為未設定的欄位補上專案的本機預設值。pgx 預設埠為 5432。
func databaseDSN() string {
	if dsn := env("SEMNEXUS_DATABASE_URL", ""); dsn != "" {
		return NormalizeDatabaseURL(dsn)
	}
	var defaults []string
	for _, option := range []struct{ key, fallback string }{
		{"PGHOST", "host=localhost"},
		{"PGUSER", "user=semnexus"},
		{"PGPASSWORD", "password=semnexus"},
		{"PGDATABASE", "dbname=semnexus"},
	} {
		if os.Getenv(option.key) == "" {
			defaults = append(defaults, option.fallback)
		}
	}
	return strings.Join(defaults, " ")
}

// intSetting 讀取正整數設定，缺省或無效時採用預設值。
func intSetting(key string, fallback int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

// weight 支援用零關閉通道的權重，拒絕負數或非有限值。
func weight(key string, fallback float64) float64 {
	v, err := strconv.ParseFloat(os.Getenv(key), 64)
	if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return fallback
	}
	return v
}

// boolSetting 與 Python 服務共用 true/false 和常見開關值。
func boolSetting(key string, fallback bool) bool {
	switch strings.ToLower(env(key, "")) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return fallback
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
