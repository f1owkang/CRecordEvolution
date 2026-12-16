import { expect, it } from 'vitest';
import { normalizeStyle } from './stylePref.js';
import { appearanceItems } from './ui/settingsModel.js';
import { translate } from './i18n.js';

it('缺少风格偏好或值未知时使用 Material 3', () => {
  for (const value of [null, undefined, '', 'hyperos4', 'md3']) {
    expect(normalizeStyle(value)).toBe('md3');
  }
  expect(normalizeStyle('hyperos')).toBe('hyperos');
});

it.each(['zh', 'en'])('风格与配色独立，加载异常保留设置及本地化提示（%s）', (lang) => {
  const t = (key) => translate(lang, key);
  const prefs = {
    themeMode: 'dark',
    amoled: true,
    accent: { mode: 'blue', color: '#3b82f6' },
    fontMode: 'system',
    style: 'hyperos',
    styleError: true,
  };
  const items = appearanceItems(prefs, t, lang);
  const style = items.find((item) => item.id === 'style_seg');
  expect(style.title).toBe(lang === 'zh' ? '界面风格' : 'Interface style');
  expect(style.value).toBe('hyperos');
  expect(style.options.map((option) => option.value)).toEqual(['md3', 'hyperos']);
  expect(style.desc).toContain(lang === 'zh' ? '更新模块' : 'update the module');
  expect(items.find((item) => item.id === 'theme_seg').value).toBe('dark');
  expect(items.find((item) => item.id === 'amoled_seg').value).toBe(true);
  expect(items.find((item) => item.id === 'accent_seg').value).toBe('blue');
});
