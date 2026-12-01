import { api } from "./client";
import type { Term, TermPage, TermStatus, TermType } from "./types";

/** 模型引用帶上域與編碼，跨域選取、版本快照和關聯鍵共用此形狀。 */
export interface Ref {
  id: number;
  domain: string;
  code: string;
  name: string;
  term_type: TermType;
  status: TermStatus;
}
export interface Condition<R = Ref> {
  and?: Condition<R>[];
  or?: Condition<R>[];
  not?: Condition<R>;
  attr?: R;
  term?: R;
  op?: string;
  values?: (string | number | boolean)[];
}
export interface Spec<R = Ref, D = { id: number; ref: string }> {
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
  direction?: string | null;
  condition?: Condition<R> | null;
  severity?: string | null;
}
export type InputSpec = Spec<string, string>;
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
  valid: boolean;
  modeled: boolean;
  issues: { path: string; message: string }[];
}
export interface Relation {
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
  const {
    keys,
    formula_refs,
    additivity,
    additivity_inferred,
    primary_dataset,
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
    primary_dataset: primary_dataset?.ref,
    entity: entity && refCode(entity),
    measure: measure && refCode(measure),
    base: base && refCode(base),
    time_period: time_period && refCode(time_period),
    modifiers: modifiers?.map(refCode),
    dimensions: dimensions?.map(refCode),
    condition: condition && editableCondition(condition),
  };
}

/** 遞迴轉換 AND、OR、NOT 與葉節點，保留原取值的字串、數字與布林型別。 */
function editableCondition(c: Condition): Condition<string> {
  if (c.and) return { and: c.and.map(editableCondition) };
  if (c.or) return { or: c.or.map(editableCondition) };
  if (c.not) return { not: editableCondition(c.not) };
  if (c.term) return { term: refCode(c.term) };
  return { attr: c.attr && refCode(c.attr), op: c.op, values: c.values };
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
