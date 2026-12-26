import { describe, expect, it } from 'vitest';
import {
  fmtSessionClock,
  nearestSampleIndex,
  sessionScreenDomain,
  sessionScreenSegments,
  sessionScreenTotals,
  sessionTimeRatio,
  sessionTimeValue,
  stepTrackPoint,
} from './sessionDetailModel.js';

const summary = {
  start_ts: 1000,
  end_ts: 4840,
  runs: [
    [0, 60],
    [2, 60],
    [4, 3600],
    [1, 60],
    [3, 60],
  ],
  totals: [
    { secs: 60 },
    { secs: 60, energy_uwh: 0 },
    { secs: 60, energy_uwh: 133333 },
    { secs: 60, energy_uwh: 90000 },
    { secs: 3600 },
  ],
};

describe('session screen summary', () => {
  it('keeps uncovered and unknown distinct and clips the strip to the chart time domain', () => {
    expect(sessionScreenDomain(summary)).toEqual({ min: 1000, max: 4840 });
    expect(sessionScreenSegments(summary, { min: 1090, max: 1210 })).toEqual([
      { state: 'on', width: 25 },
      { state: 'uncovered', width: 75 },
    ]);
    expect(sessionScreenSegments(summary, { min: 2000, max: 3000 })).toEqual([
      { state: 'uncovered', width: 100 },
    ]);
    expect(sessionScreenSegments(summary, { min: 1000, max: 1060 })).toEqual([
      { state: 'unknown', width: 100 },
    ]);
    expect(sessionScreenTotals(summary)).toEqual([
      { state: 'on', secs: 60, energyUWh: 133333 },
      { state: 'off', secs: 60, energyUWh: 0 },
      { state: 'doze', secs: 60, energyUWh: 90000 },
      { state: 'unknown', secs: 60, energyUWh: 0 },
      { state: 'uncovered', secs: 3600, energyUWh: 0 },
    ]);
  });

  it('accepts legacy JSON without deriving coverage or energy from chart points', () => {
    expect(sessionScreenDomain(undefined)).toBeNull();
    expect(sessionScreenSegments(undefined, { min: 1, max: 2 })).toEqual([]);
    expect(sessionScreenTotals(undefined)).toEqual([]);
  });
});

describe('session time slider', () => {
  const samples = [{ ts: 1000 }, { ts: 1001 }, { ts: 1059 }, { ts: 1100 }];
  const domain = { min: 940, max: 1160 };
  const duration = domain.max - domain.min;

  it('keeps leading and trailing gaps in the time ratio and seconds value', () => {
    expect(sessionTimeRatio(1000, domain)).toBeCloseTo(60 / 220, 10);
    expect(sessionTimeRatio(1100, domain)).toBeCloseTo(160 / 220, 10);
    expect(sessionTimeValue(1000, domain)).toBe(60);
    expect(sessionTimeValue(1100, domain)).toBe(160);
    expect(sessionTimeValue(500, domain)).toBe(0);
    expect(sessionTimeValue(2000, domain)).toBe(duration);
    expect(sessionTimeValue(1000, { min: 1000, max: 1000 })).toBe(0);
    expect(sessionTimeValue(1000, null)).toBe(0);
    expect(sessionTimeRatio(1000, null)).toBe(0);
  });

  it('snaps a dragged time to the closest sample across a sparse gap', () => {
    expect(nearestSampleIndex(samples, 1000.33)).toBe(0);
    expect(nearestSampleIndex(samples, 1001.33)).toBe(1);
    expect(nearestSampleIndex(samples, 1029.9)).toBe(1);
    expect(nearestSampleIndex(samples, 1030.1)).toBe(2);
    expect(nearestSampleIndex(samples, 1079.4)).toBe(2);
    expect(nearestSampleIndex(samples, 1080.1)).toBe(3);
    expect(nearestSampleIndex(samples, 500)).toBe(0);
    expect(nearestSampleIndex(samples, 1500)).toBe(3);
  });

  it('returns the snapped sample seconds when the drag lands on the selected sample', () => {
    const target = nearestSampleIndex(samples, domain.min + 59);
    const snapped = sessionTimeValue(samples[target].ts, domain);
    expect(target).toBe(0);
    expect(snapped).toBe(60);
    expect(sessionTimeValue(samples[target].ts, domain)).toBe(snapped);
  });

  it('handles a single sample, invalid input and an empty sample list', () => {
    expect(nearestSampleIndex([{ ts: 1000 }], 900)).toBe(0);
    expect(nearestSampleIndex(samples, 'invalid')).toBe(-1);
    expect(nearestSampleIndex([], 1000)).toBe(-1);
    expect(sessionTimeValue(1000, { min: 940, max: 1160 })).toBe(60);
  });
});

describe('stepTrackPoint missing-value navigation', () => {
  const points = [{ x: 1000 }, { x: 1015 }, { x: 1080 }, { x: 1100 }];

  it('finds the nearest valid point before or after the current sample time', () => {
    expect(stepTrackPoint(points, 1050, -1)).toBe(1);
    expect(stepTrackPoint(points, 1050, 1)).toBe(2);
    expect(stepTrackPoint(points, 1000, 1)).toBe(1);
    expect(stepTrackPoint(points, 1100, -1)).toBe(2);
    expect(stepTrackPoint(points, 1001, -1)).toBe(0);
    expect(stepTrackPoint(points, 1099, 1)).toBe(3);
  });

  it('keeps the current sample when there is no valid point in that direction', () => {
    expect(stepTrackPoint(points, 1000, -1)).toBe(-1);
    expect(stepTrackPoint(points, 1100, 1)).toBe(-1);
    expect(stepTrackPoint(points, 1050, 0)).toBe(-1);
    expect(stepTrackPoint([], 1050, 1)).toBe(-1);
  });
});

describe('fmtSessionClock', () => {
  it('formats short hours, minutes and seconds across midnight', () => {
    const before = new Date(2026, 11, 25, 9, 5, 7).getTime() / 1000;
    const after = new Date(2026, 11, 26, 0, 0, 1).getTime() / 1000;
    expect(fmtSessionClock(before)).toBe('09:05:07');
    expect(fmtSessionClock(after)).toBe('00:00:01');
    expect(fmtSessionClock('invalid')).toBe('--');
  });
});
