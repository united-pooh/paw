# paw

在终端里写代码的 AI 助手。paw 读懂你的项目，动手改代码、跑命令、验证结果，每一步都摆在你眼前。

![paw 在终端里修复一个 Go 函数并跑通测试](docs/images/chat.png)

## 它能做什么

- **直接动手**：读文件、搜索、编辑、新建文件、执行 shell 命令；每次修改都附带真实 diff，改了几行一目了然。
- **过程可见**：复杂任务自动拆成待办清单，实时勾选进度；工具调用、耗时、思考过程都可展开查看。
- **遇到取舍会先问你**：需要你拍板时弹出选择面板，给出推荐项，也可以自定义回答或先聊聊。
- **长程任务**：`/goal` 给出可量化的验收目标，paw 自主探索直到达成；`/plan` 先讨论、保存方案，确认后再执行。
- **运行中也能插话**：模型工作时可以继续输入，补充要求或排队下一条消息。
- **子代理并行**：把独立的子任务交给后台子代理执行，主对话不被打断。
- **多家模型随意切换**：内置 OpenAI、Anthropic、DeepSeek、OpenRouter、Ollama 预设，也支持任何 OpenAI 兼容接口；`/model` 实时检测服务商的可用模型。
- **上下文心里有数**：底栏显示上下文占用和缓存命中，接近上限时自动压缩，完整记录仍保留在本地。
- **会话随时恢复**：`/resume` 浏览历史会话，`/fork` 从当前对话分叉。
- **可扩展**：支持 MCP 服务器和 Skills；输入 `@` 引用文件、`$` 引用技能、`!` 直接执行 shell。
- **舒服的输入框**：粘贴截图或图片文件即插入为 `[Image]`，Ctrl+Z / Ctrl+Y 撤回与重做，长段粘贴自动折叠。
- **好看**：多套深浅色主题，跟随系统外观切换；右上角还有一只会动的团子。

![paw 在需要取舍时弹出选择面板](docs/images/question.png)

除了终端界面，`paw serve` 提供本机浏览器工作台，和终端共用同一份会话；`paw tracer` 提供跨项目的 token 消耗看板。

![paw serve 浏览器工作台](docs/images/workbench.png)

## 安装

需要 Go 1.25 或更高版本。

```sh
git clone https://github.com/united-pooh/paw.git
cd paw
make build        # 安装到 ~/go/bin/paw，可用 BINDIR=... 指定位置
```

确认 `~/go/bin` 在 `PATH` 中。

## 快速开始

在你的项目目录里启动：

```sh
cd your-project
paw
```

首次启动会进入配置向导：选择服务商、填写 API Key、选择模型，几步即可开始对话。之后可随时用 `/config` 修改配置、用 `/model` 切换模型。

其他用法：

```sh
paw -p "解释一下这个项目的目录结构"   # 不进界面，单轮问答
paw -s <session-id>                    # 恢复指定会话
paw serve --open                       # 浏览器工作台
paw tracer --open                      # token 消耗看板
```

## 常用命令与按键

| 命令 | 作用 |
| --- | --- |
| `/model` | 切换模型 |
| `/config` | 配置中心（服务商、模型、通用设置） |
| `/theme` | 预览并切换主题 |
| `/goal` / `/plan` | 长程目标 / 方案规划 |
| `/resume` / `/new` / `/fork` | 恢复 / 新建 / 分叉会话 |
| `/compact` | 手动压缩上下文 |
| `/mcp` / `/skills` | 查看 MCP 服务器 / 已发现的技能 |
| `/help` | 全部命令 |

| 按键 | 作用 |
| --- | --- |
| Enter | 发送；模型工作中按 Tab 排队下一条 |
| Ctrl+C | 中断当前工具或回合；空闲时连按两次退出 |
| Ctrl+V | 粘贴剪贴板图片 |
| Ctrl+Z / Ctrl+Y | 撤回 / 重做输入 |
| Ctrl+O | 展开或折叠思考与工具详情 |
| Ctrl+T | 逐条查看工具调用 |

## 数据与隐私

paw 只把对话发送给你配置的模型服务商。配置、会话和附件都保存在本机 `~/.paw`（可用 `PAW_CONFIG_HOME` 修改），不会在你的项目目录里写入配置或缓存。

## 文档

- [使用与配置](docs/guides/usage.md)
- [开发、构建与扩展](docs/guides/development.md)
- [更新日志](CHANGELOG.md)

## 开源协议

[MIT](LICENSE)
