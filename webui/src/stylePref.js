import { readPref } from './prefs.js';

const STYLE_KEY = 'cre_style';
const STYLES = ['md3', 'hyperos'];
const DEFAULT_STYLE = 'md3';

function normalizeStyle(value) {
  return STYLES.includes(value) ? value : DEFAULT_STYLE;
}

function storedStyle() {
  return readPref(STYLE_KEY, STYLES, DEFAULT_STYLE);
}

function applyStyleDocument(style) {
  const next = normalizeStyle(style);
  document.documentElement.setAttribute('data-style', next);
  return next;
}

export { STYLE_KEY, STYLES, DEFAULT_STYLE, normalizeStyle, storedStyle, applyStyleDocument };
