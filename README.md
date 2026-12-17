# Review Manager · Gitea 自动审查与飞书通知

[English](docs/automatic-reviews.md) · [日本語](README.ja.md) · [上游项目](https://github.com/JO3QMA/ocr-mng) · [MIT 许可证](LICENSE)

这个分支基于 JO3QMA 的 **ocr-mng**。管理服务用 Go 和 SQLite 管理仓库、模型与审查任务，调用阿里巴巴的 [Open Code Review](https://github.com/alibaba/open-code-review) 分析代码。适合在一台 Linux 服务器上管理私有 Gitea 仓库。

## 自动审查如何工作

在 **Repos → Edit** 中将 **Trigger Label** 设为 `@auto` 并开启 **Enabled**。这是管理器的特殊配置值，无需在 Gitea 创建标签。

| 事件 | 服务行为 |
| --- | --- |
| 首次发现打开的 PR | 从目标分支的共同祖先开始审查。首次启用会覆盖已有的开放 PR，包括草稿。 |
| 新提交 | 从上一次成功审查的提交开始处理增量。多次推送可能合并为一次审查。 |
| 变基或强推 | 上次提交不再是当前版本的祖先时，重新审查完整 PR。 |
| 审查期间发生推送 | 放弃旧版本的评论，在下一次轮询处理新版本。 |
| 重启或同一版本反复轮询 | SQLite 记录已尝试的版本，避免反复收费和评论。失败后可在管理界面手动重试。 |
| 审查结束 | 在 PR 下发一条汇总评论，不自动批准或合并。按文件、代码片段或行号、问题类别和规范化文本过滤已发布的相同问题。可选发飞书通知。 |

保留原有的标签模式和手动审查。填普通标签名即可使用标签模式。自动模式对重复问题做精确匹配，改写后的建议仍可能重复。模型输出需人工确认。

## 快速启动

当前 Dockerfile 面向 Linux amd64，锁定并校验 OCR v1.14.12。请从本分支构建，原版镜像不包含这些功能。

```sh
git clone --branch main https://github.com/Vincent-Wu-Haha/ocr-mng.git
cd ocr-mng
umask 077
cp -n .env.example .env
# 将 .env 中示例密码和加密密钥换成两份独立的随机值。下面的命令可分别运行两次。
openssl rand -hex 32
docker compose up -d --build
```

浏览器打开 [本机管理页](http://127.0.0.1:8088/)。远程访问建议使用 SSH 隧道或带 TLS 的反向代理。默认数据卷挂载到容器内的 `/data`。妥善保管 `RM_ENCRYPTION_KEY`，已有数据需要原密钥才能解密。

1. 在 **Git Hosts** 添加 Gitea。如果部署在子路径，Web 地址可填 `https://git.example.org/git`，API 地址填 `https://git.example.org/git/api/v1`。建议使用仅能访问目标仓库的机器人账号。
2. 在 **LLM** 中添加支持工具调用的模型服务。自定义接入选 `custom`，给 Provider ID 起一个短名，填写服务商要求的 API 地址、协议和 API Key。测试后保存，在模型列表启用所需模型，再到 **Settings** 选择默认组合。
3. 添加仓库，填入 Repo PAT。该身份需能读取 PR、克隆仓库并发布 PR 总结评论。建议先用测试仓库验证。自动模式会把代码变更和相关上下文发给你选择的模型服务。
4. 可选接入飞书。打开 **飞书通知**，按仓库选择接收群、触发条件和提醒对象。

## 管理页面时区

`RM_TIMEZONE` 控制审查详情和列表悬浮时间的显示。默认使用北京时间（`Asia/Shanghai`）。可在服务环境变量中指定 IANA 时区名，例如 `Europe/London` 或 `UTC`。留空或填写无效值时使用默认时区，无效值会写入警告日志。

修改后重启管理服务。使用 Docker Compose 时，修改 `.env` 后运行 `docker compose up -d`。历史记录按新时区显示，数据库仍以 UTC 保存时间。

## 不使用模型时接收人工审查

1. 注册 Gitea 主机和仓库，保留读取 PR 与提交的 PAT。启用仓库，在「飞书通知」选择应用、群组和按提交作者通知，勾选启用并保存。应用需要能根据邮箱查到成员，或已有邮箱到 Open ID 的映射。
2. 设置 `RM_MANUAL_REVIEW_ONLY=true` 暂停轮询、AI 调度、手动 AI 审查与补审。已有排队任务会保留，切回 `false` 重启后继续处理。此开关独立于 Webhook，额度耗尽时也可以保留模型配置。
3. 设置 `RM_GITEA_WEBHOOK_HOST_ID` 为本机 Gitea 主机编辑地址里的数字 ID，`RM_GITEA_WEBHOOK_SECRET` 为专用随机密钥（至少 32 字节，可用 `openssl rand -hex 32` 生成）。重启服务。未设置密钥时接收端关闭。可通过 `RM_GITEA_WEBHOOK_IGNORE_USERS` 设置逗号分隔的机器人登录名，默认为 `code-review-bot`。
4. 在受信任的 Gitea 仓库或组织配置[原生 Webhook](https://docs.gitea.com/usage/repository/webhooks/)。通过 TLS 或受保护的私网向服务的 `/webhooks/gitea` 发送 JSON POST，使用上一步的 Secret。订阅 PR 评论（`pull_request_comment`）和 PR 审查（`pull_request_review`）。如需私聊提醒仓库负责人，额外订阅 PR 创建和 PR 同步（Gitea 1.27 API 的 `pull_request_only` 和 `pull_request_sync`）。不要填写管理账号或 PAT。内网地址须允许 Gitea 投递。测试推送仅验证接收端，不会通知飞书。

### 私聊提醒仓库负责人

在「飞书通知」中为每个仓库选择一至两位不同的群成员作为负责人，点击该行的「保存」。两位都留空即关闭私聊。负责人和架构问题接收人独立配置。请确保机器人有权限向所选负责人发送单聊消息。

新建 PR 或向开放 PR 追加提交时（含草稿），机器人会分别私聊负责人，附 PR 标题、最新提交、作者账号（如有）和链接。按该版本的 Git 作者邮箱匹配飞书成员。若 A、B 是负责人，A 提交只提醒 B，B 提交只提醒 A，第三人提交分别提醒两位。邮箱未匹配时按两位均非作者处理。只有一位负责人且匹配到本人时不发消息。不会改发到群里。

未关联 PR 的推送、已关闭或合并的 PR、已被新提交替代的版本不提醒。按仓库、PR 和提交 SHA 去重，重投只重试未成功的收件人。不会对历史 PR 批量补发。更新该功能无需启用 AI。

### 在群中提醒提交作者

通过签名验证后，接收端处理新 PR 评论、提交审查意见、批准和请求修改。忽略普通 Issue、编辑、删除、已识别的机器人和可识别的提交作者自评。不补发历史评论。优先使用事件里的 PR head SHA，旧版事件缺少 SHA 时查询当前开放 PR。按该提交的作者邮箱匹配群成员，与 PR 发起人可能不同。

每次在原群发一条消息，直接 @ 提交作者，附审查人、正文（最多 1500 字）和链接。**群内所有成员都能看到评论**。仅有行内批注且事件没有正文时提示打开 PR 查看。此流程独立于 AI 的成功、失败、话题和架构提醒设置。无法匹配成员或发送失败会记录错误并返回 502，可在 Gitea 重投。已处理的评论按 ID、审查按原始请求摘要在 SQLite 去重，不保存评论正文。服务崩溃时未完成的投递可在一分钟后重投。

## 飞书话题通知

1. 在[飞书开放平台](https://open.feishu.cn/app)创建企业自建应用，开启机器人能力。为应用申请[发消息](https://open.feishu.cn/document/server-docs/im-v1/message/create)、[读取机器人所在群列表](https://open.feishu.cn/document/server-docs/group/chat/list)和[读取群成员](https://open.feishu.cn/document/server-docs/group/chat-member/get)的权限。发布应用，将机器人加入目标群。
2. 在 **飞书通知** 保存 App ID 和 App Secret。服务仅验证凭据，所有仓库共用一个应用。更换 App ID 后要为原仓库重新选群并保存。
3. 在「仓库通知规则」中，每个已登记的仓库独占一行。为每行选择一个目标群和一位可选的群成员。切换群时会清空该行的成员。机器人加入新群后，点「刷新群和成员」即可更新列表。如果无法读取列表，可手动填写群 ID（`oc_`）和该应用下的成员 Open ID（`ou_`）。按需勾选审查完成、审查失败。
4. 在对应行展开「触发条件、话题和消息预览」编辑群消息和话题回复。可使用 `{repo}`、`{pr}`、`{link}`、`{status}`、`{count}`。未取得问题数时显示 “—”。预览使用示例数据。逐行勾选启用并保存后，规则对后续审查生效。保存一行会保留其他行未保存的编辑，离开页面前请逐行保存。

每次匹配的审查都发送一条新的群消息。开启话题时，机器人使用返回的消息 ID [在话题内回复](https://open.feishu.cn/document/server-docs/im-v1/message/reply)，仅在回复中 @ 选定成员。关闭话题时只发群消息，在群消息中 @。机器人不会改变群的消息模式。AI 审查通知不附带代码、评论或错误详情。发送失败会记录日志，不改变审查结果。

只需要普通群消息时，也可在仓库编辑页单独填写[群自定义机器人](https://open.feishu.cn/document/client-docs/bot-v3/add-custom-bot)的 Webhook 和可选签名密钥。两种方式互斥，切换前需确认替换配置。

## 验证和限制

```sh
go test ./...
go vet ./...
```

建议使用 Go 1.26+ 和 Git 2.41+。仅对受信任的仓库启用审查，隔离运行环境和敏感数据。服务单实例运行，通过轮询发现新版本，未提供队列多实例协调。仓库镜像、任务输出、数据库和日志都需要独立的存储与备份策略。飞书通知采用尽力发送，未配置重试队列。

管理器沿用上游 MIT 许可证。OCR CLI 是独立的 Apache-2.0 项目。原版管理功能见 [English guide](README.en.md)。
