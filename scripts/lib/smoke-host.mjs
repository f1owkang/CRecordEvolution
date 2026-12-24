import { createServer } from 'node:http';
import { readFileSync, existsSync } from 'node:fs';
import { extname, join, normalize } from 'node:path';
import { chromium } from 'playwright-core';

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.wasm': 'application/wasm',
  '.ttf': 'font/ttf',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.txt': 'text/plain; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
};

// Mock 宿主取色：MMRL/WebUI-X 会注入 /internal/colors.css（M3 调色板）。
// 通过 /__colors/off|on 开关模拟「不支持取色的管理器」，用于验证优雅降级。
const COLOR_PALETTE_LIGHT =
  ':root{--primary:#00696d;--onPrimary:#ffffff;--primaryContainer:#6ff6ff;' +
  '--onPrimaryContainer:#002022;--secondary:#4a6365;--onSecondary:#ffffff;' +
  '--secondaryContainer:#cce8ea;--onSecondaryContainer:#051f21;--tertiary:#4f5f7c;' +
  '--onTertiary:#ffffff;--tertiaryContainer:#d6e3ff;--onTertiaryContainer:#071b35;' +
  '--error:#ba1a1a;--onError:#ffffff;--errorContainer:#ffdad6;--onErrorContainer:#410002;' +
  '--background:#f4fbfb;--onBackground:#161d1d;--surface:#f4fbfb;--onSurface:#161d1d;' +
  '--surfaceVariant:#dae4e5;--onSurfaceVariant:#3f4849;--surfaceContainerLowest:#ffffff;' +
  '--surfaceContainerLow:#eef5f5;--surfaceContainer:#e8f0f0;--surfaceContainerHigh:#e2eaea;' +
  '--surfaceContainerHighest:#dce4e5;--outline:#6f7979;--outlineVariant:#bec8c8;' +
  '--shadow:#000000;--inverseSurface:#2b3232;--inverseOnSurface:#ecf2f2;' +
  '--inversePrimary:#4cd9e1;--surfaceBright:#f4fbfb;--surfaceDim:#d4dcdc}';
const COLOR_PALETTE_DARK =
  ':root{--primary:#b3c5ff;--onPrimary:#002e69;--primaryContainer:#26427f;' +
  '--onPrimaryContainer:#dae2ff;--secondary:#bfc6dc;--onSecondary:#293042;' +
  '--secondaryContainer:#3f4759;--onSecondaryContainer:#dbe2f9;--tertiary:#a5cbe9;' +
  '--onTertiary:#0a344c;--tertiaryContainer:#234b63;--onTertiaryContainer:#c1e7ff;' +
  '--error:#ffb4ab;--onError:#690005;--errorContainer:#93000a;--onErrorContainer:#ffdad6;' +
  '--background:#111318;--onBackground:#e2e2e9;--surface:#111318;--onSurface:#e2e2e9;' +
  '--surfaceVariant:#44474f;--onSurfaceVariant:#c4c6d0;--surfaceContainerLowest:#0c0e13;' +
  '--surfaceContainerLow:#191c20;--surfaceContainer:#1d2024;--surfaceContainerHigh:#282a2f;' +
  '--surfaceContainerHighest:#33353a;--outline:#8e9099;--outlineVariant:#44474f;' +
  '--shadow:#000000;--inverseSurface:#e2e2e9;--inverseOnSurface:#2f3034;' +
  '--inversePrimary:#425e9a;--surfaceBright:#37393e;--surfaceDim:#111318}';
// Monochrome（issue #13 真机截图取值）：primary 近白但 secondary/tertiary 是深灰/纯黑，
// 后者按角色直接当图表颜色会融进卡片底（#0b0b0d）。用于验证取色主题的对比度纠偏。
const COLOR_PALETTE_MONO =
  ':root{--primary:#ffffff;--onPrimary:#000000;--primaryContainer:#000000;' +
  '--onPrimaryContainer:#e6e6e6;--secondary:#474747;--onSecondary:#ffffff;' +
  '--secondaryContainer:#474747;--onSecondaryContainer:#e6e6e6;--tertiary:#000000;' +
  '--onTertiary:#ffffff;--tertiaryContainer:#000000;--onTertiaryContainer:#e6e6e6;' +
  '--error:#ffb4ab;--onError:#690005;--errorContainer:#93000a;--onErrorContainer:#ffdad6;' +
  '--background:#000000;--onBackground:#e6e6e6;--surface:#000000;--onSurface:#e6e6e6;' +
  '--surfaceVariant:#1f1f24;--onSurfaceVariant:#c6c6c6;--surfaceContainerLowest:#000000;' +
  '--surfaceContainerLow:#0b0b0d;--surfaceContainer:#0b0b0d;--surfaceContainerHigh:#1f1f24;' +
  '--surfaceContainerHighest:#2e2e2e;--outline:#5f6773;--outlineVariant:#1f1f24;' +
  '--shadow:#000000;--inverseSurface:#e6e6e6;--inverseOnSurface:#000000;' +
  '--inversePrimary:#000000;--surfaceBright:#2e2e2e;--surfaceDim:#000000}';

function createSmokeServer(WEBROOT) {
  let colorsMock = true;
  let paletteMode = 'light';
  return createServer((req, res) => {
    const url = new URL(req.url, 'http://localhost');
    if (url.pathname === '/favicon.ico') {
      res.writeHead(204);
      res.end();
      return;
    }
    if (url.pathname === '/__colors/off') {
      colorsMock = false;
      res.writeHead(200, { 'content-type': 'text/plain' });
      res.end('off');
      return;
    }
    if (url.pathname === '/__colors/on') {
      colorsMock = true;
      res.writeHead(200, { 'content-type': 'text/plain' });
      res.end('on');
      return;
    }
    if (url.pathname === '/__colors/dark') {
      paletteMode = 'dark';
      res.writeHead(200, { 'content-type': 'text/plain' });
      res.end('dark');
      return;
    }
    if (url.pathname === '/__colors/light') {
      paletteMode = 'light';
      res.writeHead(200, { 'content-type': 'text/plain' });
      res.end('light');
      return;
    }
    if (url.pathname === '/__colors/mono') {
      paletteMode = 'mono';
      res.writeHead(200, { 'content-type': 'text/plain' });
      res.end('mono');
      return;
    }
    if (url.pathname === '/internal/colors.css') {
      res.writeHead(200, { 'content-type': 'text/css' });
      // 不支持取色的宿主返回空样式而不是 404，避免冒烟把 404 记为 console error；
      // 真实宿主无该路径时会自然 404，但探测只认 --primary 变量，行为一致。
      const palettes = {
        dark: COLOR_PALETTE_DARK,
        mono: COLOR_PALETTE_MONO,
        light: COLOR_PALETTE_LIGHT,
      };
      res.end(colorsMock ? palettes[paletteMode] || COLOR_PALETTE_LIGHT : ':root{}');
      return;
    }
    if (url.pathname === '/internal/insets.css') {
      // 模拟宿主拦截：真实设备上由 KernelSU/APatch 注入，这里给空样式避免 404 噪音。
      res.writeHead(200, { 'content-type': 'text/css' });
      res.end(
        ':root{--safe-area-inset-top:0px;--safe-area-inset-right:0px;--safe-area-inset-bottom:0px;--safe-area-inset-left:0px}'
      );
      return;
    }
    let rel = decodeURIComponent(url.pathname);
    if (rel.endsWith('/')) rel += 'index.html';
    const file = normalize(join(WEBROOT, rel));
    if (!file.startsWith(WEBROOT) || !existsSync(file)) {
      res.writeHead(404);
      res.end('not found');
      return;
    }
    res.writeHead(200, { 'content-type': MIME[extname(file)] || 'application/octet-stream' });
    res.end(readFileSync(file));
  });
}

const now = Math.floor(Date.now() / 1000);
const day = 86400;

const jsonDoc = {
  channel: 'stable',
  version: '1.4.0(40)',
  design_mah: 5000,
  full_mah: 4800,
  cycles: 210,
  pct: 96,
  est_mah: 4500,
  samples: 42,
  cycle_equiv: 1.42,
  r_moh: 88.4,
  temp_c: 31.5,
  trend_mah_per_week: -6.2,
  trend_state: 'significant',
  trend_span_day: 21,
  // 终点预测：后端按显著衰减斜率算好周数（18 周≈4 个月），前端只换算单位
  weeks_to_80: 18,
  // 趋势虚线端点：与 recent 同一份数据拟合（后端 trend_from/to），前端直接画线
  trend_from_mah: 4600,
  trend_to_mah: 4490,
  quality: {
    ok: true,
    spread_pct: 4,
    grade: 'good',
    channels: 4,
    calibrated: true,
    ema_mah: 4500,
    mid_mah: 4600,
    dis_mah: 4480,
    full_mah: 4800,
  },
  // 估算证据行：来源口径 + 更新时间 + 质量等级，概览主卡下方展示。
  // 后端 MetricStatus + 证据链：前端优先读 evidence.status，不再自行猜状态。
  evidence: {
    value_mah: 4500,
    design_mah: 5000,
    source: 'counter',
    status: 'ready',
    updated_at: now - 7200,
    sample_count: 42,
    session_ids: [String(now - 3600) + '-' + String(now)],
    battery_since: 0,
    algorithm_version: 'stable-1',
    calibration_version: 'v3',
    battery_epoch: '#1',
  },
  est_source: 'counter',
  est_updated: now - 7200,
  est_age_sec: 7200,
  updated: '2026-10-27 19:00',
  samples_n: 1420,
  sessions_n: 37,
  calib: {
    current_node: '/sys/class/power_supply/battery/current_now',
    counter_node: '/sys/class/power_supply/battery/charge_counter',
    current_scale: 1000,
    current_unit: 'ma',
    raw_current: 3000,
    current_ua: 3000000,
  },
  device: {
    supply: 'battery',
    model: 'Demo Phone',
    battery_technology: 'Li-poly',
    battery_model: 'DEMO-9500',
    cells_physical: 0,
    cells_physical_src: 'unknown',
    cells_physical_auto: 0,
    cells_report: 1,
    cells_report_src: 'single_voltage',
    cells_report_auto: 1,
    current_unit: 'ma',
    counter_unit: 'uah',
    design_source: 'sysfs',
    features: ['charge_session', 'counter', 'discharge', 'mid_calibration', 'ccct', 'ica'].map(
      (key) => ({ key, ok: true })
    ),
  },
  // 充电中实时数据：概览页实时卡与 15s 轮询都消费这两个字段；
  // daemon.stale 触发设置页「已升级，重启后生效」行。
  live: {
    status: 'Charging',
    cap: 76,
    current_ua: 2450000,
    voltage_uv: 4210000,
    power_mw: 10314,
    charging: {
      start_ts: now - 720,
      start_cap: 61,
      cap: 76,
      acc_uah: 1234000,
      secs: 720,
      avg_current_ua: 6170000,
      eta_min: 42,
    },
  },
  daemon: { version: '1.4.0(40)', ts: now, age_sec: 12, stale: true },
  // 多 daemon 遗留重复记录清理结果（issue #12）：仅保留在 JSON 里，WebUI 不再展示，
  // 这里保留字段用于断言设置页不会重新长出这两行。
  dup_repair: { ts: now - day * 2, sessions: 4, discharges: 1, charge_mah: 2300 },
  recent: [
    { ts: now - day * 4, mah: 4620 },
    { ts: now - day * 3, mah: 4560 },
    { ts: now - day * 2, mah: 4510 },
    { ts: now - day, mah: 4500 },
    { ts: now, mah: 4530 },
  ],
  sessions: [],
  rest_points: [],
  ccct: [],
  ica_peaks: [],
  discharge_recent: [],
};

const sessions = [
  {
    start_ts: now - day * 2 - 3600,
    end_ts: now - day * 2,
    start_cap: 30,
    end_cap: 68,
    delta_pct: 38,
    est_mah: 4480,
    valid: true,
    temp_avg: 30,
    c_rate: 0.42,
  },
  {
    start_ts: now - day - 2800,
    end_ts: now - day,
    start_cap: 30,
    end_cap: 76,
    delta_pct: 46,
    est_mah: 4510,
    valid: true,
    temp_avg: 32,
    c_rate: 0.5,
  },
  {
    start_ts: now - 3600,
    end_ts: now,
    start_cap: 44,
    end_cap: 96,
    delta_pct: 52,
    est_mah: 4530,
    valid: true,
    temp_avg: 31,
    c_rate: 0.48,
  },
];
// 未采信会话：容量证据散点用灰色空心点展示，并可打开会话详情追溯拒绝原因。
// 不放进 events（历史时间轴仍只展示有效会话条数），但会进入 trends.sessions。
const rejectedSessions = [
  {
    start_ts: now - day * 5 - 3600,
    end_ts: now - day * 5,
    start_cap: 20,
    end_cap: 34,
    delta_pct: 14,
    est_mah: 5120,
    valid: false,
    invalid_reason: 'delta_lt_20',
    temp_avg: 29,
    c_rate: 0.35,
  },
  {
    start_ts: now - day * 4 - 3600,
    end_ts: now - day * 4,
    start_cap: 25,
    end_cap: 70,
    delta_pct: 45,
    est_mah: 4380,
    valid: false,
    invalid_reason: 'temp_out_of_range',
    temp_avg: 44,
    c_rate: 0.6,
  },
];
const allSessions = sessions
  .concat(rejectedSessions)
  .sort((a, b) => Number(a.end_ts) - Number(b.end_ts));

const discharges = [
  {
    ts: now - day * 2 - 7200,
    secs: 5400,
    uah_mah: 2100,
    start_cap: 80,
    end_cap: 58,
    implied_mah: 4560,
  },
  {
    ts: now - day - 7200,
    secs: 6200,
    uah_mah: 2350,
    start_cap: 76,
    end_cap: 51,
    implied_mah: 4480,
  },
];
const restPoints = [
  { ts: now - day * 2, uv: 3_890_000, cap: 55 },
  { ts: now - day, uv: 3_910_000, cap: 52 },
];
const ccct = [
  { ts: now - day * 2, secs: 720, vw_lo: 4_200_000, vw_hi: 4_300_000 },
  { ts: now - day, secs: 780, vw_lo: 4_200_000, vw_hi: 4_300_000 },
];
const ica = [
  { ts: now - day * 2, peak_uv: 4_200_000, peak_h_rel: 1.08 },
  { ts: now - day, peak_uv: 4_210_000, peak_h_rel: 1.12 },
];

const events = [
  { kind: 'charge', ts: sessions[2].end_ts, charge: sessions[2] },
  { kind: 'discharge', ts: discharges[1].ts, discharge: discharges[1] },
  { kind: 'charge', ts: sessions[1].end_ts, charge: sessions[1] },
  { kind: 'discharge', ts: discharges[0].ts, discharge: discharges[0] },
  { kind: 'charge', ts: sessions[0].end_ts, charge: sessions[0] },
];
// 游标分页的第二页：比第一页更早的 5 条事件，用于断言「第 2 页记录」在切页后仍在、
// 以及分页失败/重试恢复；同时把历史页撑高，让滚动位置恢复可被断言。
const olderEvents = [
  {
    kind: 'charge',
    ts: now - day * 8,
    charge: { ...sessions[0], start_ts: now - day * 8 - 5400, end_ts: now - day * 8 },
  },
  {
    kind: 'discharge',
    ts: now - day * 9,
    discharge: { ...discharges[0], ts: now - day * 9 },
  },
  {
    kind: 'charge',
    ts: now - day * 10,
    charge: { ...sessions[1], start_ts: now - day * 10 - 6000, end_ts: now - day * 10 },
  },
  {
    kind: 'discharge',
    ts: now - day * 11,
    discharge: { ...discharges[1], ts: now - day * 11 },
  },
  {
    kind: 'charge',
    ts: now - day * 12,
    charge: { ...sessions[2], start_ts: now - day * 12 - 4000, end_ts: now - day * 12 },
  },
];

const SMOKE_DATA = {
  json: jsonDoc,
  diag:
    'CRecordEvolution diag（已脱敏：无序列号/IMEI/MAC/账号）\n' +
    'module=1.4.0(40) channel=stable root=KernelSU android=16(sdk36) abi=arm64\n' +
    'device=OnePlus PJE110 (aston)\n' +
    'calib=x1000 ma I_node=/sys/class/power_supply/battery/current_now\n' +
    'est=5273mAh samples=12 cycleEq=1.42\n' +
    'events7d=cur_cal=1 counter_scale=2 quality_warn=0 tick_error=0\n',
  events,
  olderEvents,
  summary: {
    days: 30,
    since: now - day * 30,
    until: now,
    sessions: allSessions.length,
    valid_sessions: sessions.length,
    discharges: discharges.length,
    samples: 15432,
    charge_mah: 12345,
    avg_mah: 2345,
    avg_secs: 3900,
    oldest_ts: now - day * 29,
    newest_ts: now,
  },
  trends: {
    estimates: jsonDoc.recent.map((r) => ({ ...r })),
    sessions: allSessions,
    discharge: discharges,
    rest_points: restPoints,
    ccct,
    ica_peaks: ica,
    // 长期档案：跨越 150 天（超出 90 天明细窗口），验证永久保留的档案照常展示。
    archive: [
      { ts: now - day * 150, mah: 4800 },
      { ts: now - day * 120, mah: 4760 },
      { ts: now - day * 90, mah: 4720 },
      { ts: now - day * 60, mah: 4690 },
      { ts: now - day * 30, mah: 4660 },
      { ts: now - day * 3, mah: 4640 },
    ],
  },
  nextBefore: now - day * 7,
};

const HOST_STUB = (data) => `
var D = (window.__crData = ${JSON.stringify(data)});
window.__crCommands = [];
window.__crHistoryFail = false;
function crHistoryDoc(cmd) {
  var type = (/--type\\s+(\\w+)/.exec(cmd) || [])[1] || 'all';
  var before = Number((/--before\\s+(\\d+)/.exec(cmd) || [])[1] || 0);
  var view = (/--view\\s+(\\w+)/.exec(cmd) || [])[1] || '';
  // 第一页返回 D.events，带 before 游标的第二页返回更早的 D.olderEvents。
  if (cmd.indexOf('--current-battery') >= 0) {
    var start = D.json.evidence && D.json.evidence.battery_since;
    var currentTrends = {};
    Object.keys(D.trends).forEach(function (name) {
      currentTrends[name] = D.trends[name].filter(function (row) {
        return (row.start_ts || row.ts) > start;
      });
    });
    if (D.archiveLatest?.ts > start) currentTrends.archive_latest = D.archiveLatest;
    return { battery_since: start, trends: currentTrends };
  }
  var list = before ? D.olderEvents : D.events;
  var events = list.filter(function (ev) { return type === 'all' || ev.kind === type; });
  return {
    events: view === 'trends' ? [] : events,
    has_more: view !== 'trends' && !before,
    next_before: before || view === 'trends' ? undefined : D.nextBefore,
    summary: view === 'page' ? undefined : D.summary,
    trends: view === '' || view === 'trends' ? D.trends : undefined
  };
}
window.ksu = {
  enableEdgeToEdge() {},
  enableInsets() {},
  exec(cmd, opts, cb) {
    window.__crCommands.push(cmd);
    var out = '';
    var errno = 0;
    if (cmd.indexOf('batteryd json') >= 0) out = JSON.stringify(D.json);
    else if (cmd.indexOf('batteryd diag') >= 0) out = D.diag;
    else if (cmd.indexOf('batteryd cells ') >= 0) {
      // 电芯拓扑手动配置：写入后直接改 D.json.device，回读（再跑 json）即可验证。
      var m = /batteryd cells (set|voltage|clear)(?: (physical|voltage|all|1|2))?$/.exec(cmd);
      if (!m) { errno = 1; out = 'bad cells command'; }
      else if (window.__crCellsFail) { errno = 1; out = 'read-only file system'; }
      else if (m[1] === 'clear') {
        var target = m[2] || 'all';
        if (target === 'all' || target === 'physical') {
          D.json.device.cells_physical = D.json.device.cells_physical_auto;
          D.json.device.cells_physical_src = 'unknown';
        }
        if (target === 'all' || target === 'voltage') {
          D.json.device.cells_report = D.json.device.cells_report_auto;
          D.json.device.cells_report_src = 'single_voltage';
        }
        out = 'cleared ' + target;
      } else {
        var v = Number(m[2]);
        if (v !== 1 && v !== 2) { errno = 1; out = 'bad cells value'; }
        else if (m[1] === 'set') {
          D.json.device.cells_physical = v;
          D.json.device.cells_physical_src = 'manual';
          out = 'cells set';
        } else {
          D.json.device.cells_report = v;
          D.json.device.cells_report_src = 'manual';
          out = 'cells voltage';
        }
      }
    }
    else if (cmd.indexOf('batteryd power') >= 0) out = JSON.stringify({ rails: window.__powerRails || [] });
    else if (cmd.indexOf('batteryd export') >= 0) {
      if (window.__crExportLost) return Promise.reject(new Error('result channel closed'));
      out = 'Export saved: export-smoke.db';
    }
    else if (cmd.indexOf('batteryd history') >= 0) {
      // 冒烟可打开 __crHistoryFail 模拟「加载更早」失败，用于错误行与重试断言。
      if (window.__crHistoryFail) { errno = 1; out = 'history failed'; }
      else out = JSON.stringify(crHistoryDoc(cmd));
    }
    else if (cmd.indexOf('batteryd session ') >= 0) {
      var parts = cmd.split(' ');
      var ts = Number(parts[parts.length - 2]);
      var kind = parts[parts.length - 1];
      var event = D.events.concat(D.olderEvents).find(function (ev) { return ev.ts === ts && ev.kind === kind; });
      if (!event || window.__crSessionCase === 'error') { errno = 1; out = 'session missing'; }
      else out = JSON.stringify({
        charge: event.charge,
        discharge: event.discharge,
        screen_summary: window.__crLegacySession ? undefined : {
          start_ts: ts - 60, end_ts: ts,
          runs: [[4, 15], [2, 45]],
          totals: [{}, {}, { secs: 45, energy_uwh: 112192 }, {}, { secs: 15 }]
        },
        samples: window.__crSessionCase === 'empty' ? [] : [
          { ts: ts - 60, current_ua: 1500000, voltage_uv: null, cap: kind === 'charge' ? 70 : 75, temp_c: 0 },
          { ts: ts - 45, current_ua: 1800000, voltage_uv: 4120000, cap: kind === 'charge' ? 71 : 73, temp_c: 28, screen: 'on' },
          { ts: ts - 30, current_ua: 2050000, voltage_uv: 4160000, cap: 72, temp_c: 29, screen: 'on' },
          { ts: ts - 15, current_ua: 2250000, voltage_uv: 4190000, cap: kind === 'charge' ? 73 : 71, temp_c: 30, screen: 'on' },
          { ts: ts, current_ua: 2500000, voltage_uv: 4210000, cap: kind === 'charge' ? 75 : 70, temp_c: 31, screen: 'on' }
        ]
      });
    }
    else if (cmd.indexOf('cat ') === 0) { errno = 1; }
    // 语言偏好写入失败（只读 data 目录等）：用于验证设置页的错误回执。
    else if (cmd.indexOf('data/lang.tmp') >= 0 && window.__crLangFail) { errno = 1; out = 'read-only file system'; }
    function respond() {
      var fn = typeof cb === 'string' ? window[cb] : (typeof opts === 'function' ? opts : cb);
      if (typeof fn === 'function') fn(errno, out, errno ? (out || 'no file') : '');
    }
    var query = cmd.indexOf('batteryd json') >= 0 ? 'json' : cmd.indexOf('batteryd history') >= 0 ? 'history' : '';
    if (query && window.__crHold?.[query]) {
      window.__crRelease[query] = respond;
      return;
    }
    setTimeout(respond, cmd.indexOf('batteryd export') >= 0 ||
      (cmd.indexOf('batteryd power') >= 0 && window.__powerRails) ? 5000 : 15);
  }
};
`;

async function launch() {
  const candidates = [
    process.env.CHROME_PATH,
    'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe',
    'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
    '/opt/google/chrome/chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ].filter(Boolean);
  const executablePath = candidates.find((p) => existsSync(p));
  if (!executablePath) throw new Error('找不到 Chrome/Edge，请设置 CHROME_PATH');
  return chromium.launch({ executablePath, headless: true, args: ['--no-sandbox'] });
}

export { createSmokeServer, HOST_STUB, launch, SMOKE_DATA };
