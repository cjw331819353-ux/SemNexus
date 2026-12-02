import { DeleteOutlined, PlusOutlined } from "@ant-design/icons";
import { AutoComplete, Button, Checkbox, Form, Input, Select } from "antd";

const methods = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];
const media = [
  "application/json",
  "application/x-www-form-urlencoded",
  "multipart/form-data",
  "text/plain",
  "text/csv",
  "application/xml",
  "application/octet-stream",
  "application/pdf",
];
const types = ["string", "integer", "number", "boolean", "array", "object"];
const required = [{ required: true, whitespace: true, message: "請填寫此欄位" }];
const mime = /^[A-Za-z0-9!#$&^_.+-]+\/[A-Za-z0-9!#$&^_.+-]+$/;

type Content = { content_type?: string; schema?: Record<string, unknown> };
type Param = { name: string; in: string; type: string; required?: boolean; description?: string };
type Endpoint = {
  operation_id: string;
  method: string;
  path: string;
  auth_mode?: "inherit" | "none";
  summary?: string;
  parameters?: Param[];
  request?: Content & { required?: boolean };
  responses?: (Content & { status: string })[];
};
type ContentDraft = { content_type?: string; schema_text?: string };
export type EndpointDraft = Omit<Endpoint, "request" | "responses"> & {
  request?: ContentDraft & { required?: boolean };
  responses?: (ContentDraft & { status: string })[];
};

/** 新增取數接口時預設使用 GET，供應商要求 POST 時可直接更改方法。 */
export function emptyEndpoint(): EndpointDraft {
  return { method: "GET", path: "", operation_id: "", parameters: [], responses: [] };
}

/** 將保存的 JSON Schema 還原為可編輯文字，保持各接口的參數、狀態碼與順序。 */
export function endpointDrafts(raw: unknown): EndpointDraft[] {
  if (!Array.isArray(raw)) return [emptyEndpoint()];
  return (raw as Endpoint[]).map(({ request, responses, ...endpoint }) => ({
    ...endpoint,
    method: endpoint.method.toUpperCase(),
    request: request && {
      content_type: request.content_type,
      required: request.required,
      schema_text: JSON.stringify(request.schema, null, 2),
    },
    responses: responses?.map((res) => ({
      status: res.status,
      content_type: res.content_type,
      schema_text: JSON.stringify(res.schema, null, 2),
    })),
  }));
}

/** 將結構文字轉成物件，在送出前把無效 JSON 指回所屬接口與請求或回應。 */
function packContent(draft: ContentDraft, location: string): Content {
  const content: Content = { content_type: draft.content_type?.trim() };
  if (draft.schema_text?.trim()) {
    try {
      const schema = JSON.parse(draft.schema_text);
      if (!schema || typeof schema !== "object" || Array.isArray(schema)) throw new Error();
      content.schema = schema;
    } catch {
      throw new Error(`${location} 的 JSON Schema 須為有效的 JSON 物件`);
    }
  }
  return content;
}

/** HEAD 及特定協定狀態碼沒有回應主體，切換後略過先前輸入的內容。 */
function noResponseBody(method: string, status?: string) {
  return method === "HEAD" || status?.startsWith("1") || ["204", "205", "304"].includes(status ?? "");
}

/** 以識別碼、方法與路徑組裝取數設定，只送出該方法和狀態碼適用的主體。 */
export function packEndpoints(drafts: EndpointDraft[] = []): Endpoint[] {
  if (!drafts.length) throw new Error("請新增至少一個接口");
  return drafts.map(({ request, responses, parameters, ...draft }) => {
    const endpoint: Endpoint = {
      method: draft.method,
      path: draft.path.trim(),
      operation_id: draft.operation_id?.trim() || (draft.method + "_" + draft.path.trim().replace(/\{([^}]+)\}/g, "by_$1")).toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/_+$/, "").slice(0, 256),
      summary: draft.summary,
      auth_mode: draft.auth_mode,
    };
    if (parameters?.length)
      endpoint.parameters = parameters.map((p) => ({
        ...p,
        name: p.name.trim(),
        required: p.in === "path" || !!p.required,
      }));
    if (!["GET", "HEAD"].includes(draft.method) && request?.content_type)
      endpoint.request = {
        ...packContent(request, endpoint.operation_id + " 請求"),
        required: !!request.required,
      };
    if (responses?.length)
      endpoint.responses = responses.map((res) => ({
        status: res.status,
        ...(!noResponseBody(draft.method, res.status) && res.content_type
          ? packContent(res, endpoint.operation_id + " 回應 " + res.status)
          : {}),
      }));
    return endpoint;
  });
}

/** 列出常見媒體類型，也接受廠商自訂格式；清除時表示沒有主體。 */
function MediaField({ name, label }: { name: (string | number)[]; label: string }) {
  return (
    <Form.Item
      name={name}
      label={label}
      rules={[{ pattern: mime, message: "請填完整媒體類型，如 application/json" }]}
    >
      <AutoComplete
        allowClear
        options={media.map((value) => ({ value }))}
        placeholder="無主體，或選擇／輸入媒體類型"
      />
    </Form.Item>
  );
}

/** 接受選填結構描述，同步後可依 properties 和 items 展開可綁定字段。 */
function SchemaField({ name }: { name: (string | number)[] }) {
  return (
    <Form.Item name={name} label="JSON Schema（選填）">
      <Input.TextArea
        className="mono"
        autoSize={{ minRows: 2, maxRows: 7 }}
        placeholder={'{"type":"object","properties":{"id":{"type":"string"}}}'}
      />
    </Form.Item>
  );
}

/** 編輯一個狀態碼的回應，在無主體的方法或狀態下隱藏媒體格式與結構。 */
function ResponseFields({
  index,
  row,
  method,
  remove,
}: {
  index: number;
  row: number;
  method: string;
  remove: () => void;
}) {
  const form = Form.useFormInstance();
  const response = Form.useWatch((values) => values.endpoints?.[index]?.responses?.[row], form);
  const bodyAllowed = !noResponseBody(method, response?.status);
  return (
    <div className="endpoint-subrow">
      <div className="endpoint-remove-line">
        <Form.Item
          name={[row, "status"]}
          label="HTTP 狀態碼"
          rules={[
            {
              required: true,
              pattern: /^([1-5][0-9]{2}|[1-5]XX|default)$/,
              message: "例如 200、2XX 或 default",
            },
          ]}
        >
          <Input placeholder="200" />
        </Form.Item>
        <Button type="text" aria-label="移除回應" icon={<DeleteOutlined />} onClick={remove} />
      </div>
      {bodyAllowed && <MediaField name={[row, "content_type"]} label="回應格式" />}
      {bodyAllowed && response?.content_type && <SchemaField name={[row, "schema_text"]} />}
    </div>
  );
}

/** 編輯取數接口時將 HTTP 方法與路徑並排，依方法顯示適用的請求欄位。 */
function OperationFields({ index, remove }: { index: number; remove?: () => void }) {
  const form = Form.useFormInstance();
  const op: EndpointDraft | undefined = Form.useWatch((values) => values.endpoints?.[index], form);
  const method = op?.method || "GET";
  return (
    <section className="endpoint-editor" aria-label={`取數接口 ${index + 1}`}>
      <div className="endpoint-title">
        <h4>取數接口 {index + 1}</h4>
        {remove && (
          <Button
            type="text"
            aria-label={`移除接口 ${index + 1}`}
            icon={<DeleteOutlined />}
            onClick={remove}
          />
        )}
      </div>
      <div className="source-form-grid">
        <Form.Item name={[index, "method"]} label="HTTP 方法" rules={required}>
          <Select options={methods.map((value) => ({ value }))} />
        </Form.Item>
        <Form.Item
          name={[index, "path"]}
          label="接口路徑"
          rules={[
            {
              required: true,
              pattern: /^\/(?!\/)[^?#\s\\]*$/,
              message: "請填 / 開頭的路徑，查詢參數另行設定",
            },
          ]}
        >
          <Input placeholder="/orders/{id}" />
        </Form.Item>
      </div>
      <div className="source-form-grid">
        <Form.Item name={[index, "summary"]} label="說明">
          <Input placeholder="例如 依訂單編號取得出貨狀態" />
        </Form.Item>
      </div>
      <details className="endpoint-details">
        <summary>識別碼、參數、認證與回應</summary>
        <Form.Item
          name={[index, "operation_id"]}
          label="接口識別碼"
          rules={[
            {
              pattern: /^[A-Za-z0-9_][A-Za-z0-9._-]{0,255}$/,
              message: "請填唯一的英數識別碼，可用底線、點與連字號",
            },
          ]}
        >
          <Input placeholder="依 HTTP 方法與路徑產生" />
        </Form.Item>

        <Form.Item name={[index, "auth_mode"]} label="此接口的認證">
          <Select
            placeholder="沿用來源認證"
            options={[
              { value: "inherit", label: "沿用來源認證" },
              { value: "none", label: "公開接口" },
            ]}
          />
        </Form.Item>
        <Form.Item label="接口參數" extra="路徑中的 {id} 會自動成為必填字串參數，也可在此指定型別。">
          <Form.List name={[index, "parameters"]}>
            {(fields, { add, remove: removeParam }) => (
              <>
                {fields.map(({ key, name }) => (
                  <div className="endpoint-param" key={key}>
                    <Form.Item name={[name, "name"]} label="參數名稱" rules={required}>
                      <Input placeholder="page" />
                    </Form.Item>
                    <Form.Item name={[name, "in"]} label="位置" rules={required}>
                      <Select options={["query", "path", "header", "cookie"].map((value) => ({ value }))} />
                    </Form.Item>
                    <Form.Item name={[name, "type"]} label="型別" rules={required}>
                      <Select options={types.map((value) => ({ value }))} />
                    </Form.Item>
                    <Form.Item name={[name, "description"]} label="參數說明">
                      <Input />
                    </Form.Item>
                    {op?.parameters?.[name]?.in === "path" ? (
                      <span>路徑必填</span>
                    ) : (
                      <Form.Item name={[name, "required"]} valuePropName="checked">
                        <Checkbox>必填</Checkbox>
                      </Form.Item>
                    )}
                    <Button
                      type="text"
                      aria-label="移除參數"
                      icon={<DeleteOutlined />}
                      onClick={() => removeParam(name)}
                    />
                  </div>
                ))}
                <Button
                  type="dashed"
                  icon={<PlusOutlined />}
                  onClick={() => add({ in: "query", type: "string" })}
                >
                  新增參數
                </Button>
              </>
            )}
          </Form.List>
        </Form.Item>
        {!["GET", "HEAD"].includes(method) && (
          <>
            <MediaField name={[index, "request", "content_type"]} label="請求主體格式" />
            {op?.request?.content_type && (
              <>
                <SchemaField name={[index, "request", "schema_text"]} />
                <Form.Item name={[index, "request", "required"]} valuePropName="checked">
                  <Checkbox>請求主體必填</Checkbox>
                </Form.Item>
              </>
            )}
          </>
        )}
        <Form.List name={[index, "responses"]}>
          {(fields, { add, remove: removeResponse }) => (
            <>
              {fields.map(({ key, name }) => (
                <ResponseFields
                  key={key}
                  index={index}
                  row={name}
                  method={method}
                  remove={() => removeResponse(name)}
                />
              ))}
              <Button
                type="dashed"
                icon={<PlusOutlined />}
                onClick={() => add({ status: fields.length ? "" : "200" })}
              >
                新增回應
              </Button>
            </>
          )}
        </Form.List>
      </details>
    </section>
  );
}

/** 同一個 Base URL 可配置多個取數接口，保留至少一列供填寫方法和路徑。 */
export function EndpointFields() {
  return (
    <Form.List name="endpoints">
      {(fields, { add, remove }) => (
        <div className="endpoint-list">
          {fields.map(({ key, name }) => (
            <OperationFields
              key={key}
              index={name}
              remove={fields.length > 1 ? () => remove(name) : undefined}
            />
          ))}
          <Button type="dashed" icon={<PlusOutlined />} onClick={() => add(emptyEndpoint())}>
            新增接口
          </Button>
        </div>
      )}
    </Form.List>
  );
}
