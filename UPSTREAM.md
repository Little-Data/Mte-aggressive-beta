# 与上游的差异记录（UPSTREAM.md）

本文件记录本分支相对上游 **Open-Mte/Mte** 所做的全部修改，供合并上游更改时逐项评估，避免上游更新覆盖或破坏本分支的改动。**本文件随分支修改同步更新。**

**基线**：本分支的导入点是上游 `a10d2af`「chore: update minimum Go version」。**生成合并补丁时用 `a10d2af` 作为 diff 左端**。

> **合并记录**（仅保留最新一条，历史合并以 git 历史为准）：2027-01-02 已同步上游 `759698d..ce437c9`（4 个提交：MyGo v1.0.0-beta.20 升级、原生十六进制编辑器、仓库名统一为小写 `Open-Mte/mte`），上游 69 个改动文件中合入 47 个（排除 `.github/`、`website/` 与 `PRIVACY*`）——十六进制编辑器（internal/hexdoc、app 的 hex 编辑器与设置界面及本地化）按上游整体合入并接入本分支液体玻璃材质（浮动栏、快速设置、数据检查器）；与液体玻璃重叠的 app 文件按本文件约定保留本分支改动；`markdown_preview.go`、`markdown_preview_test.go`、`preview.go`、`security_boundaries_test.go` 采纳上游 beta.20 的共享取消实现；`loc` 两文件以「上游新文案 + 本分支品牌/CLI 命令名替换」合并并重新生成 `catalog_gen.go`；`mygo.json` 保留本分支更新仓库与公钥配置；`third_party/mygo-lineends-uniform.patch` 同步上游 `SetLineEnding` 修复，`mygo-patches.json` 维持本分支补丁清单；**不采纳** `.github/` 与 `website/` 的改动（按第三节约定）；`PRIVACY.md`、`PRIVACY.zh-CN.md` 不同步，直接保留本分支版本（按合并约定第 3 条）。

## 合并上游的约定（必读）

1. **合并上游前先读本文件**，把上游改动与下方差异清单逐项对照，决定每一项的处理方式：
   - 上游未触及 → 直接合并；
   - 上游改动与本分支重叠 → 按本文件记录的本分支值重新套用；
   - 无法判断 → **立即向用户提问，不要自行猜测**。
2. 合并后按文末「合并后检查清单」验证，并回写本文件（修订过时条目、补充新差异）。
3. `PRIVACY.md`、`PRIVACY.zh-CN.md` 不随上游同步，合并时直接保留本分支版本。

## 一、名称与身份（上游改动极易冲突）

| 项 | 上游值 | 本分支值 | 涉及位置 |
|---|---|---|---|
| 应用名称 | `MTE` | `MTE(pre beta)` | mygo.json `name`；窗口/欢迎页/辅助窗口标题（windows.go、aux_window.go、workbench.go）；标题栏图标 label（titlebar_menu.go）；输出面板通道（output.go）；Profile 对话框（profiles.go）；CLI 版本前缀（cli.go）；若干错误文案（cli_run.go、context_menu_windows.go、file_associations_windows.go） |
| 标题栏品牌方法 | `titlebarBrand()` 返回 `MTE` | 返回 `MTE(pre beta)` | workbench.go `titlebarBrand()`——上游0.1.9 起把标题栏品牌统一收到该方法（`brand` 变量），**合并上游新代码时优先复用它，不要再写品牌字面量** |
| 应用标识 | `com.example.mte` | `com.example.mte.prebeta` | mygo.json `identifier`；文件关联 ProgID 前缀常量（file_associations.go）。Windows 卸载项、macOS Bundle ID、ProgID 均由它派生，无须另改 |
| slug | `mte` | `mte-prebeta` | mygo.json `slug`（deb/rpm 包名、`/opt` 目录、`.desktop`、二进制、安装器 `mte-prebeta-setup-*` 均派生）；dev.yml/pr-check 中的 slug 校验与产物通配符 |
| CLI 命令 | `mte` | `mte-prebeta` | cli.go `cliCommandName`；mygo.json `linux.command`；`resources/{windows,darwin,linux}/bin/mte(.cmd)` **文件已改名** `mte-prebeta*`（安装时按 `bin/<cliCommandName>` 查找）；loc 中 `cmdInstallCLI`、`cliInstalled` 等 10 个键的**值**；installer.nsh 的 PATH 文案；README；cli_install.go 的 `isMTESymlink` 归属判断（识别 `mte(pre beta).app/`、`/bin/mte-prebeta`、`/mte-prebeta`） |
| 中英文案 | 值含 `MTE` | 值含 `MTE(pre beta)` | internal/loc/zh-Hans.json、en.json——**只改值，键（如 contextMenuOpenWithMTE）未动**；小写命令名 `mte` 的值除外（上一行）；`catalog_gen.go` 是生成物，合并后重新生成，勿手工合并 |
| Windows 右键菜单键 | `shell\MTE` | `shell\MTE(pre beta)` | context_menu.go 三个 keyPath。注意：上游/原版的 `shell\MTE` 键**不可清理**（属于原版） |
| Linux 上下文菜单 | `mte-open.desktop`、`Open with MTE`、`# Managed by MTE`、`Icon=mte` | `mte-prebeta-open.desktop`、`Open with MTE(pre beta)`、`# Managed by MTE(pre beta)`、`Icon=mte-prebeta` | context_menu.go 常量与 KDE 模板（含 zh_CN 行）；fallback 标签在 context_menu_windows.go |
| 安装向导 | 文案含 `MTE`/`mte`、路径 `MTE.exe` | `MTE(pre beta)`/`mte-prebeta`、`MTE(pre beta).exe` | packaging/windows/installer.nsh 的 LangString 值与 ExecWait 路径；**NSIS 宏/变量名（MTE_EXT_*、Mte*）未改**；该文件必须保持 UTF-8 BOM |
| README/文档 | 标题 `MTE`、徽章与 Release 链接指向 Open-Mte/Mte | 标题与正文改为 `MTE(pre beta)`、链接指向 Little-Data/Mte-aggressive-beta、CLI 写 `mte-prebeta`；**顶部「原版说明」段保留 Open-Mte/Mte** | README.md、README.zh-CN.md、benchmarks/README.md |
| 欢迎页标题布局 | 列宽 285、单字号 39 | 列宽 340 + NoWrap（常规 39 号）、紧凑模式隐藏图标用 22 号——为容纳更长的应用名 | workbench.go `welcomeActions` |

## 二、用户数据隔离

- `settings.Default()`：上游硬编码 `Join(UserConfigDir, "MTE")` → 改为 `Join(dir, mygo.App.Name())`（internal/settings/settings.go）。设置、键位、历史、会话以及插件、语言包均存于 `AppData\Roaming\MTE(pre beta)`。
- CLI 临时目录：`UserCacheDir/MTE/cli-tmp` → `UserCacheDir/<App.Name()>/cli-tmp`（internal/app/cli_temp.go）。
- MyGo 的 PathUserData/PathCache/日志/单实例锁本就按 `App.Name()` 隔离，改名后自动独立，无须改动。
- 早期 prebeta 写入 `Roaming\MTE` 的数据与原版混杂，**有意不迁移**。
- 上游 `3569d58 feat(app): 开发模式下使用独立配置目录 MTE-Dev` **不采纳**（与本分支基于 `App.Name()` 的隔离等价）；后续上游若再次带来该改动，同样跳过。

## 三、发布与 CI（整体替换上游体系）

上游形态：`release.yml`（vX.Y.Z 标签触发发布）、`release-preflight.yml`、`pages.yml` + `.github/scripts/websiterelease/`（站点发布）。

本分支：

- **删除**：`.github/workflows/release.yml`、`release-preflight.yml`、`pages.yml`、`.github/scripts/websiterelease/`（站点发布整体移除，README 截图同步删除）。
- **新增** `.github/workflows/dev.yml`：
  - 手动触发、可选分支；标签 `dev.YYYYMMDD.<7位提交>`，**sha 一律取自被构建的提交**；仓库 version 手写部分值 `dev.YYYYMMDD` 时由工作流补全为 `dev.YYYYMMDD.<sha7>` 并写回。
  - 四平台并行构建（macOS arm64/x64、Windows、Linux），发布 GitHub Prerelease；构建任务不重复跑测试以避免超时。
  - Release 说明与更新 manifest 的 notes 选择链：**本次 tag 章节 → 仓库 version 章节 → 最新 `## dev.*` → 最新 semver 章节**（均支持部分标题前缀探测，`section_of` 函数）。
  - 发布成功后把完整 dev 版本**写回** mygo.json 的 version（只改该行，提交者 github-actions[bot]；分支保护会拒绝时需放行）。
- **重写** `.github/workflows/pr-check.yml`：校验 name/slug/tagPrefix/updates.github/publicKey/CHANGELOG 章节，版本接受 semver 或 dev 格式，notes 选择逻辑与 dev.yml 一致 + 三平台 check-release。
- `.github/scripts/releasecheck`：下载基址对已带 tagPrefix 的版本不再重复拼接（配合 `dev-tag-urls` 补丁），fixture 仓库改为新仓库并新增 dev 标签用例。
- `.github/scripts/releasenotes` 未改（仍按 `## <version>` 提取 CHANGELOG.md）。
- **工作流不跟随上游**：合并时 `.github/` 下的任何上游改动一律不合入（含上游新增的 PR 检查项，如 Dependency Review、官网构建校验与 check-release 的其余改动）。**唯一例外**：上游 pr-check 的格式（gofmt）、竞态（`go test -race`）、漏洞扫描（govulncheck）三个检查步骤已合入 `.github/workflows/pr-check.yml` 与 `.cnb.yml` 的 PR 检查；`.cnb.yml`、`.cnb/web_trigger.yml` 其余部分只维护本分支版本。
- **CNB 流水线**（`.cnb.yml` + `.cnb/web_trigger.yml`）：分支详情页按钮触发 `web_trigger_dev_build`（构建并发布）与 `main: pull_request`（PR 检查）；Releases **发布到 CNB Releases**（内置 `git:release` + `cnbcool/attachments` 传附件），不上传 GitHub；**不使用任何 secrets**——构建不签名、不产出 `update-*.json`，releasecheck 在无清单时跳过签名校验只验安装包；SaaS 节点仅 Linux，Windows/Linux 交叉编译，macOS 暂缓（.cnb.yml 内有接自托管 Mac 节点的注释）。**遗留问题：mygo.json 的 updates.github 仍指向 GitHub，CNB 侧不签名且 Release 不发 GitHub，应用内更新当前不可用，待改程序配置。**

## 四、MyGo 本地补丁（third_party/，升级 MyGo 时的雷区）

机制：`mygo-patches.json` → `go run ./cmd/prepare-mygo` 把 `third_party/mygo-*.patch` 应用到 MyGo 源码副本（`.mygo/deps/`，go.work 指向它）。**补丁文件名与条目名称不含序号**（统一 `mygo-<名称>.patch`，清单中的顺序即应用顺序）。**MyGo 固定使用最新发布版本（当前 `v1.0.0-beta.20`，升级/合并上游时同步到最新）**。基线自带 `lineends-uniform` 等 12 个补丁；**上游后来新增了 `windows-drag-image`、`layer-side-clamp`**（清单中排在本分支补丁**之前**；原 `markdown-fence-autopair` 已在 beta.20 并入上游源码并增强，不再是补丁，已从清单移除）；**上游后又新增 `scrollbar-mark-colors`、`selection-scrollmarks`**（来自本分支贡献并经上游优化：选区标记的缓存/大文件跳过/空白过滤/非重叠匹配等，已随合并合入，清单中排在本分支 `scrollbars-minimap` **之后**，因为后者已移除这两部分）。其中**上游 `windows-drag-image` 与本分支 `drag-normal-cursor` 同改 `internal/windows/surface_drag.go`**，调整顺序或修改任一补丁时必须整体 `go run ./cmd/prepare-mygo -rebuild` 验证。**本分支新增**：

| 补丁 | 作用 | 改动文件 |
|---|---|---|
| dev-tag-urls | 已带 tagPrefix 的版本不再重复拼接（dev 下载/上传地址正确） | cmd/mygo/updates.go、publish.go |
| version-mismatch-update | 更新判定：版本字符串**不一致即有更新**，一致即最新（不比较大小） | updater.go `checkUpdate` |
| deb-dev-version | deb 版本号非数字开头自动补 `0~`（如 `0~dev.2026…`） | cmd/mygo/deb.go |
| no-install-ps1 | Windows 构建不再生成 install.ps1 | cmd/mygo/build.go |
| drag-normal-cursor | 拖拽 Data 传输期间光标保持普通样式（修复被置为"不可用"） | internal/windows/surface_drag.go、surface_cursor_test.go |
| git-deletion-wedge | git 删除标记的楔形上半不渲染：`status` 的 4 分支不可达（`hunkAtNew` 不返回其后的 hunk），删除块上方行不画上半三角，只剩下半成小角 | ui/editor/gitdiff.go、gutter_test.go |
| scrollbars-minimap | 滚动条与缩略图与更改块操作：①轨道随拇指一起随指针显隐（caret 等标记恒显、且画在其它标记之下）；②`MinimapInset` 让内容/横向滚动/find 栏/粘滞标题/链接下划线让出右缘，缩略图叠在编辑器右缘内、滚动条在其右侧；③split 差异在两侧都放置后补跑一次 `prepare`——此前各侧 prepare 早于对侧获得宽度，wrap 测不出导致对齐 spacer 漏算（`TestDiffFillerFollowsABrokenLine` 失败）；④`BarsHovered` 让指针停在覆盖编辑器的缩略图上时滚动条不再隐藏（App 由缩略图自身 hover 设置）；⑤缩略图左缘 `barWidth` 一条带（垂直滚动条搬走前所在）忽略按压——按住拖动既不滚动缩略图也不达旧滚动条行为，缩略图主体的拖动滚动保持不变；⑥更改块操作双侧放置——暂存保持查看器右缘原位，还原（`DiffHunkActions.Side`）落在旧侧右缘，`leftX` 约束保证两按钮不重叠，`DefaultHunkActions` 按 Side 分发 Revert/Keep；⑦`activeHunk` 对删除 filler 的悬停行向上归属到该删除（filler 行无 new 文本行时按钮才显示）；⑧`clearOfText` 找不到不盖文字的行时**不放置**按钮而非落在文字上。**选区滚动条标记与不透明查找/选区标记已移至上游 `scrollbar-mark-colors`/`selection-scrollmarks` 补丁**（本补丁不再包含，勿重复加入） | ui/editor/editor.go、state.go、paint.go、input.go、diffview.go、diffmount.go、diffparts.go、sticky.go、minimap.go、parts.go、editor_test.go、scrollmarks_test.go、diffparts_test.go |
| menu-check-icon | 绘制菜单的勾选标记可换成自定义 SVG：新增 `ui.SetMenuCheckIcon(*SVG)`，App 启动时传入 `codicons/check.svg`，勾选项不再显示 `✓` 字形 | ui/menu.go |
| menu-glass | 绘制菜单面板可设置自定义材质：新增 `ui.SetMenuMaterial(func() ui.Material)`，App 将液体玻璃材质接到菜单面板 | ui/menu.go |
| sticky-material | 粘滞/停留区域可使用窗口系统材质：新增 `ui.Painter.ShowsMaterial()` 与 `editor.Theme.StickyBackground`；编辑器固定作用域标题在透明背景且窗口显示系统材质时，用 `Painter.Hole` 在标题带挖空滚动内容并以半透明 `StickyBackground` 填充，让系统模糊透出，无材质平台回退为不透明 `Background` | ui/vibrancy.go、ui/editor/theme.go、ui/editor/sticky.go |
| editor-highlights | 编辑器选中与行高亮：①同字高亮不再要求整词边界，所有出现位置（包括英文子串、英文紧邻中文、中文连续文本等）都一致高亮；②当前行高亮在行内有选区/同字高亮时仍照常绘制，不再因选中文本而隐藏；③折行文本每行绘制自己的缩进引导线线段，避免后续折行行的当前行/文本背景遮住引导线（关闭玻璃时行高亮不透明尤为明显）；`TestWrappedOccurrences` 期望同步更新 | ui/editor/paint.go、ui/editor/paint_test.go |
| bar-entry | 指针进入/离开编辑器时即使悬停区域没变也触发重绘，修复从右侧重新进入垂直滚动条区域且不在滑块位置时滑块不显示 | ui/editor/input.go |

**升级到 v1.0.0-beta.20 的记录**：`diff-split-resize` 主体（`placingDone`、拖动起始宽度与 `setWidth` 等）已被上游吸收；本分支补丁删除，不再保留 wrap 预算与释放/打断拖动时的 wrap 重排；`windows-drag-image` 重基于新版 `internal/windows/surface_drag.go`（保留上游对 clipart 的 `!d.clipboard` 等调整与我们的 extra 格式介质处理）；`deb-dev-version` 适配新版 `debVersion`（上游改为保留 `+build`、替换 `-`，只补 `0~` 数字开头）；`markdown-fence-autopair` 被上游吸收且实现更完善（`autoPairMarkdownBacktick(pair)`），补丁删除；`markdown.Options.LoadImage` 签名改为 `func(ctx context.Context, url string)`，`internal/app` 的 `markdownImageCache.load` 与调用处/测试同步适配。`lineends-uniform` 补丁同步上游对统一行尾文件 `SetLineEnding` 改用 `ends.len()` 的修复。

**升级 MyGo 版本时**：**始终升级到最新发布版本**（含预发布，用 `go list -m -versions` 确认，`@latest` 会跳过预发布）；同步更新 `go.mod`、`go.sum` 与 mygo-patches.json 的 `version`/`sum`；基线及上游补丁若上游同名文件更新则合并或移除已被上游吸收的补丁；**补丁内容以上游为准：除本分支确实需要保留的内容外，其余改动随上游同步（上游删除或已吸收的部分直接移除），不保留过时或冗余内容**；本分支新增补丁需按新版源码重新套用（对照上表改动点，建议用旧版本+旧补丁 与 新版 做 `git merge-file` 三路合并后重生成补丁），然后 `go run ./cmd/prepare-mygo -rebuild` 并跑一次构建冒烟。

## 五、更新器与更新仓库

- mygo.json `updates`：`github` → `Little-Data/Mte-aggressive-beta`；新增 `tagPrefix: "dev."`；`publicKey` 已更换为本仓库自有密钥（上游密钥作废：旧公钥构建的安装不会接受本仓库签名的更新）。
- internal/app/updater.go：启动时 `mygo.Updater.SetPrereleases(true)`（dev Release 为 Prerelease，否则更新器看不到）；`formatUpdateVersion` 对 `dev.*` 不加 `v` 前缀。
- 更新规则见 `version-mismatch-update` 补丁（不等即更新）；签名私钥 `MYGO_UPDATER_PRIVATE_KEY` 为仓库 secret（`mygo keygen` 生成，勿入库、勿丢失）。

## 六、版本与 CHANGELOG 约定

- mygo.json `version` 可为 `MAJOR.MINOR.PATCH` 或 `dev.*` 形态；**构建版本以 CHANGELOG 最新 `## dev.*` 章节为权威来源**：tag = 章节名 + 构建提交前 7 位（如 `dev.202701010621.b514036`——日期时间取自章节名，不再取系统日期），Release 说明由 `section_of` 从 tag 去尾段回退命中该章节；发布后把完整 tag 写回 mygo.json——仓库 version 记录最近一次 dev 构建。相关校验正则为 `dev\.[0-9]{8,14}(\.[0-9a-f]{7})?`（章节名 8~14 位、可带 7 位提交后缀）。
- CHANGELOG.md：新章节在前，`## <version> - YYYY-MM-DD`，正文只用三级标题 `### 新增`、`### 变更`、`### 修复`、`### 其它`；**非软件代码的更改（工作流、文档、流程、补丁管理等）归入 `### 其它`**；手工 dev 章节是 Release 说明的来源之一。**合并上游时：新建手写 dev 章节（如 `dev.202612312213`）置于文件最前，上游带来的条目收录其中并以「（上游）」前缀标记（例：`- （上游）以管理员权限运行时在标题栏显示提示`），本分支独有改动也全部写入该章节，不再单列上游版本章节**。**依赖升级（如 MyGo 等）带来的条目以「（依赖）」前缀标记**，与上游 MTE 代码的「（上游）」前缀区分。条目保持简洁，一条只描述一项修改，避免冗长复合句；同类新增设置可合并为一条表述。`（上游）`/`（依赖）` 前缀按改动实际来源判断，不看上游提交类型或标题：上游仓库代码或本地补丁的修改（即使夹在 `chore(deps)` 等依赖升级提交中）标 `（上游）`；只有真正来自 MyGo 等依赖升级本身的能力、接口或行为变化才标 `（依赖）`。
- **品牌变更不写入更新日志（CHANGELOG）**：应用名/命令名/标识等品牌适配（如 `MTE`→`MTE(pre beta)`、`mte`→`mte-prebeta`、`MTE[管理员]`→`MTE(pre beta)[管理员]` 等文案或标识调整）属于本分支内部适配，不写进任何 CHANGELOG 章节（含合并上游时的新建 dev 章节）。
- 校验命令：`go run ./.github/scripts/releasenotes -version <version>`。

## 七、有意保持与上游一致的部分（合并时勿"顺手修改"）

- `--mte-*` CLI/安装参数、编辑器 ID `mte.*`、transfer 格式 `application/x-mte-*`、`mte-view://`、LSP ClientInfo、Go 模块路径 `mte`、`%TEMP%/mte-cli` 临时目录名。
- 工作区配置目录 `.mte/`（与上游共享项目级设置，**有意不隔离**；若改名会在用户项目里产生未被 gitignore 的新目录）。
- NSIS 宏与变量名（`MTE_EXT_*`、`Mte*`）、loc 的键名、测试夹具中的 `Open-Mte/Mte`、`C:\Apps\MTE\...` 等任意路径。
- README 顶部指向原版 Open-Mte/Mte 的说明段。

## 合并后检查清单

1. `go tool mygo generate` + `go tool mygo i18n check -generated`（loc 值变动后必须重新生成 catalog_gen.go）。
2. 核对 mygo.json 身份值：`name`、`identifier`、`slug`、`updates.github`、`updates.tagPrefix`、`linux.command`。
3. grep 上游是否带回硬编码：`"MTE"`、`shell\MTE`、`com.example.mte.`、`bin/mte`、`mte-open.desktop`、`Join(dir, "MTE")`。
4. 核对 `resources/*/bin` 文件名仍为 `mte-prebeta*`；installer.nsh 含 `MTE(pre beta).exe` 且保持 UTF-8 BOM。
5. `CGO_ENABLED=0 go test ./...`、`go tool mygo vet .`；工作流有改动时跑 actionlint。
6. 触发一次 dev.yml 构建冒烟，确认标签补全与 Release 说明来源符合预期。
7. 按差异变化更新本文件。
