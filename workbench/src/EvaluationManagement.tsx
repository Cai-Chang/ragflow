import { useEffect, useState } from "react";
import {
  Alert,
  Button,
  Checkbox,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  message,
} from "antd";
import { api, json } from "./api";

type Case = {
  annotation_origin?: string;
  scenario?: {
    history?: string[];
    version_ids?: string[];
    test_user_id?: string;
    expected_denial?: boolean;
    terms?: string[];
  };
  id: string;
  name: string;
  query: string;
  kb_id: string;
  document_id: string;
  expected_chunks: string[];
  reference: string;
  revision: number;
};
type Metrics = {
  recall: number;
  mrr: number;
  ndcg: number;
  hit_rate: number;
  scored: number;
  cases: number;
  errors: number;
};
type Detail = {
  message_id?: string;
  automatic_passed?: boolean;
  reference: string;
  case_revision: number;
  case_id: string;
  name: string;
  query: string;
  expected_chunks: string[];
  retrieved: string[];
  recall: number;
  mrr: number;
  ndcg: number;
  error?: string;
  answer?: string;
};
type Run = {
  id: string;
  state: string;
  created_at: string;
  metrics: Metrics;
  details: Detail[];
  configuration: Record<string, unknown>;
};
type ReviewSource = { chunk_id: string; filename: string; content: string; version_no: number };
type Candidate = {
  citations?: ReviewSource[];
  id: string;
  question: string;
  answer: string;
  created_at: string;
  source_count: number;
  hidden: boolean;
  validation?: { status?: string; claims?: unknown[] };
  review?: { score: number; supported: boolean; comment: string; created_at: string };
};
const percent = (v?: number) => (v === undefined ? "—" : `${(v * 100).toFixed(2)}%`);

export function EvaluationManagement() {
  const [toast, holder] = message.useMessage();
  const [cases, setCases] = useState<Case[]>([]);
  const [caseTotal, setCaseTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [libraries, setLibraries] = useState<{ id: string; name: string }[]>([]);
  const [selected, setSelected] = useState<React.Key[]>([]);
  const [editing, setEditing] = useState<Case | "new">();
  const [runs, setRuns] = useState<Run[]>([]);
  const [runPage, setRunPage] = useState(1);
  const [runTotal, setRunTotal] = useState(0);
  const [detail, setDetail] = useState<Run>();
  const [generateAnswers, setGenerateAnswers] = useState(false);
  const [starting, setStarting] = useState(false);
  const [candidates, setCandidates] = useState<Candidate[]>([]);
  const [reviewPage, setReviewPage] = useState(1);
  const [reviewTotal, setReviewTotal] = useState(0);
  const [unreviewed, setUnreviewed] = useState(true);
  const [source, setSource] = useState<ReviewSource>();
  const [checkResult, setCheckResult] = useState<{
    status: string;
    claims: { id: number; text: string; verdict: string; reason: string }[];
  }>();
  const [checking, setChecking] = useState(false);
  const [reviewing, setReviewing] = useState<Candidate>();
  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : String(e));
  async function loadCases() {
    const r = await api<{ items: Case[]; total: number }>(
      `/admin/evaluation-cases?limit=20&offset=${(page - 1) * 20}`,
    );
    setCases(r.items);
    setCaseTotal(r.total);
  }
  async function loadRuns() {
    const r = await api<{ items: Run[]; total: number }>(
      `/admin/evaluation-runs?limit=10&offset=${(runPage - 1) * 10}`,
    );
    setRuns(r.items);
    setRunTotal(r.total);
  }
  async function loadReviews() {
    const r = await api<{ items: Candidate[]; total: number }>(
      `/admin/answer-reviews?limit=20&offset=${(reviewPage - 1) * 20}&unreviewed=${unreviewed ? "1" : "0"}`,
    );
    setCandidates(r.items);
    setReviewTotal(r.total);
  }
  useEffect(() => {
    void loadCases().catch(fail);
  }, [page]);
  useEffect(() => {
    void loadRuns().catch(fail);
    const tick = setInterval(() => void loadRuns().catch(fail), 5000);
    return () => clearInterval(tick);
  }, [runPage]);
  useEffect(() => {
    void loadReviews().catch(fail);
  }, [reviewPage, unreviewed]);
  useEffect(() => {
    void api<{ id: string; name: string }[]>("/knowledge-bases").then(setLibraries).catch(fail);
  }, []);
  useEffect(() => {
    if (!detail || !["queued", "running"].includes(detail.state)) return;
    const tick = setInterval(
      () => void api<Run>(`/admin/evaluation-runs/${detail.id}`).then(setDetail).catch(fail),
      3000,
    );
    return () => clearInterval(tick);
  }, [detail?.id, detail?.state]);
  async function startRun() {
    setStarting(true);
    try {
      const r = await api<Run>(
        "/admin/evaluation-runs",
        json("POST", { case_ids: selected, generate_answers: generateAnswers }),
      );
      setDetail(r);
      toast.success("评估已入队，将保留测试集与配置快照");
      await loadRuns();
    } catch (e) {
      fail(e);
    } finally {
      setStarting(false);
    }
  }
  return (
    <section>
      {holder}
      <Alert
        type="info"
        showIcon
        message="相关切片ID应由人工确认。运行时冻结测试题、相关切片和检索配置；保留每题结果，支持中断后继续处理。自动指标及模型复核不能替代人工质量评分。"
      />
      <Tabs
        items={[
          {
            key: "cases",
            label: "评估集与运行",
            children: (
              <>
                <Space wrap style={{ margin: "14px 0" }}>
                  <Button onClick={() => setEditing("new")}>新增评估题</Button>
                  <Button onClick={() => loadCases().catch(fail)}>刷新评估集</Button>
                  <Checkbox
                    checked={generateAnswers}
                    onChange={(e) => setGenerateAnswers(e.target.checked)}
                  >
                    同时生成答案（调用已配置模型）
                  </Checkbox>
                  <Button
                    type="primary"
                    loading={starting}
                    disabled={!caseTotal}
                    onClick={() => void startRun()}
                  >
                    运行{selected.length ? `所选${selected.length}题` : "全部评估题"}
                  </Button>
                </Space>
                <Table
                  rowKey="id"
                  size="small"
                  dataSource={cases}
                  rowSelection={{
                    selectedRowKeys: selected,
                    onChange: setSelected,
                    preserveSelectedRowKeys: true,
                  }}
                  pagination={{ current: page, pageSize: 20, total: caseTotal, onChange: setPage }}
                  columns={[
                    { title: "名称", dataIndex: "name" },
                    { title: "问题", dataIndex: "query", ellipsis: true },
                    { title: "题目版本", dataIndex: "revision" },
                    {
                      title: "标注来源",
                      render: (_, row: Case) =>
                        row.annotation_origin === "assistant_source_checked"
                          ? "原文核对草稿·待人工确认"
                          : "用户填写",
                    },
                    { title: "标记相关切片", render: (_, row: Case) => row.expected_chunks.length },
                    {
                      title: "操作",
                      render: (_, row: Case) => (
                        <Space>
                          <Button size="small" onClick={() => setEditing(row)}>
                            编辑
                          </Button>
                          <Popconfirm
                            title="删除此评估题？历史运行快照将保留。"
                            onConfirm={() =>
                              api(`/admin/evaluation-cases/${row.id}`, json("DELETE"))
                                .then(async () => {
                                  setSelected((v) => v.filter((id) => id !== row.id));
                                  await loadCases();
                                })
                                .catch(fail)
                            }
                          >
                            <Button size="small" danger>
                              删除
                            </Button>
                          </Popconfirm>
                        </Space>
                      ),
                    },
                  ]}
                />
                <h3>评估运行与版本对比</h3>
                <Table
                  rowKey="id"
                  size="small"
                  dataSource={runs}
                  pagination={{
                    current: runPage,
                    pageSize: 10,
                    total: runTotal,
                    onChange: setRunPage,
                  }}
                  columns={[
                    {
                      title: "运行时间",
                      render: (_, row: Run) => new Date(row.created_at).toLocaleString(),
                    },
                    { title: "状态", dataIndex: "state" },
                    {
                      title: "配置版本",
                      render: (_, row: Run) => String(row.configuration?.revision ?? "—"),
                    },
                    {
                      title: "已完成/可评分",
                      render: (_, row: Run) => `${row.metrics.cases}/${row.metrics.scored}`,
                    },
                    { title: "Recall", render: (_, row: Run) => percent(row.metrics.recall) },
                    { title: "MRR", render: (_, row: Run) => row.metrics.mrr?.toFixed(4) ?? "—" },
                    { title: "NDCG", render: (_, row: Run) => row.metrics.ndcg?.toFixed(4) ?? "—" },
                    { title: "错误", render: (_, row: Run) => row.metrics.errors },
                    {
                      title: "操作",
                      render: (_, row: Run) => (
                        <Space>
                          <Button
                            size="small"
                            onClick={() =>
                              api<Run>(`/admin/evaluation-runs/${row.id}`)
                                .then(setDetail)
                                .catch(fail)
                            }
                          >
                            查看逐题结果
                          </Button>
                          {["cancelled", "failed"].includes(row.state) && (
                            <Button
                              size="small"
                              onClick={() =>
                                api(`/admin/evaluation-runs/${row.id}/resume`, json("POST"))
                                  .then(loadRuns)
                                  .catch(fail)
                              }
                            >
                              恢复评估
                            </Button>
                          )}
                          {["queued", "running"].includes(row.state) && (
                            <Button
                              size="small"
                              onClick={() =>
                                api(`/admin/evaluation-runs/${row.id}/cancel`, json("POST"))
                                  .then(loadRuns)
                                  .catch(fail)
                              }
                            >
                              取消
                            </Button>
                          )}
                        </Space>
                      ),
                    },
                  ]}
                />
              </>
            ),
          },
          {
            key: "reviews",
            label: "答案人工复核",
            children: (
              <>
                <Space style={{ margin: "14px 0" }}>
                  <Checkbox
                    checked={unreviewed}
                    onChange={(e) => {
                      setUnreviewed(e.target.checked);
                      setReviewPage(1);
                    }}
                  >
                    仅看未复核
                  </Checkbox>
                  <Button onClick={() => loadReviews().catch(fail)}>刷新待复核答案</Button>
                </Space>
                <Table
                  rowKey="id"
                  size="small"
                  dataSource={candidates}
                  pagination={{
                    current: reviewPage,
                    pageSize: 20,
                    total: reviewTotal,
                    onChange: setReviewPage,
                  }}
                  columns={[
                    { title: "问题", dataIndex: "question", ellipsis: true },
                    { title: "答案", dataIndex: "answer", ellipsis: true },
                    { title: "来源数", dataIndex: "source_count" },
                    {
                      title: "模型复核",
                      render: (_, row: Candidate) => (
                        <Tag>{row.validation?.status || "未进行"}</Tag>
                      ),
                    },
                    {
                      title: "人工评分",
                      render: (_, row: Candidate) =>
                        row.review ? `${row.review.score}/5` : "待复核",
                    },
                    {
                      title: "操作",
                      render: (_, row: Candidate) => (
                        <Button
                          size="small"
                          disabled={row.hidden}
                          onClick={() => setReviewing(row)}
                        >
                          查看并复核
                        </Button>
                      ),
                    },
                  ]}
                />
              </>
            ),
          },
          {
            key: "evidence",
            label: "证据校验测试",
            children: (
              <>
                <Alert
                  message="使用真实切片核验输入答案，观察型号、数值、单位和范围是否得到原文支持；测试结论不修改历史回答。"
                  type="info"
                />
                <Form
                  layout="vertical"
                  onFinish={async (value) => {
                    setChecking(true);
                    try {
                      setCheckResult(await api("/admin/evidence-check", json("POST", value)));
                    } catch (e) {
                      fail(e);
                    } finally {
                      setChecking(false);
                    }
                  }}
                >
                  <Form.Item name="answer" label="待核验答案" rules={[{ required: true }]}>
                    <Input.TextArea rows={4} maxLength={10000} />
                  </Form.Item>
                  <Form.Item name="chunk_ids" label="原文完整切片ID" rules={[{ required: true }]}>
                    <Select mode="tags" tokenSeparators={[",", "，", "\n"]} />
                  </Form.Item>
                  <Button loading={checking} type="primary" htmlType="submit">
                    核验证据
                  </Button>
                </Form>
                {checkResult && (
                  <>
                    <p>结论：{checkResult.status}</p>
                    {checkResult.claims.map((v) => (
                      <p key={v.id}>
                        {v.text} — {v.verdict}：{v.reason}
                      </p>
                    ))}
                  </>
                )}
              </>
            ),
          },
        ]}
      />
      <Modal
        title={editing === "new" ? "新增评估题" : "编辑评估题"}
        open={!!editing}
        onCancel={() => setEditing(undefined)}
        footer={null}
        destroyOnHidden
      >
        <Form
          key={editing === "new" ? "new" : editing?.id}
          layout="vertical"
          initialValues={editing === "new" ? { expected_chunks: [] } : editing}
          onFinish={async (value) => {
            try {
              await api(
                editing === "new"
                  ? "/admin/evaluation-cases"
                  : `/admin/evaluation-cases/${editing?.id}`,
                json(editing === "new" ? "POST" : "PATCH", {
                  ...value,
                  revision: editing === "new" ? 0 : editing?.revision,
                }),
              );
              setEditing(undefined);
              await loadCases();
              toast.success("评估题已保存");
            } catch (e) {
              fail(e);
            }
          }}
        >
          <Form.Item name="name" label="题目名称" rules={[{ required: true }]}>
            <Input maxLength={120} />
          </Form.Item>
          <Form.Item name="kb_id" label="知识库" rules={[{ required: true }]}>
            <Select options={libraries.map((k) => ({ value: k.id, label: k.name }))} />
          </Form.Item>
          <Form.Item name="query" label="测试问题" rules={[{ required: true }]}>
            <Input.TextArea maxLength={2000} />
          </Form.Item>
          <Form.Item name="document_id" label="限定文档ID（可选）">
            <Input maxLength={32} />
          </Form.Item>
          <Form.Item
            name="expected_chunks"
            label="人工标记的相关切片ID"
            extra="从切片抽检或检索结果复制完整切片ID；可留空作为无答案题，但不计入检索相关性指标。"
          >
            <Select mode="tags" tokenSeparators={[",", "，", "\n"]} />
          </Form.Item>
          <details>
            <summary>多轮、比较与权限场景</summary>
            <Form.Item
              name={["scenario", "history"]}
              label="前置历史问题（按顺序，每项一轮）"
              extra="执行时会真实生成历史回答，因此多轮题即使只评估检索也会调用模型。"
            >
              <Select mode="tags" tokenSeparators={["\n"]} />
            </Form.Item>
            <Form.Item name={["scenario", "version_ids"]} label="版本比较的两个版本ID">
              <Select mode="tags" tokenSeparators={[",", "，", "\n"]} />
            </Form.Item>
            <Form.Item name={["scenario", "test_user_id"]} label="测试员工ID（可选）">
              <Input maxLength={32} />
            </Form.Item>
            <Form.Item name={["scenario", "expected_denial"]} valuePropName="checked">
              <Checkbox>预期该员工被权限拒绝</Checkbox>
            </Form.Item>
            <Form.Item name={["scenario", "terms"]} label="自动词项检查（不代替人工评分）">
              <Select mode="tags" tokenSeparators={["\n"]} />
            </Form.Item>
          </details>
          <Form.Item name="annotation_origin" hidden>
            <Input />
          </Form.Item>
          <Form.Item name="reference" label="参考答案 / 人工评分依据">
            <Input.TextArea rows={4} maxLength={10000} />
          </Form.Item>
          <Button htmlType="submit" type="primary">
            保存评估题
          </Button>
        </Form>
      </Modal>
      <Modal
        title="逐题结果与运行快照"
        open={!!detail}
        onCancel={() => setDetail(undefined)}
        footer={null}
        width={1000}
      >
        {detail && (
          <>
            <p>
              状态：{detail.state}；配置版本：{String(detail.configuration.revision)}；Top-K：
              {String(detail.configuration.top_k)}；已评分：{detail.metrics.scored}；错误：
              {detail.metrics.errors}
            </p>
            <Table
              rowKey="case_id"
              size="small"
              dataSource={detail.details}
              pagination={{ pageSize: 10 }}
              expandable={{
                expandedRowRender: (row) => (
                  <>
                    <p>
                      问题：{row.query}（题目版本 {row.case_revision}）
                    </p>
                    <p>参考答案：{row.reference || "未填写"}</p>
                    {row.message_id && (
                      <Button
                        onClick={() =>
                          api<{ items: Candidate[] }>(
                            `/admin/answer-reviews?message_id=${row.message_id}`,
                          )
                            .then((r) => {
                              if (r.items[0]) setReviewing(r.items[0]);
                            })
                            .catch(fail)
                        }
                      >
                        核对并人工复核此回答
                      </Button>
                    )}
                    <p>标记相关：{row.expected_chunks.join("，") || "无"}</p>
                    <p>实际召回：{row.retrieved.join("，")}</p>
                    <pre style={{ whiteSpace: "pre-wrap" }}>{row.answer || row.error}</pre>
                  </>
                ),
              }}
              columns={[
                { title: "题目", dataIndex: "name" },
                { title: "Recall", render: (_, row: Detail) => percent(row.recall) },
                { title: "MRR", dataIndex: "mrr" },
                { title: "NDCG", dataIndex: "ndcg" },
                {
                  title: "自动检查",
                  render: (_, row: Detail) =>
                    row.automatic_passed === undefined || row.automatic_passed === null
                      ? "未执行"
                      : row.automatic_passed
                        ? "通过"
                        : "待核对",
                },
                { title: "错误", dataIndex: "error" },
              ]}
            />
          </>
        )}
      </Modal>
      <Modal
        title="答案人工复核"
        open={!!reviewing}
        onCancel={() => setReviewing(undefined)}
        footer={null}
        width={800}
        destroyOnHidden
      >
        {reviewing && (
          <>
            <h4>{reviewing.question}</h4>
            <pre style={{ whiteSpace: "pre-wrap", maxHeight: 360, overflow: "auto" }}>
              {reviewing.answer}
            </pre>
            <Space wrap>
              {reviewing.citations?.map((cite, index) => (
                <Button
                  key={cite.chunk_id}
                  onClick={() =>
                    api<ReviewSource>("/citations/" + cite.chunk_id)
                      .then(setSource)
                      .catch(fail)
                  }
                >
                  [{index + 1}] {cite.filename}
                </Button>
              ))}
            </Space>
            <p>
              模型证据复核：{reviewing.validation?.status || "未进行"}
              ；人工评分以原文和业务事实为准。
            </p>
            <Form
              key={reviewing.id}
              layout="vertical"
              initialValues={reviewing.review || { score: 3, supported: false }}
              onFinish={async (value) => {
                try {
                  await api(`/admin/answer-reviews/${reviewing.id}`, json("POST", value));
                  setReviewing(undefined);
                  await loadReviews();
                  toast.success("人工复核已记录");
                } catch (e) {
                  fail(e);
                }
              }}
            >
              <Form.Item name="score" label="答案质量评分（1至5）" rules={[{ required: true }]}>
                <InputNumber min={1} max={5} />
              </Form.Item>
              <Form.Item name="supported" label="关键事实均有证据支持" valuePropName="checked">
                <Checkbox>已核对原文</Checkbox>
              </Form.Item>
              <Form.Item
                name="comment"
                label="问题原因、修订建议或复核结论"
                rules={[{ required: true }]}
              >
                <Input.TextArea rows={3} maxLength={2000} />
              </Form.Item>
              <Button htmlType="submit" type="primary">
                提交人工复核
              </Button>
            </Form>
          </>
        )}
      </Modal>
      <Modal
        title={source?.filename || "原文证据"}
        open={!!source}
        onCancel={() => setSource(undefined)}
        footer={null}
        width={900}
      >
        <p>切片ID：{source?.chunk_id}</p>
        <pre style={{ whiteSpace: "pre-wrap", maxHeight: 600, overflow: "auto" }}>
          {source?.content}
        </pre>
      </Modal>
    </section>
  );
}
