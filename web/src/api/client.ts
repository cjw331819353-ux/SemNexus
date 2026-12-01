/**
 * 後端 API 客戶端。
 *
 * - 所有請求走同源 /api/v1（開發時由 Vite 代理、部署時由 nginx 代理到 service）。
 * - API Key 保存在瀏覽器 localStorage，以 Bearer 方式發送；平台不在前端內置任何密鑰。
 * - 錯誤統一拋 ApiError，message 取後端 Problem Details 的 detail。
 */

const KEY_STORAGE = "semnexus.apiKey";
const BASE = "/api/v1";

/** 後端返回的錯誤（HTTP 狀態碼 + 可讀信息 + 原始響應體）。 */
export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public body?: unknown,
  ) {
    super(message);
  }
}

/** 讀取當前保存的 API Key；未設置時返回空字符串。 */
export function getApiKey(): string {
  return localStorage.getItem(KEY_STORAGE) ?? "";
}

/** 保存 API Key 並廣播變更事件，讓依賴權限的界面重新加載。 */
export function setApiKey(key: string): void {
  localStorage.setItem(KEY_STORAGE, key.trim());
  window.dispatchEvent(new Event("semnexus:apikey"));
}

type Query = Record<string, string | number | boolean | undefined | null>;

/** 把查詢參數對象拼成 querystring，忽略空值。 */
function qs(query?: Query): string {
  if (!query) return "";
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (v !== undefined && v !== null && v !== "") p.set(k, String(v));
  }
  const s = p.toString();
  return s ? `?${s}` : "";
}

/**
 * 發送請求的核心方法。
 * @param method HTTP 方法
 * @param path   以 /api/v1 為根的路徑，如 /terms
 * @param opts   query：查詢參數；json：JSON 請求體；raw：原始文本請求體（配合 contentType）
 */
export async function request<T>(
  method: string,
  path: string,
  opts: { query?: Query; json?: unknown; raw?: string; contentType?: string } = {},
): Promise<T> {
  const headers: Record<string, string> = {};
  const key = getApiKey();
  if (key) headers.Authorization = `Bearer ${key}`;
  let body: BodyInit | undefined;
  if (opts.json !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(opts.json);
  } else if (opts.raw !== undefined) {
    headers["Content-Type"] = opts.contentType ?? "text/plain";
    body = opts.raw;
  }
  const resp = await fetch(`${BASE}${path}${qs(opts.query)}`, { method, headers, body });
  if (resp.status === 204) return undefined as T;
  const text = await resp.text();
  let data: unknown = undefined;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    data = text;
  }
  if (!resp.ok) {
    const detail =
      (data && typeof data === "object" && "detail" in data && (data as { detail: unknown }).detail) ||
      resp.statusText;
    const msg = typeof detail === "string" ? detail : JSON.stringify(detail);
    throw new ApiError(resp.status, msg, data);
  }
  return data as T;
}

export const api = {
  get: <T>(path: string, query?: Query) => request<T>("GET", path, { query }),
  post: <T>(path: string, json?: unknown, query?: Query) => request<T>("POST", path, { json, query }),
  patch: <T>(path: string, json?: unknown) => request<T>("PATCH", path, { json }),
  del: (path: string) => request<void>("DELETE", path),
};
