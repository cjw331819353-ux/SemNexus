import { PlusOutlined } from "@ant-design/icons";
import { Alert, App, Button, Form, Input, Modal, Select, Space, Switch, Table, Tag, Typography } from "antd";
import { useState } from "react";
import { roles, type Account, type Role } from "../api/account";
import { api } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import { ErrorAlert, PageHeader } from "../components/common";

const roleOptions = Object.entries(roles).map(([value, label]) => ({ value, label }));

/** 管理員可邀請本地成員、重發設定連結，或調整本地與 OIDC 帳號的角色及啟用狀態。 */
export default function Accounts({ currentID }: { currentID: string }) {
  const { message, modal } = App.useApp();
  const { data, loading, error, reload } = useQuery(() => api.get<Account[]>("/auth/accounts"), []);
  const [form] = Form.useForm<{ username: string; role: Role }>();
  const [inviting, setInviting] = useState(false);
  const [busy, setBusy] = useState(false);
  const [link, setLink] = useState("");
  const [inviteError, setInviteError] = useState("");

  /** 提交角色或停用變更，從伺服器讀回資料後更新表格。 */
  async function update(account: Account, patch: { role?: Role; enabled?: boolean }) {
    setBusy(true);
    try {
      await api.patch("/auth/accounts/" + account.id, patch);
      reload();
    } catch (e) { message.error(errorText(e)); }
    finally { setBusy(false); }
  }

  /** 發出首張或替代邀請，只在此次彈窗展示含一次性憑據的網址。 */
  async function issue(values: { username: string; role: Role } | { id: string }) {
    setBusy(true);
    setInviteError("");
    try {
      const { url } = "id" in values
        ? await api.post<{ url: string }>("/auth/accounts/" + values.id + "/invitation")
        : await api.post<{ url: string }>("/auth/accounts", values);
      setInviting(false);
      form.resetFields();
      setLink(url);
      reload();
    } catch (e) {
      if ("id" in values) message.error(errorText(e));
      else setInviteError(errorText(e));
    } finally { setBusy(false); }
  }

  return <main className="page">
    <PageHeader title="帳號管理" extra={<Button type="primary" icon={<PlusOutlined />} onClick={() => {
      setInviteError(""); setInviting(true);
    }}>邀請成員</Button>} />
    <ErrorAlert error={error} />
    <Table<Account> rowKey="id" dataSource={data} loading={loading} scroll={{ x: 760 }}
      pagination={{ hideOnSinglePage: true, pageSize: 25 }} columns={[
        { title: "帳號", key: "name", render: (_, a) => <div><strong>{a.display_name}</strong>
          {a.subject && <div className="account-subject">{a.issuer} · {a.subject}</div>}</div> },
        { title: "登入方式", key: "source", render: (_, a) => a.issuer ? "公司 SSO" : "本地帳號" },
        { title: "角色", key: "role", render: (_, a) => a.id === currentID ? roles[a.role] : <Select aria-label={a.display_name + "的角色"}
          value={a.role} options={roleOptions} disabled={busy}
          onChange={(role) => update(a, { role })} /> },
        { title: "狀態", key: "status", render: (_, a) => <Space>
          {a.id !== currentID && <Switch aria-label={a.display_name + "的啟用狀態"} checked={a.enabled} disabled={busy}
            onChange={(enabled) => enabled ? update(a, { enabled }) : modal.confirm({
              title: "停用 " + a.display_name + "？", content: "此帳號將立即登出所有裝置。",
              okText: "停用", okButtonProps: { danger: true }, onOk: () => update(a, { enabled: false }),
            })} />}
          <Tag color={!a.enabled ? "default" : a.ready ? "success" : "gold"}>{!a.enabled ? "已停用" : a.ready ? "已啟用" : "待設定密碼"}</Tag>
        </Space> },
        { title: "密碼", key: "invite", render: (_, a) => a.issuer ? "由公司管理" :
          <Button disabled={busy || !a.enabled} onClick={() => issue({ id: a.id })}>產生設定連結</Button> },
      ]} />
    <Modal title="邀請本地成員" open={inviting} onCancel={() => setInviting(false)}
      onOk={() => form.submit()} confirmLoading={busy} okText="產生邀請連結">
      <Form layout="vertical" form={form} initialValues={{ role: "reader" }} onFinish={issue}>
        <Form.Item name="username" label="帳號" rules={[{ required: true, message: "請輸入帳號" },
          { pattern: /^[a-z0-9][a-z0-9._-]{0,63}$/i, message: "請用英數字開頭，可包含點、底線及連字號" }]}>
          <Input autoComplete="off" maxLength={64} />
        </Form.Item>
        <Form.Item name="role" label="角色"><Select options={roleOptions} /></Form.Item>
        {inviteError && <Alert showIcon type="error" message={inviteError} />}
      </Form>
    </Modal>
    <Modal title="設定密碼連結" open={!!link} onCancel={() => setLink("")}
      footer={<Button type="primary" onClick={() => setLink("")}>完成</Button>}>
      <p>請私下交給帳號持有人。連結限用一次，24 小時內有效。</p>
      {link && <Typography.Paragraph className="invite-link" copyable={{ text: link }}>{link}</Typography.Paragraph>}
    </Modal>
  </main>;
}
