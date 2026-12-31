# AGENTS.md

本文件面向在本仓库工作的编码代理，说明项目目标、构建/测试方式、代码约定、领域不变量和发布流程。面向用户的介绍、安装步骤和功能说明在 [README.md](README.md) / [README_ZH.md](README_ZH.md)，不在这里重复。

## 项目概览

ChargingRecord Evolution（短名 `CRecord Evolution`）是一个 Android 模块（id=`CRecordEvolution`），用 Go 二进制 `batteryd` 读取电池 sysfs、结合充电会话估算健康度与容量，并把结果写入管理器的模块描述；模块自带一个四页 WebUI（概览 / 健康 / 历史 / 设置），数据保存在本机 SQLite。

**命名分两层**：模块 id 固定 `CRecordEvolution`（安装路径、数据目录、资产名前缀、代码标识符）；展示短名 `CRecord Evolution` 只用于空间受限或与模块元数据强关联的场合——`module.prop`/`module.yaml` 的 `name`、Release 标题、WebUI 顶栏与浏览器标题、安装器 fallback；完整品牌名 `ChargingRecord Evolution` 用于空间充足的正式文案——README 标题与正文、设置页关于卡、`THIRD_PARTY_NOTICES.txt`。有关联的字段必须同层统一（模块 `name` ↔ Release 标题 ↔ 安装器 fallback 用短名；README ↔ 关于卡 ↔ 许可用全名），不要写 `ChargingRecord`、`Charging Record`、`CRecordEvolution Evolution`、`CRecord Evolution ML` 之类的变体；ML 变体与 stable 同名，只靠 `version` 后缀 `-ML`（模块 Version 字段）和资产名区分，**不改 `name`**，模块描述保持与 stable 一致的纯状态卡。不属于展示名的历史遗留保持原样：旧模块 id `Charging_Record`（README 升级提示、`describe_test.go` 夹具）与 `go.mod` 的模块路径 `charging_record`。

- 业务逻辑全部在 `cmd/batteryd/`；`service.sh`、`action.sh`、`customize.sh` 只是 POSIX sh 引导/交互壳，由 root 管理器执行。
- WebUI 源码在 `webui/`（Preact + Vite，ES module/JSX），构建到 `webroot/`（生成目录，不提交）。
- 支持 KernelSU / APatch / MMRL 的 WebUI；Magisk 通过标准 META-INF 刷入桩安装；只发布 arm64 静态二进制。
- 纯本机运行：无网络请求、上传或遥测。

### 两种构建变体

| 变体 | 构建差异 | 产物 |
| :-- | :-- | :-- |
| stable | 默认构建（`channel=stable`） | `CRecordEvolution-{versionCode}-{version}.zip` |
| ML 实验版 | 注入 `-X main.channel=ml`；CI 把 `version` 改成 `{version}-ML`、删 `updateJson`，`name`/`versionCode` 不变 | `CRecordEvolution_ML-{versionCode}-{version}.zip` |

两个变体 id、名称相同，互斥安装；`updateJson` 只指向 stable，ML 只能手动刷入。

## 设计原则

- 区分直接观测、内核报告、计算值、统计估算与预测。缺失字段按能力降级，单位和指标含义在各页保持一致。
- 容量结论可追溯到会话和采样。概览看当前状态、健康看老化、历史看事件，会话详情展开逐点数据。
- 守护进程安静记录，避免打卡、焦虑提示和日常打扰。无账号、网络请求与遥测，数据保留在设备。
- 新功能按用户价值、数据准确性、证据强度、只读监测定位、运行及维护成本评估。把采样开销、历史保留与前端体积视为产品质量约束。

## 构建与测试

### 本机命令

```sh
go test ./... -count=1
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o bin/batteryd ./cmd/batteryd

pnpm install --frozen-lockfile
pnpm run verify   # build → 离线扫描 → 192 KiB gzip 上限
pnpm run test:ui  # vitest 纯逻辑单测（派生模型、时间轴、图表、命令拼装/请求代际、轮询调度、prefs/lang、snap 恢复；node 环境，不进产物）
pnpm run smoke    # 无头 Edge/Chrome + mock 宿主，MD3（scripts/smoke.mjs）与 HyperOS（scripts/smoke-hyperos.mjs）两套，四页/分页/趋势/gate 截图
pnpm run shots    # 重新生成 README 的 10 张截图（390×844 深色；会覆盖 .github/images/）
pnpm run format   # Prettier 写回 webui/、scripts/、vite.config.js；format:check 只检查不写
```

- Go 版本以 `go.mod` 为准；SQLite 用纯 Go 的 `modernc.org/sqlite`（无 CGO，Windows 可直接跑测试）；Node/pnpm 版本由 `package.json` 固定。
- 真机数据回放：`CRE_MIDWIN_DB` / `CRE_REPLAY_DB` 指向导出的 `battery.db` 时会跑中段/放电校准与重复记录清理的回放用例（复制到临时库、不改原文件）；未设置或文件缺失自动 skip。`CRE_REPLAY_DB` 用例会打印 sessions/discharge 清理前后的行数。
- `bin/batteryd`、`webroot/`、`node_modules/`、`artifacts/` 都不提交。Vite root 在 `webui/`，入口 `webui/index.html`，产物固定到 `webroot/`。`pnpm run dev` 起本地开发服务器。
- **产物两条硬约束**：完全离线（CI 扫描 `fetch`/`XMLHttpRequest`/远程 URL/远程 import）与 gzip ≤192 KiB（`scripts/check-size.mjs` 的 `LIMIT`，统计 `webroot/` 全部运行时资源；HyperOS 资源按需加载，首屏不加载 Material Web）；改依赖或大段代码后先跑 `pnpm run verify`。`build.modulePreload.polyfill` 必须保持关闭（它会注入 `fetch`）。`check-offline.mjs` 同时扫描 `.svg` 与协议相对 URL（`//host/path`，JS 行注释不算命中），新增产物类型时记得把它加进 `TEXT_EXT`。
- `scripts/` 里的仓库根路径统一从 `scripts/lib/root.mjs` 取（`fileURLToPath`）：`new URL('..', import.meta.url).pathname` 在含空格/中文的检出路径会保留 `%20` 并多出 Windows 盘符前缀，导致误报 `webroot/` 缺失。

### WebUI 冒烟检查

改 `webui/` 后先 `pnpm run build`，再 `pnpm run smoke`（起静态服务、注入 mock `ksu.exec`、截图写到 `artifacts/smoke/`；串行跑 MD3 与 HyperOS 两套脚本），或 `pnpm run dev` 手测。纯逻辑（派生模型、时间轴文案、趋势/档案图表模型）补 `src/**/*.test.js` 并跑 `pnpm run test:ui`——smoke 只证明渲染链，覆盖不到模型分支。至少检查：四页切换且无 console 报错、`assets/*` 与 `boot.js` 无 404；设置页的分组布局、展开状态、深浅色/纯黑/取色/语言（底栏断言 80dp/24dp/12sp/64×32 指示器）；历史页 7/30/90 天与筛选、滚动加载、详情与趋势小图展开、长期档案主卡；无 `ksu` 时显示 gate 页而非白屏。HyperOS 另断言悬浮底栏边距与命中区、资源缺失时回退 MD3 并保留偏好。

### 不能本地验证与测试要求

无 Android 真机：root 管理器执行脚本、KSU/APatch/MMRL WebView 的 `exec`/edge-to-edge/CSP、Magisk 安装升级流程只能通读推演；涉及这些路径必须声明「未在真机验证」并给最小验证步骤。

- 改 Go 逻辑必须补/改测试，`go test ./...` 全绿、`go vet ./...` 通过。
- 改 shell 至少 `bash -n customize.sh action.sh service.sh`；不要用 bash 语义「修正」POSIX sh，不在 Windows 跑安装流程。安装器**不选语言**（跟随系统/旧偏好）；**安装确认按风险分级**：普通升级/同版本重刷/首次安装直接进行，只有降级或 stable↔ML 跨通道才要求音量键确认；读不到 `getevent`/`timeout` 时自动安装并打印警告、不能误取消。
- 改 shell/元数据（三个 `.sh`、`module.prop`、`module.yaml`、`module.json`、`update.json`、`package.json`）会触发 CI 的 `meta` 工作流：bash 语法、CRLF、module.prop 必填键与 id/version/versionCode 格式、`package.json` 与 `module.prop` 版本一致、JSON/YAML 可解析。本地可照 `meta.yml` 的步骤自查；**改版本号必须同时改 `package.json`**，否则 CI 直接失败。
- 改 `module.yaml`/`module.json` 后用 YAML/JSON 解析器校验；改 README 任一侧同步另一侧并检查标题锚点。
- 本地打包确认 `.sh`、`module.prop`、`META-INF` 文本是 LF（CRLF 会让 mksh 报 `: not found`/`syntax error`）。

## 代码风格

### Go

- 使用 `gofmt`；新逻辑写成可测试纯函数，I/O 与状态机分层。
- 错误向上返回并保留上下文；影响结算/存储的错误不得静默吞掉。
- 面向用户字符串走 `uiText`/`uiKV`；内部日志、events 表、stderr 保持中文。
- 新增数据字段同步 `cmd/batteryd/jsonout.go` 与 WebUI，保持「缺失即省略、按可用字段降级」。

### 计量单位与命名约定

- **后缀即量纲**：`*UV`=µV、`*UA`=µA（带符号）、`*UAh`=µAh、`*UAs`=µA·s（÷3600 得 µAh）；新增字段必须带可判量纲的后缀。换算只在展示层（`mV`/`mAh`/`mΩ`），采样、积分、kv、`Snapshot` 与 JSON 出口都传原值。
- DB 列名是历史遗留、**不代表单位**：`sessions.ua`=会话累计电量 µA·s、`sessions.cc`=会话期采信的电量计差分 µAh（0=未采信）、`estimates.mah`=µAh、`samples.cc`=charge_counter 读数 µAh（0=未采到）、`discharge.uah`=µAh。以 Go 字段名与 `schemaDDL` 行尾注释为准。
- `counter` 指电量计 `charge_counter`；`CC`/`CCSeg`/`CCCT` 专指恒流充电段，两套词汇不得混用。
- kv 键名与 JSON tag 是设备端/前端契约：改名只改 Go 常量名，字符串值原样保留（`ema_ua`、`sess_cc_acc`、`sess_cc_last`、`dis_last_cc`、`cur_scale`；tag `uah_mah`、`peak_h_rel`、`current_scale`）。
- sysfs 节点名沿用内核原名（`charge_counter`、`current_now`、`charge_full`、`charge_full_design`）。

### POSIX sh

- shebang 固定 `#!/system/bin/sh`；不用数组、`[[`、`local` 等 bash 特性；变量加引号，路径用 `$MODPATH`/`$MODDIR`。
- 输出走 `ui_print`（缺失回退 `echo`），取消用 `abort`（缺失才 `exit 1`）；安装器总输出约 8~14 行。
- 安装器不再选择语言（2026-11 按 issue #9 定稿）：语言跟随系统/旧 `data/lang`（探测不到回退英文），安装器不写 `data/lang`。
- **安装确认按风险分级**（2026-11 issue #9 讨论后定稿）：首次安装、普通升级（versionCode 变大）、同版本同通道重刷都直接安装，不读音量键（管理器自己已有安装确认，KernelSU/APatch 有模块信息弹窗；Magisk App/recovery 无，但普通安装仍不额外打断）。只有检测到**降级**（目标 versionCode 更小）或 **stable ↔ ML 跨通道**时，才打印「已安装 vX(code) 通道 → 本次 vY(code) 通道」并要求音量键确认（音量+ 继续 / 音量- 取消，30 秒超时取消）。
- 通道判定：`module.prop` 有 `updateJson=` 行 = stable，没有 = ML（CI 打包 ML 时删掉该行）；`versionCode` 非数字/读不到时不比较。
- 应用内安装与恢复模式用同一套按键，**不按 BOOTMODE/管理器类型跳过**（2026-10 实机确认 LSPosed/Zygisk 系在 App 内也能读音量键）。只有读不到 `getevent`/`timeout` 时才自动安装，绝不能误取消；风险场景同样打印警告后继续。
- **恢复模式（原位安装）无法判定降级/跨通道、也无法保留旧数据**：Magisk/KernelSU 的 installer 在 source `customize.sh` 之前先 `rm -rf` 安装目录再解压，此时 `$oldmod == $MODPATH`、`$oldprop` 已是本次包。安装器必须显式打印该限制，不能假装检查过。
- 升级保留旧 `data/` 时用新二进制 `batteryd upgrade-collectors <旧模块目录>` 一次扫描 `/proc`，按可执行文件、参数和启动时间核对旧采集器身份；仅在与 PID 文件一致时停止该进程。无法确认已停止则中止。迁移持有旧库对应的 daemon flock，备份和换入前再次检查锁文件身份与旧进程。其它文件复制到 `$MODPATH/data.new.$$`，跳过 `battery.db` 及其 SQLite 日志文件。用新二进制 `batteryd backup <旧库> <暂存快照>` 生成自包含快照，校验成功后整体换入数据目录。暂存或换入失败时，只恢复这次确实停掉的旧服务，然后交管理器中止升级。
- `batteryd backup` 和 SQLite 导出都使用 SQLite Online Backup 在同一只读事务内复制并核对会话数。校验通过后才替换备份，源与目标同文件或目标指向 SQLite 辅助文件时拒绝写入。恢复先暂存并校验输入（包括已提交 WAL），再由 SQLite 将目标库的 WAL 合并回主库，保存 `.before-restore` 并替换当前库。`batteryd check <db>` 校验文件完整性。
- `service.sh` 是**监督循环**而不是 `exec`：`batteryd daemon` 退出码 0（已有实例/正常退出）或 130/137/143（被信号结束，管理器/安装器接管）时不再拉起；其它退出码按 5s→300s 退避重启（连续存活 ≥10 分钟重置退避），并把重启写进 `data/batteryd.log`。不要在 service.sh 里再无条件 `exec`，否则 daemon 崩溃/结算连败后采样会永久停止。
- `read_key` 只采纳 `DOWN`，忽略 `UP`/`SYN`（否则一次按键的抬起会被当成两次）。回归：风险确认时按一次取消。
- `SKIPUNZIP=0` 时已解压到 `$MODPATH`，不要重复 `unzip`，仅缺 `module.prop` 时兜底一次。
- 只发 arm64：用 `$ARCH` 门控（缺失跳过），非 arm64 直接失败。
- 交互文案走 `T`/`L`，语言探测顺序与 `i18n.go` 一致（升级沿用 `data/lang`，否则系统语言，探测不到回退英文）；不把逻辑改动混进文案替换。
- 只给 `bin/batteryd` 设权限，**不要给 webroot 加 chmod/set_perm**。

### WebUI

- Preact 10.29.8 + Material Web 2.5.0 渲染，`ui/material.jsx` 把 `md-*` 组件封装成统一形状（卡片、读数格、列表行、分段），交互控件使用上游默认形状与反馈。新增运行时依赖需更新 `THIRD_PARTY_NOTICES.txt`，所需资源随包离线交付。界面风格两套：默认 MD3，可选 HyperOS 4（`cre_style=md3|hyperos`，`ui/hyperControls.jsx` + `ui/hyperos.css` 自绘控件；资源按需加载，缺失时回退 MD3 并保留用户偏好）。两套风格共用同一份页面模型与取数逻辑，只在渲染层分叉。
- **MD3 卡片表面**：卡片内可点行（`md-list-item`）不自己画圆角，由卡片 `overflow: clip` 按 `var(--radius-md)` 裁剪，按压/悬停状态层不会在四角露出直角。outlined/filled card 是 **elevation level 0**：只用 surface-container 色阶 + 1dp outline-variant 描边表达，**不投阴影**（Material 内置 elevation 的 2px spread 环更像描边，统一 `--md-outlined-card-container-elevation: 0`）。层级分配：`--card` = surface-container-low（取色主题下取宿主 `--surfaceContainerLow`），底栏 `--nav-bg` = surface-container（取色主题下 `--surfaceContainer`），浮层（下拉菜单）用 surface-container-high（`--chip`）。描边只经 `--card-outline` 控制：内置主题用 `--border`（outline-variant），`data-black='1'` 纯黑模式卡面与背景几乎同色，换 `--outline` 保证 3:1 可辨。不要再给卡片单独写 border/box-shadow，冒烟 `cardSurface` 断言「无阴影 + 有描边 + 深浅主题 `--bg`/`--card` 确实不同」。关于卡 `.about-hero` 顶部圆角要与卡片一致（`var(--radius-md) var(--radius-md) 0 0`），否则底块会盖住卡片圆角。
- **MD3 规范落点（改样式前先对照）**：
  - **类型梯度**：`--text-*` 逐项对应 M3 baseline type scale——`micro`=label-small 11/16（只用于图例、轴标签等极窄辅助文字，不用于正文说明）、`label`=label-medium 12/16、`body`=body-medium 14/20、`body-lg`=body-large 16/24、`title`=title-medium 16/24、`title-lg`=title-large 22/28、`value`=headline-small 24/32、`headline`=headline-medium 28/36、`display-sm`=display-small 36/44、`display`=48（介于 display-medium 45 与 display-large 57 之间的专用主读数）。行高写 M3 的固定值（16/20/24/28/32/36/44），`--leading-*` 只给会换行的正文/大数字用。
  - **字重**：M3 只有 regular/medium；标题、卡片标题、按钮、标签用 `--weight-medium`，大号读数（健康度百分比、当前电量）用 regular。`--weight-semibold` 是**规范外的例外**，只许给自绘数据读数（指标数值、图表读数）；不要用它加粗标题来「增强层级」。
  - **颜色角色**：文字只用 on-surface / on-surface-variant（`--fg`/`--dim`/`--mute`）；`--state-ok`/`--state-warn` 是状态语义色（实测、存疑，≥4.5:1，取色主题映射 primary/tertiary 并进对比度纠偏），`--err-*` **只用于错误**，不得拿来标普通状态；`--blue`/`--purple`/`--orange` 是 host `--tertiary`/`--secondary` 的图形系列色，**只画图表**，不作文字色（宿主角色不保证对比度）。
  - **对比度**：正文 4.5:1，非文本图形（图表线/柱、SOC 条轨道、组件描边）3:1。图表低强调色 `--chart-dim` 深浅主题统一 3:1（浅色不要用更低的值）；描边用 `--outline`（3:1），分隔线才用 `--border`/`--border-soft`。
  - **尺寸**：图标 24dp（`svg` 自带 24dp keyline，`.icon` 外框统一 24px），按钮内图标 20dp；触控目标 48dp（视觉小于 48 的控件用不可见 `::before` 或负边距扩命中区，紧凑下拉 `.cselect-btn` 即此法）；按钮/下拉视觉高 40dp。
  - **图表**：坐标轴与图例文字 12px、颜色 `--mute`（Material data visualization）；`charts.js` 的 `svgTsLine` 纵轴刻度用 `axisFontSize`/`axisText` 随画布缩放，20px 的简图与迷你预览传 `noAxis` 不画轴，量程由卡片标题/读数行承担。会话详情的多轨轨道用 `svgTrack`：图内不写文字（刻度在轨道左侧刻度列，十字线不会压住刻度），网格线按调用方给的刻度画。
- 统一 JSX；不用 `h()`/`E()`，新代码拆小函数/组件，别把 `Overview`/`History` 重新写胖。**不引入 htm**（Apache-2.0 与 GPL-2.0-only 不兼容）。
- 静态图标放 `webui/src/assets/icons/*.svg`，由 `app.css` 的 `mask-image` + `currentColor` 着色；组件里不内联 `<svg>`。图表 SVG 由 `charts.js` 运行时生成。底栏图标用 Material Symbols Rounded / Material Icons（outlined/filled，Apache-2.0，来源与许可记录在 `THIRD_PARTY_NOTICES.txt`）。
- `webui/index.html` 只做入口壳；`public/boot.js` 在 `<head>` 同步加载；`/internal/insets.css` 用占位符交给 `vite.config.js`。
- 源码按职责分：`i18n`、`core`、`contrast`（颜色解析/WCAG 对比度）、`charts`、`appearance`（强调色和字体偏好）、`prefs`（localStorage 偏好读写）、`langPref`（`data/lang` 解析/竞态裁决）、`stylePref`（界面风格偏好）、`pollScheduler`（单链轮询调度）、`ui/`（context/components/ChartSurface/overview/overviewModel/health/healthModel/settings/settingsModel/cellsSetting/collapsingTopbar/snapRestore/materialRuntime/styleResources/navIndicator/hyperControls/hyperos.css/hyper-*.css）、`history/`（History/HistoryControls/HistorySummary/TimelineList/timeline/trends/useHistoryData/historyCommand/historyView）、`assets/icons/`、`useDocPolling`/`useUiPrefs`/`usePagerNavigation`、`main.jsx`；模块间 import/export，不退回全局变量。
- 取数与命令拼接的复用层：`core.runJsonDoc`/`parseJsonResult` 是「执行命令 → errno/stdout/JSON/结构校验」的唯一实现（概览轮询与历史页共用，错误统一 `{key,vars}` 走 i18n）；`historyCommand.buildHistoryCmd` 只接受枚举/安全正整数并填固定模板，`--before` 必须来自 `Number.isSafeInteger`；请求落地用 `createHistoryRequestTracker` 的「代际 + 参数键」双校验，追加分页在整页重载在途时直接忽略。`cellsSetting.buildCellsCmd` 只接受 `physical|voltage` 与 `auto|1|2` 枚举（其余入参返回 null，不拼进 root shell）；写入后必须回读一份 `json` 校验依据与取值，再调 `useDocPolling.reload()` 同步页面数据，回执只存 i18n key。
- `core.run` 的只读请求可按 cbName → promise → directCb 探测执行协议，cbName 观察窗 4s。写入请求复用已识别的传输（默认 cbName），只派发一次，使用总超时 15s，回执未收到时标为结果未确认。所有结束路径清理 `window['__cr_cb_*']`。`syncModuleLang` 入参先过 `zh|en` 白名单再拼常量命令。
- 轮询只用 `pollScheduler.createPollScheduler`（代际令牌保证任何时刻最多一个待定 timer、隐藏时不取数也不排程、stop 后旧链无副作用）；不要再在 hook 里手写 setTimeout 链。`useDocPolling` 只负责取数/去重/退避参数。
- 偏好读写统一 `prefs.readPref`/`writePref`（含白名单与 storage 异常兜底），默认值与白名单逐字保持；`useUiPrefs` 用 `langTouched` 作废迟到的 `data/lang` 响应，`charts.pickPairs` 跳过 null/'' 缺值（`Number(null)=0` 会造出 ts=0 假点），底栏 snap 的关闭/恢复只经 `ui/snapRestore` 控制器。
- 可测纯逻辑放同级 `*Model.js`（如 `buildOverviewModel(doc, lang, t)`），取数与副作用放 `use*` hook，组件只编排渲染；`App` 只组合 hook。
- 间距节奏：组件/区块级（卡片内边距、卡间距、列表行间距）走 4px 网格（`--space-*` 或 4 的倍数）；文本块内部 1–3px 的光学微调（行盒、字重、图标视觉居中造成）允许保留，不要为凑网格破坏对齐。`app.css` 里新增的卡片/区块间距必须落在网格上。
- 设计变量集中在 `:root`：`--space-xs..xl`、`--radius-sm..xl`（+`--radius-sheet`）、`--text-micro/label/body/body-lg/title/value/hero-unit/headline/display-sm/display`、`--weight-regular/medium/semibold/bold`、`--leading-tight/snug/body`、`--z-statusbar/topbar/banner/dock/local`、`--touch-target`、`--motion-fast/normal/ease/press-scale/sheet-offset`；颜色走主题/宿主 token（`--data-*` 与 `--err-*` 是数据/状态语义色）。**新增 font-size/font-weight/z-index 一律引用档位，不再写裸 px**；冒烟同时断言两组 token（`--space-md=12px`、`--radius-lg=16px`、`--touch-target=48px`、`--motion-fast=.12s` 与 `--text-micro/body-lg/headline`、`--weight-semibold`、`--leading-body`、`--z-banner<--z-dock`）。
- `webroot/` 生成目录：不手改不提交；样式改 `webui/src/app.css`，逻辑改 `webui/src/`。
- 用户数据只用 `textContent`/Preact children；唯一 `dangerouslySetInnerHTML` 是 `charts.js` 内部生成的数据驱动 SVG。
- 可交互元素要有语义：分段/档位按钮带 `aria-pressed`、可展开的格子带 `role="button"` + `tabIndex` + `aria-expanded` 并支持 Enter/Space；自定义可点区域不小于 44px（Material 组件自带 48dp 命中盒，视觉小于 48 的控件用 `--touch-target` 负边距扩命中区，如 `.sd-grip`）；键盘聚焦被滚进视口时要避开顶栏/底栏（`.page` 的 `scroll-padding-*`），自定义可点节点要有可见焦点环（`[tabindex='0']:focus-visible`，Material 组件由 `--md-focus-ring-color: var(--accent)` 提供）；对比度不足的 `--faint` 已提到 ≥4.5:1，新增弱化色不得低于它。
- 图表 SVG 统一 `aria-hidden="true"`（读数信息由卡片标题/最新值/读数行/caption 承载），不要给无名称的 `role="img"`。但**交互面本身要能用键盘**：`ui/ChartSurface.jsx` 在有 `onSelect` 且调用方给了 `label` 时会加 `role="group"` + `tabIndex=0` + `aria-label`，←→ 逐点、Home/End 到首尾、Esc 取消，读数行 `aria-live="polite"`；健康页档案图外层已有键盘 wrapper，因此不传 `label`（避免出现两个 Tab 停靠点）。点按选点只用 `tapIndex` 定位命中槽，再按 `clientX` 取最近点（`e.isTrusted` 时）——命中槽在小图/抽稀图上会重叠，按 DOM 顺序会选中相邻点。
- **全局 reset 与自定义元素宿主**：`*{margin:0;padding:0}` 会命中 `md-*` 宿主元素，把 Material 写在 `:host` 上的内边距抹掉（按钮的左右 24px 文字留白、md-dialog 的 `::slotted` 24px 都是这样丢的）。新增 `md-*` 组件样式前先确认它的内边距写在 shadow 内部还是宿主上；宿主内边距要靠 `ui/material.css` 里的规则恢复（现为按钮 `padding-inline: var(--_leading-space) var(--_trailing-space)`），弹层槽位元素（如 `.sd-toolbar`/`.sd-scroll`）自带 24px 内边距，`.sd-inspector` 用负边距横贯。不要为此把全局 reset 收窄成标签白名单——那会改变所有组件的布局基线。
- 轻量动效约定：`.chip`/`.seg-btn`/`.navitem`/时间轴卡片/趋势格的按压反馈是 120ms `scale()`；详情、趋势与设置分组展开用 `softIn` 140ms 淡入，分组箭头随状态转向。会话入口原位淡入，底部弹层与遮罩分别轻推入场和淡入。新增反馈仅动画 transform/opacity，≤200ms，`prefers-reduced-motion` 下停用动画与过渡。
- 语言切换的 `syncModuleLang(lang, onResult)` 要看 `errno/unconfirmed` 回执：写 `data/lang` 失败时设置页语言项用 `error`/`errorText` 提示（语言已切换但模块描述没跟上），不能静默；成功后才跑 `batteryd once`。`useUiPrefs` 的偏好写入统一走 `savePref`：localStorage 写失败（隐私模式/配额）置 `prefError`，外观分组末尾渲染 `role="status"` 的 `.set-notice`，下次写入成功即清除。
- 页面结构：`#app` 是横向 ViewPager（`overflow-x:auto`、`scroll-snap-type:x mandatory`、`overscroll-behavior-x:contain`）；`#pager-track` 宽 400%，四个 `.page` 各 25% 宽、独立纵向滚动，页面 padding 预留展开顶栏和底栏高度；gate 分支用 `#app.is-single` 单页模式。原生 scroll-snap 负责页面横滑和回弹；历史工具条是一行三项（记录/趋势分段 + 时间范围/类型两个紧凑下拉），<360px 退回两行。**标题树**：每个 `.page` 是 `role="tabpanel"`，页内卡片标题统一 `<h2>`（历史页每个日期组是一个 `<h2 class="tl-date">` + `aria-labelledby` 的 section；设置页折叠分组用仅读屏可见的 `<h2 class="sr-only">`，标题文字仍由按钮提供），离屏页用 `inert`，不要让非活动页的控件进入 Tab 顺序。
- 组件解剖：历史摘要是一张三列 KPI 条（`HistStrip` + `HistStat`，`role="group"` + aria-label），指标格/摘要卡「标签在上、数值在下」（历史摘要卡与概览指标格一致；单位写进标签时数值列只放分组数字）；记录卡「标题行（标题 › + 时间 + 状态药丸）→ 主读数 → meta → SOC 条」；卡片里的图表读数行用 `aria-live="polite"`，图表交互面按上面的键盘约定处理。
- `usePagerNavigation` 在原生 scroll 事件、底栏拖动和弹簧动画每帧按实际滚动进度同步 MD3 的 `#titleTrack` 与 Material Web 导航组件的最近页选中状态。原生滚动吸附并停稳 90ms 后才提交 `page`，弹簧到目标页时提交，取数跟随已提交页。点击与底栏松手统一使用弹簧参数（stiffness 322.2、damping 32.31、mass 1），由 `ui/snapRestore` 在拖动/弹簧期间暂停吸附，并在到达目标时恢复。
- 底栏拖动：`.dock-inner` 使用 `touch-action:none`，监听 touch 和非触摸 pointer 两条路径；方向为「向右拖到下一页」，松手吸附最近页，取消回到已提交页。拖完用 capture 阶段吞掉 click；`touchmove` 在拖动时调用 `preventDefault`。不要对 `.dock-inner` 调 `setPointerCapture`，避免按钮 click 被重定向。
- 顶栏是四标题横向 track 与固定背景。标题按进度平移并用 `max(0, 1-|progress-i|)` 淡出；`id=pageTitle` 归已提交页。`ui/collapsingTopbar` 按横滑进度在相邻页的纵向折叠量之间插值，直接更新 `.topbar-bg`/`.topbar-titles` 的 transform。阴影挂在 `.topbar-bg` 并裁掉顶边 blur；安全区继续使用 `--inset-*` 回退链。

### 双语文案与格式

- Go 用 `uiText`/`uiKV`；WebUI 用 `LANGS` + `LangCtx` 的 `t()`/`plural()`（两份字典同时补 key，组件禁止硬编码中文）；shell 用 `L()`/`T`。内部日志、events、stderr 保持中文。
- 数字与复合单位留空格（`%d mAh`、`%d ℃`）；中文百分号/量词紧跟数字（`健康 92%`、`循环 210次`）。英文描述用 ` | `、中文用「｜」；日期按语言分流（`fmtTs`/`fmtRange`）。
- **容量读数只有一种写法**：`core.fmtMah(v)` = 千分位 + ` mAh`（`12,345 mAh`）；不要再写 `fmtInt(v) + ' mAh'` 或裸数字。只显示分组数字时用 `fmtGroup`（摘要卡把单位写进标签是既定例外）。**温度走 `core.fmtTemp(lang, v, digits)`**（英文 `°C`、中文 `℃`，数字与单位之间留空格），不要在模型里硬编码单位；带单位的数值格式化（温度/循环次数/循环当量/时长/电源轨）按语言放进 i18n（如 `cycles_value`、`cyceq_value`、`health_ccct_value`、`power_rail_value`）。
- **记录标题用单数**：一条记录是 `panel_ses`「Charge session」/ `panel_dis`「Discharge record」（中文无复数）；会话弹层标题是「Sample curves」，与充/放电方向无关。计数文案必须走 `plural()`：样本 `overview_meta_samples(_one)`/`sd_samples(_one)`、会话柱 `hist_session_count_one/_many`（不要用「个点」）、日期组 `hist_records_count(_one)`。
- 英文单复数必须走 `plural(lang, n, oneKey, manyKey)`（如 `hist_records_count_one` + `hist_records_count`），不要手写 `{n} records` 让 1 条显示成 "1 records"。
- **采信词汇只有一套**：证据样本与会话结算都说 `Counted` / `Not counted`（中文 `采信` / `未采信`），摘要说 `Counted sessions` / `采信会话`；「放电记录」的状态仍是 `Recorded` / `已记录`（它描述记录动作，不是采信结论），`Measured` / `实测` 只用于健康度来源。
- **错误与空态文案**：写清「发生了什么 + 下一步」（重试/去设置页刷新/复制诊断/更新模块），用 `role="alert"` 播报；不要把 `batteryd` 的 stderr 原样丢给用户（可保留在 `{detail}` 里），不要用「失败」了事。刷新（`once`）与语言写入失败也要给 `role="status"`/`alert` 回执，不能静默。
- 模块描述是两行状态卡：`💚 内核 : 92% - 6700 mAh • ♻️ 循环 : 301次` / `📏 实测 : 90% - 6300 mAh • 🌡️ 温度 : 41.1℃`（英文 `Kernel`/`Cycles`/`Actual`/`Temp`；`Kernel` 与 `Actual` 同为 6 字符、字宽几乎相等，所以第一列数值不靠字体相关的补位也能对齐；其余标签 `满充`/`设计`/`Full charge`/`Design`）。分段固定为「图标 标签 : 数值」，格间中文/英文都用 ` • `，数值内 `% - mAh`。**对齐靠 `descRuneEm`（Roboto Regular 实测字宽，em 千分位）＋ Compose 字距 `descLetterEm`（KSU/Magisk bodyMedium 0.25sp/14sp、APatch bodySmall 0.4sp/12sp，每字符都加）**：同列标签补空格让数值同列、第一格补到等宽让 ` • ` 同列、行尾补到等宽；中文标签等宽天然对齐，英文 `Kernel`/`Measured`、`Cycles`/`Temp` 靠字宽差补位（残差 <1 空格 ≈1.5dp，OEM 字体可能略差）。KernelSU/APatch 写**转义 `\n`**（java-properties 会还原成真实 LF，Android 的 `PrecomputedText` 只按 `\n` 切段，U+2028 不换行）；Magisk 不还原转义，退化成单行「行1 · 行2」且不补位。管理器按 `/data/adb/ksu`、`/data/adb/ap`（APatch 的规范工作目录；历史误写的 `/data/adb/apatch` 仅作兼容回退）、`/data/adb/magisk` 探测，描述排版与 diag 共用 `manager.go`（测试用 `managerKindForDesc` 覆盖）。**宽度自适应**：`descAvailableEm()` 读 `wm size`（优先 Override size）、`wm density`（优先 Override density）与 `settings get system font_scale`，按 `(dp−64)/font_scale/14sp` 折成可用 em（进程内缓存一次；读不到按 360dp）。标签逐级裁剪：全标签 → 紧凑（去掉循环/温度标签，只留图标）→ 仅图标。实测阈值（em 千分位，中文/英文）：全标签 19569/21656、紧凑 16669/17696、仅图标 13877/13956；即 393dp 屏两者全标签，360dp 屏中文全标签、英文紧凑，360dp+1.15× 字体中文紧凑、英文仅图标。描述不再带 ML 前缀（通道见 Version 字段的 `-ML` 后缀），宽度只按状态卡计算。**`module.prop` 不得写真实 CR/LF**（`WriteModuleProp` 负责清洗）。

### 文档

- README.md（英文，GitHub 默认首页）与 README_ZH.md（中文）章节/锚点一一对应，语言导航行在徽章区之后；英文首页保留明确的中文入口；公开文档只写本项目行为，不写来源归属。
- 设计笔记、过程规格、调研报告放本地工作区不提交；`docs/` 只放按命名规范格式化的论文 PDF。

### 提交信息（Git）

- 格式：`type(scope): 中文单行主题`，冒号后一个空格。主题说明「改了什么/修了什么」，约 ≤40 汉字，不以句号结尾，**不写 issue 编号、不加英文括注**（issue 归属走正文/PR）。type 沿用历史：`feat`/`fix`/`docs`/`chore`/`add`/`refactor`/`ci`/`perf`；`add` 是仓库既有用法（新增文件/数据/资产），不必为「标准」改成 feat。
- scope 用模块级小写词，历史常用 `battery`（daemon 业务）、`calib`（电流/容量/电量计校准口径）、`webui`、`ui`、`installer`、`release`、`stats`、`git`、`tooling`、`ci`；跨多处时选改动主体，不要凭空造新 scope。
- 正文默认要有：用 `-` 列表写 2~6 条，覆盖「根因（现象→机理）、改动要点、测试/回归」，写清楚为什么，而不是罗列文件；发布、元数据、纯文档一句话能说清的可省略正文。
- 提交前先 `git log --format='%h %s' -10`（需要时加 `%b` 看正文）对齐既有风格；提交/推送后确认 CI（Go / WebUI）通过。
- 改写已推送提交（amend/rebase/force-push）必须先得到用户明确指示，并用 `--force-with-lease`。

## 仓库结构

| 路径 | 用途 |
| :-- | :-- |
| `cmd/batteryd/` | Go daemon：采样、结算、容量估计、SQLite、description、各子命令 |
| `internal/` | 纯逻辑包：采样步长、趋势、CC/ICA/中段分析、量纲归一、设备节点发现（边界见 `internal/README.md`） |
| `service.sh` / `action.sh` / `customize.sh` | 启动壳 / Action 跑一次 `once` / 风险分级确认安装器 |
| `webui/` → `webroot/` | WebUI 源码（Vite）→ 构建产物（进 zip，不提交） |
| `scripts/` | 离线扫描、gzip 体积检查、无头冒烟（`smoke.mjs`）、README 截图（`screenshots.mjs`） |
| `module.prop` / `module.yaml` / `module.json` / `update.json` | 模块元数据与 KernelSU 展示/更新（`assetPattern` 只匹配 stable） |
| `META-INF/...` / `THIRD_PARTY_NOTICES.txt` | Magisk 刷入桩 / 随包第三方许可 |
| `.github/workflows/` | release（双变体发布）/ webui（守卫+冒烟）/ go（gofmt+vet+test）/ meta（安装器 shell 与模块元数据守卫） |
| `.release-baseline` | 更新日志基线（上一版发布内容 commit），CI 回写，勿手改 |
| `README.md` / `README_ZH.md` / `docs/` | 中英文档必须同步 / 论文 PDF 库 |

运行时数据只在 `$MODDIR/data/` 内；历史查询的明细按 90 天窗口取数，趋势点 ≤120 个/类，事件正文游标分页；按天汇总的长期容量档案（`daily` 表）永久保留，下发时压到 ≤120 点。

## WebUI 与宿主集成

### 取数协议

- 通过管理器 cbName 协议 `exec(cmd, '{}', 回调函数名)` 调用固定命令：`/data/adb/modules/CRecordEvolution/bin/batteryd json|once|history|diag`。
- `json` 顶层除概览/历史数据外还有两个实时块：`live`（status/cap/current_ua/voltage_uv/power_mw，`charging` 为进行中会话的 start_ts/start_cap/cap/acc_uah/secs/avg_current_ua/eta_min）与 `daemon`（心跳 version/ts/age_sec/stale）。两者字段缺失即省略：节点全读不到没有 `live`，`data/daemon.json` 缺失/损坏没有 `daemon`；旧 daemon 兼容靠这一点。`live.current_ua` 必须走 `normalizeCurrentUA`（已学刻度优先），**不得**下发原始读数；**符号约定固定为充电正、放电负**（`liveDirection` 按 status + 进行中会话判向，尾段 status=Full 仍按充电），不要跟随 `current_now` 原始符号——部分内核充电报负、放电报正（真机实测），透传会出现「充电中 -8.8A」；`power_mw = current_ua × voltage_uv ÷ 1e9`（双电芯总电压×总电流即总功率，不除电芯数，符号随电流）。ETA 由后端 `chargingEta` 纯函数算（参考满容量取 `charge_full`→`design`，速率优先本次会话平均电流，瞬时电流只在 status=Charging 时兜底，夹到 [1,1440] 分钟），只在充电方向（`liveDirection>0`）给出，放电中不给，前端只显示不推算。当前暂停发布和显示 `weeks_to_80`，待验证外推区间的覆盖率。另含 `dup_repair`（多 daemon 遗留重复记录的累计清理结果 `{ts, sessions, discharges, charge_mah}`）：清理过才出现，仅保留在 JSON 里供诊断，WebUI 不再展示；`charge_mah` 是累计从 `charged_ua_total` 扣回的充入电量（可能省略）。
- `json` 的 `evidence` 是健康度证据链：`{value_mah,design_mah,source,status,updated_at,sample_count,session_ids,algorithm_version,calibration_version,battery_epoch,battery_since}`。`status` 由后端判定为 `ready|learning|unavailable|uncertain|stale|error`（当前不产生 error）；`session_ids` 是当前电池档案最近至多 20 条有效会话的 `start_ts-end_ts`。估算与来源、时间及会话引用从同一只读快照取值。前端优先读 `evidence.status`，旧 JSON 无该对象时才回退本地推导。
- `diag` 只输出短文本（≤1800 字符）：机型/系统/root 管理器/电池节点/校准与最近会话摘要 + 最近一次校准或口径裁决 detail（≤160 字、带 `(Nd)` 时效）+ 最后采样时间；日志按关键词优先、启动行去重。**不得含序列号/IMEI/MAC/账号**；`getprop` 必须走 `diagAllowedProps` 白名单（manufacturer/model/device/release/sdk/abi），白名单外直接返回空。`supply=` 是首选供电设备，`node.<属性>=<路径>` 逐项说明实际解析到的读取节点。设置页「复制诊断」执行它写剪贴板（失败回退只读文本框）。
- 历史页用 `history --days 7|30|90 --limit 20 --type all|charge|discharge [--before TS]`（服务端接受 `--days` 1–90，前端白名单固定 7/30/90；`--view records|trends|page` 选返回块，`--since` 仅用于更早记录页的起点且必须小于 `--before`）：服务端合并充电/放电事件、按时间倒序游标分页，返回摘要与趋势点；摘要含有效会话的 `charge_mah`（累计充入）、`avg_mah`/`avg_secs`（平均每次充入/平均时长），无有效会话时省略；`trends.archive` 为长期容量档案（来自 `daily`，不受 `--days` 影响、最多 120 点），跨日均值附 `average_days`，原始最新点单独返回 `trends.archive_latest`；`json` 保持原样供概览/设置。
- `batteryd power` 在可读的 Android 15+ Pixel ODPM 设备上按需返回两次累计读数的差值 `energy_uj` 和 `duration_ms`。读不到时返回空列表。结果只供当次展示，不入库、不归因到应用、不参与健康度估算。
- `batteryd cells` 读写电池拓扑人工配置：`cells status`（打印生效值、依据与自动识别结果）、`cells set <1|2>`（物理电芯数）、`cells voltage <1|2>`（电压上报口径）、`cells clear [physical|voltage|all]`（缺省 all，两项必须能分别恢复自动识别）。`json` 的 `device` 块随之给出 `cells_physical`/`cells_report`（生效值，0=未知）、`cells_physical_src`/`cells_report_src`（依据：物理 `manual|serial_voltage|design_mismatch|model|unknown`，口径 `manual|vmax|vmin|vnow|single_voltage`）与 `cells_physical_auto`/`cells_report_auto`（排除人工覆盖后的自动识别结果）；手动值与自动识别结果分开下发，前端据此显示「自动识别（当前为 X）」。写入后 daemon 在下次状态翻转或周期重检时采用。
- 15s 超时；`ksu` → `APatch`/`apatch` 级联回退；无 `ksu` 显示 gate 页。命令必须是常量或固定模板拼接；`history` 参数只接受数字与固定枚举，不得拼用户输入或远端数据。

### Edge-to-edge / 系统栏

- `<head>` 用根相对路径请求 `/internal/insets.css`；KSU/APatch WebView 会拦截并铺满系统栏、下发 `--window-inset-*`（新版 KSU 另有 `--safe-area-inset-*`）。
- `<head>` 同时用根相对路径请求 `/internal/colors.css`（KernelSU / APatch / MMRL 等宿主注入 M3 调色板）：没有提供时样式为空/404，靠 `--primary`/`--background` 探测降级，设置里不出现取色档；**不能改成远程 URL**（离线约束）。
- 宿主源码依据（均为 2026-11 核对，变量名统一 camelCase，来自 Compose `ColorScheme` 成员名，不需要按管理器分支）：
  - KernelSU（tiann/KernelSU `730f644`）：`manager/app/.../ui/webui/SuFilePathHandler.java` 处理 `internal/colors.css`——**v3.0.0（2025-11-29）起**提供；仅当 `color_mode` 为 3~6（MONET_SYSTEM/LIGHT/DARK、DARK_AMOLED）或 `ui_mode=material` 时返回 `MonetColorsProvider` 的 CSS（v3.2.0 前只认 3~5），否则返回 **200 空 body**；`WebViewAssetLoader` 域名 `mui.kernelsu.org`、路径处理器挂在 `/`，根相对请求全被拦截，不会走网络（虽然 App 声明了 INTERNET 权限）；更老版本是 404。
  - KernelSU-Next（`035dbae`）：同文件，仅 Android 12+ 提供，`MonetColorsProvider.getColorsCss(context)` 始终返回系统动态色。
  - SukiSU-Ultra（`fae5788`）：同文件，门控与 KernelSU 相同（Monet 配色或 Material 界面）。
  - APatch（bmax121/APatch `e8e4651`）：`app/.../ui/webui/SuFilePathHandler.java` + `MonetColorsProvider.kt`，**build 11219（2026-08-02）起**提供，无开关门槛；`WebUIActivity` 组合 `APatchTheme` 后始终有 `MaterialTheme.colorScheme`（Android 12+ 且开启动态色才是壁纸色，否则为内置主题色）；组合完成前为空，前端用「重试 + 重挂 stylesheet（`?retry=N`，宿主按路径拦截）」兜底晚生成；更老版本 404。
  - MMRL / WebUI-X（MMRLApp/WebUI-X-Portable `3d87c20`）：`InternalPathHandler.kt` 的 `route("/internal/colors.css")` + `WebColors.kt`，**v212（2025-08-08）起**始终由 App 主题生成；当前 WebUI 引擎 `dev.mmrlx:webui.core` 闭源，拦截按旧版开源实现与 API 推断，未真机抓包。
  - Magisk（topjohnwu/Magisk `33bfff7`）：App **没有模块 WebUI 宿主**（无 `webroot`/`internal/insets.css`/`internal/colors.css` 处理），Magisk 只负责刷入；`webroot/` 只能被上述管理器打开。
- 宿主的 `colors.css` 变量集合覆盖 `--primary/--onPrimary/--surfaceContainer*/--outlineVariant/--background/--onBackground/--error` 等（KSU/APatch 硬编码 45 个；MMRL 反射 `ColorScheme`，可能多 `--primaryFixed*`；`--shadow` 实际不存在，文档有笔误）；缺失时前端退回内置三套主题，设置里不显示取色档。
- **宿主角色 token 不保证对比度，取色主题必须纠偏**：`--secondary`/`--tertiary` 由管理器自行映射，KernelSU(Miuix) + Monochrome 实测 `--tertiary=#000000`、`--secondary=#474747`，直接当图表线/会话柱会融进 `--card`（issue #13）。`applyThemeDocument` 在 `data-theme='my'` 时以 `--card`（含 AMOLED）为背景，对 `--accent/--blue/--purple/--orange/--rest-dot` 做 4.5:1 对比度纠偏（向 `--onSurface` 混合、保留色相，宿主值达标则不改），切回内置主题时移除内联覆盖；图表/徽章只引用这些 token，不要直接用宿主 `--tertiary`/`--secondary`。
- **明暗方案必须从宿主 `--background` 的相对亮度推导**，不能用 `prefers-color-scheme`：KSU/APatch 的 WebView 没有随管理器 `color_mode` 设置 dark 标志，`matchMedia` 不可信。`data-scheme`、`color-scheme`、`setLightStatusBars`、AMOLED 是否生效都跟随推导结果。
- head 里尽早 `ksu.enableEdgeToEdge(true)`，旧接口 `enableInsets(true)` 兜底；挂载时、350ms、`load` 各再调一次。
- 回退链：`--safe-area-inset-*` → `--window-inset-*` → `env(safe-area-inset-*)` → 0。**不删 insets.css 请求，不写死 inset**。
- 宿主没 edge-to-edge 不是 bug（KSU ≤2.1.2 / APatch ≤11142 本就内缩），页面不要再加 padding。
- **不要画 `#sysbar`/`#navbar` 对比带**（主题判断不一致会出黑白条）；inset 区交给页面背景；MMRL 的 legacy `setLightStatusBars()` 用 `syncStatusBarStyle()` 同步。

### 四页与设置项

- 概览设备信息使用 `device.model`（`ro.product.model`）、`device.battery_technology`（`technology`）和 `device.battery_model`（`model_name`）。电池字段只读 `SysFS.BatterySupply()` 选中的目录，缺失或未知时省略对应行。折线下方的颜色渐变跟随数据系列，填充层不接收指针事件。
- 外观的强调色独立于主题，`cre_accent_mode` 保存默认、蓝色、紫色和自定义，`cre_accent_color` 只保存 `#rrggbb`。在内置与宿主主题上按实际背景调整强调色，图表低强调色使用调整后的颜色。`cre_font=system` 在 Material 3 中使用当前 WebView 的 `system-ui` 与本机回退字体。

- 概览：健康度主卡（状态徽章 + 估算依据行 + 容量行 + 温度行 `temp_c`；后三项缺失各自省略）、当前电量与实时指标卡（`live`，紧随健康度主卡）、满充/循环/循环当量/内阻 4 个指标格（2×2，主卡已展示的实测估算与设计容量不再重复）、趋势/可信度两张整行卡、估算趋势图。健康状态：设计容量缺失=不可用、无采信估算=学习中、`quality.ok=false`=存疑、`est_age_sec>14天`=已过期，其余=实测；概览依据行只留样本数与更新时间，来源口径在健康页。当前电量卡随可用的 `live` 字段展示电量、状态和实时电流/功率/电压；本次会话进度与预计充满只在充电时显示，字段缺失逐段省略；电流/功率符号按上面的「充电正、放电负」约定显示（放电中不显示预计充满）；会话进度与预计充满共用 `.charge-meta`，390px 常规宽度下排为一行，窄屏允许换行以保留完整预计时间。充电期轮询 15s、其余 60s（`POLL_CHARGE`/`POLL_BASE`），`chargeActive()` 是两处共用的唯一判据。`contentFP` 按 0.1℃ 纳入 `temp_c`，剔除 `calib.raw_current`/`current_ua`（每次 json 都变、不展示），并把 `live` 按显示粒度取整（电流 10mA、功率 0.1W、电压 0.01V、会话 1mAh/60s），否则实时值会被去重冻结；`recent` 与 `trend_mah_per_week` 共用最近 200 点窗口；趋势显著时 JSON 给 `trend_from_mah`/`trend_to_mah`（窗口首/末点容量），前端直接连两端点画虚线，不要下发斜率让前端外推。估算趋势图与历史趋势图共用 `ui/ChartSurface`：点按选点，选中后横向拖动像 seekbar 一样切换最近点且不切页（未选中时横滑仍切页）。
- 健康：主卡展示健康度百分比、当前电池档案最近 180 天的缩略容量走势（以档案末点为截止），以及实测/设计容量，下面依次为长期容量档案、四路互检、估算依据和高级观测。估算依据保留当前来源、有效样本与更新时间，算法、校准和档案版本按需展开。长期档案支持点按、拖动与键盘选点。观测项可展开阅读本软件口径、适用条件及本地论文出处；放电校准需满足门槛，静置点不等于 V-Health 的松弛曲线估算；状态优先读后端 `evidence.status`（`ready|learning|unavailable|uncertain|stale|error`），旧 JSON 才回退前端推导；首次激活、手动刷新、换档、学习状态变化、新估算或最新放电／静置／CCCT／ICA 记录变化时通过 `history --days 90 --current-battery` 取观测，只显示当前档案证据。历史页继续展示旧档案。
- 历史：一张三列 KPI 条（采信会话/总充入/平均每次充入，一张卡、列间细分割线、标签在上数值在下）；记录视图按日期分组时间轴（MD3 的工具条一行三项：记录/趋势分段 + 时间范围下拉 + 记录类型下拉；下拉是自绘的 `CompactSelect`（`.cselect`），不用 `md-outlined-select`——它在 ~90px 宽度下会把「30 天」拆成两行；<360px 退回两行，分页「加载更早」，记录数与日期分组标题同排）；每条记录在主数值下带 SOC 条：中性灰 `--mute` 85% 表示当前电量（0→会话结束电量），充电叠加**实心绿**新增段（起→止），放电叠加**空心橙**消耗段（止→起），所以「已存在电量」不再显示成空白、方向也不只靠颜色区分；无效会话整段置灰；条对读屏 `aria-hidden`，起止值由可见文字与卡片 aria-label 承担。充放电都不改「SOC 百分点变化」口径；趋势视图为容量证据散点 + 充电会话大图 + **长期容量档案**大图（`trends.archive`，每日汇总、不受范围筛选影响，永久保留）+ 放电/静置/CCCT/ICA 四张大图（默认展开、可点按/拖动/键盘选点，没有折叠开关；选中下标按 tile 分别保存）；容量主卡用 `trends.sessions` 的会话估算散点（实心=有效、空心=未采信）叠 `trends.estimates` 采信基线；`未采信 N` 胶囊既是图例也是开关（默认隐藏，展开不删数据）；未采信点读数带拒绝原因，唯一匹配会话可从读数旁的固定位置打开详情（容量散点和会话柱选中时保持卡片高度；`svgEvidence` 跳过 null/'' 坐标）；大图与展开图都支持点按数据点读数并高亮（`charts.js` 接受可选选中索引，只拼内部数值）；**会话柱的选中态不画高亮圈**：选中柱保持系列色、其余柱用运行时算出的低强调色 `--chart-dim`（`core.js` 把 `--accent` 朝 `--card` 混合：深色/纯黑压到 3:1 下限，浅色用更淡的 1.8:1 container 色调，让选中柱成为唯一焦点；无选中时全部用系列色），再点同一柱取消选中（柱图命中槽铺满整张图，没有空白可点）；柱角 `rx=4` 对齐 M3 shape 的 extra-small 4dp 下限。**选中后的图表可横向拖动像 seekbar 一样切换点/柱**：`chartScrub.js` 用 `.pt[data-i]` 的命中中心取最近下标，拖动经 `ChartSurface` 更新选中；只有已选中时才给图表加 `touch-action: pan-y`（横向手势交给 JS，纵向滚动照常），未选中时横滑仍切页；拖动结束会吞掉紧随的 click，避免把选择清掉，会话柱拖动走 `setSes` 而不是点按的 toggle。展开记录后用 `sessionReader` 读取采样，展示同一时间轴的五项简图（功率、电流、电压、温度、电量），缺失项用 `—`，点预览打开完整曲线；两处共用请求与有限缓存，缺采样时保留会话摘要。会话接口省略缺测电流和功率，抽稀时保留断线信号；旧零电流缺少实测标记时按缺测显示。完整曲线用原生模态 `dialog`（Material 的 `show()` 内部就是 `showModal()`），固定关闭栏、内容独立滚动，时间控制吸顶，支持手柄下拉、遮罩与 Escape 关闭；**弹层位置由宿主 `margin` 决定**：全局 `*` reset 把 `md-dialog` 的 margin 清 0 后，原生 `dialog` 的 `margin: inherit` 会把它贴到左上角，`app.css` 用 `md-dialog.sd-sheet { margin-block: auto 0; margin-inline: auto }` 固定在底部居中；标题只保留「采样曲线」一个（记录类型在主读数卡里，不要再加 `.sd-subtitle`）；五条轨道（功率/电流/电压/逐点温度/SOC）叠在一张卡里（`.sd-tracks-card`）共用时间横轴：每条轨道左侧刻度列给三档刻度（`sessionTrackTicks`，图内只画网格线、不写文字），十字线按选中时刻画在每条轨道上（`.sd-crosshair`，各轨道横轴映射一致，视觉上贯穿且不压住标题与刻度），底部时间轴给起/中/止三档；`samples.temp_c=0` 表示该拍未读到温度，前端跳过、不画成 0℃；选中采样点另显示 `screen=on/off/doze`，屏幕状态窄带放在吸顶检查器里（`.sd-inspector .sd-screen-strip`），各状态采样时长与电池侧能量仍在底部屏幕专题（unknown 用斜纹，读 `debug.tracing.screen_state`；属性缺失/旧系统/AOD 不确定时不猜测）。时长、功率积分和状态条带基于原始存储样本汇总，图表线可单独抽稀。首尾缺采、相邻样本跨过覆盖间隔或缺少有效功率的区间标为未覆盖。**卡片本身和它外面任何一层容器都不要用 `content-visibility`/`contain`**：Material Web 的卡片把阴影画在内部的 `md-elevation` 子元素上，祖先或卡片自身的 paint containment 都会把阴影裁成半截——浅色主题下就会出现「有的卡有阴影、有的没有、历史卡片像抠图没抠干净」。离屏跳过只能用在完全不含卡片的容器上；时间轴列表已不再做这条优化。**切到别的页再回来不重载**：分页、展开详情、滚动位置都保留（只有首次激活、切天数/筛选/视图、手动刷新才 `load(true)`）；「加载更早」失败时在列表底部渲染错误行 + 重试（`err.reset` 决定重试整页还是同一页游标），首屏失败仍用空态错误样式。
- 设置：外观（深浅色/纯黑/取色/界面风格/语言）、手动刷新常驻；设备自检与软件数据按需展开，关于常驻。物理电芯数与电压上报口径分别展示，各带一行识别依据与一个手动设置下拉（自动识别/单芯/双芯，写入后回读确认；回执用 `.cells-status`，失败 `role="alert"`），旧 daemon 不下发 `*_src` 字段时整段省略；支持的功能以独立标签展示。数据区包含会话/采样统计、电流节点与刻度、导出、复制诊断和按需电源轨测量；关于区只展示品牌与一句话说明（不再重复「稳定版 · v1.4.0(40)」小字；版本在下方「版本」行），以及许可与第三方信息。`json` 的 `sessions` 只有最近 10 条，「会话数」必须用顶层 `sessions_n`；会话条目 `start_cap`/`end_cap`，趋势卡与时间轴百分比是 **SOC 百分点变化**（70%→97% 是 27 个点），不是容量增长。`daemon.stale` 为 true 时刷新区追加一行「已升级，重启后生效」（`data-field="daemon"`），不 stale 时该行不出现。
- 底栏分风格：MD3 用上游原生 `md-navigation-bar` 贴底（Material Web 没有悬浮底栏变体，不自绘），80dp 高、图标 24dp、文字 12sp/500、激活指示器 64×32dp；HyperOS 用自绘悬浮玻璃底栏（`.dock-inner` 悬浮、左右留白 16px、底部额外 12px、背景模糊与胶囊弹簧指示器，图标为 Phosphor Icons，见 `ui/hyper-nav.css` 与 `navIndicator.js`）。两种底栏一个 tab 的宽度都对应一页拖动（拖过一个 tab 的距离翻一页）。`cre_theme` 为 `auto|light|dark|my`（`my` 仅宿主提供 M3 调色板时可选中，明暗从调色板 `--background` 亮度推导，`data-scheme` 承载方案）；`cre_amoled` 为独立纯黑开关（只在解析为深色时把底色压到 `#000`，浅色不受影响；`data-black` 属性承载）；`cre_style` 为 `md3|hyperos`；`cre_lang`。切页保存/恢复滚动；顶栏不提供刷新按钮，手动刷新只在设置页用页内「立即刷新」（其余靠 15s/60s 轮询）。

### 语言文件

- 优先级：`data/lang`（WebUI 写入，旧安装器遗留）> localStorage `cre_lang` > `navigator.languages`；探测不到回退英文（`i18n.go`/安装器/`boot.js` 三处一致）。
- 切换语言时原子写 `data/lang`（临时文件 + `mv`），再跑一次 `batteryd once`；连续切换要排队，避免旧写入覆盖新选择。

## 领域不变量与已知坑

### 采样与会话结算

- 采样间隔自适应（`internal/sampling`）：充电期按电流与尾段判据取 15s/30s，非 Charging 的会话延续（CV 尾段/去抖）60s，放电 60s；无会话时 Full/Not charging 且 ≥99% 取 300s，静置满 10 分钟后 180s，其余 60s。满电后不回封账，CV 尾段由 `tickTailCharge` 延续累计，电流停歇去抖后结算。
- **daemon 必须单实例**：结算幂等靠单进程 + 会话唯一标识（`settled_sessions.uid`，见下），多进程会各自从 kv 恢复同一会话并重复结算，历史里出现整行重复（issue #12）。入口先对 `<moddir>/data/batteryd.lock` 加 flock，拿不到锁安静退出；再按 `/proc/*/comm` + `exe` + **`cmdline`**（只回收无参数或 `daemon` 的进程，`json/once/diag/history/design` 是同二进制的子命令、不能当旧 daemon 杀掉）回收本模块其它 batteryd 进程（兜住没有锁的旧版本）。不要在 `service.sh` 里再加一份无条件启动。
- **会话结算必须原子**：`settle()` 用 `Store.beginSettlement(uid)` 进入暂存模式，会话行、估算点 + `daily`、估算器/自校准 kv、样本/内阻回填、事件与 `sess_active=0` 全部由 `CommitSettlement()` 在**同一个事务**里提交；提交前进程被杀则事务未开始，重启后按 `sess_active=1` 重算，不会出现「模型学了、历史行没写」。会话 uid 在会话开始时生成、持久化在 kv `sess_uid`，事务内用 `settled_sessions` 判幂等（重复提交返回 `errSettlementCommitted`，整体回滚）。估算器的 kv 写入必须走传入的待提交 Store（`p.st`），**不得**绕开暂存区直接写库；`p.curScale` 只在提交成功后才更新。`applySettlement` 被拒的会话也要提交（无效行 + 拒绝事件与 active=0 同事务）。
- 会话电量双口径：电量计差分（首选）与电流积分。两者差 3 倍以上时用容量参考（设计容量，缺失用 `charge_full`）做 0.5~1.5 倍窗口裁决：只有「电量计在窗内、积分在窗外」才保留电量计，否则回退积分；3 倍失配裁决时写 `counter_scale` 事件。`counterHole`（电量计开账后才可用、增量只覆盖部分区间）必须随会话 kv 持久化（`sess_cc_hole`），否则重启恢复会把半段增量当全程采信。
- `chargeSuppressed`：满电后高负载时内核仍报 Charging 且电流为正，但端电压较充电峰值回落 >`30mV × 电芯数`，视为直供假电流，不计入会话电量与吞吐（只作用于积分口径）。
- **结算完成要立刻刷新描述**：`TickOutcome.SessionSettled` 必须在 daemon 主循环被消费（结算发生在状态翻转后的去抖拍，`status != lastStatus` 早已为假），否则模块描述里的「实测」会落后一整个充放电周期。状态翻转/周期到点先把电芯数与设计容量重检同步给 Pipeline（`SetCellCount`/`SetEstimator`/`SetDesignUAh`）再跑本拍。
- 静置计数 `restStreak` 在非 Discharging 的拍必须清零（放 `Tick` 入口）：否则计数跨充电周期冻结，拔充第 1 拍就满足 ≥3 拍门槛、==10 拍的收敛指纹点永远命中不了。`rest_points` 是展示观测，写失败只记 `rest_fail` 事件、**不得**升级成 `SettleError`（否则一次 SQLITE_BUSY 就永久停采）。
- 放电累计的短拍回修判据：间隔 ≤`disResyncMaxDt`(120s) 且单跳幅值 >`disResyncUAh`(100mAh) 视为电量计回修，只重定基线不计数；长间隙（休眠/重启）仍按 25A 物理上界放行。放电期读数回升只重定基线，不冲减已累计放出电量。放电累计、采样与结算的写事务核对电池档案号。结算先保存原始结束时间、结束电量和放出电量，再原子写入历史、校准与活动状态清理；重启后继续提交这条待结算记录。

### 容量估计、校准与趋势

- 构建注入 `main.channel` 选择 stable/ml Estimator。
- 中段校准 `midwin`：充电样本按 1% 显示百分点分桶、按穿越次数归一，聚合 `[30%, 90%)`；每日至多一次按 1/10 权重并入 EMA。只读取当前档案且晚于上次采信时间的样本，采信时间与估算在同一事务提交。区间电量优先取 `samples.cc`（实为 counter 读数）差分；有 counter 的样本里缺 counter 的旧区间直接跳过，整批无 counter 才回退积分。隐含值必须过 `capacityInWindow`，最近采信值存 kv `mid_implied_ua`。
- 放电通道 `discharge`：读 `charge_counter` 差分累计，转充电即结算；样本按 5 分钟降采样。门控：掉幅 ≥30 点、起始 ≤95%、过 `capacityInWindow`；按 1/10 权重并入 EMA，采信值存 `dis_implied_ua`。不经 `current_now`，是四路中最稳的一路。**status=Full 时充电器仍在，但旁路供电/高负载会让电池净放电**：用相邻两拍 charge_counter 差分判方向（连续 ≥2 拍可信下降且累计 ≥5mAh≈300mA·min 才开账，单拍回芯不算——真机满电充电期实测单拍 -8/-48mAh 而电流仍充电；单拍回升 ≥2mAh 或慢涓流连续 3 拍回升视为充电恢复并结算），不依赖 `current_now` 符号（部分内核充电报负）；起点 cap 通常是 100，隐含容量仍走原掉幅门控且被 `disCalMaxStart` 排除在标定外。
- ML 估算器的 IQR 离群门必须能自愈：连续 `outlierEscape`(3) 次判离群说明基线已漂移到新工况（单位纠正/换电池/校准拖动 EMA），此时放行一次并把该比值**并入**历史——不能整段重置，否则正常波动会反复触发「重置→离群」振荡（真机回放接受量相差约 9%）。IQR 门另有 `ratioBandMin`(6%) 最小带宽：比值高度集中时 IQR 可收缩到 0，任何采样抖动都会被误判离群。只拒收不学习会让 hist 与 EMA 同时冻结（永久锁死，估算/校准/特征全停摆）。
- ICA 主峰 `FindPeak` 对相邻样本间隔 >`icaMaxGapSecs`(300s) 的连接点不累计：`recordCCCT` 会把同一会话的多个恒流段拼成一片交给 ICA，段间非 CC 区间的 `UA×gap` 可达数百 mAh，足以伪造主峰并被写成 `ica_peak_base`。CCCT 定位窗的锚点必须落在窗内（首个 ≥WinLo 样本若已越过 WinHi，整窗在单拍内被跨过，判为未跨越、不采信）。旧口径的 `ica_peak_base` 是段间隙放大的量级（真机 260510000，新口径中位峰高约 1.65 亿、个别会话差近 10 倍），升级后第一次启动由 `migrateICAPeakBase` 删除并落 `ica_peak_base_schema=2` 标记，否则升级后所有 `peak_h_rel` 会系统性偏低、趋势图断崖；历史 `ica_peaks.rel` 不重写（无法逐会话反推），跨升级点存在一次重基准。
- 趋势 `trend`：三态 `insufficient|stable|significant`，每 UTC 日保留一笔，用 Theil–Sen 拟合斜率与 Mann–Kendall 检验序关系。方差修正容量并列与正自相关，并检查两平台阶跃。

### sysfs 与单位

- **节点解析必须设备级**：`FindNode` 先按 `data/battery_supply`（厂商兼容配置：设备目录名或 `/sys/` 绝对路径）→ `/sys/class/power_supply` 下的电池设备候选（`type=Battery` 强证据 +1000、`capacity/charge_full/charge_counter/temp/health/cycle_count/battery_cycle` 等电池专属属性各 +10、目录名 battery +100、`status/current_now/voltage_now/voltage_max/voltage_min` 等通用电源属性各 +1；得分 <10 的 usb/ac 设备剔除）→ 固定 `battery/<name>` → `/sys/devices` 全树（取父目录得分最高者，不再取第一个同名文件）。新增节点一律走 `FindNode`/`app.nodePath`，不要自己拼 `/sys` 路径或再写文件名遍历。诊断用 `SysFS.BatterySupply()`/diag 的 `supply=` 行核对选中的设备。
- `NormCurrentUAWithFull` 按 `charge_full` 的**量纲**判电流单位：≥100000 只可能是 µAh，同驱动 `current_now` 已是 µA；mAh 则 ×1000；无锚点退化幅值启发式；最后 25A 物理上界兜底。**不要拿 `charge_full` 当幅值阈值**（曾把 <0.6A 的真实 µA 读数整批 ×1000）。
- `current_now` 量纲随内核不同（欧加系报 mA，同节点 `charge_counter`/`charge_full` 报 µAh）；生产路径一律走 `Pipeline.currentUA`（`normalizeCurrentUA`：已学刻度优先，未校准退回锚点），**禁止把原始读数当 µA 直接积分**。
- `charge_counter` 量纲也可能不守 ABI：荣耀 Magic7（issue #7）上 `charge_counter` 报 mAh、`current_now` 报 mA，而 `charge_full`/`charge_full_design` 仍是 µAh。**所有生产读取必须走 `normCounterUAh(raw, charge_full, cap%)`**（双锚点：`charge_full` 是 µAh 量纲、读数 < `full/500`，且 raw×1000 落在 `cap% × charge_full` 的 0.5~1.5 倍内 ⇒ ×1000；显示电量 0/缺失时一律不缩放，避免把 µAh 机低电量边缘读数放大 1000 倍），充电会话、放电差分、`samples.cc`、`sessions.cc`、diag 展示都不例外；只有迁移判定可用 `counterUnitDecided` 区分「确定 µAh / 确定 mAh / 无法判定」。**不要用相对比值判 counter 单位**：电流自校准的比值由 counter/积分反推，两路同时 milli 化时比值相消（≈1.4），会把错误刻度固化成 ×1；必须先归一 counter，电流刻度才能学到 ×1000（回归见 `TestIssue7CounterMilliampDevice`）。
- 运行时自校准：充电结算时用「电量计差分 vs 会话期原始电流积分 `rawUAs`」反推 µA/原始单位，**不能用已缩放的 `accUAs` 反推**（否则 ×1000 与 ×1 来回震荡，回归见 `TestIssue6MilliampCurrentCalibration` 第二会话段）。比值须落在 10 的整数次幂 ±0.4 decade（≤2.5 倍偏差；<0.5 保证吸附区不重叠）且结算已采信电量计口径才学习；采信值写 kv `cur_scale`，事件 `cur_cal` 记落盘/变化、`cur_cal_fail` 记写库失败或比值不达标、`counter_scale` 记口径裁决。允许覆盖旧刻度（OTA 改单位后下个会话自动纠正）。
- `sessions.cc` 存结算时采信的电量计增量 µAh（被门控拒绝也照存；0=无或未采信）；历史页「估算」优先由它折算，缺才回退积分。`sessions.ua` 仍是积分口径，两者不混用。
- `NormTempC` 截断 `[-40, 80]°C`；`current_now` 带符号读取（放电为负），其余节点严格非负。
- **设计容量必须先做口径裁决再用，并持久化**（issue #14）：vivo/iQOO 双电芯机把**电池标签容量**（4508 mAh）写进 `charge_full_design`，而 `charge_full`/`charge_counter`/各路估算是同一块电池的「单芯电荷量」（3220 mAh），直接相除会把健康度打成 ~60%。`resolveDesignCapacity`（`design.go`）按「手动 `data/design_mah` > 持久化裁决（kv `design_uah_lock`）> sysfs/设备树分歧裁决」产出唯一可信值 `a.designUAh`；手动覆盖用 `batteryd design set <mAh>` / `design clear`（原子替换，100~30000 校验，并清掉持久化锁），也可直接编辑 `data/design_mah`。健康度、`capacityInWindow`、`cycleEquiv`、`crRate`、ETA 全部共用它，**不要另取 `charge_full_design`**。设备树读取 `readDTBatteryCapacity`：根目录按 `/sys/firmware/devicetree/base` → `/proc/device-tree`（链接）顺序、find 带 `-H`（不认则回退不带 `-H`），结果按 kv `design_dtb_ua` 缓存（未找到按天节流重试）。**持久化锁**只记录「结论 + sysfs/dtb 配置指纹」，**不含实测锚**：只要两侧候选值不变就沿用（瞬时读成 0 也沿用），只有配置变化/换电池（`design set/clear`）/新电池档案才重裁——旧实现每次启动都按当下实测锚重裁，电池老化后会把更小的错误候选选成设计值、把健康度从 72% 掩盖成 102.9%。分歧阈值取「较大值的 20%」（4508 vs 3220 是 28.6%）；判定分歧后按「谁更接近实测锚（`charge_full`，缺失退已采信估算）」定向，并过一道「实测满充不得高于候选设计值 2%（`designMaxImpliedHealth=1.02`）」的物理门控，否则保留 sysfs 值；无锚的分歧**不落锁**，等锚出现再裁。事件 `design_pick`（结果变化才写，靠 kv `design_log` 去重）/`design_missing` 进 diag 白名单；`diagInput.DesignNote`（由 `DesignChoice.DiagNote()` 生成）只在 diag 多打一行 `design=…`。**不要把 design 加进 `CapacityQuality` 互检**：设计容量是规格值不是当前容量测量，正常老化电池的 full < design 会被误报成口径不一致。

### 时间与存储

- 设备 `time.Now()` 可能是 UTC：面向用户的时间戳一律 `localNow()`（getprop `persist.sys.timezone` → 文件兜底 → UTC，内嵌 `time/tzdata`）；Pipeline 注入时钟同样用 `localNow`。
- **换电池要开新档案**：`batteryd battery new --yes` 在一个事务里把 kv `battery_gen` +1、写 `battery_gen_ts`，并删除 `batteryResetKeys`（EMA/有效样本/RLS θ+P/比值直方图/σ/中段与放电隐含容量/互检结论/ICA 基准/设计容量锁/charged_ua_total/进行中的放电累计）。**不要清 `cur_scale`**（设备单位口径不是电池属性）。充电会话进行中拒绝执行（半场会话会跨两块电池）。当前估算趋势与内阻显示用 `RecentEstimatesSince`/`RecentResistanceSince(batteryGenStart)` 过滤旧档案；历史页仍展示全部记录。daemon 在 `Tick` 入口比较 kv `battery_gen`，变化时 `onBatteryProfileChanged` 丢弃内存里的旧会话/放电/电压窗并置 `sess_active=0`（CLI 直接改库，daemon 只能这样感知）。
- SQLite 十二表：kv/sessions/estimates/daily/resistance/rest_points/events/samples/ccct/ica_peaks/discharge/settled_sessions；schema v6 的 `samples.temp_c` 为逐点温度（℃，0=未读到）、`samples.screen` 为屏幕状态（0=未知/1=灭/2=亮/3=Doze/AOD，来自 `debug.tracing.screen_state`），会话详情据此画温度曲线并显示选中点屏幕状态。`PruneBefore` 清理 90 天明细，**`daily`（长期容量档案）不清理**。WAL + `wal_autocheckpoint=256` + 每日 `wal_checkpoint(TRUNCATE)`。
- **查询进程只读**：WebUI 的 `json`/`history`/`diag` 一律走 `newAppReadOnly()` → `OpenStoreReadOnly()`（SQLite `mode=ro` + `query_only`），**不建表、不迁移、不跑回填/重复清理/设计容量落盘**；迁移与历史修复只在 daemon 启动、`once`、`design` 等写路径执行。只读命令不得调用 `repairDuplicatesIfStale`/`BackfillDaily`/`RepairCounterUnits`/`logDesignChoice`/`logCellInfoOnce`，设备树探测只消费缓存（未缓存时返回 0，由 daemon/once 补）。DB 不存在或 schema 不完整时由只读入口 bootstrap 一次空库（此后再不写）。回归：`TestOpenStoreReadOnlyRejectsWrites`、`TestResolveDesignCapacityReadOnlyDoesNotWrite`。
- daemon 每 tick（循环前先写一次）原子写 `data/daemon.json`（临时文件 + rename，`{version,pid,ts,started_ts,last_sample_ts}`）；`json`/`diag` 读它判断「已升级但旧 daemon 仍常驻」。`started_ts`/`last_sample_ts` 分别支撑 `uptime_sec` 与 `sample_age_sec`：进程活着但采样不前进时能看出来。心跳写失败静默，绝不阻塞采样；`json` 的 `daemon` 与 diag 的 `daemon=` 行都按文件缺失整体省略（旧版兼容）。
- **daemon 异常恢复**：结算类错误不再一次即退出——`tickStrike` 允许连败 `settleRetryMax`(3) 次，每次按 `settleRetryBackoff`（5s/20s/60s）原地重试并落 `settle_retry` 事件；仍失败才 `fatalf`/退出（码 1）。`service.sh` 是监督循环，按 5s→300s 退避重启非 0/非信号退出，存活 ≥10 分钟重置退避。不要在 Go 里做无限重试（会掩盖持久故障），也不要让 supervisor 对 SIGTERM 退出码重启（会与安装器抢数据目录）。
- 旧库升级做幂等修复：`repairSampleUnits` 按 25A 上界把误判样本 ÷1000（kv `samples_unit_repair`）；`RepairCounterUnits` 按「counter 读数 + charge_full + 显示电量」判定 mAh 口径机型，把历史 `samples.cc`/`sessions.cc`/`discharge.uah`/`discharge.implied` 与进行中会话 kv 一次性 ×1000（kv `counter_unit_repair`）；`RepairDuplicateRecords` 清理多 daemon 并发写库留下的重复会话/放电行（按起止电量 + 起止时刻 ±180s/±1% 配对，保留最后写入的一行）。它与前两者不同：**不是一次性迁移，而是可重跑的自愈**——daemon 启动强制扫一次，`once` 检测到心跳 stale（旧 daemon 仍驻留，还会继续写进新的重复行）时按 `dupScanMinInterval`（5 分钟）节流重扫（`json`/`diag`/`history` 只读，**不再触发**）；删除、扫描时刻（kv `dup_scan_ts`）与累计计数（`dup_repair_ts`/`dup_removed_sessions`/`dup_removed_discharges`/`dup_removed_uas`）在同一事务，失败只记事件，下次触发重试。**删除重复会话时按它们的 `ua` 从 `charged_ua_total` 扣回多算的充入**（多 daemon 各加一遍），循环当量不再带 daemon 倍数；不落会话的浮充吞吐无法拆分，可能仍略偏高。迁移以 kv `counter_unit_epoch`（新代码首次启动时刻）为截止，**只处理该时刻之前写入的行**：后续启动复用同一 epoch 重试也不会碰到已归一的新行；读不到节点/量纲不确定时本次不判定、不落终态标记，下次启动重试。不迁移 estimates/ema/mid_implied（可能来自积分口径）；`samples`/`sessions` 补 `cc` 列（旧行默认 0）。
- 多语句写必须全有或全无：`Store.withTx` 统一事务回滚（`InsertEstimate` 的 estimates+daily、`PruneBefore` 的九条 DELETE、回填的 daily+kv 标记都在事务内），会话/放电状态用 `KVSetMany` 一次事务写多键（逐键写中途被杀会留下 acc 已更新、时间基线未更新的混合态，恢复后重复计同一区间）。
- `module.prop`/`data/design_mah` 等文件写入统一走 `atomicWriteFile`（**同目录唯一临时文件** + rename）：daemon 刷新、action 的 `once`、`design set` 是多进程写者，固定 `<path>.tmp` 会互相截断/误报失败。不要改回固定 `.tmp` 或 sed。
- `txKVInt` 只把「键缺失/值非法」当缺失，读库错误必须上抛：迁移完成标记一旦在读失败时落盘，进行中会话的 cc 会永久停在小 1000 倍口径。

### 关键数值与口径（勿随意改）

- **电芯拓扑分「物理数量」与「电压上报口径」**：计算一律用 `CellInfo.Report`（1=上报单芯电压，2=串联总电压）缩放电压窗、尾段压降与 ML 的 VStart 归一化；`CellInfo.Physical` 只作展示/诊断（0=未知），**不能**拿物理电芯数乘单芯电压阈值。识别顺序：`data/voltage_cells`（人工上报口径）→ `voltage_max`/`voltage_min`/`voltage_now` > 5V 判串联；物理数：`data/cells`（人工）→ 串联上报 → 设计容量口径分歧（`design.Mismatch && DtbUAh>0` 视为双电芯整包）→ 机型配置（仅 `realme RMX5010`）。阈值固定 **5V**（4.5V 会误判高压单电芯，截止 4.45~4.53V），`cellSeriesThresholdUV` 勿改。两项依据分开记录（`PhysicalSrc`/`VoltageSrc`），自动识别结果另存 `AutoPhysical`/`AutoReport`，手动值与自动值不得互相覆盖；`cells clear` 必须能按 `physical`/`voltage` 分别恢复自动识别；`cells status` 与 `json`/`diag` 走同一套只读设计容量裁决，否则 vivo/iQOO 上会与 `json` 的物理电芯数不一致。diag 输出格式为 `cells=<物理>/<口径> physical_src=… voltage_src=…`（有手动配置时追加 `physical_auto=`/`voltage_auto=`）。
- **不要对 `charge_full` 乘电芯数**（不同内核口径不同，已是整包会翻倍）。
- **不要拿 `current_now` 积分当绝对容量口径**（实机同 SOC 区间只有放电差分的 82~95%）；结算与中段校准首选 `charge_counter` 差分，积分只在 counter 不可用/刻度异常时兜底。

### 已知局限（有意取舍，勿当 bug）

- 电流单位启发式在涓流 <10mA 可能误判；RLS 无遗忘因子、P 矩阵长期膨胀是潜伏项；`FindNode` 先枚举 power_supply 电池设备，缺节点才全树兜底（取父目录得分最高者）。
- `charge_counter` 的 mAh 判定需要显示电量做交叉校验：显示电量为 0/不可读时读时归一不缩放、历史迁移本次不判定（下次启动重试）；`charge_full` 缺失或本身以 mAh 计时不归一（保持既有设备口径）。升级后旧 daemon 仍在内存里跑、继续按旧口径写库：心跳只能**提示**（`daemon.stale` → 设置页「已升级，重启后生效」）；新版 daemon 启动时会抢 flock 并回收旧进程，但若升级后 `service.sh` 没被重新执行（未重启），旧 daemon 仍会单独跑到重启，**升级后仍应尽快重启**；重启前旧 daemon 写的行仍可能带旧量纲且不会被迁移（`counter_unit_epoch` 之后的行按已归一口径处理）。
- 充电实时卡的 ETA 用「本次会话平均电流」估算，CV 尾段电流自然衰减，估计值会偏乐观；旁路供电/极涓流或 `charge_full` 缺失时可能不显示，仅作参考，不参与任何结算。
- Material You 调色板由宿主在**页面加载/主题组合时**生成并随 CSS 一起下发：WebUI 打开期间切换系统明暗或更换管理器配色不会重新取色（取色模式下的 `data-scheme` 也按加载时调色板的背景亮度固定，配色自洽）；重开 WebUI 即刷新（重挂 stylesheet 加 query 可重取，KSU/APatch 忽略 query）。KernelSU/SukiSU 未开启 Monet（`color_mode` 0~2 且非 Material 界面）时 `colors.css` 为空 → 取色档不出现，属于预期。不要为此引入远程请求。
- 屏幕状态读 `debug.tracing.screen_state`（1=off、2=on、3=DOZE 和 4=DOZE_SUSPEND 均存为 doze/AOD），依赖系统属性，Android 12+ 更可靠；属性缺失、重启后未初始化或旧系统返回空时记为未知，不回退到背光亮度猜测。该属性每拍一次 `getprop`，成本远低于 `dumpsys power`；`actual_brightness` 只是背光硬件亮度，不能当屏幕状态。
- 节点缺失时描述/JSON/once 按可用字段降级，不整体失败。
- 设计容量口径分歧（issue #14）的自动裁决靠「谁更接近实测满充容量」定向，并已用持久化锁冻结首次结论：电池老化不会再让裁决漂移；但**首次裁决若发生在电池已明显老化之后**，两条候选仍可能都高于实测、只能手动写 `data/design_mah`（或 `batteryd design set`）纠正。没有实测锚时不切换、保持 sysfs 值，`batteryd diag` 的 `design=` 行会标出 `mismatch=1`。
- 满电旁路放电有两条边界：单拍回芯/抖动不单独开账，必须连续 ≥2 拍可信下降且累计 ≥5mAh（持续轻载会在多拍后累计到阈值）；旁路期间显示电量一直 100% 时只累计使用量、结算时掉幅 <5 点不落行（没有容量掉幅可展示）。放电样本仍只在 `status=Discharging` 时落库，旁路段不进 samples。
- 多 daemon 并发写库还会把 `charged_ua_total` 成倍累加：重复清理删除会话时会按被删行的 `ua` 扣回（累计值记 kv `dup_removed_uas`，事件保留、WebUI 不展示），循环当量不再带 daemon 倍数；但**不落会话的浮充吞吐**（满电直供时仍在计）无法可靠拆分，清理后可能仍略偏高，不影响容量估算。
- 放电隐含容量以「显示掉幅」为分母，顶部区间被压缩、绝对值偏高，只作观测不进估算通道。
- 长期容量档案（`daily`）取「当日最后一笔采信估算」，只做只读派生，不参与结算/校准/互检；升级后首次启动把仍在 90 天窗口内的 `estimates` 回填一次（kv `daily_backfill`），更早的历史在升级前已被清理、无法补回；回填失败只告警不阻断采样，下次启动重试。回填**不能因为 daily 已有行就跳过**（首次回填失败后 daemon 会先写出一条 daily，旧逻辑会直接落完成标记、让历史点永不进档案）：必须按 estimates 重新聚合覆盖写（`n` 取聚合点数、非累加），可安全重试。升级前已误落完成标记的库由 daemon 启动时的 `RepairDailyBackfill` 治愈（独立 kv `daily_backfill_repair`，只跑一次；短命令的 json/history 不触发）：真机回放里旧实现缺 82/83 天档案、新实现 0 缺失。
- 电流刻度自校准只在充电结算发生：学到新刻度会按新刻度重算该会话积分电量/平均电流/倍率（`sessions.ua`、`avg_i`、`c_rate`），并按比例回填该区间的 `samples.ua`、`resistance.mo` 与 `ica_peak_base`（事件 `cur_backfill`/`cur_backfill_fail`/`cur_backfill_skip`）；仅当旧有效刻度可确定（已学 >0，或 `anchorScaleUA(charge_full)`=1/1000）才回填。回填不覆盖 `charged_ua_total` 与历史行；无 counter 的机型缺标尺无法自校准；已发布库的坏基准无法自动识别。

## 安全注意事项

- WebUI 的 `exec` 在 root 下执行，命令必须固定字符串/模板；**绝不**把用户输入、语言值、模块描述、DB 内容拼进 shell。
- 不引入远程脚本、CDN、遥测或上传；数据只留本机；运行时依赖由 lockfile 固定并随产物附许可证。
- 不给 `webroot` 加 chmod/set_perm；安装器只处理 `bin/batteryd`。
- 不提交 `bin/`、`dist/`、生成 zip、`data/`、`*.exe` 或密钥/签名文件；图表 SVG 只用内部生成数据。

## 发布流程

0. Releases 必须开启 **Enable release immutability**（否则 KernelSU 报 `release-not-immutable`，版本作废）。
1. 同步改 `module.prop` 的 `version` 与 `versionCode`，严格递增，不复用历史值。
2. 提交 main（只提交源码；`webroot/` 不入库）。
3. `git tag vX.Y.Z && git push origin main --tags`。CI：校验 tag↔version → go vet+test → Go 构建 → `pnpm install --frozen-lockfile` + `verify` → 打包 stable/ML → KernelSU 校验器 dry-run → draft Release 上传 → 发布（immutable）→ 回写 `update.json` 与 `.release-baseline`。
4. tag 必须与 `module.prop` 的 `version` 一致，否则 CI 直接失败。
5. 更新日志基线用 `.release-baseline`（上一版发布内容所在 commit），CI 发版后回写，勿手改；**不能**改用 `git describe --tags` 找上一版（tag 可能与 main 脱节，测试 tag 会干扰）。`release.yml` 生成 changelog 时会过滤 CI 自己发版后提交的 `add: update.json …` 行（否则会出现在 KernelSU 更新弹窗里）。
6. 发版 tag 必须落在 main 历史上；临时测试 tag 用完即删。
7. 资产名：`CRecordEvolution-{versionCode}-{version}.zip`、`CRecordEvolution_ML-{versionCode}-{version}.zip`、`changelog.txt`；`assetPattern` 只匹配 stable；两个 zip 都含 `THIRD_PARTY_NOTICES.txt`。

## 提交前检查清单

- [ ] 已读相关源码和 README/AGENTS 约定，没有覆盖用户未提交的改动。
- [ ] 提交信息符合「提交信息（Git）」：`type(scope): 中文单行主题`，正文写根因/改动/测试（已先看 `git log` 对齐风格）。
- [ ] Go 改动有测试；`go test ./...`、`go vet ./...` 通过。
- [ ] shell 改动通过 `bash -n`，并说明无法在真机验证。
- [ ] WebUI 改动通过 `pnpm run verify`、`pnpm run test:ui` 与 `pnpm run smoke`（或真机/模拟宿主），四页/设置/图表/分页都检查过。
- [ ] 没有把 `webroot/`、`node_modules/`、`artifacts/` 加入提交。
- [ ] 新增 UI 文案同时更新 zh/en；新增 JSON 字段两端同步。
- [ ] 需要发布的版本才改 `module.prop` 版本号；不提交 `bin/`、`dist/`、zip。
- [ ] 本地打包时 `.sh`、`module.prop`、`META-INF` 是 LF。
- [ ] 没有提交密钥、签名、数据文件或本地调试产物。
- [ ] 未经用户明确要求，不自行 `git commit`、打 tag 或触发发布。
