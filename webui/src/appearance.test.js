import { describe, expect, it } from 'vitest';
import { accentSeed, normalizeAccentColor, resolveAccent } from './appearance.js';
import { contrastRatio } from './contrast.js';

describe('强调色偏好', () => {
  it('只接受标准六位十六进制颜色和已知预设', () => {
    expect(normalizeAccentColor('#Ab38Cd')).toBe('#ab38cd');
    for (const invalid of ['#abcd', '#abcdef\n', 'red', '#12345g', null]) {
      expect(normalizeAccentColor(invalid)).toBeNull();
    }
    expect(accentSeed({ mode: 'default' })).toBeNull();
    expect(accentSeed({ mode: 'toString' })).toBeNull();
    expect(accentSeed({ mode: 'custom', color: '#00ff00' })).toBe('#00ff00');
  });

  it.each([
    ['light', '#ffffff', ['#f6f8fa', '#ffffff', '#eef2f7']],
    ['dark', '#000000', ['#0b0e14', '#151a23', '#1b2230']],
    ['dark', '#070709', ['#000000', '#0b0b0d', '#141416']],
  ])('在 %s 模式调整低对比色，并给实色按钮配文字', (scheme, seed, backgrounds) => {
    const { color, foreground } = resolveAccent(seed, scheme, backgrounds);
    expect(color).not.toBe(seed);
    for (const background of backgrounds) {
      expect(contrastRatio(color, background)).toBeGreaterThanOrEqual(4.5);
    }
    expect(contrastRatio(color, foreground)).toBeGreaterThanOrEqual(4.5);
  });
});
