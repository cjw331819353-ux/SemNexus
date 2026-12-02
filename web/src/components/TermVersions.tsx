import { Alert, Empty, Select, Space, Table, Tag } from "antd";
import { useState } from "react";
import { Link } from "react-router-dom";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import type { Change, Ref, Version } from "../api/metamodel";
import { ErrorAlert } from "./common";

/** 比較欄只格式化實際值，區分空字串、空值與物件。 */
function valueText(v: unknown) {
  return v === null || v === undefined ? "—" : typeof v === "string" && v ? v : JSON.stringify(v);
}

/** 共用修訂預覽與歷史版本的逐欄差異。 */
export function Changes({ changes }: { changes: Change[] }) {
  return (
    <Table<Change>
      size="small"
      rowKey="path"
      pagination={false}
      scroll={{ x: 420 }}
      dataSource={changes}
      locale={{ emptyText: "兩版內容相同" }}
      columns={[
        { title: "欄位", dataIndex: "path", render: (v) => <code>{v}</code> },
        { title: "原值", dataIndex: "from", render: valueText },
        { title: "新值", dataIndex: "to", render: valueText },
      ]}
    />
  );
}

/** 列出下游受影響的指標與規則，連結開啟其術語詳情。 */
export function Impact({ id }: { id: number }) {
  const q = useQuery(() => api.get<{ nodes: Ref[] }>(`/terms/${id}/lineage`, { direction: "down", depth: 10 }), [id]);
  const affected = q.data?.nodes.filter((n) => n.id !== id && ["metric", "rule"].includes(n.term_type));
  return (
    <>
      <ErrorAlert error={q.error} />
      {affected && (
        <div className="model-impact">
          <strong>影響 {affected.length} 個下游指標或規則</strong>
          {!!affected.length && (
            <div>
              {affected.map((n) => (
                <Tag key={n.id}>
                  <Link to={`/terms?id=${n.id}`}>{n.name}</Link>
                </Tag>
              ))}
            </div>
          )}
        </div>
      )}
    </>
  );
}

/** 依版本清單讀取不可變快照，可選任意兩版查看逐欄差異。 */
export function TermVersions({ id }: { id: number }) {
  const list = useQuery(() => api.get<Version[]>(`/terms/${id}/versions`), [id]);
  const [chosen, setChosen] = useState<number>();
  const [base, setBase] = useState<number>();
  const version = chosen ?? list.data?.[0]?.version;
  const older = list.data?.find((v) => version !== undefined && v.version < version)?.version;
  const from = base ?? older ?? list.data?.find((v) => v.version !== version)?.version;
  const snap = useQuery(
    () => (version ? api.get<Version & { snapshot: unknown }>(`/terms/${id}/versions/${version}`) : null),
    [id, version],
  );
  const diff = useQuery(
    () =>
      from && version ? api.get<{ changes: Change[] }>(`/terms/${id}/versions/${from}/diff`, { to: version }) : null,
    [id, from, version],
  );
  const options = (list.data ?? []).map((v) => ({ value: v.version, label: `v${v.version}` }));
  return (
    <div className="model-stack">
      <ErrorAlert error={list.error ?? snap.error ?? diff.error} />
      {list.data && !list.data.length && (
        <Empty description="審核通過後可查看版本快照" image={Empty.PRESENTED_IMAGE_SIMPLE} />
      )}
      {version && (
        <>
          <Space wrap>
            <label>
              檢視版本{" "}
              {options.length === 1 ? `v${version}` : <Select
                aria-label="檢視版本"
                value={version}
                options={options}
                onChange={(v) => {
                  setChosen(v);
                  setBase(undefined);
                }}
              />}
            </label>
            {options.length > 1 && (
              <label>
                對照版本{" "}
                {options.length === 2 ? `v${from}` : <Select
                  aria-label="對照版本"
                  value={from}
                  options={options.filter((v) => v.value !== version)}
                  onChange={setBase}
                />}
              </label>
            )}
          </Space>
          {snap.data && (
            <>
              <div>
                核准人 {snap.data.approved_by} · {new Date(snap.data.approved_at).toLocaleString()}
              </div>
              {snap.data.change_note && <Alert message={snap.data.change_note} type="info" />}
            </>
          )}
          {diff.data && <Changes changes={diff.data.changes} />}
          {snap.data && (
            <details>
              <summary>完整版本快照</summary>
              <pre className="model-json">{JSON.stringify(snap.data.snapshot, null, 2)}</pre>
            </details>
          )}
        </>
      )}
    </div>
  );
}
