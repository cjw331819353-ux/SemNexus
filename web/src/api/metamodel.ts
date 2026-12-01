import { api } from "./client";
import type { Term, TermPage, TermStatus, TermType } from "./types";

/** 模型引用帶上域與編碼，跨域選取、版本快照和關聯鍵共用此形狀。 */
export interface Ref {
  via?: string[];
  id: number;
  domain: string;
  code: string;
  name: string;
  term_type: TermType;
  status: TermStatus;
}
export interface Condition<R = Ref> {
  via?: string[];
  and?: Condition<R>[];
  or?: Condition<R>[];
  not?: Condition<R>;
  attr?: R;
  term?: R;
  op?: string;
  values?: (string | number | boolean | {param:string})[];
}
export interface Spec<R = Ref, D = { id: number; ref: string }> {
  model_kind?:string;
  fact_entity?:R;
  roles?:Record<string,unknown>[];
  metrics?:R[];
  target_attr?: R;
  decision?: Record<string,unknown>;
  parameters?: Record<string,unknown>[];
  execution_mode?:string;
  explanation?:string;
  levels?: {attr:R; label_attr?:R}[];
  strict?: boolean;
  comparison?: {offset:string; output:string; n?:number};
  time_attr?: R;
  effective_time_attr?: R;
  null_policy?: string;
  zero_division?: string;
  ratio?: boolean;
  formula_ast?: unknown;
  non_additive_dimensions?: R[];
  concept_kind?: string;
  inclusion?: string | Record<string, unknown> | null;
  exclusion?: string | Record<string, unknown> | null;
  positive_examples?: string[];
  negative_examples?: string[];
  definition_source?: string;
  entity_kind?: string;
  temporal_mode?: string;
  abstract?: boolean;
  event_time_attr?: R;
  snapshot_time_attr?: R;
  valid_from_attr?: R;
  valid_to_attr?: R;
  display_attr?: R;
  timezone?: string;
  alternate_keys?: {key_name: string; attrs: R[]}[];
  nullable?: boolean;
  multi_valued?: boolean;
  sensitivity?: string;
  semantic_role?: string;
  capabilities?: string[] | null;
  precision?: number;
  scale?: number;
  display_format?: string;
  value_domain?: Record<string, unknown>;
  expression?: string;
  grain?: string | null;
  primary_dataset?: D | null;
  keys?: Ref[];
  kind?: string;
  entity?: R | null;
  data_type?: string | null;
  is_key?: boolean;
  unit?: string | null;
  time_grains?: string[];
  measure?: R | null;
  aggregation?: string | null;
  base?: R | null;
  time_period?: R | null;
  modifiers?: R[];
  formula?: string | null;
  formula_refs?: Ref[];
  dimensions?: R[];
  additivity?: string | null;
  additivity_inferred?: boolean;
  default_time_grain?: string | null;
  format?: string | null;
  format_inferred?: boolean;
  direction?: string | null;
  condition?: Condition<R> | null;
  severity?: string | null;
}
export type InputSpec = Omit<Spec<string, string>, "dimensions"> & {
  dimensions?: (
    | string
    | { attr: string; via?: string[]; role_code?: string; operations?: string[]; metrics?: string[] }
  )[];
};
export interface Change {
  path: string;
  from: unknown;
  to: unknown;
}
export interface Revision {
  status: "draft" | "in_review";
  base_version: number;
  change_note: string | null;
}
export interface RevisionDetail extends Revision {
  preview: Term;
  changes: Change[];
}
export interface Version {
  version: number;
  approved_at: string;
  approved_by: string;
  change_note: string | null;
}
export interface Validation {
  warnings?: { path: string; message: string }[];
  valid: boolean;
  modeled: boolean;
  issues: { path: string; message: string }[];
}
export interface Relation {
  from_role?: string;
  to_role?: string;
  label?: string;
  inverse_label?: string;
  optional?: boolean;
  verification_state?: string;
  id: number;
  from: Ref;
  to: Ref;
  name: string;
  cardinality: string;
  join_keys: { from: Ref; to: Ref }[];
  description: string | null;
}
export interface EntityModel {
  entity: Term;
  attributes: Term[];
  rules: Ref[];
  metrics: (Ref & { kind: string })[];
  relations: Relation[];
  relations_recorded?: boolean;
}
export interface Release {
  current?:boolean;
  domain: string;
  ref: string;
  tag: string;
  status: string;
  item_count: number;
  created_at: string;
  notes: string | null;
}
export interface ReleaseItem {
  term: Ref;
  version: number;
}
export interface ReleaseDiff {
  relation_changes?: Change[];
  from: string | null;
  to: string;
  added: ReleaseItem[];
  removed: ReleaseItem[];
  changed: { term: Ref; from_version: number; to_version: number }[];
}

/** 以可直接提交的完整編碼表示術語，避免共同域與業務域有同名術語時誤選。 */
export function refCode(t: Pick<Ref, "domain" | "code">) {
  return `${t.domain}:${t.code}`;
}

/** 展開引用轉回可提交的編碼，排除由服務端推導的實體鍵與公式依賴。 */
export function editableSpec(spec: Spec): InputSpec {
  if (spec.model_kind || spec.fact_entity || spec.roles) {
    const model = spec as unknown as {
      model_kind: string;
      fact_entity?: Ref;
      metrics?: Ref[];
      roles?: { role_code: string; role_kind: string; entity: Ref; via: string[]; dedup_keys?: Ref[] }[];
      dimensions?: { role_code: string; attr: Ref; operations: string[]; metrics?: Ref[] }[];
    };
    return {
      model_kind: model.model_kind,
      fact_entity: model.fact_entity && refCode(model.fact_entity),
      metrics: model.metrics?.map(refCode),
      roles: model.roles?.map((r) => ({
        ...r,
        entity: refCode(r.entity),
        dedup_keys: r.dedup_keys?.map(refCode),
      })),
      dimensions: model.dimensions?.map((d) => ({
        ...d,
        attr: refCode(d.attr),
        metrics: d.metrics?.map(refCode),
      })),
    };
  }
  const {
    keys,
    fact_entity,
    metrics,
    target_attr,
    time_attr,
    effective_time_attr,
    non_additive_dimensions,
    levels,
    formula_ast,
    formula_refs,
    additivity,
    additivity_inferred,
    format,
    format_inferred,
    primary_dataset,
    event_time_attr,
    snapshot_time_attr,
    valid_from_attr,
    valid_to_attr,
    display_attr,
    alternate_keys,
    entity,
    measure,
    base,
    time_period,
    modifiers,
    dimensions,
    condition,
    ...fields
  } = spec;
  return {
    ...fields,
    additivity: additivity_inferred ? undefined : additivity,
    format: format_inferred ? undefined : format,
    primary_dataset: primary_dataset?.ref,
    fact_entity: fact_entity && refCode(fact_entity), metrics: metrics?.map(refCode),
    target_attr: target_attr && refCode(target_attr),
    time_attr: time_attr && refCode(time_attr),
    non_additive_dimensions: non_additive_dimensions?.map(refCode),
    levels: levels?.map(l => ({attr:refCode(l.attr), label_attr:l.label_attr && refCode(l.label_attr)})),
    event_time_attr: event_time_attr && refCode(event_time_attr),
    snapshot_time_attr: snapshot_time_attr && refCode(snapshot_time_attr),
    valid_from_attr: valid_from_attr && refCode(valid_from_attr),
    valid_to_attr: valid_to_attr && refCode(valid_to_attr),
    display_attr: display_attr && refCode(display_attr),
    alternate_keys: alternate_keys?.map(k => ({ ...k, attrs: k.attrs.map(refCode) })),
    entity: entity && refCode(entity),
    measure: measure && refCode(measure),
    base: base && refCode(base),
    time_period: time_period && refCode(time_period),
    modifiers: modifiers?.map(refCode),
    dimensions: dimensions?.map(d => d.via?.length ? {attr:refCode(d), via:d.via} : refCode(d)),
    condition: condition && editableCondition(condition),
  };
}

/** 遞迴轉換 AND、OR、NOT 與葉節點，保留原取值的字串、數字與布林型別。 */
function editableCondition(c: Condition): Condition<string> {
  if (c.and) return { and: c.and.map(editableCondition) };
  if (c.or) return { or: c.or.map(editableCondition) };
  if (c.not) return { not: editableCondition(c.not) };
  if (c.term) return { term: refCode(c.term) };
  return { attr: c.attr && refCode(c.attr), op: c.op, values: c.values, via: c.via };
}

/** 按頁讀取可選術語，表單可引用其他域，實體瀏覽則只需所選域。 */
export async function modelTerms(domain?: string, term_type?: TermType): Promise<Term[]> {
  const items: Term[] = [];
  for (;;) {
    const page = await api.get<TermPage>("/terms", { domain, term_type, limit: 200, offset: items.length });
    items.push(...page.items);
    if (!page.items.length || items.length >= page.total) return items;
  }
}
