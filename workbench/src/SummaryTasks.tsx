import { useEffect, useRef, useState } from "react";
import { Button, Space, Tag, message } from "antd";
import { api, json } from "./api";
type Run = { id: string; question: string; state: string; progress: string; message_id: string };
const states: Record<string, string> = {
  queued: "排队中",
  running: "执行中",
  cancelled: "已取消",
  completed: "已完成",
  failed: "失败",
};
export function SummaryTasks({
  conversation,
  onComplete,
}: {
  conversation?: string;
  onComplete: () => void;
}) {
  const [rows, setRows] = useState<Run[]>([]);
  const [toast, holder] = message.useMessage();
  const previous = useRef<Record<string, string>>({});
  const callback = useRef(onComplete);
  callback.current = onComplete;
  async function refresh() {
    if (!conversation) return;
    const data = await api<Run[]>(`/summary-runs?conversation_id=${conversation}`);
    if (
      data.some(
        (r) => r.state === "completed" && ["queued", "running"].includes(previous.current[r.id]),
      )
    ) {
      callback.current();
    }
    previous.current = Object.fromEntries(data.map((r) => [r.id, r.state]));
    setRows(data);
  }
  useEffect(() => {
    setRows([]);
    previous.current = {};
    if (!conversation) return;
    void refresh().catch(() => {});
    const timer = setInterval(() => void refresh().catch(() => {}), 3000);
    return () => clearInterval(timer);
  }, [conversation]);
  if (!rows.length) return null;
  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : String(e));
  return (
    <details className="summary-tasks">
      <summary>全文总结任务（{rows.length}）</summary>
      {holder}
      <p>离开页面不会丢失任务。取消后可恢复；服务重启后自动接续已完成批次。</p>
      {rows.slice(0, 10).map((r) => (
        <div key={r.id}>
          <Space wrap>
            <Tag>{states[r.state] || r.state}</Tag>
            <span>{r.question}</span>
            {["queued", "running"].includes(r.state) && (
              <Button
                size="small"
                onClick={() =>
                  api(`/agent-runs/${r.id}/cancel`, json("POST")).then(refresh).catch(fail)
                }
              >
                取消总结
              </Button>
            )}
            {["cancelled", "failed"].includes(r.state) && (
              <Button
                size="small"
                onClick={() =>
                  api(`/summary-runs/${r.id}/resume`, json("POST")).then(refresh).catch(fail)
                }
              >
                恢复总结
              </Button>
            )}
          </Space>
          <p>{r.progress}</p>
        </div>
      ))}
    </details>
  );
}
