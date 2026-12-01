import { SearchOutlined, ThunderboltOutlined } from "@ant-design/icons";
import { Alert, Button, Card, Empty, Input, InputNumber, Progress, Space, Table, Tabs, Tag, Typography } from "antd";
import { useState } from "react";
import { api } from "../api/client";
import { errorText } from "../api/hooks";
import type { NormalizeEntity, NormalizeResponse, SearchHit, SearchResponse } from "../api/types";
import {
  ErrorAlert,
  FieldBindingLine,
  PageHeader,
  TERM_TYPE_TEXT,
  ValueMappingLine,
} from "../components/common";
import { DomainSelect } from "../components/DomainSelect";
import { tokens } from "../theme";

const SAMPLES = ["上個月大客的GMV掉了多少", "最近7天拉新怎么样", "金主的流水", "毛力和营收同比"];

/** 把原文按實體 / 未識別片段切開並高亮。 */
function Highlighted({ text, res }: { text: string; res: NormalizeResponse }) {
  const marks = [
    ...res.entities.map((e) => ({ s: e.span[0], e: e.span[1], cls: e.status, tip: e.term.name })),
    ...res.unmatched.map((u) => ({ s: u.span[0], e: u.span[1], cls: "unmatched", tip: "未識別" })),
  ].sort((a, b) => a.s - b.s);
  const out: React.ReactNode[] = [];
  let cur = 0;
  marks.forEach((m, i) => {
    if (m.s > cur) out.push(text.slice(cur, m.s));
    out.push(
      <span key={i} className={`ent ${m.cls}`} title={m.tip}>
        {text.slice(m.s, m.e)}
      </span>,
    );
    cur = m.e;
  });
  out.push(text.slice(cur));
  return <div className="normalized">{out}</div>;
}

/** 單個實體卡片：標準術語、置信度、時間範圍、綁定與備選。 */
function EntityCard({ e }: { e: NormalizeEntity }) {
  const pct = Math.round(e.confidence * 100);
  return (
    <Card
      title={
        <Space>
          <span className="mono">{e.text}</span>→<b>{e.term.name}</b>
        </Space>
      }
      extra={
        e.status === "accepted" ? <Tag color="success">已採納</Tag> : <Tag color="warning">需確認</Tag>
      }
    >
      <Space size={6} wrap>
        <Tag>{TERM_TYPE_TEXT[e.term.type] ?? e.term.type}</Tag>
        {e.term.domain && <Tag color="blue">{e.term.domain}</Tag>}
        <Tag bordered={false}>{e.method}</Tag>
      </Space>
      <Progress
        percent={pct}
        size="small"
        strokeColor={e.status === "accepted" ? tokens.success : tokens.warning}
        format={() => `${pct}%`}
      />
      {e.resolved && (
        <div className="binding-line">
          <Tag color="purple">時間</Tag>
          <span className="mono">
            {e.resolved.start} ~ {e.resolved.end}（{e.resolved.grain}）
          </span>
        </div>
      )}
      {e.field_bindings.map((b) => (
        <FieldBindingLine key={`f${b.id}`} b={b} />
      ))}
      {e.value_mappings.map((v) => (
        <ValueMappingLine key={`v${v.id}`} v={v} />
      ))}
      {!e.resolved && !e.field_bindings.length && !e.value_mappings.length && (
        <span className="muted">該術語尚未綁定數據字段</span>
      )}
      {e.alternatives.length > 0 && (
        <div className="muted" style={{ fontSize: 12 }}>
          備選：
          {e.alternatives.map((a) => (
            <Tag key={a.term.code} style={{ marginInlineStart: 4 }}>
              {a.term.name}@{a.term.domain}（{Math.round(a.score * 100)}%）
            </Tag>
          ))}
        </div>
      )}
    </Card>
  );
}

/** 歸一化調試面板。 */
function NormalizePanel() {
  const [text, setText] = useState(SAMPLES[0]);
  const [domain, setDomain] = useState<string | undefined>("ecommerce");
  const [dataset, setDataset] = useState("");
  const [res, setRes] = useState<NormalizeResponse>();
  const [submitted, setSubmitted] = useState("");
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<unknown>();

  /** 調用 /normalize，記錄提交時的原文用於高亮。 */
  const run = async (t = text) => {
    setLoading(true);
    setErr(undefined);
    try {
      const r = await api.post<NormalizeResponse>("/normalize", {
        text: t,
        domain: domain || undefined,
        dataset: dataset || undefined,
      });
      setRes(r);
      setSubmitted(t);
    } catch (e) {
      setErr(e);
    } finally {
      setLoading(false);
    }
  };

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      <div className="panel" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <div className="toolbar">
          <Input
            className="grow"
            value={text}
            onChange={(e) => setText(e.target.value)}
            onPressEnter={() => run()}
            placeholder="輸入一句含業務黑話的話，例如：上個月大客的GMV掉了多少"
            allowClear
          />
          <DomainSelect value={domain} onChange={setDomain} allowClear placeholder="業務域（可選）" />
          <Input
            value={dataset}
            onChange={(e) => setDataset(e.target.value)}
            placeholder="限定數據集（可選）"
            style={{ width: 220 }}
            allowClear
          />
          <Button type="primary" icon={<ThunderboltOutlined />} loading={loading} onClick={() => run()}>
            解析
          </Button>
        </div>
        <Space size={6} wrap>
          <span className="muted">示例：</span>
          {SAMPLES.map((s) => (
            <Tag
              key={s}
              style={{ cursor: "pointer" }}
              onClick={() => {
                setText(s);
                run(s);
              }}
            >
              {s}
            </Tag>
          ))}
        </Space>
      </div>
      {err ? <ErrorAlert error={err} /> : null}
      {res && (
        <>
          <div className="panel">
            <Highlighted text={submitted} res={res} />
            <Space size={16} wrap className="muted" style={{ fontSize: 13 }}>
              <span>
                標準化：<Typography.Text strong>{res.normalized_text}</Typography.Text>
              </span>
              <span>耗時 {res.took_ms} ms</span>
              {res.unmatched.length > 0 && <span>未識別：{res.unmatched.map((u) => u.text).join("、")}</span>}
              <span className="mono">query_id {res.query_id.slice(0, 8)}</span>
            </Space>
          </div>
          {res.entities.length ? (
            <div className="card-grid wide">
              {res.entities.map((e) => (
                <EntityCard key={e.index} e={e} />
              ))}
            </div>
          ) : (
            <Empty description="沒有識別出業務概念" />
          )}
        </>
      )}
    </div>
  );
}

/** 混合檢索調試面板：展示各召回通道的排名與得分。 */
function SearchPanel() {
  const [query, setQuery] = useState("退款后的收入");
  const [domain, setDomain] = useState<string | undefined>();
  const [topK, setTopK] = useState(8);
  const [res, setRes] = useState<SearchResponse>();
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState<string>();

  /** 調用 /search 並要求返回 explain 與綁定。 */
  const run = async () => {
    setLoading(true);
    setErr(undefined);
    try {
      setRes(
        await api.post<SearchResponse>("/search", {
          query,
          domains: domain ? [domain] : undefined,
          top_k: topK,
          include: ["bindings", "aliases", "explain"],
        }),
      );
    } catch (e) {
      setErr(errorText(e));
    } finally {
      setLoading(false);
    }
  };

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      <div className="panel toolbar">
        <Input
          className="grow"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onPressEnter={run}
          placeholder="詞語或描述"
          allowClear
        />
        <DomainSelect value={domain} onChange={setDomain} allowClear placeholder="全部業務域" />
        <InputNumber min={1} max={50} value={topK} onChange={(v) => setTopK(v ?? 8)} addonBefore="Top" style={{ width: 120 }} />
        <Button type="primary" icon={<SearchOutlined />} loading={loading} onClick={run}>
          檢索
        </Button>
      </div>
      {err && <ErrorAlert error={new Error(err)} />}
      {res?.degraded && <Alert type="warning" showIcon message="語義引擎暫時無法使用，搜尋結果僅包含字面與全文匹配。" />}
      {res && (
        <Table<SearchHit>
          rowKey={(h) => String(h.term.id)}
          dataSource={res.hits}
          pagination={false}
          size="middle"
          columns={[
            {
              title: "術語",
              render: (_, h) => (
                <Space direction="vertical" size={2}>
                  <b>{h.term.name}</b>
                  <span className="muted mono">
                    {h.term.domain}/{h.term.code}
                  </span>
                </Space>
              ),
            },
            {
              title: "得分",
              width: 180,
              render: (_, h) => (
                <Progress
                  percent={Math.round(h.score * 100)}
                  size="small"
                  strokeColor={h.score >= 0.5 ? tokens.primary : tokens.textTertiary}
                />
              ),
            },
            {
              title: "命中通道",
              render: (_, h) => (
                <Space size={4} wrap>
                  {h.matched?.map((m) => (
                    <Tag key={m.channel} color={m.channel === "dict" ? "purple" : m.channel === "bm25" ? "blue" : "cyan"}>
                      {m.channel} #{m.rank}
                    </Tag>
                  ))}
                </Space>
              ),
            },
            { title: "別名", render: (_, h) => <span className="muted">{h.aliases?.join("、")}</span> },
            {
              title: "綁定",
              render: (_, h) => (
                <Space direction="vertical" size={4}>
                  {h.field_bindings?.map((b) => <FieldBindingLine key={b.id} b={b} />)}
                  {h.value_mappings?.map((v) => <ValueMappingLine key={v.id} v={v} />)}
                </Space>
              ),
            },
          ]}
        />
      )}
    </div>
  );
}

/** 語義調試頁：歸一化 + 混合檢索兩個標籤頁。 */
export default function PlaygroundPage() {
  return (
    <div className="page">
      <PageHeader title="語義調試" desc="驗證黑話 / 口語的識別、消歧與數據綁定，以及混合檢索各通道的召回情況" />
      <Tabs
        items={[
          { key: "normalize", label: "語義歸一化", children: <NormalizePanel /> },
          { key: "search", label: "混合檢索", children: <SearchPanel /> },
        ]}
      />
    </div>
  );
}
