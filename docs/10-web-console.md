# 10 · 管理端（web/）

React 18 + TypeScript + Vite + Ant Design 5。只通過同源的 `/api/v1` 訪問後端，因此後端從 Python 遷移到 Go（見 [09](09-go-core-python-engine.md)）時前端無需改動。

## 頁面

| 路徑 | 頁面 | 功能 | 權限 |
|------|------|------|------|
| `/` | 概覽 | 業務域、術語（已發布 / 待審 / 草稿）、待審建議、數據源、失效綁定的 KPI；數據源狀態卡片 | reader（建議數需 writer） |
| `/playground` | 語義調試 | 歸一化：原文高亮（已採納 / 需確認 / 未識別）、實體卡片（置信度、時間範圍、表 / API 綁定、備選）；混合檢索：各召回通道排名、得分及引擎停機時的降級提示 | reader |
| `/terms` | 術語與黑話 | 按業務域 / 主題域 / 類型 / 狀態 / 名稱過濾；詳情抽屜：生命週期操作、別名增加與審核、數據綁定；新建術語 | reader / writer / reviewer |
| `/domains` | 業務域 / 主題域 | 業務域卡片、主題域樹、在任意節點下新增子主題域、新建業務域 | writer / admin |
| `/datasources` | 數據源 | 數據源卡片：測試連接、預演、同步；詳情抽屜：數據集與字段（含 API 參數 / 響應字段）、同步記錄、健康檢查；新建 SQL / OpenAPI 數據源 | reader / writer / admin |
| `/import` | 映射導入 | 粘貼 YAML 清單，預演 / 導入，逐條展示新增、更新、未變、錯誤 | writer |
| `/suggestions` | 建議審核 | Agent 與用戶反饋提交的別名建議，採納 / 駁回 | reviewer |

## 設計規範落地

| 規範 | 實現 |
|------|------|
| 色彩 | `src/theme.ts` 唯一來源：淡藍白背景 `#f5f7fc`、藍紫主色 `#5b6cff`；淺紫 / 淡粉 / 淺青 / 淡青綠只用於品牌條與標記；成功 / 警告 / 風險三色色相分明 |
| 圓角 | `sm 6 / md 10 / lg 14 / xl 18`：標籤 / 輸入與按鈕 / 卡片與表格 / 彈窗 |
| 間距 | 頁面內距 24px，卡片間距 16px（`.page`、`.card-grid`） |
| 卡片欄數 | `.card-grid` 用 `repeat(auto-fit, minmax(260px, 1fr))`：寬版四欄、中版三欄、窄版兩欄、更窄一欄；卡片少時鋪滿整列 |
| 同列等高 | 網格默認 stretch，卡片 `height: 100%`，卡片內容區 flex 撐滿 |
| 控制項對齊 | 全局 `controlHeight: 34`，操作列 `.toolbar` 垂直居中 |
| 字體層級 | KPI 數值 30px / 700，標籤 13px 次要色，提示 12px 弱化色 |

## 運行

```bash
make up          # 包含 web 容器：http://localhost:8080（nginx 提供靜態資源並代理 /api、/docs）
```

```bash
make web-dev     # 熱更新開發：http://localhost:5173（node 容器內運行 Vite，代理到 gateway）
```

```bash
make web-check   # 類型檢查 + 生產構建
```

首次打開會提示設置 API Key（只保存在本瀏覽器 localStorage）。本地開發 Key 見 `deploy/docker-compose.yml` 的 `SEMNEXUS_API_KEYS`。

## 目錄

```
web/
├── Dockerfile / nginx.conf        # node:22-bookworm-slim 構建 → nginx:stable-alpine 運行
├── src/
│   ├── theme.ts / styles.css      # 設計令牌與佈局原語
│   ├── api/                       # client（鑑權、錯誤）、hooks（useQuery）、types
│   ├── components/                # 通用展示、業務域 / 主題域選擇、API Key 設置
│   └── pages/                     # 七個頁面
```

## 後續

- 術語編輯（目前只能新建與改狀態）、別名刪除、綁定的單條增刪。
- 按角色隱藏無權限的操作（目前由後端返回 403 提示）。
- 打包體積：Ant Design 全量引入約 1.2MB（gzip 380KB），可按路由拆分。
