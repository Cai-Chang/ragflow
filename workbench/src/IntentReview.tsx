import { useEffect, useState } from "react";
import { Button, Select, Space, Table, Typography, message } from "antd";
import { api, json, download } from "./api";

type Decision = { intent: string; query: string; confidence: number; clarification: string };
type Row = {
  id: string;
  query: string;
  decision: Decision;
  trace: {
    layer: string;
    context_mode: string;
    retrieval_mode: string;
    steps: { stage: string; duration_ms: number; status: string }[];
  };
  reviewed_intent: string | null;
};
const labels: Record<string, string> = {
  greeting: "问候",
  identity: "身份与功能",
  question: "知识问答",
  summarize: "摘要",
  compare: "版本比较",
  handoff: "人工服务",
  out_of_scope: "超出范围",
  clarify: "需要澄清",
};

export function IntentReview() {
  const [rows, setRows] = useState<Row[]>([]);
  const [page, setPage] = useState(1);
  const [total, setTotal] = useState(0);
  const [toast, holder] = message.useMessage();
  const fail = (error: unknown) =>
    toast.error(error instanceof Error ? error.message : String(error));
  async function load() {
    const result = await api<{ items: Row[]; total: number }>(
      `/admin/intent-decisions?offset=${(page - 1) * 20}&limit=20`,
    );
    setRows(result.items);
    setTotal(result.total);
  }
  useEffect(() => {
    void load().catch(fail);
  }, [page]);
  async function review(row: Row, intent: string) {
    await api(`/admin/intent-decisions/${row.id}/review`, json("PUT", { intent }));
    await load();
    toast.success(
      intent === "identity" || intent === "clarify"
        ? "已保存审核结果，供规则与澄清策略复核"
        : "已审核，可用于下次训练",
    );
  }
  return (
    <>
      {holder}
      <Space>
        <Button onClick={() => load().catch(fail)}>刷新路由记录</Button>
        <Button
          onClick={() =>
            download("/admin/intent-training-data", "intent-approved.jsonl").catch(fail)
          }
        >
          导出分类训练样本
        </Button>
      </Space>
      <p>只导出人工审核的分类训练样本；身份与澄清记录保留供规则复核。</p>
      <Table<Row>
        rowKey="id"
        dataSource={rows}
        scroll={{ x: 850 }}
        pagination={{ current: page, pageSize: 20, total, onChange: setPage }}
        expandable={{
          expandedRowRender: (row) => (
            <>
              <p>检索问题 {row.decision.query}</p>
              <p>
                上下文：
                {(
                  {
                    independent: "独立问题",
                    followup: "历史追问",
                    ambiguous: "指代不明",
                  } as Record<string, string>
                )[row.trace.context_mode] || row.trace.context_mode}{" "}
                · 检索方式：
                {(
                  { lookup: "常规检索", enumerate: "型号枚举", summary: "资料总结" } as Record<
                    string,
                    string
                  >
                )[row.trace.retrieval_mode] || row.trace.retrieval_mode}
              </p>
              {row.decision.clarification && <p>{row.decision.clarification}</p>}
              <Typography.Text code>
                {row.trace.steps
                  .map((step) => `${step.stage} ${step.duration_ms}ms ${step.status}`)
                  .join(" → ")}
              </Typography.Text>
            </>
          ),
        }}
        columns={[
          { title: "用户问题", dataIndex: "query" },
          { title: "路由层", render: (_, row) => row.trace.layer },
          { title: "判定", render: (_, row) => labels[row.decision.intent] },
          { title: "分数", render: (_, row) => row.decision.confidence.toFixed(3) },
          {
            title: "人工确认或纠正",
            render: (_, row) => (
              <Select
                style={{ width: 150 }}
                placeholder="待审核"
                value={row.reviewed_intent || undefined}
                options={Object.entries(labels).map(([value, label]) => ({ value, label }))}
                onChange={(intent) => review(row, intent).catch(fail)}
              />
            ),
          },
        ]}
      />
    </>
  );
}
