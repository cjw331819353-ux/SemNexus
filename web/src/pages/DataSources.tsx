import { ApiOutlined, DatabaseOutlined, PlusOutlined, SyncOutlined } from "@ant-design/icons";
import {
  Alert,
  App,
  Button,
  Card,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Radio,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
} from "antd";
import yaml from "js-yaml";
import { useState } from "react";
import { api } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import type { DataSource, DataSourceHealth, Dataset, DatasetField, SyncRun } from "../api/types";
import { ErrorAlert, KindTag, PageHeader, SyncTag, fmtTime } from "../components/common";
import { DomainSelect } from "../components/DomainSelect";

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
function SourceDrawer({ source, onClose }: { source?: DataSource; onClose: () => void }) {
  const code = source?.code;
  const datasets = useQuery(() => (code ? api.get<Dataset[]>("/datasets", { source: code }) : null), [code]);
  const runs = useQuery(() => (code ? api.get<SyncRun[]>(`/datasources/${code}/sync-runs`) : null), [code]);
  const health = useQuery(() => (code ? api.get<DataSourceHealth>(`/datasources/${code}/health`) : null), [code]);

  return (
    <Drawer open={!!source} onClose={onClose} width={860} title={source?.name} destroyOnClose>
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
                          d.description ?? <span className="muted">—</span>
                        ),
                    },
                    { title: "字段", width: 70, render: (_, d) => d.fields.length },
                    {
                      title: "狀態",
                      width: 90,
                      render: (_, d) => (d.sync_state === "active" ? <Tag color="success">有效</Tag> : <Tag color="error">已消失</Tag>),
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
                    { title: "結果", width: 120, render: (_, r) => <Space size={4}><SyncTag status={r.status} />{r.dry_run && <Tag>預演</Tag>}</Space> },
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
                    <Tag color={health.data.datasets_missing ? "error" : "default"}>消失數據集 {health.data.datasets_missing}</Tag>
                    <Tag color={health.data.fields_missing ? "error" : "default"}>消失字段 {health.data.fields_missing}</Tag>
                  </Space>
                  {health.data.broken_bindings.length ? (
                    <Table
                      rowKey={(b) => `${b.kind}-${b.id}`}
                      size="small"
                      pagination={false}
                      dataSource={health.data.broken_bindings}
                      columns={[
                        { title: "術語", dataIndex: "term", render: (v) => <span className="mono">{v}</span> },
                        { title: "目標", render: (_, b) => <span className="mono">{b.dataset}.{b.field}</span> },
                        { title: "類型", dataIndex: "kind", width: 120 },
                        { title: "原因", dataIndex: "reason", width: 120, render: (v) => <Tag color="error">{v}</Tag> },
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

/**
 * 新建數據源彈窗。
 * SQL：只填憑據引用（env:VAR），連接串放在 service 的環境變量中；
 * OpenAPI：填文檔 URL，或粘貼 YAML / JSON 文檔（前端解析後內聯提交）。
 */
function CreateSourceModal({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: () => void }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const kind = Form.useWatch("kind", form);
  const specMode = Form.useWatch("spec_mode", form);

  /** 組裝 config 並提交。 */
  const submit = async () => {
    const v = await form.validateFields();
    const config: Record<string, unknown> = {};
    if (v.kind === "sql") {
      if (v.schemas?.length) config.schemas = v.schemas;
      if (v.include?.length) config.include = v.include;
      if (v.exclude?.length) config.exclude = v.exclude;
    } else if (v.spec_mode === "url") {
      config.spec_url = v.spec_url;
    } else {
      try {
        config.spec = yaml.load(v.spec_text);
      } catch (e) {
        message.error(`OpenAPI 文檔解析失敗：${(e as Error).message}`);
        return;
      }
    }
    try {
      await api.post("/datasources", {
        code: v.code,
        name: v.name,
        kind: v.kind,
        domain: v.domain,
        credential_ref: v.credential_ref || undefined,
        sync_interval_minutes: v.sync_interval_minutes || undefined,
        config,
      });
      message.success("數據源已創建，可點擊「同步」讀取元數據");
      form.resetFields();
      onCreated();
    } catch (e) {
      message.error(errorText(e));
    }
  };

  return (
    <Modal title="新建數據源" open={open} onCancel={onClose} onOk={submit} okText="創建" width={620}>
      <Form form={form} layout="vertical" initialValues={{ kind: "sql", spec_mode: "url" }}>
        <Form.Item name="kind" label="類型">
          <Radio.Group
            optionType="button"
            options={[
              { value: "sql", label: "數據庫（MySQL / StarRocks / Oracle）" },
              { value: "openapi", label: "OpenAPI 接口" },
            ]}
          />
        </Form.Item>
        <Space.Compact block>
          <Form.Item name="name" label="名稱" rules={[{ required: true }]} style={{ flex: 1 }}>
            <Input placeholder="如：銷售庫" />
          </Form.Item>
          <Form.Item name="code" label="編碼" rules={[{ required: true, pattern: /^[a-z][a-z0-9_]*$/ }]} style={{ flex: 1, marginLeft: 12 }}>
            <Input placeholder="如：sales_db" />
          </Form.Item>
        </Space.Compact>
        <Form.Item name="domain" label="默認業務域">
          <DomainSelect allowClear />
        </Form.Item>
        <Form.Item
          name="credential_ref"
          label="憑據引用"
          rules={kind === "sql" ? [{ required: true, pattern: /^env:[A-Za-z_][A-Za-z0-9_]*$/, message: "格式 env:VAR_NAME" }] : []}
          extra={
            kind === "sql"
              ? "指向 Go 核心 / 同步進程中保存連接 URL 的環境變量，平台不保存密碼明文。格式：mysql://user:pass@host:3306/db、starrocks://user:pass@host:9030/db、oracle://user:pass@host:1521/SERVICE"
              : "可選：拉取文檔用的 Bearer Token 所在環境變量"
          }
        >
          <Input placeholder="env:SEMNEXUS_DS_SALES_URL" className="mono" />
        </Form.Item>
        {kind === "sql" ? (
          <>
            <Form.Item name="schemas" label="Schema" extra="MySQL / StarRocks 為庫名，Oracle 為用戶名；為空時讀取連接 URL 中的默認庫（Oracle 為登錄用戶）">
              <Select mode="tags" open={false} placeholder="如：dw、ods" />
            </Form.Item>
            <Space.Compact block>
              <Form.Item name="include" label="包含表（通配）" style={{ flex: 1 }}>
                <Select mode="tags" open={false} placeholder="如：dws_*" />
              </Form.Item>
              <Form.Item name="exclude" label="排除表（通配）" style={{ flex: 1, marginLeft: 12 }}>
                <Select mode="tags" open={false} placeholder="如：tmp_*" />
              </Form.Item>
            </Space.Compact>
          </>
        ) : (
          <>
            <Form.Item name="spec_mode" label="文檔來源">
              <Radio.Group options={[{ value: "url", label: "URL" }, { value: "inline", label: "粘貼文檔" }]} />
            </Form.Item>
            {specMode === "inline" ? (
              <Form.Item name="spec_text" label="OpenAPI 3 文檔（YAML / JSON）" rules={[{ required: true }]}>
                <Input.TextArea className="mono" autoSize={{ minRows: 8, maxRows: 16 }} />
              </Form.Item>
            ) : (
              <Form.Item name="spec_url" label="文檔 URL" rules={[{ required: true, type: "url" }]}>
                <Input placeholder="https://api.example.com/openapi.json" />
              </Form.Item>
            )}
          </>
        )}
        <Form.Item name="sync_interval_minutes" label="定時同步（分鐘）" extra="為空只手動同步，最小 5 分鐘">
          <InputNumber min={5} style={{ width: 160 }} />
        </Form.Item>
      </Form>
    </Modal>
  );
}

/** 數據源頁：卡片網格展示各數據源，支持測試連接、同步（含預演）、查看詳情。 */
export default function DataSourcesPage() {
  const { message, modal } = App.useApp();
  const list = useQuery(() => api.get<DataSource[]>("/datasources"), []);
  const [detail, setDetail] = useState<DataSource>();
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState<string>();

  /** 測試連通性並以對話框展示結果。 */
  const test = async (s: DataSource) => {
    setBusy(`test-${s.code}`);
    try {
      const r = await api.post<{ ok: boolean; info: Record<string, unknown>; error: string | null }>(`/datasources/${s.code}:test`);
      if (r.ok) modal.success({ title: "連接成功", content: <pre className="mono">{JSON.stringify(r.info, null, 2)}</pre> });
      else modal.error({ title: "連接失敗", content: r.error });
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setBusy(undefined);
    }
  };

  /** 同步元數據；dryRun 時只展示差異。 */
  const sync = async (s: DataSource, dryRun: boolean) => {
    setBusy(`sync-${s.code}`);
    try {
      const r = await api.post<SyncRun>(`/datasources/${s.code}:sync`, undefined, { dry_run: dryRun });
      const ok = r.status === "success";
      (ok ? modal.success : modal.error)({
        title: `${dryRun ? "預演" : "同步"}${ok ? "完成" : "失敗"}`,
        content: <RunSummary run={r} />,
      });
      if (!dryRun) list.reload();
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setBusy(undefined);
    }
  };

  return (
    <div className="page">
      <PageHeader
        title="數據源"
        desc="接入 SQL 數據庫與 OpenAPI 接口，同步表結構 / 接口定義，作為術語綁定的物理目標"
        extra={
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreating(true)}>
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
            extra={<SyncTag status={s.last_sync_status} />}
            actions={[
              <Button key="t" type="text" loading={busy === `test-${s.code}`} onClick={() => test(s)}>
                測試連接
              </Button>,
              <Button key="d" type="text" onClick={() => sync(s, true)}>
                預演
              </Button>,
              <Button key="s" type="text" icon={<SyncOutlined />} loading={busy === `sync-${s.code}`} onClick={() => sync(s, false)}>
                同步
              </Button>,
              <Button key="v" type="text" onClick={() => setDetail(s)}>
                詳情
              </Button>,
            ]}
          >
            <dl className="kv" style={{ margin: 0 }}>
              <dt>編碼</dt>
              <dd className="mono">{s.code}</dd>
              <dt>類型</dt>
              <dd>{s.kind === "sql" ? "數據庫" : "OpenAPI"}</dd>
              <dt>數據集</dt>
              <dd>{s.dataset_count}</dd>
              <dt>憑據</dt>
              <dd className="mono">{s.credential_ref ?? "—"}</dd>
              <dt>定時同步</dt>
              <dd>{s.sync_interval_minutes ? `每 ${s.sync_interval_minutes} 分鐘` : "手動"}</dd>
              <dt>上次同步</dt>
              <dd>{fmtTime(s.last_sync_at)}</dd>
            </dl>
          </Card>
        ))}
      </div>
      <SourceDrawer source={detail} onClose={() => setDetail(undefined)} />
      <CreateSourceModal
        open={creating}
        onClose={() => setCreating(false)}
        onCreated={() => {
          setCreating(false);
          list.reload();
        }}
      />
    </div>
  );
}
