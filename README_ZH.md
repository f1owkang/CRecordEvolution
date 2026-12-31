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

- **模块描述**显示内核与实测健康度、容量、循环和温度，窄屏自动精简标签。
- **概览**看实时电量、状态、充电进度和充满预估，也显示设备型号及设备上报的电池技术与型号。健康卡标注状态、样本数与更新时间。
- **健康**看近期容量走势、永久日档案、四路容量互检、最近一次估算的依据以及 ICA／CCCT 等观测。
- **历史**按 7／30／90 天筛选充放电，按需展开未采信估算，可预览或打开五条同步的会话曲线。完整曲线在数据可用时还会显示屏幕状态。
- **界面**默认使用 Material 3 控件，可在设置 → 外观切换可选的 HyperOS 4 风格，支持横滑切页、折叠顶栏、深浅色、纯黑、宿主取色、预设和自定义强调色、系统字体及中英双语。
- **完全离线**，无遥测，记录与学习数据留在设备。

## 安装

从 [Releases](https://github.com/f1owkang/CRecordEvolution/releases) 下载 ZIP，用 Magisk v20.4+、KernelSU 或 APatch 刷入后重启（仅 arm64）。WebUI 可从 KernelSU、APatch 或 MMRL 打开。

| 发行包 | 更新方式 |
| :-- | :-- |
| `CRecordEvolution-*.zip` | 稳定版，支持应用内更新 |
| `CRecordEvolution_ML-*.zip` | 实验版，仅手动刷入，版本后缀 `-ML` |

- 降级或跨通道时按音量加继续，按音量减或等待 30 秒取消。
- 普通升级会校验并保留数据库。原位恢复模式请先备份。旧模块 `Charging_Record` 需先卸载。
- 下载后可按发行页的 `SHA256SUMS.txt` 比对 ZIP 哈希。

## 工作原理

软件用充电会话反推满充容量，与内核满充、中段校准及放电差分互检。口径偏差过大时标为「存疑」。

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/images/how-it-works-zh-dark.png">
  <img src=".github/images/how-it-works-zh.png" width="820" alt="工作原理流程图：采样 → 四路结算（含会话门控与质量互检）→ 聚合 → 输出">
</picture>

</div>

### 设计容量

健康度为估算满充容量除以同口径的设计容量。自动识别不适合机型时，可用 `batteryd design set <mAh>` 覆盖，或用 `batteryd design clear` 恢复自动识别。运行 `batteryd once` 或重启后刷新。

## 常见问题

- **健康度为何超过 100%？** 实际满充容量可能高于标称设计容量。
- **多久能看到估算？** 通常需要几天积累有效会话。ML 版从 30 次有效会话起体现差异。
- **换电池怎么办？** 执行 `batteryd battery new --yes` 建立新学习档案，旧历史仍可查阅。
- **会话曲线为什么会断开？** 缺少读数或采样中断较久时，曲线会留空。确认读到零电流时仍显示 0 A，电压可用时也显示 0 W。旧记录曾用零表示部分缺测，无法确认来源的旧零值按缺测处理。

## 从源码构建

构建 WebUI 需要项目指定版本的 Node.js 和 pnpm。

```sh
pnpm install --frozen-lockfile
pnpm run verify   # 构建 + 离线扫描 + 192 KiB gzip 上限

go test ./... -count=1
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o bin/batteryd ./cmd/batteryd
```

开发、命令与发版说明见 [AGENTS.md](AGENTS.md)。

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

> ML 版显示的 ± 是 RLS 相对不确定度指标，不是严格的统计置信区间。

## 参与贡献

欢迎提交 issue 与 PR。本地构建/测试命令与提交规范见 [`CONTRIBUTING.md`](.github/CONTRIBUTING.md)，漏洞请按 [`SECURITY.md`](.github/SECURITY.md) 私下报告；请遵循 [`CODE_OF_CONDUCT.md`](.github/CODE_OF_CONDUCT.md)。

反馈电池或估算问题时，请附上脱敏后的 `batteryd diag` 输出（设置 → 复制诊断），不要只发截图。

## 贡献者

<div align="center">

<a href="https://github.com/f1owkang"><img src="https://github.com/f1owkang.png" width="50" height="50" alt="f1owkang"></a>
<a href="https://github.com/hcnk3HrzQe"><img src="https://github.com/hcnk3HrzQe.png" width="50" height="50" alt="hcnk3HrzQe"></a>
<a href="https://github.com/diemaxxing"><img src="https://github.com/diemaxxing.png" width="50" height="50" alt="diemaxxing"></a>

</div>

## 致谢

- 设计思路：不会梦游的鱼
- 安装脚本：酷安@阿巴酱

## 免责声明

健康度、容量与循环数据为估算。刷入前请确认管理器的备份与回退方式。出现鼓包或异常发热时，请以厂商检测为准。

## License

本项目以 [GPL-2.0](LICENSE) 协议开源。

---

<div align="center">

**Made with ❤ by [f1owkang](https://github.com/f1owkang)**

</div>
