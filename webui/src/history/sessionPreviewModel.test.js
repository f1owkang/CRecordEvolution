import { describe, expect, it } from 'vitest';
import { parseJsonResult } from '../core.js';
import stdout from './fixtures/session-current.json?raw';
import {
  seriesValue,
  sessionChartRows,
  sessionDetailSeries,
  sessionScreenDomain,
  sessionTrackChart,
  sessionTrackTicks,
  trackCursorPct,
} from './sessionDetailModel.js';
import { sessionPreviewCharts } from './sessionPreviewModel.js';
import { createSessionReader } from './sessionReader.js';

const first = { ts: 100, current_ua: -2_000_000, voltage_uv: 4_000_000, cap: 80, temp_c: -5 };
const last = { ts: 140, current_ua: -1_000_000, voltage_uv: 3_800_000, cap: 75, temp_c: 25 };

function previews(samples, domain) {
  return Object.fromEntries(
    sessionPreviewCharts(samples, domain).map(({ field, svg }) => [field, svg])
  );
}

function strokeMoves(svg) {
  const path = svg.match(/<path d="([^"]+)" fill="none"/)?.[1] ?? '';
  return [...path.matchAll(/M([\d.]+),/g)].map((move) => Number(move[1]));
}

it('draws the Go session fixture in preview and detail, including zero and disconnected fills', async () => {
  const read = createSessionReader((_cmd, shape) => parseJsonResult({ errno: 0, stdout }, shape));
  const { doc, err } = await read({ kind: 'charge', ts: 1_800_000_205 });
  expect(err).toBeNull();
  const { samples, screen_summary } = doc;
  const domain = sessionScreenDomain(screen_summary);
  const preview = previews(samples, domain);
  const rows = sessionChartRows(samples);
  const detail = sessionDetailSeries(rows);
  for (const field of ['current_ua', 'power_w']) {
    const config = detail.find((item) => item.field === field);
    expect(config.points.map(({ x }) => x - domain.min)).toEqual([0, 15, 60, 75, 175, 190, 205]);
    expect(config.points[1].y).toBe(0);
    expect(config.points.at(-1).y).toBe(0);
    expect(strokeMoves(preview[field])).toEqual([9, 56.4, 147.3]);
    const svg = sessionTrackChart(rows, config, 1, domain);
    expect(strokeMoves(svg)).toEqual([30, 188, 491]);
    // 轨道不画面积与独立游标：十字线由外层按同一横轴映射画一次。
    expect(svg).not.toContain('chart-area');
    expect(svg).not.toContain('ts-cursor');
    expect(svg.match(/class="ts-grid"/g)).toHaveLength(3);
    expect(svg).toContain('class="ts-dot"');
    expect(svg).toContain('class="pt" data-i="6"');
    expect(svg).not.toContain('class="pt" data-i="7"');
  }
  expect(strokeMoves(preview.voltage_uv)).toEqual([9, 147.3]);
  expect(strokeMoves(preview.cap)).toEqual([9, 147.3]);
});

describe('trackCursorPct 十字线位置', () => {
  it('与图表横轴映射一致：5% 留白 + 90% 量程', () => {
    const domain = { min: 1000, max: 5000 };
    expect(trackCursorPct(1000, domain)).toBeCloseTo(5, 5);
    expect(trackCursorPct(3000, domain)).toBeCloseTo(50, 5);
    expect(trackCursorPct(5000, domain)).toBeCloseTo(95, 5);
  });

  it('越界夹到两端，量程退化或缺失时居中', () => {
    expect(trackCursorPct(0, { min: 1000, max: 5000 })).toBeCloseTo(5, 5);
    expect(trackCursorPct(9000, { min: 1000, max: 5000 })).toBeCloseTo(95, 5);
    expect(trackCursorPct(1000, { min: 1000, max: 1000 })).toBe(50);
    expect(trackCursorPct(1000, null)).toBe(50);
  });
});

describe('sessionTrackTicks 轨道刻度', () => {
  const rows = sessionChartRows([
    { ts: 100, current_ua: -2_000_000, voltage_uv: 4_000_000, cap: 80, temp_c: 25 },
    { ts: 140, current_ua: -1_000_000, voltage_uv: 3_800_000, cap: 60, temp_c: 35 },
  ]);
  const series = sessionDetailSeries(rows);

  it('给出三档刻度的显示文本与网格线位置', () => {
    const ticks = sessionTrackTicks(
      rows,
      series.find((item) => item.field === 'temp_c')
    );
    expect(ticks.map((tick) => tick.text)).toEqual(['35', '30', '25']);
    expect(ticks.map((tick) => Math.round(tick.top))).toEqual([5, 50, 95]);
  });

  it('量程退化时只有一档，没有有效点时不产生刻度', () => {
    const flat = sessionChartRows([
      { ts: 100, current_ua: 0, voltage_uv: 4_000_000, cap: 80, temp_c: 25 },
      { ts: 140, current_ua: 0, voltage_uv: 4_000_000, cap: 80, temp_c: 25 },
    ]);
    const flatSeries = sessionDetailSeries(flat);
    expect(
      sessionTrackTicks(
        flat,
        flatSeries.find((item) => item.field === 'temp_c')
      )
    ).toHaveLength(1);
    expect(sessionTrackTicks([], series[0])).toEqual([]);
  });

  it('窄量程按需提高精度，不再把三档都显示成同一个值', () => {
    const voltage = sessionChartRows([
      { ts: 100, current_ua: 0, voltage_uv: 4_000_000, cap: 80, temp_c: 25 },
      { ts: 140, current_ua: 0, voltage_uv: 4_002_000, cap: 80, temp_c: 25 },
    ]);
    const config = sessionDetailSeries(voltage).find((item) => item.field === 'voltage_uv');
    const ticks = sessionTrackTicks(voltage, config);
    expect(ticks.map((tick) => tick.text)).toEqual(['4.002', '4.001', '4.000']);
    expect(ticks.map((tick) => Math.round(tick.top))).toEqual([5, 50, 95]);
    const svg = sessionTrackChart(voltage, config, 0, { min: 100, max: 140 });
    const gridY = [...svg.matchAll(/class="ts-grid" x1="0" y1="([\d.]+)"/g)].map((match) =>
      Number(match[1])
    );
    expect(gridY).toEqual(ticks.map((tick) => Number(((tick.top / 100) * 120).toFixed(1))));
    expect(gridY).toEqual([6, 60, 114]);
  });

  it('选中读数复用当前轨道刻度的精度', () => {
    const voltage = sessionChartRows([
      { ts: 100, current_ua: 0, voltage_uv: 4_000_000, cap: 80, temp_c: 25 },
      { ts: 140, current_ua: 0, voltage_uv: 4_002_000, cap: 80, temp_c: 25 },
    ]);
    const config = sessionDetailSeries(voltage).find((item) => item.field === 'voltage_uv');
    const ticks = sessionTrackTicks(voltage, config);
    expect(ticks.map((tick) => tick.digits)).toEqual([3, 3, 3]);
    expect(seriesValue(config.points[1], config, () => '', ticks[0].digits)).toBe('4.002 V');
    expect(seriesValue(config.points[1], config, () => '')).toBe('4.00 V');
  });

  it('首尾可分辨而中档撞值时减少刻度，保持原精度与网格对齐', () => {
    const voltage = sessionChartRows([
      { ts: 100, current_ua: 0, voltage_uv: 4_004_000, cap: 80, temp_c: 25 },
      { ts: 140, current_ua: 0, voltage_uv: 4_006_000, cap: 80, temp_c: 25 },
    ]);
    const config = sessionDetailSeries(voltage).find((item) => item.field === 'voltage_uv');
    const ticks = sessionTrackTicks(voltage, config);
    expect(ticks.map((tick) => tick.text)).toEqual(['4.01', '4.00']);
    expect(ticks.map((tick) => Math.round(tick.top))).toEqual([5, 95]);
    const svg = sessionTrackChart(voltage, config, 0, { min: 100, max: 140 });
    expect(svg.match(/class="ts-grid"/g)).toHaveLength(2);
    expect(svg).toContain('y1="6.0"');
    expect(svg).toContain('y1="114.0"');
  });

  it('精度有上限，极窄量程退化为单档而不继续加宽刻度列', () => {
    const voltage = sessionChartRows([
      { ts: 100, current_ua: 0, voltage_uv: 4_000_000, cap: 80, temp_c: 25 },
      { ts: 140, current_ua: 0, voltage_uv: 4_000_001, cap: 80, temp_c: 25 },
    ]);
    const config = sessionDetailSeries(voltage).find((item) => item.field === 'voltage_uv');
    const ticks = sessionTrackTicks(voltage, config);
    expect(ticks.map((tick) => tick.text)).toEqual(['4.0000']);
    expect(ticks[0].top).toBeCloseTo(5, 5);
    const svg = sessionTrackChart(voltage, config, 0, { min: 100, max: 140 });
    expect(svg.match(/class="ts-grid"/g)).toHaveLength(1);
    expect(svg).toContain('y1="6.0"');
  });
});

describe('session preview', () => {
  it('draws all five series in time order with their detail chart colors', () => {
    const charts = sessionPreviewCharts([last, first]);
    expect(charts).toEqual(sessionPreviewCharts([first, last]));
    expect(charts.map(({ field }) => field)).toEqual([
      'power_w',
      'current_ua',
      'voltage_uv',
      'temp_c',
      'cap',
    ]);
    expect(charts.map(({ svg }) => svg.match(/stroke:var\(--data-(\w+)\)/)?.[1])).toEqual([
      'power',
      'current',
      'voltage',
      'temp',
      'soc',
    ]);
    for (const { svg } of charts) {
      expect(svg).toContain('aria-hidden="true"');
      expect(svg).not.toMatch(/<line|<circle|chart-area/);
    }
  });

  it('keeps the full time range for a series with only one valid observation', () => {
    const charts = previews([first, { ...last, voltage_uv: 0, temp_c: 0 }], { min: 80, max: 160 });
    for (const key of ['power_w', 'voltage_uv', 'temp_c']) {
      expect(charts[key]).toContain('<circle cx="49.5"');
      expect(charts[key]).not.toContain('<path');
    }
    expect(charts.current_ua).toContain('<path');
    expect(charts.cap).toContain('<path');
  });

  it('keeps zero power and zero charge as real samples', () => {
    const charts = previews([first, { ...last, current_ua: 0, cap: 0 }]);
    expect(charts.power_w).toContain('<path');
    expect(charts.cap).toContain('<path');
  });

  it('leaves invalid measures blank without removing valid series', () => {
    const charts = previews([
      null,
      { ...first, ts: 0 },
      { ...first, ts: '100' },
      { ts: 120, cap: 75 },
    ]);
    expect(charts).toMatchObject({ power_w: '', current_ua: '', voltage_uv: '', temp_c: '' });
    expect(charts.cap).toContain('<circle');
    expect(sessionPreviewCharts([]).every(({ svg }) => !svg)).toBe(true);
  });
});
