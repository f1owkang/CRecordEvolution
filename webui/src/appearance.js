import { contrastRatio, ensureContrast, parseCssColor } from './contrast.js';
import { readPref } from './prefs.js';

const ACCENT_MODE_KEY = 'cre_accent_mode';
const ACCENT_COLOR_KEY = 'cre_accent_color';
const FONT_KEY = 'cre_font';
const PRESET_ACCENTS = { blue: '#3b82f6', purple: '#a855f7' };
const ACCENT_MODES = ['default', ...Object.keys(PRESET_ACCENTS), 'custom'];
const DEFAULT_CUSTOM_ACCENT = '#4ade80';

function normalizeAccentColor(value) {
  if (typeof value !== 'string' || value.length !== 7 || !/^#[\da-f]{6}$/i.test(value)) return null;
  return value.toLowerCase();
}

function storedAccent() {
  return {
    mode: readPref(ACCENT_MODE_KEY, ACCENT_MODES, 'default'),
    color: normalizeAccentColor(readPref(ACCENT_COLOR_KEY)) || DEFAULT_CUSTOM_ACCENT,
  };
}

function storedFontMode() {
  return readPref(FONT_KEY, ['system'], 'default');
}

function accentSeed({ mode, color }) {
  if (mode === 'custom') return normalizeAccentColor(color);
  return ACCENT_MODES.includes(mode) ? PRESET_ACCENTS[mode] || null : null;
}

function resolveAccent(seed, scheme, backgrounds) {
  const toward = scheme === 'light' ? '#000000' : '#ffffff';
  const surfaces = backgrounds.filter((bg) => parseCssColor(bg));
  // 选最接近前景端的背景，给徽章和导航半透明底留出对比度余量。
  const limiting = surfaces.reduce(
    (worst, bg) => (contrastRatio(toward, bg) < contrastRatio(toward, worst) ? bg : worst),
    scheme === 'light' ? '#ffffff' : '#000000'
  );
  const color = ensureContrast(seed, limiting, toward, 5.5) || seed;
  const { r, g, b } = parseCssColor(color);
  const foreground =
    contrastRatio(color, '#000000') >= contrastRatio(color, '#ffffff') ? '#000000' : '#ffffff';
  return { color, channels: `${r}, ${g}, ${b}`, foreground };
}

export {
  ACCENT_MODE_KEY,
  ACCENT_COLOR_KEY,
  FONT_KEY,
  ACCENT_MODES,
  normalizeAccentColor,
  storedAccent,
  storedFontMode,
  accentSeed,
  resolveAccent,
};
