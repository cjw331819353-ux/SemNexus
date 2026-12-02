import { useEffect } from "react";
import { Button, Checkbox, Form, Input, InputNumber, Select, Switch } from "antd";
import { MinusCircleOutlined, PlusOutlined } from "@ant-design/icons";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import { modelTerms, refCode, type Condition, type EntityModel, type InputSpec } from "../api/metamodel";
import type { Dataset, Term, TermType } from "../api/types";
import { ErrorAlert } from "./common";

const TITLES: Record<string, string> = {
  atomic: "原子",
  comparison: "週期比較",
  first: "期初",
  last: "期末",
  derived: "派生",
  composite: "複合",
  identifier: "識別碼",
  dimension: "維度",
  measure: "度量",
  time: "時間",
  descriptive: "描述",
  filter: "篩選",
  constraint: "約束",
  string: "文字",
  integer: "整數",
  decimal: "小數",
  boolean: "布林",
  date: "日期",
  datetime: "日期時間",
  day: "日",
  week: "週",
  month: "月",
  quarter: "季",
  year: "年",
  sum: "加總",
  count: "計數",
  count_distinct: "不重複計數",
  avg: "平均",
  min: "最小值",
  max: "最大值",
  additive: "可加總",
  semi_additive: "半可加總",
  non_additive: "不可加總",
  higher_better: "愈高愈好",
  lower_better: "愈低愈好",
  neutral: "中性",
  error: "錯誤",
  warning: "警告",
  eq: "等於",
  ne: "不等於",
  in: "屬於",
  not_in: "不屬於",
  between: "介於",
  like: "符合樣式",
  is_null: "為空",
  not_null: "有值",
  attr: "比較屬性",
  term: "維度取值",
  and: "全部符合（AND）",
  or: "任一符合（OR）",
  not: "反向（NOT）",
};
const GRAINS = ["day", "week", "month", "quarter", "year"];
const NUMERIC = ["integer", "decimal", "currency", "percentage"];
const DATES = ["date", "datetime", "timestamp"];
const ATTRS: TermType[] = ["attribute", "dimension"];

/** 以中文名稱呈現枚舉，保留後端編碼作為實際值。 */
export function modelLabel(code?: string | null) {
  return code ? (TITLES[code] ?? code) : "—";
}

/** 依對象類型提供可搜尋的跨域引用，包含尚在撰寫、可於後續送審的草稿。 */
export function refOptions(terms: Term[], types: TermType[]) {
  return terms
    .filter((t) => types.includes(t.term_type))
    .map((t) => ({ value: refCode(t), label: `${t.name} · ${refCode(t)}` }));
}

/** 清單只含摘要。只為被選中的屬性讀取定義，避免候選詞庫的逐筆請求。 */
function useAttributeType(terms: Term[] | undefined, ref?: string | null) {
  const attr = terms?.find((t) => refCode(t) === ref);
  const detail = useQuery(() => (attr && !attr.spec ? api.get<Term>("/terms/" + attr.id) : null), [attr?.id]);
  return attr?.spec?.data_type ?? (detail.data?.id === attr?.id ? detail.data?.spec?.data_type : undefined);
}

/** 條件樹切換節點形狀時給出可編輯的初始子節點。 */
function makeCondition(kind: string): Condition<string> {
  const leaf = { attr: "", op: "eq", values: [""] };
  switch (kind) {
    case "and":
      return { and: [leaf] };
    case "or":
      return { or: [leaf] };
    case "not":
      return { not: leaf };
    case "term":
      return { term: "" };
    default:
      return leaf;
  }
}

/** 切換比較操作時保留適用的值，按運算符需求補齊或清空。 */
function conditionValues(op: string, values: NonNullable<Condition<string>["values"]> = []) {
  if (op === "is_null" || op === "not_null") return [];
  if (op === "between") return [values[0] ?? "", values[1] ?? ""];
  if (op === "in" || op === "not_in") return values.length ? values : [""];
  return [values[0] ?? ""];
}

/** 遞迴編輯條件組、反向條件及比較值，每個純量保留自己的資料型別。 */
function ConditionNode({
  value,
  terms,
  onChange,
}: {
  value: Condition<string>;
  terms: Term[];
  onChange: (c: Condition<string>) => void;
}) {
  const kind = value.and
    ? "and"
    : value.or
      ? "or"
      : value.not
        ? "not"
        : value.term !== undefined
          ? "term"
          : "attr";
  const dataType = useAttributeType(terms, value.attr);
  const literal = !dataType
    ? undefined
    : NUMERIC.includes(dataType)
      ? "number"
      : dataType === "boolean"
        ? "boolean"
        : "string";
  const children = value.and ?? value.or;
  const vals = value.values ?? [];
  const multiple = value.op === "in" || value.op === "not_in";
  const options = (codes: string[]) => codes.map((v) => ({ value: v, label: modelLabel(v) }));
  /** 只替換目前位置，保留同層其他比較值。 */
  function setValue(index: number, next: string | number | boolean | { param: string }) {
    onChange({ ...value, values: vals.map((v, i) => (i === index ? next : v)) });
  }
  return (
    <div className="condition-node">
      <div className="toolbar">
        <Select
          aria-label="條件種類"
          value={kind}
          options={options(["attr", "term", "and", "or", "not"])}
          onChange={(v) => onChange(makeCondition(v))}
        />
        {(kind === "term" || kind === "attr") && (
          <Select
            aria-label={kind === "term" ? "維度取值" : "比較屬性"}
            className="ref-select"
            showSearch
            optionFilterProp="label"
            placeholder="選擇術語"
            options={refOptions(terms, kind === "term" ? ["dim_value"] : ATTRS)}
            value={(kind === "term" ? value.term : value.attr) || undefined}
            onChange={(v) => onChange({ ...value, [kind]: v })}
          />
        )}
        {kind === "attr" && (
          <Select
            aria-label="比較方式"
            value={value.op}
            options={options(
              [
                "eq",
                "ne",
                "ge",
                "gt",
                "le",
                "lt",
                "in",
                "not_in",
                "between",
                "like",
                "is_null",
                "not_null",
              ].filter((op) => op !== "like" || !dataType || dataType === "string" || value.op === op),
            )}
            onChange={(op) => onChange({ ...value, op, values: conditionValues(op, vals) })}
          />
        )}
      </div>
      {children && (
        <>
          {children.map((c, i) => (
            <div className="condition-child" key={i}>
              <ConditionNode
                terms={terms}
                value={c}
                onChange={(next) =>
                  onChange({ [kind]: children.map((child, n) => (n === i ? next : child)) })
                }
              />
              {children.length > 1 && (
                <Button
                  aria-label="移除子條件"
                  icon={<MinusCircleOutlined />}
                  onClick={() => onChange({ [kind]: children.filter((_, n) => n !== i) })}
                />
              )}
            </div>
          ))}
          <Button
            icon={<PlusOutlined />}
            onClick={() => onChange({ [kind]: [...children, makeCondition("attr")] })}
          >
            加入子條件
          </Button>
        </>
      )}
      {kind === "attr" && value.attr && (
        <details className="form-options">
          <summary>指定關係路徑</summary>
          <Form.Item label="關係路徑">
            <Select
              mode="tags"
              open={false}
              value={value.via ?? []}
              onChange={(via) => onChange({ ...value, via: via.length ? via : undefined })}
            />
          </Form.Item>
        </details>
      )}
      {value.not && <ConditionNode value={value.not} terms={terms} onChange={(not) => onChange({ not })} />}
      {kind === "attr" &&
        vals.map((v, i) => (
          <div key={i} className="toolbar">
            {literal ? (
              <Button
                size="small"
                type="link"
                onClick={() => setValue(i, typeof v === "object" ? "" : { param: "" })}
              >
                {typeof v === "object" ? "改填固定值" : "改用規則參數"}
              </Button>
            ) : (
              <Select
                aria-label="取值型別"
                value={typeof v === "object" ? "param" : typeof v}
                options={[
                  { value: "string", label: "文字" },
                  { value: "number", label: "數值" },
                  { value: "boolean", label: "布林" },
                  { value: "param", label: "參數" },
                ]}
                onChange={(type) =>
                  setValue(
                    i,
                    type === "param"
                      ? { param: "" }
                      : type === "number"
                        ? Number(v) || 0
                        : type === "boolean"
                          ? v === true || v === "true"
                          : String(v),
                  )
                }
              />
            )}
            {typeof v === "object" ? (
              <Input
                aria-label="參數編碼"
                value={v.param}
                onChange={(e) => setValue(i, { param: e.target.value })}
              />
            ) : literal === "number" || (!literal && typeof v === "number") ? (
              <InputNumber
                aria-label="數值"
                precision={dataType === "integer" ? 0 : undefined}
                value={typeof v === "number" ? v : null}
                onChange={(n) => setValue(i, n ?? "")}
              />
            ) : literal === "boolean" || (!literal && typeof v === "boolean") ? (
              <Select
                aria-label="布林值"
                value={typeof v === "boolean" ? String(v) : undefined}
                options={[
                  { value: "true", label: "true" },
                  { value: "false", label: "false" },
                ]}
                onChange={(v) => setValue(i, v === "true")}
              />
            ) : (
              <Input
                aria-label={`條件值 ${i + 1}`}
                className="ref-select"
                value={String(v)}
                onChange={(e) => setValue(i, e.target.value)}
              />
            )}
            {multiple && vals.length > 1 && (
              <Button
                aria-label="移除取值"
                icon={<MinusCircleOutlined />}
                onClick={() => onChange({ ...value, values: vals.filter((_, n) => n !== i) })}
              />
            )}
          </div>
        ))}
      {multiple && <Button onClick={() => onChange({ ...value, values: [...vals, ""] })}>加入取值</Button>}
    </div>
  );
}

/** 新建結構化定義時提供合法的種類，草稿可稍後補齊依賴。 */
function initialSpec(type: TermType): InputSpec {
  if (type === "metric") return { kind: "atomic" };
  if (type === "rule") return { kind: "filter", condition: makeCondition("attr") };
  if (type === "attribute" || type === "dimension")
    return { kind: type === "dimension" ? "dimension" : "identifier" };
  return {};
}

/** 屬性、層級與模型在送審時必須具備結構，因此在選擇類型時直接開啟。 */
export function requiredModelSpec(type?: TermType) {
  return type === "attribute" || type === "hierarchy" || type === "model" ? initialSpec(type) : null;
}

/** 依術語類型編輯 spec，從管理 API 取得術語及數據集選項。切換指標類型時移除舊類型專用字段。 */
export function ModelFields({
  type,
  value,
  entity,
  termId,
  onChange,
}: {
  type: TermType;
  entity?: string;
  termId?: number;
  value?: InputSpec | null;
  onChange: (s: InputSpec | null) => void;
}) {
  const terms = useQuery(() => (value ? modelTerms() : null), [!!value]);
  const measureType = useAttributeType(
    terms.data,
    type === "metric" && value?.kind === "atomic" ? value.measure : undefined,
  );
  const datasets = useQuery(
    () => (value && type === "entity" ? api.get<Dataset[]>("/datasets") : null),
    [!!value, type],
  );
  const owned = useQuery(
    () =>
      value && type === "entity" && termId ? api.get<EntityModel>("/entities/" + termId + "/model") : null,
    [!!value, type, termId],
  );
  const attrs = owned.data?.entity.id === termId ? owned.data?.attributes : undefined;
  const times = attrs?.filter((a) => a.spec?.kind === "time");
  const soleTime = times?.length === 1 ? refCode(times[0]) : undefined;
  const anchor =
    value?.temporal_mode === "event"
      ? "event_time_attr"
      : value?.temporal_mode === "snapshot"
        ? "snapshot_time_attr"
        : undefined;
  // 事件或快照只有一個合法的時間屬性時使用它；有效起迄仍需區分兩個業務角色。
  useEffect(() => {
    if (type === "entity" && value && anchor && soleTime && !value[anchor])
      onChange({ ...value, [anchor]: soleTime });
  }, [type, value, anchor, soleTime, onChange]);
  if (!["model", "hierarchy", "concept", "entity", "attribute", "dimension", "metric", "rule"].includes(type))
    return null;
  const spec = value ?? {};
  const set = (key: keyof InputSpec, v: unknown) => {
    const next = { ...spec, [key]: v };
    if (key === "kind" && type === "attribute") {
      if (v !== "identifier") delete next.is_key;
      if (v !== "time") delete next.time_grains;
      if (v === "time" && !DATES.includes(next.data_type ?? "")) delete next.data_type;
      if (v !== "derived") delete next.expression;
    }
    if (key === "kind" && type === "rule" && v === "filter") delete next.severity;
    onChange(next);
  };
  /** 根據字段建立可搜尋的枚舉或引用選擇器。 */
  function select(
    label: string,
    key: keyof InputSpec,
    options: { value: string; label: string }[],
    multi = false,
  ) {
    return (
      <Form.Item label={label}>
        <Select
          aria-label={label}
          placeholder={key === "additivity" ? "依指標口徑推導" : undefined}
          showSearch
          allowClear
          optionFilterProp="label"
          mode={multi ? "multiple" : undefined}
          value={spec[key] ?? undefined}
          options={options}
          onChange={(v) => set(key, v)}
        />
      </Form.Item>
    );
  }
  const choices = (label: string, field: keyof InputSpec, codes: string[], multi = false) =>
    select(
      label,
      field,
      codes.map((v) => ({ value: v, label: modelLabel(v) })),
      multi,
    );
  const refs = (label: string, field: keyof InputSpec, types: TermType[], multi = false) =>
    select(label, field, refOptions(terms.data ?? [], types), multi);
  /** 實體的顯示及時間欄位只能取自其下屬屬性，單一必要錨點直接顯示名稱。 */
  function ownedAttr(
    label: string,
    field: "display_attr" | "event_time_attr" | "snapshot_time_attr" | "valid_from_attr" | "valid_to_attr",
  ) {
    const list = field === "display_attr" ? attrs : times;
    if (field === anchor && soleTime && (!spec[field] || spec[field] === soleTime))
      return <Form.Item label={label}>{times?.[0].name}</Form.Item>;
    if (!list?.length && !spec[field]) return null;
    return select(label, field, refOptions(list ?? [], ATTRS));
  }
  const text = (label: string, field: keyof InputSpec, hint?: string) => (
    <Form.Item label={label}>
      <Input
        aria-label={label}
        value={String(spec[field] ?? "")}
        placeholder={hint}
        onChange={(e) => set(field, e.target.value || undefined)}
      />
    </Form.Item>
  );
  /** 以表單驗證結構化值，僅將可解析的內容寫入 spec。 */
  function jsonField(label: string, key: keyof InputSpec, allowText = false) {
    const original = spec[key];
    const parse = (v: string) =>
      !v?.trim() ? undefined : allowText && !v.trim().startsWith("{") ? v : JSON.parse(v);
    return (
      <Form.Item
        key={key}
        name={["model_json", key]}
        label={label}
        preserve={false}
        initialValue={
          typeof original === "string" ? original : original == null ? "" : JSON.stringify(original, null, 2)
        }
        rules={[
          {
            validator: async (_, v) => {
              try {
                parse(v);
              } catch {
                throw new Error("請輸入有效的 JSON");
              }
            },
          },
        ]}
      >
        <Input.TextArea
          autoSize
          onChange={(e) => {
            try {
              set(key, parse(e.target.value));
            } catch {
              /* 保留編輯中的文字，交由表單標示。 */
            }
          }}
        />
      </Form.Item>
    );
  }
  return (
    <section className="model-section">
      <div className="toolbar">
        {value ? (
          <>
            <strong>模型定義</strong>
            {!entity && !requiredModelSpec(type) && (
              <Button type="link" size="small" onClick={() => onChange(null)}>
                移除模型定義
              </Button>
            )}
          </>
        ) : (
          <Button onClick={() => onChange(initialSpec(type))}>加入模型定義</Button>
        )}
      </div>
      {value && (
        <>
          <ErrorAlert error={terms.error ?? datasets.error ?? owned.error} />
          <div className="model-fields">
            {type === "model" && (
              <>
                {choices("模型種類", "model_kind", ["analytical", "entity"])}
                {refs("事實實體", "fact_entity", ["entity"])}
                {refs("模型指標", "metrics", ["metric"], true)}
                {jsonField("角色與路徑", "roles")}
                {jsonField("維度與操作矩陣", "dimensions")}
              </>
            )}
            {type === "hierarchy" && (
              <>
                <Form.Item label="層級順序（由粗至細）">
                  <Select
                    mode="multiple"
                    aria-label="層級順序（由粗至細）"
                    showSearch
                    optionFilterProp="label"
                    value={(spec.levels ?? []).map((level) => level.attr)}
                    options={refOptions(terms.data ?? [], ATTRS)}
                    onChange={(attrs: string[]) =>
                      set(
                        "levels",
                        attrs.map((attr) => spec.levels?.find((level) => level.attr === attr) ?? { attr }),
                      )
                    }
                  />
                </Form.Item>
                <details className="form-options">
                  <summary>顯示名稱與層級檢查</summary>
                  {spec.levels?.map((level) => (
                    <Form.Item key={level.attr} label={level.attr + " 的顯示欄位"}>
                      <Select
                        allowClear
                        showSearch
                        optionFilterProp="label"
                        value={level.label_attr}
                        options={refOptions(terms.data ?? [], ATTRS)}
                        onChange={(label_attr) =>
                          set(
                            "levels",
                            spec.levels?.map((v) => (v.attr === level.attr ? { ...v, label_attr } : v)),
                          )
                        }
                      />
                    </Form.Item>
                  ))}
                  <Form.Item label="檢查一子一父">
                    <Switch checked={spec.strict ?? true} onChange={(v) => set("strict", v)} />
                  </Form.Item>
                </details>
              </>
            )}
            {type === "concept" && (
              <>
                {choices("概念類別", "concept_kind", [
                  "object",
                  "event",
                  "state",
                  "classification",
                  "quantitative",
                  "process",
                  "abstract",
                ])}
                <details className="form-options">
                  <summary>定義來源、範圍與例子</summary>
                  {text("定義來源", "definition_source")}
                  {jsonField("納入條件", "inclusion", true)}
                  {jsonField("排除條件", "exclusion", true)}
                  {(["positive_examples", "negative_examples"] as const).map((k) => (
                    <Form.Item key={k} label={k === "positive_examples" ? "正例" : "反例"}>
                      <Select mode="tags" open={false} value={spec[k] ?? []} onChange={(v) => set(k, v)} />
                    </Form.Item>
                  ))}
                </details>
              </>
            )}
            {type === "entity" && (
              <>
                {choices("實體類別", "entity_kind", [
                  "master",
                  "transaction",
                  "event",
                  "reference",
                  "snapshot",
                  "association",
                  "virtual",
                ])}
                {choices("時間模式", "temporal_mode", ["static", "event", "effective_dated", "snapshot"])}
                {(spec.temporal_mode === "event" || spec.event_time_attr) &&
                  ownedAttr("事件時間", "event_time_attr")}
                {(spec.temporal_mode === "snapshot" || spec.snapshot_time_attr) &&
                  ownedAttr("快照時間", "snapshot_time_attr")}
                {(spec.temporal_mode === "effective_dated" || spec.valid_from_attr) &&
                  ownedAttr("有效起日", "valid_from_attr")}
                {(spec.temporal_mode === "effective_dated" || spec.valid_to_attr) &&
                  ownedAttr("有效迄日", "valid_to_attr")}
                {(anchor || spec.temporal_mode === "effective_dated") && !owned.loading && !times?.length && (
                  <p className="muted">可在實體模型加入時間屬性後指定時間欄位。</p>
                )}
                <details className="form-options">
                  <summary>顯示、時區與備用鍵</summary>
                  {ownedAttr("展示屬性", "display_attr")}
                  {text("時區", "timezone")}
                  {jsonField("備用鍵（JSON）", "alternate_keys")}
                  <Form.Item label="抽象實體">
                    <Switch checked={spec.abstract} onChange={(v) => set("abstract", v)} />
                  </Form.Item>
                </details>
                {text("粒度", "grain", "每筆資料代表的對象")}
                {select(
                  "主數據集",
                  "primary_dataset",
                  (datasets.data ?? []).map((d) => ({ value: d.ref, label: d.ref })),
                )}
              </>
            )}
            {(type === "attribute" || type === "dimension") && (
              <>
                {!entity && refs("所屬實體", "entity", ["entity"])}
                {type === "attribute" &&
                  choices("屬性種類", "kind", [
                    "identifier",
                    "dimension",
                    "measure",
                    "time",
                    "descriptive",
                    "derived",
                  ])}
                {choices(
                  "資料型別",
                  "data_type",
                  [
                    "string",
                    "integer",
                    "decimal",
                    "boolean",
                    "date",
                    "datetime",
                    "timestamp",
                    "currency",
                    "percentage",
                  ].filter((v) => spec.kind !== "time" || DATES.includes(v) || v === spec.data_type),
                )}
                {spec.kind === "derived" && text("衍生公式", "expression")}
                {(spec.kind === "time" || !!spec.time_grains?.length) &&
                  choices("時間粒度", "time_grains", GRAINS, true)}
                {(spec.kind === "identifier" || spec.is_key) && (
                  <Form.Item label="主鍵">
                    <Checkbox checked={spec.is_key} onChange={(e) => set("is_key", e.target.checked)}>
                      作為實體主鍵
                    </Checkbox>
                  </Form.Item>
                )}
                <details className="form-options">
                  <summary>值域、單位、格式與治理</summary>
                  {text("單位", "unit")}
                  {choices("敏感等級", "sensitivity", ["public", "internal", "confidential", "restricted"])}
                  {choices("允許操作", "capabilities", ["filter", "group", "sort"], true)}
                  {text("業務角色", "semantic_role")}
                  {text("展示格式", "display_format")}
                  {jsonField("值域（JSON）", "value_domain")}
                  <Form.Item label="可為空">
                    <Select
                      allowClear
                      value={spec.nullable == null ? undefined : String(spec.nullable)}
                      options={[
                        { value: "true", label: "允許" },
                        { value: "false", label: "禁止" },
                      ]}
                      onChange={(v) => set("nullable", v == null ? undefined : v === "true")}
                    />
                  </Form.Item>
                  <Form.Item label="多值">
                    <Switch checked={spec.multi_valued} onChange={(v) => set("multi_valued", v)} />
                  </Form.Item>
                  {(NUMERIC.includes(spec.data_type ?? "") ||
                    spec.precision != null ||
                    spec.scale != null) && (
                    <>
                      <Form.Item label="總位數">
                        <InputNumber
                          min={0}
                          precision={0}
                          value={spec.precision}
                          onChange={(v) => set("precision", v)}
                        />
                      </Form.Item>
                      <Form.Item label="小數位數">
                        <InputNumber
                          min={0}
                          precision={0}
                          value={spec.scale}
                          onChange={(v) => set("scale", v)}
                        />
                      </Form.Item>
                    </>
                  )}
                </details>
              </>
            )}
            {type === "metric" && (
              <>
                <Form.Item label="指標種類">
                  <Select
                    aria-label="指標種類"
                    value={spec.kind}
                    options={["atomic", "derived", "composite", "comparison"].map((v) => ({
                      value: v,
                      label: modelLabel(v),
                    }))}
                    onChange={(kind) => {
                      const {
                        measure,
                        aggregation,
                        base,
                        time_period,
                        modifiers,
                        formula,
                        comparison,
                        ratio,
                        ...common
                      } = spec;
                      onChange({ ...common, kind });
                    }}
                  />
                </Form.Item>
                {spec.kind === "atomic" && (
                  <>
                    {refs("度量屬性", "measure", ATTRS)}
                    {choices(
                      "聚合方式",
                      "aggregation",
                      ["sum", "count", "count_distinct", "avg", "min", "max", "first", "last"].filter(
                        (op) =>
                          !measureType ||
                          op === spec.aggregation ||
                          !["sum", "avg", "min", "max"].includes(op) ||
                          NUMERIC.includes(measureType) ||
                          (["min", "max"].includes(op) && DATES.includes(measureType)),
                      ),
                    )}
                  </>
                )}
                {spec.kind === "derived" && (
                  <>
                    {refs("基礎指標", "base", ["metric"])}
                    {refs("時間週期", "time_period", ["time_expr"])}
                    {refs("修飾規則", "modifiers", ["rule"], true)}
                  </>
                )}
                {spec.kind === "composite" && text("計算公式", "formula", "{pay_amount} / {pay_buyers}")}
                {spec.kind === "comparison" && (
                  <>
                    {refs("基礎指標", "base", ["metric"])}
                    <Form.Item label="比較週期">
                      <Select
                        aria-label="比較週期"
                        value={spec.comparison?.offset}
                        options={[
                          { value: "yoy", label: "去年同期" },
                          { value: "mom", label: "上月" },
                          { value: "wow", label: "上週" },
                          { value: "dod", label: "前一天" },
                          { value: "custom", label: "自訂天數" },
                        ]}
                        onChange={(offset) =>
                          set("comparison", {
                            offset,
                            output: spec.comparison?.output ?? "diff",
                            ...(offset === "custom" ? { n: spec.comparison?.n ?? 1 } : {}),
                          })
                        }
                      />
                    </Form.Item>
                    {spec.comparison?.offset === "custom" && (
                      <Form.Item label="偏移天數">
                        <InputNumber
                          min={-36500}
                          max={36500}
                          precision={0}
                          value={spec.comparison.n}
                          onChange={(n) => set("comparison", { ...spec.comparison, n })}
                        />
                      </Form.Item>
                    )}
                    {spec.comparison && (
                      <Form.Item label="比較結果">
                        <Select
                          value={spec.comparison.output}
                          options={[
                            { value: "value", label: "對照期數值" },
                            { value: "diff", label: "差額" },
                            { value: "ratio", label: "變化率" },
                          ]}
                          onChange={(output) => set("comparison", { ...spec.comparison, output })}
                        />
                      </Form.Item>
                    )}
                  </>
                )}
                {(spec.kind === "comparison" || spec.time_period || spec.time_attr) &&
                  refs("時間錨點", "time_attr", ATTRS)}
                {choices("空值策略", "null_policy", ["ignore", "as_zero"])}
                {(spec.formula?.includes("/") || spec.comparison?.output === "ratio" || spec.zero_division) &&
                  choices("除零策略", "zero_division", ["null", "zero", "error"])}
                {(spec.additivity === "semi_additive" ||
                  ["first", "last"].includes(spec.aggregation ?? "") ||
                  !!spec.non_additive_dimensions?.length) &&
                  refs("不可加維度", "non_additive_dimensions", ATTRS, true)}
                <Form.Item label="分組維度">
                  <Select
                    mode="multiple"
                    showSearch
                    optionFilterProp="label"
                    options={refOptions(terms.data ?? [], [...ATTRS, "hierarchy"])}
                    value={spec.dimensions?.map((d) => (typeof d === "string" ? d : d.attr))}
                    onChange={(keys: string[]) =>
                      set(
                        "dimensions",
                        keys.map(
                          (k) =>
                            spec.dimensions?.find((d) => (typeof d === "string" ? d : d.attr) === k) ?? k,
                        ),
                      )
                    }
                  />
                </Form.Item>
                {!!spec.dimensions?.length && (
                  <details className="form-options">
                    <summary>指定分組關係路徑</summary>
                    {spec.dimensions.map((d, i) => {
                      const attr = typeof d === "string" ? d : d.attr;
                      return (
                        <Form.Item key={attr} label={attr + " 的關係路徑"}>
                          <Select
                            mode="tags"
                            open={false}
                            value={typeof d === "string" ? [] : d.via}
                            onChange={(via) =>
                              set(
                                "dimensions",
                                spec.dimensions?.map((v, n) =>
                                  i === n
                                    ? typeof v === "string"
                                      ? via.length
                                        ? { attr, via }
                                        : attr
                                      : { ...v, via }
                                    : v,
                                ),
                              )
                            }
                          />
                        </Form.Item>
                      );
                    })}
                  </details>
                )}
                <details className="form-options">
                  <summary>時間、可加性與顯示方式</summary>
                  {!(spec.kind === "comparison" || spec.time_period || spec.time_attr) &&
                    refs("時間錨點", "time_attr", ATTRS)}
                  {choices("可加性", "additivity", ["additive", "semi_additive", "non_additive"])}
                  {choices("預設時間粒度", "default_time_grain", GRAINS)}
                  {text("單位", "unit")}
                  {text("顯示格式", "format")}
                  {choices("指標方向", "direction", ["higher_better", "lower_better", "neutral"])}
                </details>
              </>
            )}
            {type === "rule" && (
              <>
                {choices("規則種類", "kind", ["filter", "constraint", "classification"])}
                <details className="form-options">
                  <summary>自訂執行方式與參數</summary>
                  {choices("執行方式", "execution_mode", [
                    "documentation_only",
                    "compile_to_filter",
                    "quality_check",
                  ])}
                  {jsonField("參數宣告", "parameters")}
                  {text("解釋模板", "explanation")}
                </details>
                {spec.kind === "classification" && (
                  <>
                    {refs("分類目標", "target_attr", ATTRS)}
                    {jsonField("決策表", "decision")}
                  </>
                )}
                {refs("所屬實體", "entity", ["entity"])}
                {spec.kind === "constraint" && choices("嚴重程度", "severity", ["error", "warning"])}
              </>
            )}
          </div>
          {type === "rule" && spec.kind !== "classification" && (
            <Form.Item label="條件樹">
              <ConditionNode
                terms={terms.data ?? []}
                value={spec.condition ?? makeCondition("attr")}
                onChange={(c) => set("condition", c)}
              />
            </Form.Item>
          )}
        </>
      )}
    </section>
  );
}
