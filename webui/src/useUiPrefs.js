import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import {
  ACCENT_COLOR_KEY,
  ACCENT_MODE_KEY,
  ACCENT_MODES,
  FONT_KEY,
  normalizeAccentColor,
  storedAccent,
  storedFontMode,
} from './appearance.js';
import {
  AMOLED_KEY,
  LANG_FILE,
  LANG_KEY,
  THEME_KEY,
  applyThemeDocument,
  hasExec,
  hostColorSupported,
  initialLang,
  run,
  storedAmoled,
  storedThemeMode,
  syncModuleLang,
} from './core.js';
import { writePref } from './prefs.js';
import { adoptModuleLang, createLangSyncGate, parseModuleLang } from './langPref.js';
import { STYLE_KEY, STYLES, applyStyleDocument } from './stylePref.js';

const HAS_HOST_EXEC = hasExec();

// 管理 UI 偏好、DOM 属性、系统配色监听与
// localStorage 写入。语言切换还要原子写 data/lang 并让 batteryd once 刷新模块描述。
function useUiPrefs(initialStyle) {
  const [lang, setLang] = useState(initialLang());
  const [langError, setLangError] = useState(false);
  // localStorage 不可用（隐私模式/配额）时偏好写不进去：给设置页一次可见回执。
  const [prefError, setPrefError] = useState(false);
  function savePref(key, value) {
    setPrefError(!writePref(key, value));
  }
  const [themeMode, setThemeMode] = useState(storedThemeMode());
  const [amoled, setAmoledState] = useState(storedAmoled());
  const [accent, setAccent] = useState(storedAccent);
  const [fontMode, setFontMode] = useState(storedFontMode);
  const [style, setStyleState] = useState(initialStyle);
  // 用户是否手动切过语言：挂载时 cat data/lang 的迟到响应不能覆盖用户刚选的档位。
  const langTouched = useRef(false);
  const langGate = useRef(null);
  if (!langGate.current) langGate.current = createLangSyncGate();
  // null = 尚未探测完；true/false = 宿主是否注入 Material You 调色板。
  const [dynamicColor, setDynamicColor] = useState(null);

  // 取色能力探测：调色板由宿主在收到 /internal/colors.css 请求时生成，可能晚于首屏
  // （KSU/APatch 的主题组合在 WebView 打开后才完成）。先重试读变量，再重挂一次
  // stylesheet（加 query 仅作缓存击穿，宿主按路径拦截，不会产生网络请求）。
  useEffect(function () {
    let cancelled = false;
    let tries = 0;
    function reloadPalette(n) {
      const link = document.getElementById('cre-colors');
      if (link) link.href = '/internal/colors.css?retry=' + n;
    }
    function probe() {
      if (cancelled) return;
      if (hostColorSupported()) {
        setDynamicColor(true);
        return;
      }
      tries += 1;
      if (tries >= 8) {
        setDynamicColor(false);
        return;
      }
      if (tries === 3 || tries === 6) reloadPalette(tries);
      setTimeout(probe, 300);
    }
    probe();
    return function () {
      cancelled = true;
    };
  }, []);

  // 已存了取色偏好但当前宿主不支持（如换管理器/旧版 MMRL）：降级回 auto，
  // 避免页面停在 fallback 配色上看起来像坏掉。
  useEffect(
    function () {
      if (dynamicColor === false && themeMode === 'my') changeTheme('auto');
    },
    [dynamicColor, themeMode]
  );

  // 语言：同步 <html data-lang lang>，供 boot.js 与日期/单位格式化复用。
  useEffect(
    function () {
      document.documentElement.setAttribute('data-lang', lang);
      document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
    },
    [lang]
  );

  useLayoutEffect(() => {
    document.documentElement.setAttribute('data-font', fontMode);
  }, [fontMode]);

  useLayoutEffect(() => {
    applyStyleDocument(style);
  }, [style]);

  // 首次绘制前应用强调色；auto 时跟随系统配色变化。
  useLayoutEffect(
    function () {
      applyThemeDocument(themeMode, amoled, accent);
      if (themeMode !== 'auto' || !window.matchMedia) return;
      const mq = window.matchMedia('(prefers-color-scheme: light)');
      function onChange() {
        applyThemeDocument('auto', amoled, accent);
      }
      if (mq.addEventListener) mq.addEventListener('change', onChange);
      else if (mq.addListener) mq.addListener(onChange);
      return function () {
        if (mq.removeEventListener) mq.removeEventListener('change', onChange);
        else if (mq.removeListener) mq.removeListener(onChange);
      };
    },
    [themeMode, amoled, dynamicColor, accent, style]
  );

  // 挂载时读安装器写入的 data/lang，优先级高于 localStorage 与 navigator。
  // 用户在挂载后手动切过语言（langTouched）时，迟到的响应必须丢弃，也不能再写 localStorage。
  useEffect(function () {
    if (!HAS_HOST_EXEC) return;
    run('cat ' + LANG_FILE).then(
      function (r) {
        const parsed = parseModuleLang(r);
        if (!adoptModuleLang(langTouched.current, parsed)) return;
        setLang(function (prev) {
          if (prev === parsed) return prev;
          savePref(LANG_KEY, parsed);
          return parsed;
        });
      },
      function () {}
    );
  }, []);

  function changeLang(next) {
    if (next !== 'zh' && next !== 'en') return;
    // 用户点过语言档就算“已表达偏好”：之后 data/lang 的迟到响应一律作废。
    langTouched.current = true;
    const request = langGate.current.begin();
    if (next === lang) {
      setLangError(false);
      return;
    }
    setLang(next);
    savePref(LANG_KEY, next);
    setLangError(false);
    // 写入 data/lang（决定模块描述与 once 输出）可能失败：给设置页一个回执。
    syncModuleLang(next, function (ok) {
      const error = langGate.current.settle(request, ok);
      if (error != null) setLangError(error);
    });
  }

  function changeTheme(next) {
    if (next !== 'auto' && next !== 'light' && next !== 'dark' && next !== 'my') return;
    if (next === 'my' && dynamicColor !== true) return;
    setThemeMode(next);
    savePref(THEME_KEY, next);
  }

  function changeAmoled(next) {
    setAmoledState(!!next);
    savePref(AMOLED_KEY, next ? '1' : '0');
  }

  function changeAccentMode(mode) {
    if (!ACCENT_MODES.includes(mode)) return;
    savePref(ACCENT_MODE_KEY, mode);
    setAccent((previous) => ({ ...previous, mode }));
  }

  function changeAccentColor(value) {
    const color = normalizeAccentColor(value);
    if (!color) return;
    savePref(ACCENT_COLOR_KEY, color);
    setAccent((previous) => ({ ...previous, color }));
  }

  function changeFontMode(next) {
    if (next !== 'default' && next !== 'system') return;
    savePref(FONT_KEY, next);
    setFontMode(next);
  }

  function changeStyle(next) {
    if (!STYLES.includes(next)) return;
    savePref(STYLE_KEY, next);
    setStyleState(next);
  }

  return {
    lang,
    langError,
    prefError,
    themeMode,
    amoled,
    accent,
    fontMode,
    style,
    dynamicColor: dynamicColor === true,
    setLang: changeLang,
    setThemeMode: changeTheme,
    setAmoled: changeAmoled,
    setAccentMode: changeAccentMode,
    setAccentColor: changeAccentColor,
    setFontMode: changeFontMode,
    setStyle: changeStyle,
  };
}

export { useUiPrefs };
