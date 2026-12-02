import { Alert, Card, Space, Tag, Tooltip, Typography } from "antd";
import type { ReactNode } from "react";
import type { BindingTarget, FieldBinding, TermStatus, ValueMapping } from "../api/types";
import { errorText } from "../api/hooks";

/** 頁面標題區：標題 + 說明 + 右側操作。 */
export function PageHeader(props: { title: string; desc?: ReactNode; extra?: ReactNode }) {
  return (
    <div className="page-head">
      <div>
        <h1 className="page-title">{props.title}</h1>
        {props.desc && <div className="page-desc">{props.desc}</div>}
      </div>
      {props.extra && <Space wrap>{props.extra}</Space>}
    </div>
  );
}

/** KPI 卡片：數值大而醒目，標籤與提示弱化。 */
export function StatCard(props: { label: string; value: ReactNode; hint?: ReactNode; accent?: string }) {
  return (
    <Card styles={{ body: { gap: 6 } }}>
      <div className="kpi-label">{props.label}</div>
      <div className="kpi-value" style={props.accent ? { color: props.accent } : undefined}>
        {props.value}
      </div>
      {props.hint && <div className="kpi-hint">{props.hint}</div>}
    </Card>
  );
}

/** 請求錯誤提示。 */
export function ErrorAlert({ error }: { error: unknown }) {
  if (!error) return null;
  return <Alert type="error" showIcon message={errorText(error)} />;
}

const STATUS_META: Record<TermStatus, { color: string; text: string }> = {
  draft: { color: "default", text: "草稿" },
  in_review: { color: "processing", text: "審核中" },
  published: { color: "success", text: "已發布" },
  deprecated: { color: "warning", text: "已廢棄" },
};

/** 術語生命週期狀態標籤。 */
export function TermStatusTag({ status }: { status: TermStatus }) {
  const m = STATUS_META[status] ?? { color: "default", text: status };
  return <Tag color={m.color}>{m.text}</Tag>;
}

export const TERM_TYPE_TEXT: Record<string, string> = {
  metric: "指標",
  dimension: "維度",
  attribute: "屬性",
  dim_value: "維度取值",
  entity: "實體",
  rule: "規則",
  time_expr: "時間",
  hierarchy: "層級", model: "語義模型",
  concept: "概念",
};

/** 同步 / 連接狀態標籤：成功、失敗、未同步三種狀態色相分明。 */
export function SyncTag({ status }: { status: string | null }) {
  if (status === "success") return <Tag color="success">同步成功</Tag>;
  if (status === "failed") return <Tag color="error">同步失敗</Tag>;
  if (status === "running") return <Tag color="processing">同步中</Tag>;
  return <Tag>未同步</Tag>;
}

/** 綁定目標類型標籤：表 / 視圖 / API。 */
export function KindTag({ kind }: { kind: string }) {
  if (kind === "api") return <Tag color="cyan">API</Tag>;
  if (kind === "view") return <Tag color="purple">視圖</Tag>;
  return <Tag color="geekblue">表</Tag>;
}

/** 綁定目標的一行描述：表字段顯示 dataset.field，API 顯示 METHOD path + 字段位置。 */
function TargetText({ t }: { t: BindingTarget }) {
  if (t.dataset_kind === "api") {
    return (
      <Tooltip title={t.json_path ? `JSONPath：${t.json_path}` : undefined}>
        <span className="mono">
          {t.api?.method} {t.api?.path} · {t.field}
        </span>
      </Tooltip>
    );
  }
  return <span className="mono">{t.dataset_ref}.{t.field}</span>;
}

/** 字段綁定一行展示。 */
export function FieldBindingLine({ b }: { b: FieldBinding }) {
  return (
    <div className="binding-line">
      <KindTag kind={b.dataset_kind} />
      <TargetText t={b} />
      <Tag bordered={false}>{b.role}</Tag>
      {b.expression && <Typography.Text code>{b.expression}</Typography.Text>}
      {b.filter && <span className="muted">WHERE {b.filter}</span>}
    </div>
  );
}

/** 值映射一行展示。 */
export function ValueMappingLine({ v }: { v: ValueMapping }) {
  return (
    <div className="binding-line">
      <KindTag kind={v.dataset_kind} />
      <TargetText t={v} />
      <Tag bordered={false}>{v.operator}</Tag>
      <Typography.Text code>{JSON.stringify(v.values)}</Typography.Text>
    </div>
  );
}

/** 格式化時間為本地短格式。 */
export function fmtTime(s: string | null | undefined): string {
  return s ? new Date(s).toLocaleString("zh-TW", { hour12: false }) : "—";
}

/** 展開包住無效欄位的選填區塊，讓使用者可以直接看到並修正第一個錯誤。 */
export function revealFormErrors() {
  requestAnimationFrame(() => {
    const errors = document.querySelectorAll<HTMLElement>(".ant-form-item-has-error");
    for (const error of errors) {
      let section = error.closest("details");
      while (section) {
        section.open = true;
        section = section.parentElement?.closest("details") ?? null;
      }
    }
    errors[0]?.querySelector<HTMLElement>("input, textarea, [role=combobox]")?.focus();
  });
}
