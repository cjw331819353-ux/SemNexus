package domain

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// 簡化建模的純推導規則（docs/14 §4）。這裡只依物理元數據與名稱推測，不讀數據庫；
// 需要抽樣佐證的部分（主鍵唯一性、關係基數）由 app 層呼叫連接器後再決定。

// 推導來源與信心等級：metadata 來自同步到的約束或類型；heuristic 來自命名慣例；profile 來自抽樣統計。
const (
	SourceMetadata  = "metadata"
	SourceHeuristic = "heuristic"
	SourceProfile   = "profile"

	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// ColumnMeta 是推導所需的物理欄位描述，取自 dataset_field。
type ColumnMeta struct {
	Name       string `json:"name"`
	Physical   string `json:"physical_type"`
	PrimaryKey bool   `json:"primary_key"`
	Nullable   bool   `json:"nullable"`
	Comment    string `json:"comment,omitempty"`
}

// TypeGuess 是物理類型映射到元模型 data_type 的結果。
type TypeGuess struct {
	DataType   string `json:"data_type"`
	Confidence string `json:"confidence"`
}

var (
	reTypeArgs   = regexp.MustCompile(`\(([^)]*)\)`)
	reIdentifier = regexp.MustCompile(`[^a-z0-9]+`)
)

// LogicalType 把 MySQL / StarRocks / Oracle 的物理類型映射為元模型的 data_type。
// 實作邏輯：先取出括號參數（精度、小數位），去掉 UNSIGNED 等修飾後按基礎類型名稱分組。
// NUMBER(p) 或 NUMBER(p,0) 視為整數，帶非零小數位或無精度的 NUMBER 視為小數；
// 無括號的 DATE 在 MySQL / StarRocks 是純日期，Oracle 需改用 LogicalTypeFor。無法識別時返回 string 並標記低信心。
func LogicalType(physical string) TypeGuess {
	raw := strings.ToUpper(strings.TrimSpace(physical))
	args := ""
	if m := reTypeArgs.FindStringSubmatch(raw); m != nil {
		args = strings.TrimSpace(m[1])
	}
	base := strings.TrimSpace(reTypeArgs.ReplaceAllString(raw, ""))
	if !strings.HasPrefix(base, "TIMESTAMP") && !strings.HasPrefix(base, "DOUBLE") {
		if i := strings.IndexByte(base, ' '); i > 0 {
			base = base[:i] // 去掉 UNSIGNED、ZEROFILL、CHARACTER SET 等修飾
		}
	}
	high := func(t string) TypeGuess { return TypeGuess{t, ConfidenceHigh} }
	switch {
	case base == "TINYINT" && args == "1", base == "BOOLEAN", base == "BOOL", base == "BIT" && (args == "" || args == "1"):
		return high("boolean")
	case slices.Contains([]string{"TINYINT", "SMALLINT", "MEDIUMINT", "INT", "INTEGER", "BIGINT", "LARGEINT", "SERIAL"}, base):
		return high("integer")
	case base == "NUMBER":
		parts := strings.Split(args, ",")
		if args != "" && (len(parts) == 1 || strings.TrimSpace(parts[1]) == "0") {
			return high("integer")
		}
		return high("decimal")
	case slices.Contains([]string{"DECIMAL", "DECIMALV2", "DECIMALV3", "DEC", "NUMERIC", "FLOAT", "DOUBLE", "DOUBLE PRECISION", "REAL", "BINARY_FLOAT", "BINARY_DOUBLE"}, base):
		return high("decimal")
	case base == "DATE", base == "DATEV2":
		return high("date")
	case base == "DATETIME", base == "DATETIMEV2", strings.HasPrefix(base, "TIMESTAMP"):
		return high("datetime")
	case slices.Contains([]string{"CHAR", "VARCHAR", "VARCHAR2", "NVARCHAR2", "NCHAR", "STRING", "TEXT", "TINYTEXT", "MEDIUMTEXT", "LONGTEXT", "CLOB", "NCLOB", "JSON", "ENUM", "SET"}, base):
		return high("string")
	}
	return TypeGuess{"string", ConfidenceLow}
}

// LogicalTypeFor 按數據源方言修正 LogicalType：dialect 為 oracle 時 DATE 含時分秒，映射為 datetime；
// dialect 為 openapi 時按 JSON Schema 類型與 format（string(date)、string(date-time) 等）映射。
// 其他方言（mysql、starrocks 或空字串）直接使用 LogicalType。
func LogicalTypeFor(dialect, physical string) TypeGuess {
	raw := strings.ToUpper(strings.TrimSpace(physical))
	switch dialect {
	case "oracle":
		if raw == "DATE" {
			return TypeGuess{"datetime", ConfidenceHigh}
		}
	case "openapi":
		args := ""
		if m := reTypeArgs.FindStringSubmatch(raw); m != nil {
			args = strings.ToLower(strings.TrimSpace(m[1]))
		}
		switch base := strings.TrimSpace(reTypeArgs.ReplaceAllString(raw, "")); base {
		case "STRING":
			switch args {
			case "date":
				return TypeGuess{"date", ConfidenceHigh}
			case "date-time":
				return TypeGuess{"datetime", ConfidenceHigh}
			}
			return TypeGuess{"string", ConfidenceHigh}
		case "NUMBER":
			return TypeGuess{"decimal", ConfidenceHigh}
		case "INTEGER":
			return TypeGuess{"integer", ConfidenceHigh}
		case "BOOLEAN":
			return TypeGuess{"boolean", ConfidenceHigh}
		}
		return TypeGuess{"string", ConfidenceLow}
	}
	return LogicalType(physical)
}

// tablePrefixes / tableSuffixes 是數倉常見的分層前綴與後綴，推導業務名稱時去除。
var (
	tablePrefixes = []string{"v_", "vw_", "ods_", "dwd_", "dws_", "dwm_", "ads_", "dim_", "fact_", "fct_", "tb_", "t_"}
	tableSuffixes = []string{"_view", "_vw", "_detail", "_di", "_df", "_hi", "_info", "_tab", "_table"}
)

// TableStem 把表名轉為推導用的業務詞根：去掉 schema、統一小寫、剝除一層分層前綴與常見後綴。
// 例如 dw.dim_customer → customer、v_order_detail → order。
func TableStem(table string) string {
	t := strings.ToLower(table)
	if i := strings.LastIndexByte(t, '.'); i >= 0 {
		t = t[i+1:]
	}
	for _, p := range tablePrefixes {
		if strings.HasPrefix(t, p) && len(t) > len(p) {
			t = t[len(p):]
			break
		}
	}
	for _, s := range tableSuffixes {
		if strings.HasSuffix(t, s) && len(t) > len(s) {
			t = t[:len(t)-len(s)]
			break
		}
	}
	return t
}

// Candidate 是一個帶理由的推導候選，按 Score 由高到低排列。
type Candidate struct {
	Columns    []string `json:"columns"`
	Source     string   `json:"source"`
	Confidence string   `json:"confidence"`
	Score      float64  `json:"score"`
	Reason     string   `json:"reason"`
}

// KeyCandidates 依同步到的主鍵約束或命名慣例列出主鍵候選。
// 實作邏輯：有主鍵約束時直接採用（可為複合鍵，高信心，不再列其他候選）；
// 否則依名稱匹配 id、<詞根>_id、<詞根首段>_id、<詞根>_key、<詞根>_no / _code 給出中信心候選，
// 這些候選須再經抽樣確認唯一性；完全沒有匹配時返回空列表，由使用者選擇。
func KeyCandidates(table string, cols []ColumnMeta) []Candidate {
	var pk []string
	for _, c := range cols {
		if c.PrimaryKey {
			pk = append(pk, c.Name)
		}
	}
	if len(pk) > 0 {
		return []Candidate{{Columns: pk, Source: SourceMetadata, Confidence: ConfidenceHigh, Score: 1, Reason: "主鍵約束"}}
	}
	stem := TableStem(table)
	head := stem
	if i := strings.IndexByte(stem, '_'); i > 0 {
		head = stem[:i]
	}
	names := []struct {
		name   string
		score  float64
		reason string
	}{
		{"id", 0.8, "欄位名為 id"},
		{stem + "_id", 0.75, "欄位名為 <表詞根>_id"},
		{head + "_id", 0.7, "欄位名為 <表詞根首段>_id"},
		{stem + "_key", 0.65, "欄位名為 <表詞根>_key"},
		{head + "_key", 0.6, "欄位名為 <表詞根首段>_key"},
		{stem + "_no", 0.55, "欄位名為 <表詞根>_no"},
		{stem + "_code", 0.5, "欄位名為 <表詞根>_code"},
	}
	var out []Candidate
	seen := map[string]bool{}
	for _, n := range names {
		for _, c := range cols {
			lower := strings.ToLower(c.Name)
			if lower == n.name && !seen[lower] {
				seen[lower] = true
				out = append(out, Candidate{Columns: []string{c.Name}, Source: SourceHeuristic, Confidence: ConfidenceMedium, Score: n.score, Reason: n.reason})
			}
		}
	}
	return out
}

// timeHints 是事件時間欄位的命名提示，越靠前越可能是業務事件時間；審計欄位排在最後。
var timeHints = []string{"pay_time", "paid_at", "pay_date", "pay_day", "order_time", "ordered_at", "order_date", "trade_time",
	"biz_date", "business_date", "event_time", "occur_time", "dt", "ds", "stat_date", "snapshot_date", "day", "date",
	"created_at", "create_time", "gmt_create", "updated_at", "update_time", "gmt_modified"}

// auditTimeColumns 是記錄時間而非業務時間的欄位，即使只有它也只給低信心。
var auditTimeColumns = []string{"created_at", "create_time", "gmt_create", "updated_at", "update_time", "gmt_modified", "etl_time", "load_time"}

// TimeCandidates 列出可作為時間錨點的 date / datetime 欄位。
// 實作邏輯：只有一個非審計時間欄位時給高信心；多個時按命名提示排序並給中信心，
// 由使用者在第一次為該對象建立指標時選擇；審計欄位（created_at 等）一律低信心。
func TimeCandidates(dialect string, cols []ColumnMeta) []Candidate {
	var out []Candidate
	for _, c := range cols {
		t := LogicalTypeFor(dialect, c.Physical).DataType
		if t != "date" && t != "datetime" {
			continue
		}
		lower := strings.ToLower(c.Name)
		score := 0.3
		reason := "日期或時間類型"
		if i := slices.Index(timeHints, lower); i >= 0 {
			score = 0.9 - float64(i)*0.02
			reason = "命名符合業務時間慣例"
		} else if strings.HasSuffix(lower, "_time") || strings.HasSuffix(lower, "_date") || strings.HasSuffix(lower, "_day") || strings.HasSuffix(lower, "_at") {
			score = 0.5
			reason = "命名以 _time / _date / _day / _at 結尾"
		}
		conf := ConfidenceMedium
		if slices.Contains(auditTimeColumns, lower) {
			score = 0.1
			conf = ConfidenceLow
			reason = "審計時間欄位，通常不是業務事件時間"
		}
		out = append(out, Candidate{Columns: []string{c.Name}, Source: SourceHeuristic, Confidence: conf, Score: score, Reason: reason})
	}
	slices.SortStableFunc(out, func(a, b Candidate) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	business := 0
	for _, c := range out {
		if c.Confidence != ConfidenceLow {
			business++
		}
	}
	if business == 1 {
		out[0].Confidence = ConfidenceHigh
	}
	return out
}

// snapshotHints 是快照類表名的提示詞。
var snapshotHints = []string{"snapshot", "inventory", "stock", "balance", "position"}

// EntityShape 是業務對象的種類與時間模式推導結果。
type EntityShape struct {
	EntityKind   string `json:"entity_kind"`
	TemporalMode string `json:"temporal_mode"`
	Confidence   string `json:"confidence"`
	Reason       string `json:"reason"`
}

// GuessEntityShape 依欄位組成推導實體種類與時間模式（docs/14 §4.3）。
// 實作邏輯：沒有業務時間欄位 → master / static；表名含快照提示且有日期 → snapshot（需確認）；
// 有時間欄位且有非鍵的數值欄位 → transaction / event；只有時間沒有數值 → event / event。
func GuessEntityShape(dialect, table string, cols []ColumnMeta, keys []string) EntityShape {
	times := TimeCandidates(dialect, cols)
	hasBusinessTime := false
	for _, c := range times {
		if c.Confidence != ConfidenceLow {
			hasBusinessTime = true
		}
	}
	if !hasBusinessTime {
		return EntityShape{"master", "static", ConfidenceMedium, "沒有業務時間欄位"}
	}
	stem := TableStem(table)
	for _, h := range snapshotHints {
		if strings.Contains(stem, h) {
			return EntityShape{"snapshot", "snapshot", ConfidenceLow, "表名含快照提示詞，請確認是否為期末快照"}
		}
	}
	for _, c := range cols {
		if slices.Contains(keys, c.Name) || IsKeyLikeName(c.Name) {
			continue
		}
		if t := LogicalTypeFor(dialect, c.Physical).DataType; t == "integer" || t == "decimal" {
			return EntityShape{"transaction", "event", ConfidenceMedium, "有業務時間欄位與數值欄位"}
		}
	}
	return EntityShape{"event", "event", ConfidenceMedium, "有業務時間欄位但沒有數值欄位"}
}

// IsKeyLikeName 判斷欄位名是否像鍵（id、*_id、*_key、*_no、*_code），這類欄位不是度量。
func IsKeyLikeName(name string) bool {
	n := strings.ToLower(name)
	return n == "id" || strings.HasSuffix(n, "_id") || strings.HasSuffix(n, "_key") || strings.HasSuffix(n, "_no") || strings.HasSuffix(n, "_code")
}

// EntityMeta 是關係推導中一個業務對象的物理輪廓。
type EntityMeta struct {
	ID      int64        `json:"id"`
	Code    string       `json:"code"`
	Name    string       `json:"name"`
	Aliases []string     `json:"aliases,omitempty"`
	Dataset int64        `json:"dataset"`
	Source  string       `json:"source"`
	Table   string       `json:"table"`
	Columns []ColumnMeta `json:"-"`
	Key     []string     `json:"key"` // 物理主鍵欄位，按主鍵屬性順序
}

// RelationCandidate 是 from 對象的一個欄位指向 to 對象主鍵的候選關係。
type RelationCandidate struct {
	FromEntity int64    `json:"from_entity"`
	FromColumn string   `json:"from_column"`
	ToEntity   int64    `json:"to_entity"`
	ToColumn   string   `json:"to_column"`
	Name       string   `json:"name"`
	Score      float64  `json:"score"`
	Reasons    []string `json:"reasons"`
}

// RelationName 由外鍵欄位名推導關係名：去掉 _id / _key / _no / _code 後綴並轉為合法編碼。
func RelationName(column string) string {
	n := strings.ToLower(column)
	for _, s := range []string{"_id", "_key", "_no", "_code"} {
		if strings.HasSuffix(n, s) && len(n) > len(s) {
			n = n[:len(n)-len(s)]
			break
		}
	}
	n = strings.Trim(reIdentifier.ReplaceAllString(n, "_"), "_")
	if n == "" || (n[0] >= '0' && n[0] <= '9') {
		n = "rel_" + n
	}
	return n
}

// typesCompatible 判斷兩個欄位的邏輯類型能否作為關聯鍵：相同，或同為整數 / 字串的寬窄差異。
func typesCompatible(dialectA, a, dialectB, b string) bool {
	return LogicalTypeFor(dialectA, a).DataType == LogicalTypeFor(dialectB, b).DataType
}

// RelationCandidates 以命名規則找出 from 對象指向其他對象主鍵的候選（docs/14 §4.4）。
// 實作邏輯：只考慮單欄主鍵的目標對象；from 的欄位須與目標主鍵類型相同，且名稱符合下列之一：
// <目標編碼>_<主鍵>、<目標表詞根>_id、與目標主鍵同名（主鍵不叫 id 時）、欄位註解出現目標名稱或別名。
// 欄位本身是 from 的主鍵且目標也用同名主鍵時視為一對一擴充表，仍列出但降低分數。
// 只給候選，不決定基數；基數由 app 層抽樣後判定。
func RelationCandidates(dialect string, from EntityMeta, targets []EntityMeta) []RelationCandidate {
	var out []RelationCandidate
	for _, to := range targets {
		if to.ID == from.ID || len(to.Key) != 1 {
			continue
		}
		key := to.Key[0]
		var keyType string
		for _, c := range to.Columns {
			if c.Name == key {
				keyType = c.Physical
			}
		}
		code := strings.ToLower(to.Code)
		if i := strings.LastIndexByte(code, '.'); i >= 0 {
			code = code[i+1:]
		}
		stem := TableStem(to.Table)
		keyLower := strings.ToLower(key)
		for _, c := range from.Columns {
			lower := strings.ToLower(c.Name)
			var reasons []string
			score := 0.0
			if lower == code+"_"+keyLower || (keyLower == "id" && lower == code+"_id") {
				reasons = append(reasons, "欄位名為 <對象編碼>_"+keyLower)
				score = max(score, 0.9)
			}
			if lower == stem+"_id" || lower == stem+"_"+keyLower {
				reasons = append(reasons, "欄位名為 <目標表詞根>_id")
				score = max(score, 0.85)
			}
			if keyLower != "id" && lower == keyLower {
				reasons = append(reasons, "與目標主鍵同名")
				score = max(score, 0.8)
			}
			if c.Comment != "" {
				for _, n := range append([]string{to.Name}, to.Aliases...) {
					if n != "" && strings.Contains(c.Comment, n) && IsKeyLikeName(c.Name) {
						reasons = append(reasons, "欄位註解提到「"+n+"」")
						score = max(score, 0.6)
						break
					}
				}
			}
			if score == 0 || !typesCompatible(dialect, c.Physical, dialect, keyType) {
				continue
			}
			if slices.Equal(from.Key, []string{c.Name}) {
				score -= 0.3
				reasons = append(reasons, "該欄位也是本對象主鍵，可能是一對一擴充")
			}
			out = append(out, RelationCandidate{FromEntity: from.ID, FromColumn: c.Name, ToEntity: to.ID, ToColumn: key,
				Name: RelationName(c.Name), Score: score, Reasons: reasons})
		}
	}
	slices.SortStableFunc(out, func(a, b RelationCandidate) int {
		if a.Score != b.Score {
			if a.Score > b.Score {
				return -1
			}
			return 1
		}
		return strings.Compare(a.FromColumn, b.FromColumn)
	})
	return out
}

// ValueCode 把維度原值轉成可作為術語編碼一部分的安全形式（小寫、非字母數字轉底線）；
// 結果為空或全為非 ASCII 字元時以序號代替，供 S3 生成維度值時使用。
func ValueCode(raw string, ordinal int) string {
	c := strings.Trim(reIdentifier.ReplaceAllString(strings.ToLower(raw), "_"), "_")
	if c == "" {
		return "v" + strconv.Itoa(ordinal)
	}
	if c[0] >= '0' && c[0] <= '9' {
		c = "v" + c
	}
	return c
}
