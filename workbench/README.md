# 企业知识工作台

基于原 Enterprise Knowledge Agent 的 React、Ant Design 界面，直接连接本 Fork 的 Go 工作台接口 `/api/v1/workspace`。

当前活动前端源码位于本目录。原工作区 `web` 保留为迁移来源，后续界面开发以本目录为准。RAGFlow 原 `web` 目录保留上游管理界面源码。

使用锁文件安装依赖后，运行 `pnpm build`，或 `pnpm dev`。开发服务器代理到本机 `18082` 上的 Go 服务入口，生产静态文件位于 `dist`。

入口账号通过部署环境的 `EKA_WORKSPACE_ADMIN_PASSWORD` 初始化，默认用户名为 `admin`。这与 RAGFlow 原生管理账号使用独立会话。部门和角色只授予工作台资源权限，不授予原生 API 会话。

本地单元与端到端验证记录见工作区 `docs/07-原前端适配与权限版本验收.md`。
