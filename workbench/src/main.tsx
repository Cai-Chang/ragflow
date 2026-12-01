import { SummaryTasks } from "./SummaryTasks";
import { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  Alert,
  Button,
  ConfigProvider,
  Drawer,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  message,
} from "antd";
import zhCN from "antd/locale/zh_CN";
import { api, download, json, pdfPreview, setToken, stream, token } from "./api";
import "./style.css";
import { Governance } from "./WorkspaceGovernance";
import { DocumentRules } from "./DocumentRules";
import { deleteConversationBatch } from "./conversationBatch";

type User = {
  id: string;
  username: string;
  role: "admin" | "employee" | "auditor";
  active?: boolean;
};
type KB = { id: string; name: string; description: string; permission: string };
type Conversation = { id: string; title: string };
type Citation = {
  chunk_id: string;
  document_id: string;
  version_id: string;
  filename: string;
  version_no: number;
  section_path?: string;
  page_start?: number;
  content: string;
  historical?: boolean;
};
type Validation = {
  status: string;
  claims?: { id: number; verdict: string; text?: string; reason: string }[];
};
type Coverage = {
  documents: number;
  chunks: number;
  segments: number;
  batches: number;
  processed: number;
  cache_hits: number;
  complete: boolean;
};
type Turn = {
  id: string;
  question: string;
  answer: string;
  citations: Citation[];
  validation?: Validation;
  analysis?: Coverage;
};
type Doc = {
  id: string;
  filename: string;
  current_version_id?: string;
  latest_version_id: string;
  job_id: string;
  job_status: string;
  error_message?: string;
  stage: string;
  version_no: number;
  classification?: number;
};
type Version = {
  id: string;
  version_no: number;
  status: string;
  job_id: string;
  filename?: string;
  chunk_count?: number;
};
type Member = { user_id: string; username: string; permission: string };
type Log = {
  id: string;
  actor_id: string;
  username: string;
  action: string;
  resource_id: string;
  created_at: string;
};
type Job = {
  id: string;
  status: string;
  stage: string;
  attempts: number;
  error_message?: string;
  request_id: string;
};
type AuthConfig = { mode: "oidc" | "local"; issuer?: string; client_id?: string };
type View = "chat" | "library" | "admin";

const labels: Record<string, string> = {
  QUEUED: "排队中",
  RUNNING: "处理中",
  PUBLISHED: "已发布",
  FAILED: "处理失败",
  CANCELLED: "已取消",
  published: "已发布",
  processing: "处理中",
  failed: "处理失败",
  PARSING: "解析",
  CHUNKING: "切片",
  EMBEDDING: "向量化",
  INDEXING: "写入索引",
  VERIFYING: "校验",
};
const failure = (error: unknown) => (error instanceof Error ? error.message : String(error));
const timed = (value: string) => new Date(value).toLocaleString("zh-CN");
const libraryUrl = (id: string) => "/knowledge-bases/" + id;

function Icon({ name, size = 19 }: { name: string; size?: number }) {
  const icons: Record<string, React.ReactNode> = {
    logo: (
      <>
        <path d="m12 2 8 4.5v10L12 22 4 17V7z" />
        <path d="m4 7 8 5 8-5m-8 5v10m-4-17 8 5v4" />
      </>
    ),
    chat: (
      <path d="M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-6l-5 3v-3H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z" />
    ),
    library: (
      <>
        <rect x="3" y="4" width="5" height="16" rx="1" />
        <rect x="9" y="4" width="5" height="16" rx="1" />
        <path d="m15 6 4-1 4 14-4 1z" />
      </>
    ),
    admin: (
      <>
        <path d="M12 22s7-3 7-10V5l-7-3-7 3v7c0 7 7 10 7 10z" />
        <path d="m9 12 2 2 4-4" />
      </>
    ),
    plus: <path d="M12 5v14M5 12h14" />,
    up: <path d="M12 19V5m-6 6 6-6 6 6" />,
    arrow: <path d="M4 12h15m-6-6 6 6-6 6" />,
    spark: (
      <>
        <path d="M12 2c1 7 3 9 10 10-7 1-9 3-10 10-1-7-3-9-10-10 7-1 9-3 10-10Z" />
        <path d="M19 2v4m-2-2h4" />
      </>
    ),
    file: (
      <>
        <path d="M6 3h8l4 4v14H6z" />
        <path d="M14 3v5h4M9 12h6m-6 4h6" />
      </>
    ),
    logout: <path d="M10 5H4v14h6m0-7h11m-4-4 4 4-4 4" />,
  };
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      {icons[name]}
    </svg>
  );
}

function Brand() {
  return (
    <div className="brand">
      <span className="brand-icon">
        <Icon name="logo" size={25} />
      </span>
      <div>
        <strong>企业知识中心</strong>
        <small>Knowledge Agent</small>
      </div>
    </div>
  );
}

function b64(value: Uint8Array) {
  return btoa(String.fromCharCode(...value))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replaceAll("=", "");
}

async function oidcStart(config: AuthConfig) {
  if (!config.issuer || !config.client_id) throw new Error("企业登录尚未配置");
  const verifier = b64(crypto.getRandomValues(new Uint8Array(48)));
  const state = b64(crypto.getRandomValues(new Uint8Array(32)));
  const challenge = b64(
    new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier))),
  );
  sessionStorage.setItem("eka.oidc", JSON.stringify({ state, verifier }));
  const params = new URLSearchParams({
    client_id: config.client_id,
    state,
    code_challenge: challenge,
    code_challenge_method: "S256",
    response_type: "code",
    scope: "openid",
    redirect_uri: location.origin + "/",
  });
  location.assign(config.issuer + "/protocol/openid-connect/auth?" + params);
}

async function oidcFinish(config: AuthConfig) {
  const params = new URLSearchParams(location.search);
  if (!params.has("code") && !params.has("error")) return;
  history.replaceState({}, "", "/");
  const expected = JSON.parse(sessionStorage.getItem("eka.oidc") || "{}");
  sessionStorage.removeItem("eka.oidc");
  if (
    !config.issuer ||
    !config.client_id ||
    params.get("state") !== expected.state ||
    !expected.verifier ||
    !params.has("code")
  ) {
    throw new Error("企业登录未通过校验，请重新登录");
  }
  const response = await fetch(config.issuer + "/protocol/openid-connect/token", {
    method: "POST",
    body: new URLSearchParams({
      client_id: config.client_id,
      grant_type: "authorization_code",
      code: params.get("code")!,
      redirect_uri: location.origin + "/",
      code_verifier: expected.verifier,
    }),
  });
  if (!response.ok) throw new Error("企业身份服务拒绝了登录请求");
  const result = await response.json();
  setToken(result.access_token);
}

function LoginScreen({ onLogin }: { onLogin: (user: User, config: AuthConfig) => void }) {
  const [config, setConfig] = useState<AuthConfig>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api<AuthConfig>("/auth/config")
      .then(async (value) => {
        setConfig(value);
        if (value.mode === "oidc") await oidcFinish(value);
        if (token) onLogin(await api<User>("/auth/me"), value);
      })
      .catch((err) => {
        setToken("");
        setError(failure(err));
      });
  }, [onLogin]);
  async function signIn(value: { username: string; password: string }) {
    setBusy(true);
    setError("");
    try {
      const result = await api<{ access_token: string }>("/auth/login", json("POST", value));
      setToken(result.access_token);
      onLogin(await api<User>("/auth/me"), { mode: "local" });
    } catch (err) {
      setError(failure(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <main className="login">
      <div className="login-aside">
        <Brand />
        <div>
          <p className="kicker">ENTERPRISE KNOWLEDGE AGENT</p>
          <h1>
            找到答案，
            <br />
            也找到依据。
          </h1>
          <p>在已授权的企业资料中检索、问答并追溯原文。</p>
        </div>
        <span className="login-index">企业知识工作台</span>
      </div>
      <section className="login-card">
        <h2>进入工作台</h2>
        <p>使用企业账号访问知识库。</p>
        {error && <Alert type="error" message={error} showIcon />}
        {config?.mode === "oidc" ? (
          <Button
            type="primary"
            size="large"
            block
            onClick={() => oidcStart(config).catch((err) => setError(failure(err)))}
          >
            使用企业身份登录
          </Button>
        ) : (
          <Form layout="vertical" onFinish={signIn} requiredMark={false}>
            <Form.Item label="用户名" name="username" rules={[{ required: true }]}>
              <Input size="large" autoComplete="username" />
            </Form.Item>
            <Form.Item label="密码" name="password" rules={[{ required: true }]}>
              <Input.Password size="large" autoComplete="current-password" />
            </Form.Item>
            <Button
              htmlType="submit"
              type="primary"
              size="large"
              block
              loading={busy}
              disabled={!config}
            >
              登录
            </Button>
          </Form>
        )}
      </section>
    </main>
  );
}

const prompts = [
  ["制度问答", "请假需要提前多久申请？"],
  ["技术资料", "如何查找产品的技术规格和适用范围？"],
  ["资料检索", "差旅报销需要提交哪些材料？"],
];

function ChatPanel({
  libraries,
  active,
  onConversation,
}: {
  libraries: KB[];
  active?: string;
  onConversation: (id: string) => void;
}) {
  const [kb, setKb] = useState<string>();
  const [query, setQuery] = useState("");
  const [turns, setTurns] = useState<Turn[]>([]);
  const [status, setStatus] = useState("");
  const [citation, setCitation] = useState<Citation>();
  const [pdf, setPdf] = useState<string>();
  useEffect(() => {
    setPdf(undefined);
  }, [citation]);
  useEffect(
    () => () => {
      if (pdf) URL.revokeObjectURL(pdf);
    },
    [pdf],
  );
  const [toast, holder] = message.useMessage();
  const abort = useRef<AbortController | undefined>(undefined);
  const bottom = useRef<HTMLDivElement>(null);
  const pendingConversation = useRef("");
  const [feedback, setFeedback] = useState<Record<string, boolean>>({});
  const [reason, setReason] = useState<{ id: string; helpful: boolean }>();
  const currentRun = useRef<string | undefined>(undefined);
  async function stop() {
    const id = currentRun.current;
    if (id) await api("/agent-runs/" + id + "/cancel", json("POST")).catch(() => {});
    abort.current?.abort();
  }
  useEffect(() => {
    if (active && pendingConversation.current === active) {
      pendingConversation.current = "";
      return;
    }
    abort.current?.abort();
    let ignore = false;
    setTurns([]);
    setStatus("");
    if (active)
      api<Turn[]>("/conversations/" + active + "/messages")
        .then((data) => {
          if (!ignore) setTurns(data);
        })
        .catch((err) => {
          if (!ignore) toast.error(failure(err));
        });
    return () => {
      ignore = true;
    };
  }, [active, toast]);
  useEffect(() => {
    bottom.current?.scrollIntoView({ block: "end" });
  }, [turns, status]);
  useEffect(() => () => abort.current?.abort(), []);
  useEffect(() => {
    if (kb && !libraries.some((item) => item.id === kb)) setKb(undefined);
  }, [libraries, kb]);
  async function send(value: string) {
    value = value.trim();
    if (!value || abort.current) return;
    const controller = new AbortController();
    abort.current = controller;
    setQuery("");
    setStatus("正在处理");
    let id = "pending";
    try {
      let conversation = active;
      if (!conversation) {
        conversation = (
          await api<Conversation>(
            "/conversations",
            json("POST", { title: [...value].slice(0, 50).join("") }),
          )
        ).id;
        pendingConversation.current = conversation;
        onConversation(conversation);
      }
      if (controller.signal.aborted) return;
      setTurns((previous) => [...previous, { id, question: value, answer: "", citations: [] }]);
      await stream(
        "/chat/completions",
        { conversation_id: conversation, query: value, kb_id: kb, stream: true },
        controller.signal,
        (kind, data) => {
          if (kind === "message_start") {
            const previousId = id;
            const nextId: string = data.id;
            setTurns((previous) =>
              previous.map((turn) => (turn.id === previousId ? { ...turn, id: nextId } : turn)),
            );
            id = nextId;
            currentRun.current = nextId;
          }
          if (kind === "status") setStatus(data.text);
          if (kind === "token") {
            const currentId = id;
            setTurns((previous) =>
              previous.map((turn) =>
                turn.id === currentId ? { ...turn, answer: turn.answer + data.text } : turn,
              ),
            );
          }
          if (kind === "citations") {
            const currentId = id;
            setTurns((previous) =>
              previous.map((turn) => (turn.id === currentId ? { ...turn, citations: data } : turn)),
            );
          }
          if (kind === "validation" || kind === "analysis") {
            const currentId = id;
            setTurns((previous) =>
              previous.map((turn) => (turn.id === currentId ? { ...turn, [kind]: data } : turn)),
            );
          }
          if (kind === "error") throw new Error(data.message);
        },
      );
      onConversation(conversation);
    } catch (err) {
      const currentId = id;
      const stopped = controller.signal.aborted;
      setTurns((previous) =>
        previous.map((turn) =>
          turn.id === currentId
            ? { ...turn, answer: turn.answer || (stopped ? "已停止接收回答。" : "回答暂不可用。") }
            : turn,
        ),
      );
      if (!stopped) toast.error(failure(err));
    } finally {
      if (abort.current === controller) {
        abort.current = undefined;
        currentRun.current = undefined;
        setStatus("");
      }
    }
  }
  return (
    <div className="chat-layout">
      {holder}
      <div className="chat-scroll">
        <SummaryTasks
          conversation={active}
          onComplete={() => {
            if (active)
              void api<Turn[]>("/conversations/" + active + "/messages")
                .then(setTurns)
                .catch((err) => toast.error(failure(err)));
          }}
        />
        {!turns.length && (
          <div className="welcome">
            <div className="welcome-icon">
              <Icon name="spark" size={30} />
            </div>
            <h1>今天想了解什么？</h1>
            <p>在你有权限的企业知识库中查找答案，打开引用核对原文。</p>
            <div className="prompt-grid">
              {prompts.map(([label, value]) => (
                <button
                  key={label}
                  disabled={!libraries.length || !!status}
                  onClick={() => send(value)}
                >
                  <span className="prompt-top">
                    <Icon name="file" size={16} />
                    {label}
                    <Icon name="arrow" size={15} />
                  </span>
                  <span>{value}</span>
                </button>
              ))}
            </div>
            {!libraries.length && (
              <Alert
                type="info"
                showIcon
                message="当前没有可访问的知识库。请在知识库中创建资料库，或联系管理员授予访问权限。"
              />
            )}
          </div>
        )}
        {turns.map((turn) => (
          <article className="turn" key={turn.id}>
            <div className="question">{turn.question}</div>
            <div className="answer">
              <span className="answer-logo">
                <Icon name="spark" size={17} />
              </span>
              <div className="answer-body">
                <strong>知识助手</strong>
                <div className="answer-text">{turn.answer || status || "正在处理"}</div>
                {turn.analysis && (
                  <p className="answer-analysis">
                    全文处理：{turn.analysis.documents}份文档、{turn.analysis.chunks}个切片；已完成
                    {turn.analysis.processed}/{turn.analysis.batches}批，复用
                    {turn.analysis.cache_hits}批。
                    {turn.analysis.complete ? "全部批次已处理。" : "处理尚未完成。"}
                  </p>
                )}
                {turn.validation && (
                  <details className="answer-validation">
                    <summary>
                      证据语义复核：
                      {(
                        {
                          passed: "通过",
                          rejected: "未通过，已拦截无依据回答",
                          disabled: "未启用",
                        } as Record<string, string>
                      )[turn.validation.status] || turn.validation.status}
                      （模型辅助复核）
                    </summary>
                    {turn.validation.claims?.map((claim) => (
                      <p key={claim.id}>
                        {claim.text} — {claim.verdict}：{claim.reason}
                      </p>
                    ))}
                  </details>
                )}
                {!!turn.citations.length && (
                  <div className="sources">
                    <span>来源引用</span>
                    {turn.citations.map((item, index) => (
                      <button
                        key={item.chunk_id}
                        onClick={() =>
                          api<Citation>("/citations/" + item.chunk_id)
                            .then(setCitation)
                            .catch((err) => toast.error(failure(err)))
                        }
                      >
                        <span>{index + 1}</span>
                        {item.filename} · v{item.version_no}
                        {item.page_start ? " · 第 " + item.page_start + " 页" : ""}
                      </button>
                    ))}
                  </div>
                )}
                {!status && turn.id !== "pending" && turn.answer && (
                  <Space>
                    <Button
                      type="text"
                      size="small"
                      disabled={feedback[turn.id] === true}
                      onClick={() =>
                        api("/feedback", json("POST", { message_id: turn.id, helpful: true }))
                          .then(() => {
                            setFeedback({ ...feedback, [turn.id]: true });
                            toast.success("已记录反馈");
                          })
                          .catch((err) => toast.error(failure(err)))
                      }
                    >
                      有用
                    </Button>
                    <Button
                      type="text"
                      size="small"
                      disabled={feedback[turn.id] === false}
                      onClick={() => setReason({ id: turn.id, helpful: false })}
                    >
                      无用
                    </Button>
                    <Button
                      size="small"
                      type="text"
                      onClick={() =>
                        navigator.clipboard
                          .writeText(turn.id)
                          .then(() => toast.success("回答 ID 已复制"))
                      }
                    >
                      复制回答 ID
                    </Button>
                  </Space>
                )}
              </div>
            </div>
          </article>
        ))}
        <div ref={bottom} />
      </div>
      <div className="composer-wrap">
        <form
          className="composer"
          onSubmit={(event) => {
            event.preventDefault();
            void send(query);
          }}
        >
          <Input.TextArea
            variant="borderless"
            placeholder="输入问题，例如：试用期员工如何申请年假？"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            autoSize={{ minRows: 2, maxRows: 5 }}
            maxLength={2000}
            onPressEnter={(event) => {
              if (!event.shiftKey && !event.nativeEvent.isComposing) {
                event.preventDefault();
                void send(query);
              }
            }}
          />
          <div className="composer-actions">
            <Select
              aria-label="检索范围"
              value={kb || ""}
              onChange={(value) => setKb(value || undefined)}
              options={[
                { label: "全部授权知识库", value: "" },
                ...libraries.map((item) => ({ label: item.name, value: item.id })),
              ]}
            />
            {status ? (
              <Button onClick={() => void stop()}>停止</Button>
            ) : (
              <Button
                type="primary"
                htmlType="submit"
                aria-label="发送问题"
                disabled={!query.trim()}
                icon={<Icon name="up" size={19} />}
              />
            )}
          </div>
        </form>
      </div>
      <Modal
        open={!!reason}
        title="反馈原因"
        footer={null}
        destroyOnHidden
        onCancel={() => setReason(undefined)}
      >
        <Form
          layout="vertical"
          onFinish={(value) =>
            api(
              "/feedback",
              json("POST", {
                message_id: reason!.id,
                helpful: reason!.helpful,
                reason: value.reason,
              }),
            )
              .then(() => {
                setFeedback({ ...feedback, [reason!.id]: reason!.helpful });
                setReason(undefined);
                toast.success("已记录反馈");
              })
              .catch((err) => toast.error(failure(err)))
          }
        >
          <Form.Item name="reason" label="哪些地方需要改进？">
            <Input.TextArea maxLength={500} />
          </Form.Item>
          <Button htmlType="submit" type="primary">
            提交反馈
          </Button>
        </Form>
      </Modal>
      <Drawer
        title={citation?.filename}
        open={!!citation}
        onClose={() => setCitation(undefined)}
        width={540}
      >
        {citation && (
          <>
            <Space wrap>
              <Tag>版本 {citation.version_no}</Tag>
              {citation.historical && <Tag>历史版本</Tag>}
              {citation.page_start && <Tag>第 {citation.page_start} 页</Tag>}
              {citation.section_path && <Tag>{citation.section_path}</Tag>}
            </Space>
            <p className="excerpt">{citation.content}</p>
            {citation.filename.toLowerCase().endsWith(".pdf") && (
              <>
                <Button
                  onClick={() =>
                    pdfPreview(
                      "/documents/" +
                        citation.document_id +
                        "/versions/" +
                        citation.version_id +
                        "/file",
                    )
                      .then(setPdf)
                      .catch((err) => toast.error(failure(err)))
                  }
                >
                  定位到 PDF 原文页
                </Button>
                {pdf && (
                  <iframe
                    title="PDF 原文"
                    src={pdf + "#page=" + (citation.page_start || 1)}
                    style={{ width: "100%", height: 550, border: 0 }}
                  />
                )}
              </>
            )}
            <Button
              onClick={() =>
                download(
                  "/documents/" +
                    citation.document_id +
                    "/versions/" +
                    citation.version_id +
                    "/file",
                  citation.filename,
                ).catch((err) => toast.error(failure(err)))
              }
            >
              下载此版本原件
            </Button>
          </>
        )}
      </Drawer>
    </div>
  );
}

function LibraryPanel({
  libraries,
  refresh,
  user,
}: {
  libraries: KB[];
  refresh: () => void;
  user: User;
}) {
  const [selected, select] = useState("");
  const [docs, setDocs] = useState<Doc[]>([]);
  const [documentPage, setDocumentPage] = useState(1);
  const [documentTotal, setDocumentTotal] = useState(0);
  const [documentQuery, setDocumentQuery] = useState("");
  const [documentStatus, setDocumentStatus] = useState("");
  const documentSuffix =
    "/documents-page?limit=10&offset=" +
    (documentPage - 1) * 10 +
    "&q=" +
    encodeURIComponent(documentQuery) +
    "&status=" +
    documentStatus;
  const [doc, setDoc] = useState<Doc>();
  const [ruleRevision, setRuleRevision] = useState(0);
  const [versions, setVersions] = useState<Version[]>([]);
  const [inspected, setInspected] =
    useState<{ chunk_id: string; content: string; section_path?: string; page_start?: number }[]>();
  const [inspectionVersion, setInspectionVersion] = useState<string>();
  const [chunkOffset, setChunkOffset] = useState(0);
  const [chunkTotal, setChunkTotal] = useState(0);
  const [comparison, setComparison] = useState<string[]>([]);
  const [generated, setGenerated] = useState<Turn>();
  const [generating, setGenerating] = useState(false);
  const [tagEditing, setTagEditing] = useState(false);
  const [tagValues, setTagValues] = useState<string[]>([]);
  async function inspect(version: string, offset = 0) {
    if (!doc) return;
    const data = await api<{ items: NonNullable<typeof inspected>; total: number }>(
      "/documents/" + doc.id + "/versions/" + version + "/chunks?offset=" + offset,
    );
    setInspected(data.items);
    setInspectionVersion(version);
    setChunkOffset(offset);
    setChunkTotal(data.total);
  }
  async function summarize(compare = false) {
    if (!kbId) return;
    setGenerating(true);
    try {
      const conversation = await api<Conversation>(
        "/conversations",
        json("POST", { title: compare ? "版本比较" : "资料总结" }),
      );
      const data = await api<Turn>(
        "/chat/completions",
        json("POST", {
          conversation_id: conversation.id,
          kb_id: kbId,
          document_id: doc?.id,
          version_ids: compare ? comparison : [],
          query: compare
            ? "比较这两个版本的主要变化，列出差异及依据。"
            : "总结所选资料的主要内容，并标注证据来源。",
        }),
      );
      setGenerated(data);
    } catch (error) {
      toast.error(failure(error));
    } finally {
      setGenerating(false);
    }
  }
  const [members, setMembers] = useState<Member[]>();
  const [job, setJob] = useState<Job>();
  const [editing, setEditing] = useState<"create" | "edit">();
  const [uploading, setUploading] = useState(false);
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<Citation[]>();
  const [toast, holder] = message.useMessage();
  const uploadInput = useRef<HTMLInputElement>(null);
  const newVersion = useRef<string | undefined>(undefined);
  const kb = libraries.find((item) => item.id === selected) || libraries[0];
  const kbId = kb?.id;
  const canWrite = kb?.permission === "manage" || kb?.permission === "upload";
  const canManage = kb?.permission === "manage";
  const notify = (err: unknown) => toast.error(failure(err));
  useEffect(() => {
    let current = true;
    setDocs([]);
    setResults(undefined);
    setMembers(undefined);
    setDoc(undefined);
    setJob(undefined);
    setVersions([]);
    if (!kbId) return;
    const load = () =>
      api<{ items: Doc[]; total: number }>(libraryUrl(kbId) + documentSuffix).then((data) => {
        if (current) {
          setDocs(data.items);
          setDocumentTotal(data.total);
        }
      });
    void load().catch((err) => {
      if (current) toast.error(failure(err));
    });
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") void load().catch(() => {});
    }, 2500);
    return () => {
      current = false;
      clearInterval(timer);
    };
  }, [kbId, toast, documentSuffix]);
  async function loadDocuments() {
    if (kbId) {
      const data = await api<{ items: Doc[]; total: number }>(libraryUrl(kbId) + documentSuffix);
      setDocs(data.items);
      setDocumentTotal(data.total);
    }
  }
  async function upload(file?: File) {
    const previous = newVersion.current;
    newVersion.current = undefined;
    if (!file || !kbId) return;
    setUploading(true);
    try {
      const form = new FormData();
      form.append("file", file);
      form.append("kb_id", kbId);
      if (previous) form.append("document_id", previous);
      await api("/documents/upload", { method: "POST", body: form });
      toast.success("已加入入库队列");
      setDoc(undefined);
      await loadDocuments();
    } catch (err) {
      notify(err);
    } finally {
      setUploading(false);
    }
  }
  function choose(version?: string) {
    newVersion.current = version;
    uploadInput.current?.click();
  }
  async function openDocument(row: Doc) {
    setDoc(row);
    setVersions([]);
    setJob(undefined);
    setComparison([]);
    try {
      setVersions(await api<Version[]>("/documents/" + row.id + "/versions"));
    } catch (err) {
      notify(err);
    }
  }
  useEffect(() => {
    if (!doc) return;
    let current = true;
    const timer = setInterval(() => {
      void api<Version[]>("/documents/" + doc.id + "/versions")
        .then((value) => {
          if (current) setVersions(value);
        })
        .catch(() => {});
    }, 2500);
    return () => {
      current = false;
      clearInterval(timer);
    };
  }, [doc?.id]);
  async function loadMembers() {
    if (!kbId) return;
    setMembers(await api<Member[]>(libraryUrl(kbId) + "/members"));
  }
  async function editLibrary(value: { name: string; description?: string }) {
    try {
      const saved = await api<KB>(
        editing === "edit" ? libraryUrl(kbId!) : "/knowledge-bases",
        json(editing === "edit" ? "PATCH" : "POST", value),
      );
      select(saved.id);
      setEditing(undefined);
      refresh();
      toast.success("知识库已保存");
    } catch (err) {
      notify(err);
    }
  }
  return (
    <div className="page">
      {holder}
      <header className="page-header">
        <div>
          <h1>知识库</h1>
          <p>管理资料、入库任务与团队访问权限。</p>
        </div>
        {user.role === "admin" && (
          <Button
            type="primary"
            icon={<Icon name="plus" size={15} />}
            onClick={() => setEditing("create")}
          >
            创建知识库
          </Button>
        )}
      </header>
      {!kb ? (
        <Alert showIcon type="info" message="当前没有可访问的知识库。" />
      ) : (
        <>
          <div className="surface library-head">
            <div>
              <Select
                aria-label="选择知识库"
                value={kb.id}
                onChange={(value) => {
                  select(value);
                  setDocumentPage(1);
                }}
                options={libraries.map((item) => ({ label: item.name, value: item.id }))}
                style={{ minWidth: 220 }}
              />
              {kb.description && <p>{kb.description}</p>}
            </div>
            <Space wrap>
              {canManage && (
                <>
                  <Button onClick={() => setEditing("edit")}>编辑</Button>
                  <Button
                    onClick={() =>
                      api<{ tags: string[] }>(libraryUrl(kb.id) + "/tags")
                        .then((value) => {
                          setTagValues(value.tags);
                          setTagEditing(true);
                        })
                        .catch(notify)
                    }
                  >
                    标签
                  </Button>
                  <Button onClick={() => loadMembers().catch(notify)}>成员</Button>
                  <Popconfirm
                    title="归档后将暂停该知识库在工作台中的访问和新上传"
                    onConfirm={() =>
                      api(libraryUrl(kb.id), json("DELETE")).then(refresh).catch(notify)
                    }
                  >
                    <Button>归档</Button>
                  </Popconfirm>
                </>
              )}
              <Button loading={generating} onClick={() => void summarize()}>
                汇总知识库
              </Button>
              {canWrite && (
                <Button type="primary" loading={uploading} onClick={() => choose()}>
                  上传文件
                </Button>
              )}
            </Space>
          </div>
          <input
            ref={uploadInput}
            type="file"
            accept=".pdf,.docx,.xlsx,.pptx,.txt,.md"
            hidden
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = "";
              void upload(file);
            }}
          />
          <section className="surface">
            <h2>文档</h2>
            <Space wrap style={{ marginBottom: 12 }}>
              <Input.Search
                placeholder="筛选文件名"
                allowClear
                onSearch={(value) => {
                  setDocumentQuery(value);
                  setDocumentPage(1);
                }}
              />
              <Select
                allowClear
                placeholder="筛选入库状态"
                style={{ width: 160 }}
                value={documentStatus || undefined}
                onChange={(value) => {
                  setDocumentStatus(value || "");
                  setDocumentPage(1);
                }}
                options={["QUEUED", "RUNNING", "PUBLISHED", "FAILED", "CANCELLED"].map((value) => ({
                  value,
                  label: labels[value],
                }))}
              />
            </Space>
            <Table<Doc>
              size="middle"
              rowKey="id"
              dataSource={docs}
              pagination={{
                pageSize: 10,
                current: documentPage,
                total: documentTotal,
                showSizeChanger: false,
                onChange: setDocumentPage,
                hideOnSinglePage: true,
              }}
              scroll={{ x: 620 }}
              locale={{ emptyText: "暂无文档" }}
              columns={[
                {
                  title: "文件名",
                  dataIndex: "filename",
                  render: (value, row) => (
                    <Button type="link" onClick={() => void openDocument(row)}>
                      {value}
                    </Button>
                  ),
                },
                { title: "最新版本", dataIndex: "version_no", render: (value) => "v" + value },
                {
                  title: "入库状态",
                  dataIndex: "job_status",
                  render: (value, row) => (
                    <>
                      <Tag
                        color={
                          value === "PUBLISHED"
                            ? "success"
                            : value === "FAILED"
                              ? "error"
                              : "processing"
                        }
                      >
                        {labels[value] || value}
                      </Tag>
                      {value === "RUNNING" && labels[row.stage]}
                    </>
                  ),
                },
                {
                  title: "操作",
                  render: (_, row) => (
                    <Space wrap>
                      {canWrite && (
                        <>
                          <Button
                            size="small"
                            onClick={() =>
                              api<Job>("/ingestion-jobs/" + row.job_id)
                                .then(setJob)
                                .catch(notify)
                            }
                          >
                            任务详情
                          </Button>
                          <Button
                            size="small"
                            disabled={["QUEUED", "RUNNING"].includes(row.job_status)}
                            onClick={() =>
                              api("/documents/" + row.id + "/reindex", json("POST"))
                                .then(loadDocuments)
                                .catch(notify)
                            }
                          >
                            重新入库
                          </Button>
                        </>
                      )}
                      {canManage && (
                        <Popconfirm
                          title="移除此文档及其引用访问权限？"
                          onConfirm={() =>
                            api("/documents/" + row.id, json("DELETE"))
                              .then(loadDocuments)
                              .catch(notify)
                          }
                        >
                          <Button danger size="small">
                            删除
                          </Button>
                        </Popconfirm>
                      )}
                    </Space>
                  ),
                },
              ]}
            />
          </section>
          <section className="surface">
            <h2>检索测试</h2>
            <Input.Search
              value={query}
              maxLength={2000}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="输入关键词、制度编号或问题"
              enterButton="检索"
              onSearch={(value) => {
                if (value.trim())
                  api<{ results: Citation[] }>(
                    "/search",
                    json("POST", { query: value, kb_id: kb.id }),
                  )
                    .then((data) => setResults(data.results))
                    .catch(notify);
              }}
            />
            {results?.length === 0 && <p>未找到匹配证据。</p>}
            {results?.map((item) => (
              <details className="result" key={item.chunk_id}>
                <summary>
                  {item.filename} · v{item.version_no}
                  {item.section_path ? " · " + item.section_path : ""}
                  {item.page_start ? " · 第 " + item.page_start + " 页" : ""}
                </summary>
                <p>{item.content}</p>
              </details>
            ))}
          </section>
        </>
      )}
      <Modal
        open={tagEditing}
        title="知识库标签"
        onCancel={() => setTagEditing(false)}
        onOk={() =>
          api(libraryUrl(kbId!) + "/tags", json("PUT", { tags: tagValues }))
            .then(() => {
              setTagEditing(false);
              toast.success("标签已保存");
            })
            .catch(notify)
        }
      >
        <Select mode="tags" style={{ width: "100%" }} value={tagValues} onChange={setTagValues} />
      </Modal>
      <Modal
        open={generated !== undefined}
        title="资料分析"
        width={800}
        footer={null}
        onCancel={() => setGenerated(undefined)}
      >
        <p className="excerpt">{generated?.answer}</p>
        {generated?.citations.map((cite, index) => (
          <details className="result" key={cite.chunk_id}>
            <summary>
              [{index + 1}] {cite.filename} · v{cite.version_no}
              {cite.historical ? " · 历史版本" : ""}
            </summary>
            <p className="excerpt">{cite.content}</p>
            <Button
              onClick={() =>
                download(
                  "/documents/" + cite.document_id + "/versions/" + cite.version_id + "/file",
                  cite.filename,
                ).catch(notify)
              }
            >
              下载此版本原件
            </Button>
          </details>
        ))}
      </Modal>
      <Drawer
        open={!!inspected}
        title="切片抽检"
        width={640}
        onClose={() => setInspected(undefined)}
      >
        {inspected?.map((item) => (
          <section className="result" key={item.chunk_id}>
            <Space wrap>
              <Button
                size="small"
                onClick={() =>
                  navigator.clipboard
                    .writeText(item.chunk_id)
                    .then(() => toast.success("切片 ID 已复制"))
                    .catch(notify)
                }
              >
                复制切片 ID
              </Button>
              <span>
                {item.section_path}
                {item.page_start ? " · 第 " + item.page_start + " 页" : ""}
              </span>
            </Space>
            <p>{item.content}</p>
          </section>
        ))}
        <Space>
          <Button
            disabled={chunkOffset === 0}
            onClick={() => inspect(inspectionVersion!, Math.max(0, chunkOffset - 30)).catch(notify)}
          >
            上一页
          </Button>
          <span>
            {chunkOffset + 1}–{Math.min(chunkOffset + 30, chunkTotal)} / {chunkTotal}
          </span>
          <Button
            disabled={chunkOffset + 30 >= chunkTotal}
            onClick={() => inspect(inspectionVersion!, chunkOffset + 30).catch(notify)}
          >
            下一页
          </Button>
        </Space>
      </Drawer>
      <Modal
        destroyOnHidden
        footer={null}
        open={!!editing}
        title={editing === "edit" ? "编辑知识库" : "创建知识库"}
        onCancel={() => setEditing(undefined)}
      >
        <Form
          key={editing}
          layout="vertical"
          initialValues={editing === "edit" ? kb : {}}
          onFinish={editLibrary}
        >
          <Form.Item label="名称" name="name" rules={[{ required: true, whitespace: true }]}>
            <Input maxLength={100} />
          </Form.Item>
          <Form.Item label="描述" name="description">
            <Input.TextArea maxLength={2000} />
          </Form.Item>
          <Button type="primary" htmlType="submit">
            保存
          </Button>
        </Form>
      </Modal>
      <Drawer width={580} title={doc?.filename} open={!!doc} onClose={() => setDoc(undefined)}>
        {doc && (
          <>
            <Space wrap>
              <Button loading={generating} onClick={() => void summarize()}>
                总结文档
              </Button>
              {canWrite && (
                <Button type="primary" onClick={() => choose(doc.id)}>
                  上传新版本
                </Button>
              )}
            </Space>
            <Table<Version>
              rowKey="id"
              size="small"
              dataSource={versions}
              pagination={false}
              columns={[
                { title: "版本", render: (_, version) => "v" + version.version_no },
                {
                  title: "状态",
                  render: (_, version) =>
                    version.id === versions.find((item) => item.status === "published")?.id ? (
                      <Tag color="success">当前版本</Tag>
                    ) : (
                      <Tag>{labels[version.status] || version.status}</Tag>
                    ),
                },
                {
                  title: "切片",
                  render: (_, version) =>
                    canWrite && (
                      <Button size="small" onClick={() => inspect(version.id).catch(notify)}>
                        抽检
                      </Button>
                    ),
                },
                {
                  title: "操作",
                  render: (_, version) =>
                    version.status === "published" || canWrite ? (
                      <Button
                        size="small"
                        onClick={() =>
                          download(
                            "/documents/" + doc.id + "/versions/" + version.id + "/file",
                            version.filename || doc.filename,
                          ).catch(notify)
                        }
                      >
                        下载
                      </Button>
                    ) : null,
                },
              ]}
            />
            <Space wrap style={{ marginTop: 12 }}>
              <Select
                mode="multiple"
                maxCount={2}
                placeholder="选择两个已发布版本"
                style={{ minWidth: 240 }}
                value={comparison}
                onChange={setComparison}
                options={versions
                  .filter((item) => item.status === "published")
                  .map((item) => ({ label: "v" + item.version_no, value: item.id }))}
              />
              <Button
                loading={generating}
                disabled={comparison.length !== 2}
                onClick={() => void summarize(true)}
              >
                比较版本
              </Button>
            </Space>
            {canManage && <DocumentRules documentId={doc.id} revision={ruleRevision} />}
            {canManage && (
              <Form
                name="document-user-rule"
                className="config-form"
                layout="vertical"
                onFinish={(value) =>
                  api("/documents/" + doc.id + "/acl", json("PUT", value))
                    .then(() => {
                      setRuleRevision((value) => value + 1);
                      toast.success("已保存文档权限");
                    })
                    .catch(notify)
                }
                initialValues={{ effect: "deny" }}
              >
                <h3>用户访问规则</h3>
                <Form.Item name="user_id" label="用户 ID" rules={[{ required: true }]}>
                  <Input />
                </Form.Item>
                <Form.Item name="effect" label="规则">
                  <Select
                    options={[
                      { label: "禁止访问", value: "deny" },
                      { label: "继承知识库权限", value: "inherit" },
                    ]}
                  />
                </Form.Item>
                <Button htmlType="submit">应用规则</Button>
              </Form>
            )}
            {canManage && (
              <Form
                name="document-subject-rule"
                className="config-form"
                layout="vertical"
                initialValues={{ subject_type: "department", effect: "deny" }}
                onFinish={(value) =>
                  api("/documents/" + doc.id + "/access-rules", json("PUT", value))
                    .then(() => {
                      setRuleRevision((value) => value + 1);
                      toast.success("访问规则已保存");
                    })
                    .catch(notify)
                }
              >
                <h3>部门与角色访问规则</h3>
                <Form.Item name="subject_type" label="主体类型">
                  <Select
                    options={[
                      { value: "department", label: "部门" },
                      { value: "role", label: "角色" },
                      { value: "user", label: "用户" },
                    ]}
                  />
                </Form.Item>
                <Form.Item name="subject_id" label="主体 ID" rules={[{ required: true }]}>
                  <Input />
                </Form.Item>
                <Form.Item name="effect" label="规则">
                  <Select
                    options={[
                      { value: "allow", label: "允许" },
                      { value: "deny", label: "拒绝" },
                      { value: "inherit", label: "继承知识库" },
                    ]}
                  />
                </Form.Item>
                <Button htmlType="submit">保存访问规则</Button>
              </Form>
            )}
            {canManage && (
              <Form
                name="document-classification"
                key={doc.id}
                className="config-form"
                layout="vertical"
                initialValues={{ value: doc.classification || 0 }}
                onFinish={(value) =>
                  api("/documents/" + doc.id + "/classification", json("PUT", value))
                    .then(() => {
                      setDoc({ ...doc, classification: value.value });
                      void loadDocuments();
                      toast.success("文档密级已保存");
                    })
                    .catch(notify)
                }
              >
                <Form.Item name="value" label="文档密级（用户许可等级须达到此值）">
                  <Select
                    options={[0, 1, 2, 3, 4, 5].map((value) => ({ value, label: String(value) }))}
                  />
                </Form.Item>
                <Button htmlType="submit">保存文档密级</Button>
              </Form>
            )}
          </>
        )}
      </Drawer>
      <Drawer title="知识库成员" width={540} open={!!members} onClose={() => setMembers(undefined)}>
        <Table<Member>
          rowKey="user_id"
          dataSource={members}
          size="small"
          pagination={false}
          columns={[
            { title: "用户", dataIndex: "username" },
            {
              title: "权限",
              dataIndex: "permission",
              render: (value) =>
                (({ read: "查看", upload: "上传", manage: "管理" }) as Record<string, string>)[
                  value
                ] || value,
            },
            {
              title: "操作",
              render: (_, row) => (
                <Popconfirm
                  title="撤销该成员的知识库权限？"
                  onConfirm={() =>
                    api(libraryUrl(kbId!) + "/members/" + row.user_id, json("DELETE"))
                      .then(loadMembers)
                      .catch(notify)
                  }
                >
                  <Button size="small">撤销</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
        <Form
          className="config-form"
          layout="vertical"
          initialValues={{ permission: "read" }}
          onFinish={(value) =>
            api(libraryUrl(kbId!) + "/members", json("POST", value))
              .then(loadMembers)
              .catch(notify)
          }
        >
          <Form.Item name="user_id" label="用户 ID" rules={[{ required: true }]}>
            <Input placeholder="在系统管理的账号列表中复制" />
          </Form.Item>
          <Form.Item name="permission" label="权限">
            <Select
              options={[
                { label: "查看", value: "read" },
                { label: "上传", value: "upload" },
                { label: "管理", value: "manage" },
              ]}
            />
          </Form.Item>
          <Button type="primary" htmlType="submit">
            保存成员权限
          </Button>
        </Form>
      </Drawer>
      <Modal title="入库任务详情" open={!!job} onCancel={() => setJob(undefined)} footer={null}>
        {job && (
          <dl className="job-meta">
            <dt>状态</dt>
            <dd>{labels[job.status] || job.status}</dd>
            <dt>阶段</dt>
            <dd>{labels[job.stage] || job.stage}</dd>
            <dt>尝试次数</dt>
            <dd>{job.attempts}</dd>
            {job.error_message && (
              <>
                <dt>错误</dt>
                <dd>{job.error_message}</dd>
              </>
            )}
            <dt>请求 ID</dt>
            <dd>{job.request_id}</dd>
          </dl>
        )}
      </Modal>
    </div>
  );
}

function AdminPanel({ user, config }: { user: User; config: AuthConfig }) {
  const [users, setUsers] = useState<User[]>([]);
  const [logs, setLogs] = useState<Log[]>([]);
  const [creating, setCreating] = useState(false);
  const [toast, holder] = message.useMessage();
  const notify = (err: unknown) => toast.error(failure(err));
  async function loadUsers() {
    if (user.role === "admin") setUsers(await api<User[]>("/admin/users"));
  }
  async function loadLogs(values: Record<string, string> = {}) {
    const params = new URLSearchParams(Object.entries(values).filter(([, value]) => value));
    setLogs(await api<Log[]>("/admin/audit-logs?" + params));
  }
  useEffect(() => {
    Promise.all([loadUsers(), loadLogs()]).catch((err) => toast.error(failure(err)));
  }, [user.role, toast]);
  return (
    <div className="page">
      {holder}
      <header className="page-header">
        <div>
          <h1>系统管理</h1>
          <p>管理企业账号并查看操作记录。</p>
        </div>
        {user.role === "admin" && (
          <Button type="primary" onClick={() => setCreating(true)}>
            创建账号
          </Button>
        )}
      </header>
      {user.role === "admin" && <Governance />}
      {user.role === "admin" && (
        <section className="surface">
          <h2>账号</h2>
          <Table<User>
            rowKey="id"
            dataSource={users}
            scroll={{ x: 570 }}
            pagination={{ pageSize: 10, hideOnSinglePage: true }}
            columns={[
              { title: "用户名", dataIndex: "username" },
              {
                title: "角色",
                dataIndex: "role",
                render: (value) =>
                  (
                    ({ admin: "管理员", employee: "员工", auditor: "审计员" }) as Record<
                      string,
                      string
                    >
                  )[value] || value,
              },
              {
                title: "账号 ID",
                dataIndex: "id",
                render: (value) => (
                  <Button
                    size="small"
                    onClick={() =>
                      navigator.clipboard
                        .writeText(value)
                        .then(() => toast.success("账号 ID 已复制"))
                        .catch(notify)
                    }
                  >
                    复制
                  </Button>
                ),
              },
              {
                title: "状态",
                dataIndex: "active",
                render: (value) => (
                  <Tag color={value ? "success" : "default"}>{value ? "已启用" : "已禁用"}</Tag>
                ),
              },
              {
                title: "操作",
                render: (_, row) => (
                  <Button
                    disabled={row.id === user.id}
                    size="small"
                    onClick={() =>
                      api("/admin/users/" + row.id, json("PATCH", { active: !row.active }))
                        .then(() => Promise.all([loadUsers(), loadLogs()]))
                        .catch(notify)
                    }
                  >
                    {row.active ? "禁用" : "启用"}
                  </Button>
                ),
              },
            ]}
          />
        </section>
      )}
      <section className="surface">
        <h2>审计日志</h2>
        <Form
          layout="inline"
          className="audit-form"
          onFinish={(values) => loadLogs(values).catch(notify)}
        >
          <Form.Item name="actor_id">
            <Input placeholder="操作者 ID" />
          </Form.Item>
          <Form.Item name="resource_id">
            <Input placeholder="资源 ID" />
          </Form.Item>
          <Form.Item name="since">
            <Input type="date" aria-label="起始日期" />
          </Form.Item>
          <Form.Item name="until">
            <Input type="date" aria-label="结束日期" />
          </Form.Item>
          <Button htmlType="submit">筛选</Button>
        </Form>
        <Table<Log>
          rowKey="id"
          dataSource={logs}
          scroll={{ x: 710 }}
          pagination={{ pageSize: 10 }}
          columns={[
            { title: "时间", dataIndex: "created_at", render: timed },
            { title: "操作者", dataIndex: "username" },
            { title: "操作", dataIndex: "action" },
            { title: "资源", dataIndex: "resource_id", ellipsis: true },
          ]}
        />
      </section>
      <Modal
        open={creating}
        destroyOnHidden
        title="创建账号"
        footer={null}
        onCancel={() => setCreating(false)}
      >
        <Form
          layout="vertical"
          initialValues={{ role: "employee" }}
          onFinish={(values) =>
            api("/admin/users", json("POST", values))
              .then(async () => {
                setCreating(false);
                await Promise.all([loadUsers(), loadLogs()]);
              })
              .catch(notify)
          }
        >
          <Form.Item name="username" label="用户名" rules={[{ required: true }]}>
            <Input maxLength={100} />
          </Form.Item>
          {config.mode === "oidc" ? (
            <Form.Item name="oidc_subject" label="OIDC subject" rules={[{ required: true }]}>
              <Input />
            </Form.Item>
          ) : (
            <Form.Item name="password" label="初始密码" rules={[{ required: true, min: 12 }]}>
              <Input.Password maxLength={128} autoComplete="new-password" />
            </Form.Item>
          )}
          <Form.Item name="role" label="角色">
            <Select
              options={[
                { value: "employee", label: "员工" },
                { value: "admin", label: "管理员" },
                { value: "auditor", label: "审计员" },
              ]}
            />
          </Form.Item>
          <Button type="primary" htmlType="submit">
            创建
          </Button>
        </Form>
      </Modal>
    </div>
  );
}

function Workspace({
  user,
  config,
  onLogout,
}: {
  user: User;
  config: AuthConfig;
  onLogout: () => void;
}) {
  const [view, setView] = useState<View>("chat");
  const [libraries, setLibraries] = useState<KB[]>([]);
  const [conversations, setConversations] = useState<Conversation[]>([]);
  const [active, setActive] = useState<string>();
  const [renaming, setRenaming] = useState<Conversation>();
  const [chatKey, setChatKey] = useState(0);
  const [managingHistory, setManagingHistory] = useState(false);
  const [selectedConversations, setSelectedConversations] = useState<Set<string>>(new Set());
  const [deletingConversations, setDeletingConversations] = useState(false);
  const [toast, holder] = message.useMessage();
  const display = { chat: "员工工作台", library: "知识库", admin: "系统管理" };
  const notify = (err: unknown) => toast.error(failure(err));
  const refreshLibraries = () => api<KB[]>("/knowledge-bases").then(setLibraries).catch(notify);
  const refreshConversations = () =>
    api<Conversation[]>("/conversations").then(setConversations).catch(notify);
  useEffect(() => {
    void refreshLibraries();
    void refreshConversations();
  }, []);
  useEffect(() => {
    const visible = new Set(conversations.map((item) => item.id));
    setSelectedConversations((previous) => new Set([...previous].filter((id) => visible.has(id))));
  }, [conversations]);
  const selectedCount = conversations.filter((item) => selectedConversations.has(item.id)).length;
  const allSelected = conversations.length > 0 && selectedCount === conversations.length;
  const selectConversation = (id: string) => {
    setSelectedConversations((previous) => {
      const next = new Set(previous);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };
  async function deleteSelectedConversations() {
    const ids = conversations
      .filter((item) => selectedConversations.has(item.id))
      .map((item) => item.id);
    if (!ids.length || deletingConversations) return;
    setDeletingConversations(true);
    try {
      const { deleted, failed } = await deleteConversationBatch(ids, (id) =>
        api("/conversations/" + id, json("DELETE")),
      );
      setConversations((previous) => previous.filter((item) => !deleted.has(item.id)));
      setSelectedConversations(failed);
      if (active && deleted.has(active)) {
        setActive(undefined);
        setChatKey((value) => value + 1);
      }
      if (renaming && deleted.has(renaming.id)) setRenaming(undefined);
      if (deleted.size === ids.length) {
        setManagingHistory(false);
        toast.success(`已删除${deleted.size}个会话`);
      } else {
        toast.warning(
          `已删除${deleted.size}个会话，${ids.length - deleted.size}个删除失败，请重试`,
        );
      }
      await refreshConversations();
    } catch (error) {
      notify(error);
    } finally {
      setDeletingConversations(false);
    }
  }
  const start = () => {
    setView("chat");
    setActive(undefined);
    setChatKey((value) => value + 1);
  };
  const showConversation = (id: string) => {
    setView("chat");
    setActive(id);
  };
  const tabs: View[] =
    user.role === "employee" ? ["chat", "library"] : ["chat", "library", "admin"];
  const current = conversations.find((item) => item.id === active);
  async function logout() {
    try {
      await api("/auth/logout", json("POST"));
      onLogout();
      if (config.mode === "oidc" && config.issuer && config.client_id) {
        const params = new URLSearchParams({
          client_id: config.client_id,
          post_logout_redirect_uri: location.origin + "/",
        });
        location.assign(config.issuer + "/protocol/openid-connect/logout?" + params);
      }
    } catch (err) {
      notify(err);
    }
  }
  return (
    <div className="workspace">
      {holder}
      <aside className="sidebar">
        <Brand />
        <nav aria-label="主导航">
          {tabs.map((tab) => (
            <button
              key={tab}
              className={view === tab ? "active" : ""}
              onClick={() => {
                setView(tab);
                if (tab === "chat" || tab === "library") void refreshLibraries();
              }}
            >
              <Icon name={tab} />
              {display[tab]}
            </button>
          ))}
        </nav>
        <div className="history">
          <div className="history-controls">
            <button className="new-chat" onClick={start} disabled={deletingConversations}>
              <Icon name="plus" size={17} />
              新建对话
            </button>
            <div className="history-heading">
              <span className="group-label">最近对话</span>
              {conversations.length > 0 && (
                <button
                  className="history-manage"
                  disabled={deletingConversations}
                  onClick={() => {
                    setManagingHistory(!managingHistory);
                    setSelectedConversations(new Set());
                  }}
                >
                  {managingHistory ? "取消" : "批量管理"}
                </button>
              )}
            </div>
            {managingHistory && (
              <div className="history-batch">
                <div className="history-selection">
                  <label>
                    <input
                      type="checkbox"
                      aria-label="全选当前会话列表"
                      checked={allSelected}
                      ref={(node) => {
                        if (node) node.indeterminate = selectedCount > 0 && !allSelected;
                      }}
                      disabled={deletingConversations || conversations.length === 0}
                      onChange={(event) =>
                        setSelectedConversations(
                          event.target.checked
                            ? new Set(conversations.map((item) => item.id))
                            : new Set(),
                        )
                      }
                    />
                    全选当前列表
                  </label>
                  <span aria-live="polite">
                    {selectedCount}/{conversations.length}
                  </span>
                </div>
                <Popconfirm
                  title={`删除选中的${selectedCount}个会话？`}
                  description="会话内容及反馈将一并删除，删除后无法恢复。"
                  okText="确认删除"
                  cancelText="取消"
                  okButtonProps={{ danger: true }}
                  disabled={selectedCount === 0 || deletingConversations}
                  onConfirm={deleteSelectedConversations}
                >
                  <button
                    className="history-delete"
                    disabled={selectedCount === 0 || deletingConversations}
                  >
                    {deletingConversations ? "正在删除…" : `删除所选（${selectedCount}）`}
                  </button>
                </Popconfirm>
              </div>
            )}
          </div>
          {!conversations.length && <p>暂无对话</p>}
          {conversations.map((item) =>
            managingHistory ? (
              <label
                key={item.id}
                className={`conversation-choice${selectedConversations.has(item.id) ? " checked" : ""}`}
                title={item.title}
              >
                <input
                  type="checkbox"
                  aria-label={`选择会话：${item.title}`}
                  checked={selectedConversations.has(item.id)}
                  disabled={deletingConversations}
                  onChange={() => selectConversation(item.id)}
                />
                <span>{item.title}</span>
              </label>
            ) : (
              <button
                key={item.id}
                title={item.title}
                className={`conversation-link${active === item.id && view === "chat" ? " selected" : ""}`}
                onClick={() => showConversation(item.id)}
              >
                {item.title}
              </button>
            ),
          )}
        </div>
        <div className="profile">
          <span className="avatar">{[...user.username][0]?.toUpperCase()}</span>
          <div>
            <strong>{user.username}</strong>
            <small>{{ admin: "管理员", employee: "员工", auditor: "审计员" }[user.role]}</small>
          </div>
          <button aria-label="退出登录" title="退出登录" onClick={() => void logout()}>
            <Icon name="logout" size={17} />
          </button>
        </div>
      </aside>
      <main className="main">
        <header className="topbar">
          <span>{display[view]}</span>
          {view === "chat" && current && (
            <Space>
              <Button type="text" size="small" onClick={() => setRenaming(current)}>
                重命名
              </Button>
              <Popconfirm
                title="删除此对话及其反馈？"
                onConfirm={() =>
                  api("/conversations/" + current.id, json("DELETE"))
                    .then(() => {
                      start();
                      void refreshConversations();
                    })
                    .catch(notify)
                }
              >
                <Button type="text" size="small">
                  删除
                </Button>
              </Popconfirm>
            </Space>
          )}
        </header>
        {view === "chat" && (
          <ChatPanel
            key={chatKey}
            libraries={libraries}
            active={active}
            onConversation={(id) => {
              setActive(id);
              void refreshConversations();
            }}
          />
        )}
        {view === "library" && (
          <LibraryPanel libraries={libraries} refresh={refreshLibraries} user={user} />
        )}
        {view === "admin" && <AdminPanel user={user} config={config} />}
      </main>
      <Modal
        destroyOnHidden
        open={!!renaming}
        title="重命名对话"
        footer={null}
        onCancel={() => setRenaming(undefined)}
      >
        <Form
          layout="vertical"
          initialValues={{ title: renaming?.title }}
          onFinish={(value) =>
            api("/conversations/" + renaming!.id, json("PATCH", value))
              .then(() => {
                setRenaming(undefined);
                void refreshConversations();
              })
              .catch(notify)
          }
        >
          <Form.Item name="title" label="对话标题" rules={[{ required: true, whitespace: true }]}>
            <Input maxLength={120} />
          </Form.Item>
          <Button htmlType="submit" type="primary">
            保存
          </Button>
        </Form>
      </Modal>
    </div>
  );
}

function App() {
  const [identity, setIdentity] = useState<{ user: User; config: AuthConfig }>();
  const identityChange = useRef((user: User, config: AuthConfig) => setIdentity({ user, config }));
  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        token: {
          colorPrimary: "#215c66",
          borderRadius: 9,
          fontFamily: 'Inter, "Microsoft YaHei UI", "PingFang SC", sans-serif',
        },
      }}
    >
      {identity ? (
        <Workspace
          {...identity}
          onLogout={() => {
            setToken("");
            setIdentity(undefined);
          }}
        />
      ) : (
        <LoginScreen onLogin={identityChange.current} />
      )}
    </ConfigProvider>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
