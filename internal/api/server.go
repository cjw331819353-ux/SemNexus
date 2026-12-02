package api

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cjw331819353-ux/SemNexus/internal/app"
	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/domain"
	"github.com/cjw331819353-ux/SemNexus/internal/identity"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// Version 是 Go 核心的版本號，出現在 /healthz 中。
const Version = "go-0.1.0"

// Server 持有 HTTP 層的依賴。
type Server struct {
	pool        *pgxpool.Pool
	lexiconPool *pgxpool.Pool
	svc         *app.Service
	keys        map[string]config.KeyInfo
	oidc        *identity.OIDC
}

// NewServer 構造 HTTP 處理器。
func NewServer(pool, lexiconPool *pgxpool.Pool, svc *app.Service, console config.Console) *Server {
	return &Server{pool: pool, lexiconPool: lexiconPool, svc: svc, keys: svc.Config.APIKeys, oidc: identity.NewOIDC(console)}
}

// principal 取出鑑權中間件放入上下文的調用方。
func principal(r *http.Request) domain.Principal {
	return domain.RequestPrincipal(r.Context())
}

// authenticate 優先驗證明確提供的服務憑據，瀏覽器則以當前工作階段及 CSRF 憑據識別。
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-API-Key")
		if auth := r.Header.Get("Authorization"); key == "" && len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			key = strings.TrimSpace(auth[7:])
		}
		if key == "" && r.Header.Get("Authorization") == "" && r.Header.Get("X-API-Key") == "" {
			w.Header().Set("Cache-Control", "private, no-store")
			account, err := s.browserAccount(r)
			if err != nil {
				writeError(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(domain.WithPrincipal(r.Context(), account.Principal())))
			return
		}
		info, ok := s.keys[key]
		if !ok || key == "" {
			writeError(w, r, domain.Unauthorized("API Key 無效"))
			return
		}
		ctx := domain.WithPrincipal(r.Context(), domain.Principal{Name: info.Name, Role: info.Role})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requestLog 記錄每個請求的方法、路徑、狀態碼與耗時。
func requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic", "path", r.URL.Path, "panic", v)
				writeProblem(w, r, http.StatusInternalServerError, "Internal Server Error", "服務內部錯誤")
			}
			slog.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status,
				"ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(rec, r)
	})
}

// statusRecorder 記錄響應狀態碼。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader 記錄狀態碼後轉發。
func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// tx 在數據庫事務中執行用例並返回結果；任何錯誤都會回滾整個請求的寫入。
func tx[T any](s *Server, r *http.Request, fn func(pgx.Tx) (T, error)) (T, error) {
	var out T
	err := store.InTx(r.Context(), s.pool, func(t pgx.Tx) error {
		var err error
		out, err = fn(t)
		return err
	})
	return out, err
}

// Handler 構造完整的路由。
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(requestLog)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, r, http.StatusNotFound, "Not Found", "接口不存在")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, r, http.StatusMethodNotAllowed, "Method Not Allowed", "不支持的請求方法")
	})
	r.Get("/healthz", s.healthz)
	r.Get("/internal/v1/lexicon", s.lexicon)
	r.Get("/openapi.json", serveOpenAPI)
	r.Get("/docs", serveDocs)

	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/auth", s.authRoutes)
		r.Group(func(r chi.Router) {
			r.Use(s.authenticate)
			// 業務域 / 主題域
			r.Get("/domains", s.listDomains)
			r.Post("/domains", s.createDomain)
			r.Get("/domains/{code}", s.getDomain)
			r.Patch("/domains/{code}", s.updateDomain)
			r.Delete("/domains/{code}", s.deleteDomain)
			r.Get("/domains/{code}/subjects", s.listSubjects)
			r.Post("/domains/{code}/subjects", s.createSubject)
			r.Patch("/subjects/{id}", s.updateSubject)
			r.Delete("/subjects/{id}", s.deleteSubject)
			// 術語 / 生命週期 / 別名
			r.Get("/terms", s.listTerms)
			r.Post("/terms", s.createTerm)
			r.Get("/terms/{ref}", s.getTerm)
			r.Patch("/terms/{ref}", s.updateTerm)
			r.Post("/terms/{ref}", s.termAction) // /terms/{id}:submit|approve|reject|deprecate
			r.Get("/terms/{ref}/aliases", s.listAliases)
			r.Post("/terms/{ref}/aliases", s.addAlias)
			r.Post("/alias-bindings/{ref}", s.bindingAction) // /alias-bindings/{id}:approve
			r.Delete("/alias-bindings/{ref}", s.deleteBinding)
			// 語義查詢由 Go 編排，引擎負責語言分析與消歧。
			r.Post("/admin/reindex", s.reindex)
			r.Post("/search", s.search)
			r.Post("/resolve", s.resolve)
			r.Post("/normalize", s.normalize)
			// 建議 / 反饋
			r.Get("/suggestions", s.listSuggestions)
			r.Post("/suggestions", s.createSuggestion)
			r.Post("/suggestions/{ref}", s.suggestionAction) // /suggestions/{id}:accept|reject
			r.Post("/feedback", s.submitFeedback)

			// 數據綁定層（M3）
			r.Get("/datasources", s.listSources)
			r.Post("/datasources", s.createSource)
			r.Get("/datasources/{ref}", s.getSource)
			r.Patch("/datasources/{ref}", s.updateSource)
			r.Delete("/datasources/{ref}", s.deleteSource)
			r.Post("/datasources/{ref}", s.sourceAction) // /datasources/{code}:test|sync
			r.Get("/datasources/{ref}/sync-runs", s.listRuns)
			r.Get("/datasources/{ref}/health", s.sourceHealth)
			r.Get("/datasets", s.listDatasets)
			r.Post("/datasets", s.createDataset)
			r.Get("/datasets/{ref}", s.getDataset)
			r.Post("/datasets/{ref}/fields", s.addFields)
			r.Get("/terms/{ref}/context", s.termContext)
			r.Get("/terms/{ref}/field-bindings", s.listTermBindings(false))
			r.Post("/terms/{ref}/field-bindings", s.addFieldBinding)
			r.Get("/terms/{ref}/value-mappings", s.listTermBindings(true))
			r.Post("/terms/{ref}/value-mappings", s.addValueMapping)
			r.Delete("/field-bindings/{id}", s.deleteTermBinding(false))
			r.Delete("/value-mappings/{id}", s.deleteTermBinding(true))
			r.Post("/bindings/lookup", s.lookupBindings)
			r.Post("/bindings:import", s.importBindings)
			r.Post("/metamodel:import", s.importMetamodel)

			// 統一語義元模型（M5.1）：語義關係、實體關係、實體模型；術語 spec 隨 /terms 一起讀寫
			r.Get("/terms/{ref}/relations", s.listTermRelations)
			r.Post("/terms/{ref}/relations", s.addTermRelation)
			r.Delete("/term-relations/{id}", s.deleteTermRelation)
			r.Get("/entity-relations", s.listEntityRelations)
			r.Post("/entity-relations", s.createEntityRelation)
			r.Post("/entity-relations/{id}:verify", s.verifyRelation)
			r.Get("/evidence", s.evidenceHistory)
			r.Post("/hierarchies/{ref}", s.verifyHierarchy)
			r.Post("/metrics/{ref}/baselines", s.metricBaseline)
			r.Post("/metrics:query", s.queryMetric)
			r.Post("/metrics/{ref}/baselines/{action}", s.verifyBaseline)
			r.Post("/field-bindings/{id}:verify", s.verifyField)
			r.Post("/terms/{ref}/value-mappings:verify", s.verifyValues)
			r.Patch("/entity-relations/{id}", s.updateEntityRelation)
			r.Delete("/entity-relations/{id}", s.deleteEntityRelation)
			r.Get("/entities/{ref}/model", s.entityModel)
			r.Get("/change-sets", s.listChanges)
			r.Post("/change-sets", s.putChange)
			r.Get("/change-sets/{ref}", s.changeAction)
			r.Post("/change-sets/{ref}", s.changeAction)
			r.Get("/terms/{ref}/reviews", s.termReviews)
			r.Get("/metrics/{ref}/explain", s.explainMetric)
			r.Get("/rules/{ref}/explain", s.explainRule)
			r.Get("/models/{ref}", s.semanticModel)

			// 簡化建模共用預覽、推導與批次審核，三個讀取端點提供元資料或抽樣。
			for _, group := range []string{"entities", "metrics", "dimensions", "dimension-values", "qualifiers", "relation-suggestions:accept"} {
				r.Post("/modeling/"+group, s.writeModeling(group))
			}
			r.Get("/modeling/datasets/{ref}/samples", s.columnSamples)
			r.Get("/modeling/datasets/{ref}/inference", s.datasetInference)
			r.Get("/modeling/entities/{ref}/relation-suggestions", s.relationSuggestions)

			// 版本與發布（M5.2）：待審修訂、版本快照、依賴追溯、語義模型發布
			r.Get("/terms/{ref}/revision", s.getRevision)
			r.Delete("/terms/{ref}/revision", s.discardRevision)
			r.Get("/terms/{ref}/versions", s.listVersions)
			r.Get("/terms/{ref}/versions/{version}", s.getVersion)
			r.Get("/terms/{ref}/versions/{version}/diff", s.diffVersions)
			r.Get("/terms/{ref}/lineage", s.lineage)
			r.Get("/domains/{code}/releases", s.listReleases)
			r.Post("/domains/{code}/releases", s.createRelease)
			r.Get("/domains/{code}/releases/{tag}", s.getRelease)
			r.Post("/domains/{code}/releases/{tag}", s.releaseAction) // {tag}:retire
			r.Get("/domains/{code}/releases/{tag}/diff", s.diffReleases)
			r.Get("/domains/{code}/releases/{tag}/manifest", s.releaseManifest)
		})
	})
	return r
}

// healthz 存活檢查：數據庫必須可達；引擎狀態僅報告，不影響存活。
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.pool.Ping(r.Context()); err != nil {
		writeProblem(w, r, http.StatusServiceUnavailable, "Service Unavailable", "數據庫不可用")
		return
	}
	engineInfo := map[string]any{"status": "ok"}
	if st, err := s.svc.Engine.Status(r.Context()); err != nil {
		engineInfo = map[string]any{"status": "unavailable", "detail": err.Error()}
	} else {
		engineInfo["lexicon_version"] = st.GetLexiconVersion()
		engineInfo["embedding_model"] = st.GetEmbeddingModel()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": Version, "engine": engineInfo})
}

// lexicon 只接受持有內網共享憑據的引擎請求。回調使用專屬連接池讀取一致快照。
func (s *Server) lexicon(w http.ResponseWriter, r *http.Request) {
	expected := s.svc.Config.InternalToken
	if expected == "" {
		writeError(w, r, domain.Forbidden("內部詞典接口未啟用"))
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Token")), []byte(expected)) != 1 {
		writeError(w, r, domain.Unauthorized("內部接口密鑰無效"))
		return
	}
	if r.URL.Query().Has("release_id") {
		id, err := queryInt(r, "release_id", 0, 1, 1<<53-1)
		if err != nil {
			writeError(w, r, err)
			return
		}
		out, err := store.ReleaseLexicon(r.Context(), s.lexiconPool, int64(id))
		if store.IsNoRows(err) {
			err = domain.NotFound("發布不存在")
		}
		respond(w, r, http.StatusOK, out, err)
		return
	}
	out, err := store.LexiconSnapshot(r.Context(), s.lexiconPool)
	respond(w, r, http.StatusOK, out, err)
}
