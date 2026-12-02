import { Alert, Button, Space, Table, Tag } from "antd";
import { useState } from "react";
import { api } from "../api/client";
import { errorText, useQuery } from "../api/hooks";
import { ErrorAlert } from "./common";
type Binding = {
  id: number;
  dataset_ref: string;
  field: string;
  priority: number;
  verification_state: string;
};
type Review = { id: number; action: string; reviewer: string; comment?: string; created_at: string };
/** 呈現字段驗證、取值覆蓋和審核歷史，操作沿用目前用戶的寫入權限。 */
export function BindingChecks({
  id,
  writable,
  reviewer,
  restricted,
  hasMappings,
}: {
  id: number;
  writable: boolean;
  reviewer: boolean;
  restricted: boolean;
  hasMappings: boolean;
}) {
  const fields = useQuery(
    () => (restricted && !reviewer ? null : api.get<Binding[]>(`/terms/${id}/field-bindings`)),
    [id, restricted, reviewer],
  );
  const reviews = useQuery(() => api.get<Review[]>(`/terms/${id}/reviews`), [id]);
  const [result, setResult] = useState<Record<string, unknown>>(),
    [error, setError] = useState("");
  /** 將伺服器記錄的實際統計和證據編號顯示於對應術語。 */
  async function verify(path: string) {
    try {
      setResult(await api.post(path));
      setError("");
      fields.reload();
    } catch (e) {
      setError(errorText(e));
    }
  }
  return (
    <div className="model-stack">
      <ErrorAlert error={fields.error ?? reviews.error} />
      {error && <Alert type="error" message={error} />}
      {(!restricted || reviewer) && (
        <>
          <Table
            dataSource={fields.data ?? []}
            rowKey="id"
            size="small"
            pagination={false}
            columns={[
              { title: "數據集", dataIndex: "dataset_ref" },
              { title: "欄位", dataIndex: "field" },
              { title: "優先序", dataIndex: "priority" },
              { title: "驗證狀態", render: (_, r) => <Tag>{r.verification_state}</Tag> },
              ...(writable ? [{
                title: "抽樣",
                render: (_: unknown, r: Binding) => (
                  <Button
                    size="small"
                    onClick={() => verify(`/field-bindings/${r.id}:verify`)}
                  >
                    驗證
                  </Button>
                ),
              }] : []),
            ]}
          />
          {writable && hasMappings && (
            <Space wrap>
              <Button onClick={() => verify(`/terms/${id}/value-mappings:verify`)}>檢查取值覆蓋</Button>
              <Button onClick={() => verify(`/terms/${id}/value-mappings:verify?suggest=true`)}>
                為未映射值建立建議
              </Button>
            </Space>
          )}
        </>
      )}
      {result && <pre className="model-json">{JSON.stringify(result, null, 2)}</pre>}
      <Table
        size="small"
        rowKey="id"
        dataSource={reviews.data ?? []}
        pagination={false}
        columns={[
          { title: "審核", dataIndex: "action" },
          { title: "審核人", dataIndex: "reviewer" },
          { title: "意見", dataIndex: "comment" },
        ]}
      />
    </div>
  );
}
