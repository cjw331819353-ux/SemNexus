import { PlusOutlined } from "@ant-design/icons";
import { App, Button, Card, Empty, Form, Input, Modal, Space, Tag, Tree, Typography } from "antd";
import type { DataNode } from "antd/es/tree";
import { useState } from "react";
import { api } from "../api/client";
import { errorText } from "../api/hooks";
import type { Domain, SubjectNode } from "../api/types";
import { ErrorAlert, PageHeader, revealFormErrors } from "../components/common";
import { useDomains } from "../components/DomainSelect";

/** 主題域樹 → antd Tree 節點。 */
function toTreeData(nodes: SubjectNode[]): DataNode[] {
  return nodes.map((n) => ({
    key: n.code,
    title: (
      <Space size={6}>
        {n.name}
        <span className="muted mono">{n.path}</span>
      </Space>
    ),
    children: toTreeData(n.children),
  }));
}

/** 統計主題域樹的節點總數。 */
function countNodes(nodes: SubjectNode[]): number {
  return nodes.reduce((n, x) => n + 1 + countNodes(x.children), 0);
}

/**
 * 業務域 / 主題域頁：
 * 左側業務域卡片網格，選中後右側顯示主題域樹，並可在任意節點下新增子主題域。
 */
export default function DomainsPage({ writable, admin }: { writable: boolean; admin: boolean }) {
  const { message } = App.useApp();
  const { data, error, reload } = useDomains();
  const [selected, setSelected] = useState<string>();
  const [parent, setParent] = useState<string>();
  const [domainOpen, setDomainOpen] = useState(false);
  const [subjectForm] = Form.useForm();
  const [domainForm] = Form.useForm();
  const current = data?.find((d) => d.code === (selected ?? data?.[0]?.code));

  /** 切換分類時清理原業務域的父節點與尚未提交的主題。 */
  function selectDomain(code: string) {
    setSelected(code);
    setParent(undefined);
    subjectForm.resetFields();
  }

  /** 新建業務域（需要 admin 權限）。 */
  const createDomain = async (v: { code?: string; name: string }) => {
    try {
      const created = await api.post<Domain>("/domains", { ...v, code: v.code || undefined });
      message.success("業務域已創建");
      domainForm.resetFields();
      setDomainOpen(false);
      reload();
      selectDomain(created.code);
    } catch (e) {
      message.error(errorText(e));
    }
  };

  /** 在當前業務域下新建主題域；parent 為選中的樹節點。 */
  const createSubject = async (v: { code: string; name: string }) => {
    if (!current) return;
    try {
      await api.post(`/domains/${current.code}/subjects`, { ...v, code: v.code || undefined, parent_code: parent });
      message.success("主題域已創建");
      subjectForm.resetFields();
      reload();
    } catch (e) {
      message.error(errorText(e));
    }
  };

  return (
    <div className="page">
      <PageHeader
        title="業務域 / 主題域"
        desc="業務域是一級分類；主題域掛在業務域下，可按實際場景多級擴展"
        extra={admin &&
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setDomainOpen(true)}>
            新建業務域
          </Button>
        }
      />
      <ErrorAlert error={error} />
      <div className="card-grid">
        {(data ?? []).map((d) => (
          <Card
            key={d.code}
            hoverable={(data?.length ?? 0) > 1}
            role={(data?.length ?? 0) > 1 ? "button" : undefined}
            tabIndex={(data?.length ?? 0) > 1 ? 0 : undefined}
            aria-pressed={(data?.length ?? 0) > 1 ? d.code === current?.code : undefined}
            onClick={() => { if (d.code !== current?.code) selectDomain(d.code); }}
            onKeyDown={(event) => { if ((event.key === "Enter" || event.key === " ") && d.code !== current?.code) {event.preventDefault(); selectDomain(d.code);} }}
            style={d.code === current?.code ? { borderColor: "var(--primary)", boxShadow: "0 0 0 2px #eceeff" } : undefined}
          >
            <Space style={{ justifyContent: "space-between", width: "100%" }}>
              <Typography.Text strong style={{ fontSize: 16 }}>
                {d.name}
              </Typography.Text>
              <Tag className="mono">{d.code}</Tag>
            </Space>
            <span className="muted" style={{ fontSize: 13 }}>
              {d.description || "—"}
            </span>
            <div className="kpi-hint">主題域 {countNodes(d.subjects ?? [])} 個</div>
          </Card>
        ))}
      </div>

      {current && (
        <div className="panel" style={{ display: "flex", flexDirection: "column", gap: 16 }}>
          <Typography.Title level={5} style={{ margin: 0 }}>
            {current.name} 的主題域
          </Typography.Title>
          {current.subjects?.length ? (
            <Tree
              treeData={toTreeData(current.subjects)}
              defaultExpandAll
              selectedKeys={parent ? [parent] : []}
              onSelect={(keys) => setParent(keys[0] as string | undefined)}
            />
          ) : (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="尚無主題域" />
          )}
          {writable && <Form form={subjectForm} layout="inline" onFinishFailed={revealFormErrors} onFinish={createSubject} style={{ rowGap: 8 }}>
            <Form.Item>
              <span className="muted">新增到：{parent ? <Tag color="blue">{parent}</Tag> : <Tag>根節點</Tag>}</span>
            </Form.Item>
            <Form.Item name="name" rules={[{ required: true, message: "名稱" }]}>
              <Input placeholder="主題域名稱，如：退款" />
            </Form.Item>
            <details className="form-options"><summary>自訂編碼</summary>
            <Form.Item name="code" rules={[{ pattern: /^[a-z][a-z0-9_]{0,63}$/, message: "請使用小寫英數與底線" }]}>
              <Input placeholder="如：refund" />
            </Form.Item></details>
            <Form.Item>
              <Space>
                <Button htmlType="submit" type="primary" icon={<PlusOutlined />}>
                  添加主題域
                </Button>
                {parent && <Button onClick={() => setParent(undefined)}>改為根節點</Button>}
              </Space>
            </Form.Item>
          </Form>}
        </div>
      )}

      <Modal title="新建業務域" open={domainOpen} onOk={() => domainForm.submit()} onCancel={() => setDomainOpen(false)} okText="創建">
        <Form form={domainForm} layout="vertical" onFinish={createDomain} onFinishFailed={revealFormErrors}>
          <Form.Item name="name" label="名稱" rules={[{ required: true }]}>
            <Input placeholder="如：供應鏈" />
          </Form.Item>
          <details className="form-options"><summary>自訂編碼與治理資料</summary>
          <Form.Item name="code" label="編碼" rules={[{ pattern: /^[a-z][a-z0-9_]{0,63}$/ }]}>
            <Input placeholder="如：supply_chain" />
          </Form.Item>
          <Form.Item name="description" label="說明">
            <Input.TextArea autoSize={{ minRows: 2 }} />
          </Form.Item>
          <Form.Item name="owner" label="負責人">
            <Input />
          </Form.Item></details>
        </Form>
      </Modal>
    </div>
  );
}
