package api

import (
	_ "embed"
	"net/http"
)

// API 文檔。openapi.json 是 Python service 下線前由 FastAPI 導出的 REST 契約快照
// （Go 版與之保持一致，契約測試保證）；/docs 用 Swagger UI 渲染它。

//go:embed openapi.json
var openAPISpec []byte

// serveOpenAPI GET /openapi.json
func serveOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(openAPISpec)
}

// docsPage 是 Swagger UI 頁面；靜態資源取自公共 CDN（離線環境可改為內部鏡像地址）。
const docsPage = `<!doctype html>
<html lang="zh-Hant">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>SemNexus API</title>
<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui.css">
</head>
<body>
<div id="swagger-ui"><a href="/openapi.json">下載 OpenAPI 規格</a></div>
<script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
<script>
  SwaggerUIBundle({ url: "/openapi.json", dom_id: "#swagger-ui", deepLinking: true,
    docExpansion: "none", filter: true, defaultModelsExpandDepth: 0 });
</script>
</body>
</html>
`

// serveDocs GET /docs
func serveDocs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(docsPage))
}
