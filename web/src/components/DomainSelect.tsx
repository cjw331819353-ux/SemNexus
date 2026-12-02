import { createContext, useContext, useEffect, type ReactNode } from "react";
import { Select, TreeSelect } from "antd";
import { api } from "../api/client";
import { useQuery, type QueryState } from "../api/hooks";
import type { Domain, SubjectNode } from "../api/types";

const Catalog = createContext<QueryState<Domain[]> | null>(null);

/** 同一登入階段共用業務域與主題樹；新增後的刷新會同步到所有選單。 */
export function DomainCatalog({ children }: { children: ReactNode }) {
  const domains = useQuery(() => api.get<Domain[]>("/domains", { include_subjects: true }), []);
  return <Catalog.Provider value={domains}>{children}</Catalog.Provider>;
}

/** 取用目前帳號的分類目錄。 */
export function useDomains() {
  return useContext(Catalog)!;
}

/** 業務域下拉框；allowClear 時可選「全部」。 */
export function DomainSelect(props: {
  id?: string;
  value?: string;
  onChange?: (v: string | undefined) => void;
  allowClear?: boolean;
  placeholder?: string;
  style?: React.CSSProperties;
}) {
  const { data } = useDomains();
  const sole = !props.allowClear && data?.length === 1 ? data[0] : undefined;
  useEffect(() => {
    if (sole && !props.value) props.onChange?.(sole.code);
  }, [sole, props.value, props.onChange]);
  if (sole && (!props.value || props.value === sole.code)) return <span id={props.id}>{sole.name}</span>;
  return (
    <Select id={props.id} showSearch optionFilterProp="label"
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
  id?: string;
  domain?: string;
  value?: string;
  onChange?: (v: string | undefined) => void;
  style?: React.CSSProperties;
}) {
  const { data } = useDomains();
  const subjects = data?.find((d) => d.code === props.domain)?.subjects ?? [];
  if (!subjects.length && !props.value) return null;
  return (
    <TreeSelect id={props.id}
      value={props.value}
      onChange={props.onChange}
      allowClear
      treeDefaultExpandAll
      placeholder="主題域（可選）"
      style={{ minWidth: 180, ...props.style }}
      treeData={toTree(subjects)}
    />
  );
}
