package mcp

import (
	"context"
	"strings"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// queryList defines a bounded structured list while preserving the individual element schema.
func queryList(items *jsonschema.Schema, max int) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "array", Items: items, MaxItems: &max}
}

// registerMetricQuery exposes only model-level inputs and forwards the authenticated caller to the shared REST executor.
func (s *server) registerMetricQuery(srv *sdk.Server) {
	dim := func(extra map[string]*jsonschema.Schema, required ...string) *jsonschema.Schema {
		fields := map[string]*jsonschema.Schema{"role": prop("string", "同一操作有多個可用角色時，指定角色代碼"), "attr": prop("string", "該角色的屬性編碼")}
		for k, v := range extra {
			fields[k] = v
		}
		schema := object(fields, append([]string{"attr"}, required...)...)
		schema.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
		return schema
	}
	schema := object(map[string]*jsonschema.Schema{
		"model": prop("string", "多個模型可查此指標時，指定模型的 domain:code 或字串 ID"), "metric": prop("string", "模型成員的指標編碼或字串 ID"),
		"release": prop("string", "domain@tag，預設使用模型域的啟用發布"), "dimensions": queryList(dim(nil), 8),
		"dimension_values": queryList(prop("string", "已發布的維度值編碼"), 32),
		"qualifiers":       queryList(prop("string", "已發布的限定條件編碼"), 32),
		"filters":          queryList(dim(map[string]*jsonschema.Schema{"op": enumOf(prop("string", "比較方式"), domain.ConditionOps...), "values": queryList(&jsonschema.Schema{}, 100)}, "op"), 32),
		"time_range":       object(map[string]*jsonschema.Schema{"start": prop("string", "包含的起日 YYYY-MM-DD"), "end": prop("string", "包含的迄日 YYYY-MM-DD")}, "start", "end"),
		"order_by":         queryList(dim(map[string]*jsonschema.Schema{"desc": prop("boolean", "降序")}), 8),
		"parameters":       prop("object", "依規則編碼提供參數覆寫"), "limit": intRange(prop("integer", "最多回傳幾組，預設 100"), 1, 500),
	}, "metric")
	schema.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
	schema.Properties["time_range"].AdditionalProperties = schema.AdditionalProperties
	schema.Properties["dimensions"].Description = "依指定順序分組的模型角色屬性"
	schema.Properties["dimension_values"].Description = "依發布的維度值映射過濾資料"
	schema.Properties["qualifiers"].Description = "套用在各度量上的發布限定條件"
	schema.Properties["filters"].Description = "以 AND 結合的角色維度條件"
	schema.Properties["time_range"].Description = "套用在已發布時間錨點上的日期範圍，包含起訖日"
	schema.Properties["order_by"].Description = "已投影且獲授權排序的角色維度"
	addTool(srv, &sdk.Tool{Name: "query_metric", Description: "依已發布分析模型執行指標，返回分組結果、計算口徑、發布標籤、資料源與基準比對證據。模型與角色唯一時自動選用，多個選項時返回名稱。", Annotations: writeSafe, InputSchema: schema}, func(ctx context.Context, in domain.QuerySpec) (any, error) {
		if in.Release == "" && s.cfg.DefaultRelease != "" {
			in.Release = s.cfg.DefaultRelease
		}
		if !strings.Contains(in.Model, ":") && in.Model != "" && in.Model[0] >= 'a' && in.Model[0] <= 'z' && s.cfg.DefaultDomain != "" {
			in.Model = s.cfg.DefaultDomain + ":" + in.Model
		}
		if in.Model == "" && !strings.Contains(in.Metric, ":") && in.Metric != "" && in.Metric[0] >= 'a' && in.Metric[0] <= 'z' && s.cfg.DefaultDomain != "" && (in.Release == "" || in.Release == "current") {
			in.Release = s.cfg.DefaultDomain + "@current"
		}
		out, err := s.client.do(ctx, "POST", "/metrics:query", nil, in)
		if err != nil {
			return nil, s.toolError(err)
		}
		return out, nil
	})
}
