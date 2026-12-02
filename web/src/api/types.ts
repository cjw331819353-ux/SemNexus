/**
 * 後端 REST API 的響應類型（與 service/semnexus/schemas 保持一致）。
 * 只聲明前端用到的字段。
 */

import type { Revision, Spec } from "./metamodel";

export type TermStatus = "draft" | "in_review" | "published" | "deprecated";
export type TermType =
  | "metric"
  | "dimension"
  | "attribute"
  | "dim_value"
  | "entity"
  | "rule"
  | "time_expr"
  | "concept"
  | "hierarchy"
  | "model";

export interface SubjectNode {
  id: number;
  code: string;
  name: string;
  path: string;
  parent_id: number | null;
  description: string | null;
  sort_order: number;
  status: string;
  children: SubjectNode[];
}

export interface Domain {
  id: number;
  code: string;
  name: string;
  description: string | null;
  owner: string | null;
  status: string;
  subjects?: SubjectNode[] | null;
}

export interface Term {
  visibility?: "public" | "internal";
  origin?: "manual" | "generated";
  generated_by?: number;
  review_batch?: string;
  id: number;
  domain: string;
  subject: string | null;
  code: string;
  name: string;
  name_en: string | null;
  term_type: TermType;
  definition: string | null;
  formula: string | null;
  owner: string | null;
  steward?: string | null;
  external_iri?: string | null;
  tags?: string[];
  valid_from?: string | null;
  valid_to?: string | null;
  scope?: Record<string, unknown> | null;
  status: TermStatus;
  version: number;
  spec?: Spec;
  revision?: Revision;
  replaced_by: number | null;
}

export interface TermPage {
  items: Term[];
  total: number;
}

export interface AliasBinding {
  locale: string;
  ambiguous: boolean;
  clarification: string | null;
  id: number;
  term_id: number;
  text: string;
  alias_type: string;
  scope_domain: string | null;
  scope_subject: string | null;
  weight: number;
  source: string;
  status: string;
}

/** 綁定的物理位置：表字段或 API 參數 / 響應字段 */
export interface BindingTarget {
  dataset: string;
  dataset_ref: string;
  data_source: string | null;
  dataset_kind: "table" | "view" | "api";
  field: string;
  location: string;
  json_path: string | null;
  data_type: string | null;
  api: { method?: string; path?: string; base_url?: string; auth_mode?: "none"; request_content_type?: string; response_types?: Record<string,string>; auth?: {
    type: "token_request"; url: string; method: string; format: string; token_path: string; header: string; scheme: string;
  } } | null;
}

export interface FieldBinding extends BindingTarget {
  id: number;
  term_id: number;
  role: string;
  expression: string | null;
  filter: string | null;
  is_primary: boolean;
}

export interface ValueMapping extends BindingTarget {
  id: number;
  term_id: number;
  operator: string;
  values: unknown[];
  display: string | null;
}

export interface TermContext {
  term: Term;
  aliases: AliasBinding[];
  field_bindings: FieldBinding[];
  value_mappings: ValueMapping[];
}

export interface TermBrief {
  id: number | null;
  code: string;
  name: string;
  type: string;
  domain?: string | null;
  subject?: string | null;
  definition?: string | null;
}

export interface NormalizeEntity {
  index: number;
  span: [number, number];
  text: string;
  method: string;
  status: "accepted" | "needs_confirmation";
  confidence: number;
  term: TermBrief;
  resolved: { start: string; end: string; grain: string } | null;
  field_bindings: FieldBinding[];
  value_mappings: ValueMapping[];
  alternatives: { term: TermBrief; score: number }[];
}

export interface NormalizeResponse {
  query_id: string;
  normalized_text: string;
  entities: NormalizeEntity[];
  needs_confirmation: number[];
  unmatched: { span: [number, number]; text: string }[];
  took_ms: number;
}

export interface SearchHit {
  term: TermBrief;
  score: number;
  matched?: { channel: string; rank: number; score: number; doc_kind: string; text?: string }[];
  aliases?: string[];
  field_bindings?: FieldBinding[];
  value_mappings?: ValueMapping[];
}

export interface SearchResponse {
  degraded?: boolean;
  query_id: string;
  hits: SearchHit[];
  took_ms: number;
}

export interface DataSource {
  id: number;
  code: string;
  name: string;
  kind: "sql" | "openapi";
  description: string | null;
  domain: string | null;
  config: Record<string, unknown>;
  credential_ref: string | null;
  sync_interval_minutes: number | null;
  status: string;
  last_sync_at: string | null;
  last_sync_status: string | null;
  dataset_count: number;
}

export interface DatasetField {
  id: number;
  name: string;
  data_type: string | null;
  description: string | null;
  location: string;
  json_path: string | null;
  required: boolean;
  props: Record<string, unknown>;
  sync_state: string;
}

export interface Dataset {
  id: number;
  ref: string;
  name: string;
  data_source: string | null;
  kind: "table" | "view" | "api";
  description: string | null;
  domain: string | null;
  props: Record<string, unknown>;
  sync_state: string;
  fields: DatasetField[];
}

export interface SyncRun {
  id: number;
  data_source: string;
  status: string;
  dry_run: boolean;
  stats: Record<string, unknown> & { broken_bindings?: BrokenBinding[] };
  error: string | null;
  triggered_by: string | null;
  started_at: string;
  finished_at: string | null;
}

export interface BrokenBinding {
  kind: "field_binding" | "value_mapping";
  id: number;
  term_id: number;
  term: string;
  dataset: string;
  field: string;
  reason: string;
}

export interface DataSourceHealth {
  stale_bindings: number;
  affected_terms: { id: number; code: string; name: string }[];
  data_source: string;
  datasets_active: number;
  datasets_missing: number;
  fields_missing: number;
  broken_bindings: BrokenBinding[];
}

export interface Suggestion {
  term_name: string;
  id: number;
  alias: string;
  term_id: number;
  domain: string | null;
  alias_type: string;
  reason: string | null;
  source: string;
  status: string;
  created_by: string | null;
}

export interface ManifestItem {
  index: number;
  term: string;
  target: string;
  kind: "field_binding" | "value_mapping";
  action: "create" | "update" | "unchanged" | "error";
  error: string | null;
}

export interface ManifestResult {
  applied: boolean;
  dry_run: boolean;
  created: number;
  updated: number;
  unchanged: number;
  errors: number;
  items: ManifestItem[];
}
