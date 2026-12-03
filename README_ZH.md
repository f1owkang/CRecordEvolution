<div align="center">

# 🔋 ChargingRecord Evolution

**把电池健康度写在 root 管理器模块描述里，刷入即用，零配置**

[![Release](https://img.shields.io/github/v/release/f1owkang/CRecordEvolution?style=flat-square&label=Release&color=blue)](https://github.com/f1owkang/CRecordEvolution/releases)
[![Downloads](https://img.shields.io/github/downloads/f1owkang/CRecordEvolution/total?style=flat-square&label=Downloads&color=green)](https://github.com/f1owkang/CRecordEvolution/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev)
[![Platform](https://img.shields.io/badge/Platform-Magisk%20%7C%20KernelSU%20%7C%20APatch%20%7C%20MMRL-blue?style=flat-square)](#安装)
[![License](https://img.shields.io/github/license/f1owkang/CRecordEvolution?style=flat-square&label=License&color=orange)](LICENSE)

[English](README.md) | 简体中文

[特性](#特性) ｜ [界面预览](#界面预览) ｜ [安装](#安装) ｜ [工作原理](#工作原理) ｜ [常见问题](#常见问题) ｜ [从源码构建](#从源码构建) ｜ [致谢](#致谢)

</div>

---

## 界面预览

WebUI 四页（概览 / 健康 / 历史 / 设置）一览。截图中的电池数据为**虚构的演示数据**，仅用于展示界面效果，不代表真实设备或实测结果。

<div align="center">

| 概览 | 健康 | 历史 · 记录 | 历史 · 趋势 | 设置 |
| :---: | :---: | :---: | :---: | :---: |
| <a href=".github/images/overview-zh.png"><img src=".github/images/overview-zh.png" width="168" alt="概览页面"></a> | <a href=".github/images/health-zh.png"><img src=".github/images/health-zh.png" width="168" alt="健康页面"></a> | <a href=".github/images/history-zh.png"><img src=".github/images/history-zh.png" width="168" alt="历史记录"></a> | <a href=".github/images/trends-zh.png"><img src=".github/images/trends-zh.png" width="168" alt="历史趋势"></a> | <a href=".github/images/settings-zh.png"><img src=".github/images/settings-zh.png" width="168" alt="设置页面"></a> |

</div>

## 特性

- **模块描述**：两行显示内核/实测健康度与容量、循环次数和温度；窄屏自动精简标签，不折行。
- **概览**优先显示当前电量、状态及可用的实时读数，其后是健康度与估算容量。健康主卡用一行紧凑说明有效样本数与更新时间，并给出状态徽章：实测 / 学习中 / 存疑 / 已过期 / 不可用；测量质量保留在独立的数据可信度卡片。充电时还会按可用数据展示本次进度与预计充满时间。
- **健康**回答电池是否老化：SOH/估算容量、后端状态与证据链版本、四路互检、永久每日容量档案，以及 ICA/CCCT/放电观测。
- **历史**提供 7／30／90 天筛选、分页充放电时间轴和永久保留的每日容量档案。容量趋势把已采信会话的估算画成散点，叠加采信基线；未采信样本默认收起，由带计数的胶囊一键展开。选中估算点或充电会话柱时，若能确认对应记录，可直接打开会话详情：电池侧功率、电流、电压、逐点温度和电量共用同一时间轴，点按或拖动任一图表都会同步一条垂直游标和五项读数；系统提供屏幕状态属性时，一条窄带会显示整段会话的亮屏/息屏/AOD，并给出各状态的采样时长与电池侧能量；选中采样点同时给出当前状态，属性不可用时保持未知。
- **多路互检**：内核满充、中段校准、放电差分与会话结算各算一路，偏差过大时标注「存疑」。
- **衰减趋势**：趋势显著时给出每周衰减与「约 N 个月后降至 80%」，数据不足时不显示。
- **WebUI**：悬浮胶囊或 Material 3 底栏、横向切页、折叠顶栏；支持浅色/深色、AMOLED 纯黑、管理器取色与中英双语。
- **完全离线**：无网络权限、无遥测，数据只写入 `data/battery.db`。
- **多管理器**：Magisk v20.4+ / KernelSU / APatch / MMRL，仅 arm64；升级保留旧学习记录。

## 设计原则

CRecordEvolution 是测量工具，不是把每个空位都填满数字的仪表盘。产品规则如下：

- **测量优先**：直接观测、内核报告、计算结果、统计估算和预测是不同层级的数据，必须分别标注；不可获得就明确不可用。
- **证据优先**：容量值只和它背后的会话、采样一样可信；界面展示证据链，而不是只给一个百分比。
- **渐进披露**：概览回答「现在怎么样」，健康回答「是否老化」，历史回答「发生过什么」，会话详情再展开逐点原始轨迹。
- **一个指标一种含义**：SOC、SOH、EFC、W、Wh、mAh、mΩ 在所有页面保持同一定义。
- **默认无感**：daemon 安静记录，不设签到、每日损伤警告或焦虑文案。
- **设备能力感知**：厂商内核、电量计和电池拓扑不同；不支持的能力明确说明，不用虚构数据补齐。
- **本地优先**：无账号、无网络请求、无遥测，数据留在设备上。
- **效率即功能**：采样开销、存储保留策略和 WebUI 体积预算都属于产品质量。

浓缩成一句话：**简单是界面的责任，准确是算法的责任，可信是整个系统的责任。**

## 安装

需要 Magisk v20.4+ / KernelSU / APatch 任一（仅 arm64），从 [Releases](https://github.com/f1owkang/CRecordEvolution/releases) 下载：

| 资产 | 通道 | 说明 |
| :-- | :--: | :-- |
| `CRecordEvolution-*.zip` | 稳定 | 统计算法，支持应用内更新 |
| `CRecordEvolution_ML-*.zip` | 实验 | 在线学习算法，只能手动刷入 |

### 刷入流程

管理器选 zip 后，首次安装、普通升级与同版本同通道重刷都直接进行（管理器本身已有安装确认），安装器不再额外要求按键。只有检测到**降级**或 **stable ↔ ML 跨通道**时，才显示「已安装版本/通道 → 本次 zip」并要求音量键确认（音量+ 继续 / 音量- 取消，30 秒后取消）。界面语言自动跟随手机语言。安装完成后重启。

如果刷错版本但还没重启：直接再刷正确的 zip 即可——错误版本的二进制从未启动过，仍然只需要重启一次。

### 注意事项

- 两个变体同 id、同名，互斥安装；ML 实验版靠模块 **Version** 字段的 `-ML` 后缀与资产名区分，模块描述与稳定版一致。
- 升级保留 `data/battery.db` 学习记录：安装器先结束旧守护进程，再用 SQLite 一致性备份生成快照并校验，校验失败会中止安装而不是冒着撕裂数据库的风险继续；从旧模块 id `Charging_Record` 升级需先卸载旧模块。
- 升级后请尽快重启：重启前旧守护进程仍按旧口径写库，设置页会提示「已升级，重启后生效」；Magisk 低版本没有 Action 按钮，也只能等重启刷新。
- 语言跟随系统（或沿用旧版选择），也可在 WebUI 切换，模块描述会立即刷新。
- 只有 KernelSU / APatch / MMRL 能打开模块 WebUI（Magisk 只负责刷入）；底栏可在悬浮胶囊与贴底样式间切换，图表数据点可点按查看数值。
- 满电旁路供电也会记放电：状态仍是 **Full**、但电量计确实在下降时，按电量计方向累计；整段显示电量没掉时不落行，只累计使用量。
- 旧版多 daemon 遗留的重复会话/放电会自动清理，并把重复会话的充入电量从累计吞吐中扣回；不落会话的浮充段可能仍略偏高，不影响容量估算。
- 设计容量自动裁决不适合你的机型时，用 `batteryd design set <mAh>` 手动指定，`design clear` 恢复自动识别。
- 每个 Release 附 `SHA256SUMS.txt`：下载后先对准备刷入的 zip 执行 `sha256sum -c SHA256SUMS.txt`（或手动比对哈希）再刷入。

## 工作原理

描述里的数字来自两条独立的路：一条读内核电量计，一条由充电过程实测反推。

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/images/how-it-works-zh-dark.png">
  <img src=".github/images/how-it-works-zh.png" width="820" alt="工作原理流程图：采样 → 四路结算（含会话门控与质量互检）→ 聚合 → 输出">
</picture>

</div>

### 为什么这样做

- **不做无限积分**：库仑计一路积下去误差越滚越大；每次充电重新反推，等于每次对表。
- **没充满就拔掉的会话不可靠**：这类会话推出来的容量普遍偏高（实测可差一成），只在大涨幅会话才采信。
- **中段更可信，放电差分最稳**：顶部几个百分点常提前报满，中间段的百分比读数更可信；放电差分不经 `current_now`，在芯片内积分，是几路口径里最稳的。

### 容量趋势

三种状态：攒够 28 天数据前显示进度；测不出明显变化时显示「无显著变化」；真衰减了才显示每周掉多少。健康电池长期停在「无显著变化」是正常的，短期噪声通常大于真实衰减。

### 附加观测

只作观测、不影响健康度：静置电压、恒流充电时长、增量容量主峰；数据不够时显示采集中，不是故障。

### 电流单位与校准

`current_now` 的单位并不统一（部分内核报 mA，`charge_*` 报 µAh），量纲判错会让充入电量整体差 1000 倍。模块先按 `charge_full` 的量纲归一，再在每次充电会话结算时用「电量计差分 vs 原始电流积分」反推并持久化电流刻度，之后所有读数按该刻度换算，重启后继续有效；整个过程自动完成，设置页「数据」可查看当前刻度。缺少 `charge_counter` 的机型没有标尺，只能用量纲初判。

> [!WARNING]
> 已知不准的情况：
> - 边玩边充时负载电流可能被算进充入电量，读数偏高；熄屏充电最准（满电后长时间高负载会识别并停计）；
> - 缺 `cycle_count` 的机型该字段会省略；设计容量与电量计口径不一致时会与设备树交叉校验（见下文「设计容量」）。

### 设计容量

健康度 = 实测满充 ÷ 设计容量，两侧必须同口径。部分 vivo/iQOO 双电芯内核把**电池标签容量**（如 4508 mAh，按标签电压口径）写进 `charge_full_design`，而 `charge_full` / `charge_counter` 报的是串联整包的「单芯电荷量」（如 3220 mAh），直接相除会把健康电池打成 ~60%。模块因此会把 sysfs 值与其设备树 `vivo,bat-capacity-mah`（与电量计同口径）交叉校验，分歧超过 20% 时保留更接近实测满充容量的一侧；采纳后会推出 >110% 健康度的值一律拒绝。最终值同时用于健康度百分比、容量合理窗口、循环当量与「降到 80% 还需多久」。

两个来源都不对时，用命令行写入正确的单芯设计容量（mAh，也可直接编辑 `data/design_mah`），`design clear` 回到自动识别：

```sh
# 用 3220 mAh 作为（单芯口径的）设计容量
/data/adb/modules/CRecordEvolution/bin/batteryd design set 3220
# 删掉覆盖，恢复自动识别
/data/adb/modules/CRecordEvolution/bin/batteryd design clear
```

修改后跑一次 `batteryd once`（或重启）生效。

`batteryd diag` 会打印实际采纳的来源（`design=src=…`）。

## 常见问题

<details>
<summary>健康度超过 100% 是不是坏了？</summary>

不是。出厂标称容量普遍保守，实际满充高于设计值很常见。

</details>

<details>
<summary>和 AccuBattery 有什么区别？</summary>

思路类似，都是库仑积分；区别在于本模块用 root 直接读内核电量计，无常驻通知、无网络权限，也不依赖 Android 的电池统计接口。

</details>

<details>
<summary>多久能看到实测估算？</summary>

正常用几天就能出第一个数；ML 版要攒够 30 次有效会话才开始体现差异。

</details>

<details>
<summary>升级模块会不会丢学习记录？</summary>

不会。安装器确认旧守护进程退出后，用 SQLite 一致性备份（`VACUUM INTO`）给 `battery.db` 生成快照，并校验完整性与会话行数，通过后才替换数据目录；任一步失败都会中止安装、旧模块与旧数据保持原样，不会静默丢记录，估算记录和循环历史完整保留。

</details>

<details>
<summary>换了新电池，健康度还会被旧电池数据影响吗？</summary>

不会。更换电池后执行 `batteryd battery new --yes`：清空当前电池档案的 EMA、ML 参数、内阻基准与衰减趋势基线（历史会话与估算记录仍保留，只是不再参与当前估算），循环当量从 0 重新累计；电流刻度与设备识别结果不受影响。若新电池容量与旧电池不同，再用 `design set` 校准设计容量。新档案需要几天重新收敛。

</details>

## 从源码构建

WebUI 源码在 `webui/`（Preact + Vite），构建产物输出到 `webroot/`（生成目录，不提交）；Go daemon 是纯 Go 实现（SQLite 用 `modernc.org/sqlite`，不需要 CGO）：

```sh
pnpm install --frozen-lockfile
pnpm run verify   # 构建 + 离线扫描 + 60KB gzip 上限

go test ./... -count=1
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o bin/batteryd ./cmd/batteryd
```

`bin/batteryd` 是随模块分发的原生可执行文件：`once` 刷新一次描述并打印读数（Action 按钮执行的就是它），`json` 输出概览/设置页快照，`history` 输出历史页分页数据，`session <end_ts> [charge|discharge]` 输出单次会话详情与采样曲线（历史页「查看曲线」使用），`diag` 输出脱敏诊断摘要（设置页「复制诊断」执行它），`cells` 查看/手动校准电芯拓扑，`battery new --yes` 在更换电池后重建学习档案，`export --format csv|json|sqlite` 导出历史/趋势或完整数据库快照，`restore <db> --yes` 在停止模块后从快照恢复。开机常驻由 `service.sh` 启动 `batteryd daemon`；完整发版流程见 [`AGENTS.md`](AGENTS.md)。

## 论文支撑

设计过程中参考过的论文（PDF 库见 [`docs/`](docs/)）：

- Severson 等，*Nature Energy*（2019），利用早期循环数据预测循环寿命。 [PDF](docs/01-severson2019-nature-energy-a.pdf) · [出版记录](https://doi.org/10.1038/s41560-019-0356-8)
- He 与 Shin，ACM e-Energy（2023），松弛电压指纹。 [PDF](docs/02-vhealth-eenergy23-acm-a.pdf) · [出版记录](https://doi.org/10.1145/3575813.3576875)
- Lin 等，*Energy*（2022），恒流充电时长（CCCT）。 [SSRN 预印本 PDF](docs/03-lin2022-ccct-energy-ssrn-preprint-a.pdf) · [正式发表版](https://doi.org/10.1016/j.energy.2022.123556) · [SSRN 4018988](https://doi.org/10.2139/ssrn.4018988)
- Fly 与 Chen，*Journal of Energy Storage*（2020），充放电倍率对 ICA 的影响。 [PDF](docs/04-flychen2020-ica-rate-jes-b.pdf) · [出版记录](https://doi.org/10.1016/j.est.2020.101329)
- Beatty、Strickland 与 Ferreira，*Energies*（2024），ICA/DVA 曲线生成方法综述。 [PDF](docs/05-mdpi2024-ica-dqdv-review-b.pdf) · [出版记录](https://doi.org/10.3390/en17174309)
- Kenney 等（2024），容量衰减预测与概率模型不确定性。 [PDF](docs/06-arxiv2410.06422-bayesian-fade-c.pdf) · [arXiv v1](https://arxiv.org/abs/2410.06422v1)
- Zhang、Fu 与 Pei，*ICCK Transactions on Electric and Hybrid Vehicles*（2025），库仑计数估计 SOC 的误差背景。 [PDF](docs/07-icck2025-coulomb-counting-d.pdf) · [出版记录](https://www.icck.org/article/abs/tehv.2025.326438)
- He 与 Shin（2017），同一 V-Health 研究的早期预印本。 [PDF](docs/08-arxiv1711.03651-vhealth-preprint-c.pdf) · [arXiv v1](https://arxiv.org/abs/1711.03651v1)

本软件将 Lin 等的固定电压窗 CCCT 用于观测，单芯等效 4.20–4.30 V 窗口和筛选门槛来自项目实现。V-Health 为低负载电压观测提供研究背景，软件记录电压与当时电量，V-Health 则用松弛电压时间序列与指纹映射来估算健康度。放电隐含容量的推算和校准筛选由本项目定义。

> ML 版显示的 ± 是 RLS 相对不确定度指标，不是严格的统计置信区间。

## 参与贡献

欢迎提交 issue 与 PR。本地构建/测试命令与提交规范见 [`CONTRIBUTING.md`](.github/CONTRIBUTING.md)，漏洞请按 [`SECURITY.md`](.github/SECURITY.md) 私下报告；请遵循 [`CODE_OF_CONDUCT.md`](.github/CODE_OF_CONDUCT.md)。

新增功能按五项评估：真实用户价值、数据准确性、运行与维护成本、与只读监测定位的契合度、结论背后的证据强度。只增加一张卡片、却不能回答一个可追溯问题的功能，通常不值得扩大界面；设备无法提供的能力应明确降级，而不是用虚构数据填充。

反馈电池或估算问题时，请附上脱敏后的 `batteryd diag` 输出（设置 → 复制诊断），不要只发截图。

## 贡献者

ChargingRecord Evolution 生态由以下贡献者共同打造（排名不分先后）：

<div align="center">

<a href="https://github.com/f1owkang"><img src="https://github.com/f1owkang.png" width="50" height="50" alt="f1owkang"></a>
<a href="https://github.com/hcnk3HrzQe"><img src="https://github.com/hcnk3HrzQe.png" width="50" height="50" alt="hcnk3HrzQe"></a>

</div>

## 致谢

- 设计思路：不会梦游的鱼
- 安装脚本：酷安@阿巴酱

喜欢这个项目的话欢迎提 PR 或点个 Star ⭐

## 免责声明

- 健康度、容量与循环数据都是**估算值**，由内核读数与充电过程推算，不保证与出厂标称或专业检测设备一致。
- 刷入本模块会修改系统的模块目录，**风险自负**；请先确认自己了解 Magisk / KernelSU / APatch 的刷入与回退方式。
- 本模块不构成任何维修或安全建议；电池鼓包、异常发热等问题请以厂商检测为准。
- 所有数据只保存在本机 `data/battery.db`，模块不发起网络请求，也不上传或收集任何信息。

## License

本项目以 [GPL-2.0](LICENSE) 协议开源。

---

<div align="center">

**Made with ❤ by [f1owkang](https://github.com/f1owkang)**

</div>
