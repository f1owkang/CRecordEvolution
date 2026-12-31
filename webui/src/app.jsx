import { render } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { translate } from './i18n.js';
import { hasExec, requestEdgeToEdge } from './core.js';
import {
  LangCtx,
  StyleCtx,
  TopBar,
  Overview,
  Health,
  Settings,
  Dock,
  Gate,
  ErrorBanner,
} from './ui/index.js';
import { History } from './history/index.js';
import { useDocPolling } from './useDocPolling.js';
import { useUiPrefs } from './useUiPrefs.js';
import { usePagerNavigation } from './usePagerNavigation.js';
import { loadStyle } from './ui/styleResources.js';
import './app.css';

const HAS_HOST_EXEC = hasExec();

function AppShell({ topbar, dock, children, single }) {
  return (
    <>
      <div id="app" class={'app-scroll' + (single ? ' is-single' : '')}>
        {topbar}
        <main id="pager-track">{children}</main>
      </div>
      {dock}
    </>
  );
}

function App({ initialStyle, fallback }) {
  const prefs = useUiPrefs(initialStyle);
  const [styleError, setStyleError] = useState(fallback);
  const requested = useRef(initialStyle);
  const data = useDocPolling();
  const [page, setPage] = useState(0);
  const { lang, style } = prefs;
  const tr = (key, vars) => translate(lang, key, vars);

  useEffect(() => {
    const titleKey = ['', 'page_health', 'page_history', 'page_settings'][page];
    document.title = titleKey
      ? translate(lang, titleKey) + ' · CRecord Evolution'
      : 'CRecord Evolution';
  }, [lang, page]);

  async function changeStyle(next) {
    requested.current = next;
    if (next === style) {
      setStyleError(false);
      return;
    }
    try {
      await loadStyle(next);
    } catch {
      if (requested.current === next) setStyleError(true);
      return;
    }
    if (requested.current !== next) return;
    setStyleError(false);
    prefs.setStyle(next);
  }

  const settings = {
    doc: data.doc,
    themeMode: prefs.themeMode,
    amoled: prefs.amoled,
    dynamicColor: prefs.dynamicColor,
    accent: prefs.accent,
    fontMode: prefs.fontMode,
    style,
    onAccentModeChange: prefs.setAccentMode,
    onAccentColorChange: prefs.setAccentColor,
    onFontChange: prefs.setFontMode,
    onStyleChange: changeStyle,
    styleError,
    busy: data.busy,
    onThemeChange: prefs.setThemeMode,
    onAmoledChange: prefs.setAmoled,
    onLangChange: prefs.setLang,
    langError: prefs.langError,
    prefError: prefs.prefError,
    onRefresh: data.refreshNow,
    refresh: data.refresh,
    onReload: data.reload,
  };

  return (
    <StyleCtx.Provider value={style}>
      <LangCtx.Provider value={{ lang, t: tr }}>
        {!HAS_HOST_EXEC ? (
          <AppShell topbar={<TopBar page={0} />} single>
            <section class="page is-active">
              <Gate />
            </section>
          </AppShell>
        ) : (
          <PagerShell initialPage={page} onPageChange={setPage} data={data} settings={settings} />
        )}
      </LangCtx.Provider>
    </StyleCtx.Provider>
  );
}

function PagerShell({ initialPage, onPageChange, data, settings }) {
  const { doc, err, histReload } = data;
  const initialPending = !doc && !err;
  const { page, navigation } = usePagerNavigation(initialPage, onPageChange);
  return (
    <AppShell topbar={<TopBar page={page} />} dock={<Dock page={page} navigation={navigation} />}>
      <ErrorBanner err={err} />
      <Overview doc={doc} active={page === 0} initialPending={initialPending} />
      <Health
        doc={doc}
        active={page === 1}
        reloadKey={histReload}
        initialPending={initialPending}
      />
      <History active={page === 2} reloadKey={histReload} />
      <Settings {...settings} active={page === 3} />
    </AppShell>
  );
}

function start(initialStyle, fallback) {
  requestEdgeToEdge();
  setTimeout(requestEdgeToEdge, 350);
  window.addEventListener('load', requestEdgeToEdge);
  render(<App initialStyle={initialStyle} fallback={fallback} />, document.getElementById('root'));
}

export { start };
