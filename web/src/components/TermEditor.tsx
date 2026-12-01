import { App, Form, Input, Modal, Select } from "antd";
import { useState } from "react";
import { api } from "../api/client";
import { editableSpec, type InputSpec } from "../api/metamodel";
import type { Term, TermType } from "../api/types";
import { DomainSelect, SubjectSelect } from "./DomainSelect";
import { ErrorAlert, TERM_TYPE_TEXT } from "./common";
import { ModelFields } from "./ModelFields";
import { Impact } from "./TermVersions";

type EditorValues = Pick<
  Term,
  "name" | "definition" | "formula" | "name_en" | "owner" | "subject" | "code" | "domain" | "term_type"
> & { aliases?: string[]; change_note?: string };
export interface NewTerm {
  domain?: string;
  type?: TermType;
  entity?: string;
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
  const initial = term?.spec
    ? editableSpec(term.spec)
    : defaults?.entity
      ? { kind: "identifier", entity: defaults.entity }
      : null;
  const [spec, setSpec] = useState<InputSpec | null>(initial);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  /** 以正常 REST 草稿與修訂端點儲存，讓服務端負責欄位結構與生命週期校驗。 */
  async function save(v: EditorValues) {
    setSaving(true);
    setError(undefined);
    try {
      let saved: Term;
      if (term) {
        const patch: Record<string, unknown> = {};
        for (const k of ["name", "name_en", "subject", "owner", "definition", "formula"] as const) {
          if ((term[k] ?? "") !== (v[k] ?? "")) patch[k] = v[k] || null;
        }
        if (JSON.stringify(spec) !== JSON.stringify(initial)) patch.spec = spec;
        if ((v.change_note ?? "") !== (note ?? "")) patch.change_note = v.change_note;
        if (!Object.keys(patch).length) {
          onClose();
          return;
        }
        saved = await api.patch<Term>(`/terms/${term.id}`, patch);
      } else {
        saved = await api.post<Term>("/terms", {
          ...v,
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
        initialValues={term ? { ...term, change_note: note } : { term_type: type, domain }}
        onFinish={save}
      >
        {term && <Impact id={term.id} />}
        <ErrorAlert error={error} />
        <div className="model-fields">
          <Form.Item label="業務域" name="domain" rules={[{ required: true }]}>
            {term ? <Input disabled /> : <DomainSelect onChange={() => form.setFieldValue("subject", undefined)} />}
          </Form.Item>
          <Form.Item label="主題域" name="subject">
            <SubjectSelect domain={domain} />
          </Form.Item>
          <Form.Item label="標準名稱" name="name" rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item
            label="編碼"
            name="code"
            rules={[{ required: true, pattern: /^[a-z][a-z0-9_.]*$/, message: "請輸入小寫編碼" }]}
          >
            <Input disabled={!!term} />
          </Form.Item>
          <Form.Item label="類型" name="term_type" rules={[{ required: true }]}>
            <Select
              disabled={!!term}
              options={Object.entries(TERM_TYPE_TEXT).map(([value, label]) => ({ value, label }))}
              onChange={() => setSpec(null)}
            />
          </Form.Item>
          <Form.Item label="負責人" name="owner">
            <Input />
          </Form.Item>
          <Form.Item label="英文名" name="name_en">
            <Input />
          </Form.Item>
          {!term && (
            <Form.Item label="別名 / 黑話" name="aliases">
              <Select mode="tags" open={false} placeholder="輸入後按 Enter" />
            </Form.Item>
          )}
        </div>
        <Form.Item label="定義" name="definition">
          <Input.TextArea autoSize={{ minRows: 2 }} />
        </Form.Item>
        <Form.Item label="口徑說明" name="formula">
          <Input />
        </Form.Item>
        <ModelFields type={type} value={spec} onChange={setSpec} />
        {term?.status === "published" && (
          <Form.Item label="修訂說明" name="change_note">
            <Input.TextArea autoSize={{ minRows: 2 }} />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}
