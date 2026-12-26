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

function sessionTimeRatio(ts, domain) {
  if (!domain || !(domain.max > domain.min)) return 0;
  return sessionTimeValue(ts, domain) / (domain.max - domain.min);
}

function sessionTimeValue(ts, domain) {
  const min = Number(domain?.min);
  const max = Number(domain?.max);
  if (!Number.isFinite(min) || !Number.isFinite(max) || max <= min) return 0;
  if (!Number.isFinite(ts)) return 0;
  return Math.min(max - min, Math.max(0, ts - min));
}

function nearestSampleIndex(samples, timestamp) {
  if (!Array.isArray(samples) || !samples.length) return -1;
  const target = Number(timestamp);
  if (!Number.isFinite(target)) return -1;
  let nearest = -1;
  let distance = Infinity;
  for (let index = 0; index < samples.length; index++) {
    const ts = Number(samples[index]?.ts);
    if (!Number.isFinite(ts)) continue;
    const gap = Math.abs(ts - target);
    if (gap < distance) {
      nearest = index;
      distance = gap;
    }
  }
  return nearest;
}

function stepTrackPoint(points, timestamp, direction) {
  if (!Array.isArray(points) || !points.length) return -1;
  const target = Number(timestamp);
  if (!Number.isFinite(target) || !Number.isFinite(direction) || direction === 0) return -1;
  if (direction > 0) return points.findIndex((point) => Number(point?.x) > target);
  for (let i = points.length - 1; i >= 0; i--) {
    if (Number(points[i]?.x) < target) return i;
  }
  return -1;
}

// 多轨图的轨道画布：与趋势大图同一 viewBox 宽度，轨道更矮，五条轨道叠在一张卡里
// 仍能一屏看到三条以上。
const TRACK_VIEW_W = 600;
const TRACK_VIEW_H = 120;

// 固定小数位在窄量程会把三档都舍入成同一个文本：此时先省掉重复的中档；
// 首尾仍相同才逐档增加小数位，最多增加两档，避免把窄屏的刻度列撑宽。
const TRACK_TICK_EXTRA_DIGITS = 2;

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
  const spec = sessionTrackTickSpec(values, config);
  return spec.values.map((value) => ({
    value: value,
    digits: spec.digits,
    text: trackTickText(value, config, spec.digits),
    top: (1 - (0.05 + (max > min ? (value - min) / (max - min) : 0.5) * 0.9)) * 100,
  }));
}

function sessionTrackTickSpec(values, config) {
  const maxDigits = config.digits + TRACK_TICK_EXTRA_DIGITS;
  for (let digits = config.digits; digits <= maxDigits; digits++) {
    const texts = values.map((value) => trackTickText(value, config, digits));
    if (new Set(texts).size === values.length) return { values, digits };
    if (texts[0] !== texts[2]) return { values: [values[0], values[2]], digits };
  }
  return { values: [values[0]], digits: maxDigits };
}

function trackTickText(value, config, digits) {
  const scaled = value / config.divisor;
  return digits === 0 ? fmtInt(scaled) : fmtFix(scaled, digits);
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
  const p = sessionTimeRatio(ts, domain);
  return (0.05 + p * 0.9) * 100;
}

// 序列读数统一走这里：SOC 用整数，电流/电压/功率保留各自小数位。
// unitKey 的单位随语言（如温度 °C/℃），其余单位是国际符号。
function seriesValue(point, config, t, digits = config.digits) {
  if (!point) return '—';
  const value = point.y / config.divisor;
  const unit = config.unitKey ? ' ' + t(config.unitKey) : config.unit;
  return (digits === 0 ? fmtInt(value) : fmtFix(value, digits)) + unit;
}

function fmtSessionClock(ts) {
  const date = new Date(Number(ts) * 1000);
  if (!Number.isFinite(date.getTime())) return '--';
  return [date.getHours(), date.getMinutes(), date.getSeconds()]
    .map((part) => String(part).padStart(2, '0'))
    .join(':');
}

function fmtScreenDuration(seconds, t) {
  if (seconds < 60) return t('sd_screen_secs', { n: seconds });
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return t('sd_dur_min', { n: minutes });
  return t('sd_dur_hm', { h: Math.floor(minutes / 60), m: minutes % 60 });
}

export {
  fmtScreenDuration,
  fmtSessionClock,
  nearestSampleIndex,
  seriesValue,
  SESSION_SERIES,
  sessionChartRows,
  sessionDetailSeries,
  sessionTimeRatio,
  sessionTimeValue,
  sessionTrackChart,
  sessionTrackTicks,
  stepTrackPoint,
  trackCursorPct,
  sessionScreenDomain,
  sessionScreenSegments,
  sessionScreenTotals,
};
