import { App, Button, Select, Space, Table, Tag } from "antd";
import { Link } from "react-router-dom";
import { useState } from "react";
import { api } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import type { Suggestion } from "../api/types";
import { ErrorAlert, PageHeader } from "../components/common";

const STATUS = [
  { value: "pending", label: "待審" },
  { value: "accepted", label: "已採納" },
  { value: "rejected", label: "已駁回" },
];

/**
 * 建議審核頁：來自 Agent（suggest_alias）與用戶糾正反饋的別名建議。
 * 審核通過後別名立即生效（術語已發布時）。需要 reviewer 權限。
 */
export default function SuggestionsPage({ reviewer }: { reviewer: boolean }) {
  const { message } = App.useApp();
  const [status, setStatus] = useState("pending");
  const list = useQuery(() => api.get<Suggestion[]>("/suggestions", { status, limit: 200 }), [status]);

  /** 採納或駁回一條建議。 */
  const review = async (s: Suggestion, accept: boolean) => {
    try {
      await api.post(`/suggestions/${s.id}:${accept ? "accept" : "reject"}`);
      message.success(accept ? "已採納，別名已生效" : "已駁回");
      list.reload();
    } catch (e) {
      message.error(errorText(e));
    }
  };

  return (
    <div className="page">
      <PageHeader
        title="建議審核"
        desc="Agent 與用戶反饋提交的「黑話 → 標準術語」建議，審核通過才會進入詞庫"
        extra={<Select value={status} onChange={setStatus} options={STATUS} style={{ width: 120 }} />}
      />
      <ErrorAlert error={list.error} />
      <Table<Suggestion>
        scroll={{ x: 790 }}
        rowKey="id"
        loading={list.loading}
        dataSource={list.data ?? []}
        pagination={{ hideOnSinglePage: true }}
        columns={[
          { title: "別名", dataIndex: "alias", render: (v) => <b>{v}</b> },
          { title: "術語", dataIndex: "term_name", render: (name, s) => <Link to={`/terms?id=${s.term_id}`}>{name}</Link> },
          { title: "作用域", dataIndex: "domain", width: 110, render: (v) => v ?? <span className="muted">全局</span> },
          { title: "來源", dataIndex: "source", width: 100, render: (v) => <Tag>{v}</Tag> },
          { title: "依據", dataIndex: "reason", render: (v) => v ?? <span className="muted">—</span> },
          { title: "提交人", dataIndex: "created_by", width: 110 },
          ...(reviewer && status === "pending" ? [{
            title: "操作",
            width: 160,
            render: (_: unknown, s: Suggestion) =>
              s.status === "pending" ? (
                <Space>
                  <Button size="small" type="primary" onClick={() => review(s, true)}>
                    採納
                  </Button>
                  <Button size="small" danger onClick={() => review(s, false)}>
                    駁回
                  </Button>
                </Space>
              ) : (
                <Tag color={s.status === "accepted" ? "success" : "default"}>{s.status}</Tag>
              ),
          }] : []),
        ]}
      />
    </div>
  );
}
