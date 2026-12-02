import { Alert, App, Button, Checkbox, Drawer, Input, Select, Space, Spin, Tag } from "antd";
import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, ApiError } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import type { Dataset, DataSource, TermPage } from "../api/types";
import { DomainSelect } from "./DomainSelect";
import { ErrorAlert } from "./common";

export const modelingTypes = {
  entities: "業務對象",
  metrics: "指標",
  dimensions: "維度",
  "dimension-values": "維度值",
  qualifiers: "限定條件",
};
export type ModelingGroup = keyof typeof modelingTypes;
type Column = { dataset?: string; column?: string };
type Choice = { value: string; label: string };
type Question = { field: string; prompt: string; options: Choice[] | null; extra?: { dimension?: string } };
type Sample = { value: string | number | boolean; count: number };
type Preview = {
  applied: boolean;
  change_set: string;
  questions: Question[];
  issues: { path: string; message: string }[];
  objects: {
    code: string;
    name: string;
    term_type: string;
    source: string;
    confidence: string;
    visibility: string;
    action: string;
    spec?: Record<string, unknown>;
  }[];
  predicate?: string;
  samples?: Sample[];
  suggestions?: Suggestion[];
};
type Condition = Column & {
  type: "column" | "dimension";
  dimension?: string;
  op: string;
  input: string;
  param?: string;
};
type Props = {
  group: ModelingGroup;
  domain?: string;
  dimension?: string;
  dataset?: string;
  onClose: () => void;
  onSaved: (batch: string) => void;
};

/** Selects a live field from a synchronized source and displays the physical metadata used for inference. */
export function ColumnPicker({
  value,
  onChange,
  tableOnly = false,
}: {
  value: Column;
  onChange: (c: Column) => void;
  tableOnly?: boolean;
}) {
  const [source, setSource] = useState<string | undefined>(value.dataset?.split(":")[0]);
  const sources = useQuery(() => api.get<DataSource[]>("/datasources"), []);
  const tables = useQuery(() => (source ? api.get<Dataset[]>("/datasets", { source }) : null), [source]);
  const table = tables.data?.find((t) => t.ref === value.dataset);
  const fields =
    table?.fields.filter(
      (f) => f.sync_state === "active" && ["column", "response", "body"].includes(f.location),
    ) ?? [];
  const col = fields.find((f) => f.name === value.column);
  const [showSamples, setShowSamples] = useState(false);
  const sample = useQuery(
    () =>
      showSamples && table && col
        ? api.get<Sample[]>(`/modeling/datasets/${encodeURIComponent(table.ref)}/samples`, { column: col.name })
        : null,
    [showSamples, table?.ref, col?.name],
  );
  return (
    <div className="model-stack">
      <div className="model-controls">
        <Select
          aria-label="數據源"
          placeholder="數據源"
          showSearch
          optionFilterProp="label"
          value={source}
          options={sources.data
            ?.filter((s) => s.status === "active" && s.last_sync_at)
            .map((s) => ({ value: s.code, label: s.name }))}
          onChange={(v) => {
            setSource(v);
            onChange({});
            setShowSamples(false);
          }}
        />
        <Select
          aria-label="數據集"
          placeholder="數據集"
          showSearch
          optionFilterProp="label"
          value={value.dataset}
          disabled={!source}
          options={tables.data
            ?.filter((t) => t.sync_state === "active")
            .map((t) => ({ value: t.ref, label: t.name }))}
          onChange={(dataset) => {
            onChange({ dataset });
            setShowSamples(false);
          }}
        />
        {!tableOnly && (
          <Select
            aria-label="欄位"
            placeholder="欄位"
            showSearch
            optionFilterProp="label"
            value={value.column}
            disabled={!table}
            options={fields.map((f) => ({
              value: f.name,
              label: [f.name, f.data_type, f.props.primary_key && "主鍵"].filter(Boolean).join(" · "),
            }))}
            onChange={(column) => {
              onChange({ ...value, column });
              setShowSamples(false);
            }}
          />
        )}
      </div>
      {col && (
        <Space wrap>
          <code>{col.data_type}</code>
          <span>{col.required ? "必填" : "可空"}</span>
          {!!col.props.primary_key && <Tag>主鍵</Tag>}
          {col.description}
          <Button type="link" size="small" onClick={() => setShowSamples(!showSamples)}>
            {showSamples ? "收合樣本" : "查看樣本值"}
          </Button>
        </Space>
      )}
      {sample.data && (
        <Space wrap>
          {sample.data.map((v) => (
            <Tag key={JSON.stringify(v.value)}>
              {String(v.value)} × {v.count}
            </Tag>
          ))}
        </Space>
      )}
      <ErrorAlert error={sources.error ?? tables.error ?? sample.error} />
    </div>
  );
}

/** Loads searchable vocabulary for a form field using the same domain and pagination as the term catalog. */
function TermChoice({
  domain,
  kind,
  value,
  onChange,
  label,
}: {
  domain?: string;
  kind: string;
  value?: string;
  onChange: (v: string, id?: number) => void;
  label: string;
}) {
  const [query, setQuery] = useState("");
  const category = kind === "dimension" ? "dimension" : kind === "rule" ? "qualifier" : undefined;
  const terms = useQuery(
    () =>
      domain
        ? api.get<TermPage>("/terms", {
            domain,
            term_type: category ? undefined : kind,
            modeling_kind: category,
            visibility: "public",
            q: query,
            limit: 100,
          })
        : null,
    [domain, kind, query],
  );
  return (
    <>
      <Select
        aria-label={label}
        placeholder={label}
        disabled={!domain}
        showSearch
        filterOption={false}
        onSearch={setQuery}
        value={value}
        onChange={(v) => onChange(v, terms.data?.items.find((t) => t.code === v)?.id)}
        options={terms.data?.items
          .filter((t) => t.status !== "deprecated")
          .map((t) => ({ value: t.code, label: t.name }))}
      />
      <ErrorAlert error={terms.error} />
    </>
  );
}

/** Converts a literal to its natural JSON scalar type while retaining ordinary unquoted business text. */
function literal(s: string): unknown {
  try {
    const v: unknown = JSON.parse(s);
    if (typeof v !== "object") return v;
  } catch {
    /* Business labels are ordinary text. */
  }
  return s;
}

/** Collects either dimension members or a typed column comparison; parameters carry a visible default value. */
function Conditions({
  rows,
  setRows,
  domain,
}: {
  rows: Condition[];
  setRows: (rows: Condition[]) => void;
  domain?: string;
}) {
  /** Replaces a single edited row while preserving the order of the AND conditions. */
  function edit(index: number, patch: Partial<Condition>) {
    setRows(rows.map((r, i) => (i === index ? { ...r, ...patch } : r)));
  }
  return (
    <div className="model-stack">
      {rows.map((r, i) => (
        <fieldset key={i}>
          <legend>條件 {i + 1}</legend>
          <div className="model-controls">
            <Select
              aria-label="條件種類"
              value={r.type}
              onChange={(type) => edit(i, { type, input: "", param: undefined })}
              options={[
                { value: "column", label: "欄位比較" },
                { value: "dimension", label: "維度等於值" },
              ]}
            />
            {rows.length > 1 && <Button onClick={() => setRows(rows.filter((_, n) => n !== i))}>移除</Button>}
          </div>
          {r.type === "dimension" ? (
            <TermChoice
              domain={domain}
              kind="dimension"
              label="條件維度"
              value={r.dimension}
              onChange={(dimension) => edit(i, { dimension })}
            />
          ) : (
            <>
              <ColumnPicker value={r} onChange={(v) => edit(i, { dataset: v.dataset, column: v.column })} />
              <Select
                aria-label="比較方式"
                value={r.op}
                onChange={(op) => edit(i, { op })}
                options={[
                  "eq",
                  "ne",
                  "gt",
                  "ge",
                  "lt",
                  "le",
                  "between",
                  "in",
                  "not_in",
                  "like",
                  "is_null",
                  "not_null",
                ].map((op, n) => ({
                  value: op,
                  label: [
                    "等於",
                    "不等於",
                    "大於",
                    "大於等於",
                    "小於",
                    "小於等於",
                    "介於",
                    "包含",
                    "不包含",
                    "符合樣式",
                    "為空",
                    "有值",
                  ][n],
                }))}
              />
            </>
          )}
          {!(r.type === "column" && ["is_null", "not_null"].includes(r.op)) && (
            <>
              {r.type === "column" && (
                <Checkbox
                  checked={r.param !== undefined}
                  onChange={(e) => edit(i, { param: e.target.checked ? "threshold" : undefined })}
                >
                  使用參數
                </Checkbox>
              )}
              {r.param !== undefined && (
                <Input
                  aria-label="參數編碼"
                  placeholder="參數編碼"
                  value={r.param}
                  onChange={(e) => edit(i, { param: e.target.value })}
                />
              )}
              <Input
                aria-label="比較值"
                placeholder={r.param !== undefined ? "參數預設值" : "比較值，多值以逗號分隔"}
                value={r.input}
                onChange={(e) => edit(i, { input: e.target.value })}
              />
            </>
          )}
        </fieldset>
      ))}
      <Button onClick={() => setRows([...rows, { type: "column", op: "eq", input: "" }])}>新增條件</Button>
    </div>
  );
}

/** Shows bounded observed values, then sends the selected physical scalars individually or as one named business value. */
function ValueChoices({
  domain,
  dimension,
  values,
  setValues,
}: {
  domain?: string;
  dimension?: string;
  values: Sample["value"][];
  setValues: (v: Sample["value"][]) => void;
}) {
  const samples = useQuery(
    () =>
      domain && dimension
        ? api.post<Preview>(
            "/modeling/dimension-values",
            { domain, dimension, from_column: true },
            { dry_run: true },
          )
        : null,
    [domain, dimension],
  );
  return (
    <>
      <ErrorAlert error={samples.error} />
      {samples.loading && <Spin size="small" />}
      <Checkbox.Group
        value={values.map((v) => JSON.stringify(v))}
        onChange={(vs) => setValues(vs.map((v) => JSON.parse(String(v))))}
        options={samples.data?.samples?.map((s) => ({
          value: JSON.stringify(s.value),
          label: String(s.value) + "（" + s.count + "）",
        }))}
      />
      {dimension && (
        <Select
          mode="tags"
          aria-label="選定或輸入原值"
          placeholder="選定或輸入原值"
          value={values.map(String)}
          onChange={(vs) =>
            setValues(vs.map((v) => samples.data?.samples?.find((s) => String(s.value) === v)?.value ?? v))
          }
        />
      )}
    </>
  );
}

/** Debounces physical previews and pins the submitted payload to the matching successful preview. */
export function ModelingForm(props: Props) {
  const { group } = props;
  const [domain, setDomain] = useState(props.domain);
  const [name, setName] = useState("");
  const [code, setCode] = useState("");
  const [missingOwner, setMissingOwner] = useState<string>();
  const [routes, setRoutes] = useState<{ name: string; via: string[] }[]>([]);
  const [catalogVersion, setCatalogVersion] = useState(0);
  const [aliases, setAliases] = useState<string[]>([]);
  const [field, setField] = useState<Column>({ dataset: props.dataset });
  const [mode, setMode] = useState("atomic");
  const [aggregation, setAggregation] = useState("sum");
  const [formula, setFormula] = useState("");
  const [base, setBase] = useState<string>();
  const [period, setPeriod] = useState("");
  const [filters, setFilters] = useState<string[]>([]);
  const [dimension, setDimension] = useState(props.dimension);
  const [values, setValues] = useState<Sample["value"][]>([]);
  const [merge, setMerge] = useState(false);
  const [rows, setRows] = useState<Condition[]>([{ type: "column", op: "eq", input: "" }]);
  const [answers, setAnswers] = useState<Record<string, unknown>>({});
  const [joins, setJoins] = useState<Suggestion[]>([]);
  const [busy, setBusy] = useState(false);
  const [appliedError, setAppliedError] = useState("");
  const [preview, setPreview] = useState<{ key: string; data?: Preview; error?: string }>();
  const body: Record<string, unknown> = { domain, name, aliases, ...answers };
  if (joins.length) body.suggestions = joins.map(selectRelation);
  if (code && group !== "dimension-values") body.code = code;
  let ready = !!domain && (!!name.trim() || group === "dimension-values");
  if (group === "entities") {
    Object.assign(body, { dataset: field.dataset });
    ready &&= !!field.dataset;
  }
  if (group === "dimensions") {
    Object.assign(body, field);
    if (routes.length) {
      body.routes = routes;
      ready &&= routes.every((r) => r.name.trim());
    }
    ready &&= !!field.column;
  }
  if (group === "metrics") {
    if (mode === "atomic") {
      Object.assign(body, field, { aggregation });
      ready &&= !!field.column || (!!field.dataset && aggregation === "count");
    }
    if (mode === "composite") {
      body.formula = formula;
      ready &&= !!formula.trim();
    }
    if (mode === "derived" || mode === "comparison") {
      body.base = base;
      ready &&= !!base;
      if (mode === "comparison") body.comparison = "yoy";
    }
    if (period) body.time_period = period;
    if (filters.length) body.filters = filters;
  }
  if (group === "dimension-values") {
    Object.assign(body, { dimension, values: merge ? [{ name, aliases, values }] : values });
    ready &&= !!dimension && values.length > 0 && (!merge || !!name.trim());
  }
  if (group === "qualifiers") {
    const parameters = new Map<string, unknown>();
    body.conditions = rows.map((r) => {
      const vs = r.input
        .split(/[,，]/u)
        .map((s) => s.trim())
        .filter(Boolean)
        .map(literal);
      if (r.type === "dimension") {
        ready &&= !!r.dimension && vs.length > 0;
        return { dimension: r.dimension, values: vs };
      }
      const empty = ["is_null", "not_null"].includes(r.op);
      ready &&= !!r.column && (empty || !!r.input.trim());
      if (r.param !== undefined && !empty) {
        ready &&= !!r.param;
        parameters.set(r.param, literal(r.input));
        return { dataset: r.dataset, column: r.column, op: r.op, value: { param: r.param } };
      }
      return { dataset: r.dataset, column: r.column, op: r.op, values: empty ? [] : vs };
    });
    body.parameters = Array.from(parameters, ([code, v]) => ({ code, default: v }));
  }
  const key = ready ? JSON.stringify(body) : "";
  const current = preview?.key === key ? preview : undefined;
  useEffect(() => {
    if (!key) return;
    let live = true;
    const timer = setTimeout(
      () =>
        api
          .post<Preview>("/modeling/" + group, JSON.parse(key), { dry_run: true })
          .then((data) => {
            if (live) setPreview({ key, data });
          })
          .catch((e) => {
            if (live) setPreview({ key, error: errorText(e) });
          }),
      300,
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [group, key, catalogVersion]);
  /** Clears answers tied to a prior physical field so a stale time or join path cannot be submitted. */
  function pick(v: Column) {
    setField(v);
    setJoins([]);
    setRoutes([]);
    setAnswers({});
  }
  /** Revalidates the exact preview on the server and retains answers if the catalog changed between requests. */
  async function save() {
    if (!current?.data || !key) return;
    setBusy(true);
    setAppliedError("");
    try {
      const result = await api.post<Preview>("/modeling/" + group, {
        ...JSON.parse(key),
        change_set: current.data.change_set,
      });
      if (result.applied) props.onSaved(result.change_set);
      else setPreview({ key, data: result });
    } catch (e) {
      setAppliedError(
        e instanceof ApiError && (e.body as Preview)?.issues?.length
          ? (e.body as Preview).issues.map((i) => i.message).join("、")
          : errorText(e),
      );
    } finally {
      setBusy(false);
    }
  }
  const data = current?.data;
  const needName = group !== "dimension-values" || merge;
  return (
    <Drawer
      open
      width="min(980px, 100vw)"
      title={"新建" + modelingTypes[group]}
      onClose={props.onClose}
      extra={
        <Button
          type="primary"
          onClick={save}
          loading={busy}
          disabled={!data || !!data.questions.length || data.issues.some((i) => i.path === "model")}
        >
          加入審核批次
        </Button>
      }
    >
      <div className="modeling-layout">
        <section className="model-stack">
          <label>
            業務域
            <DomainSelect
              value={domain}
              onChange={(v) => {
                setDomain(v);
                setJoins([]);
                setRoutes([]);
                setDimension(undefined);
                setBase(undefined);
                setAnswers({});
              }}
            />
          </label>
          {needName && (
            <label>
              名稱
              <Input
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                  if (!code) setJoins([]);
                }}
                placeholder={modelingTypes[group] + "名稱"}
              />
            </label>
          )}
          {group === "metrics" && (
            <label>
              計算方式
              <Select
                value={mode}
                onChange={(v) => {
                  setMode(v);
                  setAnswers({});
                  setFilters([]);
                  setPeriod("");
                }}
                options={[
                  { value: "atomic", label: "欄位聚合" },
                  { value: "composite", label: "公式" },
                  { value: "derived", label: "基礎指標與限定條件" },
                  { value: "comparison", label: "同比增減率" },
                ]}
              />
            </label>
          )}
          {(group === "entities" || group === "dimensions" || (group === "metrics" && mode === "atomic")) && (
            <ColumnPicker tableOnly={group === "entities"} value={field} onChange={pick} />
          )}
          {routes.length > 0 && (
            <fieldset>
              <legend>每條路徑的維度名稱</legend>
              {routes.map((r, i) => (
                <label key={r.via.join("/")}>
                  {r.via.join(" → ")}
                  <Input
                    value={r.name}
                    onChange={(e) =>
                      setRoutes(routes.map((v, j) => (i === j ? { ...v, name: e.target.value } : v)))
                    }
                  />
                </label>
              ))}
              <Button onClick={() => setRoutes([])}>改用單一路徑</Button>
            </fieldset>
          )}
          {group === "metrics" && mode === "atomic" && (
            <label>
              聚合
              <Select
                value={aggregation}
                onChange={setAggregation}
                options={["sum", "count", "count_distinct", "avg", "min", "max", "first", "last"].map((value) => ({
                  value,
                  label: value,
                }))}
              />
            </label>
          )}
          {group === "metrics" && mode === "composite" && (
            <label>
              公式
              <Input
                placeholder="{支付金額} / {支付買家數}"
                value={formula}
                onChange={(e) => setFormula(e.target.value)}
              />
            </label>
          )}
          {group === "metrics" && ["comparison", "derived"].includes(mode) && (
            <TermChoice domain={domain} kind="metric" label="基礎指標" value={base} onChange={setBase} />
          )}
          {group === "metrics" && mode !== "comparison" && (
            <details>
              <summary>限定條件與週期</summary>
              <div className="model-stack">
                <TermChoice
                  domain={domain}
                  kind="rule"
                  label="加入限定條件"
                  onChange={(v) => setFilters([...new Set([...filters, v])])}
                />
                <Space wrap>
                  {filters.map((f) => (
                    <Tag key={f} closable onClose={() => setFilters(filters.filter((v) => v !== f))}>
                      {f}
                    </Tag>
                  ))}
                </Space>
                <Input
                  aria-label="時間週期"
                  value={period}
                  placeholder="週期編碼，例如 last_30_days"
                  onChange={(e) => setPeriod(e.target.value)}
                />
              </div>
            </details>
          )}
          {group === "dimension-values" && (
            <>
              <TermChoice
                domain={domain}
                kind="dimension"
                value={dimension}
                label="所屬維度"
                onChange={(v) => {
                  setDimension(v);
                  setValues([]);
                }}
              />
              <ValueChoices domain={domain} dimension={dimension} values={values} setValues={setValues} />
              <Checkbox checked={merge} onChange={(e) => setMerge(e.target.checked)}>
                合併或命名選定的原值
              </Checkbox>
            </>
          )}
          {group === "qualifiers" && <Conditions domain={domain} rows={rows} setRows={setRows} />}
          {group !== "dimension-values" && (
            <details>
              <summary>指定術語編碼</summary>
              <Input
                aria-label="術語編碼"
                placeholder="例如 pay_amount"
                value={code}
                onChange={(e) => {
                  setCode(e.target.value);
                  setJoins([]);
                }}
              />
            </details>
          )}
          {needName && (
            <label>
              別名
              <Select mode="tags" placeholder="輸入後按 Enter" value={aliases} onChange={setAliases} />
            </label>
          )}
          {Object.keys(answers).length > 0 && <Button onClick={() => setAnswers({})}>重新選擇推導選項</Button>}
        </section>
        <aside className="model-preview model-stack" aria-live="polite">
          <h3>將會建立</h3>
          {!key && <span className="muted">填寫必要欄位後可預覽。</span>}
          {key && !current && <Spin size="small" />}
          {current?.error && <Alert type="error" message={current.error} />}
          {data?.objects.map((o) => (
            <div key={o.term_type + o.code}>
              <strong>{o.name}</strong>{" "}
              <Tag>{o.visibility === "internal" ? "內部" : o.action === "reuse" ? "重用" : "公開"}</Tag>
              <small>
                {o.code} ·{" "}
                {
                  (
                    { metadata: "元資料", user: "使用者", heuristic: "推導", profile: "抽樣" } as Record<
                      string,
                      string
                    >
                  )[o.source]
                }{" "}
                · {o.confidence}
              </small>
              {o.term_type === "rule" && o.spec && <small>作用對象 {String(o.spec.entity)}</small>}
            </div>
          ))}
          {data?.predicate && <pre className="model-json">{data.predicate}</pre>}
          {data?.issues.map((i) => (
            <Alert key={i.path + i.message} type={i.path === "model" ? "error" : "warning"} message={i.message} />
          ))}
          {data?.questions.map((q) => (
            <label key={q.field}>
              {q.prompt}
              {q.field === "entity" && q.options?.length === 1 && q.options[0].label === "建立業務對象" ? (
                <Button onClick={() => setMissingOwner(q.options![0].value)}>建立業務對象</Button>
              ) : (
                <Select
                  placeholder="請選擇"
                  aria-label={q.field}
                  options={q.options ?? []}
                  onChange={(v) => {
                    if (q.field === "confirm") {
                      setJoins(joins.map((s) => ({ ...s, status: "needs_review" })));
                    } else {
                      if (group === "metrics" && q.field === "via" && q.extra?.dimension) {
                        setAnswers({
                          ...answers,
                          dimension_paths: {
                            ...(answers.dimension_paths as Record<string, string[]>),
                            [q.extra.dimension]: v.split("/"),
                          },
                        });
                      } else setAnswers({ ...answers, [q.field]: q.field === "via" ? v.split("/") : v });
                    }
                  }}
                />
              )}
              {group === "dimensions" && q.field === "via" && (q.options?.length ?? 0) > 1 && (
                <Button
                  onClick={() =>
                    setRoutes(
                      q.options!.map((o) => ({ name: name + "（" + o.label + "）", via: o.value.split("/") })),
                    )
                  }
                >
                  按各條路徑分別建立維度
                </Button>
              )}
            </label>
          ))}
          {data && (
            <>
              {[
                ...joins,
                ...(data.suggestions ?? []).filter(
                  (s) => !s.existing_relation && !joins.some((j) => identity(j) === identity(s)),
                ),
              ].map((s) => (
                <Checkbox
                  key={identity(s)}
                  checked={joins.some((j) => identity(j) === identity(s))}
                  onChange={(e) =>
                    setJoins(e.target.checked ? [...joins, s] : joins.filter((j) => identity(j) !== identity(s)))
                  }
                >
                  {s.status === "recommended" ? "採用建議關係" : "人工確認並採用"} {s.from.code}.{s.from_column} →{" "}
                  {s.to.code}.{s.to_column}
                  {s.cardinality && " · " + s.cardinality}
                  {s.profile?.from && " · 孤立鍵 " + (100 * s.profile.from.orphan_rate).toFixed(1) + "%"}
                </Checkbox>
              ))}
            </>
          )}
          {appliedError && <Alert type="error" message={appliedError} />}
        </aside>
      </div>
      {missingOwner && (
        <ModelingForm
          group="entities"
          domain={domain}
          dataset={missingOwner}
          onClose={() => setMissingOwner(undefined)}
          onSaved={() => {
            setMissingOwner(undefined);
            setPreview(undefined);
            setCatalogVersion((v) => v + 1);
          }}
        />
      )}
    </Drawer>
  );
}

type Suggestion = {
  from: { domain: string; code: string };
  to: { domain: string; code: string };
  from_column: string;
  to_column: string;
  name: string;
  status: string;
  cardinality?: string;
  profile?: { from?: { orphan_rate: number } };
  existing_relation?: number;
};

/** Identifies the join by both ends so the same foreign-key name on another table remains distinct. */
function identity(s: Suggestion) {
  return [s.from.code, s.from_column, s.to.code, s.to_column].join("/");
}
/** Submits only the catalog identities and the operator's acknowledgement. Evidence stays on the server. */
function selectRelation(s: Suggestion) {
  return {
    from: s.from.code,
    to: s.to.code,
    from_column: s.from_column,
    to_column: s.to_column,
    confirm: s.status !== "recommended",
  };
}

/** Displays measured join cardinality and orphan rate. Only checked rows are sent to the adoption endpoint. */
export function RelationChoices({
  domain,
  entity,
  onChanged,
}: {
  domain: string;
  entity: string;
  onChanged: () => void;
}) {
  const { message } = App.useApp();
  const suggestions = useQuery(
    () =>
      api.get<{ suggestions: Suggestion[] }>(
        `/modeling/entities/${encodeURIComponent(domain + ":" + entity)}/relation-suggestions`,
      ),
    [domain, entity],
  );
  const [selected, setSelected] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [batch, setBatch] = useState("");
  /** Uses server-side reprofiling and preserves the selected batch when applying to published entities. */
  async function adopt() {
    setBusy(true);
    const rows = suggestions.data?.suggestions.filter((s) => selected.includes(identity(s))) ?? [];
    try {
      const out = await api.post<Preview>("/modeling/relation-suggestions:accept", {
        domain,
        suggestions: rows.map(selectRelation),
      });
      if (out.applied) {
        setSelected([]);
        setBatch(out.change_set);
        suggestions.reload();
        onChanged();
      } else message.warning(out.questions.map((q) => q.prompt).join("、"));
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="panel model-stack">
      <h3>關係建議</h3>
      <ErrorAlert error={suggestions.error} />
      {suggestions.loading && <Spin size="small" />}
      {suggestions.data?.suggestions.length === 0 && <span className="muted">沒有符合欄位與主鍵的候選關係。</span>}
      {suggestions.data?.suggestions.map((s) => (
        <Checkbox
          key={identity(s)}
          disabled={!!s.existing_relation || busy}
          checked={selected.includes(identity(s))}
          onChange={(e) =>
            setSelected(e.target.checked ? [...selected, identity(s)] : selected.filter((v) => v !== identity(s)))
          }
        >
          {s.from.code}.{s.from_column} → {s.to.code}.{s.to_column} ·{" "}
          {s.existing_relation ? "已採用" : s.status === "recommended" ? "建議採用" : "需人工確認"}
          {s.cardinality && " · " + s.cardinality}
          {s.profile?.from && " · 孤立鍵 " + (100 * s.profile.from.orphan_rate).toFixed(1) + "%"}
        </Checkbox>
      ))}
      {!!selected.length && (
        <Button onClick={adopt} loading={busy}>
          採用選定關係（{selected.length}）
        </Button>
      )}
      {batch && <Link to={"/import?batch=" + batch}>查看審核批次</Link>}
    </section>
  );
}
