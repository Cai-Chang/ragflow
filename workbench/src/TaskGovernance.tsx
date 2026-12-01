import { useEffect, useState } from "react";
import { Alert, Button, Popconfirm, Select, Space, Table, Tag, message } from "antd";
import { OperationsPanel } from "./OperationsPanel";
import { api, json } from "./api";

type Task = {
  id: string;
  document_id: string;
  version_id: string;
  kind: string;
  state: string;
  attempts: number;
  last_error: string;
  available_at: string;
};
type Trash = {
  id: string;
  filename: string;
  deleted_at?: string;
  purged: boolean;
  purge_started: boolean;
};
const states: Record<string, string> = {
  pending: "待执行",
  running: "执行中",
  waiting: "等待入库完成",
  retry: "等待重试",
  dead: "需人工处理",
  succeeded: "已完成",
  cancelled: "已取消",
};

export function TaskGovernance() {
  const [toast, holder] = message.useMessage();
  const [tasks, setTasks] = useState<Task[]>([]);
  const [trash, setTrash] = useState<Trash[]>([]);
  const [state, setState] = useState<string>();
  const [page, setPage] = useState(1);
  const [trashPage, setTrashPage] = useState(1);
  const [total, setTotal] = useState(0);
  const [trashTotal, setTrashTotal] = useState(0);
  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : String(e));
  async function refresh() {
    const [jobs, deleted] = await Promise.all([
      api<{ items: Task[]; total: number }>(
        `/admin/tasks?limit=20&offset=${(page - 1) * 20}${state ? "&state=" + state : ""}`,
      ),
      api<{ items: Trash[]; total: number }>(
        `/admin/trash?limit=10&offset=${(trashPage - 1) * 10}`,
      ),
    ]);
    setTasks(jobs.items);
    setTotal(jobs.total);
    setTrash(deleted.items);
    setTrashTotal(deleted.total);
  }
  useEffect(() => {
    void refresh().catch(fail);
    const tick = setInterval(() => void refresh().catch(fail), 5000);
    return () => clearInterval(tick);
  }, [page, trashPage, state]);
  async function action(path: string) {
    await api(path, json("POST"));
    toast.success("操作已提交");
    await refresh();
  }
  return (
    <section>
      {holder}
      <Alert
        type="info"
        showIcon
        message="删除后立即撤销检索、下载和历史引用访问。保留期内可恢复；开始清理后不可恢复。清理与入库任务持久化保存，失败自动退避重试，也可手动重试。"
      />
      <OperationsPanel />
      <h3>文档回收站</h3>
      <Table
        rowKey="id"
        size="small"
        dataSource={trash}
        pagination={{ current: trashPage, pageSize: 10, total: trashTotal, onChange: setTrashPage }}
        columns={[
          { title: "文档", dataIndex: "filename" },
          {
            title: "删除时间",
            render: (_, row: Trash) =>
              row.deleted_at ? new Date(row.deleted_at).toLocaleString() : "历史记录",
          },
          {
            title: "状态",
            render: (_, row: Trash) => (
              <Tag color={row.purged ? "default" : "orange"}>
                {row.purged ? "已清理" : row.purge_started ? "清理中 / 等待补偿" : "保留期内"}
              </Tag>
            ),
          },
          {
            title: "操作",
            render: (_, row: Trash) => (
              <Space>
                <Button
                  size="small"
                  disabled={row.purged || row.purge_started}
                  onClick={() => action(`/admin/trash/${row.id}/restore`).catch(fail)}
                >
                  恢复
                </Button>
                <Popconfirm
                  title="立即清理原件、向量及摘要缓存？"
                  description="此操作执行后无法恢复。"
                  okText="确认清理"
                  cancelText="取消"
                  onConfirm={() => action(`/admin/trash/${row.id}/purge`).catch(fail)}
                >
                  <Button size="small" danger disabled={row.purged}>
                    立即清理
                  </Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />
      <h3>入库与清理任务</h3>
      <Space style={{ marginBottom: 12 }}>
        <Select
          allowClear
          placeholder="全部任务状态"
          style={{ width: 180 }}
          value={state}
          options={Object.entries(states).map(([value, label]) => ({ value, label }))}
          onChange={(value) => {
            setPage(1);
            setState(value);
          }}
        />
        <Button onClick={() => refresh().catch(fail)}>刷新任务</Button>
      </Space>
      <Table
        rowKey="id"
        size="small"
        dataSource={tasks}
        pagination={{ current: page, pageSize: 20, total, onChange: setPage }}
        columns={[
          {
            title: "类型",
            render: (_, row: Task) =>
              row.kind === "purge"
                ? "文档清理"
                : row.kind === "orphan"
                  ? "孤儿清理"
                  : row.kind === "summary"
                    ? "全文总结"
                    : row.kind === "evaluation"
                      ? "评估运行"
                      : "文档入库",
          },
          { title: "文档ID", dataIndex: "document_id", ellipsis: true },
          { title: "版本ID", dataIndex: "version_id", ellipsis: true },
          {
            title: "状态",
            render: (_, row: Task) => (
              <Tag
                color={row.state === "dead" ? "red" : row.state === "succeeded" ? "green" : "blue"}
              >
                {states[row.state] || row.state}
              </Tag>
            ),
          },
          { title: "失败次数", dataIndex: "attempts" },
          {
            title: "下次执行",
            render: (_, row: Task) => new Date(row.available_at).toLocaleString(),
          },
          { title: "错误", dataIndex: "last_error", ellipsis: true },
          {
            title: "操作",
            render: (_, row: Task) => (
              <Button
                size="small"
                disabled={!["retry", "dead", "waiting"].includes(row.state)}
                onClick={() => action(`/admin/tasks/${row.id}/retry`).catch(fail)}
              >
                重试
              </Button>
            ),
          },
        ]}
      />
    </section>
  );
}
