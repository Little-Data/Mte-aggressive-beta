# 隐私政策

- **生效日期：** 2027 年 1 月 1 日
- **适用范围：** MTE（Mini Text Editor，迷你文本编辑器）（pre beta）桌面应用程序（`Little-Data/Mte-aggressive-beta`）

MTE（pre beta）是一款本地优先（local-first）的开源原生代码编辑器。我们不会收集遥测数据、分析数据、崩溃报告或个人数据，也不会运营用于接收你的源代码、文件或活动记录的后端服务器。

MTE（pre beta）是 MTE `Open-Mte/Mte` 的非官方修改版，两者功能会有差别。

下文的 `MTE` 均指代 `MTE（pre beta）`，不代表官方 MTE `Open-Mte/Mte`

The English version of the privacy policy can be viewed in [PRIVACY.md](PRIVACY.md)

---

## 1. 我们不收集的数据

MTE **不会**：

- 要求用户注册账号、登录或进行云同步。
- 收集使用情况分析、行为遥测或诊断性崩溃报告。
- 追踪、检查或上传你打开的文件、工作区、终端会话或 Git 仓库。
- 向第三方出售、出租或分享个人信息。

---

## 2. 存储在你设备本地的数据

为提供标准的代码编辑器功能，MTE 会在你的设备本地存储应用状态。除非你主动复制、备份或同步这些目录，否则这些数据绝不会离开你的设备。

### 存储位置

- **应用程序配置目录：**
  - Windows：`%AppData%\MTE(pre beta)`
  - macOS：`~/Library/Application Support/MTE(pre beta)`
  - Linux：`$XDG_CONFIG_HOME/MTE(pre beta)`（默认为 `~/.config/MTE(pre beta)`）
- **可选的按工作区配置：** `<workspace>/.mte/settings.json`
- **临时缓存文件：** 操作系统用户缓存目录（用于存放 CLI 等待交接等短时辅助文件）

### 本地数据类别

- **设置、配置文件与自定义项：** 用户及工作区偏好设置（`settings.json`）、命名配置文件（`profiles.json`）、自定义按键绑定（`keybindings.json`）、代码片段、自定义语言定义、工作区信任选择（`workspace-trust.json`）、LSP 与格式化工具策略（`lsp-policy.json`、`format-policy.json`），以及通知偏好设置（`notifications.json`）。
- **会话状态、最近工作区与未保存草稿：** 打开的窗口、标签页、分栏布局（`workbench_layout.json`）、最近打开的文件夹与文件（`history.json`）、搜索历史、Git 时间线筛选偏好，以及用于在重启或意外退出后恢复会话的未保存缓冲区草稿。
- **本地文件历史：** 保存在 `<config-dir>/local-history` 下的已保存文件的自动本地快照，方便你比对版本或找回已删除的文件。保留期限与排除规则均可配置，也可通过设置 `workbench.localHistory.enabled` 关闭本地历史功能。

---

## 3. Git、SSH 与凭据提示的处理

MTE 会调用本地安装的 `git` 和 `ssh` 可执行文件，以显示仓库状态、差异对比、blame 注解、提交历史、分支与 worktree（工作树）。

- **集成式 Askpass 提示：** 启用 MTE 的集成凭据提示设置后，MTE 会通过仅限本地回环（`127.0.0.1`）的临时 HTTP 端点，拦截 `GIT_ASKPASS` 和 `SSH_ASKPASS` 请求，并使用每次调用随机生成的令牌进行身份验证。
- **MTE 不持久化凭据：** 在 MTE 提示框中输入的 HTTPS 凭据、SSH 密钥口令及主机密钥确认信息，会被直接传递给你本地的 `git` 或 `ssh` 进程。在一次复合操作（例如「同步」过程中先拉取再推送）期间，MTE 可能会在内存中短暂持有已输入的凭据，但**绝不会将你的凭据写入磁盘，也绝不会将其传输给 MTE 的开发者**。
- **外部凭据助手：** 任何长期的凭据缓存完全由你的 Git 配置和操作系统凭据管理器控制。你可以随时在设置中关闭 MTE 的集成提示，转而完全依赖外部凭据助手。

---

## 4. 网络请求

MTE 的设计目标是支持离线工作。网络连接仅在特定功能需要时发起，并直接连接到相关的第三方或用户指定的端点：

- **应用程序更新：** 在检查或安装更新时，MTE 会访问 `Little-Data/Mte-aggressive-beta` 的 GitHub Releases，以获取发布元数据和经签名的更新包。
- **Git 提交作者头像：** 在查看 Git 时间线时，MTE 可能会从 GitHub Avatars（`avatars.githubusercontent.com` / `github.com`）或 Gravatar（`www.gravatar.com`，使用提交作者邮箱的 MD5 哈希）请求提交作者的头像。
- **Markdown 远程图片：** 预览引用了外部 `http://` 或 `https://` 图片 URL 的 Markdown 文档时，MTE 会直接从所引用的主机获取这些图片。
- **用户发起的外部工具与命令：** 远程 Git 操作（`fetch`、`pull`、`push`、`clone`）、语言服务器（LSP）或格式化工具的安装，以及你在集成终端中执行的命令，都会直接连接到你或这些工具所配置的主机。

向第三方服务（如 GitHub、Gravatar 或远程图片主机）发起的请求，受这些服务各自的隐私政策约束。

---

## 5. 数据保留与删除

MTE 持久化的所有数据都保存在你本地设备上，由你掌控：

- 你可以清除最近项目、搜索历史和本地文件历史，也可以在设置中关闭本地文件历史、搜索历史等可选功能。
- 你可以随时删除所有本地存储的 MTE 应用数据，方法是删除 MTE 配置目录（`%AppData%\MTE(pre beta)`、`~/Library/Application Support/MTE(pre beta)` 或 `~/.config/MTE(pre beta)`）以及所有 `<workspace>/.mte/` 文件夹。


---

## 6. 变更与联系

由于 MTE 是开源项目，本隐私政策的每一次变更都会在仓库历史记录中公开可查，地址为 <https://github.com/Little-Data/Mte-aggressive-beta>。

如果你对本隐私政策或 MTE 的数据处理方式有任何疑问或顾虑，请在以下地址提交 issue：

- **GitHub Issues：** <https://github.com/Little-Data/Mte-aggressive-beta/issues>