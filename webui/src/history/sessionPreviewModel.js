import { svgTsLine } from '../charts.js';
import { SESSION_SERIES, sessionChartRows } from './sessionDetailModel.js';

// compact：20px 高的迷你简图，不画纵轴刻度（放不下 12px 的轴标签），读数由
// 展开后的会话详情承担。
function sessionPreviewCharts(samples, domain) {
  const rows = sessionChartRows(samples);
  const timeDomain = domain || { min: rows[0]?.ts, max: rows[rows.length - 1]?.ts };
  return SESSION_SERIES.map(({ field, label, previewLabel, color }) => ({
    field,
    label: previewLabel || label,
    svg: svgTsLine(rows, 180, 20, color, field, null, null, timeDomain, true, true),
  }));
}

export { sessionPreviewCharts };
