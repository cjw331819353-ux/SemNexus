/**
 * 後端 API 客戶端。
 *
 * - 所有請求走同源 /api/v1（開發時由 Vite 代理、部署時由 nginx 代理到 service）。
 * - 瀏覽器使用 HttpOnly Cookie；寫入時附上由同源登入端點取得的 CSRF 憑據。
 * - 錯誤統一拋 ApiError，message 取後端 Problem Details 的 detail。
 */

let csrf = "";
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

/** 更新目前分頁的寫入憑據，登入逾期或登出時清空。 */
export function setCSRF(value: string): void { csrf = value; }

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
  const sentCSRF = csrf;
  if (method !== "GET" && method !== "HEAD") {
    headers["X-SemNexus-Client"] = "console";
    if (sentCSRF) headers["X-CSRF-Token"] = sentCSRF;
  }
  let body: BodyInit | undefined;
  if (opts.json !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(opts.json);
  } else if (opts.raw !== undefined) {
    headers["Content-Type"] = opts.contentType ?? "text/plain";
    body = opts.raw;
  }
  const resp = await fetch(`${BASE}${path}${qs(opts.query)}`, { method, headers, body, credentials: "same-origin", cache: "no-store" });
  if (resp.status === 401 && sentCSRF && sentCSRF === csrf && path !== "/auth/login") {
    window.dispatchEvent(new Event("semnexus:expired"));
  }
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
