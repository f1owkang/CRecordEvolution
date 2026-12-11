import { render } from 'preact';
import { useEffect, useState } from 'preact/hooks';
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

function App() {
  const prefs = useUiPrefs();
  const data = useDocPolling();
  const [page, setPage] = useState(0);
  const { lang } = prefs;
  const tr = (key, vars) => translate(lang, key, vars);

  useEffect(() => {
    const titleKey = ['', 'page_health', 'page_history', 'page_settings'][page];
    document.title = titleKey
      ? translate(lang, titleKey) + ' · CRecord Evolution'
      : 'CRecord Evolution';
  }, [lang, page]);

  const settings = {
    doc: data.doc,
    themeMode: prefs.themeMode,
    amoled: prefs.amoled,
    dynamicColor: prefs.dynamicColor,
    accent: prefs.accent,
    fontMode: prefs.fontMode,
    onAccentModeChange: prefs.setAccentMode,
    onAccentColorChange: prefs.setAccentColor,
    onFontChange: prefs.setFontMode,
    busy: data.busy,
    onThemeChange: prefs.setThemeMode,
    onAmoledChange: prefs.setAmoled,
    onLangChange: prefs.setLang,
    langError: prefs.langError,
    prefError: prefs.prefError,
    onRefresh: data.refreshNow,
    refresh: data.refresh,
  };

  return (
    <LangCtx.Provider value={{ lang, t: tr }}>
      {!HAS_HOST_EXEC ? (
        <AppShell topbar={<TopBar page={0} />} single>
          <section class="page is-active">
            <Gate />
          </section>
        </AppShell>
      ) : (
        <Md3Shell initialPage={page} onPageChange={setPage} data={data} settings={settings} />
      )}
    </LangCtx.Provider>
  );
}

function Md3Shell({ initialPage, onPageChange, data, settings }) {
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

requestEdgeToEdge();
setTimeout(requestEdgeToEdge, 350);
window.addEventListener('load', requestEdgeToEdge);

render(<App />, document.getElementById('root'));
