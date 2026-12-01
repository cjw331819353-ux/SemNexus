package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// CanonicalHash 對快照內容的排序鍵 JSON 計算 SHA-256。保留陣列順序與大整數，略過系統版本與稽核時間。
func CanonicalHash(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return "", err
	}
	omitSnapshotMetadata(value)
	raw, err = json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// omitSnapshotMetadata 遞迴處理系統物件，業務自訂資料中的同名鍵仍屬於內容。
func omitSnapshotMetadata(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			switch k {
			case "version", "created_at", "updated_at", "approved_at", "produced_at", "verified_at":
				delete(x, k)
			case "extra", "scope", "props", "condition", "inclusion", "exclusion", "value_domain", "result":
			default:
				omitSnapshotMetadata(child)
			}
		}
	case []any:
		for _, child := range x {
			omitSnapshotMetadata(child)
		}
	}
}
