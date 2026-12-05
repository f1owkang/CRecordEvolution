import { render } from 'preact';
import { useEffect } from 'preact/hooks';
import { translate } from './i18n.js';
import { hasExec, requestEdgeToEdge } from './core.js';
import {
  LangCtx,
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
import './app.css';

const HAS_HOST_EXEC = hasExec();

function AppShell({ value, topbar, dock, children, single }) {
  return (
    <LangCtx.Provider value={value}>
      <div id="app" class={'app-scroll' + (single ? ' is-single' : '')}>
        {topbar}
        <div id="pager-track">{children}</div>
      </div>
      {dock}
    </LangCtx.Provider>
  );
}

function App() {
  const {
    lang,
    themeMode,
    amoled,
    barMode,
    dynamicColor,
    accent,
    fontMode,
    setLang,
    setThemeMode,
    setAmoled,
    setBarMode,
    setAccentMode,
    setAccentColor,
    setFontMode,
  } = useUiPrefs();
  const { doc, err, busy, histReload, refreshNow } = useDocPolling();
  const initialPending = !doc && !err;
  const { page, navigation } = usePagerNavigation();

  const tr = function (key, vars) {
    return translate(lang, key, vars);
  };
  const ctx = { lang, t: tr };

  useEffect(
    function () {
      const titleKey = ['', 'page_health', 'page_history', 'page_settings'][page];
      document.title = titleKey
        ? translate(lang, titleKey) + ' · CRecord Evolution'
        : 'CRecord Evolution';
    },
    [lang, page]
  );

  if (!HAS_HOST_EXEC) {
    return (
      <AppShell value={ctx} topbar={<TopBar page={0} />} single>
        <section class="page is-active">
          <Gate />
        </section>
      </AppShell>
    );
  }

  return (
    <AppShell
      value={ctx}
      topbar={<TopBar page={page} />}
      dock={<Dock page={page} navigation={navigation} />}
    >
      <ErrorBanner err={err} />
      <Overview doc={doc} active={page === 0} initialPending={initialPending} />
      <Health
        doc={doc}
        active={page === 1}
        reloadKey={histReload}
        initialPending={initialPending}
      />
      <History active={page === 2} reloadKey={histReload} />
      <Settings
        doc={doc}
        active={page === 3}
        themeMode={themeMode}
        amoled={amoled}
        dynamicColor={dynamicColor}
        barMode={barMode}
        accent={accent}
        fontMode={fontMode}
        onAccentModeChange={setAccentMode}
        onAccentColorChange={setAccentColor}
        onFontChange={setFontMode}
        busy={busy}
        onThemeChange={setThemeMode}
        onAmoledChange={setAmoled}
        onLangChange={setLang}
        onBarChange={setBarMode}
        onRefresh={refreshNow}
      />
    </AppShell>
  );
}

requestEdgeToEdge();
setTimeout(requestEdgeToEdge, 350);
window.addEventListener('load', requestEdgeToEdge);

render(<App />, document.getElementById('root'));
