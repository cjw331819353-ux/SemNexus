import { App, Form, Input, Modal, Select } from "antd";
import { useState } from "react";
import { api } from "../api/client";
import { editableSpec, type InputSpec } from "../api/metamodel";
import type { Term, TermType } from "../api/types";
import { DomainSelect, SubjectSelect, useDomains } from "./DomainSelect";
import { ErrorAlert, TERM_TYPE_TEXT, revealFormErrors } from "./common";
import { ModelFields, requiredModelSpec } from "./ModelFields";
import { Impact } from "./TermVersions";

type EditorValues = Pick<
  Term,
  | "name"
  | "definition"
  | "formula"
  | "name_en"
  | "owner"
  | "subject"
  | "code"
  | "domain"
  | "term_type"
  | "visibility"
  | "steward"
  | "external_iri"
  | "tags"
  | "valid_from"
  | "valid_to"
> & { model_json?: Record<string, string>; scope_json?: string; aliases?: string[]; change_note?: string };
export interface NewTerm {
  domain?: string;
  type?: TermType;
  entity?: string;
  subject?: string;
}

/** 共用新建與修訂表單。已發布術語從待審預覽開始編輯，只送出使用者變更的字段。 */
export default function TermEditor({
  term,
  defaults,
  note,
  onClose,
  onSaved,
}: {
  term?: Term;
  defaults?: NewTerm;
  note?: string | null;
  onClose: () => void;
  onSaved: (t: Term) => void;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<EditorValues>();
  const type = Form.useWatch("term_type", form) ?? term?.term_type ?? defaults?.type ?? "metric";
  const domain = Form.useWatch("domain", form) ?? term?.domain ?? defaults?.domain;
  const domains = useDomains();
  const hasSubjects = !!domains.data?.find((d) => d.code === domain)?.subjects?.length;
  const fixedIdentity = !!(term || defaults?.entity);
  const initial = term?.spec
    ? editableSpec(term.spec)
    : defaults?.entity
      ? { kind: "identifier", entity: defaults.entity }
      : requiredModelSpec(term?.term_type ?? defaults?.type);
  const [spec, setSpec] = useState<InputSpec | null>(initial);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  /** 以正常 REST 草稿與修訂端點儲存，讓服務端負責欄位結構與生命週期校驗。 */
  async function save(v: EditorValues) {
    setSaving(true);
    setError(undefined);
    try {
      const { scope_json, model_json: _editorFields, ...fields } = v;
      const scope = scope_json?.trim() ? JSON.parse(scope_json) : null;
      let saved: Term;
      if (term) {
        const patch: Record<string, unknown> = {};
        for (const k of [
          "name",
          "name_en",
          "subject",
          "owner",
          "definition",
          "formula",
          "steward",
          "external_iri",
          "valid_from",
          "valid_to",
        ] as const) {
          if ((term[k] ?? "") !== (v[k] ?? "")) patch[k] = v[k] || null;
        }
        if (v.visibility && v.visibility !== term.visibility) patch.visibility=v.visibility;
        if (JSON.stringify(v.tags ?? []) !== JSON.stringify(term.tags ?? [])) patch.tags = v.tags ?? [];
        if (JSON.stringify(scope) !== JSON.stringify(term.scope ?? null)) patch.scope = scope;
        if (JSON.stringify(spec) !== JSON.stringify(initial)) patch.spec = spec;
        if ((v.change_note ?? "") !== (note ?? "")) patch.change_note = v.change_note;
        if (!Object.keys(patch).length) {
          onClose();
          return;
        }
        saved = await api.patch<Term>(`/terms/${term.id}`, patch);
      } else {
        saved = await api.post<Term>("/terms", {
          ...fields,
          code: fields.code || undefined,
          scope,
          spec: spec ?? undefined,
          aliases: (v.aliases ?? []).map((text) => ({ text })),
        });
      }
      message.success(term?.status === "published" ? "已儲存待審修訂" : "已儲存草稿");
      onSaved(saved);
    } catch (e) {
      setError(e);
    } finally {
      setSaving(false);
    }
  }
  return (
    <Modal
      title={term ? `編輯 ${term.name}` : "新建術語"}
      open
      width={740}
      onCancel={onClose}
      onOk={() => form.submit()}
      okText="儲存草稿"
      confirmLoading={saving}
    >
      <Form
        layout="vertical"
        form={form}
        initialValues={
          term
            ? {
                ...term,
                scope_json: term.scope ? JSON.stringify(term.scope, null, 2) : "",
                change_note: note,
              }
            : { term_type: defaults?.type ?? "metric", domain: defaults?.domain, subject: defaults?.subject }
        }
        onFinish={save}
        onFinishFailed={revealFormErrors}
      >
        {term && <Impact id={term.id} />}
        <ErrorAlert error={error} />
        {fixedIdentity && (
          <p className="muted">
            {domain} · {TERM_TYPE_TEXT[type]}
            {term ? " · " + term.code : " · " + defaults?.entity}
          </p>
        )}
        <Form.Item label="標準名稱" name="name" rules={[{ required: true, whitespace: true }]}>
          <Input autoFocus />
        </Form.Item>
        <div className="model-fields">
          <Form.Item hidden={fixedIdentity} label="業務域" name="domain" rules={[{ required: true }]}>
            <DomainSelect onChange={() => form.setFieldValue("subject", undefined)} />
          </Form.Item>
          <Form.Item hidden={fixedIdentity} label="類型" name="term_type" rules={[{ required: true }]}>
            <Select
              options={Object.entries(TERM_TYPE_TEXT).map(([value, label]) => ({ value, label }))}
              onChange={(next) => setSpec(requiredModelSpec(next))}
            />
          </Form.Item>
          {(hasSubjects || term?.subject) && (
            <Form.Item label="主題域" name="subject">
              <SubjectSelect domain={domain} />
            </Form.Item>
          )}
        </div>
        <Form.Item label="定義" name="definition">
          <Input.TextArea autoSize={{ minRows: 2 }} />
        </Form.Item>
        {!term && (
          <Form.Item label="別名 / 黑話" name="aliases">
            <Select mode="tags" open={false} placeholder="輸入後按 Enter" />
          </Form.Item>
        )}

        <ModelFields
          type={type}
          value={spec}
          entity={defaults?.entity}
          termId={term?.id}
          onChange={setSpec}
        />
        <details className="form-options">
          <summary>其他名稱、口徑與治理資料</summary>
          <Form.Item label="可見性" name="visibility"><Select allowClear={!term} placeholder="依屬性種類推導"
            options={[{value:"public",label:"公開詞彙"},{value:"internal",label:"內部計算"}]}/></Form.Item>
          <div className="model-fields">
            {!term && (
              <Form.Item
                label="自訂編碼"
                name="code"
                rules={[{ pattern: /^[a-z][a-z0-9_.]{0,127}$/, message: "請使用小寫英數、點或底線" }]}
              >
                <Input placeholder="留空自動產生" />
              </Form.Item>
            )}
            <Form.Item label="口徑說明" name="formula">
              <Input />
            </Form.Item>
            <Form.Item label="負責人" name="owner">
              <Input />
            </Form.Item>
            <Form.Item label="治理負責人" name="steward">
              <Input maxLength={128} />
            </Form.Item>
            <Form.Item label="外部 IRI" name="external_iri">
              <Input />
            </Form.Item>
            <Form.Item label="生效日" name="valid_from">
              <Input type="date" />
            </Form.Item>
            <Form.Item label="到期日" name="valid_to">
              <Input type="date" />
            </Form.Item>
            <Form.Item label="標籤" name="tags">
              <Select mode="tags" open={false} />
            </Form.Item>
            <Form.Item label="適用與排除範圍（JSON）" name="scope_json">
              <Input.TextArea autoSize placeholder='{"applicable":"已付款訂單"}' />
            </Form.Item>
            <Form.Item label="英文名" name="name_en">
              <Input />
            </Form.Item>
          </div>
        </details>
        {term?.status === "published" && (
          <Form.Item label="修訂說明" name="change_note">
            <Input.TextArea autoSize={{ minRows: 2 }} />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}
