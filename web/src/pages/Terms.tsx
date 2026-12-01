import { PlusOutlined, ReloadOutlined } from "@ant-design/icons";
import {
  App,
  Button,
  Divider,
  Drawer,
  Empty,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from "antd";
import { useState } from "react";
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
function TermDrawer({ termId, onClose, onChanged }: { termId?: number; onClose: () => void; onChanged: () => void }) {
  const { message } = App.useApp();
  const ctx = useQuery(() => (termId ? api.get<TermContext>(`/terms/${termId}/context`) : null), [termId]);
  const aliases = useQuery(
    () => (termId ? api.get<AliasBinding[]>(`/terms/${termId}/aliases`) : null),
    [termId],
  );
  const [form] = Form.useForm();
  const t = ctx.data?.term;

  /** 執行生命週期動作後刷新抽屜與列表。 */
  const transition = async (action: string) => {
    try {
      await api.post(`/terms/${termId}:${action}`);
      message.success("已更新狀態");
      ctx.reload();
      onChanged();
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
    <Drawer open={!!termId} onClose={onClose} width={640} title={t ? t.name : "術語"} destroyOnClose>
      <ErrorAlert error={ctx.error} />
      {t && (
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
          <Space wrap>
            {ACTIONS[t.status].map((a) => (
              <Button key={a.action} danger={a.danger} type={a.danger ? "default" : "primary"} onClick={() => transition(a.action)}>
                {a.label}
              </Button>
            ))}
          </Space>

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
              { title: "類型", dataIndex: "alias_type", width: 100 },
              { title: "作用域", dataIndex: "scope_domain", width: 110, render: (v) => v ?? <span className="muted">全局</span> },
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
                      <Button size="small" type="link" onClick={() => approveAlias(r.id)}>
                        通過
                      </Button>
                    </Space>
                  ),
              },
            ]}
          />
          <Form form={form} layout="inline" onFinish={addAlias} initialValues={{ alias_type: "slang" }} style={{ rowGap: 8 }}>
            <Form.Item name="text" rules={[{ required: true, message: "請輸入別名" }]}>
              <Input placeholder="新別名，如：流水" style={{ width: 180 }} />
            </Form.Item>
            <Form.Item name="alias_type">
              <Select options={ALIAS_TYPES} style={{ width: 120 }} />
            </Form.Item>
            <Form.Item name="scope_domain">
              <DomainSelect allowClear placeholder="全局" style={{ minWidth: 130 }} />
            </Form.Item>
            <Form.Item>
              <Button htmlType="submit" icon={<PlusOutlined />}>
                添加
              </Button>
            </Form.Item>
          </Form>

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
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="尚未綁定，可在「映射導入」中批量添加" />
          )}
        </Space>
      )}
    </Drawer>
  );
}

/** 新建術語彈窗：別名以標籤形式輸入，創建後為草稿狀態。 */
function CreateTermModal({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (t: Term) => void }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const domain = Form.useWatch("domain", form);
  const [saving, setSaving] = useState(false);

  /** 提交表單，別名文本轉成 AliasIn 數組。 */
  const submit = async () => {
    const v = await form.validateFields();
    setSaving(true);
    try {
      const t = await api.post<Term>("/terms", {
        ...v,
        aliases: (v.aliases ?? []).map((text: string) => ({ text })),
      });
      message.success("已創建（草稿）");
      form.resetFields();
      onCreated(t);
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal title="新建術語" open={open} onCancel={onClose} onOk={submit} confirmLoading={saving} okText="創建" width={560}>
      <Form form={form} layout="vertical" initialValues={{ term_type: "metric" }}>
        <Space.Compact block>
          <Form.Item name="domain" label="業務域" rules={[{ required: true }]} style={{ flex: 1 }}>
            <DomainSelect />
          </Form.Item>
          <Form.Item name="subject" label="主題域" style={{ flex: 1, marginLeft: 12 }}>
            <SubjectSelect domain={domain} />
          </Form.Item>
        </Space.Compact>
        <Space.Compact block>
          <Form.Item name="name" label="標準名稱" rules={[{ required: true }]} style={{ flex: 1 }}>
            <Input placeholder="如：成交总额" />
          </Form.Item>
          <Form.Item
            name="code"
            label="編碼"
            rules={[{ required: true, pattern: /^[a-z][a-z0-9_.]*$/, message: "小寫字母開頭，僅含小寫字母、數字、_ 和 ." }]}
            style={{ flex: 1, marginLeft: 12 }}
          >
            <Input placeholder="如：gmv" />
          </Form.Item>
        </Space.Compact>
        <Form.Item name="term_type" label="類型" rules={[{ required: true }]}>
          <Select options={TYPE_OPTIONS} />
        </Form.Item>
        <Form.Item name="definition" label="定義">
          <Input.TextArea autoSize={{ minRows: 2 }} />
        </Form.Item>
        <Form.Item name="formula" label="口徑 / 公式">
          <Input />
        </Form.Item>
        <Form.Item name="aliases" label="別名 / 黑話" extra="輸入後回車，可添加多個">
          <Select mode="tags" open={false} placeholder="如：GMV、流水" />
        </Form.Item>
      </Form>
    </Modal>
  );
}

/** 術語列表頁：按業務域、主題域、類型、狀態、名稱過濾。 */
export default function TermsPage() {
  const [domain, setDomain] = useState<string>();
  const [subject, setSubject] = useState<string>();
  const [type, setType] = useState<TermType>();
  const [status, setStatus] = useState<TermStatus>();
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const [openId, setOpenId] = useState<number>();
  const [creating, setCreating] = useState(false);
  const pageSize = 15;

  const list = useQuery(
    () =>
      api.get<TermPage>("/terms", {
        domain,
        subject,
        term_type: type,
        status,
        q,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    [domain, subject, type, status, q, page],
  );

  return (
    <div className="page">
      <PageHeader
        title="術語與黑話"
        desc="標準術語、別名（黑話 / 縮寫 / 口語）及其數據綁定"
        extra={
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreating(true)}>
            新建術語
          </Button>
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
        <SubjectSelect domain={domain} value={subject} onChange={(v) => { setSubject(v); setPage(1); }} />
        <Select allowClear placeholder="全部類型" options={TYPE_OPTIONS} value={type} onChange={(v) => { setType(v); setPage(1); }} style={{ width: 130 }} />
        <Select allowClear placeholder="全部狀態" options={STATUS_OPTIONS} value={status} onChange={(v) => { setStatus(v); setPage(1); }} style={{ width: 130 }} />
        <Input.Search className="grow" placeholder="按名稱搜索" allowClear onSearch={(v) => { setQ(v); setPage(1); }} />
        <Button icon={<ReloadOutlined />} onClick={list.reload} />
      </div>
      <ErrorAlert error={list.error} />
      <Table<Term>
        rowKey="id"
        loading={list.loading}
        dataSource={list.data?.items ?? []}
        onRow={(r) => ({ onClick: () => setOpenId(r.id), style: { cursor: "pointer" } })}
        pagination={{ current: page, pageSize, total: list.data?.total ?? 0, onChange: setPage, showSizeChanger: false }}
        columns={[
          { title: "標準名稱", dataIndex: "name", render: (v, r) => <Space direction="vertical" size={0}><b>{v}</b>{r.name_en && <span className="muted">{r.name_en}</span>}</Space> },
          { title: "編碼", render: (_, r) => <span className="mono">{r.domain}/{r.code}</span> },
          { title: "主題域", dataIndex: "subject", render: (v) => v ?? <span className="muted">—</span> },
          { title: "類型", dataIndex: "term_type", width: 100, render: (v) => TERM_TYPE_TEXT[v] },
          { title: "狀態", dataIndex: "status", width: 100, render: (v) => <TermStatusTag status={v} /> },
          { title: "版本", dataIndex: "version", width: 70, render: (v) => `v${v}` },
        ]}
      />
      <TermDrawer termId={openId} onClose={() => setOpenId(undefined)} onChanged={list.reload} />
      <CreateTermModal
        open={creating}
        onClose={() => setCreating(false)}
        onCreated={(t) => {
          setCreating(false);
          list.reload();
          setOpenId(t.id);
        }}
      />
    </div>
  );
}
