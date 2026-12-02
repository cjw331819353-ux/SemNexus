import { ApiOutlined, DatabaseOutlined } from "@ant-design/icons";
import { Button, Card, Skeleton, Space, Tag } from "antd";
import { Link, useNavigate } from "react-router-dom";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import type { DataSource, DataSourceHealth, Domain, Suggestion, TermPage } from "../api/types";
import { ErrorAlert, PageHeader, StatCard, SyncTag, fmtTime } from "../components/common";
import { tokens } from "../theme";

/** 概覽頁需要的匯總數據。 */
interface Overview {
  domains: Domain[];
  published: number;
  inReview: number;
  draft: number;
  sources: DataSource[];
  health: Record<string, DataSourceHealth>;
  pending: number | null; // reader 權限看不到建議列表時為 null
}

/** 並行拉取各項統計；建議列表需要 writer 權限，失敗時降級為 null。 */
async function loadOverview(writable: boolean): Promise<Overview> {
  const count = (status: string) =>
    api.get<TermPage>("/terms", { status, limit: 1 }).then((p) => p.total);
  const [domains, published, inReview, draft, sources] = await Promise.all([
    api.get<Domain[]>("/domains"),
    count("published"),
    count("in_review"),
    count("draft"),
    api.get<DataSource[]>("/datasources"),
  ]);
  const healthList = await Promise.all(
    sources.map((s) => api.get<DataSourceHealth>(`/datasources/${s.code}/health`)),
  );
  const pending = writable ? await api
    .get<Suggestion[]>("/suggestions", { status: "pending", limit: 200 })
    .then((x) => x.length)
    .catch(() => null) : null;
  return {
    domains,
    published,
    inReview,
    draft,
    sources,
    health: Object.fromEntries(healthList.map((h) => [h.data_source, h])),
    pending,
  };
}

/** 概覽：術語治理、數據源健康、待辦事項一屏可見。 */
export default function DashboardPage({ writable }: { writable: boolean }) {
  const nav = useNavigate();
  const { data, loading, error } = useQuery(() => loadOverview(writable), [writable]);
  const broken = data ? Object.values(data.health).reduce((n, h) => n + h.broken_bindings.length, 0) : 0;

  return (
    <div className="page">
      <PageHeader title="概覽" desc="術語治理進度、數據源同步狀態與待處理事項" />
      <ErrorAlert error={error} />
      {loading && !data ? (
        <Skeleton active />
      ) : data ? (
        <>
          <div className="card-grid">
            <StatCard label="業務域" value={data.domains.length} hint={data.domains.map((d) => d.name).join("、")} />
            <StatCard label="已發布術語" value={data.published} accent={tokens.primary} hint="對外可檢索、可歸一化" />
            <StatCard
              label="待審核術語"
              value={data.inReview}
              accent={data.inReview ? tokens.warning : undefined}
              hint={`另有草稿 ${data.draft} 條`}
            />
            {data.pending !== null && <StatCard
              label="待審別名建議"
              value={data.pending ?? "—"}
              accent={data.pending ? tokens.warning : undefined}
              hint="來自 Agent 與用戶反饋"
            />}
            <StatCard
              label="數據源"
              value={data.sources.length}
              hint={`共 ${data.sources.reduce((n, s) => n + s.dataset_count, 0)} 個數據集`}
            />
            <StatCard
              label="失效綁定"
              value={broken}
              accent={broken ? tokens.danger : tokens.success}
              hint={broken ? "字段已在源中消失，需要修復" : "全部綁定有效"}
            />
          </div>

          <PageHeader
            title="數據源狀態"
            extra={<Button onClick={() => nav("/datasources")}>管理數據源</Button>}
          />
          <div className="card-grid wide">
            {data.sources.map((s) => {
              const h = data.health[s.code];
              return (
                <Card
                  key={s.code}
                  title={
                    <Space>
                      {s.kind === "sql" ? <DatabaseOutlined /> : <ApiOutlined />}
                      <Link to={`/datasources?source=${s.code}`}>{s.name}</Link>
                    </Space>
                  }
                  extra={<SyncTag status={s.last_sync_status} />}
                >
                  <dl className="kv" style={{ margin: 0 }}>
                    <dt>編碼</dt>
                    <dd className="mono">{s.code}</dd>
                    <dt>數據集</dt>
                    <dd>
                      {h?.datasets_active ?? s.dataset_count}
                      {h?.datasets_missing ? <Tag color="warning" style={{ marginLeft: 8 }}>失效 {h.datasets_missing}</Tag> : null}
                    </dd>
                    <dt>失效綁定</dt>
                    <dd>
                      {h?.broken_bindings.length ? (
                        <Tag color="error">{h.broken_bindings.length}</Tag>
                      ) : (
                        <Tag color="success">0</Tag>
                      )}
                    </dd>
                    <dt>上次同步</dt>
                    <dd>{fmtTime(s.last_sync_at)}</dd>
                  </dl>
                </Card>
              );
            })}
          </div>
        </>
      ) : null}
    </div>
  );
}
