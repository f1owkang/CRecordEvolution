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
    unit: ' °C',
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

export {
  SESSION_SERIES,
  samplePowerW,
  sessionScreenDomain,
  sessionScreenSegments,
  sessionScreenTotals,
};
