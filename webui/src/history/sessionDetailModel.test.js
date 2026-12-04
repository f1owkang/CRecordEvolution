import { describe, expect, it } from 'vitest';
import {
  sessionScreenDomain,
  sessionScreenSegments,
  sessionScreenTotals,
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
