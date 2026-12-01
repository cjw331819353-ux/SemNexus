import { PlusOutlined } from "@ant-design/icons";
import { App, Button, Card, Empty, Form, Input, Modal, Space, Tag, Tree, Typography } from "antd";
import type { DataNode } from "antd/es/tree";
import { useState } from "react";
import { api } from "../api/client";
import { errorText } from "../api/hooks";
import type { SubjectNode } from "../api/types";
import { ErrorAlert, PageHeader } from "../components/common";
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
export default function DomainsPage() {
  const { message } = App.useApp();
  const { data, error, reload } = useDomains();
  const [selected, setSelected] = useState<string>();
  const [parent, setParent] = useState<string>();
  const [domainOpen, setDomainOpen] = useState(false);
  const [subjectForm] = Form.useForm();
  const [domainForm] = Form.useForm();
  const current = data?.find((d) => d.code === (selected ?? data?.[0]?.code));

  /** 新建業務域（需要 admin 權限）。 */
  const createDomain = async () => {
    const v = await domainForm.validateFields();
    try {
      await api.post("/domains", v);
      message.success("業務域已創建");
      domainForm.resetFields();
      setDomainOpen(false);
      reload();
      setSelected(v.code);
    } catch (e) {
      message.error(errorText(e));
    }
  };

  /** 在當前業務域下新建主題域；parent 為選中的樹節點。 */
  const createSubject = async (v: { code: string; name: string }) => {
    if (!current) return;
    try {
      await api.post(`/domains/${current.code}/subjects`, { ...v, parent_code: parent });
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
        extra={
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
            hoverable
            onClick={() => setSelected(d.code)}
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
          <Form form={subjectForm} layout="inline" onFinish={createSubject} style={{ rowGap: 8 }}>
            <Form.Item>
              <span className="muted">新增到：{parent ? <Tag color="blue">{parent}</Tag> : <Tag>根節點</Tag>}</span>
            </Form.Item>
            <Form.Item name="name" rules={[{ required: true, message: "名稱" }]}>
              <Input placeholder="主題域名稱，如：退款" />
            </Form.Item>
            <Form.Item name="code" rules={[{ required: true, pattern: /^[a-z][a-z0-9_]*$/, message: "小寫編碼" }]}>
              <Input placeholder="編碼，如：refund" />
            </Form.Item>
            <Form.Item>
              <Space>
                <Button htmlType="submit" type="primary" icon={<PlusOutlined />}>
                  添加主題域
                </Button>
                {parent && <Button onClick={() => setParent(undefined)}>改為根節點</Button>}
              </Space>
            </Form.Item>
          </Form>
        </div>
      )}

      <Modal title="新建業務域" open={domainOpen} onOk={createDomain} onCancel={() => setDomainOpen(false)} okText="創建">
        <Form form={domainForm} layout="vertical">
          <Form.Item name="name" label="名稱" rules={[{ required: true }]}>
            <Input placeholder="如：供應鏈" />
          </Form.Item>
          <Form.Item name="code" label="編碼" rules={[{ required: true, pattern: /^[a-z][a-z0-9_]*$/ }]}>
            <Input placeholder="如：supply_chain" />
          </Form.Item>
          <Form.Item name="description" label="說明">
            <Input.TextArea autoSize={{ minRows: 2 }} />
          </Form.Item>
          <Form.Item name="owner" label="負責人">
            <Input />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
