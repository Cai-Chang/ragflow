import { useEffect, useState } from "react";
import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  message,
} from "antd";
import { api, json } from "./api";

type Choice = {
  id: string;
  name: string;
  type: number;
  provider: string;
  instance: string;
  instance_id: string;
  base_url: string;
  key_configured: boolean;
};
type Configuration = {
  revision: number;
  chat_model: string;
  embedding_model: string;
  rerank_model: string;
  top_k: number;
  similarity: number;
  vector_weight: number;
  candidates: number;
  embedding_threshold: number;
  setfit_threshold: number;
  intent_margin: number;
  llm_threshold: number;
  semantic_validation: boolean;
  summary_batch_chars: number;
  retention_days: number;
};
type Data = { configuration: Configuration; models: Choice[]; defaults: Record<string, string> };

export function ModelConfiguration() {
  const [toast, holder] = message.useMessage();
  const [data, setData] = useState<Data>();
  const [editing, setEditing] = useState<Choice | "new">();
  const [busy, setBusy] = useState(false);
  const [form] = Form.useForm();
  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : String(e));
  async function refresh() {
    const result = await api<Data>("/admin/configuration");
    setData(result);
    form.setFieldsValue(result.configuration);
  }
  useEffect(() => {
    void refresh().catch(fail);
  }, []);
  const options = (kind: number) => [
    {
      value: "",
      label:
        kind === 16
          ? "不使用专用重排模型"
          : `使用RAGFlow默认模型（${data?.defaults[kind === 1 ? "chat" : "embedding"] || "默认"}）`,
    },
    ...(data?.models || [])
      .filter((m) => (m.type & kind) !== 0)
      .map((m) => ({ value: m.id, label: `${m.name} · ${m.instance} · ${m.provider}` })),
  ];
  async function save(value: Configuration) {
    setBusy(true);
    try {
      await api(
        "/admin/configuration",
        json("PUT", { ...value, revision: data?.configuration.revision }),
      );
      toast.success("配置已保存，新请求立即生效");
      await refresh();
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  }
  return (
    <section>
      {holder}
      <Alert
        type="info"
        showIcon
        message="对话、检索和路由参数对新请求生效。向量模型仅影响新建知识库，已有知识库继续使用原模型，避免向量空间不一致。API Key只写入服务端，不会回显。"
      />
      <Form form={form} layout="vertical" onFinish={save} style={{ maxWidth: 750, marginTop: 18 }}>
        <Form.Item name="chat_model" label="对话及证据核验模型">
          <Select options={options(1)} />
        </Form.Item>
        <Form.Item name="embedding_model" label="新建知识库默认向量模型">
          <Select options={options(2)} />
        </Form.Item>
        <Form.Item name="rerank_model" label="检索重排模型">
          <Select options={options(16)} />
        </Form.Item>
        <Space wrap align="start">
          <Form.Item name="top_k" label="返回切片 Top-K" rules={[{ required: true }]}>
            <InputNumber min={1} max={50} />
          </Form.Item>
          <Form.Item name="candidates" label="候选切片数" rules={[{ required: true }]}>
            <InputNumber min={1} max={200} />
          </Form.Item>
          <Form.Item name="similarity" label="相似度门槛" rules={[{ required: true }]}>
            <InputNumber min={0} max={1} step={0.05} />
          </Form.Item>
          <Form.Item name="vector_weight" label="向量检索权重" rules={[{ required: true }]}>
            <InputNumber min={0} max={1} step={0.05} />
          </Form.Item>
        </Space>
        <Space wrap align="start">
          {[
            ["embedding_threshold", "语义路由门槛"],
            ["setfit_threshold", "SetFit门槛"],
            ["intent_margin", "候选最小间隔"],
            ["llm_threshold", "LLM路由门槛"],
          ].map(([name, label]) => (
            <Form.Item key={name} name={name} label={label} rules={[{ required: true }]}>
              <InputNumber min={0} max={1} step={0.05} />
            </Form.Item>
          ))}
        </Space>
        <Space wrap align="start">
          <Form.Item
            name="summary_batch_chars"
            label="全文总结每批字符上限"
            rules={[{ required: true }]}
          >
            <InputNumber min={1000} max={12000} step={1000} />
          </Form.Item>
          <Form.Item
            name="retention_days"
            label="删除文档保留天数（0为立即清理）"
            rules={[{ required: true }]}
          >
            <InputNumber min={0} max={365} />
          </Form.Item>
        </Space>
        <Form.Item
          name="semantic_validation"
          label="生成后逐项进行证据语义复核"
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
        <Space>
          <Button type="primary" htmlType="submit" loading={busy}>
            保存模型与检索配置
          </Button>
          <Button onClick={() => refresh().catch(fail)}>重新加载</Button>
        </Space>
      </Form>
      <h3>模型连接</h3>
      <Button onClick={() => setEditing("new")}>新增模型连接</Button>
      <Table
        rowKey="id"
        size="small"
        dataSource={(data?.models || []).filter((m) => m.type & (1 | 2 | 16))}
        style={{ marginTop: 12 }}
        columns={[
          { title: "模型", dataIndex: "name" },
          { title: "服务商", dataIndex: "provider" },
          { title: "实例", dataIndex: "instance" },
          { title: "地址", dataIndex: "base_url", ellipsis: true },
          {
            title: "凭据",
            render: (_, row: Choice) => (row.key_configured ? "已配置（不回显）" : "未配置"),
          },
          {
            title: "操作",
            render: (_, row: Choice) => (
              <Space>
                <Button size="small" onClick={() => setEditing(row)}>
                  修改连接
                </Button>
                <Button
                  size="small"
                  onClick={() =>
                    api<{ duration_ms: number }>(
                      "/admin/model-test",
                      json("POST", {
                        id: row.id,
                        type: row.type & 1 ? "chat" : row.type & 2 ? "embedding" : "rerank",
                      }),
                    )
                      .then((r) => toast.success(`连接成功，用时${r.duration_ms}ms`))
                      .catch(fail)
                  }
                >
                  测试连接
                </Button>
              </Space>
            ),
          },
        ]}
      />
      <Modal
        title={editing === "new" ? "新增模型连接" : "修改模型连接"}
        open={!!editing}
        onCancel={() => setEditing(undefined)}
        footer={null}
        destroyOnHidden
      >
        <Form
          key={editing === "new" ? "new" : editing?.id}
          layout="vertical"
          initialValues={
            editing === "new"
              ? { provider: "OpenAI-API-Compatible", type: "chat", max_tokens: 8192 }
              : { ...editing, api_key: "" }
          }
          onFinish={async (value) => {
            try {
              await api(
                editing === "new"
                  ? "/admin/model-connections"
                  : `/admin/model-connections/${editing?.instance_id}`,
                json(editing === "new" ? "POST" : "PATCH", value),
              );
              setEditing(undefined);
              toast.success("模型连接已保存");
              await refresh();
            } catch (e) {
              fail(e);
            }
          }}
        >
          <Form.Item name="provider" label="服务商" rules={[{ required: true }]}>
            <Select
              disabled={editing !== "new"}
              options={["DeepSeek", "OpenAI-API-Compatible", "Ollama"].map((value) => ({
                value,
                label: value,
              }))}
            />
          </Form.Item>
          <Form.Item name="instance" label="连接实例名" rules={[{ required: true }]}>
            <Input maxLength={100} />
          </Form.Item>
          <Form.Item name="base_url" label="Base URL" rules={[{ required: true }]}>
            <Input placeholder="http://model-service:8000/v1" />
          </Form.Item>
          <Form.Item name="api_key" label="API Key（修改时留空保留原凭据）">
            <Input.Password autoComplete="new-password" />
          </Form.Item>
          {editing === "new" && (
            <>
              <Form.Item name="name" label="模型名称" rules={[{ required: true }]}>
                <Input maxLength={128} />
              </Form.Item>
              <Form.Item name="type" label="模型类型">
                <Select
                  options={[
                    { value: "chat", label: "对话" },
                    { value: "embedding", label: "向量" },
                    { value: "rerank", label: "重排" },
                  ]}
                />
              </Form.Item>
              <Form.Item name="max_tokens" label="模型上下文长度">
                <InputNumber min={512} max={262144} />
              </Form.Item>
            </>
          )}
          <Button type="primary" htmlType="submit">
            保存连接
          </Button>
        </Form>
      </Modal>
    </section>
  );
}
