import { Button, Checkbox, Input, Select, Table, Tag } from "antd";
import { useMemo, useState } from "react";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import type { Release } from "../api/metamodel";
import type { Term } from "../api/types";
import { ErrorAlert } from "./common";

type TrialResult = {
  release: string;
  model: string;
  truncated: boolean;
  dimensions?: { attr: string }[];
  rows: { dimensions: unknown[]; value: unknown }[];
};
type RuleParameter = { code: string; data_type: string; default?: unknown };

type QueryKind = "metric" | "dimension" | "rule" | "dim_value";
type FrozenVocabulary = { terms: { term: Term }[] };
type Choice = { value: string; label: string; parameters?: RuleParameter[] };

/** Reads names, role, visibility and parameters from the same frozen definitions used by the query compiler. */
function releaseChoices(manifest: FrozenVocabulary | undefined, domain?: string) {
  const options: Record<QueryKind, Choice[]> = { metric: [], dimension: [], rule: [], dim_value: [] };
  for (const { term } of manifest?.terms ?? []) {
    if (term.domain !== domain || term.status !== "published" || term.visibility === "internal") continue;
    let kind = term.term_type;
    if (kind === "attribute") {
      if (!["time", "dimension"].includes(term.spec?.kind ?? "")) continue;
      kind = "dimension";
    }
    if (kind === "rule" && (term.spec?.kind !== "filter" || term.spec.execution_mode !== "compile_to_filter"))
      continue;
    if (kind === "dimension" || kind === "metric" || kind === "rule" || kind === "dim_value") {
      options[kind].push({
        value: term.code,
        label: term.name,
        parameters: term.spec?.parameters as RuleParameter[] | undefined,
      });
    }
  }
  return options;
}

/** Formats the selected local calendar day, including the first day of an inclusive rolling period. */
function calendarDay(date: Date, offset = 0) {
  const day = new Date(date);
  day.setDate(day.getDate() + offset);
  return [
    day.getFullYear(),
    String(day.getMonth() + 1).padStart(2, "0"),
    String(day.getDate()).padStart(2, "0"),
  ].join("-");
}

/** Uses the published metric compiler with the selected business vocabulary and the rule's declared parameters. */
export function MetricTrial({ domain }: { domain?: string }) {
  const releases = useQuery(
    () => (domain ? api.get<Release[]>("/domains/" + domain + "/releases") : null),
    [domain],
  );
  const [chosen, setChosen] = useState<string>();
  const release = chosen ?? releases.data?.find((r) => r.current)?.ref ?? releases.data?.[0]?.ref;
  const [metric, setMetric] = useState<string>();
  const [dimension, setDimension] = useState<string>();
  const [rule, setRule] = useState<string>();
  const [value, setValue] = useState<string>();
  const [period, setPeriod] = useState(false);
  const [end, setEnd] = useState(() => calendarDay(new Date()));
  const [overrides, setOverrides] = useState<Record<string, string>>({});
  const [result, setResult] = useState<TrialResult>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const selected = releases.data?.find((r) => r.ref === release);
  const vocabulary = useQuery(
    () =>
      selected
        ? api.get<FrozenVocabulary>(`/domains/${selected.domain}/releases/${selected.tag}/manifest`, {
            format: "json",
          })
        : null,
    [selected?.ref],
  );
  const choices = useMemo(() => releaseChoices(vocabulary.data, domain), [vocabulary.data, domain]);
  const parameters = choices.rule.find((option) => option.value === rule)?.parameters ?? [];

  /** Executes one query against the current release and keeps the returned release alongside the result. */
  async function run() {
    if (!domain || !metric || !release || busy) return;
    setBusy(true);
    setError(undefined);
    setResult(undefined);
    try {
      const params: Record<string, unknown> = {};
      for (const p of parameters) {
        const raw = overrides[p.code];
        if (raw === undefined || raw === "") continue;
        params[p.code] = ["integer", "decimal", "boolean"].includes(p.data_type) ? JSON.parse(raw) : raw;
      }
      const body = {
        metric: domain + ":" + metric,
        release,
        dimensions: dimension ? [{ attr: dimension }] : [],
        qualifiers: rule ? [rule] : [],
        dimension_values: value ? [value] : [],
        parameters: rule && Object.keys(params).length ? { [rule]: params } : undefined,
        time_range: period ? { start: calendarDay(new Date(end + "T12:00:00"), -29), end } : undefined,
      };
      setResult(await api.post<TrialResult>("/metrics:query", body));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="panel model-stack">
      <label>
        發布版本
        <Select
          aria-label="試查詢發布版本"
          disabled={!domain}
          placeholder="選擇發布版本"
          value={release}
          options={releases.data?.map((r) => ({ value: r.ref, label: r.tag + (r.current ? "（目前啟用）" : "") }))}
          onChange={(r) => {
            setChosen(r);
            setMetric(undefined);
            setDimension(undefined);
            setRule(undefined);
            setValue(undefined);
            setOverrides({});
            setResult(undefined);
            setError(undefined);
          }}
        />
      </label>
      {domain && releases.data?.length === 0 && (
        <span className="muted">請先在語義發布建立此業務域的發布版本。</span>
      )}
      <div className="model-controls">
        {(
          [
            ["metric", "指標", metric, setMetric],
            ["dimension", "分組維度", dimension, setDimension],
            [
              "rule",
              "限定條件",
              rule,
              (code?: string) => {
                setRule(code);
                setOverrides({});
              },
            ],
            ["dim_value", "維度值", value, setValue],
          ] as const
        ).map(([kind, label, selectedCode, selectCode]) => (
          <label key={kind}>
            {label}
            <Select
              aria-label={"選擇" + label}
              placeholder={"選擇" + label}
              showSearch
              optionFilterProp="label"
              allowClear={kind !== "metric"}
              disabled={!vocabulary.data}
              value={selectedCode}
              onChange={selectCode}
              options={choices[kind]}
            />
          </label>
        ))}
      </div>
      {parameters.map((p) => (
        <label key={p.code}>
          {p.code}
          <Input
            aria-label={p.code}
            value={overrides[p.code] ?? ""}
            placeholder={String(p.default ?? "")}
            onChange={(e) => setOverrides({ ...overrides, [p.code]: e.target.value })}
          />
        </label>
      ))}
      <div className="model-controls">
        <Checkbox checked={period} onChange={(e) => setPeriod(e.target.checked)}>
          近 30 天
        </Checkbox>
        {period && (
          <label>
            截至日期
            <Input type="date" value={end} onChange={(e) => setEnd(e.target.value)} />
          </label>
        )}
        <Button
          type="primary"
          disabled={!metric || !release || !domain || (period && !end) || vocabulary.loading || !!vocabulary.error}
          loading={busy}
          onClick={run}
        >
          執行查詢
        </Button>
      </div>
      <ErrorAlert error={error ?? vocabulary.error ?? releases.error} />
      {result && (
        <>
          <div>
            <Tag>{result.release}</Tag>
            {result.model}
            {result.truncated && " · 已達回傳上限"}
          </div>
          <Table
            size="small"
            pagination={false}
            dataSource={result.rows.map((r, i) => ({ ...r, key: i }))}
            columns={[
              ...(result.dimensions ?? []).map((d, i) => ({
                title: d.attr,
                key: d.attr,
                render: (_: unknown, row: TrialResult["rows"][number]) => String(row.dimensions[i] ?? "—"),
              })),
              { title: "指標值", dataIndex: "value", render: (v: unknown) => String(v ?? "—") },
            ]}
          />
        </>
      )}
    </div>
  );
}
