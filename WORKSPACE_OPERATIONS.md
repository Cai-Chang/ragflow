# 工作台运行与验收

## 任务与上传

上传前先保存 `eka_workspace_upload_intent`，为每个操作分配独占的 `eka-upload-<id>/` 对象前缀。版本、入库任务和上传完成状态同事务提交。未完成上传超过一小时后进入补偿扫描；清理前检查当前版本与共享引用。只回收明确属于该上传的对象，不猜测旧版无标记对象的归属。

管理员入口：`GET/POST /api/v1/workspace/admin/orphan-scans`。任务告警入口：`GET /admin/task-alerts`、`POST /admin/task-alerts/:id/ack`，均位于工作台 API 前缀之下。`GET /admin/task-health` 提供可供监控探测的聚合状态，仍要求管理员认证。连续失败、重试耗尽、过期租约和到期队列滞留会产生持久化告警；未来保留期内的删除任务不告警。

## 总结和评估恢复

总结在后台运行，保存授权版本、路由、配置和已完成批次。断开前端连接不会删除后台任务。工作台的总结任务面板可取消、恢复，并在完成时刷新消息；运行中的 API 重启后由过期租约重新接管。完成消息与任务结果通过事务写入，并防止过期领取者重复写入。

自己的总结任务通过 `GET /summary-runs?conversation_id=...` 查询，`POST /agent-runs/:id/cancel` 取消，`POST /summary-runs/:id/resume` 恢复。评估运行支持 `/admin/evaluation-runs/:id/cancel` 和 `/resume`，恢复沿用原配置及题目快照，跳过已完成题目。

删除会话会取消尚未完成的总结。后台评估对话单独标记，不占员工最近会话列表；其答案仍通过评估运行和人工复核入口访问。

## 评估题场景

评估题增加 `scenario`：前置 `history`、比较用的两个 `version_ids`、组织内员工 `test_user_id`、`expected_denial` 和可选词项检查 `terms`。历史回答使用真实生成链路建立，权限场景使用实际员工身份检查。词项检查不能替代人工答案评分。

`annotation_origin=assistant_source_checked` 表示按原文核对的草稿，界面明确提示待人工确认。用户提供的业务标注和业务人员的实际复核须单独保留，不能把脚本提交的分数当成人工质量验收。

## 测试入口

使用 `bash build.sh --test` 执行定向 Go 单元测试。真实服务测试文件携带 `e2e` 标签，使用已部署的 API、CPU 模型、MySQL、MinIO、索引及配置的生成模型。

`internal/workspace/operations_e2e_test.go` 配合外部测试协调器，验证上传事务中断、无SQL对象、有效引用保护、告警确认与恢复、总结取消后重启恢复、运行中重启自动接管，以及评估取消与恢复。协调器只操作该轮生成的合成资源，不能对生产数据直接注入故障。

本地的业务题、原文、凭据、故障协调脚本、部署配置和私有备份位于父工作区，不随公共 Fork 发布。完整记录见父工作区的 `docs` 验收文档。企业身份提供方、生产TLS、长期容量与离机恢复仍需在实际环境验收。
