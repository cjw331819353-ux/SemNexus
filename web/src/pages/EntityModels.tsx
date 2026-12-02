import { PlusOutlined, RightOutlined } from "@ant-design/icons";
import {
  Alert,
  App,
  Button,
  Switch,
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
import { Link, useSearchParams } from "react-router-dom";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import {
  modelTerms,
  refCode,
  type EntityModel,
  type Ref,
  type Relation,
  type Release,
  type ReleaseItem,
} from "../api/metamodel";
import { DomainSelect } from "../components/DomainSelect";
import { modelLabel } from "../components/ModelFields";
import { RelationChoices } from "../components/ModelingForm";
import { ErrorAlert, PageHeader, revealFormErrors, TermStatusTag } from "../components/common";

const CARDINALITY: Record<string, string> = {
  one_to_one: "一對一",
  many_to_one: "多對一",
  one_to_many: "一對多",
  many_to_many: "多對多",
};
type RelationInput = {
  from_role?: string;
  to_role?: string;
  label?: string;
  inverse_label?: string;
  optional?: boolean;
  from: number;
  to: number;
  name: string;
  cardinality: string;
  join_keys: { from: number; to: number }[];
  description?: string | null;
};

type Attribute = EntityModel["attributes"][number];

/** 以後端相同的規則比對兩側資料型別，尚無型別宣告的既有屬性可照常使用。 */
function compatible(left: Attribute, right: Attribute) {
  const from = left.spec?.data_type;
  const to = right.spec?.data_type;
  return !from || !to || from === to;
}

/** 關聯鍵只有一個有效候選時自動填入；多個候選交由建模人員選取。 */
function JoinAttribute({
  id,
  choices,
  value,
  onChange,
  onSelect,
}: {
  id?: string;
  choices?: Attribute[];
  value?: number;
  onChange?: (value: number) => void;
  onSelect?: (value: number) => void;
}) {
  const sole = choices?.length === 1 ? choices[0] : undefined;
  useEffect(() => {
    if (sole && value == null) onChange?.(sole.id);
  }, [sole?.id, value, onChange]);
  if (sole && (value == null || value === sole.id))
    return (
      <span id={id}>
        {sole.name} · {sole.code}
      </span>
    );
  return (
    <Select
      id={id}
      value={value}
      showSearch
      optionFilterProp="label"
      loading={!choices}
      disabled={!choices?.length}
      placeholder={!choices ? "載入中" : choices.length ? "選擇屬性" : "無相容屬性"}
      options={choices?.map((attr) => ({ value: attr.id, label: attr.name + " · " + attr.code }))}
      onChange={(next) => {
        onChange?.(next);
        onSelect?.(next);
      }}
    />
  );
}

/** 編輯關聯鍵時只提供兩側實體的屬性，保留複合鍵的順序，讓後端檢查資料型別。 */
function RelationEditor({
  model,
  relation,
  onClose,
  onSaved,
}: {
  model: EntityModel;
  relation?: Relation;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form] = Form.useForm<RelationInput>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const all = useQuery(() => modelTerms(undefined, "entity"), []);
  const from = Form.useWatch("from", form) ?? relation?.from.id ?? model.entity.id;
  const to = Form.useWatch("to", form) ?? relation?.to.id;
  const left = useQuery(
    () => (from && from !== model.entity.id ? api.get<EntityModel>(`/entities/${from}/model`) : null),
    [from],
  );
  const keys = Form.useWatch("join_keys", form);
  const right = useQuery(
    () => (to && to !== model.entity.id ? api.get<EntityModel>(`/entities/${to}/model`) : null),
    [to],
  );
  const sourceModel =
    from === model.entity.id ? model : left.data?.entity.id === from ? left.data : undefined;
  const targetModel = to === model.entity.id ? model : right.data?.entity.id === to ? right.data : undefined;
  const options = (refs: Ref[]) => refs.map((r) => ({ value: r.id, label: `${r.name} · ${refCode(r)}` }));
  /** 建立時傳兩端識別碼，修改時只提交可變動的名稱、基數、關聯鍵與說明。 */
  async function save(v: RelationInput) {
    setSaving(true);
    setError(undefined);
    try {
      const { from, to, ...attrs } = v;
      if (relation)
        await api.patch(`/entity-relations/${relation.id}`, {
          ...attrs,
          description: attrs.description || null,
        });
      else {
        const sourceKey = sourceModel?.attributes.find((attr) => attr.id === attrs.join_keys[0]?.from);
        const name = (
          "to_" +
          (targetModel?.entity.code ?? to) +
          "_by_" +
          (sourceKey?.code ?? attrs.join_keys[0]?.from)
        )
          .replace(/[^a-z0-9_]/g, "_")
          .slice(0, 64);
        await api.post("/entity-relations", { from, to, ...attrs, name: attrs.name || name });
      }
      onSaved();
    } catch (e) {
      setError(e);
    } finally {
      setSaving(false);
    }
  }
  return (
    <Modal
      open
      title={relation ? "編輯實體關係" : "新增實體關係"}
      width={660}
      onCancel={onClose}
      onOk={() => form.submit()}
      confirmLoading={saving}
      okText="儲存關係"
    >
      <ErrorAlert error={error ?? all.error ?? left.error ?? right.error} />
      <Form
        form={form}
        layout="vertical"
        onFinish={save}
        onFinishFailed={revealFormErrors}
        initialValues={
          relation
            ? {
                ...relation,
                from: relation.from.id,
                to: relation.to.id,
                join_keys: relation.join_keys.map((k) => ({ from: k.from.id, to: k.to.id })),
              }
            : { from, optional: true, cardinality: "many_to_one", join_keys: [{}] }
        }
      >
        <div className="model-fields">
          <Form.Item hidden name="from">
            <Input />
          </Form.Item>
          <div>
            <span className="muted">起點實體</span>
            <div>{relation?.from.name ?? model.entity.name}</div>
          </div>
          {relation ? (
            <>
              <Form.Item hidden name="to">
                <Input />
              </Form.Item>
              <div>
                <span className="muted">終點實體</span>
                <div>{relation.to.name}</div>
              </div>
            </>
          ) : (
            <Form.Item label="終點實體" name="to" rules={[{ required: true }]}>
              <Select
                showSearch
                optionFilterProp="label"
                options={options(all.data ?? [])}
                onChange={() => form.setFieldValue("join_keys", [{}])}
              />
            </Form.Item>
          )}
          <Form.Item label="關聯基數" name="cardinality" rules={[{ required: true }]}>
            <Select options={Object.entries(CARDINALITY).map(([value, label]) => ({ value, label }))} />
          </Form.Item>
        </div>
        {to && (
          <Form.List name="join_keys">
            {(fields, { add, remove }) => (
              <>
                {fields.map((field) => {
                  const pair = keys?.[field.name];
                  const source = sourceModel?.attributes.find((attr) => attr.id === pair?.from);
                  const target = targetModel?.attributes.find((attr) => attr.id === pair?.to);
                  const left =
                    targetModel &&
                    sourceModel?.attributes.filter(
                      (a) => a.id === pair?.from || targetModel.attributes.some((b) => compatible(a, b)),
                    );
                  const right = targetModel?.attributes.filter(
                    (b) => b.id === pair?.to || !source || compatible(source, b),
                  );
                  return (
                    <div className="join-pair" key={field.key}>
                      <Form.Item label="起點屬性" name={[field.name, "from"]} rules={[{ required: true }]}>
                        <JoinAttribute
                          choices={left}
                          onSelect={(id) => {
                            const next = left?.find((a) => a.id === id);
                            if (next && target && !compatible(next, target))
                              form.setFieldValue(["join_keys", field.name, "to"], undefined);
                          }}
                        />
                      </Form.Item>
                      <Form.Item label="終點屬性" name={[field.name, "to"]} rules={[{ required: true }]}>
                        <JoinAttribute choices={right} />
                      </Form.Item>
                      {fields.length > 1 && <Button onClick={() => remove(field.name)}>移除</Button>}
                    </div>
                  );
                })}
                {sourceModel &&
                  targetModel &&
                  (sourceModel.attributes.length > 1 || targetModel.attributes.length > 1) && (
                    <Button onClick={() => add({})}>加入關聯鍵</Button>
                  )}
              </>
            )}
          </Form.List>
        )}
        <details className="form-options">
          <summary>關係命名、角色與說明</summary>
          <div className="model-fields">
            <Form.Item
              label="關係名稱"
              name="name"
              rules={[{ required: !!relation, pattern: /^[a-z][a-z0-9_]{0,63}$/ }]}
            >
              <Input placeholder="依終點及關聯鍵產生" />
            </Form.Item>
            <Form.Item label="起點角色" name="from_role">
              <Input />
            </Form.Item>
            <Form.Item label="終點角色" name="to_role">
              <Input />
            </Form.Item>
            <Form.Item label="正向名稱" name="label">
              <Input />
            </Form.Item>
            <Form.Item label="反向名稱" name="inverse_label">
              <Input />
            </Form.Item>
            <Form.Item label="允許缺少對應列" name="optional" valuePropName="checked">
              <Switch />
            </Form.Item>
          </div>
          <Form.Item label="說明" name="description">
            <Input.TextArea />
          </Form.Item>
        </details>
      </Form>
    </Modal>
  );
}

/** 按實體顯示關係圖、屬性與指標。切到凍結發布時依快照取實體列表與鍵，並關閉即時編輯。 */
export default function EntityModels({ writable }: { writable: boolean }) {
  const [params, setParams] = useSearchParams();
  const domain = params.get("domain") || undefined;
  const tag = params.get("tag") || undefined;
  const release = domain && tag ? `${domain}@${tag}` : undefined;
  const selected = Number(params.get("entity")) || undefined;
  const [editor, setEditor] = useState<Relation | "new">();
  const [error, setError] = useState<unknown>();
  const { message } = App.useApp();
  const list = useQuery<Ref[]>(
    () =>
      release
        ? api
            .get<{ items: ReleaseItem[] }>(`/domains/${domain}/releases/${tag}`)
            .then((r) => r.items.map((i) => i.term).filter((t) => t.term_type === "entity"))
        : modelTerms(domain, "entity"),
    [domain, tag],
  );
  const id = selected ?? list.data?.[0]?.id;
  const model = useQuery(
    () => (id ? api.get<EntityModel>(`/entities/${id}/model`, { release }) : null),
    [id, release],
  );
  const releaseDomain = domain ?? model.data?.entity.domain;
  const releases = useQuery(
    () => (releaseDomain ? api.get<Release[]>(`/domains/${releaseDomain}/releases`) : null),
    [releaseDomain],
  );
  const data = model.data;
  const edit = writable && !release;
  /** 在關係圖中切換實體時沿用目前發布，在即時視圖則跟隨所選實體的業務域。 */
  function selectEntity(ref: Ref) {
    setEditor(undefined);
    setParams({ domain: release ? domain! : ref.domain, entity: String(ref.id), ...(tag ? { tag } : {}) });
  }
  /** 刪除關係後重新讀取模型，以後端回傳的關聯鍵為準。 */
  async function remove(rel: Relation) {
    try {
      await api.del(`/entity-relations/${rel.id}`);
      setError(undefined);
      model.reload();
    } catch (e) {
      setError(e);
    }
  }
  /** 以目前生效的關聯鍵執行驗證，顯示證據編號以便追查。 */
  async function verify(r: Relation) {
    try {
      const e = await api.post<{ id: number; state: string }>(`/entity-relations/${r.id}:verify`);
      message.info(`驗證 ${e.state}，證據 #${e.id}`);
      model.reload();
    } catch (e) {
      setError(e);
    }
  }
  const termLink = (r: Ref) => (release ? r.name : <Link to={`/terms?id=${r.id}`}>{r.name}</Link>);
  return (
    <div className="page">
      <PageHeader title="實體模型" />
      <div className="panel toolbar model-filters">
        <DomainSelect
          value={domain}
          allowClear
          placeholder="全部業務域"
          onChange={(domain) => {
            setEditor(undefined);
            setParams(domain ? { domain } : {});
          }}
        />
        {(list.data?.length ?? 0) > 1 && <Select
          className="ref-select"
          aria-label="選擇實體"
          placeholder="選擇實體"
          showSearch
          optionFilterProp="label"
          value={id}
          options={list.data?.map((r) => ({ value: r.id, label: `${r.name} · ${refCode(r)}` }))}
          onChange={(id) => {
            const r = list.data?.find((t) => t.id === id);
            if (r) selectEntity(r);
          }}
        />}
        {(!!tag || !!releases.data?.length) && <Select
          aria-label="模型發布"
          placeholder="目前模型"
          allowClear
          value={tag}
          options={releases.data?.map((r) => ({ value: r.tag, label: r.ref }))}
          onChange={(tag) =>
            setParams({ ...(releaseDomain ? { domain: releaseDomain } : {}), ...(tag ? { tag } : {}) })
          }
        />}
      </div>
      {edit && data?.entity && <RelationChoices key={data.entity.id} domain={data.entity.domain} entity={data.entity.code} onChanged={model.reload}/>}
      <ErrorAlert error={model.error ?? list.error ?? releases.error ?? error} />
      {!id && !list.loading && <Empty description="尚無實體模型" />}
      {data && (
        <>
          <section className="panel model-stack">
            <div className="model-heading">
              <div>
                <h2>{data.entity.name}</h2>
                <code>{refCode(data.entity)}</code>
              </div>
              <Space wrap>
                <TermStatusTag status={data.entity.status} />
                {!release && <Link to={`/terms?id=${id}`}>術語詳情</Link>}
              </Space>
            </div>
            <dl className="entity-facts">
              <div>
                <dt>粒度</dt>
                <dd>{data.entity.spec?.grain ?? "—"}</dd>
              </div>
              <div>
                <dt>主數據集</dt>
                <dd>{data.entity.spec?.primary_dataset?.ref ?? "—"}</dd>
              </div>
              <div>
                <dt>主鍵</dt>
                <dd>{data.entity.spec?.keys?.map((r) => r.code).join("、") || "—"}</dd>
              </div>
            </dl>
          </section>
          <div className="entity-workspace">
            <section className="panel model-stack">
              <div className="model-heading">
                <h2>屬性</h2>
                {edit && (
                  <Link
                    to={`/terms?new=attribute&domain=${data.entity.domain}&entity=${refCode(data.entity)}`}
                  >
                    新增屬性
                  </Link>
                )}
              </div>
              <Table
                rowKey="id"
                size="small"
                pagination={false}
                scroll={{ x: 440 }}
                dataSource={data.attributes}
                columns={[
                  { title: "屬性", render: (_, r) => termLink(r) },
                  { title: "編碼", dataIndex: "code" },
                  { title: "種類", render: (_, r) => modelLabel(r.spec?.kind) },
                  { title: "資料型別", render: (_, r) => modelLabel(r.spec?.data_type) },
                  { title: "主鍵", render: (_, r) => (r.spec?.is_key ? <Tag color="blue">主鍵</Tag> : "—") },
                ]}
              />
            </section>
            <section className="panel model-stack">
              <div className="model-heading">
                <h2>實體關係</h2>
                {edit && (
                  <Button icon={<PlusOutlined />} onClick={() => setEditor("new")}>
                    新增關係
                  </Button>
                )}
              </div>
              {data.relations_recorded === false ? (
                <Alert type="info" message="此歷史發布未記錄實體關係。" />
              ) : (
                !data.relations.length && (
                  <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="尚無實體關係" />
                )
              )}
              {data.relations.map((r) => (
                <div className="relation-row" key={r.id}>
                  <div className="relation-path">
                    <Button onClick={() => selectEntity(r.from)}>{r.from.name}</Button>
                    <div className="relation-edge">
                      <strong>{r.label ?? r.name}</strong>
                      {r.verification_state && <Tag>{r.verification_state}</Tag>}
                      <span>{CARDINALITY[r.cardinality]}</span>
                    </div>
                    <RightOutlined />
                    <Button onClick={() => selectEntity(r.to)}>{r.to.name}</Button>
                  </div>
                  <div>
                    {r.join_keys.map((k) => (
                      <code className="join-code" key={`${k.from.id}:${k.to.id}`}>
                        {k.from.code} = {k.to.code}
                      </code>
                    ))}
                  </div>
                  {r.description && <div>{r.description}</div>}
                  {edit && (
                    <Space>
                      <Button size="small" onClick={() => verify(r)}>
                        驗證基數
                      </Button>
                      <Button size="small" onClick={() => setEditor(r)}>
                        編輯關係
                      </Button>
                      <Popconfirm title="刪除此實體關係？" onConfirm={() => remove(r)}>
                        <Button size="small" danger>
                          刪除
                        </Button>
                      </Popconfirm>
                    </Space>
                  )}
                </div>
              ))}
            </section>
          </div>
          <div className="card-grid">
            {[
              { title: "相關指標", refs: data.metrics },
              { title: "相關規則", refs: data.rules },
            ].map((group) => (
              <section className="panel" key={group.title}>
                <h2>{group.title}</h2>
                {group.refs.length ? (
                  group.refs.map((t) => (
                    <p key={t.id}>
                      {termLink(t)} <code>{t.code}</code>
                    </p>
                  ))
                ) : (
                  <span className="muted">尚無資料</span>
                )}
              </section>
            ))}
          </div>
          {editor && edit && (
            <RelationEditor
              model={data}
              relation={editor === "new" ? undefined : editor}
              onClose={() => setEditor(undefined)}
              onSaved={() => {
                setEditor(undefined);
                message.success("關係已儲存");
                model.reload();
              }}
            />
          )}
        </>
      )}
    </div>
  );
}
