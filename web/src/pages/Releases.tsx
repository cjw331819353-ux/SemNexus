import { DownloadOutlined, PlusOutlined } from "@ant-design/icons";
import {
  Alert,
  App,
  Button,
  Checkbox,
  Empty,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
} from "antd";
import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import type { Ref, Release, ReleaseDiff, ReleaseItem } from "../api/metamodel";
import { DomainSelect, useDomains } from "../components/DomainSelect";
import { Changes } from "../components/TermVersions";
import { ErrorAlert, PageHeader, TERM_TYPE_TEXT } from "../components/common";

/** 查看發布內凍結的術語快照；以指定發布讀取確保顯示當時的定義。 */
function FrozenTerm({ term, release, onClose }: { term: Ref; release: string; onClose: () => void }) {
  const detail = useQuery(() => api.get<unknown>(`/terms/${term.id}/context`, { release }), [term.id, release]);
  return (
    <Modal open title={`${term.name} · ${release}`} width={720} footer={null} onCancel={onClose}>
      <ErrorAlert error={detail.error} />
      {detail.data != null && <pre className="model-json">{JSON.stringify(detail.data, null, 2)}</pre>}
    </Modal>
  );
}

/** 依業務域凍結發布、比較版本與關聯鍵並匯出原始 YAML，已退役的發布仍可追溯。 */
export default function Releases({ reviewer }: { reviewer: boolean }) {
  const { message } = App.useApp();
  const [params, setParams] = useSearchParams();
  const domains = useDomains();
  const domain = params.get("domain") ?? (domains.data?.length === 1 ? domains.data[0].code : undefined);
  const releases = useQuery(
    () => (domain ? api.get<Release[]>(`/domains/${domain}/releases`) : null),
    [domain],
  );
  const tag = params.get("tag") ?? releases.data?.[0]?.tag;
  const from = params.get("from") ?? undefined;
  const root = `/domains/${domain}/releases`;
  const path = `${root}/${tag}`;
  const details = useQuery(
    () => (domain && tag ? api.get<Release & { items: ReleaseItem[] }>(path) : null),
    [domain, tag],
  );
  const diff = useQuery(
    () => (domain && tag ? api.get<ReleaseDiff>(`${path}/diff`, { from }) : null),
    [domain, tag, from],
  );
  const [frozen, setFrozen] = useState<Ref>();
  const [creating, setCreating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [strict, setStrict] = useState(false);
  const [preview, setPreview] = useState<{ affected_terms: Ref[]; diff: ReleaseDiff }>();
  const [error, setError] = useState<unknown>();
  const [form] = Form.useForm<{ tag: string; notes?: string }>();
  /** 收錄域內已發布術語與其依賴後，選中服務端回傳的標籤。 */
  async function create(v: { tag: string; notes?: string }) {
    setSaving(true);
    setError(undefined);
    try {
      const r = await api.post<Release>(root + (strict ? "?strict=true" : ""), v);
      setCreating(false);
      form.resetFields();
      releases.reload();
      setParams({ domain: r.domain, tag: r.tag });
      message.success(`已建立發布 ${r.ref}`);
    } catch (e) {
      setError(e);
    } finally {
      setSaving(false);
    }
  }
  /** 預覽候選標籤並列出受影響的下游，確認後才建立正式發布。 */
  async function previewRelease() {
    try {
      const v = await form.validateFields();
      setPreview(await api.post(root + "?dry_run=true&strict=" + strict, v));
      setError(undefined);
    } catch (e) {
      setError(e);
    }
  }
  /** 將選中的可用標籤設為目前口徑，重新載入列表與詳情。 */
  async function activate() {
    try {
      await api.post(path + ":activate");
      releases.reload();
      details.reload();
      message.success("已切換目前發布");
    } catch (e) {
      setError(e);
    }
  }
  /** 退役只改變標籤狀態，保留凍結內容與匯出入口。 */
  async function retire() {
    try {
      await api.post(`${path}:retire`);
      setError(undefined);
      releases.reload();
      details.reload();
    } catch (e) {
      setError(e);
    }
  }
  const d = details.data;
  const changes = diff.data;
  const rows = changes
    ? [
        ...changes.added.map((i) => ({ term: i.term, change: "新增", old: "—", next: `v${i.version}` })),
        ...changes.removed.map((i) => ({ term: i.term, change: "移除", old: `v${i.version}`, next: "—" })),
        ...changes.changed.map((i) => ({
          term: i.term,
          change: "更新",
          old: `v${i.from_version}`,
          next: `v${i.to_version}`,
        })),
      ]
    : [];
  return (
    <div className="page">
      <PageHeader
        title="語義發布"
        extra={
          reviewer && (
            <Button
              type="primary"
              disabled={!domain}
              icon={<PlusOutlined />}
              onClick={() => {
                setError(undefined);
                setCreating(true);
              }}
            >
              建立發布
            </Button>
          )
        }
      />
      <div className="panel toolbar">
        <DomainSelect
          value={domain}
          placeholder="選擇業務域"
          onChange={(domain) => {
            setError(undefined);
            setParams(domain ? { domain } : {});
          }}
        />
        {domain && (
          <Select
            aria-label="發布標籤"
            className="ref-select"
            placeholder="發布標籤"
            showSearch
            value={tag}
            options={releases.data?.map((r) => ({ value: r.tag, label: r.ref }))}
            onChange={(tag) => setParams({ domain, tag })}
          />
        )}
      </div>
      <ErrorAlert
        error={domains.error ?? releases.error ?? details.error ?? diff.error ?? (!creating && error)}
      />
      {!domain && <Empty description="選擇業務域以檢視發布" image={Empty.PRESENTED_IMAGE_SIMPLE} />}
      {domain && releases.data?.length === 0 && <Empty description="此業務域尚無發布" />}
      {d && (
        <>
          <section className="panel model-stack">
            <div className="model-heading">
              <div>
                <h2>{d.ref}</h2>
                <span className="muted">
                  {new Date(d.created_at).toLocaleString()} · {d.item_count} 個術語
                </span>
              </div>
              <Space wrap>
                <Tag color={d.status === "retired" ? "default" : "green"}>
                  {d.status === "retired" ? "已退役" : d.current ? "目前啟用" : "可啟用"}
                </Tag>
                <Button
                  icon={<DownloadOutlined />}
                  href={`/api/v1${path}/manifest?format=yaml`}
                  download={`${d.ref}.yaml`}
                >
                  匯出 YAML
                </Button>
                {reviewer && !d.current && d.status !== "retired" && (
                  <Button onClick={activate}>啟用此版本</Button>
                )}
                {reviewer && d.status !== "retired" && (
                  <Popconfirm title={`退役 ${d.ref}？`} onConfirm={retire}>
                    <Button danger>退役</Button>
                  </Popconfirm>
                )}
              </Space>
            </div>
            {d.notes && <div>{d.notes}</div>}
          </section>
          <section className="panel model-stack">
            <div className="model-heading">
              <h2>發布差異</h2>
              <Select
                aria-label="比較發布"
                allowClear
                placeholder="與上次發布比較"
                value={from}
                options={releases.data
                  ?.filter((r) => r.tag !== tag)
                  .map((r) => ({ value: r.tag, label: r.tag }))}
                onChange={(v) => setParams({ domain: d.domain, tag: d.tag, ...(v ? { from: v } : {}) })}
              />
            </div>
            {changes && (
              <>
                <span>
                  {changes.from ?? "空白版本"} → {changes.to}
                </span>
                <Table
                  size="small"
                  pagination={{ pageSize: 8, hideOnSinglePage: true }}
                  rowKey={(r) => r.term.id}
                  dataSource={rows}
                  locale={{ emptyText: "術語版本相同" }}
                  columns={[
                    { title: "術語", render: (_, r) => r.term.name },
                    { title: "變更", dataIndex: "change" },
                    { title: "原版本", dataIndex: "old" },
                    { title: "新版本", dataIndex: "next" },
                  ]}
                />
                {changes.relation_changes?.length ? (
                  <details open>
                    <summary>實體關係差異（{changes.relation_changes.length}）</summary>
                    <Changes changes={changes.relation_changes} />
                  </details>
                ) : (
                  changes.relation_changes === undefined && (
                    <Alert type="info" message="歷史發布未記錄可供比較的實體關係。" />
                  )
                )}
              </>
            )}
          </section>
          <section className="panel model-stack">
            <h2>凍結術語</h2>
            <Table<ReleaseItem>
              size="small"
              rowKey={(r) => r.term.id}
              dataSource={d.items}
              pagination={{ pageSize: 10, hideOnSinglePage: true }}
              columns={[
                {
                  title: "名稱",
                  render: (_, r) => (
                    <Button type="link" onClick={() => setFrozen(r.term)}>
                      {r.term.name}
                    </Button>
                  ),
                },
                { title: "編碼", render: (_, r) => r.term.code },
                { title: "類型", render: (_, r) => TERM_TYPE_TEXT[r.term.term_type] },
                { title: "版本", render: (_, r) => `v${r.version}` },
              ]}
            />
          </section>
          {frozen && <FrozenTerm term={frozen} release={d.ref} onClose={() => setFrozen(undefined)} />}
        </>
      )}
      {creating && (
        <Modal
          open
          title={`建立 ${domain} 發布`}
          okText="建立發布"
          onOk={() => form.submit()}
          onCancel={() => {
            setCreating(false);
            setPreview(undefined);
          }}
          confirmLoading={saving}
        >
          <ErrorAlert error={error} />
          <Form layout="vertical" form={form} onFinish={create} onValuesChange={() => setPreview(undefined)}>
            <Form.Item
              name="tag"
              label="標籤"
              rules={[
                {
                  required: true,
                  pattern: /^[0-9A-Za-z][0-9A-Za-z._-]{0,63}$/,
                  message: "使用字母、數字、點、底線或連字號，最長 64 字元",
                },
              ]}
            >
              <Input placeholder="例如 2026.12" />
            </Form.Item>
            <Form.Item>
              <Checkbox
                checked={strict}
                onChange={(e) => {
                  setStrict(e.target.checked);
                  setPreview(undefined);
                }}
              >
                嚴格檢查綁定
              </Checkbox>
            </Form.Item>
            <Form.Item>
              <Button onClick={previewRelease}>預覽發布影響</Button>
            </Form.Item>
            {preview && (
              <Alert
                message={`相對 ${preview.diff.from ?? "首次發布"} 影響 ${preview.affected_terms.length} 項`}
                description={preview.affected_terms.map((t) => t.name).join("、")}
              />
            )}
            <Form.Item name="notes" label="發布說明">
              <Input.TextArea maxLength={2000} />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </div>
  );
}
