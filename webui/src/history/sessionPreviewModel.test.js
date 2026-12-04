import { describe, expect, it } from 'vitest';
import { sessionPreviewCharts } from './sessionPreviewModel.js';

const first = { ts: 100, current_ua: -2_000_000, voltage_uv: 4_000_000, cap: 80, temp_c: -5 };
const last = { ts: 140, current_ua: -1_000_000, voltage_uv: 3_800_000, cap: 75, temp_c: 25 };

function previews(samples, domain) {
  return Object.fromEntries(
    sessionPreviewCharts(samples, domain).map(({ field, svg }) => [field, svg])
  );
}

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
