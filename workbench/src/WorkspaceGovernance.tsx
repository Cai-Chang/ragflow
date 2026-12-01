import { useEffect, useState } from "react";
import { Button, Form, Input, InputNumber, Select, Space, Table, Tabs, message } from "antd";
import { api, json } from "./api";
import { IntentReview } from "./IntentReview";
import { TaskGovernance } from "./TaskGovernance";
import { ModelConfiguration } from "./ModelConfiguration";
import { EvaluationManagement } from "./EvaluationManagement";

type Entity = {
  id: string;
  name: string;
  username?: string;
  parent_id?: string;
  department_id?: string;
  clearance?: number;
};
type Grant = { kb_id: string; subject_type: string; subject_id: string; permission: string };
type Status = { model: { enabled: boolean; name: string }; embedding: string; backend: string };

export function Governance() {
  const [toast, holder] = message.useMessage();
  const [departments, setDepartments] = useState<Entity[]>([]);
  const [roles, setRoles] = useState<Entity[]>([]);
  const [users, setUsers] = useState<Entity[]>([]);
  const [libraries, setLibraries] = useState<Entity[]>([]);
  const [status, setStatus] = useState<Status>();
  const [library, setLibrary] = useState<string>();
  const [grants, setGrants] = useState<Grant[]>([]);
  const [editing, setEditing] = useState<Entity>();
  const [subjectType, setSubjectType] = useState("department");
  const [grantForm] = Form.useForm();
  const fail = (error: unknown) =>
    toast.error(error instanceof Error ? error.message : String(error));
  const options = (items: Entity[]) =>
    items.map((item) => ({ label: item.username || item.name, value: item.id }));
  async function refresh() {
    const [d, r, u, k, s] = await Promise.all([
      api<Entity[]>("/admin/departments"),
      api<Entity[]>("/admin/roles"),
      api<Entity[]>("/admin/users"),
      api<Entity[]>("/knowledge-bases"),
      api<Status>("/admin/status"),
    ]);
    setDepartments(d);
    setRoles(r);
    setUsers(u);
    setLibraries(k);
    setStatus(s);
  }
  async function loadGrants(id: string) {
    setGrants(await api<Grant[]>("/knowledge-bases/" + id + "/grants"));
  }
  useEffect(() => {
    void refresh().catch(fail);
  }, []);
  useEffect(() => {
    setGrants([]);
    if (library) void loadGrants(library).catch(fail);
  }, [library]);
  async function save(path: string, body: unknown, method = "POST") {
    await api(path, json(method, body));
    toast.success("已保存");
    await refresh();
  }
  async function saveGrant(value: Omit<Grant, "kb_id">) {
    if (!library) return;
    await api("/knowledge-bases/" + library + "/grants", json("PUT", value));
    await loadGrants(library);
    toast.success(value.permission === "none" ? "授权已撤销" : "授权已保存");
  }
  const subjects = (kind: string) =>
    kind === "department" ? departments : kind === "role" ? roles : users;
  return (
    <section className="surface">
      {holder}
      <Space>
        <h2>组织与访问权限</h2>
        <Button size="small" onClick={() => refresh().catch(fail)}>
          刷新
        </Button>
      </Space>
      <Tabs
        items={[
          { key: "intent", label: "意图路由与样本", children: <IntentReview /> },
          { key: "tasks", label: "文档与任务治理", children: <TaskGovernance /> },
          { key: "evaluation", label: "评估与人工复核", children: <EvaluationManagement /> },
          {
            key: "departments",
            label: "部门与角色",
            children: (
              <>
                <Form
                  name="department-create"
                  key={editing?.id || "new"}
                  layout="inline"
                  initialValues={editing || {}}
                  onFinish={(value) =>
                    save(
                      editing ? "/admin/departments/" + editing.id : "/admin/departments",
                      value,
                      editing ? "PATCH" : "POST",
                    )
                      .then(() => setEditing(undefined))
                      .catch(fail)
                  }
                >
                  <Form.Item name="name" rules={[{ required: true, whitespace: true }]}>
                    <Input placeholder="部门名称" maxLength={100} />
                  </Form.Item>
                  <Form.Item name="parent_id">
                    <Select
                      allowClear
                      placeholder="上级部门"
                      style={{ width: 170 }}
                      options={options(departments.filter((item) => item.id !== editing?.id))}
                    />
                  </Form.Item>
                  <Button htmlType="submit">{editing ? "保存部门" : "创建部门"}</Button>
                  {editing && <Button onClick={() => setEditing(undefined)}>取消编辑</Button>}
                </Form>
                <Table
                  rowKey="id"
                  size="small"
                  dataSource={departments}
                  columns={[
                    { title: "部门", dataIndex: "name" },
                    {
                      title: "上级部门",
                      render: (_, row) =>
                        departments.find((item) => item.id === row.parent_id)?.name || "—",
                    },
                    {
                      title: "操作",
                      render: (_, row) => (
                        <Button size="small" onClick={() => setEditing(row)}>
                          编辑
                        </Button>
                      ),
                    },
                  ]}
                />
                <p>
                  上级部门授权覆盖下级部门，文档拒绝规则优先。文档密级须低于或等于用户许可等级。
                </p>
                <Form
                  name="role-create"
                  layout="inline"
                  onFinish={(value) => save("/admin/roles", value).catch(fail)}
                >
                  <Form.Item name="name" rules={[{ required: true }]}>
                    <Input placeholder="自定义角色名称" maxLength={100} />
                  </Form.Item>
                  <Button htmlType="submit">创建角色</Button>
                </Form>
                <Table
                  rowKey="id"
                  size="small"
                  dataSource={[
                    ...departments.map((item) => ({ ...item, kind: "部门" })),
                    ...roles.map((item) => ({ ...item, kind: "角色" })),
                  ]}
                  columns={[
                    { title: "名称", dataIndex: "name" },
                    { title: "类型", dataIndex: "kind" },
                    {
                      title: "主体 ID",
                      render: (_, row) => (
                        <Button
                          size="small"
                          onClick={() =>
                            navigator.clipboard
                              .writeText(row.id)
                              .then(() => toast.success("主体 ID 已复制"))
                              .catch(fail)
                          }
                        >
                          复制 ID
                        </Button>
                      ),
                    },
                  ]}
                />
                <Form
                  name="department-membership"
                  className="config-form"
                  layout="vertical"
                  onFinish={({ user_id, ...value }) =>
                    save("/admin/users/" + user_id + "/department", value, "PUT").catch(fail)
                  }
                >
                  <Form.Item name="user_id" label="用户" rules={[{ required: true }]}>
                    <Select options={options(users)} />
                  </Form.Item>
                  <Form.Item name="department_id" label="部门">
                    <Select allowClear options={options(departments)} />
                  </Form.Item>
                  <Button htmlType="submit">保存部门归属</Button>
                </Form>
                <Form
                  name="role-membership"
                  className="config-form"
                  layout="vertical"
                  initialValues={{ role_ids: [] }}
                  onFinish={({ user_id, ...value }) =>
                    save("/admin/users/" + user_id + "/roles", value, "PUT").catch(fail)
                  }
                >
                  <Form.Item name="user_id" label="用户" rules={[{ required: true }]}>
                    <Select options={options(users)} />
                  </Form.Item>
                  <Form.Item name="role_ids" label="自定义角色">
                    <Select mode="multiple" options={options(roles)} />
                  </Form.Item>
                  <Button htmlType="submit">保存角色分配</Button>
                </Form>
                <Form
                  name="system-role"
                  className="config-form"
                  layout="vertical"
                  initialValues={{ role: "employee" }}
                  onFinish={({ user_id, ...value }) =>
                    save("/admin/users/" + user_id + "/base-role", value, "PUT").catch(fail)
                  }
                >
                  <Form.Item name="user_id" label="用户" rules={[{ required: true }]}>
                    <Select options={options(users)} />
                  </Form.Item>
                  <Form.Item name="role" label="系统角色">
                    <Select
                      options={[
                        { value: "admin", label: "管理员" },
                        { value: "employee", label: "员工" },
                        { value: "auditor", label: "审计员" },
                      ]}
                    />
                  </Form.Item>
                  <Button htmlType="submit">保存系统角色</Button>
                </Form>
                <Form
                  name="user-clearance"
                  className="config-form"
                  layout="vertical"
                  initialValues={{ value: 0 }}
                  onFinish={({ user_id, ...value }) =>
                    save("/admin/users/" + user_id + "/clearance", value, "PUT").catch(fail)
                  }
                >
                  <Form.Item name="user_id" label="用户" rules={[{ required: true }]}>
                    <Select options={options(users)} />
                  </Form.Item>
                  <Form.Item name="value" label="资料许可等级">
                    <InputNumber min={0} max={5} />
                  </Form.Item>
                  <Button htmlType="submit">保存许可等级</Button>
                </Form>
                <Form
                  name="user-oidc"
                  className="config-form"
                  layout="vertical"
                  onFinish={({ user_id, ...value }) =>
                    save("/admin/users/" + user_id + "/oidc", value, "PUT").catch(fail)
                  }
                >
                  <Form.Item name="user_id" label="绑定企业账号的用户" rules={[{ required: true }]}>
                    <Select options={options(users)} />
                  </Form.Item>
                  <Form.Item name="issuer" label="企业身份服务 Issuer" rules={[{ required: true }]}>
                    <Input placeholder="https://sso.example.com/realms/company" maxLength={255} />
                  </Form.Item>
                  <Form.Item name="subject" label="企业账号 Subject" rules={[{ required: true }]}>
                    <Input maxLength={255} />
                  </Form.Item>
                  <Button htmlType="submit">绑定企业身份</Button>
                </Form>
                <Table
                  rowKey="id"
                  size="small"
                  dataSource={users}
                  columns={[
                    { title: "用户", dataIndex: "username" },
                    {
                      title: "当前部门",
                      render: (_, row) =>
                        departments.find((item) => item.id === row.department_id)?.name || "未分配",
                    },
                    { title: "许可等级", dataIndex: "clearance" },
                  ]}
                />
              </>
            ),
          },
          {
            key: "grants",
            label: "知识库授权",
            children: (
              <>
                <Select
                  aria-label="授权知识库"
                  placeholder="选择知识库"
                  value={library}
                  onChange={setLibrary}
                  options={options(libraries)}
                  style={{ minWidth: 260, marginBottom: 16 }}
                />
                <Form
                  form={grantForm}
                  name="kb-grants"
                  layout="vertical"
                  initialValues={{ subject_type: "department", permission: "read" }}
                  onFinish={(value) => saveGrant(value).catch(fail)}
                >
                  <Form.Item name="subject_type" label="主体类型">
                    <Select
                      onChange={(value) => {
                        setSubjectType(value);
                        grantForm.setFieldValue("subject_id", undefined);
                      }}
                      options={[
                        { value: "department", label: "部门" },
                        { value: "role", label: "角色" },
                        { value: "user", label: "用户" },
                      ]}
                    />
                  </Form.Item>
                  <Form.Item name="subject_id" label="授权对象" rules={[{ required: true }]}>
                    <Select options={options(subjects(subjectType))} />
                  </Form.Item>
                  <Form.Item name="permission" label="权限">
                    <Select
                      options={[
                        { value: "read", label: "查看" },
                        { value: "upload", label: "上传" },
                        { value: "manage", label: "管理" },
                      ]}
                    />
                  </Form.Item>
                  <Button htmlType="submit" disabled={!library}>
                    保存授权
                  </Button>
                </Form>
                <Table
                  rowKey={(row) => row.subject_type + row.subject_id}
                  dataSource={grants}
                  columns={[
                    {
                      title: "类型",
                      dataIndex: "subject_type",
                      render: (value) =>
                        (
                          ({ department: "部门", role: "角色", user: "用户" }) as Record<
                            string,
                            string
                          >
                        )[value],
                    },
                    {
                      title: "对象",
                      render: (_, row) => {
                        const item = subjects(row.subject_type).find(
                          (item) => item.id === row.subject_id,
                        );
                        return item?.username || item?.name || row.subject_id;
                      },
                    },
                    {
                      title: "权限",
                      dataIndex: "permission",
                      render: (value) =>
                        (
                          ({ read: "查看", upload: "上传", manage: "管理" }) as Record<
                            string,
                            string
                          >
                        )[value],
                    },
                    {
                      title: "操作",
                      render: (_, row) => (
                        <Button
                          onClick={() => saveGrant({ ...row, permission: "none" }).catch(fail)}
                        >
                          撤销
                        </Button>
                      ),
                    },
                  ]}
                />
              </>
            ),
          },
          {
            key: "status",
            label: "模型与服务",
            children: (
              <>
                {status && (
                  <>
                    <p>对话模型 {status.model.name || "未配置"}</p>
                    <p>向量模型 {status.embedding}</p>
                    <p>服务 {status.backend}</p>
                  </>
                )}
                <ModelConfiguration />
              </>
            ),
          },
        ]}
      />
    </section>
  );
}
