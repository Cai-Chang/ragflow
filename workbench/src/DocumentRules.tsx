import { useEffect, useState } from "react";
import { Button, Space, Table, message } from "antd";
import { api, json } from "./api";

type Rule = { subject_type: string; subject_id: string; effect: string };

export function DocumentRules({ documentId, revision }: { documentId: string; revision: number }) {
  const [rules, setRules] = useState<Rule[]>([]);
  const [toast, holder] = message.useMessage();
  const fail = (error: unknown) =>
    toast.error(error instanceof Error ? error.message : String(error));
  const path = "/documents/" + documentId + "/access-rules";
  async function refresh() {
    setRules(await api<Rule[]>(path));
  }
  useEffect(() => {
    let current = true;
    setRules([]);
    api<Rule[]>(path)
      .then((value) => {
        if (current) setRules(value);
      })
      .catch((error) => {
        if (current) fail(error);
      });
    return () => {
      current = false;
    };
  }, [path, revision]);
  async function inherit(rule: Rule) {
    await api(path, json("PUT", { ...rule, effect: "inherit" }));
    await refresh();
    toast.success("已恢复继承知识库权限");
  }
  return (
    <section className="config-form">
      {holder}
      <Space>
        <h3>已配置访问规则</h3>
        <Button size="small" onClick={() => refresh().catch(fail)}>
          刷新规则
        </Button>
      </Space>
      <Table<Rule>
        size="small"
        rowKey={(row) => row.subject_type + row.subject_id}
        dataSource={rules}
        pagination={false}
        columns={[
          {
            title: "主体类型",
            dataIndex: "subject_type",
            render: (value) =>
              (({ department: "部门", role: "角色", user: "用户" }) as Record<string, string>)[
                value
              ],
          },
          { title: "主体 ID", dataIndex: "subject_id", ellipsis: true },
          {
            title: "规则",
            dataIndex: "effect",
            render: (value) => (value === "deny" ? "拒绝" : "允许"),
          },
          {
            title: "操作",
            render: (_, row) => (
              <Button size="small" onClick={() => inherit(row).catch(fail)}>
                恢复继承
              </Button>
            ),
          },
        ]}
      />
    </section>
  );
}
