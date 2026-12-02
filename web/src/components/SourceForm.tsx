import { revealFormErrors } from "./common";
import { MinusCircleOutlined, PlusOutlined } from "@ant-design/icons";
import { App, Button, Checkbox, ConfigProvider, Form, Input, InputNumber, Modal, Radio, Select } from "antd";
import yaml from "js-yaml";
import { useState } from "react";
import { api } from "../api/client";
import { errorText } from "../api/hooks";
import type { DataSource } from "../api/types";
import { DomainSelect } from "./DomainSelect";
import { EndpointFields, endpointDrafts, packEndpoints, type EndpointDraft } from "./EndpointFields";

const ports = { mysql: 3306, starrocks: 9030, oracle: 1521 } as const;
type Driver = keyof typeof ports;
type HeaderRow = { name: string; value: string };
type Config = Record<string, unknown>;
type TokenConfig = {
  type: "token_request";
  url: string;
  method?: "GET" | "POST";
  format?: "form" | "json";
  headers?: Record<string, string>;
  params?: Record<string, string>;
  token_path?: string;
  header?: string;
  scheme?: string;
  use_for_spec?: boolean;
};
type SourceValues = {
  kind: DataSource["kind"];
  name: string;
  code: string;
  domain?: string;
  sync_interval_minutes?: number;
  sql_mode: "fields" | "url";
  driver: Driver;
  host: string;
  port?: number;
  database?: string;
  username: string;
  password_ref?: string;
  dsn_ref?: string;
  schemas?: string[];
  include?: string[];
  exclude?: string[];
  spec_mode: "manual" | "url" | "inline";
  endpoints?: EndpointDraft[];
  base_url?: string;
  spec_url?: string;
  spec_text?: string;
  headers?: HeaderRow[];
  bearer_ref?: string;
  auth_mode: "headers" | "bearer" | "exchange";
  token_url: string;
  token_method: "GET" | "POST";
  token_format: "form" | "json";
  token_headers?: HeaderRow[];
  token_params?: HeaderRow[];
  token_path: string;
  token_header: string;
  token_scheme?: string;
  use_for_spec: boolean;
};

const refPattern = /^env:[A-Za-z_][A-Za-z0-9_]*$/;
const sensitiveHeader =
  /authorization|authentication|cookie|^x-auth$|[-_](key|signature)$|pass(word)?|secret|token|api[_-]?key|credential|private[_-]?key/i;
const refRule = { pattern: refPattern, message: "請填 env:VAR_NAME" };
const sqlKeys = [
  "driver",
  "host",
  "port",
  "database",
  "username",
  "password_ref",
  "schema",
  "schemas",
  "include",
  "exclude",
];
const apiKeys = ["base_url", "headers", "spec_url", "spec", "auth", "endpoints"];

/** 以相同的鍵值列回填文件 Header、取證 Header 與取證參數。 */
function rowsOf(values?: Record<string, string>) {
  return Object.entries(values ?? {}).map(([name, value]) => ({ name, value }));
}

/** 以已儲存的公開設定回填表單。內聯文件只顯示摘要，保留原文到使用者選擇取代為止。 */
function initialValues(source?: DataSource) {
  const config = source?.config ?? {};
  const auth = config.auth as TokenConfig | undefined;
  return {
    ...config,
    kind: source?.kind ?? "sql",
    name: source?.name,
    code: source?.code,
    domain: source?.domain,
    sync_interval_minutes: source?.sync_interval_minutes,
    driver: config.driver ?? "mysql",
    sql_mode: source?.kind === "sql" && source.credential_ref ? "url" : "fields",
    schemas: config.schemas ?? (config.schema ? [config.schema] : []),
    dsn_ref: source?.kind === "sql" ? source.credential_ref : undefined,
    bearer_ref: source?.kind === "openapi" ? source.credential_ref : undefined,
    spec_mode: Array.isArray(config.endpoints) ? "manual" : config.spec ? "inline" : "url",
    endpoints: endpointDrafts(config.endpoints),
    headers: rowsOf(config.headers as Record<string, string> | undefined),
    auth_mode: auth ? "exchange" : source?.kind === "openapi" && source.credential_ref ? "bearer" : "headers",
    token_url: auth?.url,
    token_method: auth?.method ?? "POST",
    token_format: auth?.format ?? "form",
    token_headers: rowsOf(auth?.headers),
    token_params: rowsOf(auth?.params),
    token_path: auth?.token_path ?? "access_token",
    token_header: auth?.header ?? "Authorization",
    token_scheme: auth?.scheme ?? "Bearer",
    use_for_spec: auth?.use_for_spec ?? true,
  };
}

/** 依欄位名稱檢查重名與憑據引用，再將表格轉為 HTTP Header 物件。 */
function requestValues(rows: HeaderRow[], params = false) {
  const seen = new Set<string>();
  return Object.fromEntries(
    rows.map(({ name, value = "" }) => {
      const key = params ? name : name.toLowerCase();
      if (seen.has(key)) throw new Error(`名稱重複：${name}`);
      seen.add(key);
      if (
        (value.startsWith("env:") || sensitiveHeader.test(key) || (params && /key$/i.test(key))) &&
        !refPattern.test(value)
      ) {
        throw new Error(`${name} 請填 env:VAR_NAME 引用`);
      }
      return [name, value];
    }),
  );
}

/** 只組裝當前類型與連線模式的欄位，避免切換表單時把隱藏的憑據或文件一同提交。 */
function connectionConfig(values: SourceValues, source?: DataSource): Config {
  const config: Config = {};
  if (values.kind === "sql") {
    if (values.sql_mode === "fields") {
      Object.assign(config, { driver: values.driver, host: values.host.trim(), username: values.username });
      if (values.port != null) config.port = values.port;
      if (values.database) config.database = values.database;
      if (values.password_ref) config.password_ref = values.password_ref;
    }
    if (values.schemas?.length === 1 && !Array.isArray(source?.config.schemas))
      config.schema = values.schemas[0];
    else if (values.schemas?.length) config.schemas = values.schemas;
    if (values.include?.length) config.include = values.include;
    if (values.exclude?.length) config.exclude = values.exclude;
    return config;
  }
  if (values.base_url?.trim()) config.base_url = values.base_url.trim();
  if (values.auth_mode === "exchange") {
    config.auth = {
      type: "token_request",
      url: values.token_url.trim(),
      method: values.token_method,
      format: values.token_format ?? "form",
      params: requestValues(values.token_params ?? [], true),
      headers: requestValues(values.token_headers ?? []),
      token_path: values.token_path.trim(),
      header: values.token_header.trim(),
      scheme: values.token_scheme?.trim() ?? "",
      use_for_spec: values.use_for_spec ?? sourceAuthUseForSpec(source),
    } satisfies TokenConfig;
  }
  if (values.headers?.length) config.headers = requestValues(values.headers);
  if (values.spec_mode === "manual") {
    config.endpoints = packEndpoints(values.endpoints);
  } else if (values.spec_mode === "url") {
    if (values.spec_url?.trim()) config.spec_url = values.spec_url.trim();
    if (!config.base_url && !config.spec_url) throw new Error("請填 Base URL 或完整文件網址");
  } else if (values.spec_text?.trim()) {
    const spec = yaml.load(values.spec_text);
    if (!spec || typeof spec !== "object" || !("openapi" in spec) || !String(spec.openapi).startsWith("3.")) {
      throw new Error("請提供包含 openapi 版本的 OpenAPI 3 文件");
    }
    config.spec = spec;
  }
  return config;
}

/** 比對原值，只傳變更過的頂層鍵，讓未展示的進階設定與內聯文件保留在伺服器。 */
function configPatch(original: Config, config: Config, values: SourceValues): Config {
  const patch: Config = {};
  let editableKeys = values.kind === "sql" ? sqlKeys : apiKeys;
  if (values.kind === "openapi" && values.spec_mode === "inline" && original.spec) {
    editableKeys = values.spec_text?.trim()
      ? ["base_url", "headers", "spec", "auth"]
      : ["base_url", "headers", "auth"];
  }
  for (const key of editableKeys) {
    if (JSON.stringify(original[key]) !== JSON.stringify(config[key])) patch[key] = config[key] ?? null;
  }
  return patch;
}

/** 內聯文件隱藏「讀取規格時使用」控制項，保留原本的選擇供日後切換來源。 */
function sourceAuthUseForSpec(source?: DataSource) {
  return (source?.config.auth as TokenConfig | undefined)?.use_for_spec ?? true;
}

/** 輸入請求用的具名鍵值。Header 檢查 HTTP 語法，取證參數可填一般文字或憑據引用。 */
function RequestFields({
  name = "headers",
  label = "請求標頭（Headers）",
  item = "Header",
}: {
  name?: "headers" | "token_headers" | "token_params";
  label?: string;
  item?: string;
}) {
  const params = name === "token_params";
  return (
    <Form.Item
      label={label}
      extra={
        params
          ? "例如 client_id、client_secret、scope。敏感值請填 env:VAR_NAME。"
          : "公開值可直接填寫。驗證標頭請以 env:VAR_NAME 引用完整值。"
      }
    >
      <Form.List name={name}>
        {(fields, { add, remove }) => (
          <>
            {fields.map((field) => (
              <div className="source-header-row" key={field.key}>
                <Form.Item
                  name={[field.name, "name"]}
                  rules={[
                    {
                      required: true,
                      pattern: params ? /\S/ : /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/,
                      message: `請填有效的${item}名稱`,
                    },
                  ]}
                >
                  <Input
                    placeholder={params ? "名稱，如 client_secret" : "名稱，如 X-API-Key"}
                    aria-label={`${item} 名稱`}
                  />
                </Form.Item>
                <Form.Item
                  name={[field.name, "value"]}
                  rules={params ? [] : [{ pattern: /^[\t\x20-\x7e]*$/, message: "請填單行 ASCII 文字" }]}
                >
                  <Input placeholder="值或 env:VAR_NAME" aria-label={`${item} 值`} />
                </Form.Item>
                <Button
                  type="text"
                  aria-label={`移除 ${item}`}
                  icon={<MinusCircleOutlined />}
                  onClick={() => remove(field.name)}
                />
              </div>
            ))}
            <Button type="dashed" icon={<PlusOutlined />} onClick={() => add()}>
              新增 {item}
            </Button>
          </>
        )}
      </Form.List>
    </Form.Item>
  );
}

/** 新增及編輯共用的數據源表單。儲存時保留完整 URL 引用、絕對文件網址及內聯文件的既有設定。 */
export function SourceForm({
  source,
  onClose,
  onSaved,
}: {
  source?: DataSource;
  onClose: () => void;
  onSaved: (created?: DataSource) => void;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<SourceValues>();
  const [saving, setSaving] = useState(false);
  const kind = Form.useWatch("kind", form) ?? source?.kind ?? "sql";
  const sqlMode = Form.useWatch("sql_mode", form) ?? "fields";
  const specMode = Form.useWatch("spec_mode", form) ?? "url";
  const authMode = Form.useWatch("auth_mode", form);
  const tokenMethod = Form.useWatch("token_method", form) ?? "POST";
  const driver: Driver = Form.useWatch("driver", form) ?? "mysql";
  const savedSpec = source?.config.spec as { title?: string } | undefined;

  /** 驗證後建立或局部更新數據源，只有 API 確認成功才關閉表單。 */
  async function save(values: SourceValues) {
    setSaving(true);
    try {
      const config = connectionConfig(values, source);
      let credential: string | null | undefined = null;
      if (values.kind === "sql" && values.sql_mode === "url") credential = values.dsn_ref;
      if (values.kind === "openapi" && values.auth_mode === "bearer") credential = values.bearer_ref;
      const fields = {
        name: values.name,
        domain: values.domain || null,
        sync_interval_minutes: values.sync_interval_minutes ?? null,
        credential_ref: credential || null,
      };
      let created: DataSource | undefined;
      if (source) {
        const changes: Config = Object.fromEntries(
          Object.entries(fields).filter(([key, value]) => source[key as keyof typeof fields] !== value),
        );
        const patch = configPatch(source.config, config, values);
        if (Object.keys(patch).length) changes.config_patch = patch;
        if (Object.keys(changes).length) await api.patch(`/datasources/${source.code}`, changes);
      } else {
        created = await api.post<DataSource>("/datasources", { ...fields, code: values.code || undefined, kind: values.kind, config });
      }
      message.success(source ? "數據源設定已儲存" : "數據源已建立，正在首次同步");
      onSaved(created);
    } catch (e) {
      message.error(errorText(e));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Modal
      open
      title={source ? "編輯數據源" : "新建數據源"}
      width={760}
      onCancel={onClose}
      onOk={() => form.submit()}
      okText={source ? "儲存" : "建立並同步"}
      confirmLoading={saving}
      styles={{ body: { maxHeight: "68dvh", overflowY: "auto" } }}
    >
      <ConfigProvider
        getPopupContainer={(node) => node?.closest<HTMLElement>(".ant-modal-content") ?? document.body}
      >
        <Form
          className="source-form"
          form={form}
          layout="vertical"
          initialValues={initialValues(source)}
          onFinish={save}
          onFinishFailed={revealFormErrors}
        >
          {source && <p className="muted">{source.kind === "sql" ? "SQL 數據庫" : "API 接口"} · {source.code}</p>}
          <Form.Item name="kind" label="類型" hidden={!!source}>
            <Radio.Group
              optionType="button"
              options={[
                { value: "sql", label: "SQL 數據庫" },
                { value: "openapi", label: "API 接口" },
              ]}
            />
          </Form.Item>
          <div className="source-form-grid">
            <Form.Item name="name" label="名稱" rules={[{ required: true, whitespace: true, max: 128 }]}>
              <Input placeholder="銷售數據" />
            </Form.Item>

          </div>
          {kind === "sql" ? (
            <>
              <Form.Item name="sql_mode" label="連線方式">
                <Radio.Group
                  options={[
                    { value: "fields", label: "連線欄位" },
                    { value: "url", label: "完整 URL 引用" },
                  ]}
                />
              </Form.Item>
              {sqlMode === "url" ? (
                <Form.Item name="dsn_ref" label="連線 URL 引用" rules={[{ required: true }, refRule]}>
                  <Input placeholder="env:SALES_DB_URL" />
                </Form.Item>
              ) : (
                <>
                  <div className="source-form-grid">
                    <Form.Item name="driver" label="資料庫類型（Driver）" rules={[{ required: true }]}>
                      <Select
                        options={[
                          { value: "mysql", label: "MySQL" },
                          { value: "oracle", label: "Oracle" },
                          { value: "starrocks", label: "StarRocks" },
                        ]}
                      />
                    </Form.Item>
                    <Form.Item
                      name="database"
                      label={driver === "oracle" ? "服務名（Database）" : "資料庫（Database）"}
                      rules={[{ required: driver === "oracle", whitespace: true }]}
                    >
                      <Input placeholder={driver === "oracle" ? "FREEPDB1" : "sales"} />
                    </Form.Item>
                    <Form.Item
                      name="host"
                      label="主機（Host）"
                      rules={[{ required: true, whitespace: true }]}
                    >
                      <Input placeholder="db.example.com" />
                    </Form.Item>
                    <Form.Item
                      name="username"
                      label="使用者名稱（Username）"
                      rules={[{ required: true, whitespace: true }]}
                    >
                      <Input autoComplete="off" placeholder="sales_reader" />
                    </Form.Item>
                    <Form.Item name="password_ref" label="密碼引用（選填）" rules={[refRule]}>
                      <Input placeholder="env:SALES_DB_PASSWORD" />
                    </Form.Item>
                  </div>
                </>
              )}
              <details className="form-options"><summary>連接埠與同步範圍</summary>
                {sqlMode === "fields" && (<Form.Item
                      name="port"
                      label="連接埠（Port）"
                      rules={[{ type: "integer", min: 1, max: 65535 }]}
                    >
                      <InputNumber min={1} max={65535} placeholder={`預設 ${ports[driver]}`} />
                    </Form.Item>)}
              <Form.Item name="schemas" label="Schema" extra="可輸入多個 Schema，留空使用資料庫預設值。">
                <Select
                  mode="tags"
                  open={false}
                  tokenSeparators={[","]}
                  placeholder={driver === "oracle" ? "Oracle owner" : "如 dw、ods"}
                />
              </Form.Item>
              <div className="source-form-grid">
                <Form.Item name="include" label="包含表（通配）">
                  <Select mode="tags" open={false} placeholder="dws_*" />
                </Form.Item>
                <Form.Item name="exclude" label="排除表（通配）">
                  <Select mode="tags" open={false} placeholder="tmp_*" />
                </Form.Item>
              </div></details>
            </>
          ) : (
            <>
              <Form.Item name="spec_mode" label="接口定義方式">
                <Radio.Group
                  options={[
                    { value: "url", label: "從網址匯入 OpenAPI" },
                    { value: "inline", label: "貼上 OpenAPI 文件" },
                    { value: "manual", label: "手動配置" },
                  ]}
                />
              </Form.Item>
              <Form.Item
                name="base_url"
                label="API 基底網址（Base URL）"
                rules={
                  specMode === "manual"
                    ? [
                        {
                          required: true,
                          pattern: /^https?:\/\/[^\s/?#]+(?:\/[^\s?#]*)?$/i,
                          message: "請填含主機的 HTTP(S) 基底網址",
                        },
                      ]
                    : []
                }
                extra={specMode === "manual" ? undefined : "留空沿用規格文件的 servers。"}
              >
                <Input placeholder="https://api.example.com/v1" />
              </Form.Item>
              {specMode === "manual" ? (
                <EndpointFields />
              ) : specMode === "inline" ? (
                <Form.Item
                  name="spec_text"
                  label="OpenAPI 3 文件（YAML / JSON）"
                  rules={[{ required: !savedSpec, whitespace: true }]}
                  extra={savedSpec ? `已儲存「${savedSpec.title || "內聯文件"}」。留空沿用原文。` : undefined}
                >
                  <Input.TextArea className="mono" autoSize={{ minRows: 5, maxRows: 10 }} />
                </Form.Item>
              ) : (
                <>
                  <Form.Item
                    name="spec_url"
                    label="規格文件網址或路徑"
                    extra="可填完整網址，或相對於 Base URL 的路徑。只填 Base URL 時讀取其下的 openapi.json。"
                  >
                    <Input placeholder="openapi.json" />
                  </Form.Item>
                </>
              )}
              <details className="form-options" open={source?.config.auth || source?.credential_ref || source?.config.headers ? true : undefined}><summary>認證與請求標頭</summary>
              <RequestFields label="共用請求標頭（Headers）" />
              <Form.Item name="auth_mode" label="認證方式">
                <Radio.Group
                  options={[
                    { value: "headers", label: "無或自訂 Header" },
                    { value: "bearer", label: "固定 Bearer Token" },
                    { value: "exchange", label: "先取得憑證" },
                  ]}
                />
              </Form.Item>
              {authMode === "bearer" && (
                <Form.Item name="bearer_ref" label="Bearer Token 引用" rules={[{ required: true }, refRule]}>
                  <Input placeholder="env:SALES_API_TOKEN" />
                </Form.Item>
              )}
              {authMode === "exchange" && (
                <>
                  <Form.Item name="token_url" label="取證網址" rules={[{ required: true, whitespace: true }]}>
                    <Input placeholder="https://login.example.com/oauth/token" />
                  </Form.Item>
                  <div className="source-form-grid">
                    <Form.Item name="token_method" label="取證方法">
                      <Select options={[{ value: "POST" }, { value: "GET" }]} />
                    </Form.Item>
                    {tokenMethod === "POST" && (
                      <Form.Item name="token_format" label="請求格式">
                        <Select
                          options={[
                            { value: "form", label: "表單（URL encoded）" },
                            { value: "json", label: "JSON" },
                          ]}
                        />
                      </Form.Item>
                    )}
                  </div>
                  <RequestFields
                    name="token_params"
                    label={tokenMethod === "GET" ? "取證查詢參數" : "取證請求參數"}
                    item="取證參數"
                  />
                  <RequestFields name="token_headers" label="取證請求標頭" item="取證 Header" />
                  <Form.Item
                    name="token_path"
                    label="回應中的憑證欄位"
                    rules={[{ required: true, whitespace: true }]}
                    extra="巢狀回應可填 data.access_token。"
                  >
                    <Input placeholder="access_token" />
                  </Form.Item>
                  <div className="source-form-grid">
                    <Form.Item
                      name="token_header"
                      label="後續請求的 Header"
                      rules={[{ required: true, whitespace: true }]}
                    >
                      <Input placeholder="Authorization" />
                    </Form.Item>
                    <Form.Item name="token_scheme" label="認證前綴" extra="留空直接傳送憑證值。">
                      <Input placeholder="例如 Bearer" />
                    </Form.Item>
                  </div>
                  {specMode === "url" && (
                    <Form.Item name="use_for_spec" valuePropName="checked">
                      <Checkbox>讀取規格文件時也使用此憑證</Checkbox>
                    </Form.Item>
                  )}
                </>
              )}
              </details>
            </>
          )}
          <details className="form-options"><summary>識別、業務域與定時同步</summary>
          <div className="source-form-grid">
            {!source && <Form.Item
              name="code"
              label="編碼"
              rules={[{ pattern: /^[a-z][a-z0-9_]{0,63}$/ }]}
            >
              <Input placeholder="sales" />
            </Form.Item>}
            <Form.Item name="domain" label="預設業務域">
              <DomainSelect allowClear />
            </Form.Item>
            <Form.Item
              name="sync_interval_minutes"
              label="定時同步（分鐘）"
              rules={[{ type: "integer", min: 5 }]}
            >
              <InputNumber min={5} placeholder="留空只手動同步" />
            </Form.Item>
          </div></details>
        </Form>
      </ConfigProvider>
    </Modal>
  );
}
