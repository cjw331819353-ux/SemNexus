import { CheckOutlined, EyeOutlined } from "@ant-design/icons";
import { Alert, App, Button, Empty, Input, Popconfirm, Select, Space, Table, Tag } from "antd";
import yaml from "js-yaml";
import { Link, useSearchParams } from "react-router-dom";
import { useDeferredValue, useEffect, useMemo, useState } from "react";
import { api, ApiError, request } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import type { ManifestItem, ManifestResult } from "../api/types";
import { ErrorAlert, PageHeader, TERM_TYPE_TEXT } from "../components/common";

const SAMPLE = `version: 1
bindings:
  # 字段綁定：給 role（metric / dimension / filter / key）
  - term: ecommerce/gmv
    source: demo_dw
    dataset: dw.dws_trade_d
    field: gmv_amt
    role: metric
    expression: SUM(gmv_amt)
    filter: order_status <> 'CANCEL'
    is_primary: true
  # 值映射：給 values（+ operator）
  - term: ecommerce/high_value_customer
    source: trade_api
    dataset: getTradeStats
    field: query.customer_level
    operator: in
    values: [VIP3, VIP4]
`;

const MODEL_SAMPLE = `version: 3
domain: ecommerce
objects:
  - {name: 訂單, code: order, table: "demo_dw:dw.v_order_detail", key: order_id}
metrics:
  - {name: 支付總額, code: payment_total, sum: v_order_detail.pay_amt, time_attr: pay_time}
`;

type ImportRow = Omit<ManifestItem, "kind"> & { kind: string; code?: string };
type ImportResult = Omit<ManifestResult, "items"> & {
  items: ImportRow[];
  change_set?: Batch;
  detail?: string;
  expanded?: Record<string,unknown>;
  questions?: {field:string;prompt:string}[];
  warnings?: { path: string; message: string }[];
};

const ACTION_TAG: Record<ManifestItem["action"], { color: string; text: string }> = {
  create: { color: "success", text: "新增" },
  update: { color: "processing", text: "更新" },
  unchanged: { color: "default", text: "未變" },
  error: { color: "error", text: "錯誤" },
};

type Mode = "bindings" | "metamodel";
type Batch = { code: string; summary: string; state: string; items?: { term_id: number; name: string; parent_term_id?: number }[] };
const STATES: Record<string, string> = {
  open: "待送審",
  in_review: "審核中",
  approved: "已核准",
  rejected: "已駁回",
  withdrawn: "已撤回",
};

/** 以摘要與狀態辨識批次；摘要重名時才顯示編碼以便區分。 */
function batchOptions(batches: Batch[]) {
  const counts = new Map<string, number>();
  for (const batch of batches) counts.set(batch.summary, (counts.get(batch.summary) ?? 0) + 1);
  return batches.map((batch) => ({
    value: batch.code,
    label: [batch.summary, (counts.get(batch.summary) ?? 0) > 1 && batch.code, STATES[batch.state]]
      .filter(Boolean)
      .join(" · "),
  }));
}

/** 以清單根節點辨識匯入端點；混合兩種格式時先指出衝突。 */
function manifestMode(text: string): Mode {
  const doc = yaml.load(text);
  if (doc && typeof doc === "object" && !Array.isArray(doc)) {
    const modelSections = [
      "models",
      "hierarchies",
      "concepts",
      "dim_values",
      "term_relations",
      "entities",
      "attributes",
      "time_expressions",
      "rules",
      "metrics",
      "entity_relations",
    ];
    if ("domain" in doc && "version" in doc && [2,3].includes(Number(doc.version))) return "metamodel";
    if ("bindings" in doc && !modelSections.some((key) => key in doc)) return "bindings";
    if ("domain" in doc && !("bindings" in doc)) return "metamodel";
  }
  throw new Error("字段映射清單需要 bindings，元模型清單需要 domain。請分開導入兩種清單。");
}

/** 為同一份草稿的預演、正式套用和失敗重試保留同一個批次編碼。 */
function newBatchCode() {
  return (
    "import_" +
    Array.from(crypto.getRandomValues(new Uint8Array(10)), (v) => v.toString(16).padStart(2, "0")).join("")
  );
}

/** 審核人員從批次目錄或深層連結開啟，畫面依最新狀態與權限提供操作。 */
function BatchReview({
  code,
  select,
  writable,
  reviewer,
  revision,
}: {
  code?: string;
  select: (code: string) => void;
  writable: boolean;
  reviewer: boolean;
  revision: number;
}) {
  const { message } = App.useApp();
  const [search, setSearch] = useState("");
  const list = useQuery(() => api.get<Batch[]>("/change-sets", { q: search }), [search, revision]);
  const detail = useQuery(() => (code ? api.get<Batch>("/change-sets/" + code) : null), [code, revision]);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    if (!code && !search && list.data?.length) select(list.data[0].code);
  }, [code, search, list.data, select]);
  useEffect(() => {
    setNote("");
    setError(undefined);
  }, [code]);
  const batch = detail.data?.code === code ? detail.data : undefined;
  /** 分開送審與裁決，失敗時也重新取得當前狀態，供多人交接。 */
  async function act(action: string) {
    if (!batch) return;
    setBusy(true);
    setError(undefined);
    try {
      await api.post("/change-sets/" + batch.code + ":" + action, { comment: note || undefined });
      setNote("");
      message.success("批次狀態已更新");
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
      detail.reload();
      list.reload();
    }
  }
  const batches = list.data ?? [];
  const options = batchOptions(
    batch && !batches.some((b) => b.code === code) ? [batch, ...batches] : batches,
  );
  const showPicker = !!search || options.length > 1 || (!!code && !batch && !detail.loading);
  return (
    <section className="panel model-stack">
      {writable && <h2>審核批次</h2>}
      {showPicker ? (
        <Select
          aria-label="選擇審核批次"
          showSearch
          filterOption={false}
          onSearch={setSearch}
          value={code}
          options={options}
          onChange={(v) => {
            setSearch("");
            select(v);
          }}
          disabled={busy}
        />
      ) : null}
      <ErrorAlert error={error ?? detail.error ?? list.error} />
      {!code && !list.loading && !list.data?.length && (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="尚無審核批次" />
      )}
      {batch && (
        <>
          {!showPicker && (
            <div>
              <strong>{batch.summary}</strong> <Tag>{STATES[batch.state] ?? batch.state}</Tag>
            </div>
          )}
          <details>
            <summary>批次成員（{batch.items?.length ?? 0}）</summary>
            <div className="model-stack">
              <Space wrap>
                {batch.items?.filter(i=>!i.parent_term_id || !batch.items?.some(p=>p.term_id===i.parent_term_id)).map(item=>{
                  const children=batch.items?.filter(i=>i.parent_term_id===item.term_id)??[];
                  return <div key={item.term_id}><Link to={`/terms?id=${item.term_id}`}>{item.name}</Link>
                    {children.length>0&&<details><summary>系統生成（{children.length}）</summary>
                      {children.map(i=><div key={i.term_id}><Link to={`/terms?id=${i.term_id}`}>{i.name}</Link></div>)}</details>}</div>;
                })}
              </Space>
              <small className="muted">
                批次編碼 <code>{batch.code}</code>
              </small>
            </div>
          </details>
          {writable && ["open", "in_review"].includes(batch.state) && (
            <div className="toolbar">
              {reviewer && batch.state === "in_review" && (
                <Input
                  aria-label="批次審核意見"
                  placeholder="審核意見（選填）"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                />
              )}
              {batch.state === "open" && !!batch.items?.length && (
                <Button type="primary" disabled={busy} onClick={() => act("submit")}>
                  整批送審
                </Button>
              )}
              {reviewer && batch.state === "in_review" && (
                <>
                  <Button type="primary" disabled={busy} onClick={() => act("approve")}>
                    核准
                  </Button>
                  <Button danger disabled={busy} onClick={() => act("reject")}>
                    駁回
                  </Button>
                </>
              )}
              <Popconfirm title="撤回整個批次？" onConfirm={() => act("withdraw")}>
                <Button disabled={busy}>撤回批次</Button>
              </Popconfirm>
            </div>
          )}
        </>
      )}
    </section>
  );
}

/** 貼上清單即可預演或套用；正式導入後直接交接到建立的審核批次。 */
export default function ImportPage({ writable, reviewer }: { writable: boolean; reviewer: boolean }) {
  const { message } = App.useApp();
  const [params, setParams] = useSearchParams();
  const [text, setText] = useState("");
  const draft = useDeferredValue(text);
  const detected = useMemo(() => {
    try {
      return manifestMode(draft);
    } catch {
      return undefined;
    }
  }, [draft]);
  const [mode, setMode] = useState<Mode>();
  const [draftCode, setDraftCode] = useState(newBatchCode);
  const [target, setTarget] = useState<string>();
  const [targetSearch, setTargetSearch] = useState("");
  const [advanced, setAdvanced] = useState(false);
  const [revision, setRevision] = useState(0);
  const open = useQuery(
    () => (advanced ? api.get<Batch[]>("/change-sets", { q: targetSearch, state: "open" }) : null),
    [advanced, targetSearch, revision],
  );
  const [result, setResult] = useState<ImportResult>();
  const [err, setErr] = useState<string>();
  const [loading, setLoading] = useState<"dry" | "apply">();
  /** 修改清單會清除舊預演；已完成的批次保持可查，下一份清單使用新編碼。 */
  function edit(value: string) {
    if (result?.applied) setDraftCode(newBatchCode());
    setText(value);
    setResult(undefined);
    setErr(undefined);
    setMode(undefined);
  }
  /** 先辨識格式，再交由對應後端原子校驗和套用。 */
  async function submit(dryRun: boolean) {
    setLoading(dryRun ? "dry" : "apply");
    setErr(undefined);
    try {
      const kind = manifestMode(text);
      setMode(kind);
      const out = await request<ImportResult>("POST", "/" + kind + ":import", {
        raw: text,
        contentType: "application/yaml",
        query: {
          dry_run: dryRun,
          change_set: kind === "metamodel" && target !== ":individual" ? (target ?? draftCode) : undefined,
        },
      });
      setResult(out);
      if (out.applied && !dryRun) {
        message.success("清單已導入");
        if (out.change_set) setParams({ batch: out.change_set.code });
        setRevision((v) => v + 1);
      }
    } catch (e) {
      if (
        e instanceof ApiError &&
        e.status === 422 &&
        e.body &&
        typeof e.body === "object" &&
        "items" in e.body
      )
        setResult(e.body as ImportResult);
      else {
        setResult(undefined);
        setErr(errorText(e));
      }
    } finally {
      setLoading(undefined);
    }
  }
  return (
    <main className="page">
      <PageHeader title={writable ? "清單導入" : "審核批次"} />
      {writable && (
        <section className="panel model-stack">
          <Input.TextArea
            className="mono"
            aria-label="YAML 清單"
            placeholder="貼上元模型或字段映射的 YAML 清單"
            autoSize={{ minRows: 8, maxRows: 22 }}
            value={text}
            disabled={!!loading}
            onChange={(e) => edit(e.target.value)}
          />
          {!text && (
            <Space wrap>
              <span className="muted">填入範例</span>
              <Button size="small" onClick={() => edit(MODEL_SAMPLE)}>
                元模型
              </Button>
              <Button size="small" onClick={() => edit(SAMPLE)}>
                字段映射
              </Button>
            </Space>
          )}
          <div className="toolbar">
            <Button
              disabled={!text.trim() || !!loading}
              icon={<EyeOutlined />}
              loading={loading === "dry"}
              onClick={() => submit(true)}
            >
              預演
            </Button>
            <Button
              type="primary"
              disabled={!text.trim() || !!loading || !!result?.applied}
              icon={<CheckOutlined />}
              loading={loading === "apply"}
              onClick={() => submit(false)}
            >
              導入
            </Button>
            {mode && <Tag>{mode === "metamodel" ? "元模型" : "字段映射"}</Tag>}
          </div>
          {detected === "metamodel" && (
            <details className="form-options" onToggle={(e) => setAdvanced(e.currentTarget.open)}>
              <summary>調整元模型審核方式</summary>
              <Select
                aria-label="元模型審核方式"
                className="ref-select"
                allowClear
                showSearch
                filterOption={false}
                onSearch={setTargetSearch}
                value={target}
                placeholder="自動建立批次"
                onChange={setTarget}
                disabled={!!loading || !!result?.applied}
                options={[{ value: ":individual", label: "逐筆送審" }, ...batchOptions(open.data ?? [])]}
              />
              <ErrorAlert error={open.error} />
            </details>
          )}
        </section>
      )}
      {err && <Alert type="error" showIcon message={err} />}
      {result && (
        <div className="panel" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
          <Space wrap>
            {result.errors ? (
              <Alert
                type="error"
                showIcon
                message={`${result.errors} 條有誤，整批未導入`}
                description={result.detail}
              />
            ) : result.dry_run ? (
              <Alert type="info" showIcon message="預演結果（未落庫）" />
            ) : (
              <Alert type="success" showIcon message="已導入" />
            )}
            {result.created > 0 && <Tag color="success">新增 {result.created}</Tag>}
            {result.updated > 0 && <Tag color="processing">更新 {result.updated}</Tag>}
            {result.unchanged > 0 && <Tag>未變 {result.unchanged}</Tag>}
          </Space>
          {result.warnings?.map((issue) => (
            <Alert
              key={issue.path}
              type="warning"
              showIcon
              message={issue.path}
              description={issue.message}
            />
          ))}
          {result.questions?.map(q=><Alert key={q.field} type="warning" message={q.prompt}/>)}
          {result.expanded && <details><summary>展開的 v2 清單</summary><pre className="model-json">{yaml.dump(result.expanded)}</pre></details>}
          {!!result.items?.length && (
            <Table<ImportRow>
              size="small"
              scroll={{ x: 580 }}
              rowKey={(r) => (mode === "bindings" ? r.index : r.kind + "/" + r.code)}
              pagination={false}
              dataSource={result.items}
              columns={[
                { title: "#", dataIndex: "index", width: 50, hidden: mode === "metamodel" },
                {
                  title: "術語",
                  dataIndex: mode === "metamodel" ? "code" : "term",
                  render: (v) => <span className="mono">{v}</span>,
                },
                {
                  title: "目標",
                  hidden: mode === "metamodel",
                  dataIndex: "target",
                  render: (v) => <span className="mono">{v}</span>,
                },
                {
                  title: "類型",
                  dataIndex: "kind",
                  width: 120,
                  render: (v) =>
                    v === "field_binding"
                      ? "字段綁定"
                      : v === "value_mapping"
                        ? "值映射"
                        : v === "entity_relation"
                          ? "實體關係"
                          : (TERM_TYPE_TEXT[v] ?? v),
                },
                {
                  title: "結果",
                  width: 260,
                  render: (_, r) => (
                    <Space direction="vertical" size={2}>
                      <Tag color={ACTION_TAG[r.action].color}>{ACTION_TAG[r.action].text}</Tag>
                      {r.error && (
                        <span style={{ color: "var(--ant-color-error, #d14343)", fontSize: 12 }}>
                          {r.error}
                        </span>
                      )}
                    </Space>
                  ),
                },
              ]}
            />
          )}
        </div>
      )}
      <BatchReview
        code={params.get("batch") ?? undefined}
        select={(batch) => setParams({ batch }, { replace: true })}
        writable={writable}
        reviewer={reviewer}
        revision={revision}
      />
    </main>
  );
}
