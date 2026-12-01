import { Select, TreeSelect } from "antd";
import { api } from "../api/client";
import { useQuery } from "../api/hooks";
import type { Domain, SubjectNode } from "../api/types";

/** 共享的業務域列表（帶主題域樹）。 */
export function useDomains() {
  return useQuery(() => api.get<Domain[]>("/domains", { include_subjects: true }), []);
}

/** 業務域下拉框；allowClear 時可選「全部」。 */
export function DomainSelect(props: {
  value?: string;
  onChange?: (v: string | undefined) => void;
  allowClear?: boolean;
  placeholder?: string;
  style?: React.CSSProperties;
}) {
  const { data } = useDomains();
  return (
    <Select
      value={props.value}
      onChange={props.onChange}
      allowClear={props.allowClear}
      placeholder={props.placeholder ?? "業務域"}
      style={{ minWidth: 160, ...props.style }}
      options={(data ?? []).map((d) => ({ value: d.code, label: `${d.name}（${d.code}）` }))}
    />
  );
}

/** 把主題域樹轉成 TreeSelect 需要的節點結構，值使用完整 path。 */
function toTree(nodes: SubjectNode[]): { value: string; title: string; children: ReturnType<typeof toTree> }[] {
  return nodes.map((n) => ({ value: n.path, title: `${n.name}（${n.code}）`, children: toTree(n.children) }));
}

/** 主題域樹選擇；domain 為空時禁用。 */
export function SubjectSelect(props: {
  domain?: string;
  value?: string;
  onChange?: (v: string | undefined) => void;
  style?: React.CSSProperties;
}) {
  const { data } = useDomains();
  const subjects = data?.find((d) => d.code === props.domain)?.subjects ?? [];
  return (
    <TreeSelect
      value={props.value}
      onChange={props.onChange}
      allowClear
      treeDefaultExpandAll
      disabled={!props.domain}
      placeholder="主題域（可選）"
      style={{ minWidth: 180, ...props.style }}
      treeData={toTree(subjects)}
    />
  );
}
