import { describe, expect, it } from 'vitest';
import { nearestIndex } from './chartScrub.js';

describe('nearestIndex 拖动选点', () => {
  const centers = [10, 40, 70, 100];

  it('返回离指针最近的命中下标', () => {
    expect(nearestIndex(0, centers)).toBe(0);
    expect(nearestIndex(12, centers)).toBe(0);
    expect(nearestIndex(28, centers)).toBe(1);
    expect(nearestIndex(58, centers)).toBe(2);
    expect(nearestIndex(200, centers)).toBe(3);
  });

  it('正好落在两点中间时取靠前的一个（稳定、不抖动）', () => {
    expect(nearestIndex(25, centers)).toBe(0);
    expect(nearestIndex(25, [10, 40])).toBe(0);
  });

  it('空列表/非法输入返回 -1', () => {
    expect(nearestIndex(10, [])).toBe(-1);
    expect(nearestIndex(NaN, centers)).toBe(-1);
    expect(nearestIndex(10, null)).toBe(-1);
  });

  it('单个点始终返回 0', () => {
    expect(nearestIndex(0, [50])).toBe(0);
    expect(nearestIndex(999, [50])).toBe(0);
  });
});
