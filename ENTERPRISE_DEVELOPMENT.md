# Enterprise Knowledge Agent

本仓库基于 RAGFlow `v1.0.0` 进行企业知识助手二次开发。

上游基线为 `db1cd5929a7885a3074547791f5ecc4d2f891739`，开发分支为 `enterprise-knowledge-agent`。

## 已实现的源码改动

聊天设置新增 `prompt_config.knowledge_only` 布尔字段，前端新建聊天默认开启，已有聊天可通过设置启用。

开启后，Go 聊天流水线在知识库权限检查之后直接响应纯问候。混合业务问题继续检索。未选知识库或未检索到知识证据时，返回证据不足提示。该模式采用标准知识库检索流程，关闭联网搜索和工具绑定。

前端变更包括设置开关、配置类型和 Schema、中英文文案及保存回归用例。后端变更包括配置类型校验、聊天入口分流、无证据处理和回归用例。

## 待迁入功能

原企业知识助手界面已迁入 `workbench`，连接 Go `/api/v1/workspace`。新增工作台账号、部门层级、自定义角色、知识库授权、文档访问规则与密级、逻辑文档版本、文本版本比较、会话反馈和审计记录。解析、切片、检索、模型配置复用 RAGFlow 服务。

工作台账号使用独立会话，普通账号不能用其令牌调用原生 API。检索前限定授权的当前已发布版本，下载、引用、比较和历史答案重新鉴权。版本比较基于完整解析文本的行增删，不覆盖图片、布局和段落顺序。问答先生成并完成引用与权限检查，再通过原界面事件协议返回。

本地通过 27 项真实接口验收，覆盖部门继承、越权拒绝、撤权、历史隐藏、原件保留、新版检索、两版比较和 DeepSeek 问答。10 个工作台 Go 测试函数及相关回归通过，前端类型检查、构建、格式和静态检查通过。

五层意图路由、企业 OIDC、旧数据和历史引用迁移、评估集管理、物理删除与保留治理、备份恢复和生产性能验收仍需继续实施。

## 验证入口

后端按仓库说明使用 `bash build.sh --test -run TestKnowledge ./internal/service/...`。这一步需要 Go 1.27 和该版本对应的 CGO 静态依赖。

工作台测试使用 `bash build.sh --test -run 'TestWorkspace|TestKnowledge|TestRequestBodyLimit' ./internal/workspace ./internal/handler ./internal/service ./internal/router`。工作台前端在 `workbench` 中使用锁文件安装依赖并执行 `pnpm build`。

前端使用锁文件安装依赖，对修改文件运行 `oxfmt` 和 `oxlint`，运行聊天配置 Schema 的定向 Jest 测试，再执行 `npm run build`。

完整构建与迁移验收完成后，再发布企业知识助手运行版本。
