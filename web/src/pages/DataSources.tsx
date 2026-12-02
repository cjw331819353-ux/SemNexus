import { useSearchParams } from "react-router-dom";
import { ApiOutlined, DatabaseOutlined, EditOutlined, PlusOutlined, SyncOutlined } from "@ant-design/icons";
import {
  Alert,
  App,
  Button,
  Card,
  Drawer,
  Space,
  Table,
  Tabs,
  Tag,
} from "antd";
import { useState } from "react";
import { api } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import type { DataSource, DataSourceHealth, Dataset, DatasetField, SyncRun } from "../api/types";
import { ErrorAlert, KindTag, PageHeader, SyncTag, fmtTime } from "../components/common";
import { SourceForm } from "../components/SourceForm";

/** 同步統計中展示的關鍵指標。 */
const STAT_LABELS: [string, string][] = [
  ["datasets_added", "新增數據集"],
  ["datasets_missing", "消失數據集"],
  ["fields_added", "新增字段"],
  ["fields_updated", "更新字段"],
  ["fields_missing", "消失字段"],
  ["fields_restored", "恢復字段"],
];

/** 一次同步結果的摘要標籤。 */
function RunSummary({ run }: { run: SyncRun }) {
  return (
    <Space size={4} wrap>
      {STAT_LABELS.filter(([k]) => Number(run.stats[k] ?? 0) > 0).map(([k, label]) => (
        <Tag key={k}>
          {label} {String(run.stats[k])}
        </Tag>
      ))}
      {run.stats.broken_bindings?.length ? <Tag color="error">失效綁定 {run.stats.broken_bindings.length}</Tag> : null}
      {run.error && <Tag color="error">{run.error.slice(0, 80)}</Tag>}
    </Space>
  );
}

/** 數據集字段表：API 字段額外顯示位置與 JSONPath。 */
function FieldsTable({ ds }: { ds: Dataset }) {
  const isApi = ds.kind === "api";
  return (
    <Table<DatasetField>
      size="small"
      rowKey="id"
      pagination={false}
      dataSource={ds.fields}
      columns={[
        {
          title: "字段",
          dataIndex: "name",
          render: (v, f) => (
            <Space size={4}>
              <span className="mono">{v}</span>
              {f.props?.primary_key ? <Tag color="gold">PK</Tag> : null}
              {f.required ? <Tag>必填</Tag> : null}
              {f.sync_state === "missing" && <Tag color="error">已消失</Tag>}
            </Space>
          ),
        },
        ...(isApi ? [{ title: "位置", dataIndex: "location", width: 90 }] : []),
        { title: "類型", dataIndex: "data_type", width: 150, render: (v: string | null) => <span className="mono">{v ?? "—"}</span> },
        { title: "說明", dataIndex: "description", render: (v: string | null) => v ?? <span className="muted">—</span> },
      ]}
    />
  );
}

/** 數據源詳情抽屜：數據集、同步記錄、健康檢查。 */
function SourceDrawer({ source, onClose, tools }: { source?: DataSource; onClose: () => void; tools?: React.ReactNode }) {
  const code = source?.code;
  const datasets = useQuery(() => (code ? api.get<Dataset[]>("/datasets", { source: code }) : null), [code]);
  const runs = useQuery(() => (code ? api.get<SyncRun[]>(`/datasources/${code}/sync-runs`) : null), [code]);
  const health = useQuery(() => (code ? api.get<DataSourceHealth>(`/datasources/${code}/health`) : null), [code]);

  return (
    <Drawer open={!!source} onClose={onClose} width={860} title={source?.name} extra={tools} destroyOnClose>
      <ErrorAlert error={datasets.error ?? runs.error ?? health.error} />
      {source && (
        <Tabs
          items={[
            {
              key: "datasets",
              label: `數據集（${datasets.data?.length ?? 0}）`,
              children: (
                <Table<Dataset>
                  rowKey="id"
                  size="middle"
                  loading={datasets.loading}
                  dataSource={datasets.data ?? []}
                  pagination={false}
                  expandable={{ expandedRowRender: (d) => <FieldsTable ds={d} /> }}
                  columns={[
                    { title: "數據集", render: (_, d) => <span className="mono">{d.name}</span> },
                    { title: "類型", width: 80, render: (_, d) => <KindTag kind={d.kind} /> },
                    {
                      title: "說明",
                      render: (_, d) =>
                        d.kind === "api" ? (
                          <span>
                            <Tag bordered={false}>{String(d.props.method)}</Tag>
                            <span className="mono">{String(d.props.path)}</span> {d.description}
                          </span>
                        ) : (
                          (d.description ?? <span className="muted">—</span>)
                        ),
                    },
                    { title: "字段", width: 70, render: (_, d) => d.fields.length },
                    {
                      title: "狀態",
                      width: 90,
                      render: (_, d) =>
                        d.sync_state === "active" ? (
                          <Tag color="success">有效</Tag>
                        ) : (
                          <Tag color="error">已消失</Tag>
                        ),
                    },
                  ]}
                />
              ),
            },
            {
              key: "runs",
              label: "同步記錄",
              children: (
                <Table<SyncRun>
                  rowKey="id"
                  size="middle"
                  pagination={false}
                  dataSource={runs.data ?? []}
                  columns={[
                    { title: "時間", width: 180, render: (_, r) => fmtTime(r.started_at) },
                    {
                      title: "結果",
                      width: 120,
                      render: (_, r) => (
                        <Space size={4}>
                          <SyncTag status={r.status} />
                          {r.dry_run && <Tag>預演</Tag>}
                        </Space>
                      ),
                    },
                    { title: "觸發", dataIndex: "triggered_by", width: 110 },
                    { title: "變化", render: (_, r) => <RunSummary run={r} /> },
                  ]}
                />
              ),
            },
            {
              key: "health",
              label: `健康${health.data?.broken_bindings.length ? `（${health.data.broken_bindings.length}）` : ""}`,
              children: health.data && (
                <Space direction="vertical" size={16} style={{ width: "100%" }}>
                  <Space size={8} wrap>
                    <Tag color="success">有效數據集 {health.data.datasets_active}</Tag>
                    <Tag color={health.data.datasets_missing ? "error" : "default"}>
                      消失數據集 {health.data.datasets_missing}
                    </Tag>
                    <Tag color={health.data.fields_missing ? "error" : "default"}>
                      消失字段 {health.data.fields_missing}
                    </Tag>
                  </Space>
                  {health.data.stale_bindings > 0 && (
                    <Alert
                      type="warning"
                      message={`漂移綁定 ${health.data.stale_bindings} 筆`}
                      description={health.data.affected_terms.map((t) => t.name + " · " + t.code).join("、")}
                    />
                  )}
                  {health.data.broken_bindings.length ? (
                    <Table
                      rowKey={(b) => `${b.kind}-${b.id}`}
                      size="small"
                      pagination={false}
                      dataSource={health.data.broken_bindings}
                      columns={[
                        {
                          title: "術語",
                          dataIndex: "term",
                          render: (v) => <span className="mono">{v}</span>,
                        },
                        {
                          title: "目標",
                          render: (_, b) => (
                            <span className="mono">
                              {b.dataset}.{b.field}
                            </span>
                          ),
                        },
                        { title: "類型", dataIndex: "kind", width: 120 },
                        {
                          title: "原因",
                          dataIndex: "reason",
                          width: 120,
                          render: (v) => <Tag color="error">{v}</Tag>,
                        },
                      ]}
                    />
                  ) : (
                    <Alert type="success" showIcon message="所有綁定都指向有效字段" />
                  )}
                </Space>
              ),
            },
          ]}
        />
      )}
    </Drawer>
  );
}

/** 數據源頁：卡片網格展示各數據源，支持測試連接、同步（含預演）、查看詳情。 */
export default function DataSourcesPage({ canConfigure, writable }: { canConfigure: boolean; writable: boolean }) {
  const { message, modal } = App.useApp();
  const list = useQuery(() => api.get<DataSource[]>("/datasources"), []);
  const [params, setParams] = useSearchParams();
  const detail = list.data?.find((s) => s.code === params.get("source"));
  const [editor, setEditor] = useState<DataSource | null>();
  const [busy, setBusy] = useState<string>();

  /** 測試連通性並以對話框展示結果。 */
  const test = async (s: DataSource) => {
    setBusy(`test-${s.code}`);
    try {
      const r = await api.post<{ ok: boolean; info: Record<string, unknown>; error: string | null }>(`/datasources/${s.code}:test`);
      if (r.ok && Array.isArray(s.config.endpoints)) modal.success({title: "設定驗證成功", content: `已驗證 ${r.info.operations} 個接口定義${s.config.auth ? "與取證流程" : ""}。`});
      else if (r.ok) modal.success({ title: "連接成功", content: <pre className="mono">{JSON.stringify(r.info, null, 2)}</pre> });
      else modal.error({ title: "連接失敗", content: r.error });
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setBusy(undefined);
    }
  };

  /** 同步元數據；dryRun 時只展示差異。 */
  const sync = async (s: DataSource, dryRun: boolean, first = false) => {
    setBusy(`sync-${s.code}`);
    try {
      const r = await api.post<SyncRun>(`/datasources/${s.code}:sync`, undefined, { dry_run: dryRun });
      const ok = r.status === "success";
      if (ok && !dryRun) {
        message.success(s.name + " 同步完成");
        if (first) setParams({source:s.code});
      } else (ok ? modal.success : modal.error)({
        title: `${dryRun ? "預演" : "同步"}${ok ? "完成" : "失敗"}`,
        content: <RunSummary run={r} />,
      });

    } catch (e) {
      message.error(errorText(e));
    } finally {
      if (!dryRun) list.reload();
      setBusy(undefined);
    }
  };

  return (
    <div className="page">
      <PageHeader
        title="數據源"
        desc="配置用於獲取數據的 SQL 數據庫與 API 接口，同步表結構與接口字段供術語綁定"
        extra={canConfigure &&
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setEditor(null)}>
            新建數據源
          </Button>
        }
      />
      <ErrorAlert error={list.error} />
      <div className="card-grid wide">
        {(list.data ?? []).map((s) => (
          <Card
            key={s.code}
            title={
              <Space>
                {s.kind === "sql" ? <DatabaseOutlined /> : <ApiOutlined />}
                {s.name}
              </Space>
            }
            extra={<Space size={4}>
              <SyncTag status={s.last_sync_status} />
              {canConfigure && <Button type="text" icon={<EditOutlined />} aria-label={`編輯 ${s.name}`} onClick={() => setEditor(s)} />}
            </Space>}
            actions={[
              <Button key="v" type="text" onClick={() => setParams({ source: s.code })}>詳情</Button>,
              ...(writable ? [<Button key="s" type="text" icon={<SyncOutlined />} loading={busy === `sync-${s.code}`} onClick={() => sync(s, false)}>同步</Button>] : []),
            ]}
          >
            <dl className="kv" style={{ margin: 0 }}>
              <dt>類型</dt>
              <dd>{s.kind === "sql" ? String(s.config.driver ?? "SQL").toUpperCase() : Array.isArray(s.config.endpoints) ? `手動接口（${s.config.endpoints.length}）` : "OpenAPI"}</dd>
              <dt>數據集</dt>
              <dd>{s.dataset_count}</dd>
              <dt>上次同步</dt>
              <dd>{fmtTime(s.last_sync_at)}</dd>
            </dl>
            <details className="form-options"><summary>連線與排程</summary><dl className="kv">
              <dt>編碼</dt><dd className="mono">{s.code}</dd>
              <dt>{s.kind === "sql" ? "主機" : "Base URL"}</dt>
              <dd className="mono">{s.kind === "sql" ? String(s.config.host ?? "由連線 URL 提供") : String(s.config.base_url ?? "沿用規格文件")}</dd>
              {s.kind === "openapi" && s.config.headers && typeof s.config.headers === "object" ? <>
                <dt>請求標頭</dt><dd className="mono">{Object.keys(s.config.headers).join("、") || "—"}</dd>
              </> : null}
              {s.kind === "openapi" && !!s.config.auth && <><dt>認證方式</dt><dd>先取得憑證</dd></>}
              {(s.kind === "sql" || s.credential_ref) && <>
                <dt>憑據引用</dt><dd className="mono">{String(s.config.password_ref ?? s.credential_ref ?? "—")}</dd>
              </>}
              <dt>定時同步</dt>
              <dd>{s.sync_interval_minutes ? `每 ${s.sync_interval_minutes} 分鐘` : "手動"}</dd>
            </dl></details>
          </Card>
        ))}
      </div>
      <SourceDrawer key={detail?.code} source={detail} onClose={() => setParams({})} tools={writable && detail && <Space wrap>
        <Button loading={busy === `test-${detail.code}`} onClick={() => test(detail)}>{Array.isArray(detail.config.endpoints) ? "驗證設定" : "測試連接"}</Button>
        <Button loading={busy === `sync-${detail.code}`} onClick={() => sync(detail, true)}>同步預演</Button>
      </Space>} />
      {editor !== undefined && <SourceForm source={editor ?? undefined} onClose={() => setEditor(undefined)} onSaved={(created) => {
        setEditor(undefined);
        list.reload();
        if (created) void sync(created, false, true);
      }} />}
    </div>
  );
}
