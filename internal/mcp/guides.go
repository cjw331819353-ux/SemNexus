package mcp

import (
	"embed"
	"fmt"
	"strings"
)

// 用法指南 —— 「怎麼調用、怎麼用、怎麼傳參」的唯一事實來源（薄 Skills + 厚 MCP）。
//
// Skill 只告訴下游 Agent「有 SemNexus、先調 get_usage_guide」，其餘工作流、參數約定、
// 結果處理規則都在 guides/*.md 中維護，並通過四個渠道暴露：
//   - MCP server instructions（初始化時下發的摘要）
//   - 工具 get_usage_guide(topic)
//   - 資源 semnexus://guide/{topic}
//   - prompts（各工作流模板）
//
// 修改用法時只改 guides/*.md；guides_test.go 會校驗其中引用的工具名都真實存在。

// GuideVersion 指南版本，隨內容更新。
const GuideVersion = "2026-12-01"

//go:embed guides/*.md
var guideFiles embed.FS

// Guide 是一個主題的指南。
type Guide struct {
	Topic   string
	Title   string
	Summary string
	Body    string
	Related []string
}

// guideMeta 指南的元數據；順序即 available_topics 與 Topics 的順序。
var guideMeta = []Guide{
	{Topic: "overview", Title: "SemNexus 使用總覽", Summary: "是什麼、必須遵守的規則、工具地圖",
		Related: []string{"normalize", "sql", "api", "lookup", "metamodel", "curation", "parameters"}},
	{Topic: "normalize", Title: "業務問題歸一化", Summary: "黑話 / 口語 → 標準術語 → 字段 / 時間範圍",
		Related: []string{"sql", "api", "parameters"}},
	{Topic: "sql", Title: "查數與寫 SQL", Summary: "只用平台登記的綁定組裝 SQL",
		Related: []string{"normalize", "api", "parameters"}},
	{Topic: "api", Title: "通過 API 查數", Summary: "用 API 綁定組裝接口調用、讀取響應字段",
		Related: []string{"normalize", "sql", "parameters"}},
	{Topic: "lookup", Title: "解釋術語", Summary: "XX 是什麼意思 / 口徑是什麼", Related: []string{"parameters"}},
	{Topic: "metamodel", Title: "解讀指標與實體模型", Summary: "計算依賴、可用維度、關聯鍵與固定發布", Related: []string{"sql", "lookup"}},
	{Topic: "curation", Title: "詞庫整理", Summary: "從文檔挖掘黑話、去重、提交建議", Related: []string{"lookup"}},
	{Topic: "parameters", Title: "參數約定與錯誤處理", Summary: "所有參數的取值、得分含義、錯誤碼"},
}

// Guides 按主題索引的指南（含正文），Topics 為有序主題列表。
var (
	Guides = map[string]Guide{}
	Topics []string
)

// init 從嵌入的 Markdown 文件加載正文；缺文件屬於構建錯誤，直接 panic。
func init() {
	for _, g := range guideMeta {
		body, err := guideFiles.ReadFile("guides/" + g.Topic + ".md")
		if err != nil {
			panic(fmt.Sprintf("缺少指南 guides/%s.md", g.Topic))
		}
		g.Body = string(body)
		Guides[g.Topic] = g
		Topics = append(Topics, g.Topic)
	}
}

// ServerInstructions 是初始化時下發給客戶端的摘要。
const ServerInstructions = "SemNexus：企業業務黑話 / 口語 → 標準術語 → 數據字段的語義服務。\n" +
	"首次使用或不確定怎麼調用時，先調用 get_usage_guide（默認 overview），按任務再讀 " +
	"normalize / sql / api / lookup / metamodel / curation / parameters 指南。\n" +
	"核心規則：業務口語先 normalize_text；needs_confirmation 必須問用戶；unmatched 不臆測；" +
	"寫 SQL / 調 API 只用返回的綁定；suggest_alias 需審核才生效。"

// RenderGuide 渲染一個主題：標題 + 正文 + 相關指南。
func RenderGuide(topic string) string {
	g := Guides[topic]
	tail := ""
	if len(g.Related) > 0 {
		names := make([]string, len(g.Related))
		for i, t := range g.Related {
			names[i] = "`" + t + "`"
		}
		tail = "\n\n---\n相關指南：" + strings.Join(names, "、")
	}
	return "# " + g.Title + "\n\n" + strings.TrimRight(g.Body, " \t\r\n") + tail + "\n"
}
