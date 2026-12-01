import { CheckOutlined, EyeOutlined } from "@ant-design/icons";
import { Alert, App, Button, Input, Segmented, Space, Table, Tag } from "antd";
import { useState } from "react";
import { ApiError, request } from "../api/client";
import { errorText } from "../api/hooks";
import type { ManifestItem, ManifestResult } from "../api/types";
import { PageHeader, TERM_TYPE_TEXT } from "../components/common";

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

const MODEL_SAMPLE = `version: 2
domain: ecommerce
entities:
  - code: invoice
    name: 發票
    grain: 每張發票一筆
    attributes:
      - {code: invoice.id, name: 發票編號, kind: identifier, data_type: integer, is_key: true}
      - {code: invoice.amount, name: 發票金額, kind: measure, data_type: decimal}
metrics:
  - {code: invoice_total, name: 發票總額, kind: atomic, measure: invoice.amount, aggregation: sum}
`;

type ImportRow = Omit<ManifestItem, "kind"> & { kind: string; code?: string };
type ImportResult = Omit<ManifestResult, "items"> & {
  items: ImportRow[];
  detail?: string;
  warnings?: { path: string; message: string }[];
};

const ACTION_TAG: Record<ManifestItem["action"], { color: string; text: string }> = {
  create: { color: "success", text: "新增" },
  update: { color: "processing", text: "更新" },
  unchanged: { color: "default", text: "未變" },
  error: { color: "error", text: "錯誤" },
};

/**
 * 清單導入頁支援元模型與字段映射，可預演變動，再正式套用。
 * 任意一條出錯時整批不落庫，後端返回 422 和逐條結果，這裡統一展示。
 */
export default function ImportPage({ writable, reviewer }: { writable: boolean; reviewer: boolean }) {
  const { message } = App.useApp();
  const [mode, setMode] = useState<"bindings" | "metamodel">("bindings");
  const [drafts, setDrafts] = useState({ bindings: SAMPLE, metamodel: MODEL_SAMPLE });
  const text = drafts[mode];
  const [batch, setBatch] = useState("");
  const [reviewNote, setReviewNote] = useState("");
  const [batchState, setBatchState] = useState("");
  /** 在同一清單頁查看或推進批次，將審核意見送入批次記錄。 */
  async function reviewBatch(action: string) {
    try {
      const root = "/change-sets/" + encodeURIComponent(batch);
      const state = action
        ? await request<{ state: string }>("POST", root + ":" + action, { json: { comment: reviewNote } })
        : await request<{ state: string }>("GET", root);
      setBatchState(state.state);
      setErr(undefined);
    } catch (e) {
      setErr(errorText(e));
    }
  }
  const [result, setResult] = useState<ImportResult>();
  const [err, setErr] = useState<string>();
  const [loading, setLoading] = useState<"dry" | "apply">();

  /** 提交清單；dryRun 為 true 時只返回執行計劃。 */
  const submit = async (dryRun: boolean) => {
    setLoading(dryRun ? "dry" : "apply");
    setErr(undefined);
    try {
      const r = await request<ImportResult>("POST", `/${mode}:import`, {
        raw: text,
        contentType: "application/yaml",
        query: { dry_run: dryRun, change_set: mode === "metamodel" && batch ? batch : undefined },
      });
      setResult(r);
      if (r.applied) message.success(`已導入：新增 ${r.created}，更新 ${r.updated}`);
    } catch (e) {
      // 422 的響應體就是逐條結果
      if (
        e instanceof ApiError &&
        e.status === 422 &&
        e.body &&
        typeof e.body === "object" &&
        "items" in e.body
      ) {
        setResult(e.body as ImportResult);
      } else {
        setResult(undefined);
        setErr(errorText(e));
      }
    } finally {
      setLoading(undefined);
    }
  };

  return (
    <div className="page">
      <PageHeader title="清單導入" />
      <Segmented
        disabled={!!loading}
        aria-label="清單類型"
        options={[
          { value: "bindings", label: "字段映射" },
          { value: "metamodel", label: "元模型" },
        ]}
        value={mode}
        onChange={(v) => {
          setMode(v as typeof mode);
          setResult(undefined);
          setErr(undefined);
        }}
      />
      <div className="panel" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        {mode === "metamodel" && (
          <div className="toolbar">
            <Input
              aria-label="變更集編碼"
              placeholder="變更集編碼（選填）"
              value={batch}
              onChange={(e) => {
                setBatch(e.target.value);
                setBatchState("");
              }}
            />
            <Button disabled={!batch} onClick={() => reviewBatch("")}>
              查看狀態
            </Button>
          </div>
        )}
        {mode === "metamodel" && batch && (
          <div className="toolbar">
            <Input
              aria-label="審核意見"
              placeholder="審核意見"
              value={reviewNote}
              onChange={(e) => setReviewNote(e.target.value)}
            />
            {batchState && <Tag>{batchState}</Tag>}
            <Button disabled={!writable} onClick={() => reviewBatch("submit")}>
              整批送審
            </Button>
            {reviewer && (
              <>
                <Button onClick={() => reviewBatch("approve")}>核准</Button>
                <Button onClick={() => reviewBatch("reject")}>駁回</Button>
              </>
            )}
          </div>
        )}
        <Input.TextArea
          className="mono"
          value={text}
          aria-label="YAML 清單"
          disabled={!!loading}
          onChange={(e) => {
            setDrafts({ ...drafts, [mode]: e.target.value });
            setResult(undefined);
            setErr(undefined);
          }}
          autoSize={{ minRows: 14, maxRows: 28 }}
        />
        <div className="toolbar">
          <Button
            disabled={!writable || loading === "apply"}
            icon={<EyeOutlined />}
            loading={loading === "dry"}
            onClick={() => submit(true)}
          >
            預演（dry-run）
          </Button>
          <Button
            disabled={!writable || loading === "dry"}
            type="primary"
            icon={<CheckOutlined />}
            loading={loading === "apply"}
            onClick={() => submit(false)}
          >
            導入
          </Button>
          <span className="muted" style={{ fontSize: 12 }}>
            {mode === "metamodel"
              ? "新對象會儲存為草稿，已發布術語的變更會進入待審修訂。"
              : "字段綁定按術語、字段與角色匹配，值映射按術語與字段匹配。"}
          </span>
        </div>
      </div>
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
            <Tag color="success">新增 {result.created}</Tag>
            <Tag color="processing">更新 {result.updated}</Tag>
            <Tag>未變 {result.unchanged}</Tag>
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
          <Table<ImportRow>
            size="small"
            rowKey={(r) => (mode === "bindings" ? r.index : r.kind + "/" + r.code)}
            pagination={false}
            dataSource={result.items}
            columns={[
              { title: "#", dataIndex: "index", width: 50 },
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
        </div>
      )}
    </div>
  );
}
