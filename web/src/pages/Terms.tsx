import { BindingChecks } from "../components/BindingChecks";
import { PlusOutlined } from "@ant-design/icons";
import {
  App,
  Button,
  Divider,
  Checkbox,
  Drawer,
  Dropdown,
  Empty,
  Form,
  Input,
  Alert,
  Popconfirm,
  Tabs,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from "antd";
import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { refCode, type RevisionDetail, type Validation } from "../api/metamodel";
import type { Role } from "../api/account";
import { ModelingForm, modelingTypes, type ModelingGroup, RelationChoices } from "../components/ModelingForm";
import TermEditor from "../components/TermEditor";
import { Changes, Impact, TermVersions } from "../components/TermVersions";
import { modelLabel } from "../components/ModelFields";
import { api } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import type { AliasBinding, Term, TermContext, TermPage, TermStatus, TermType } from "../api/types";
import {
  ErrorAlert,
  FieldBindingLine,
  PageHeader,
  TERM_TYPE_TEXT,
  TermStatusTag,
  ValueMappingLine,
} from "../components/common";
import { DomainSelect, SubjectSelect } from "../components/DomainSelect";

const TYPE_OPTIONS = Object.entries(TERM_TYPE_TEXT).map(([value, label]) => ({ value, label }));
const STATUS_OPTIONS = [
  { value: "draft", label: "草稿" },
  { value: "in_review", label: "審核中" },
  { value: "published", label: "已發布" },
  { value: "deprecated", label: "已廢棄" },
];
const ALIAS_TYPES = ["slang", "abbr", "colloquial", "english", "typo", "legacy", "synonym"].map((v) => ({
  value: v,
  label: v,
}));

/** 生命週期操作：根據當前狀態給出可執行的動作。 */
const ACTIONS: Record<TermStatus, { action: string; label: string; danger?: boolean }[]> = {
  draft: [{ action: "submit", label: "提交審核" }],
  in_review: [
    { action: "approve", label: "審核通過" },
    { action: "reject", label: "駁回", danger: true },
  ],
  published: [{ action: "deprecate", label: "廢棄", danger: true }],
  deprecated: [],
};

/** 術語詳情抽屜：基本信息、生命週期操作、別名管理、數據綁定。 */
function TermDrawer({
  termId,
  role,
  onClose,
  onChanged,
}: {
  termId: number;
  role: Role;
  onClose: () => void;
  onChanged: () => void;
}) {
  const { message } = App.useApp();
  const ctx = useQuery(() => (termId ? api.get<TermContext>(`/terms/${termId}/context`) : null), [termId]);
  const aliases = useQuery(() => (termId ? api.get<AliasBinding[]>(`/terms/${termId}/aliases`) : null), [termId]);
  const [form] = Form.useForm();
  const info = useQuery(() => api.get<Term>(`/terms/${termId}`), [termId]);
  const t = info.data;
  const ambiguous = Form.useWatch("ambiguous", form);
  const rev = useQuery(
    () => (t?.revision ? api.get<RevisionDetail>(`/terms/${termId}/revision`) : null),
    [termId, t?.revision],
  );
  const [editing, setEditing] = useState(false);
  const [validation, setValidation] = useState<Validation>();
  const canWrite = role !== "reader";
  const canReview = role === "admin" || role === "reviewer";
  const state = t?.revision?.status ?? t?.status;
  const [reviewNote,setReviewNote]=useState("");
  /** 同步管理資料與消費視圖，撤回舊校驗結果。 */
  function refresh() {
    info.reload();
    ctx.reload();
    aliases.reload();
    setValidation(undefined);
    onChanged();
  }
  /** 展示服務端完整性校驗報告。提交修訂時由後端另行校驗預覽。 */
  async function validate() {
    try {
      setValidation(await api.post<Validation>(`/terms/${termId}:validate`));
    } catch (e) {
      message.error(errorText(e));
    }
  }

  /** 執行生命週期動作後刷新抽屜與列表。 */
  const transition = async (action: string) => {
    try {
      await api.post(
        `/terms/${termId}:${action}`,
        action === "approve" || action === "reject" ? { comment: reviewNote } : undefined,
      );
      message.success("已更新狀態");
      setReviewNote("");
      refresh();
    } catch (e) {
      message.error(errorText(e));
    }
  };

  /** 新增別名：已發布術語由審核員添加時直接生效，否則進入草稿。 */
  const addAlias = async (v: { text: string; alias_type: string; scope_domain?: string }) => {
    try {
      await api.post(`/terms/${termId}/aliases`, v);
      message.success("別名已添加");
      form.resetFields();
      aliases.reload();
    } catch (e) {
      message.error(errorText(e));
    }
  };

  /** 審核通過草稿別名。 */
  const approveAlias = async (id: number) => {
    try {
      await api.post(`/alias-bindings/${id}:approve`);
      aliases.reload();
    } catch (e) {
      message.error(errorText(e));
    }
  };

  return (
    <Drawer open onClose={onClose} width="min(760px, 100vw)" title={t ? t.name : "術語"} destroyOnClose>
      <ErrorAlert error={info.error ?? ctx.error ?? aliases.error ?? rev.error} />
      {t && (
        <>
          <div className="model-stack">
            {t.revision && (
              <Alert
                type="info"
                showIcon
                message={`v${t.revision.base_version} 的${t.revision.status === "draft" ? "草稿修訂" : "待審修訂"}`}
              />
            )}
            {canReview && !t.review_batch && state === "in_review" && <Input aria-label="術語審核意見" placeholder="審核意見（選填）" value={reviewNote} onChange={(e) => setReviewNote(e.target.value)} />}
            <Space wrap>
              {canWrite && t.status !== "deprecated" && state !== "in_review" && (
                <Button disabled={!!t.revision && !rev.data} onClick={() => setEditing(true)}>
                  修改完整表單
                </Button>
              )}
              {canWrite && t.review_batch && <Link to={"/import?batch=" + encodeURIComponent(t.review_batch)}>查看所屬審核批次</Link>}
              {state && !t.review_batch &&
                ACTIONS[state]
                  .filter((a) => !(t.generated_by && t.visibility === "internal") && (a.action === "submit" ? canWrite : canReview))
                  .map((a) =>
                    a.action === "deprecate" ? (
                      <Popconfirm
                        key={a.action}
                        title="廢棄此術語？"
                        description={<Impact id={termId} />}
                        onConfirm={() => transition(a.action)}
                      >
                        <Button danger>{a.label}</Button>
                      </Popconfirm>
                    ) : (
                      <Button
                        key={a.action}
                        danger={a.danger}
                        type={a.danger ? "default" : "primary"}
                        onClick={() => transition(a.action)}
                      >
                        {a.label}
                      </Button>
                    ),
                  )}
            </Space>
          </div>
          <Tabs
            items={[
              {
                key: "term",
                label: "基本",
                children: (
                  <Space direction="vertical" size={16} style={{ width: "100%" }}>
                    <dl className="kv" style={{ margin: 0 }}>
                      <dt>編碼</dt>
                      <dd className="mono">
                        {t.domain}/{t.code}
                      </dd>
                      <dt>狀態</dt>
                      <dd>
                        <TermStatusTag status={t.status} /> <span className="muted">v{t.version}</span>
                      </dd>
                      <dt>類型</dt>
                      <dd>{TERM_TYPE_TEXT[t.term_type]}</dd>
                      <dt>主題域</dt>
                      <dd>{t.subject ?? "—"}</dd>
                      <dt>英文名</dt>
                      <dd>{t.name_en ?? "—"}</dd>
                      <dt>定義</dt>
                      <dd>{t.definition ?? "—"}</dd>
                      <dt>口徑</dt>
                      <dd>{t.formula ? <Typography.Text code>{t.formula}</Typography.Text> : "—"}</dd>
                    </dl>
                    {canWrite && t.term_type === "entity" && <RelationChoices domain={t.domain} entity={t.code} onChanged={refresh}/>}
                    {canWrite && (t.term_type === "dimension" || (t.term_type === "attribute" && ["time","dimension"].includes(String(t.spec?.kind)))) && <Link to={"/terms?new=dimension-values&domain="+t.domain+"&dimension="+t.code}>從欄位取值</Link>}
                    <details className="form-options"><summary>進階治理資料</summary><dl className="kv">
                      <dt>可見性</dt><dd>{t.visibility==="internal"?"內部":"公開"}</dd><dt>負責人</dt><dd>{t.owner??"—"}</dd>
                      <dt>管理人</dt><dd>{t.steward??"—"}</dd><dt>範圍</dt><dd>{t.scope?JSON.stringify(t.scope):"—"}</dd>
                      <dt>生效期間</dt><dd>{t.valid_from??"—"} 至 {t.valid_to??"—"}</dd><dt>敏感等級</dt><dd>{t.spec?.sensitivity??"—"}</dd>
                    </dl></details>
                    <Divider orientation="left" plain style={{ margin: 0 }}>
                      別名 / 黑話
                    </Divider>
                    <Table<AliasBinding>
                      size="small"
                      rowKey="id"
                      pagination={false}
                      dataSource={aliases.data ?? []}
                      columns={[
                        { title: "文本", dataIndex: "text" },
                        { title: "語言", dataIndex: "locale" },
                        {
                          title: "澄清問題",
                          render: (_, a) => (a.ambiguous ? (a.clarification ?? "需要確認") : "—"),
                        },
                        { title: "類型", dataIndex: "alias_type", width: 100 },
                        {
                          title: "作用域",
                          dataIndex: "scope_domain",
                          width: 110,
                          render: (v) => v ?? <span className="muted">全局</span>,
                        },
                        {
                          title: "狀態",
                          dataIndex: "status",
                          width: 120,
                          render: (v, r) =>
                            v === "published" ? (
                              <Tag color="success">生效</Tag>
                            ) : (
                              <Space size={4}>
                                <Tag>草稿</Tag>
                                {canReview && <Button
                                  size="small"
                                  type="link"
                                  onClick={() => approveAlias(r.id)}
                                >
                                  通過
                                </Button>}
                              </Space>
                            ),
                        },
                      ]}
                    />
                    {canWrite && <Form
                      form={form}
                      layout="inline"
                      onFinish={addAlias}
                      initialValues={{ alias_type: "slang", locale: "zh" }}
                      style={{ rowGap: 8 }}
                    >
                      <Form.Item name="text" rules={[{ required: true, message: "請輸入別名" }]}>
                        <Input placeholder="新別名，如：流水" style={{ width: 180 }} />
                      </Form.Item>
                      <details className="form-options"><summary>別名類型、語言與適用範圍</summary>
                      <Form.Item name="alias_type" label="別名類型">
                        <Select options={ALIAS_TYPES} style={{ width: 120 }} />
                      </Form.Item>
                      <Form.Item name="locale" label="語言">
                        <Input maxLength={16} style={{ width: 72 }} />
                      </Form.Item>
                      <Form.Item name="ambiguous" valuePropName="checked">
                        <Checkbox>多義</Checkbox>
                      </Form.Item>
                      {ambiguous && <Form.Item name="clarification" preserve={false}>
                        <Input placeholder="澄清問題" />
                      </Form.Item>}
                      <Form.Item name="scope_domain">
                        <DomainSelect allowClear placeholder="全局" style={{ minWidth: 130 }} />
                      </Form.Item>
                      </details>
                      <Form.Item>
                        <Button htmlType="submit" icon={<PlusOutlined />}>
                          添加
                        </Button>
                      </Form.Item>
                    </Form>}

                    <Divider orientation="left" plain style={{ margin: 0 }}>
                      數據綁定
                    </Divider>
                    {ctx.data && (ctx.data.field_bindings.length || ctx.data.value_mappings.length) ? (
                      <Space direction="vertical" size={8} style={{ width: "100%" }}>
                        {ctx.data.field_bindings.map((b) => (
                          <FieldBindingLine key={`f${b.id}`} b={b} />
                        ))}
                        {ctx.data.value_mappings.map((v) => (
                          <ValueMappingLine key={`v${v.id}`} v={v} />
                        ))}
                      </Space>
                    ) : (
                      <Empty
                        image={Empty.PRESENTED_IMAGE_SIMPLE}
                        description="尚未綁定，可在「清單導入」中批量添加"
                      />
                    )}
                  </Space>
                ),
              },
              {
                key: "model",
                label: "口徑",
                children: (
                  <div className="model-stack">
                    <div className="toolbar">
                      {t.spec ? (
                        <Tag color="geekblue">{t.spec.kind ? modelLabel(t.spec.kind) : "已建模"}</Tag>
                      ) : (
                        <Tag>尚未建模</Tag>
                      )}
                      <Button onClick={validate}>校驗目前模型</Button>
                      {t.term_type === "entity" && (
                        <Link to={`/models?domain=${t.domain}&entity=${t.id}`}>開啟實體模型</Link>
                      )}
                    </div>
                    {validation && (
                      <Alert
                        type={validation.valid ? "success" : "warning"}
                        showIcon
                        message={
                          validation.modeled
                            ? validation.valid
                              ? "模型校驗通過"
                              : "模型需要修正"
                            : "尚未建立結構化定義"
                        }
                        description={[...validation.issues, ...(validation.warnings ?? [])].map((i) => (
                          <div key={i.path + i.message}>
                            <code>{i.path}</code> {i.message}
                          </div>
                        ))}
                      />
                    )}
                    <Impact id={t.id} />
                    {t.spec && (
                      <details open>
                        <summary>目前模型定義</summary>
                        <pre className="model-json">
                          {JSON.stringify(
                            t.spec,
                            (_key, v) =>
                              v && typeof v === "object" && "domain" in v && "code" in v ? refCode(v) : v,
                            2,
                          )}
                        </pre>
                      </details>
                    )}
                    {rev.data && (
                      <>
                        <strong>待審修訂差異</strong>
                        <Changes changes={rev.data.changes} />
                      </>
                    )}
                  </div>
                ),
              },
              {
                key: "verification",
                label: "綁定與審核",
                children: (
                  <BindingChecks
                    id={t.id}
                    writable={canWrite}
                    reviewer={canReview}
                    restricted={t.spec?.sensitivity === "restricted"}
                    hasMappings={!!ctx.data?.value_mappings.length || !!ctx.data?.field_bindings.length || ["attribute","dimension"].includes(t.term_type)}
                  />
                ),
              },
              { key: "versions", label: "版本", children: <TermVersions key={t.version} id={t.id} /> },
            ]}
          />
          {editing && (
            <TermEditor
              term={rev.data?.preview ?? t}
              note={t.revision?.change_note}
              onClose={() => setEditing(false)}
              onSaved={() => {
                setEditing(false);
                refresh();
              }}
            />
          )}
        </>
      )}
    </Drawer>
  );
}

/** 術語列表頁：按業務域、主題域、類型、狀態、名稱過濾。 */
export default function TermsPage({ role }: { role: Role }) {
  const [domain, setDomain] = useState<string>();
  const [subject, setSubject] = useState<string>();
  const [type, setType] = useState<TermType>();
  const [status, setStatus] = useState<TermStatus>();
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const [params, setParams] = useSearchParams();
  const openId = Number(params.get("id")) || undefined;
  const setOpenId = (id?: number) => setParams(id ? { id: String(id) } : {});
  const creating = params.has("new");
  const pageSize = 15;
  const [showGenerated, setShowGenerated] = useState(false);
  const [lastBatch,setLastBatch]=useState("");
  const simpleGroup=params.get("new") as ModelingGroup;
  const simple=Object.hasOwn(modelingTypes,simpleGroup);

  const list = useQuery(
    () =>
      api.get<TermPage>("/terms", {
        domain,
        subject,
        term_type: type,
        core: !type && !showGenerated,
        hide_generated: !showGenerated,
        visibility: !type && !showGenerated ? "public" : undefined,
        status,
        q,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    [domain, subject, type, status, q, page, showGenerated],
  );

  return (
    <div className="page">
      <PageHeader
        title="術語與黑話"
        desc="標準術語、別名（黑話 / 縮寫 / 口語）及其數據綁定"
        extra={role !== "reader" &&
          <Dropdown trigger={["click"]} menu={{items:[
            ...Object.entries(modelingTypes).map(([key,label])=>({key,label})),
            {key:"advanced",label:"進階",children:TYPE_OPTIONS.map(({value,label})=>({key:"full-"+value,label:value==="rule"?"數據校驗與決策表":label}))}
          ],onClick:({key})=>setParams({new:key,...(domain?{domain}:{})})}}>
            <Button type="primary" icon={<PlusOutlined/>}>新建術語</Button>
          </Dropdown>
        }
      />
      <div className="panel toolbar">
        <DomainSelect
          value={domain}
          onChange={(v) => {
            setDomain(v);
            setSubject(undefined);
            setPage(1);
          }}
          allowClear
          placeholder="全部業務域"
        />
        <SubjectSelect
          domain={domain}
          value={subject}
          onChange={(v) => {
            setSubject(v);
            setPage(1);
          }}
        />
        <Select
          allowClear
          placeholder="全部類型"
          options={TYPE_OPTIONS}
          value={type}
          onChange={(v) => {
            setType(v);
            setPage(1);
          }}
          style={{ width: 130 }}
        />
        <Select
          allowClear
          placeholder="全部狀態"
          options={STATUS_OPTIONS}
          value={status}
          onChange={(v) => {
            setStatus(v);
            setPage(1);
          }}
          style={{ width: 130 }}
        />
        <Checkbox checked={showGenerated} onChange={e=>{setShowGenerated(e.target.checked);setPage(1);}}>顯示系統生成</Checkbox>
        <Input.Search
          className="grow"
          placeholder="按名稱搜索"
          allowClear
          onSearch={(v) => {
            setQ(v);
            setPage(1);
          }}
        />
        {list.error && <Button onClick={list.reload}>重試</Button>}
      </div>
      {lastBatch && <Alert type="success" showIcon message={<Link to={"/import?batch="+lastBatch}>已加入審核批次 · 查看批次</Link>}/>}
      <ErrorAlert error={list.error} />
      <Table<Term>
        scroll={{ x: 700 }}
        rowKey="id"
        loading={list.loading}
        dataSource={list.data?.items ?? []}
        onRow={(r) => ({ onClick: () => setOpenId(r.id), style: { cursor: "pointer" } })}
        pagination={{
          current: page,
          pageSize,
          total: list.data?.total ?? 0,
          onChange: setPage,
          showSizeChanger: false,
          hideOnSinglePage: true,
        }}
        columns={[
          {
            title: "標準名稱",
            dataIndex: "name",
            render: (v, r) => (
              <Space direction="vertical" size={0}>
                <Link to={`/terms?id=${r.id}`} onClick={(event) => event.stopPropagation()}>{v}</Link>
                {r.name_en && <span className="muted">{r.name_en}</span>}
              </Space>
            ),
          },
          {
            title: "編碼",
            render: (_, r) => (
              <span className="mono">
                {r.domain}/{r.code}
              </span>
            ),
          },
          { title: "主題域", dataIndex: "subject", render: (v) => v ?? <span className="muted">—</span> },
          { title: "類型", dataIndex: "term_type", width: 100, render: (v) => TERM_TYPE_TEXT[v] },
          { title: "狀態", dataIndex: "status", width: 100, render: (v) => <TermStatusTag status={v} /> },
          { title: "版本", dataIndex: "version", width: 70, render: (v) => `v${v}` },
        ]}
      />
      {openId && (
        <TermDrawer key={openId} role={role} termId={openId} onClose={() => setOpenId()} onChanged={list.reload} />
      )}
      {creating && simple && role !== "reader" && <ModelingForm key={simpleGroup+(params.get("dataset")??"")} group={simpleGroup} domain={params.get("domain")??domain} dataset={params.get("dataset")??undefined} dimension={params.get("dimension")??undefined} onClose={()=>setParams({})}
        onSaved={batch=>{setLastBatch(batch);setParams({});list.reload();}}/>}
      {creating && !simple && role !== "reader" && (
        <TermEditor
          defaults={{
            domain: params.get("domain") ?? domain,
            type: TYPE_OPTIONS.find((t) => t.value === params.get("new")?.replace(/^full-/, ""))?.value as TermType | undefined,
            subject: (params.get("domain") ?? domain) === domain ? subject : undefined,
            entity: params.get("entity") ?? undefined,
          }}
          onClose={() => setParams({})}
          onSaved={(t) => {
            list.reload();
            setOpenId(t.id);
          }}
        />
      )}
    </div>
  );
}
