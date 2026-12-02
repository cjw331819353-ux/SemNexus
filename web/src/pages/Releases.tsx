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
import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import type { Ref, Release, ReleaseDiff, ReleaseItem } from "../api/metamodel";
import { DomainSelect, useDomains } from "../components/DomainSelect";
import { Changes } from "../components/TermVersions";
import { ErrorAlert, PageHeader, revealFormErrors, TERM_TYPE_TEXT } from "../components/common";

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

const tagPattern = /^[0-9A-Za-z][0-9A-Za-z._-]{0,63}$/;

/** 只在已使用的流水標籤中遞增，並保留自訂標籤與歷史命名格式。 */
function nextReleaseTag(releases: Release[]) {
  let n = 1;
  const used = new Set(releases.map((r) => r.tag));
  while (used.has("v" + n)) n++;
  return "v" + n;
}

/** 開啟時自動預演，標籤或嚴格模式變更會重新核對；正式發布仍需審核者確認。 */
function CreateRelease({
  domain,
  initialTag,
  onClose,
  onSaved,
}: {
  domain: string;
  initialTag: string;
  onClose: () => void;
  onSaved: (release: Release) => void;
}) {
  const [form] = Form.useForm<{ tag: string; notes?: string }>();
  const tag = Form.useWatch("tag", form) ?? initialTag;
  const [strict, setStrict] = useState(false);
  const [readyTag, setReadyTag] = useState(tag);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const root = "/domains/" + domain + "/releases";
  useEffect(() => {
    const timer = setTimeout(() => setReadyTag(tag), 250);
    return () => clearTimeout(timer);
  }, [tag]);
  const preview = useQuery(
    () =>
      tagPattern.test(readyTag)
        ? api.post<{ affected_terms: Ref[]; diff: ReleaseDiff }>(
            root,
            { tag: readyTag },
            { dry_run: true, strict },
          )
        : null,
    [root, readyTag, strict],
  );
  /** 以表單的確切標籤建立凍結快照，交由呼叫端選中返回的發布。 */
  async function create(v: { tag: string; notes?: string }) {
    setSaving(true);
    setError(undefined);
    try {
      onSaved(await api.post<Release>(root, v, { strict }));
    } catch (e) {
      setError(e);
    } finally {
      setSaving(false);
    }
  }
  return (
    <Modal
      open
      title={`建立 ${domain} 發布`}
      okText="建立發布"
      confirmLoading={saving}
      onOk={() => form.submit()}
      onCancel={onClose}
    >
      <Form
        layout="vertical"
        form={form}
        initialValues={{ tag: initialTag }}
        onFinish={create}
        onFinishFailed={revealFormErrors}
      >
        <p>
          發布標籤 <strong>{tag}</strong>
        </p>
        <ErrorAlert error={error ?? (readyTag === tag && preview.error)} />
        {readyTag === tag && preview.data && !preview.loading && (
          <Alert
            type="info"
            showIcon
            message={`相對 ${preview.data.diff.from ?? "首次發布"} 影響 ${preview.data.affected_terms.length} 項`}
            description={preview.data.affected_terms.map((t) => t.name).join("、")}
          />
        )}
        {(readyTag !== tag || preview.loading) && <p role="status">正在預覽發布影響…</p>}
        <Form.Item name="notes" label="發布說明（選填）">
          <Input.TextArea maxLength={2000} />
        </Form.Item>
        <details className="form-options">
          <summary>自訂標籤與綁定檢查</summary>
          <Form.Item
            name="tag"
            label="標籤"
            rules={[
              { required: true, pattern: tagPattern, message: "請使用英數、點、底線或連字號，最多 64 字元" },
            ]}
          >
            <Input />
          </Form.Item>
          <Checkbox checked={strict} onChange={(e) => setStrict(e.target.checked)}>
            嚴格檢查綁定
          </Checkbox>
        </details>
      </Form>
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
  const tag = params.get("tag") ?? releases.data?.find((r) => r.current)?.tag ?? releases.data?.[0]?.tag;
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
  const [error, setError] = useState<unknown>();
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
              disabled={!domain || !releases.data}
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
        {domain && (releases.data?.length ?? 0) > 1 && (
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
              {((releases.data?.length ?? 0) > 2 || (releases.data?.length === 2 && (tag === releases.data[1].tag || !!from))) && <Select
                aria-label="比較發布"
                allowClear
                placeholder="與上次發布比較"
                value={from}
                options={releases.data
                  ?.filter((r) => r.tag !== tag)
                  .map((r) => ({ value: r.tag, label: r.tag }))}
                onChange={(v) => setParams({ domain: d.domain, tag: d.tag, ...(v ? { from: v } : {}) })}
              />}
            </div>
            {changes && (
              <>
                <span>
                  {changes.from ?? "空白版本"} → {changes.to}
                </span>
                <Table
                  size="small"
                  pagination={{ pageSize: 8, hideOnSinglePage: true, showSizeChanger: false }}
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
                  <details>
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
              pagination={{ pageSize: 10, hideOnSinglePage: true, showSizeChanger: false }}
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
      {creating && domain && <CreateRelease domain={domain} initialTag={nextReleaseTag(releases.data ?? [])} onClose={() => setCreating(false)}
        onSaved={(r) => {setCreating(false); releases.reload(); setParams({domain:r.domain, tag:r.tag}); message.success("已建立發布 " + r.ref);}} />}
    </div>
  );
}
