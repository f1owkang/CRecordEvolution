import { ascByTs, pickPairs, svgTrack } from '../charts.js';
import { fmtFix, fmtInt } from '../core.js';

const SESSION_SERIES = [
  {
    field: 'power_w',
    label: 'sd_power',
    previewLabel: 'hist_preview_power',
    color: 'var(--data-power)',
    divisor: 1,
    unit: ' W',
    digits: 1,
    note: 'sd_power_basis',
  },
  {
    field: 'current_ua',
    label: 'sd_current',
    color: 'var(--data-current)',
    ref: 0,
    divisor: 1e6,
    unit: ' A',
    digits: 2,
  },
  {
    field: 'voltage_uv',
    label: 'sd_voltage',
    color: 'var(--data-voltage)',
    divisor: 1e6,
    unit: ' V',
    digits: 2,
  },
  {
    field: 'temp_c',
    label: 'sd_temp',
    color: 'var(--data-temp)',
    divisor: 1,
    // 温度单位随语言：英文 °C、中文 ℃（与 fmtTemp 同一约定）。
    unitKey: 'unit_celsius',
    digits: 0,
  },
  { field: 'cap', label: 'sd_soc', color: 'var(--data-soc)', divisor: 1, unit: '%', digits: 0 },
];

// 与 sessioncmd 的屏幕状态枚举一致（未知、息屏、亮屏、AOD、未覆盖）。
const SCREEN_STATES = ['unknown', 'off', 'on', 'doze', 'uncovered'];

function sessionScreenDomain(summary) {
  const min = summary?.start_ts;
  const max = summary?.end_ts;
  if (!Number.isSafeInteger(min) || !Number.isSafeInteger(max) || max <= min) return null;
  return { min, max };
}

// 条带和曲线共用时间窗。时长及能量仍使用后端的完整会话汇总。
function sessionScreenSegments(summary, domain) {
  if (!domain || domain.max <= domain.min || !Array.isArray(summary?.runs)) return [];
  const segments = [];
  let start = summary.start_ts;
  for (const [code, secs] of summary.runs) {
    const end = start + secs;
    const overlap = Math.min(end, domain.max) - Math.max(start, domain.min);
    if (overlap > 0) {
      segments.push({
        state: SCREEN_STATES[code] || 'unknown',
        width: (overlap / (domain.max - domain.min)) * 100,
      });
    }
    if (end >= domain.max) break;
    start = end;
  }
  return segments;
}

function sessionScreenTotals(summary) {
  if (!Array.isArray(summary?.totals)) return [];
  const totals = [];
  for (const code of [2, 1, 3, 0, 4]) {
    const total = summary.totals[code];
    if (total?.secs > 0) {
      totals.push({
        state: SCREEN_STATES[code],
        secs: total.secs,
        energyUWh: total.energy_uwh || 0,
      });
    }
  }
  return totals;
}

// 历史采样保存电流幅值；只用同一采样的有效电压与电流换算功率。
function samplePowerW({ current_ua, voltage_uv }) {
  if (!Number.isFinite(current_ua) || !Number.isFinite(voltage_uv) || voltage_uv <= 0) return null;
  return Math.abs(current_ua) * (voltage_uv / 1e12);
}

// 预览、详情与读数都使用相同的缺值口径，并保留缺值行的时间位置。
function sessionChartRows(samples) {
  const valid = (Array.isArray(samples) ? samples : []).filter(
    (sample) => Number.isSafeInteger(sample?.ts) && sample.ts > 0
  );
  return ascByTs(valid).map((sample) => {
    const { current_ua, voltage_uv, cap, temp_c } = sample;
    return {
      ...sample,
      power_w: samplePowerW(sample),
      current_ua: Number.isFinite(current_ua) ? current_ua : null,
      voltage_uv: Number.isFinite(voltage_uv) && voltage_uv > 0 ? voltage_uv : null,
      temp_c: Number.isFinite(temp_c) && temp_c !== 0 ? temp_c : null,
      cap: Number.isFinite(cap) && cap >= 0 && cap <= 100 ? cap : null,
    };
  });
}

function sessionDetailSeries(rows) {
  return SESSION_SERIES.map((config) => ({
    ...config,
    points: pickPairs(rows, 'ts', config.field),
  }));
}

// 多轨图的轨道画布：与趋势大图同一 viewBox 宽度，轨道更矮，五条轨道叠在一张卡里
// 仍能一屏看到三条以上。
const TRACK_VIEW_W = 600;
const TRACK_VIEW_H = 120;

// 轨道刻度：量程与 svgTrack 的网格线一致（含参考值），同时给出显示文本与纵向位置
// （百分比，与网格线对齐）。图内不写文字，刻度由轨道左侧刻度列渲染，十字线不会压住它。
function sessionTrackTicks(rows, config) {
  const points = pickPairs(rows, 'ts', config.field);
  if (!points.length) return [];
  const ys = points.map((point) => point.y);
  if (typeof config.ref === 'number' && isFinite(config.ref)) ys.push(config.ref);
  const min = Math.min(...ys);
  const max = Math.max(...ys);
  const values = max > min ? [max, (min + max) / 2, min] : [max];
  return values.map((value) => ({
    value: value,
    text: trackTickText(value, config),
    top: (1 - (0.05 + (max > min ? (value - min) / (max - min) : 0.5) * 0.9)) * 100,
  }));
}

function trackTickText(value, config) {
  const scaled = value / config.divisor;
  return config.digits === 0 ? fmtInt(scaled) : fmtFix(scaled, config.digits);
}

function sessionTrackChart(rows, config, selected, domain) {
  return svgTrack(
    rows,
    TRACK_VIEW_W,
    TRACK_VIEW_H,
    config.color,
    config.field,
    config.ref,
    selected,
    domain,
    sessionTrackTicks(rows, config).map((tick) => tick.value)
  );
}

// 多轨图共用游标的横向位置（百分比）：与 charts.js 的 spanPad(normPt) 同一映射，
// 各轨道横轴一致，外层只需画一条线。
function trackCursorPct(ts, domain) {
  if (!domain || !(domain.max > domain.min)) return 50;
  const p = Math.min(1, Math.max(0, (Number(ts) - domain.min) / (domain.max - domain.min)));
  return (0.05 + p * 0.9) * 100;
}

// 序列读数统一走这里：SOC 用整数，电流/电压/功率保留各自小数位。
// unitKey 的单位随语言（如温度 °C/℃），其余单位是国际符号。
function seriesValue(point, config, t) {
  if (!point) return '—';
  const value = point.y / config.divisor;
  const unit = config.unitKey ? ' ' + t(config.unitKey) : config.unit;
  return (config.digits === 0 ? fmtInt(value) : fmtFix(value, config.digits)) + unit;
}

function fmtScreenDuration(seconds, t) {
  if (seconds < 60) return t('sd_screen_secs', { n: seconds });
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return t('sd_dur_min', { n: minutes });
  return t('sd_dur_hm', { h: Math.floor(minutes / 60), m: minutes % 60 });
}

export {
  fmtScreenDuration,
  seriesValue,
  SESSION_SERIES,
  sessionChartRows,
  sessionDetailSeries,
  sessionTrackChart,
  sessionTrackTicks,
  trackCursorPct,
  sessionScreenDomain,
  sessionScreenSegments,
  sessionScreenTotals,
};
