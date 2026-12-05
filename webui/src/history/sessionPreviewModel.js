import { svgTsLine } from '../charts.js';
import { SESSION_SERIES, sessionChartRows } from './sessionDetailModel.js';

function sessionPreviewCharts(samples, domain) {
  const rows = sessionChartRows(samples);
  const timeDomain = domain || { min: rows[0]?.ts, max: rows[rows.length - 1]?.ts };
  return SESSION_SERIES.map(({ field, label, previewLabel, color }) => ({
    field,
    label: previewLabel || label,
    svg: svgTsLine(rows, 180, 20, color, field, null, null, timeDomain, true),
  }));
}

export { sessionPreviewCharts };
