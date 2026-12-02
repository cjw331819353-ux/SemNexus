package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Version 是 MCP Server 的版本號（initialize 時上報）。
const Version = "0.3.0"

// server 持有配置與 REST 客戶端，供各工具 / 資源使用。
type server struct {
	cfg    Config
	client *Client
}

// NewServer 構造完整的 SemNexus MCP Server：13 個工具、3 類資源、6 個 prompts 與 server instructions。
// httpClient 為 nil 時使用默認客戶端；測試可注入指向假後端的客戶端。
func NewServer(cfg Config, httpClient *http.Client) *sdk.Server {
	s := &server{cfg: cfg, client: NewClient(cfg.BaseURL, cfg.APIKey, httpClient)}
	srv := sdk.NewServer(&sdk.Implementation{Name: "semnexus", Version: Version},
		&sdk.ServerOptions{Instructions: ServerInstructions, Capabilities: &sdk.ServerCapabilities{}})
	s.registerTools(srv)
	s.registerResources(srv)
	registerPrompts(srv)
	return srv
}

// ---------------- 資源 ----------------

// jsonContents 把值序列化為 application/json 資源內容。
func jsonContents(uri string, v any) (*sdk.ReadResourceResult, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: "application/json", Text: string(raw)}}}, nil
}

// registerResources 註冊指南、業務域樹與術語詳情三類資源。
func (s *server) registerResources(srv *sdk.Server) {
	srv.AddResourceTemplate(&sdk.ResourceTemplate{
		Name: "guide_resource", URITemplate: "semnexus://guide/{topic}", MIMEType: "text/markdown",
		Description: "SemNexus 使用指南（topic：" + strings.Join(Topics, " / ") + "）",
	}, func(_ context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		uri := req.Params.URI
		topic := strings.TrimPrefix(uri, "semnexus://guide/")
		if _, ok := Guides[topic]; !ok {
			return nil, fmt.Errorf("未知主題 %s，可選：%s", topic, strings.Join(Topics, ", "))
		}
		return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: RenderGuide(topic)}}}, nil
	})

	srv.AddResource(&sdk.Resource{
		Name: "domains_resource", URI: "semnexus://domains", MIMEType: "application/json", Description: "業務域 / 主題域樹",
	}, func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		r, err := s.client.ListDomains(ctx)
		if err != nil {
			return nil, s.toolError(err)
		}
		return jsonContents(req.Params.URI, shapeDomains(r))
	})

	srv.AddResourceTemplate(&sdk.ResourceTemplate{
		Name: "term_resource", URITemplate: "semnexus://terms/{term_id}", MIMEType: "application/json", Description: "術語詳情",
	}, func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		uri := req.Params.URI
		id, err := strconv.ParseInt(strings.TrimPrefix(uri, "semnexus://terms/"), 10, 64)
		if err != nil {
			return nil, sdk.ResourceNotFoundError(uri)
		}
		r, err := s.client.GetTerm(ctx, id, nil)
		if err != nil {
			return nil, s.toolError(err)
		}
		return jsonContents(uri, r)
	})
}

// ---------------- Prompts ----------------

// domainLine 提示中說明業務域的一行。
func domainLine(domain string) string {
	if domain != "" {
		return "業務域：" + domain
	}
	return "業務域：未指定（需要時先調用 list_domains 推斷或詢問用戶）"
}

// promptArg 構造 prompt 參數定義。
func promptArg(name, desc string, required bool) *sdk.PromptArgument {
	return &sdk.PromptArgument{Name: name, Description: desc, Required: required}
}

// addPrompt 註冊一個返回單條用戶消息的 prompt；必填參數缺失時返回錯誤。
func addPrompt(srv *sdk.Server, p *sdk.Prompt, build func(args map[string]string) string) {
	srv.AddPrompt(p, func(_ context.Context, req *sdk.GetPromptRequest) (*sdk.GetPromptResult, error) {
		args := req.Params.Arguments
		if args == nil {
			args = map[string]string{}
		}
		for _, a := range p.Arguments {
			if a.Required && args[a.Name] == "" {
				return nil, fmt.Errorf("缺少參數：%s", a.Name)
			}
		}
		return &sdk.GetPromptResult{Description: p.Description, Messages: []*sdk.PromptMessage{
			{Role: "user", Content: &sdk.TextContent{Text: build(args)}},
		}}, nil
	})
}

// registerPrompts 把 guides 中的工作流包裝成可直接使用的任務模板。
func registerPrompts(srv *sdk.Server) {
	addPrompt(srv, &sdk.Prompt{
		Name: "answer_business_question", Description: "回答含業務黑話的問題：先歸一化、處理歧義，再作答。",
		Arguments: []*sdk.PromptArgument{promptArg("question", "用戶問題", true), promptArg("domain", "業務域 code（可空）", false)},
	}, func(a map[string]string) string {
		return "用戶問題：" + a["question"] + "\n" + domainLine(a["domain"]) + "\n\n請嚴格按以下指南處理：\n\n" + RenderGuide("normalize")
	})

	addPrompt(srv, &sdk.Prompt{
		Name: "write_sql", Description: "依已發布的模型執行指標並取得數值、口徑與證據。",
		Arguments: []*sdk.PromptArgument{promptArg("question", "用戶需求", true), promptArg("domain", "業務域 code（可空）", false),
			promptArg("dataset", "目標數據集（可空）", false)},
	}, func(a map[string]string) string {
		ds := ""
		if a["dataset"] != "" {
			ds = "\n目標數據集：" + a["dataset"]
		}
		return "用戶需求：" + a["question"] + "\n" + domainLine(a["domain"]) + ds + "\n\n" +
			"第一步按此指南歸一化：\n\n" + RenderGuide("normalize") + "\n\n第二步選定模型及角色並調用 query_metric：\n\n" + RenderGuide("sql")
	})

	addPrompt(srv, &sdk.Prompt{
		Name: "query_via_api", Description: "通過 API 綁定回答業務數據問題（數據在接口而不是表裡時）。",
		Arguments: []*sdk.PromptArgument{promptArg("question", "用戶需求", true), promptArg("domain", "業務域 code（可空）", false)},
	}, func(a map[string]string) string {
		return "用戶需求：" + a["question"] + "\n" + domainLine(a["domain"]) + "\n\n" +
			"第一步按此指南歸一化：\n\n" + RenderGuide("normalize") + "\n\n第二步按此指南組裝接口調用：\n\n" + RenderGuide("api")
	})

	addPrompt(srv, &sdk.Prompt{
		Name: "explain_term", Description: "解釋某個業務詞語的含義與口徑。",
		Arguments: []*sdk.PromptArgument{promptArg("term", "要解釋的詞", true), promptArg("domain", "業務域 code（可空）", false)},
	}, func(a map[string]string) string {
		return "要解釋的詞：" + a["term"] + "\n" + domainLine(a["domain"]) + "\n\n" + RenderGuide("lookup")
	})

	addPrompt(srv, &sdk.Prompt{
		Name: "curate_glossary", Description: "從文檔中整理業務黑話並提交詞庫建議。",
		Arguments: []*sdk.PromptArgument{promptArg("source_description", "材料說明或全文", true), promptArg("domain", "業務域 code（可空）", false)},
	}, func(a map[string]string) string {
		return "材料：" + a["source_description"] + "\n" + domainLine(a["domain"]) + "\n\n" + RenderGuide("curation")
	})

	addPrompt(srv, &sdk.Prompt{
		Name: "clarify_ambiguity", Description: "生成向用戶澄清歧義術語的提問。candidates 為「名稱：定義」逐行列表。",
		Arguments: []*sdk.PromptArgument{promptArg("entity_text", "用戶原話中的片段", true), promptArg("candidates", "「名稱：定義」逐行列表", true)},
	}, func(a map[string]string) string {
		return "用戶提到的「" + a["entity_text"] + "」在詞庫中有多種含義：\n" + a["candidates"] + "\n" +
			"請用一句話向用戶確認指的是哪一個，列出選項（名稱 + 一句話定義），不要替用戶做決定。" +
			"用戶選定後調用 submit_feedback。"
	})
}
