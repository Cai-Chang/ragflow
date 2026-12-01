import { useEffect, useState } from "react";
import { Alert, Button, Checkbox, Space, Table, Tag, message } from "antd";
import { api, json } from "./api";

type TaskAlert = {
  id: string;
  task_id: string;
  reason: string;
  severity: string;
  state: string;
  acknowledged: boolean;
  updated_at: string;
};
type Upload = {
  id: string;
  library_id: string;
  filename: string;
  state: string;
  lease_until: string;
};
const reasons: Record<string, string> = {
  retry_exhausted: "重试耗尽",
  repeated_failure: "连续失败",
  lease_expired: "执行租约过期",
  queue_stalled: "队列滞留",
};
export function OperationsPanel() {
  const [toast, holder] = message.useMessage();
  const [alerts, setAlerts] = useState<TaskAlert[]>([]);
  const [uploads, setUploads] = useState<Upload[]>([]);
  const [history, setHistory] = useState(false);
  const [page, setPage] = useState(1);
  const [total, setTotal] = useState(0);
  const [uploadPage, setUploadPage] = useState(1);
  const [uploadTotal, setUploadTotal] = useState(0);
  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : String(e));
  async function refresh() {
    const [a, u] = await Promise.all([
      api<{ items: TaskAlert[]; total: number }>(
        `/admin/task-alerts?history=${history ? 1 : 0}&limit=10&offset=${(page - 1) * 10}`,
      ),
      api<{ items: Upload[]; total: number }>(
        `/admin/orphan-scans?limit=10&offset=${(uploadPage - 1) * 10}`,
      ),
    ]);
    setAlerts(a.items);
    setTotal(a.total);
    setUploads(u.items);
    setUploadTotal(u.total);
  }
  useEffect(() => {
    void refresh().catch(fail);
    const timer = setInterval(() => void refresh().catch(fail), 5000);
    return () => clearInterval(timer);
  }, [history, page, uploadPage]);
  return (
    <section>
      {holder}
      <h3>任务告警</h3>
      <Space>
        <Checkbox
          checked={history}
          onChange={(e) => {
            setHistory(e.target.checked);
            setPage(1);
          }}
        >
          包括已恢复告警
        </Checkbox>
        <Button onClick={() => refresh().catch(fail)}>刷新告警</Button>
      </Space>
      <Table
        rowKey="id"
        size="small"
        dataSource={alerts}
        scroll={{ x: 700 }}
        pagination={{ current: page, pageSize: 10, total, onChange: setPage }}
        columns={[
          { title: "任务ID", dataIndex: "task_id" },
          { title: "原因", render: (_, r: TaskAlert) => reasons[r.reason] || r.reason },
          {
            title: "级别",
            render: (_, r: TaskAlert) => (
              <Tag color={r.severity === "critical" ? "red" : "orange"}>
                {r.severity === "critical" ? "严重" : "警告"}
              </Tag>
            ),
          },
          {
            title: "状态",
            render: (_, r: TaskAlert) =>
              r.state === "resolved" ? "已恢复" : r.acknowledged ? "已确认，尚未恢复" : "待处理",
          },
          {
            title: "操作",
            render: (_, r: TaskAlert) => (
              <Button
                disabled={r.acknowledged || r.state === "resolved"}
                onClick={() =>
                  api(`/admin/task-alerts/${r.id}/ack`, json("POST")).then(refresh).catch(fail)
                }
              >
                确认告警
              </Button>
            ),
          },
        ]}
      />
      <h3>上传记录与孤儿扫描</h3>
      <Alert
        type="info"
        showIcon
        message="先记录上传操作及独占对象前缀。上传中断超过1小时后自动扫描；仅清理本系统有明确归属且没有版本/共享引用的残留，不删除旧版无标记对象。"
      />
      <Button
        style={{ margin: "12px 0" }}
        onClick={() =>
          api("/admin/orphan-scans", json("POST"))
            .then(refresh)
            .then(() => toast.success("扫描已提交，清理进度见任务列表"))
            .catch(fail)
        }
      >
        扫描过期上传
      </Button>
      <Table
        rowKey="id"
        size="small"
        dataSource={uploads}
        scroll={{ x: 650 }}
        pagination={{
          current: uploadPage,
          pageSize: 10,
          total: uploadTotal,
          onChange: setUploadPage,
        }}
        columns={[
          { title: "文档", dataIndex: "filename" },
          {
            title: "上传状态",
            render: (_, r: Upload) =>
              (
                ({
                  uploading: "上传中",
                  committed: "已关联版本",
                  failed: "上传失败",
                  cleaning: "清理中",
                  cleaned: "已清理",
                }) as Record<string, string>
              )[r.state] || r.state,
          },
          { title: "保护截止", render: (_, r: Upload) => new Date(r.lease_until).toLocaleString() },
          { title: "操作ID", dataIndex: "id", ellipsis: true },
        ]}
      />
    </section>
  );
}
