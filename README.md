<div align="center">

# 🔋 ChargingRecord Evolution

**Battery health written right into your root manager's module description — flash and go, zero configuration**

[![Release](https://img.shields.io/github/v/release/f1owkang/CRecordEvolution?style=flat-square&label=Release&color=blue)](https://github.com/f1owkang/CRecordEvolution/releases)
[![Downloads](https://img.shields.io/github/downloads/f1owkang/CRecordEvolution/total?style=flat-square&label=Downloads&color=green)](https://github.com/f1owkang/CRecordEvolution/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev)
[![Platform](https://img.shields.io/badge/Platform-Magisk%20%7C%20KernelSU%20%7C%20APatch%20%7C%20MMRL-blue?style=flat-square)](#installation)
[![License](https://img.shields.io/github/license/f1owkang/CRecordEvolution?style=flat-square&label=License&color=orange)](LICENSE)

English | [简体中文（中文说明）](README_ZH.md)

[Features](#features) | [Screenshots](#screenshots) | [Installation](#installation) | [How it works](#how-it-works) | [FAQ](#faq) | [Build from source](#build-from-source) | [Acknowledgements](#acknowledgements)

</div>

---

## Screenshots

The four WebUI pages (Overview / Health / History / Settings) at a glance. The battery data in the screenshots is **fabricated demo data**, used only to illustrate the UI — it does not represent any real device or any measured result.

<div align="center">

| Overview | Health | History · Records | History · Trends | Settings |
| :---: | :---: | :---: | :---: | :---: |
| <a href=".github/images/overview-en.png"><img src=".github/images/overview-en.png" width="168" alt="Overview page"></a> | <a href=".github/images/health-en.png"><img src=".github/images/health-en.png" width="168" alt="Health page"></a> | <a href=".github/images/history-en.png"><img src=".github/images/history-en.png" width="168" alt="History records"></a> | <a href=".github/images/trends-en.png"><img src=".github/images/trends-en.png" width="168" alt="History trends"></a> | <a href=".github/images/settings-en.png"><img src=".github/images/settings-en.png" width="168" alt="Settings page"></a> |

</div>

## Features

- **Module description** shows kernel and measured health, capacity, cycles and temperature, with shorter labels on narrow screens.
- **Overview** shows live charge, progress and time to full, plus the device model and any battery technology or model reported by the device. The health card gives status, accepted samples and update age.
- **Health** shows a recent capacity trend, a permanent daily archive, four capacity checks, the evidence behind the latest estimate, and observations such as ICA and CCCT.
- **History** filters charge and discharge by 7/30/90 days, reveals rejected estimates on demand, and previews or opens five synchronized session curves. Full curves include screen state when available.
- **Interface** uses Material 3 components by default and offers an optional HyperOS 4 style under Settings → Appearance, with swipe paging, a collapsing header, light/dark/AMOLED themes, host colors, preset and custom accents, a system font option, and English/Chinese.
- **Fully offline**, with zero telemetry and on-device records and learning data.

## Installation

Download a ZIP from [Releases](https://github.com/f1owkang/CRecordEvolution/releases), flash it with Magisk v20.4+, KernelSU or APatch, and reboot (arm64 only). KernelSU, APatch and MMRL can open the WebUI.

| Asset | Updates |
| :-- | :-- |
| `CRecordEvolution-*.zip` | Stable, with in-app updates |
| `CRecordEvolution_ML-*.zip` | Experimental, manual flash, `-ML` version suffix |

- For downgrades or channel switches, press Volume Up to continue or Volume Down to cancel. Confirmation expires after 30 seconds.
- Normal upgrades verify and preserve the database. Back up before an in-place recovery install. Uninstall the old `Charging_Record` module before switching.
- Verify the downloaded ZIP against `SHA256SUMS.txt` on the release page.

## How it works

The app estimates full-charge capacity from charge sessions and checks it against the kernel, mid-charge calibration and discharge differences. A large disagreement is flagged as uncertain.

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/images/how-it-works-en-dark.png">
  <img src=".github/images/how-it-works-en.png" width="820" alt="How it works: sampling → four settlement paths (with session gates and quality check) → aggregation → output">
</picture>

</div>

### Design capacity

Health is estimated full-charge capacity divided by design capacity on the same measurement basis. Use `batteryd design set <mAh>` to override automatic detection or `batteryd design clear` to restore it. Run `batteryd once` or reboot to refresh.

## FAQ

- **Why can health exceed 100%?** Actual full-charge capacity can exceed the rated design capacity.
- **How soon will I see an estimate?** Usually after a few days of valid sessions. The ML build starts to diverge after 30 valid sessions.
- **What if I replace the battery?** Run `batteryd battery new --yes` to start a new learning profile. Earlier history remains available.
- **Why are there gaps in session curves?** Missing readings and long sampling interruptions leave gaps. A confirmed zero current still appears as 0 A and, when voltage is available, 0 W. Earlier records stored some missing current readings as zero, so an older zero without confirmation is treated as missing.

## Build from source

Build the WebUI with the Node.js and pnpm versions specified by the project.

```sh
pnpm install --frozen-lockfile
pnpm run verify   # build + offline scan + 192 KiB gzip ceiling

go test ./... -count=1
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o bin/batteryd ./cmd/batteryd
```

See [AGENTS.md](AGENTS.md) for development, command and release details.

## Research

Papers consulted during design (PDF library in [`docs/`](docs/)):

- Severson et al., *Nature Energy* (2019), predicting cycle life from early-cycle data. [PDF](docs/01-severson2019-nature-energy-a.pdf) · [Publication](https://doi.org/10.1038/s41560-019-0356-8)
- He & Shin, ACM e-Energy (2023), voltage-relaxation fingerprinting. [PDF](docs/02-vhealth-eenergy23-acm-a.pdf) · [Publication](https://doi.org/10.1145/3575813.3576875)
- Lin et al., *Energy* (2022), constant-current charging time (CCCT). [SSRN preprint PDF](docs/03-lin2022-ccct-energy-ssrn-preprint-a.pdf) · [Published article](https://doi.org/10.1016/j.energy.2022.123556) · [SSRN 4018988](https://doi.org/10.2139/ssrn.4018988)
- Fly & Chen, *Journal of Energy Storage* (2020), the effect of charge and discharge rates on ICA. [PDF](docs/04-flychen2020-ica-rate-jes-b.pdf) · [Publication](https://doi.org/10.1016/j.est.2020.101329)
- Beatty, Strickland & Ferreira, *Energies* (2024), review of ICA/DVA curve generation methods. [PDF](docs/05-mdpi2024-ica-dqdv-review-b.pdf) · [Publication](https://doi.org/10.3390/en17174309)
- Kenney et al. (2024), capacity fade prediction and uncertainty in probabilistic models. [PDF](docs/06-arxiv2410.06422-bayesian-fade-c.pdf) · [arXiv v1](https://arxiv.org/abs/2410.06422v1)
- Zhang, Fu & Pei, *ICCK Transactions on Electric and Hybrid Vehicles* (2025), background on errors in coulomb-counting SOC estimation. [PDF](docs/07-icck2025-coulomb-counting-d.pdf) · [Publication](https://www.icck.org/article/abs/tehv.2025.326438)
- He & Shin (2017), an early preprint of the same V-Health research. [PDF](docs/08-arxiv1711.03651-vhealth-preprint-c.pdf) · [arXiv v1](https://arxiv.org/abs/1711.03651v1)

> The ± shown by the ML build is an RLS relative-uncertainty indicator, not a strict statistical confidence interval.

## Contributing

Issues and pull requests are welcome. Read [`CONTRIBUTING.md`](.github/CONTRIBUTING.md) for the local build/test commands and commit style, report vulnerabilities privately as described in [`SECURITY.md`](.github/SECURITY.md), and follow the [`CODE_OF_CONDUCT.md`](.github/CODE_OF_CONDUCT.md).

When reporting a battery or estimate issue, attach the redacted `batteryd diag` output (Settings → Copy diagnostics) instead of screenshots only.

## Contributors

<div align="center">

<a href="https://github.com/f1owkang"><img src="https://github.com/f1owkang.png" width="50" height="50" alt="f1owkang"></a>
<a href="https://github.com/hcnk3HrzQe"><img src="https://github.com/hcnk3HrzQe.png" width="50" height="50" alt="hcnk3HrzQe"></a>
<a href="https://github.com/diemaxxing"><img src="https://github.com/diemaxxing.png" width="50" height="50" alt="diemaxxing"></a>

</div>

## Acknowledgements

- Design concept: 不会梦游的鱼
- Install script: 酷安@阿巴酱

## Disclaimer

Health, capacity and cycle figures are estimates. Check your manager’s backup and rollback procedure before flashing. For swelling or abnormal heat, seek manufacturer diagnostics.

## License

This project is licensed under [GPL-2.0](LICENSE).

---

<div align="center">

**Made with ❤ by [f1owkang](https://github.com/f1owkang)**

</div>
