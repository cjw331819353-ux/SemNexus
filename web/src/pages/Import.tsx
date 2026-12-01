import { CheckOutlined, EyeOutlined } from "@ant-design/icons";
import { Alert, App, Button, Input, Space, Table, Tag } from "antd";
import { useState } from "react";
import { ApiError, request } from "../api/client";
import { errorText } from "../api/hooks";
import type { ManifestItem, ManifestResult } from "../api/types";
import { PageHeader } from "../components/common";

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

const ACTION_TAG: Record<ManifestItem["action"], { color: string; text: string }> = {
  create: { color: "success", text: "新增" },
  update: { color: "processing", text: "更新" },
  unchanged: { color: "default", text: "未變" },
  error: { color: "error", text: "錯誤" },
};

/**
 * 映射導入頁：粘貼 YAML 清單，先預演查看計劃，再正式導入。
 * 任意一條出錯時整批不落庫，後端返回 422 和逐條結果，這裡統一展示。
 */
export default function ImportPage() {
  const { message } = App.useApp();
  const [text, setText] = useState(SAMPLE);
  const [result, setResult] = useState<ManifestResult>();
  const [err, setErr] = useState<string>();
  const [loading, setLoading] = useState<"dry" | "apply">();

  /** 提交清單；dryRun 為 true 時只返回執行計劃。 */
  const submit = async (dryRun: boolean) => {
    setLoading(dryRun ? "dry" : "apply");
    setErr(undefined);
    try {
      const r = await request<ManifestResult>("POST", "/bindings:import", {
        raw: text,
        contentType: "application/yaml",
        query: { dry_run: dryRun },
      });
      setResult(r);
      if (r.applied) message.success(`已導入：新增 ${r.created}，更新 ${r.updated}`);
    } catch (e) {
      // 422 的響應體就是逐條結果
      if (e instanceof ApiError && e.status === 422 && e.body && typeof e.body === "object" && "items" in e.body) {
        setResult(e.body as ManifestResult);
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
      <PageHeader title="映射導入" desc="以聲明式清單批量維護「術語 → 表字段 / API 字段」的映射；冪等，可重複導入" />
      <div className="panel" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <Input.TextArea className="mono" value={text} onChange={(e) => setText(e.target.value)} autoSize={{ minRows: 14, maxRows: 28 }} />
        <div className="toolbar">
          <Button icon={<EyeOutlined />} loading={loading === "dry"} onClick={() => submit(true)}>
            預演（dry-run）
          </Button>
          <Button type="primary" icon={<CheckOutlined />} loading={loading === "apply"} onClick={() => submit(false)}>
            導入
          </Button>
          <span className="muted" style={{ fontSize: 12 }}>
            字段綁定按（術語, 字段, role）匹配，值映射按（術語, 字段）匹配；已存在則更新
          </span>
        </div>
      </div>
      {err && <Alert type="error" showIcon message={err} />}
      {result && (
        <div className="panel" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
          <Space wrap>
            {result.errors ? (
              <Alert type="error" showIcon message={`${result.errors} 條有誤，整批未導入`} />
            ) : result.dry_run ? (
              <Alert type="info" showIcon message="預演結果（未落庫）" />
            ) : (
              <Alert type="success" showIcon message="已導入" />
            )}
            <Tag color="success">新增 {result.created}</Tag>
            <Tag color="processing">更新 {result.updated}</Tag>
            <Tag>未變 {result.unchanged}</Tag>
          </Space>
          <Table<ManifestItem>
            size="small"
            rowKey="index"
            pagination={false}
            dataSource={result.items}
            columns={[
              { title: "#", dataIndex: "index", width: 50 },
              { title: "術語", dataIndex: "term", render: (v) => <span className="mono">{v}</span> },
              { title: "目標", dataIndex: "target", render: (v) => <span className="mono">{v}</span> },
              { title: "類型", dataIndex: "kind", width: 120, render: (v) => (v === "field_binding" ? "字段綁定" : "值映射") },
              {
                title: "結果",
                width: 260,
                render: (_, r) => (
                  <Space direction="vertical" size={2}>
                    <Tag color={ACTION_TAG[r.action].color}>{ACTION_TAG[r.action].text}</Tag>
                    {r.error && <span style={{ color: "var(--ant-color-error, #d14343)", fontSize: 12 }}>{r.error}</span>}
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
