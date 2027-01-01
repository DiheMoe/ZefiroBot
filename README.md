# ZefiroBot

以 AI 智能体为核心的 QQ 机器人平台，基于机器人框架 [ZerinoBot](https://github.com/DiheMoe/ZerinoBot) 构建。

## 特性

- **无状态与多副本**：按 [12-Factor](https://12factor.net/) 设计，服务进程无状态，支持多副本部署。
- **长回复图片渲染**：由 [zfolio](https://github.com/DiheMoe/zfolio) 将长 Markdown 回复渲染为图片，扫码即可查看原文。
- **多协议模型接入**：支持 [Messages API](https://platform.claude.com/docs/en/api/messages)、[Responses API](https://developers.openai.com/api/reference/responses/overview/) 和 [generateContent API](https://aistudio.google.com/api-reference/generate-content)，可接入官方服务或兼容的第三方服务。
- **扩展能力**：支持联网搜索、图像生成与编辑、长期记忆、[Agent Skills](https://agentskills.io/) 和 [MCP](https://modelcontextprotocol.io/)。
- **程序化工具调用（PTC）**：脚本在 [nanocell](https://github.com/nanocell-labs/nanocell) 沙箱中执行。
- **网页管理面板**：配置模型、记忆、技能、MCP 服务器、任务与用户，查看用量统计与预算。
- **沙箱开发任务**：通过 Runner 在隔离沙箱中异步执行开发任务，交付代码、网页、文件或分析报告。

## 功能

发送 `插件列表` 查看全部插件与开关状态，发送 `帮助<插件名>` 查看对应帮助文档：

| 插件 | 说明 |
| --- | --- |
| [智能对话](internal/app/agent/help.md) | 接入大模型进行多模态对话与工具调用 |
| [骰子](internal/plugin/dice/help.md) | 掷一个或多个多面骰，支持加减修正值 |
| [汇率](internal/plugin/exchange/help.md) | 按每日参考汇率换算货币与查看走势图 |
| [搜图](internal/plugin/imagesearch/help.md) | 查找插画出处与番剧截图的集数、时间 |
| [Steam](internal/plugin/steam/help.md) | 订阅 Steam 账号，在群里通知谁开始玩、玩了多久 |
| [抽奖](internal/plugin/lottery/help.md) | 发起可验证开奖公平性的群聊抽奖 |
| [问答](internal/plugin/qa/help.md) | 设置个人或全群关键词自动回复 |
| [提醒](internal/plugin/reminder/help.md) | 定时发送单次或循环提醒 |

## 部署

文档完善中...

~~支持使用 [Docker Compose](deploy/docker/README.md) 或 [Helm](deploy/helm/zefiro/README.md) 部署主程序与配套服务。如需启用沙箱开发任务，可额外部署 [Runner](deploy/runner/README.md)。~~

## 开发

架构、代码规范和提交要求见 [AGENTS.md](AGENTS.md)。

## 许可证

本项目以 [GNU General Public License v3.0](LICENSE) 发布。
