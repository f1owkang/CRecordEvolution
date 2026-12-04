import { svgTsLine } from '../charts.js';
import { SESSION_SERIES, samplePowerW } from './sessionDetailModel.js';

function sessionPreviewCharts(samples, domain) {
  const rows = [];
  let min = Infinity;
  let max = -Infinity;
  for (const sample of samples) {
    if (!Number.isSafeInteger(sample?.ts) || sample.ts <= 0) continue;
    const { ts, current_ua, voltage_uv, cap, temp_c } = sample;
    min = Math.min(min, ts);
    max = Math.max(max, ts);
    rows.push({
      ts,
      power_w: samplePowerW(sample),
      current_ua: Number.isFinite(current_ua) ? current_ua : null,
      voltage_uv: Number.isFinite(voltage_uv) && voltage_uv > 0 ? voltage_uv : null,
      temp_c: Number.isFinite(temp_c) && temp_c !== 0 ? temp_c : null,
      cap: Number.isFinite(cap) && cap >= 0 && cap <= 100 ? cap : null,
    });
  }
  return SESSION_SERIES.map(({ field, label, previewLabel, color }) => ({
    field,
    label: previewLabel || label,
    svg: svgTsLine(rows, 180, 20, color, field, null, null, domain || { min, max }, true),
  }));
}

export { sessionPreviewCharts };
