<div align="center">

# 🔋 ChargingRecord Evolution

**Battery health written right into your root manager's module description — flash and go, zero configuration**

[![Release](https://img.shields.io/github/v/release/f1owkang/CRecordEvolution?style=flat-square&label=Release&color=blue)](https://github.com/f1owkang/CRecordEvolution/releases)
[![Downloads](https://img.shields.io/github/downloads/f1owkang/CRecordEvolution/total?style=flat-square&label=Downloads&color=green)](https://github.com/f1owkang/CRecordEvolution/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev)
[![Platform](https://img.shields.io/badge/Platform-Magisk%20%7C%20KernelSU%20%7C%20APatch%20%7C%20MMRL-blue?style=flat-square)](#installation)
[![License](https://img.shields.io/github/license/f1owkang/CRecordEvolution?style=flat-square&label=License&color=orange)](LICENSE)

English | [简体中文（中文说明）](README_ZH.md)

> 中文用户请阅读 [README_ZH.md](README_ZH.md)（Chinese users: see the [Chinese documentation](README_ZH.md)）。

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

- **Module description**: two lines with kernel/measured health and capacity, cycles and temperature; labels trim on narrow screens instead of wrapping.
- **Overview** shows the current battery level, status, and available live readings ahead of battery health and estimated capacity. The health card carries a compact evidence line (accepted samples and update age) plus a state badge: measured, learning, uncertain, stale or unavailable; measurement quality stays in its own confidence card. During charging, it also shows session progress and time to full when available.
- **Health** answers whether the battery is aging: SOH/estimated capacity, backend metric status and evidence-chain versions, four-route cross-check, the permanent daily capacity archive, and ICA/CCCT/discharge observations.
- **History** offers 7/30/90-day filters, a paginated charge/discharge timeline, and a permanent daily capacity archive. The capacity chart is a scatter of accepted session estimates over the accepted baseline; rejected samples are one tap away behind a chip that keeps their count. A selected estimate or charge bar can open the linked session when it can be identified. Session details put calculated battery-side power, current, voltage, per-sample temperature and battery level on one shared time axis: tapping or scrubbing any chart moves a single vertical cursor and updates all five readouts, A compact strip also shows screen state across the session when available (on, off or AOD), with a sampled duration and battery-side energy summary; the selected sample names the current state, and unavailable remains unknown.
- **Cross-checked estimates**: kernel full charge, mid-stretch calibration, discharge differential and settled sessions each produce a value; a wide spread is flagged as questionable.
- **Degradation trend**: when the trend is significant, shows the weekly loss and "about N months to 80%"; hidden while the data is insufficient.
- **WebUI**: floating pill or Material 3 bottom bar, swipe paging, collapsing header; light/dark themes, AMOLED black, manager palette and bilingual UI.
- **Fully offline**: no network permission, no telemetry; data is written only to `data/battery.db`.
- **Manager support**: Magisk v20.4+ / KernelSU / APatch / MMRL, arm64 only; upgrades keep the previous learning history.

## Design principles

CRecordEvolution is a measurement tool, not a dashboard that fills every empty space. The product rules are:

- **Measurement first** — observations, kernel reports, calculations, estimates and forecasts are separate kinds of data and are labelled as such; unavailable stays unavailable.
- **Evidence before confidence** — a capacity value is only as good as the sessions and samples behind it; the UI exposes that chain instead of showing a bare percentage.
- **Progressive disclosure** — overview answers "how is it now?", health answers "is it ageing?", history answers "what happened?", and session details expose the raw per-sample trace.
- **One metric, one meaning** — SOC, SOH, EFC, W, Wh, mAh and mΩ keep one definition across pages.
- **Calm by default** — the daemon records quietly; there are no streaks, daily damage warnings or anxiety copy.
- **Capability awareness** — vendor kernels, fuel gauges and battery topologies differ; unsupported features say so rather than inventing data.
- **Local by nature** — no account, no network requests, no telemetry; data stays on the device.
- **Efficiency as a feature** — sampling cost, storage retention and the WebUI bundle budget are part of the product quality.

The short version: **the interface owes simplicity, the algorithm owes accuracy, and the whole system owes trust.**

## Installation

Requires Magisk v20.4+, KernelSU, or APatch (arm64 only). Download from [Releases](https://github.com/f1owkang/CRecordEvolution/releases):

| Asset | Channel | Notes |
| :-- | :--: | :-- |
| `CRecordEvolution-*.zip` | Stable | Statistical algorithm, supports in-app updates |
| `CRecordEvolution_ML-*.zip` | Experimental | Online-learning algorithm, manual flash only |

### Flashing

Pick the zip in your manager. First installs, normal upgrades and reinstalls of the same build proceed without extra prompts — the manager already asks for its own confirmation. The installer only asks for a volume-key confirmation when it detects a **downgrade** or a **stable ↔ ML channel switch**, and shows the installed vs incoming version/channel first (Volume Up = continue, Volume Down = cancel, 30 s timeout = cancel). The UI language follows the phone language automatically. Reboot when done.

If you flashed the wrong build but have not rebooted yet, simply flash the correct zip again: the wrong binary never starts, so you still only reboot once.

### Notes

- Both variants share the same id and name and are mutually exclusive; the ML build is marked by the `-ML` suffix in the module **Version** field (and by the asset name), so the module description matches the stable build.
- Upgrades keep the `data/battery.db` learning history: the installer stops the old daemon, snapshots the database with SQLite's consistent backup, verifies it, and aborts the upgrade instead of risking a torn database. Uninstall the old module (id `Charging_Record`) first when coming from that version.
- Reboot soon after upgrading: until then the old daemon keeps writing with the old units, and Settings shows "Updated — restart to apply"; older Magisk versions have no Action button, so wait for the reboot.
- The language follows the system (or the previous choice) and can be switched in the WebUI; the module description refreshes immediately.
- Only KernelSU / APatch / MMRL can open the module WebUI (Magisk only flashes it); the bottom bar toggles between a floating pill and the classic style, and chart points can be tapped for exact values.
- Bypass charging is recorded too: when the status stays **Full** but the fuel gauge is actually dropping, the discharge session follows the gauge direction; a segment with no reported % drop only accumulates usage and produces no history row.
- Duplicate sessions left by an old multi-daemon install are cleaned automatically, and their charging energy is deducted from the lifetime total; float-charge segments that never became sessions can still leave it slightly high. Capacity estimates are not affected.
- If automatic design-capacity arbitration does not fit your device, set it with `batteryd design set <mAh>`; `design clear` restores automatic detection.
- Each release ships `SHA256SUMS.txt`: after downloading, run `sha256sum -c SHA256SUMS.txt` (or compare the hash manually) against the zip you are about to flash.

## How it works

The numbers in the description come from two independent paths: one reads the kernel fuel gauge, the other back-calculates from the charging process.

<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/images/how-it-works-en-dark.png">
  <img src=".github/images/how-it-works-en.png" width="820" alt="How it works: sampling → four settlement paths (with session gates and quality check) → aggregation → output">
</picture>

</div>

### Why it works this way

- **No indefinite integration**: a coulomb counter would keep accumulating error; re-deriving the capacity on every charge is like re-syncing a clock.
- **Partial sessions are unreliable**: their derived capacity tends to run high (up to 10% in measured data), so only large-swing sessions are accepted.
- **The mid stretch is more trustworthy, and the discharge differential is the steadiest**: the top few percentage points often report full early, while percentages in the middle hold up better; the discharge differential never goes through `current_now` and integrates inside the chip.

### Capacity trend

Three states: progress until 28 days of data; "no significant change" when no clear movement can be measured; and a weekly loss only once real degradation sets in. A healthy battery staying at "no significant change" is normal — short-term noise is usually larger than real degradation.

### Extra observations

Observations only, never affecting health: resting voltage, constant-current charge time and the incremental-capacity main peak; they show as collecting when data is insufficient — not a fault.

### Current units and calibration

`current_now` is not consistent in practice: some kernels report mA while `charge_*` stays in µAh, and a wrong dimension scales the charge input by 1000×. The module first normalises by the dimension of `charge_full`, then at every charge-session settlement back-derives the current scale from "fuel-gauge differential vs the integral of raw current readings" and persists it; all later readings are converted with that scale, surviving reboots. Everything is automatic — the Settings → "Data" section shows the active scale. Devices without a `charge_counter` node have no reference and keep the dimension-based initial guess.

> [!WARNING]
> Known inaccuracies:
> - Using the phone while charging can count load current as charge input, so readings run high; screen-off charging is the most accurate (prolonged high-load use after reaching full is detected and stopped);
> - Devices without `cycle_count` have that field omitted; a design capacity that disagrees with the fuel gauge is cross-checked against the device tree (see "Design capacity" below).

### Design capacity

Health is measured full-charge capacity ÷ design capacity, so both sides must use the same basis. Some vivo/iQOO dual-cell kernels put the *battery label* capacity (e.g. 4508 mAh at the label voltage) into `charge_full_design`, while `charge_full` / `charge_counter` report the single-cell charge of the series pack (e.g. 3220 mAh) — dividing them puts a healthy battery at ~60%. The module therefore cross-checks the sysfs value against the `vivo,bat-capacity-mah` device-tree property (same basis as the fuel gauge) and, when the two disagree by more than 20%, keeps the one closer to the measured full charge; a value that would imply more than 110% health is rejected. The chosen number feeds the health percentage, the plausible-capacity window, the cycle equivalent and the "weeks to 80%" projection.

If both sources are wrong for your device, set the correct single-cell design capacity (mAh) from the command line (or write it to `data/design_mah`); run `design clear` to go back to automatic detection:

```sh
# use 3220 mAh as the (single-cell) design capacity
/data/adb/modules/CRecordEvolution/bin/batteryd design set 3220
# remove the override and go back to automatic detection
/data/adb/modules/CRecordEvolution/bin/batteryd design clear
```

Run `batteryd once` (or reboot) after changing it to refresh the module description and health values.

`batteryd diag` prints which source was used (`design=src=…`).

## FAQ

<details>
<summary>Is a health reading above 100% a sign of something broken?</summary>

No. Factory-rated capacity is generally conservative, so the actual full-charge capacity often exceeds the design value.

</details>

<details>
<summary>How is this different from AccuBattery?</summary>

The idea is similar — both integrate charge. The difference is that this module uses root to read the kernel fuel gauge directly: no persistent notification, no network permission, and no dependency on Android's battery stats API.

</details>

<details>
<summary>How long until I see a measured estimate?</summary>

A few days of normal use gets you the first number; the ML build needs 30 valid sessions before it starts to diverge.

</details>

<details>
<summary>Will upgrading the module lose my learning history?</summary>

No. The installer stops the old daemon after confirming it exited, takes a consistent SQLite snapshot of `battery.db` (`VACUUM INTO`), checks its integrity and session row count, and only then replaces the data directory. If any of those steps fails the installation is aborted and the previous module/data stays untouched, so estimate records and cycle history are not silently lost.

</details>

<details>
<summary>I replaced the battery — will the old battery's data affect the new health reading?</summary>

No. Run `batteryd battery new --yes` after the replacement: the current battery profile clears its EMA, ML parameters, internal-resistance baseline and degradation trend (historical sessions and estimates stay visible but no longer feed the current estimate), and cycle equivalent restarts from 0. The learned current scale and device detection stay intact. If the new battery has a different capacity, calibrate it again with `design set`. The new profile usually needs a few days to converge.

</details>

## Build from source

The WebUI source lives in `webui/` (Preact + Vite) and builds into `webroot/` (generated, not committed); the Go daemon is pure Go (SQLite via `modernc.org/sqlite`, no CGO needed):

```sh
pnpm install --frozen-lockfile
pnpm run verify   # build + offline scan + 60KB gzip ceiling

go test ./... -count=1
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o bin/batteryd ./cmd/batteryd
```

`bin/batteryd` is the native executable shipped in the module: `once` refreshes the description and prints the current readings (what the manager's Action button runs), `json` emits the Overview/Settings snapshot, `history` emits the paged History data, `session <end_ts> [charge|discharge]` emits one session's details and sample curves (used by History → "View curves"), `diag` emits a redacted diagnostics summary (Settings → "Copy diagnostics"), `cells` shows/overrides the cell topology, `battery new --yes` rebuilds the learning profile after a battery replacement, `export --format csv|json|sqlite` exports history/trends or a full database snapshot, and `restore <db> --yes` restores a snapshot after the module is stopped. On boot `service.sh` starts `batteryd daemon`; see [`AGENTS.md`](AGENTS.md) for the full release flow.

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

The app uses the fixed-voltage-window CCCT concept from Lin et al. with its own equivalent 4.20–4.30 V per-cell window and screening criteria. V-Health provides the research background for low-load voltage observations. The app records individual voltage and charge-level readings, while V-Health estimates health using relaxation traces and fingerprint maps. The app defines its own discharge-based implied capacity calculation and calibration criteria.

> The ± shown by the ML build is an RLS relative-uncertainty indicator, not a strict statistical confidence interval.

## Contributing

Issues and pull requests are welcome. Read [`CONTRIBUTING.md`](.github/CONTRIBUTING.md) for the local build/test commands and commit style, report vulnerabilities privately as described in [`SECURITY.md`](.github/SECURITY.md), and follow the [`CODE_OF_CONDUCT.md`](.github/CODE_OF_CONDUCT.md).

Feature proposals are weighed on five axes: actual user value, data accuracy, runtime/maintenance cost, fit with read-only monitoring, and strength of the evidence behind the claim. A feature that adds a card but not a traceable answer is usually not worth the surface area; capabilities a device cannot expose should degrade explicitly rather than be filled with invented data.

When reporting a battery or estimate issue, attach the redacted `batteryd diag` output (Settings → Copy diagnostics) instead of screenshots only.

## Contributors

ChargingRecord Evolution is built by the following contributors (in no particular order):

<div align="center">

<a href="https://github.com/f1owkang"><img src="https://github.com/f1owkang.png" width="50" height="50" alt="f1owkang"></a>
<a href="https://github.com/hcnk3HrzQe"><img src="https://github.com/hcnk3HrzQe.png" width="50" height="50" alt="hcnk3HrzQe"></a>

</div>

## Acknowledgements

- Design concept: 不会梦游的鱼
- Install script: 酷安@阿巴酱

If you like the project, PRs and stars are welcome ⭐

## Disclaimer

- Health, capacity and cycle figures are **estimates** derived from kernel readings and the charging process; they are not guaranteed to match factory ratings or professional test equipment.
- Flashing this module modifies your system's module directory — **proceed at your own risk**, and only after you understand how to flash and roll back with Magisk / KernelSU / APatch.
- Nothing here constitutes repair or safety advice; for swelling, abnormal heat or other battery faults, rely on the manufacturer's diagnostics.
- All data stays in the local `data/battery.db`; the module makes no network requests and never uploads or collects anything.

## License

This project is licensed under [GPL-2.0](LICENSE).

---

<div align="center">

**Made with ❤ by [f1owkang](https://github.com/f1owkang)**

</div>
