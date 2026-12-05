import { describe, expect, it } from 'vitest';
import { parseJsonResult } from '../core.js';
import stdout from './fixtures/session-current.json?raw';
import {
  sessionChartRows,
  sessionDetailChart,
  sessionDetailSeries,
  sessionScreenDomain,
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
    const svg = sessionDetailChart(rows, config, 1, domain);
    expect(strokeMoves(svg)).toEqual([30, 188, 491]);
    const fills = [...svg.matchAll(/class="chart-area" d="([^"]+)"/g)].map((match) => match[1]);
    expect(fills).toMatchObject([
      expect.stringMatching(/^M30\.0,[^M]+L69\.5,149\.5L30\.0,149\.5Z$/),
      expect.stringMatching(/^M188\.0,[^M]+L227\.6,149\.5L188\.0,149\.5Z$/),
      expect.stringMatching(/^M491\.0,[^M]+L570\.0,149\.5L491\.0,149\.5Z$/),
    ]);
    expect(svg).toContain('class="ts-cursor" x1="69.5"');
    expect(svg).toContain('class="pt" data-i="6"');
    expect(svg).not.toContain('class="pt" data-i="7"');
  }
  expect(strokeMoves(preview.voltage_uv)).toEqual([9, 147.3]);
  expect(strokeMoves(preview.cap)).toEqual([9, 147.3]);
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
