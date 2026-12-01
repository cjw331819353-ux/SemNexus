import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError } from "./client";

/** useQuery 的返回值：數據、加載狀態、錯誤與手動刷新函數。 */
export interface QueryState<T> {
  data: T | undefined;
  loading: boolean;
  error: ApiError | Error | undefined;
  reload: () => void;
}

/**
 * 輕量的數據獲取 Hook。
 *
 * - deps 變化時重新請求；組件卸載或請求被新請求取代時丟棄過期結果，避免競態覆蓋。
 * - API Key 變更（semnexus:apikey 事件）時自動重新請求。
 * - fetcher 返回 null 表示「條件不足，暫不請求」（例如尚未選擇業務域）。
 */
export function useQuery<T>(fetcher: () => Promise<T> | null, deps: unknown[]): QueryState<T> {
  const [data, setData] = useState<T>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<ApiError | Error>();
  const [tick, setTick] = useState(0);
  const seq = useRef(0);

  const reload = useCallback(() => setTick((t) => t + 1), []);

  useEffect(() => {
    const onKey = () => reload();
    window.addEventListener("semnexus:apikey", onKey);
    return () => window.removeEventListener("semnexus:apikey", onKey);
  }, [reload]);

  useEffect(() => {
    const p = fetcher();
    if (!p) {
      setData(undefined);
      return;
    }
    const id = ++seq.current;
    setLoading(true);
    setError(undefined);
    p.then((d) => id === seq.current && setData(d))
      .catch((e) => id === seq.current && setError(e))
      .finally(() => id === seq.current && setLoading(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);

  return { data, loading, error, reload };
}

/** 把任意錯誤轉成可展示的文字。 */
export function errorText(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 401) return "未授權：請在右上角設置有效的 API Key";
    if (e.status === 403) return `權限不足：${e.message}`;
    return `${e.status} ${e.message}`;
  }
  return e instanceof Error ? e.message : String(e);
}
