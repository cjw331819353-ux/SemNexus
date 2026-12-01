# 10 · 管理端（web/）

React 18 + TypeScript + Vite + Ant Design 5。只通過同源的 `/api/v1` 訪問後端，因此後端從 Python 遷移到 Go（見 [09](09-go-core-python-engine.md)）時前端無需改動。

## 頁面

| 路徑 | 頁面 | 功能 | 權限 |
|------|------|------|------|
| `/login`、`/activate` | 登入、設定密碼 | 本地帳號登入、公司單一登入、兌換邀請及重設密碼 | 公開登入入口 |
| `/accounts` | 帳號管理 | 邀請本地帳號、重發密碼連結、調整角色與啟用狀態 | 管理員帳號 |
| `/` | 概覽 | 業務域、術語（已發布 / 待審 / 草稿）、待審建議、數據源、失效綁定的 KPI；數據源狀態卡片 | reader（建議數需 writer） |
| `/playground` | 語義調試 | 歸一化：原文高亮（已採納 / 需確認 / 未識別）、實體卡片（置信度、時間範圍、表 / API 綁定、備選）；混合檢索：各召回通道排名、得分及引擎停機時的降級提示 | reader |
| `/terms` | 術語與黑話 | 按業務域 / 主題域 / 類型 / 狀態 / 名稱過濾；新建與編輯結構化定義、修訂審核、下游影響、版本快照與差異、別名及數據綁定 | reader / writer / reviewer |
| `/models` | 實體模型 | 依域選擇實體，查看粒度、主鍵、屬性、關係圖與關聯鍵。即時模型可新增屬性、維護關係，指定發布可回看歷史模型。 | reader / writer |
| `/releases` | 語義發布 | 查看凍結術語、比較兩次發布、匯出 YAML、建立或退役發布 | reader / reviewer |
| `/domains` | 業務域 / 主題域 | 業務域卡片、主題域樹、在任意節點下新增子主題域、新建業務域 | writer / admin |
| `/datasources` | 數據源 | 配置 SQL 連線或多個 API 取數接口，填寫 HTTP 方法、路徑、參數、主體與回應。支援 OpenAPI 匯入、共用 Header 與先取證認證。可在來源卡片驗證、預演或同步，從詳情查看接口與字段。 | reader / writer / admin |
| `/import` | 清單導入 | 貼上元模型或字段映射 YAML，預演及套用，查看建立、更新、未變與錯誤 | writer |
| `/suggestions` | 建議審核 | Agent 與用戶反饋提交的別名建議，採納 / 駁回 | reviewer |

## 元模型操作

1. 在「清單導入」選「元模型」，貼上清單後執行預演，再按「導入」。新術語會出現在「術語與黑話」的草稿列表。可使用電商示例或畫面內的發票範例。[電商清單](../scripts/demo/metamodel.yaml)
2. 從術語詳情開啟編輯器。屬性可指定實體、型別和主鍵。指標可選原子、派生、複合或比較口徑。規則可編輯條件樹、參數和分類決策表，模型可編輯事實實體、角色路徑和允許的維度操作。
3. 在「模型與影響」檢查目前模型和下游指標，先送審實體，再送審其屬性、規則及依賴它們的指標。審核者在詳情中核准。已發布術語的變更會建立待審修訂，核准後可在「版本」頁簽比較前後兩版。
4. 在「實體模型」查看屬性表，沿關係圖檢查兩端的關聯鍵。從「語義發布」選業務域並建立標籤，選擇對照發布即可檢查術語及關係的變動。按「匯出 YAML」可下載當次凍結的完整清單。
5. 要重現舊報表，可在實體模型選取發布，或從發布的凍結術語清單開啟快照。MCP 使用相同的 `domain@tag` 讀取指標口徑。[消費接口](05-interfaces.md)

在「清單導入」填入變更集編碼，可將依賴項一起送審，並查看狀態或填寫審核意見。在術語的「綁定與審核」頁籤可驗證欄位、檢查取值覆蓋、建立待審建議及查閱歷史。實體關係的「驗證基數」會回傳本次抽樣的證據編號。

「語義發布」支援預覽相對目前啟用標籤的變動與影響範圍，可勾選嚴格檢查綁定。選擇舊標籤並按「啟用此版本」即可將目前讀取指針切回該版。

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

## 帳號與單一登入

### 本地帳號

1. 啟動服務後執行 `make admin-invite`。開啟終端顯示的連結，為第一個帳號 `admin` 設定密碼。連結可用一次，24 小時內有效。首次設定完成前，重新執行指令可換發連結。
2. 在「帳號管理」選「邀請成員」，指定帳號和角色，將設定連結私下交給本人。成員自行設定密碼，之後可在登入頁使用帳號與密碼。
3. 成員忘記密碼時，管理員可在該列選「產生設定連結」。兌換新連結會登出這個帳號的所有舊工作階段。「停用」會立即撤銷工作階段及設定連結。角色沿用 reader、writer、reviewer、admin，兩個後端在每次請求時都會讀取當前角色。

如果初始管理員 `admin` 遺失密碼，部署人員可在主機執行 `make admin-reset` 換發連結。復原限於仍具管理員角色且啟用中的本地 `admin`。

本地密碼至少 12 個字元，UTF-8 編碼上限 72 位元組。連續五次密碼錯誤後，該帳號暫停密碼登入 15 分鐘。瀏覽器工作階段有效期為 8 小時，登出會即時撤銷該次工作階段。

### 接入公司 OIDC

在公司的身分提供者建立 Web 應用程式，啟用 Authorization Code 與 PKCE S256，允許 `openid profile`。使用公司租戶專屬 issuer，並在提供者端指派可使用 SemNexus 的人員。將管理端的**完整公開網址**加上 `/api/v1/auth/oidc/callback` 登記為回呼，例如 `https://semnexus.example.com/api/v1/auth/oidc/callback`。

以部署環境變數或專案根目錄的 `.env` 設定下列值，執行 `make up` 後，登入頁會出現「使用公司帳號登入（SSO）」。手動執行 Compose 且使用根目錄 `.env` 時，請加上 `--env-file .env`。

| 環境變數 | 值 |
|---|---|
| `SEMNEXUS_CONSOLE_ORIGIN` | 對外的管理端來源，例如 `https://semnexus.example.com`。本機預設 `http://localhost:8080`，使用 Vite 時可改成 `http://localhost:5173` 並同步更新 IdP 回呼。 |
| `SEMNEXUS_OIDC_ISSUER` | 提供者發布的完整 issuer，可包含租戶路徑。核心會探索授權、token 和簽章金鑰端點。 |
| `SEMNEXUS_OIDC_CLIENT_ID` | 提供者發給此應用程式的 client ID。 |
| `SEMNEXUS_OIDC_CLIENT_SECRET` | 機密用戶端的 secret，透過部署環境交給 Go 核心。支援 PKCE 的公開用戶端可留空。 |

核心驗證 ID Token 的簽章、issuer、audience、有效期與 nonce，再用 issuer 和 sub 對應帳號。首次 SSO 登入建立讀者帳號，管理員可在「帳號管理」核對該列的 issuer、sub 後調整角色。同名的本地與公司帳號各自保有權限。SSO 成功後會回到原本開啟的管理頁。[OpenID Connect Core](https://openid.net/specs/openid-connect-core-1_0.html)

工作階段由 Go 簽發，Go 及 Python 以同一份資料庫紀錄授權。管理端採用 HttpOnly、SameSite=Lax Cookie，正式 HTTPS 來源會啟用 Secure。寫入請求附加同源 API 發出的 CSRF 憑據。CLI、SDK、MCP 仍可使用 `Authorization: Bearer` 或 `X-API-Key`。帳號管理需要已登入的管理員工作階段。

## 目錄

```
web/
├── Dockerfile / nginx.conf        # node:22-bookworm-slim 構建 → nginx:stable-alpine 運行
├── src/
│   ├── theme.ts / styles.css      # 設計令牌與佈局原語
│   ├── api/                       # client（鑑權、錯誤）、hooks（useQuery）、types
│   ├── components/                # 通用展示、業務域 / 主題域選擇、登入及啟用頁面
│   └── pages/                     # 業務頁面與帳號管理
```

## 後續

- 別名刪除與綁定的單條增刪。
- 將既有治理頁的角色操作提示補齊。
- 打包體積：Ant Design 全量引入約 1.2MB（gzip 380KB），可按路由拆分。
