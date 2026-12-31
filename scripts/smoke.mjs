/**
 * 无头冒烟：起本地静态服务器、注入 mock ksu.exec，用无头 Edge/Chrome 走一遍
 * 概览 / 历史 / 趋势 / 设置 / gate 页面，并把截图写到 artifacts/smoke/。
 * 依赖：webroot/ 构建产物 + 本机 Edge/Chrome（或用 CHROME_PATH 指定）。
 * 退出码：0 = 全部检查通过；1 = 有检查失败或找不到浏览器。
 */
import { mkdirSync, existsSync } from 'node:fs';
import { join } from 'node:path';
import { contrastRatio } from '../webui/src/contrast.js';
import { ROOT } from './lib/root.mjs';
import { createSmokeServer, HOST_STUB, launch, SMOKE_DATA } from './lib/smoke-host.mjs';
import { checkSampleNavigation, checkTrendNavigation } from './lib/chart-checks.mjs';

const WEBROOT = join(ROOT, 'webroot');
const server = createSmokeServer(WEBROOT);
const SHOTS = join(ROOT, 'artifacts', 'smoke');

if (!existsSync(join(WEBROOT, 'index.html'))) {
  console.error('webroot/index.html 不存在，请先运行 pnpm build');
  process.exit(1);
}
mkdirSync(SHOTS, { recursive: true });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// 页面滚动发生在 #app 内部（html/body 固定不滚）。
async function appScrollTo(page, y) {
  await page.evaluate((value) => {
    const el = document.querySelector('.page.is-active') || document.getElementById('app');
    if (el) el.scrollTop = value;
    else window.scrollTo(0, value);
  }, y);
}

async function appScrollY(page) {
  return page.evaluate(() => {
    const el = document.querySelector('.page.is-active') || document.getElementById('app');
    return el ? el.scrollTop : window.scrollY;
  });
}

// 当前横向 pager 页号（0/1/2），用于断言拖动图表不会切页。
async function pagerIndex(page) {
  return page.evaluate(() => {
    const el = document.getElementById('app');
    return Math.round(el.scrollLeft / (el.clientWidth || 1));
  });
}

async function touchSwipe(session, from, to) {
  const send = (type, touchPoints) =>
    session.send('Input.dispatchTouchEvent', { type, touchPoints });
  await send('touchStart', [from]);
  for (let i = 1; i <= 12; i++) {
    await send('touchMove', [
      {
        x: from.x + ((to.x - from.x) * i) / 12,
        y: from.y + ((to.y - from.y) * i) / 12,
      },
    ]);
    await sleep(16);
  }
  await send('touchEnd', []);
}

// 截图前回到顶部，避免 Playwright 的 fullPage 把 fixed 底栏画在滚动后的位置
async function shot(page, name) {
  await appScrollTo(page, 0);
  await sleep(250);
  await page.screenshot({ path: join(SHOTS, name), fullPage: true });
}

// 视口截图：展示固定底栏在 390×844 首屏里的真实观感（不做整页拼接）。
async function shotView(page, name) {
  await appScrollTo(page, 0);
  await sleep(250);
  await page.screenshot({ path: join(SHOTS, name), fullPage: false });
}

// 保持当前滚动位置的视口截图（用于顶栏折叠状态）。
async function shotNoScroll(page, name) {
  await sleep(250);
  await page.screenshot({ path: join(SHOTS, name), fullPage: false });
}

async function toggleSettingsGroup(page, key) {
  const summary = page.locator(`[data-section="${key}"] > md-list-item[type="button"]`);
  await summary.evaluate((el) => el.scrollIntoView({ block: 'center', inline: 'nearest' }));
  await summary.click();
}

async function selectOption(page, id, value) {
  const field = page.locator(`#${id}`);
  const option = field.locator(`md-select-option[data-value="${value}"]`);
  await field.click();
  await option.click();
  await page.waitForFunction(({ id, value }) => document.getElementById(id)?.value === value, {
    id,
    value,
  });
  await option.waitFor({ state: 'hidden' });
}

async function navStyle(page) {
  return page.evaluate(() => {
    const bar = document.querySelector('md-navigation-bar');
    const surface = bar.shadowRoot.querySelector('.md3-navigation-bar');
    const tab = bar.querySelectorAll('md-navigation-tab')[bar.activeIndex];
    const indicator = tab.shadowRoot.querySelector('.md3-navigation-tab__active-indicator');
    const label = tab.shadowRoot.querySelector('.md3-navigation-tab__label-text');
    const icon = tab.querySelector('.icon');
    const pill = document.querySelector('.dock-inner');
    const pillStyle = getComputedStyle(pill);
    const bounds = indicator.getBoundingClientRect();
    return {
      background: getComputedStyle(surface).backgroundColor,
      navBg: getComputedStyle(document.documentElement).getPropertyValue('--nav-bg').trim(),
      pillRadius: pillStyle.borderRadius,
      pillBlur: pillStyle.backdropFilter || pillStyle.webkitBackdropFilter,
      indicator: getComputedStyle(indicator).backgroundColor,
      height: surface.offsetHeight,
      indicatorWidth: bounds.width,
      indicatorHeight: bounds.height,
      labelSize: getComputedStyle(label).fontSize,
      iconSize: getComputedStyle(icon).width,
    };
  });
}

// 卡片表面按 MD3 cards：outlined / filled card 都是 elevation level 0——用
// surface-container 色阶 + 1dp outline-variant 描边表达，不投阴影（阴影只给菜单、
// 弹层这类真正浮起的层）；纯黑模式下描边换成 --outline 保证 3:1 可辨。
async function cardSurface(page) {
  return page.evaluate(() => {
    const card = document.querySelector('#page_overview md-outlined-card.hero');
    const outline = card.shadowRoot.querySelector('.outline');
    const style = getComputedStyle(card);
    return {
      shadow: style.boxShadow,
      outlined: getComputedStyle(outline).borderTopColor !== 'rgba(0, 0, 0, 0)',
      scheme: document.documentElement.getAttribute('data-scheme'),
      bg: getComputedStyle(document.documentElement).getPropertyValue('--bg').trim(),
      card: getComputedStyle(document.documentElement).getPropertyValue('--card').trim(),
    };
  });
}

const failures = [];
function check(ok, label, extra = '') {
  console.log(`${ok ? 'PASS' : 'FAIL'} ${label}${extra ? ' — ' + extra : ''}`);
  if (!ok) failures.push(label);
}

const browser = await launch();
const external = [];
const consoleErrors = [];
let base = '';

try {
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const port = server.address().port;
  base = `http://127.0.0.1:${port}`;

  for (const [width, bar, reducedMotion] of [
    [390, 'classic', 'no-preference'],
    [320, 'classic', 'reduce'],
  ]) {
    const loadingContext = await browser.newContext({
      locale: 'en-US',
      viewport: { width, height: 844 },
      deviceScaleFactor: 3,
      isMobile: true,
      hasTouch: true,
      reducedMotion,
    });
    await loadingContext.addInitScript(HOST_STUB(SMOKE_DATA));
    await loadingContext.addInitScript((mode) => {
      localStorage.setItem('cre_barmode', mode);
      window.__crHold = { json: true, history: true };
      window.__crRelease = {};
    }, bar);
    const loadingPage = await loadingContext.newPage();
    await loadingPage.route('**/internal/insets.css', (route) =>
      route.fulfill({
        contentType: 'text/css',
        body: ':root{--safe-area-inset-top:36px;--safe-area-inset-bottom:24px}',
      })
    );
    await loadingPage.goto(base + '/', { waitUntil: 'domcontentloaded' });
    await loadingPage.waitForFunction(() => typeof window.__crRelease.json === 'function');
    const viewport = await loadingPage.evaluate(() => ({
      windowWidth: innerWidth,
      documentWidth: document.documentElement.scrollWidth,
      dockBottom: document.querySelector('.dock-inner').getBoundingClientRect().bottom,
    }));
    check(
      viewport.windowWidth === width &&
        viewport.documentWidth === width &&
        viewport.dockBottom <= 820,
      `移动视口 ${bar}：离屏加载占位未撑宽窗口，底栏避开系统栏`,
      JSON.stringify(viewport)
    );
    const block = async (selector) =>
      loadingPage.locator(selector).evaluate((el) => ({
        top: Math.round(el.getBoundingClientRect().top),
        height: Math.round(el.getBoundingClientRect().height),
      }));
    const release = (key) =>
      loadingPage.evaluate((key) => {
        window.__crHold[key] = false;
        const respond = window.__crRelease[key];
        delete window.__crRelease[key];
        respond();
      }, key);
    const hold = (key) =>
      loadingPage.evaluate((key) => {
        window.__crHold[key] = true;
      }, key);
    const reveal = async (selector) => {
      const animation = await loadingPage
        .locator(selector)
        .evaluate((el) => getComputedStyle(el).animationName);
      return animation === (reducedMotion === 'reduce' ? 'none' : 'dataIn');
    };
    const overviewSelector = '#page_overview .grid';
    const overviewBefore = await block(overviewSelector);
    const heroBefore = await block('#page_overview .hero');
    await release('json');
    await loadingPage.locator('#page_overview .hero-line .unit').waitFor();
    const overviewAfter = await block(overviewSelector);
    const heroAfter = await block('#page_overview .hero');
    // A line of optional metadata can wrap differently across platform fonts.
    check(
      Math.abs(overviewBefore.top - overviewAfter.top) <= 24 &&
        Math.abs(heroBefore.height - heroAfter.height) <= 20,
      `初读 ${width}px ${bar}：概览指标位置稳定`,
      `指标顶 ${overviewBefore.top}→${overviewAfter.top}，主卡高 ${heroBefore.height}→${heroAfter.height}`
    );
    check(
      await reveal('#page_overview .overview-cards > .hero'),
      `初读 ${width}px ${bar}：动效遵循系统偏好`
    );

    await loadingPage.locator('#nav_health').tap({ timeout: 3000 });
    await loadingPage.waitForFunction(() => typeof window.__crRelease.history === 'function');
    const archiveSelector = '#page_health .health-archive';
    const healthBefore = await block(archiveSelector);
    await release('history');
    await loadingPage.locator(archiveSelector + ' svg').waitFor();
    const healthAfter = await block(archiveSelector);
    check(
      Math.abs(healthBefore.top - healthAfter.top) <= 8 &&
        Math.abs(healthBefore.height - healthAfter.height) <= 10,
      `初读 ${width}px ${bar}：健康档案与下方内容位置稳定`,
      `档案顶 ${healthBefore.top}→${healthAfter.top}，档案高 ${healthBefore.height}→${healthAfter.height}`
    );
    check(
      await reveal(`${archiveSelector} figure`),
      `初读 ${width}px ${bar}：档案动效遵循系统偏好`
    );

    await hold('history');
    await loadingPage.locator('#nav_history').tap({ timeout: 3000 });
    await loadingPage.waitForFunction(() => typeof window.__crRelease.history === 'function');
    const controls = '#page_history .hist-toolbar';
    const controlsBefore = await block(controls);
    const showsLoading =
      (await loadingPage.locator('#page_history .history-loading').count()) === 1;
    await release('history');
    await loadingPage.locator('#page_history .tl-item').first().waitFor();
    const controlsAfter = await block(controls);
    check(
      showsLoading &&
        Math.abs(controlsBefore.top - controlsAfter.top) <= 4 &&
        (await loadingPage.locator('#page_history .history-loading').count()) === 0,
      `初读 ${width}px ${bar}：历史筛选位置稳定，占位换为记录`,
      `筛选顶 ${controlsBefore.top}→${controlsAfter.top}`
    );
    if (bar === 'classic') {
      await loadingPage.setViewportSize({ width: 420, height: 390 });
      await loadingPage.addStyleTag({
        content: ':root{--safe-area-inset-left:56px;--safe-area-inset-right:28px}',
      });
      const navBounds = await loadingPage.locator('.dock-inner').evaluate((el) => {
        const bounds = el.getBoundingClientRect();
        return { left: bounds.left, right: bounds.right };
      });
      check(
        navBounds.left >= 56 && navBounds.right <= 392,
        '移动视口：经典底栏避开横向安全区',
        JSON.stringify(navBounds)
      );
    }
    await loadingContext.close();
  }

  const sparseContext = await browser.newContext({ locale: 'zh-CN', reducedMotion: 'reduce' });
  await sparseContext.addInitScript(
    HOST_STUB({ ...SMOKE_DATA, json: { channel: 'stable' }, events: [], trends: {} })
  );
  await sparseContext.addInitScript(() => {
    window.__crHold = { json: true };
    window.__crRelease = {};
  });
  const sparsePage = await sparseContext.newPage();
  await sparsePage.goto(base + '/', { waitUntil: 'domcontentloaded' });
  await sparsePage.waitForFunction(() => typeof window.__crRelease.json === 'function');
  await sparsePage.locator('#nav_health').click();
  await sparsePage.locator('#page_health.is-active .archive-loading').waitFor();
  check(
    (await sparsePage.evaluate(
      () => window.__crCommands.filter((cmd) => cmd.includes('batteryd history')).length
    )) === 0,
    '初读：获取电池档案前不查询全档健康历史'
  );
  await sparsePage.evaluate(() => {
    window.__crHold.json = false;
    window.__crRelease.json();
  });
  await sparsePage.locator('#page_health .health-archive .health-empty').waitFor();
  check(
    (await sparsePage.locator('#page_overview .charge-card').count()) === 0 &&
      (await sparsePage.locator('#page_health .sparkline-loading').count()) === 0,
    '初读：缺少实时读数和档案时收起占位'
  );
  await sparsePage.evaluate(() => {
    window.__crHistoryFail = true;
  });
  await sparsePage.locator('#nav_history').click();
  const retryHistory = sparsePage.locator('#page_history .hist-empty[role="alert"] .load-more');
  await retryHistory.waitFor();
  await sparsePage.evaluate(() => {
    window.__crHistoryFail = false;
  });
  await retryHistory.click();
  await sparsePage.locator('#page_history .hist-empty:not([role="alert"])').waitFor();
  check(
    (await sparsePage.locator('#page_history .history-loading').count()) === 0,
    '初读：历史失败可重试，空记录正常结束加载'
  );
  await sparseContext.close();

  const touchContext = await browser.newContext({
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
  });
  await touchContext.addInitScript(HOST_STUB(SMOKE_DATA));
  const touchPage = await touchContext.newPage();
  await touchPage.goto(base + '/', { waitUntil: 'domcontentloaded' });
  await touchPage.waitForSelector('#page_overview .hero-line');
  const touch = await touchContext.newCDPSession(touchPage);
  for (const [id, from, to] of [
    ['health', 350, 40],
    ['history', 350, 40],
    ['settings', 350, 40],
    ['history', 40, 350],
    ['health', 40, 350],
    ['overview', 40, 350],
  ]) {
    await sleep(150);
    await touchSwipe(touch, { x: from, y: 340 }, { x: to, y: 340 });
    await touchPage.waitForSelector(`#page_${id}.is-active`, { timeout: 5000 });
  }
  check(true, '触摸：四页可双向横滑');
  await touchSwipe(touch, { x: 190, y: 680 }, { x: 190, y: 360 });
  await touchPage.waitForFunction(() => document.querySelector('#page_overview').scrollTop > 100);
  check((await pagerIndex(touchPage)) === 0, '触摸：纵向滚动留在当前页');
  await touchContext.close();

  const context = await browser.newContext({
    locale: 'en-US',
    viewport: { width: 390, height: 844 },
    deviceScaleFactor: 2,
  });
  await context.addInitScript(HOST_STUB(SMOKE_DATA));
  // 无头环境没有真实剪贴板权限：注入 writeText 桩，让“复制诊断”成功路径可断言。
  await context.addInitScript(() => {
    try {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: { writeText: () => Promise.resolve() },
      });
    } catch (e) {
      /* 老浏览器忽略，走 execCommand 回退 */
    }
  });
  const page = await context.newPage();
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text());
  });
  page.on('pageerror', (e) => consoleErrors.push(String(e)));
  page.on('request', (req) => {
    const u = req.url();
    if (!u.startsWith(base) && !u.startsWith('data:') && !u.startsWith('blob:')) external.push(u);
  });

  await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
  await page.waitForSelector('#page_overview.is-active', { timeout: 15000 });
  await page.waitForSelector('#page_overview .hero-line', { timeout: 15000 });
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  check(
    (await page.locator('md-outlined-select#theme_seg').evaluate((el) => el.value)) === 'auto',
    '外观：设置页深浅色默认跟随系统'
  );
  await page.click('#nav_overview');
  await page.waitForSelector('#page_overview.is-active');
  await sleep(300);
  check((await page.locator('#page_overview .cell').count()) >= 6, '概览：指标格渲染');
  const ovText = await page.locator('#page_overview').innerText();
  check(
    ovText.includes('Cycle equivalent') && ovText.includes('Internal resistance'),
    '概览：指标格保留循环当量/内阻'
  );
  const gridText = await page.locator('#page_overview .grid').innerText();
  check(
    !gridText.includes('Estimated capacity') && !gridText.includes('Design capacity'),
    '概览：主卡已承载的容量不在指标格重复'
  );
  check(
    (await page.locator('#page_overview .hero-line').innerText()).includes('%'),
    '概览：健康度百分比'
  );
  check(
    (await page.locator('#page_overview .hero-head .badge').innerText()) === 'Measured',
    '概览：健康状态徽章',
    await page.locator('#page_overview .hero-head .badge').innerText()
  );
  const heroMeta = await page.locator('#page_overview .hero-meta').innerText();
  const spark = page.locator('#page_overview .hero [data-field="est-trend"]');
  check(
    (await spark.locator('[role="img"][aria-label] svg path').count()) > 0 &&
      (await spark.locator('.pt[data-i]').count()) === 0,
    '概览：主卡估算走势提供读屏名称且不重复创建交互命中区'
  );
  check(
    heroMeta.includes('Based on') &&
      heroMeta.includes('42 counted samples') &&
      heroMeta.includes('Updated 2 h ago') &&
      !heroMeta.includes('Fuel gauge') &&
      !heroMeta.includes('Quality good'),
    '概览：健康度证据行只留样本与更新时间',
    heroMeta
  );
  check(
    (await page.locator('#page_overview .chart svg path[stroke-dasharray]').count()) === 1,
    '概览：估算趋势虚线'
  );
  const deviceValues = await page.locator('#page_overview .overview-device dd').allTextContents();
  check(
    deviceValues.join('|') === 'Demo Phone|Li-poly|DEMO-9500',
    '概览：展示设备与电池信息',
    deviceValues.join('|')
  );
  const area = await page.locator('#page_overview .chart-area').evaluate((el) => {
    const style = getComputedStyle(el);
    return { mask: style.maskImage, hit: style.pointerEvents };
  });
  check(
    area.mask.includes('linear-gradient') && area.hit === 'none',
    '概览：折线下渐变不干扰点按',
    JSON.stringify(area)
  );

  // 顶栏 M3 Large Top App Bar：顶部展开、下滚折叠、回顶恢复。
  const tbExpanded = await page.evaluate(() => {
    const bar = document.querySelector('.topbar');
    const bg = document.querySelector('.topbar-bg');
    const title = document.querySelector('#pageTitle');
    return {
      barH: Math.round(bar.getBoundingClientRect().height),
      bgH: Math.round(bg.getBoundingClientRect().height),
      titleH: Math.round(title.getBoundingClientRect().height),
      font: getComputedStyle(title).fontSize,
      overflow: title.scrollWidth - title.clientWidth,
      shadow: getComputedStyle(bg).boxShadow,
    };
  });
  check(tbExpanded.font === '28px', '顶栏：顶部展开标题 28px', tbExpanded.font);
  check(tbExpanded.bgH >= 95, '顶栏：展开态背景高度', `${tbExpanded.bgH}/${tbExpanded.barH}`);
  check(tbExpanded.overflow <= 1, '顶栏：展开标题不截断', `overflow=${tbExpanded.overflow}`);
  check(tbExpanded.shadow === 'none', '顶栏：顶部无 elevation', tbExpanded.shadow);
  await shotView(page, 'topbar-expanded.png');
  const contentBeforeCollapse = await page.evaluate(() => {
    const el = document.querySelector('#page_overview .hero');
    return {
      top: el.getBoundingClientRect().top,
      scroll: document.getElementById('app').scrollTop,
    };
  });
  await appScrollTo(page, 150);
  await page.waitForFunction(
    () => {
      const bg = document.querySelector('.topbar-bg');
      return Math.abs(bg.getBoundingClientRect().height - 58) <= 1;
    },
    null,
    { timeout: 10000 }
  );
  const contentAfterCollapse = await page.evaluate(() => {
    const el = document.querySelector('#page_overview .hero');
    return {
      top: el.getBoundingClientRect().top,
      scroll: document.getElementById('app').scrollTop,
    };
  });
  check(
    Math.abs(contentBeforeCollapse.top - contentAfterCollapse.top - 150) <= 1,
    '顶栏：折叠只改顶栏，不 reflow 页面内容',
    `${contentBeforeCollapse.top} → ${contentAfterCollapse.top}`
  );
  const tbCollapsed = await page.evaluate(() => {
    const bg = document.querySelector('.topbar-bg');
    const title = document.querySelector('#pageTitle');
    return {
      bgH: Math.round(bg.getBoundingClientRect().height),
      titleH: Math.round(title.getBoundingClientRect().height),
      font: getComputedStyle(title).fontSize,
      transform: getComputedStyle(document.querySelector('.topbar-titles')).transform,
      shadow: getComputedStyle(bg).boxShadow,
      scrolled: document.documentElement.getAttribute('data-scrolled'),
    };
  });
  check(tbCollapsed.font === '28px', '顶栏：折叠后字号不变（transform 缩放）', tbCollapsed.font);
  check(
    tbCollapsed.bgH <= 60,
    '顶栏：折叠后背景高度变小',
    `${tbCollapsed.bgH} < ${tbExpanded.bgH}`
  );
  check(
    tbCollapsed.titleH < tbExpanded.titleH,
    '顶栏：折叠后标题视觉变小',
    `${tbCollapsed.titleH} < ${tbExpanded.titleH}`
  );
  check(tbCollapsed.titleH > 0, '顶栏：折叠后标题仍可见', String(tbCollapsed.titleH));
  check(tbCollapsed.transform !== 'none', '顶栏：折叠使用 transform', tbCollapsed.transform);
  check(tbCollapsed.scrolled === '1', '顶栏：离顶标记');
  check(tbCollapsed.shadow !== 'none', '顶栏：离顶后显示下投阴影', tbCollapsed.shadow);
  await shotNoScroll(page, 'topbar-collapsed.png');
  const scrollRoot = await page.evaluate(() => {
    const pager = document.getElementById('app');
    const panel = document.querySelector('.page.is-active');
    return {
      panelTop: panel ? panel.scrollTop : 0,
      winY: window.scrollY,
      docTop: document.documentElement.scrollTop,
      pagerOverflowX: getComputedStyle(pager).overflowX,
      panelOverflowY: panel ? getComputedStyle(panel).overflowY : 'none',
      pagerOverscroll: getComputedStyle(pager).overscrollBehaviorY,
    };
  });
  check(scrollRoot.panelTop > 100, '页面：滚动发生在当前 page 内', String(scrollRoot.panelTop));
  check(scrollRoot.winY === 0 && scrollRoot.docTop === 0, '页面：根文档不滚动');
  check(scrollRoot.pagerOverflowX === 'auto', '页面：#app 是横向 pager', scrollRoot.pagerOverflowX);
  check(
    scrollRoot.panelOverflowY === 'auto',
    '页面：.page 是纵向滚动容器',
    scrollRoot.panelOverflowY
  );
  check(
    scrollRoot.pagerOverscroll === 'none',
    '页面：pager 禁止纵向橡皮筋',
    scrollRoot.pagerOverscroll
  );
  await shotNoScroll(page, 'topbar-collapsed.png');
  await appScrollTo(page, 0);
  await page.waitForFunction(
    () => Math.abs(document.querySelector('.topbar-bg').getBoundingClientRect().height - 100) <= 1,
    null,
    { timeout: 10000 }
  );
  check(true, '顶栏：回顶重新展开');

  // 横向 pager：滚到第二页/回第一页，页面状态随快照提交。
  async function pagerTo(index) {
    await page.evaluate((i) => {
      const el = document.getElementById('app');
      el.scrollTo({ left: i * el.clientWidth, behavior: 'instant' });
    }, index);
  }
  await pagerTo(1);
  await page.waitForSelector('#page_health.is-active');
  check(true, '手势：横向 pager 切到健康');
  const titleAtHistory = await page.evaluate(() => {
    const track = document.getElementById('titleTrack');
    const m = new DOMMatrixReadOnly(getComputedStyle(track).transform);
    return {
      x: m.m41,
      text: document.querySelector('#pageTitle').textContent,
      opacity: [...document.querySelectorAll('.topbar-title')].map((el) =>
        Number(el.style.opacity || 1)
      ),
    };
  });
  check(titleAtHistory.x < -100, '顶栏：标题轨道随 pager 横向移动', String(titleAtHistory.x));
  check(titleAtHistory.text === 'Health', '顶栏：标题跟随当前 tab', titleAtHistory.text);
  check(
    titleAtHistory.opacity[0] === 0 && titleAtHistory.opacity[1] === 1,
    '顶栏：非当前标题淡出',
    JSON.stringify(titleAtHistory.opacity)
  );
  await pagerTo(0);
  await page.waitForSelector('#page_overview.is-active');
  check(true, '手势：横向 pager 切回概览');
  const titleAtOverview = await page.evaluate(() => {
    const track = document.getElementById('titleTrack');
    const m = new DOMMatrixReadOnly(getComputedStyle(track).transform);
    return { x: m.m41, text: document.querySelector('#pageTitle').textContent };
  });
  check(Math.abs(titleAtOverview.x) < 1, '顶栏：回概览标题归位', String(titleAtOverview.x));
  check(titleAtOverview.text === 'CRecord Evolution', '顶栏：回概览标题正确', titleAtOverview.text);

  // 底栏手指横向滑动：拖动时实时带动 pager，松手吸附到最近页。
  const dockBox = await page.locator('.dock-inner').boundingBox();
  const cx = dockBox.x + dockBox.width / 2;
  const cy = dockBox.y + dockBox.height / 2;
  const slot = dockBox.width / 4;
  // 底栏拖动方向跟指示器一致：向右拖到下一页，向左拖回上一页。
  await page.mouse.move(cx - slot * 0.45, cy);
  await page.mouse.down();
  await page.mouse.move(cx + slot * 0.2, cy, { steps: 5 });
  await sleep(130);
  const swipe = await page.evaluate(() => {
    const app = document.querySelector('#app');
    const bar = document.querySelector('md-navigation-bar');
    return {
      pageProgress: app.scrollLeft / app.clientWidth,
      activeIndex: bar.activeIndex,
      titleProgress: Number(document.querySelectorAll('.topbar-title')[1].style.opacity),
      nav: document.querySelector('.navitem.is-active').id,
      page: document.querySelector('.page.is-active').id,
    };
  });
  check(
    swipe.pageProgress > 0.6 &&
      swipe.pageProgress < 0.7 &&
      swipe.activeIndex === 1 &&
      Math.abs(swipe.pageProgress - swipe.titleProgress) < 0.02 &&
      swipe.nav === 'nav_health' &&
      swipe.page === 'page_overview',
    '底栏：拖动期间视觉同步，停稳后才激活页面',
    JSON.stringify(swipe)
  );
  await page.mouse.move(cx + slot * 0.55, cy, { steps: 3 });
  await page.mouse.up();
  await page.waitForSelector('#page_health.is-active');
  check(
    (
      await page
        .locator('#nav_health [slot="active-icon"]')
        .evaluate((el) => getComputedStyle(el).maskImage)
    ).includes('health-'),
    '底栏：健康 tab 使用统一图标（不再区分实心变体）'
  );
  check(true, '底栏：向右拖动切到健康');
  await page.mouse.move(cx + slot * 0.45, cy);
  await page.mouse.down();
  await page.mouse.move(cx - slot * 0.55, cy, { steps: 8 });
  await page.mouse.up();
  await page.waitForSelector('#page_overview.is-active');
  check(true, '底栏：向左拖动切回概览');

  // 触摸路径：真实手机走 touch 事件，不依赖 pointer 事件。
  async function dockTouch(fromX, toX) {
    await page.evaluate(
      ({ fromX, toX }) => {
        const inner = document.querySelector('.dock-inner');
        const y = inner.getBoundingClientRect().top + inner.getBoundingClientRect().height / 2;
        function fire(type, x) {
          const ev = new Event(type, { bubbles: true, cancelable: true });
          Object.defineProperty(ev, 'touches', {
            value: type === 'touchend' ? [] : [{ clientX: x, clientY: y }],
          });
          Object.defineProperty(ev, 'changedTouches', {
            value: [{ clientX: x, clientY: y }],
          });
          inner.dispatchEvent(ev);
        }
        fire('touchstart', fromX);
        fire('touchmove', toX);
        fire('touchend', toX);
      },
      { fromX, toX }
    );
  }
  await dockTouch(cx - slot * 0.45, cx + slot * 0.55);
  await page.waitForSelector('#page_health.is-active');
  check(true, '底栏：触摸向右拖动切到健康');
  await dockTouch(cx + slot * 0.45, cx - slot * 0.55);
  await page.waitForSelector('#page_overview.is-active');
  check(true, '底栏：触摸向左拖动切回概览');

  // 触摸点按不能被拖动逻辑吞掉：touchend 不得 preventDefault，click 仍要切页。
  const tapTouch = await page.evaluate(() => {
    const inner = document.querySelector('.dock-inner');
    const btn = document.querySelector('#nav_history');
    const y = inner.getBoundingClientRect().top + inner.getBoundingClientRect().height / 2;
    function fire(type, x) {
      const ev = new Event(type, { bubbles: true, cancelable: true });
      Object.defineProperty(ev, 'touches', {
        value: type === 'touchend' ? [] : [{ clientX: x, clientY: y }],
      });
      Object.defineProperty(ev, 'changedTouches', { value: [{ clientX: x, clientY: y }] });
      inner.dispatchEvent(ev);
      return ev;
    }
    fire('touchstart', inner.getBoundingClientRect().left + 20);
    const up = fire('touchend', inner.getBoundingClientRect().left + 20);
    const prevented = up.defaultPrevented;
    btn.click();
    return { prevented };
  });
  check(tapTouch.prevented === false, '底栏：触摸点按不阻止 click', String(tapTouch.prevented));
  await page.waitForSelector('#page_history.is-active');
  check(true, '底栏：触摸点按正常切页');
  await page.click('#nav_overview');
  await page.waitForSelector('#page_overview.is-active');

  // 底栏固定 + 根节点禁止 overscroll：到底部继续上滑时不能被 WebView 橡皮筋带动。
  const scrollFx = await page.evaluate(() => {
    const bar = document.querySelector('.dock');
    const top = document.querySelector('.topbar');
    const css = getComputedStyle(document.documentElement);
    const bodyCss = getComputedStyle(document.body);
    return {
      position: getComputedStyle(bar).position,
      topbarPosition: getComputedStyle(top).position,
      overscrollHtml: css.overscrollBehaviorY,
      overscrollBody: bodyCss.overscrollBehaviorY,
      bottom: Math.round(bar.getBoundingClientRect().bottom),
    };
  });
  check(scrollFx.position === 'fixed', '底栏：fixed 不随页面滚动', scrollFx.position);
  check(scrollFx.topbarPosition === 'fixed', '顶栏：fixed 在滚动容器外', scrollFx.topbarPosition);
  check(
    scrollFx.overscrollHtml === 'none' && scrollFx.overscrollBody === 'none',
    '底栏：根节点禁止橡皮筋回弹',
    `${scrollFx.overscrollHtml}/${scrollFx.overscrollBody}`
  );
  check((await page.locator('#page_overview .hero-temp').count()) === 1, '概览：温度行在主卡内');
  const heroTemp = await page.locator('#page_overview .hero-temp').innerText();
  check(
    heroTemp.includes('31.5') && (heroTemp.includes('℃') || heroTemp.includes('°C')),
    '概览：温度数值与单位',
    heroTemp
  );
  // 旧宿主即使仍返回终点预测，概览只显示容量趋势。
  const lifeText = await page.evaluate(() => {
    const cells = [...document.querySelectorAll('#page_overview .cell')];
    const cell = cells.find((c) => c.textContent.includes('Capacity trend'));
    const det = cell && cell.querySelector('.det');
    return det ? det.textContent : '';
  });
  check(lifeText === '', '概览：隐藏旧宿主的健康度终点预测', lifeText);
  // 充电中实时卡：状态 / 电流 / 功率 / 电压 / 会话进度 / 预计充满
  check(
    (await page.locator('#page_overview .charge-card').count()) === 1,
    '概览：充电中实时卡渲染'
  );
  check(
    (await page.locator('#page_overview .hero + .charge-card').count()) === 1,
    '概览：当前电量紧随健康度'
  );
  const chargeText = await page.locator('#page_overview .charge-card').innerText();
  check(
    (await page
      .locator('#page_overview .charge-level md-linear-progress')
      .evaluate((el) => el.value)) === 0.76,
    '概览：官方进度条显示实时电量'
  );
  check(chargeText.includes('2.45 A'), '概览：实时卡电流与单位', chargeText);
  check(chargeText.includes('10.3 W'), '概览：实时卡功率与单位');
  check(chargeText.includes('4.21 V'), '概览：实时卡电压与单位');
  check(
    chargeText.includes('61%→76%') &&
      chargeText.includes('1,234 mAh') &&
      chargeText.includes('12 min'),
    '概览：实时卡本次会话进度'
  );
  check(chargeText.includes('≈42 min to full'), '概览：实时卡预计充满');
  // 390px 下会话进度与预计充满自然排在一行。
  const metaFit = await page.evaluate(() => {
    const el = document.querySelector('#page_overview .charge-meta');
    if (!el) return null;
    return {
      overflow: el.scrollWidth - el.clientWidth,
      height: el.offsetHeight,
    };
  });
  check(
    metaFit != null && metaFit.overflow <= 1 && metaFit.height <= 32,
    '概览：会话信息与预计充满同一行不溢出',
    JSON.stringify(metaFit)
  );
  check(
    (await page.locator('#page_overview .chart svg[aria-hidden="true"]').count()) === 1,
    '概览：图表按装饰性处理'
  );
  // 概览估算图与历史趋势图共用 ChartSurface：选中后横向拖动切换读数，不触发切页。
  const ovChart = page.locator('#page_overview .chart');
  await ovChart.scrollIntoViewIfNeeded();
  await ovChart.locator('circle.pt[data-i="1"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document.querySelector('#page_overview .panel .det');
      return el && /mAh/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  const ovTouch = await ovChart.evaluate((el) => getComputedStyle(el).touchAction);
  check(ovTouch === 'pan-y', '概览：选中后图表接管横向手势', ovTouch);
  const ovDrag = await page.evaluate(() => {
    const chart = document.querySelector('#page_overview .chart');
    const ring = chart.querySelector('circle.pt-sel');
    const box = chart.querySelector('svg').viewBox.baseVal;
    const cx = ring ? Number(ring.getAttribute('cx')) : box.width / 2;
    return cx < box.width / 2 ? { from: 0.2, to: 0.9 } : { from: 0.8, to: 0.1 };
  });
  const ovDetBefore = await page.locator('#page_overview .panel .det').innerText();
  const ovPageBefore = await pagerIndex(page);
  const ovBox = await ovChart.boundingBox();
  const ovY = ovBox.y + ovBox.height / 2;
  await page.mouse.move(ovBox.x + ovBox.width * ovDrag.from, ovY);
  await page.mouse.down();
  await page.mouse.move(ovBox.x + ovBox.width * ovDrag.to, ovY, { steps: 10 });
  await page.mouse.up();
  await page.waitForFunction(
    (before) => {
      const el = document.querySelector('#page_overview .panel .det');
      return el && el.textContent !== before;
    },
    ovDetBefore,
    { timeout: 3000 }
  );
  check(
    (await page.locator('#page_overview .panel .det').innerText()) !== ovDetBefore,
    '概览：拖动估算图切换读数'
  );
  check((await pagerIndex(page)) === ovPageBefore, '概览：拖动图表不切页', String(ovPageBefore));
  await sleep(320);
  await ovChart.click({ position: { x: 4, y: 4 } });
  check(
    (await page.locator('#page_overview .panel .det .hint').count()) === 1,
    '概览：点空白清除图表选中'
  );
  // 键盘与触屏等价（WCAG 2.2 拖动替代）：聚焦图表后方向键逐点、Home/End、Esc 取消。
  const ovSemantics = await ovChart.evaluate((el) => ({
    role: el.getAttribute('role'),
    tabIndex: el.tabIndex,
    label: el.getAttribute('aria-label') || '',
  }));
  check(
    ovSemantics.role === 'group' && ovSemantics.tabIndex === 0 && ovSemantics.label.length > 0,
    '概览：图表可聚焦且有可读名称',
    JSON.stringify(ovSemantics)
  );
  await ovChart.focus();
  await page.keyboard.press('End');
  await page.waitForFunction(
    () => {
      const el = document.querySelector('#page_overview .panel .det');
      return el && /mAh/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  const ovKeyEnd = await page.locator('#page_overview .panel .det').innerText();
  await page.keyboard.press('ArrowLeft');
  await page.waitForFunction(
    (before) => {
      const el = document.querySelector('#page_overview .panel .det');
      return el && el.textContent !== before;
    },
    ovKeyEnd,
    { timeout: 3000 }
  );
  check(true, '概览：方向键切换图表读数');
  await page.keyboard.press('Escape');
  check(
    (await page.locator('#page_overview .panel .det .hint').count()) === 1,
    '概览：Esc 取消图表选中'
  );
  check(
    (await page.locator('#page_overview .cell.pt md-list-item').count()) === 1,
    '概览：可信度格可交互语义'
  );
  check(
    (await page.locator('#page_overview .cell.pt md-list-item .hint').innerText()).length > 0,
    '概览：可信度格点按提示'
  );
  check(
    (await page.locator('#nav_overview').count()) === 1 &&
      (await page.locator('#nav_health').count()) === 1 &&
      (await page.locator('#page_overview .cell').count()) >= 6,
    '底栏：四页导航存在'
  );
  check((await page.locator('.dock .navitem').count()) === 4, '底栏：四个目的地');
  check(
    (await page
      .locator('.dock')
      .evaluate((el) =>
        getComputedStyle(el)
          .getPropertyValue('--md-navigation-bar-pressed-state-layer-opacity')
          .trim()
      )) === '0',
    '底栏：横滑不触发按压状态层'
  );
  check(
    (await page
      .locator('.dock md-navigation-bar')
      .evaluate((el) =>
        getComputedStyle(el).getPropertyValue('--md-navigation-bar-container-elevation').trim()
      )) === '0',
    '底栏：关闭 elevation，手势条区域不被阴影分层'
  );
  const designTokens = await page.evaluate(() => {
    const s = getComputedStyle(document.documentElement);
    return {
      space: s.getPropertyValue('--space-md').trim(),
      radius: s.getPropertyValue('--radius-lg').trim(),
      touch: s.getPropertyValue('--touch-target').trim(),
      motion: s.getPropertyValue('--motion-fast').trim(),
      dataTemp: s.getPropertyValue('--data-temp').trim(),
      micro: s.getPropertyValue('--text-micro').trim(),
      bodyLg: s.getPropertyValue('--text-body-lg').trim(),
      headline: s.getPropertyValue('--text-headline').trim(),
      weight: s.getPropertyValue('--weight-semibold').trim(),
      leading: s.getPropertyValue('--leading-body').trim(),
      dock: s.getPropertyValue('--z-dock').trim(),
      banner: s.getPropertyValue('--z-banner').trim(),
    };
  });
  check(
    designTokens.space === '12px' &&
      designTokens.radius === '16px' &&
      designTokens.touch === '48px' &&
      (designTokens.motion === '120ms' || designTokens.motion === '.12s') &&
      designTokens.dataTemp.length > 0,
    '设计变量：间距/圆角/触摸目标/动效',
    JSON.stringify(designTokens)
  );
  check(
    designTokens.micro === '11px' &&
      designTokens.bodyLg === '16px' &&
      designTokens.headline === '28px' &&
      designTokens.weight === '600' &&
      designTokens.leading === '1.5' &&
      Number(designTokens.banner) > 0 &&
      Number(designTokens.banner) < Number(designTokens.dock),
    '设计变量：字号/字重/行高/层级档位',
    JSON.stringify(designTokens)
  );
  await shot(page, 'overview.png');

  await page.click('#nav_health');
  await page.waitForSelector('#page_health.is-active');
  await page.waitForSelector('#page_health .health-hero', { timeout: 15000 });
  await page.waitForSelector('#page_health .health-archive .chart', { timeout: 15000 });
  const sparkline = page.locator('#page_health .health-sparkline');
  check(
    (await sparkline.locator('strong').innerText()) === '4,640 mAh' &&
      (await sparkline.locator('svg .pt').count()) === 6 &&
      (await sparkline.locator('figcaption span').count()) === 2,
    '健康：主卡缩略走势显示档案读数和实际日期范围'
  );
  check(
    (await page.locator('#page_health .health-pct').innerText()).includes('90'),
    '健康：健康度数值'
  );
  const healthEvidence = page.locator('#page_health .health-evidence');
  const evidenceFacts = healthEvidence.locator('.health-evidence-meta');
  const evidenceValues = await evidenceFacts.locator('dd').allTextContents();
  check(
    evidenceValues.join('|') === '42|2 h ago' &&
      (await healthEvidence.locator('.health-evidence-source dd').innerText()) === 'Fuel gauge' &&
      (await healthEvidence.locator('.health-evidence-note').innerText()).includes('fuel gauge'),
    '健康：估算依据区分最近来源、采信样本和上次估算',
    evidenceValues.join(' · ')
  );
  check(
    (await healthEvidence.getByRole('button', { name: 'View session' }).count()) === 0,
    '健康：依据区无会话跳转按钮'
  );
  const versions = healthEvidence.locator('.health-versions');
  check(
    !(await versions.evaluate((el) => el.dataset.expanded === 'true')),
    '健康：版本详情默认收起'
  );
  await versions.locator('md-list-item[type=button] button').press('Enter');
  check(
    (await versions.evaluate((el) => el.dataset.expanded === 'true')) &&
      (await versions.locator('.health-version-list li').count()) === 3,
    '健康：按需展开算法、校准和电池档案版本'
  );
  await versions.locator('md-list-item[type=button] button').press('Enter');
  check((await page.locator('#page_health .health-channel').count()) === 4, '健康：四路互检');
  check(
    (await page.locator('#page_health .health-adv-row').count()) === 4,
    '健康：ICA/CCCT/放电/静置电压四项高级观测'
  );
  await shot(page, 'health.png');
  await page.locator('#page_health .health-advanced').scrollIntoViewIfNeeded();
  await shotNoScroll(page, 'health-detail.png');
  check(
    await page.evaluate(
      () =>
        window.__crCommands.some((cmd) => cmd.includes(' --current-battery')) &&
        !window.__crCommands.some((cmd) => cmd.includes('batteryd session '))
    ),
    '健康：只请求当前电池档案，浏览时无需读取单次会话'
  );

  const archiveReading = page.locator('#page_health .health-archive-reading');
  await page.click('#nav_overview');
  await page.waitForSelector('#page_overview.is-active');
  await page.evaluate(() => {
    const d = window.__crData;
    window.__healthArchiveBefore = d.trends.archive.slice();
    window.__healthEvidenceBefore = { ...d.json.evidence };
    const ts = d.json.evidence.updated_at + 1;
    d.json.evidence.updated_at = ts;
    d.trends.archive.push({ ts, mah: 4500, average_days: 2 });
    d.archiveLatest = { ts, mah: 4300 };
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.click('#nav_health');
  await page.waitForSelector('#page_health.is-active');
  await archiveReading.getByText('4,300 mAh', { exact: true }).waitFor();
  check(
    (await sparkline.locator('strong').innerText()) === '4,300 mAh',
    '健康：新估算自动更新最新档案'
  );
  const archivePlot = page.locator('#page_health .health-archive-plot');
  await archivePlot.press('End');
  await archiveReading.getByText('Period average', { exact: false }).waitFor();
  check(
    (await archiveReading.locator('.health-archive-value').innerText()) === '4,500 mAh',
    '健康：选中聚合点时标出区间均值'
  );
  await archivePlot.press('Escape');
  const healthRequestCount = () =>
    page.evaluate(
      () => window.__crCommands.filter((cmd) => cmd.includes(' --current-battery')).length
    );
  const beforeHealthPoll = await healthRequestCount();
  const beforeJsonPoll = await page.evaluate(
    () => window.__crCommands.filter((cmd) => cmd.includes('batteryd json')).length
  );
  await page.evaluate(() => {
    window.__crData.json.temp_c += 0.1;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.waitForFunction(
    (count) => window.__crCommands.filter((cmd) => cmd.includes('batteryd json')).length > count,
    beforeJsonPoll
  );
  await page
    .locator('#page_overview')
    .getByText(/31\.6\s*[℃°]C?/, { exact: false })
    .waitFor({ state: 'attached' });
  check((await healthRequestCount()) === beforeHealthPoll, '健康：普通轮询不会重拉历史');
  await page.evaluate(() => {
    const d = window.__crData;
    const point = { ts: d.archiveLatest.ts, uv: 3987000, cap: 61 };
    d.json.rest_points = [point];
    d.trends.rest_points.push(point);
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page
    .locator('#page_health .health-advanced')
    .getByText('3.987 V', { exact: true })
    .waitFor();
  check(
    (await healthRequestCount()) === beforeHealthPoll + 1,
    '健康：新静置观测独立于估算触发刷新'
  );
  await page.evaluate(() => {
    const d = window.__crData;
    d.trends.archive = window.__healthArchiveBefore;
    d.json.evidence = window.__healthEvidenceBefore;
    delete d.archiveLatest;
    d.json.temp_c -= 0.1;
    d.trends.rest_points.pop();
    d.json.rest_points = [];
    document.dispatchEvent(new Event('visibilitychange'));
  });

  await page.click('#nav_history');
  await page.waitForSelector('#page_history.is-active');
  await page.waitForSelector('#page_history .tl-item', { timeout: 15000 });
  check((await page.locator('#page_history .hist-stat').count()) === 3, '历史：三张关键摘要卡');
  const statTexts = await page.locator('#page_history .hist-stat').allInnerTexts();
  check(
    statTexts.some((s) => s.includes('Counted sessions')),
    '历史：摘要含有效会话'
  );
  check(
    statTexts.some((s) => s.includes('Charged') && s.includes('12,345')),
    '历史：摘要含累计充入'
  );
  check(
    statTexts.some((s) => s.includes('Avg charge') && s.includes('2,345')),
    '历史：摘要含平均每次充入'
  );
  check((await page.locator('#page_history .tl-item').count()) >= 3, '历史：时间轴记录');
  check((await page.locator('#page_history .tl-soc').count()) >= 3, '历史：记录带 SOC 区间条');
  const socBar = await page.evaluate(() => {
    function info(item) {
      const bar = item && item.querySelector('.tl-soc');
      if (!bar) return null;
      const track = bar.querySelector('.tl-soc-track');
      const level = bar.querySelector('.tl-soc-level');
      const delta = bar.querySelector('.tl-soc-add, .tl-soc-lost');
      const tr = track.getBoundingClientRect();
      const lr = level.getBoundingClientRect();
      const dr = delta.getBoundingClientRect();
      return {
        hidden: bar.getAttribute('aria-hidden'),
        level: lr.width / tr.width,
        inside: dr.left >= tr.left - 0.5 && dr.right <= tr.right + 0.5 && dr.height >= 4,
        kind: String(delta.className),
        color: delta.classList.contains('tl-soc-add')
          ? getComputedStyle(delta).backgroundColor
          : getComputedStyle(delta).borderTopColor,
      };
    }
    return {
      charge: info(document.querySelector('#page_history .tl-item.charge')),
      discharge: info(document.querySelector('#page_history .tl-item.discharge')),
    };
  });
  check(
    socBar.charge &&
      socBar.charge.hidden === 'true' &&
      socBar.charge.level > 0.3 &&
      socBar.charge.inside &&
      socBar.charge.kind.includes('tl-soc-add'),
    '历史：充电条显示当前电量 + 实心新增段',
    JSON.stringify(socBar.charge)
  );
  check(
    socBar.discharge &&
      socBar.discharge.hidden === 'true' &&
      socBar.discharge.level > 0.3 &&
      socBar.discharge.inside &&
      socBar.discharge.kind.includes('tl-soc-lost'),
    '历史：放电条显示当前电量 + 空心消耗段',
    JSON.stringify(socBar.discharge)
  );
  check(
    socBar.charge && socBar.discharge && socBar.charge.color !== socBar.discharge.color,
    '历史：充放电颜色区分',
    socBar.charge && socBar.discharge ? socBar.charge.color + ' / ' + socBar.discharge.color : ''
  );
  const toolbarLayout = await page.locator('#page_history .hist-toolbar').evaluate((el) => {
    const bounds = el.getBoundingClientRect();
    const labels = [...el.querySelectorAll('.cselect-value')];
    return {
      count: labels.length,
      fits: labels.every((label) => {
        const box = label.getBoundingClientRect();
        return (
          box.left >= bounds.left - 1 &&
          box.right <= bounds.right + 1 &&
          label.scrollWidth <= label.clientWidth
        );
      }),
    };
  });
  check(
    toolbarLayout.count === 2 && toolbarLayout.fits,
    '历史：时间范围和记录类型完整可见',
    JSON.stringify(toolbarLayout)
  );
  // 按钮的可读名称必须带上当前值（读屏只读名称，紧凑写法本身没有语义）；
  // 值随语言变化，所以断言「以标签开头、包含当前值」。
  const daysName = await page.locator('#hist_days_select').getAttribute('aria-label');
  const filterName = await page.locator('#hist_filter_select').getAttribute('aria-label');
  check(
    daysName.startsWith('Time range') &&
      daysName.includes('30') &&
      filterName.startsWith('Record type') &&
      filterName.includes('All'),
    '历史：筛选按钮 aria-label 带当前值',
    JSON.stringify({ daysName, filterName })
  );
  check(
    (await page.locator('#hist_days_select').innerText()).includes('30') &&
      (await page.locator('#hist_filter_select').innerText()).includes('All'),
    '历史：筛选默认值'
  );
  check(
    (await page.locator('#hist_mode_seg').getByRole('button', { pressed: true }).count()) === 1,
    '历史：分段选中语义 aria-pressed'
  );
  const tlCounts = await page.locator('#page_history .tl-count').allInnerTexts();
  check(
    !tlCounts.includes('1 records') && tlCounts.includes('1 record'),
    '历史：记录数英文单复数',
    tlCounts.join(',')
  );
  // 触控目标按布局高度（offsetHeight）量：getBoundingClientRect 会被 :active 的
  // scale(0.97) 与切页淡入 transform 影响，不能用测量值断言实际布局尺寸。
  // 紧凑下拉的视觉高度是 40dp（M3 轮廓按钮），命中区由 ::before 补到 48dp，
  // 所以这里量「视觉盒 + 伪元素命中盒」取较大者。
  const targets = await page.evaluate(
    () =>
      new Promise((resolve) => {
        // 等两帧，避开切页淡入动画与 :active 状态的残留
        requestAnimationFrame(() =>
          requestAnimationFrame(() => {
            const select = document.querySelector('#hist_days_select');
            const hit = select ? parseFloat(getComputedStyle(select, '::before').height) : 0;
            const seg = document.querySelector('#hist_mode_seg md-outlined-segmented-button');
            resolve({
              select: Math.max(select?.offsetHeight ?? 0, hit || 0),
              visual: select?.offsetHeight ?? 0,
              seg: seg ? seg.offsetHeight : 0,
            });
          })
        );
      })
  );
  check(
    targets.select >= 44 && targets.seg >= 40 && targets.visual === 40,
    '历史：下拉命中区 48dp、分段触控目标 ≥40px',
    JSON.stringify(targets)
  );
  const daysButton = page.locator('#hist_days_select');
  await daysButton.press('ArrowDown');
  await page.locator('.cselect-menu [aria-selected="true"]:focus').waitFor();
  await page.keyboard.press('Tab');
  check(
    (await page.locator('#hist_filter_select:focus').count()) === 1 &&
      (await page.locator('.cselect-menu').count()) === 0,
    '历史：Tab 移到记录类型时关闭时间范围菜单'
  );
  const historyToggles = page.locator('#page_history .tl-toggle');
  const sessionPreview = page.locator('#page_history .tl-preview');
  const countSessionQueries = () =>
    page.evaluate(
      () => window.__crCommands.filter((cmd) => cmd.includes('batteryd session ')).length
    );
  const sessionQueriesBeforePreview = await countSessionQueries();
  await historyToggles.first().click();
  await page.waitForSelector('#page_history .tl-det', { timeout: 5000 });
  check(true, '历史：记录展开详情');
  await sessionPreview.locator('.tl-preview-graph svg').first().waitFor();
  const previewFields = await sessionPreview
    .locator('.tl-preview-row:has(svg path)')
    .evaluateAll((rows) => rows.map((row) => row.dataset.series));
  check(
    previewFields.join('|') === 'power_w|current_ua|voltage_uv|temp_c|cap' &&
      (await sessionPreview.boundingBox()).height >= 48 &&
      (await sessionPreview.locator('button').getAttribute('aria-haspopup')) === 'dialog',
    '历史：五项采样简图共用可点的弹层入口',
    previewFields.join(', ')
  );
  await sessionPreview.locator('button').press('Enter');
  const detail = page.locator('md-dialog.sd-sheet[open]');
  const sampleTime = detail.locator('md-slider.sd-scrubber input');
  await sampleTime.waitFor();
  check(
    (await countSessionQueries()) - sessionQueriesBeforePreview === 1,
    '历史：小图和完整弹层共用一次会话查询'
  );
  check((await detail.locator('.sd-facts dd').count()) > 0, '会话：曲线弹层展示会话原始摘要');
  check((await detail.locator('.sd-track').count()) === 5, '会话：功率/电流/电压/温度/SOC 五轨');
  check(
    (await detail.locator('.sd-tracks-card').count()) === 1 &&
      (await detail.locator('.sd-track[data-series="power_w"] .ts-grid').count()) === 3 &&
      (await detail.locator('.sd-track[data-series="power_w"] .sd-track-scale span').count()) === 3,
    '会话：五条轨道叠在一张卡里，每条三档刻度与网格线'
  );
  check(
    (await detail.locator('.sd-inspector .sd-screen-strip').count()) === 1 &&
      (await detail.locator('.sd-time-range span').count()) === 3,
    '会话：屏幕条带在吸顶检查器里，时间轴给起/中/止三档'
  );
  await sleep(300);
  const sheetGeo = await detail.evaluate((el) => {
    const inner = el.shadowRoot && el.shadowRoot.querySelector('dialog');
    const r = (inner || el).getBoundingClientRect();
    const radius = getComputedStyle(el).borderRadius.split(/\s+/);
    return {
      w: Math.round(r.width),
      h: Math.round(r.height),
      vw: innerWidth,
      vh: innerHeight,
      radius,
    };
  });
  check(
    sheetGeo.w >= sheetGeo.vw - 2 &&
      sheetGeo.h >= sheetGeo.vh - 2 &&
      sheetGeo.radius[0] === '28px' &&
      sheetGeo.radius[2] === '0px',
    '会话：曲线弹层铺满宽度、只保留上圆角',
    JSON.stringify(sheetGeo)
  );
  check(
    (await detail.locator('.sd-track[data-series="power_w"] path[fill="none"]').count()) === 1,
    '会话：功率序列画成曲线'
  );
  check(
    (await detail.locator('.sd-track[data-series="temp_c"] path[fill="none"]').count()) === 1,
    '会话：温度序列画成曲线'
  );
  check(
    (await detail.locator('.sd-track[data-series="temp_c"] circle.pt').count()) === 4,
    '会话：缺失温度不画 0℃ 假点'
  );
  check(
    (await detail.locator('.sd-track[data-series="power_w"] .sd-last').innerText()) === '10.5 W',
    '会话：电池侧功率使用同一时刻的电流和电压'
  );
  check(
    (await detail.locator('.sd-track[data-series="power_w"] .sd-note').innerText()).includes(
      'current magnitude'
    ),
    '会话：功率曲线标注计算口径'
  );
  check(
    (await detail.locator('.sd-track .sd-last').allTextContents()).join('|') ===
      '10.5 W|2.50 A|4.21 V|31 °C|75%',
    '会话：默认显示最后一个采样点'
  );
  check((await detail.locator('.sd-crosshair').count()) === 5, '会话：五条轨道按同一时刻画十字线');
  check((await detail.locator('.sd-screen-strip').count()) === 1, '会话：屏幕状态在时间轴上成条带');
  check(
    (await detail.locator('.sd-screen-summary').innerText()) === 'On 45 s · Not covered 15 s',
    '会话：亮屏与未覆盖分别显示后端汇总时长'
  );
  check(
    (await detail.locator('.sd-energy-summary').innerText()) ===
      'Energy by screen state · On 0.11 Wh',
    '会话：仅已覆盖区间计入电池侧能量'
  );
  check(
    (await detail.locator('.sd-screen-seg.uncovered').count()) === 1 &&
      (await detail.locator('.sd-screen-seg.on').count()) === 1,
    '会话：未覆盖区间在屏幕条带上单独标记'
  );
  check(
    (await detail.locator('.sd-screen').innerText()).includes('On'),
    '会话：选中采样点显示屏幕状态'
  );
  check(
    await detail.evaluate((el) => el.shadowRoot.querySelector('dialog').matches(':modal')),
    '会话：原生模态弹层阻断背后交互'
  );
  const scroll = detail.locator('.scroller');
  await detail.locator('dialog').screenshot({ path: join(SHOTS, 'session-detail.png') });
  const toolbarTop = (await detail.locator('.sd-toolbar').boundingBox()).y;
  await scroll.evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  check(
    (await detail.locator('.sd-toolbar').boundingBox()).y === toolbarTop &&
      (await scroll.evaluate((el) => el.scrollTop)) > 0,
    '会话：内容独立滚动、关闭按钮保持原位'
  );
  check(
    await detail
      .locator('.sd-inspector')
      .evaluate(
        (el) =>
          Math.abs(
            el.getBoundingClientRect().top -
              el.closest('md-dialog').shadowRoot.querySelector('.scroller').getBoundingClientRect()
                .top
          ) <= 1
      ),
    '会话：共享时间控制随滚动吸顶'
  );
  await detail.locator('dialog').screenshot({ path: join(SHOTS, 'session-detail-bottom.png') });
  const sliderBox = await sampleTime.boundingBox();
  const sliderY = sliderBox.y + sliderBox.height / 2;
  await page.mouse.move(sliderBox.x + sliderBox.width - 10, sliderY);
  await page.mouse.down();
  await page.mouse.move(sliderBox.x + sliderBox.width / 2, sliderY, { steps: 6 });
  await page.mouse.up();
  check(
    (await sampleTime.evaluate(
      (el) => Number(el.value) === (Number(el.min) + Number(el.max)) / 2
    )) && (await detail.locator('.sd-sample-position').innerText()) === '3 / 5',
    '会话：拖动时间滑条同步更新轨道、序号和采样点'
  );
  await sampleTime.press('Home');
  check(
    (await sampleTime.evaluate((el) => Number(el.value) === Number(el.min))) &&
      (await sampleTime.evaluate((el) => el.matches(':focus-visible'))),
    '会话：时间滑条支持键盘跳到首个采样点并显示焦点'
  );
  await page.waitForFunction(
    () => {
      const el = document.querySelector('.sd-track[data-series="power_w"] .sd-last');
      return el && el.textContent === '—';
    },
    null,
    { timeout: 3000 }
  );
  check(
    (await detail.locator('.sd-track .sd-last').allTextContents()).join('|') === '—|1.50 A|—|—|70%',
    '会话：时间轴同步五项读数，缺失电压/温度保持为空'
  );
  check(
    (await detail.locator('.sd-track[data-series="power_w"] .sd-last').innerText()) === '—',
    '会话：缺失电压时省略功率'
  );
  check(
    (await detail.locator('.sd-screen').innerText()).includes('Unknown'),
    '会话：缺少屏幕证据时显示不可用而不是猜测'
  );
  check(
    (await detail.locator('.sd-crosshair').count()) === 5,
    '会话：缺点序列不画选中点，十字线仍按时刻对齐'
  );
  await detail.getByRole('button', { name: 'Close' }).click();
  await detail.waitFor({ state: 'hidden' });
  await page.evaluate(() => {
    window.__crLegacySession = true;
  });
  await historyToggles.nth(1).click();
  await sessionPreview.click();
  await sampleTime.waitFor();
  check(
    (await detail.locator('.sd-track').count()) === 5 &&
      (await detail.locator('.sd-screen').innerText()).includes('On') &&
      (await detail.locator('.sd-screen-panel').count()) === 0,
    '会话：旧 JSON 保留曲线和单点屏幕状态'
  );
  await page.evaluate(() => {
    window.__crLegacySession = false;
  });
  await detail.locator('.sd-grip').waitFor();
  await detail.locator('.sd-grip').evaluate((el) =>
    Promise.all(
      el
        .closest('md-dialog')
        .shadowRoot.querySelector('dialog')
        .getAnimations()
        .map((motion) => motion.finished)
    )
  );
  const grip = await detail.locator('.sd-grip').boundingBox();
  await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2);
  await page.mouse.down();
  await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2 + 100, { steps: 5 });
  await page.mouse.up();
  await detail.waitFor({ state: 'hidden' });
  check(true, '会话：向下拖动手柄关闭面板');
  await sessionPreview.click();
  await detail.locator('dialog:modal').waitFor();
  await detail
    .locator('dialog')
    .evaluate((el) =>
      Promise.allSettled(el.getAnimations({ subtree: true }).map((animation) => animation.finished))
    );
  await page.mouse.click(8, 4);
  await detail.waitFor({ state: 'hidden' });
  check(true, '会话：点击遮罩关闭面板');
  await page.evaluate(() => {
    window.__crSessionCase = 'error';
  });
  await historyToggles.nth(2).click();
  const failedPreview = page.locator('#page_history .tl-preview[data-preview-state="error"]');
  await failedPreview.waitFor();
  check((await failedPreview.locator('svg').count()) === 0, '历史：预览读取失败时不绘制曲线');
  check(
    await page
      .locator('#page_history .tl-card .tl-preview + .sr-only[role="alert"]')
      .evaluate((el) => el.textContent.trim().length > 0),
    '历史：预览失败通过独立 live 区域播报'
  );
  await page.evaluate(() => {
    window.__crSessionCase = 'empty';
  });
  await failedPreview.click();
  await detail.waitFor();
  await detail.locator('.sd-facts').waitFor();
  check((await detail.locator('.sd-track').count()) === 0, '会话：重试成功但没有采样时仍可看摘要');
  await detail.getByRole('button', { name: 'Close' }).click();
  await detail.waitFor({ state: 'hidden' });
  check(
    (await page.locator('#page_history .tl-preview[data-preview-state="empty"] svg').count()) ===
      0 &&
      (await page.locator('#page_history .tl-preview[data-preview-state="empty"]').count()) === 1,
    '历史：无有效采样时显示空态，保留详情入口'
  );
  await page.evaluate(() => {
    window.__crSessionCase = '';
  });
  const beforeCalls = (
    await page.evaluate(() => window.__crCommands.filter((c) => c.indexOf('history') >= 0))
  ).length;
  if (await page.locator('#page_history .hist-foot .load-more').count()) {
    await page.locator('#page_history .hist-foot .load-more').click();
    await page.waitForFunction(
      () => document.querySelectorAll('#page_history .hist-foot .load-more').length === 0,
      null,
      { timeout: 10000 }
    );
    const afterCalls = (
      await page.evaluate(() => window.__crCommands.filter((c) => c.indexOf('history') >= 0))
    ).length;
    check(afterCalls > beforeCalls, '历史：加载更早记录（游标分页）');
    check((await page.locator('#page_history .tl-item').count()) === 10, '历史：第二页记录已追加');
  } else {
    check(false, '历史：加载更早记录按钮存在');
  }
  await shot(page, 'history.png');

  // ① 切页返回保持分页 / 展开详情 / 滚动位置（不重置、不重新拉第一页）
  const histCallsBeforeSwitch = (
    await page.evaluate(() => window.__crCommands.filter((c) => c.indexOf('history') >= 0))
  ).length;
  const itemsBeforeSwitch = await page.locator('#page_history .tl-item').count();
  const detsBeforeSwitch = await page.locator('#page_history .tl-det').count();
  await appScrollTo(page, 320);
  await sleep(120);
  const scrollBeforeSwitch = await appScrollY(page);
  check(scrollBeforeSwitch > 100, '历史：列表滚动到中部', String(scrollBeforeSwitch));
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  await page.click('#nav_history');
  await page.waitForSelector('#page_history.is-active');
  await sleep(400);
  const itemsAfterSwitch = await page.locator('#page_history .tl-item').count();
  const detsAfterSwitch = await page.locator('#page_history .tl-det').count();
  const histCallsAfterSwitch = (
    await page.evaluate(() => window.__crCommands.filter((c) => c.indexOf('history') >= 0))
  ).length;
  const scrollAfterSwitch = await appScrollY(page);
  check(
    itemsBeforeSwitch === 10 && itemsAfterSwitch === itemsBeforeSwitch,
    '历史：切页返回保留第 2 页记录',
    itemsBeforeSwitch + '→' + itemsAfterSwitch
  );
  check(detsBeforeSwitch === 1 && detsAfterSwitch === 1, '历史：切页返回保留展开详情');
  check(histCallsAfterSwitch === histCallsBeforeSwitch, '历史：切页返回不重新加载第一页');
  check(
    Math.abs(scrollAfterSwitch - scrollBeforeSwitch) <= 4,
    '历史：切页返回恢复滚动位置',
    scrollBeforeSwitch + '→' + scrollAfterSwitch
  );

  await page.evaluate(() => {
    window.__crHistoryFail = true;
  });
  await page.locator('#hist_days_select').click();
  await page.getByRole('option', { name: '7 d' }).click();
  const retryRange = page.locator('#page_history .hist-empty[role="alert"] .load-more');
  await retryRange.waitFor();
  check(
    (await page.locator('#page_history .tl-item').count()) === 0 &&
      (await page.locator('#page_history .hist-stat').allInnerTexts()).every((s) =>
        s.includes('—')
      ),
    '历史：时间范围变更失败时隐藏旧记录及旧摘要数值'
  );
  await page.evaluate(() => {
    window.__crHistoryFail = false;
  });
  await retryRange.click();
  await page.waitForFunction(
    () => document.querySelectorAll('#page_history .tl-item').length === 5,
    null,
    { timeout: 10000 }
  );
  check(
    (await page.locator('#page_history .hist-stat').allInnerTexts()).some((s) => /\d/.test(s)),
    '历史：按新时间范围重试成功后恢复摘要'
  );
  await page.evaluate(() => {
    window.__crHistoryFail = true;
  });
  await page.locator('#page_history .hist-foot .load-more').click();
  await page.waitForSelector('#page_history .hist-more-err', { timeout: 5000 });
  check(
    (await page.locator('#page_history .hist-more-err').count()) === 1,
    '历史：分页失败在列表底部提示'
  );
  check(
    (await page.locator('#page_history .hist-more-err').innerText()).includes('failed'),
    '历史：分页失败错误文案'
  );
  await page.evaluate(() => {
    window.__crHistoryFail = false;
  });
  await page.locator('#page_history .hist-more-err .load-more').click();
  await page.waitForFunction(
    () =>
      document.querySelectorAll('#page_history .hist-more-err').length === 0 &&
      document.querySelectorAll('#page_history .tl-item').length === 10,
    null,
    { timeout: 10000 }
  );
  check(
    (await page.locator('#page_history .hist-more-err').count()) === 0,
    '历史：重试后错误行消失'
  );
  check((await page.locator('#page_history .tl-item').count()) === 10, '历史：重试后加载更早成功');

  // 手动刷新（reloadKey）仍必须重载：列表重置回第一页。
  // 顶栏不再提供刷新按钮，改用设置页的「立即刷新」。
  const histCallsBeforeRefresh = (
    await page.evaluate(() => window.__crCommands.filter((c) => c.indexOf('history') >= 0))
  ).length;
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  await page.click('#refresh');
  await page.waitForFunction(() => !document.querySelector('#refresh').disabled, null, {
    timeout: 10000,
  });
  await page.click('#nav_history');
  await page.waitForSelector('#page_history.is-active');
  await page.waitForFunction(
    (n) =>
      window.__crCommands.filter((c) => c.indexOf('history') >= 0).length > n &&
      document.querySelectorAll('#page_history .tl-item').length === 5,
    histCallsBeforeRefresh,
    { timeout: 10000 }
  );
  check(
    (await page.locator('#page_history .tl-item').count()) === 5,
    '历史：手动刷新重新加载第一页'
  );

  // 切换「记录/趋势」会改变查询参数并重新拉一次 history；必须等该响应落地再点图表，
  // 否则响应替换 data 会清掉刚选中的点，断言会读到空读数。
  const histCallsBeforeTrends = (
    await page.evaluate(() => window.__crCommands.filter((c) => c.indexOf('history') >= 0))
  ).length;
  await page.locator('#hist_mode_seg md-outlined-segmented-button').nth(1).click();
  await page.waitForSelector('#page_history .trend-wrap', { timeout: 15000 });
  await page.waitForFunction(
    (n) => window.__crCommands.filter((c) => c.indexOf('history') >= 0).length > n,
    histCallsBeforeTrends,
    { timeout: 10000 }
  );
  await sleep(150);
  check((await page.locator('#page_history .trend-hero').count()) === 3, '趋势：三张主卡');
  check(
    (await page.locator('#page_history .trend-tile').count()) === 4 &&
      (await page.locator('#page_history .trend-tile .trend-big svg').count()) === 4 &&
      (await page.locator('#page_history .trend-toggle').count()) === 0,
    '趋势：四张默认可交互大图，无折叠开关'
  );

  // 容量证据散点：有效/未采信计数、采信基线、未采信开关都可见；点按未采信点
  // 能读到拒绝原因，点按有效点仍能进入会话详情。
  const capHero = page.locator('#page_history .trend-hero').first();
  const capLegend = await capHero.locator('.evidence-legend').innerText();
  check(capLegend.includes('Counted 3'), '趋势：容量证据图例计数', capLegend);
  const rejectedToggle = capHero.locator('.evidence-toggle');
  check(
    (await rejectedToggle.evaluate((el) => el.label)).includes('Not counted 2'),
    '趋势：未采信开关带计数',
    await rejectedToggle.evaluate((el) => el.label)
  );
  const chipAlign = await rejectedToggle.evaluate((el) => {
    const slot = el.querySelector('[slot="icon"]');
    const dot = slot && slot.firstElementChild;
    const label = el.shadowRoot && el.shadowRoot.querySelector('.label');
    if (!slot || !dot || !label) return null;
    const center = (node) => {
      const r = node.getBoundingClientRect();
      return { x: r.x + r.width / 2, y: r.y + r.height / 2 };
    };
    const c = { slot: center(slot), dot: center(dot), label: center(label) };
    return {
      dy: Math.abs(c.dot.y - c.label.y),
      dx: Math.abs(c.dot.x - c.slot.x),
    };
  });
  check(
    chipAlign && chipAlign.dy <= 0.5 && chipAlign.dx <= 0.5,
    '趋势：未采信胶囊图标与文字居中对齐',
    JSON.stringify(chipAlign)
  );
  check(
    (await rejectedToggle.locator('button').getAttribute('aria-pressed')) === 'false',
    '趋势：未采信样本默认隐藏'
  );
  check((await capHero.locator('circle.pt[data-rej="1"]').count()) === 0, '趋势：默认只画有效样本');
  const capCaption = await capHero.locator('.trend-cap').first().innerText();
  check(
    capCaption.includes('3 points') && capCaption.includes('mAh'),
    '趋势：容量图说明可见点数与纵轴范围',
    capCaption
  );
  check(
    (await capHero.locator('.chart path[stroke-opacity=".55"]').count()) === 1,
    '趋势：采信基线渲染'
  );
  // 打开未采信样本：出现灰色点，但仍保留计数；点按读取拒绝原因后收起。
  await rejectedToggle.click();
  await page.waitForFunction(
    () =>
      document.querySelectorAll('#page_history .trend-hero circle.pt[data-rej="1"]').length === 2,
    null,
    { timeout: 3000 }
  );
  check(
    (await rejectedToggle.locator('button').getAttribute('aria-pressed')) === 'true',
    '趋势：未采信样本可展开'
  );
  await capHero.locator('circle.pt[data-rej="1"]').first().dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document.querySelector('#page_history .trend-hero .trend-det');
      return el && /Not counted/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  const rejectedDet = await capHero.locator('.trend-det').innerText();
  check(
    rejectedDet.includes('Not counted') &&
      (rejectedDet.includes('Temp out of range') || rejectedDet.includes('SOC gain under 20%')),
    '趋势：未采信点读数带拒绝原因',
    rejectedDet
  );
  await capHero.locator('.chart').click({ position: { x: 4, y: 4 } });
  await page.waitForFunction(
    () => {
      const el = document.querySelector('#page_history .trend-hero .trend-det');
      return el && !/mAh/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  await rejectedToggle.click();
  await page.waitForFunction(
    () =>
      document.querySelectorAll('#page_history .trend-hero circle.pt[data-rej="1"]').length === 0,
    null,
    { timeout: 3000 }
  );
  check(
    (await rejectedToggle.evaluate((el) => el.label)).includes('Not counted 2'),
    '趋势：收起后开关仍保留未采信计数'
  );

  // 命中圈是相互重叠的透明圆：真实坐标点击可能落到相邻圈/空白上（选择器与点击之间
  // 的重排会放大误差）。用 dispatchEvent('click') 验证「选中 → 读数/高亮」渲染链，
  // 命中测试由下面的空白处真实点击与顶部点点击覆盖。
  const capHeight = await capHero.evaluate((el) => el.offsetHeight);
  const acceptedPoint = capHero.locator('.chart circle.pt[data-i]:not([data-rej])').first();
  await acceptedPoint.dispatchEvent('click');
  // Preact 的 setState 是异步的：派发后立刻读 innerText 会读到上一帧，必须等渲染完成再断言。
  await page.waitForFunction(
    () => {
      const el = document.querySelector('#page_history .trend-hero .trend-det');
      return el && /mAh/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  check(
    (await capHero.locator('.trend-det').innerText()).includes('mAh'),
    '趋势：容量大图点按读数'
  );
  check((await capHero.locator('circle.pt-sel').count()) === 1, '趋势：容量大图选中高亮');
  check(
    (await capHero.evaluate((el) => el.offsetHeight)) === capHeight,
    '趋势：容量点显示会话入口时卡片高度不变'
  );
  const evidence = capHero.getByRole('button', { name: 'View session' });
  check(await evidence.isEnabled(), '趋势：关联会话入口可用');
  await evidence.click();
  const linkedSession = page.locator('md-dialog.sd-sheet[open]');
  await linkedSession.locator('md-slider.sd-scrubber input').waitFor();
  check(
    (await linkedSession.locator('.sd-primary').innerText()).includes('30%'),
    '趋势：容量估算点打开对应会话'
  );
  await linkedSession.getByRole('button', { name: 'Close' }).press('Escape');
  await linkedSession.waitFor({ state: 'hidden' });
  // 焦点恢复在弹层卸载后发生；等一帧再断言，避免无头浏览器聚焦时序造成抖动。
  await page.waitForFunction(
    () => {
      const el = document.activeElement;
      return el?.matches('.trend-evidence') && el.shadowRoot?.activeElement?.matches('button');
    },
    null,
    { timeout: 3000 }
  );
  check(
    await evidence.evaluate((el) => el === document.activeElement?.shadowRoot?.activeElement),
    '趋势：关闭详情恢复入口焦点'
  );
  await shot(page, 'trends-tap.png');
  await capHero.locator('.chart').click({ position: { x: 4, y: 4 } });
  await page.waitForFunction(
    () => {
      const el = document.querySelector('#page_history .trend-hero .trend-det');
      return el && !/mAh/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  check(!(await capHero.locator('.trend-det').innerText()).includes('mAh'), '趋势：点空白清除选中');
  check(
    (await capHero.evaluate((el) => el.offsetHeight)) === capHeight,
    '趋势：取消容量选择时卡片高度不变'
  );

  // 顶部（最高值）点的高亮圈不能被 SVG 视口裁切：选中圈半径要按到画布四边的距离收小
  const topPoint = await capHero.evaluate((el) => {
    const circles = [...el.querySelectorAll('.chart circle.pt[data-i]')];
    let best = null;
    for (const c of circles) {
      if (best === null || Number(c.getAttribute('cy')) < Number(best.getAttribute('cy'))) best = c;
    }
    return best ? Number(best.getAttribute('data-i')) : null;
  });
  check(topPoint != null, '趋势：存在可点按数据点');
  await capHero.locator('.chart circle[data-i="' + topPoint + '"]').dispatchEvent('click');
  await page.waitForFunction(
    () => document.querySelectorAll('#page_history .trend-hero circle.pt-sel').length === 1,
    null,
    { timeout: 3000 }
  );
  const ringInside = await capHero.evaluate((el) => {
    const ring = el.querySelector('circle.pt-sel');
    const svg = ring && ring.ownerSVGElement;
    if (!ring || !svg) return false;
    const cy = Number(ring.getAttribute('cy'));
    const r = Number(ring.getAttribute('r'));
    const h = svg.viewBox.baseVal.height;
    return cy - r - 1 >= 0 && cy + r + 1 <= h;
  });
  check(ringInside, '趋势：顶部点高亮圈不被裁切');
  await shot(page, 'trends-top-tap.png');

  // 选中后横向拖动应像 seekbar 一样切换读数，而不是切页；touch-action 必须由
  // 图表接管为 pan-y（纵向滚动仍可用）。
  const capDrag = await capHero.evaluate((el) => {
    const ring = el.querySelector('circle.pt-sel');
    const box = el.querySelector('svg').viewBox.baseVal;
    const cx = ring ? Number(ring.getAttribute('cx')) : box.width / 2;
    // 终点放到选中点相反的一端，确保最近下标一定变化。
    return cx < box.width / 2 ? { from: 0.2, to: 0.9 } : { from: 0.8, to: 0.1 };
  });
  const capTouch = await capHero
    .locator('.chart')
    .evaluate((el) => getComputedStyle(el).touchAction);
  check(capTouch === 'pan-y', '趋势：选中后图表接管横向手势', capTouch);
  const capDetBefore = await capHero.locator('.trend-det').innerText();
  const capPageBefore = await pagerIndex(page);
  await capHero.locator('.chart').scrollIntoViewIfNeeded();
  const capBox = await capHero.locator('.chart').boundingBox();
  const capY = capBox.y + capBox.height / 2;
  await page.mouse.move(capBox.x + capBox.width * capDrag.from, capY);
  await page.mouse.down();
  await page.mouse.move(capBox.x + capBox.width * capDrag.to, capY, { steps: 10 });
  await page.mouse.up();
  await page.waitForFunction(
    (before) => {
      const el = document.querySelector('#page_history .trend-hero .trend-det');
      return el && el.textContent !== before;
    },
    capDetBefore,
    { timeout: 3000 }
  );
  const capDetAfter = await capHero.locator('.trend-det').innerText();
  check(
    capDetAfter !== capDetBefore && /mAh/.test(capDetAfter),
    '趋势：拖动容量图切换读数',
    capDetBefore + ' -> ' + capDetAfter
  );
  check((await pagerIndex(page)) === capPageBefore, '趋势：拖动图表不切页', String(capPageBefore));
  await sleep(320); // 等拖动后的 click 抑制窗口结束，再点空白清除选中
  await capHero.locator('.chart').click({ position: { x: 4, y: 4 } });

  // 长期容量档案：独立于范围筛选的主卡（150 天前仍有点），标题、永久保留说明与
  // 点按读数/高亮都要可用。
  const archiveHero = page.locator('#page_history .trend-hero').nth(1);
  check(
    (await archiveHero.locator('.trend-title').innerText()) === 'Capacity archive',
    '趋势：长期档案主卡'
  );
  check(
    (await archiveHero.locator('.trend-cap').innerText()).includes('kept forever'),
    '趋势：长期档案永久保留说明'
  );
  await archiveHero.locator('.chart circle[data-i="3"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document
        .querySelectorAll('#page_history .trend-hero')[1]
        .querySelector('.trend-det');
      return el && /mAh/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  check((await archiveHero.locator('circle.pt-sel').count()) === 1, '趋势：长期档案点按高亮');
  check(
    (await archiveHero.getByRole('button', { name: 'View session' }).count()) === 0,
    '趋势：长期档案汇总点没有单次会话入口'
  );
  await archiveHero.locator('.chart').click({ position: { x: 4, y: 4 } });

  // 会话柱选中态（issue #13 新反馈）：去掉高亮圈；选中柱满色、其余柱淡化；
  // 再点同一柱取消选中（柱图命中槽铺满整张图，没有空白区域可点）。
  const sesHero = page.locator('#page_history .trend-hero').nth(2);
  const sessionHeight = await sesHero.evaluate((el) => el.offsetHeight);
  const barCount = await sesHero.locator('rect.bar').count();
  check(barCount >= 2, '趋势：会话柱渲染', String(barCount));
  await sesHero.locator('rect.pt[data-i="1"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document
        .querySelectorAll('#page_history .trend-hero')[2]
        .querySelector('.trend-det');
      return el && /SOC/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  check(
    (await sesHero.evaluate((el) => el.offsetHeight)) === sessionHeight,
    '趋势：会话柱选中时卡片高度不变'
  );
  const sesSel = await sesHero.evaluate((el) => {
    const bars = [...el.querySelectorAll('rect.bar')];
    return {
      dimmed: bars.filter((b) => /--chart-dim/.test(b.getAttribute('style') || '')).length,
      full: bars.filter((b) => /--accent/.test(b.getAttribute('style') || '')).length,
      rings: el.querySelectorAll('circle.pt-sel').length,
      dim: getComputedStyle(document.documentElement).getPropertyValue('--chart-dim').trim(),
    };
  });
  check(
    sesSel.dimmed === barCount - 1 && sesSel.full === 1,
    '趋势：选中会话柱用系列色、其余用低强调色',
    JSON.stringify(sesSel)
  );
  check(sesSel.rings === 0, '趋势：会话柱不再画高亮圈', String(sesSel.rings));
  check(/^#[0-9a-f]{6}$/.test(sesSel.dim), '趋势：低强调色由主题计算', sesSel.dim);
  await sesHero.evaluate((el) => el.scrollIntoView({ block: 'center' }));
  await shotNoScroll(page, 'trends-session-select.png');
  await sesHero.locator('rect.pt[data-i="1"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document
        .querySelectorAll('#page_history .trend-hero')[2]
        .querySelector('.trend-det');
      return el && !/SOC/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  const sesReset = await sesHero.evaluate(
    (el) => el.querySelectorAll('rect.bar[style*="chart-dim"]').length
  );
  check(sesReset === 0, '趋势：再点同一会话柱取消选中', String(sesReset));
  await shotNoScroll(page, 'trends-session-clear.png');

  // 拖动会话柱：经过当前柱时不能被 toggle 掉，松手后仍保持选中。
  await sesHero.locator('rect.pt[data-i="1"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document
        .querySelectorAll('#page_history .trend-hero')[2]
        .querySelector('.trend-det');
      return el && /SOC/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  const sesDetBefore = await sesHero.locator('.trend-det').innerText();
  await sesHero.locator('.chart').scrollIntoViewIfNeeded();
  const sesBox = await sesHero.locator('.chart').boundingBox();
  const sesY = sesBox.y + sesBox.height / 2;
  await page.mouse.move(sesBox.x + sesBox.width * 0.2, sesY);
  await page.mouse.down();
  await page.mouse.move(sesBox.x + sesBox.width * 0.8, sesY, { steps: 10 });
  await page.mouse.up();
  await page.waitForFunction(
    (before) => {
      const el = document
        .querySelectorAll('#page_history .trend-hero')[2]
        .querySelector('.trend-det');
      return el && el.textContent !== before;
    },
    sesDetBefore,
    { timeout: 3000 }
  );
  const sesDetAfter = await sesHero.locator('.trend-det').innerText();
  check(
    sesDetAfter !== sesDetBefore && /SOC/.test(sesDetAfter),
    '趋势：拖动会话柱切换读数并保持选中',
    sesDetBefore + ' -> ' + sesDetAfter
  );
  await sleep(300); // 等拖动后的 click 抑制窗口结束，再点选中柱取消
  const selBar = await sesHero.evaluate((el) => {
    const bars = [...el.querySelectorAll('rect.bar')];
    return bars.findIndex((b) => /--accent/.test(b.getAttribute('style') || ''));
  });
  await sesHero.locator('rect.pt[data-i="' + selBar + '"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document
        .querySelectorAll('#page_history .trend-hero')[2]
        .querySelector('.trend-det');
      return el && !/SOC/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  await appScrollTo(page, 0);
  await sleep(150);

  const firstTile = page.locator('#page_history .trend-tile').first();
  check((await firstTile.locator('.trend-big svg').count()) === 1, '趋势：小图默认展开大图');
  await firstTile.locator('.trend-big circle[data-i="0"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document.querySelector('#page_history .trend-tile .trend-det');
      return el && /mAh/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  check((await firstTile.locator('.trend-det').innerText()).includes('mAh'), '趋势：大图点按读数');
  check((await firstTile.locator('circle.pt-sel').count()) === 1, '趋势：大图选中高亮');
  // 大图同样可拖动：读数跟着最近点走，卡片保持展开。
  const tileTouch = await firstTile
    .locator('.trend-big')
    .evaluate((el) => getComputedStyle(el).touchAction);
  check(tileTouch === 'pan-y', '趋势：大图接管横向手势', tileTouch);
  const tileDetBefore = await firstTile.locator('.trend-det').innerText();
  await firstTile.locator('.trend-big').scrollIntoViewIfNeeded();
  const tileBox = await firstTile.locator('.trend-big').boundingBox();
  const tileY = tileBox.y + tileBox.height / 2;
  await page.mouse.move(tileBox.x + tileBox.width * 0.2, tileY);
  await page.mouse.down();
  await page.mouse.move(tileBox.x + tileBox.width * 0.8, tileY, { steps: 10 });
  await page.mouse.up();
  await page.waitForFunction(
    (before) => {
      const el = document.querySelector('#page_history .trend-tile .trend-det');
      return el && el.textContent !== before;
    },
    tileDetBefore,
    { timeout: 3000 }
  );
  check(
    (await firstTile.locator('.trend-det').innerText()) !== tileDetBefore,
    '趋势：拖动大图切换读数'
  );
  check(
    (await page.locator('#page_history .trend-tile .trend-big svg').count()) === 4,
    '趋势：拖动后四张大图保持展开'
  );
  await shot(page, 'trends.png');

  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  check(
    (await page.locator('#theme_seg md-select-option').count()) === 4,
    '设置：主题四档（含取色）'
  );
  check((await page.locator('md-switch#amoled_seg').count()) === 1, '设置：纯黑背景开关');
  const collapsedGroups = await page.evaluate(() => {
    const details = [...document.querySelectorAll('#page_settings .settings-details')];
    return {
      sections: details.map((el) => el.dataset.section),
      hidden: [...document.querySelectorAll('#page_settings .settings-details [hidden]')].map(
        (el) => `${el.tagName}#${el.id || ''}.${el.className || ''}`
      ),
    };
  });
  check(
    collapsedGroups.sections.join(',') === 'device,data' && collapsedGroups.hidden.length === 2,
    '设置：设备自检与软件数据默认折叠',
    JSON.stringify(collapsedGroups)
  );
  check(await page.locator('#refresh').isVisible(), '设置：刷新按钮保持可见');
  check(await page.locator('[data-field="daemon"]').isVisible(), '设置：待重启提示保持可见');
  await toggleSettingsGroup(page, 'data');
  const dataGroup = page.locator('[data-section="data"]');
  const dataControl = dataGroup.locator('md-list-item[type="button"]');
  check(await dataGroup.locator('#settings-content-data').isVisible(), '设置：点按展开数据分组');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  check(await dataGroup.locator('#settings-content-data').isVisible(), '减少动态：展开状态保留');
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const activeNavMask = await page.evaluate(() => {
    const cs = getComputedStyle(document.querySelector('#nav_settings [slot="active-icon"]'));
    return cs.webkitMaskImage || cs.maskImage || '';
  });
  check(activeNavMask.indexOf('settings-') >= 0, '底栏：设置 tab 使用统一图标', activeNavMask);
  check(
    (await page.locator('#page_settings [data-field="current_node"]').count()) === 1,
    '设置：电流采样节点行'
  );
  check(
    (await page.locator('#page_settings [data-field="current_calib"]').count()) === 1,
    '设置：电流刻度行'
  );
  check(
    (await page.locator('#page_settings [data-field="current_node"]').innerText()).includes(
      'battery/current_now'
    ),
    '设置：电流采样节点值'
  );
  const calibText = await page.locator('#page_settings [data-field="current_calib"]').innerText();
  check(calibText.includes('mA'), '设置：电流刻度单位');
  check(calibText.includes('1000'), '设置：电流刻度数值');
  check(
    (await page.locator('#page_settings [data-field="sessions"]').innerText()).includes('37'),
    '设置：会话数使用 sessions_n 总数'
  );
  check(
    (await page.locator('#page_settings [data-field="daemon"]').count()) === 1,
    '设置：daemon 待重启提示行'
  );
  check(
    (await page.locator('#page_settings [data-field="daemon"]').innerText()).includes('reboot'),
    '设置：daemon 待重启文案'
  );
  check(
    (await page.locator('#page_settings [data-field="dup_repair"]').count()) === 0 &&
      (await page.locator('#page_settings [data-field="dup_note"]').count()) === 0,
    '设置：不再显示重复清理/循环当量行'
  );
  check(
    (await page.locator('#page_settings [data-field="rmoh"]').count()) === 0,
    '设置：内阻仍只在概览指标格'
  );
  check(
    (await page.locator('#page_settings #design_input').count()) === 0,
    '设置：不再显示设计容量入口'
  );
  // 电芯拓扑手动设置：写入 → 回读确认 → 页面数据重取；两项可分别恢复自动识别。
  await toggleSettingsGroup(page, 'device');
  check(
    (await page.locator('#page_settings [data-field="dev_physical_src"]').innerText()) ===
      'No evidence' &&
      (await page.locator('#page_settings [data-field="dev_voltage_src"]').innerText()) ===
        'Per-cell reading',
    '设置：两项识别依据分行展示'
  );
  // 折叠分组里的描边下拉没有列表项自带的留白：必须自己补齐，否则贴到卡片边缘、
  // 上边框压在分隔线上（浮动标签被分隔线穿过）。
  const deviceSelectInset = await page.evaluate(() => {
    const card = document
      .querySelector('#page_settings md-outlined-card.settings-details[data-section="device"]')
      .getBoundingClientRect();
    return ['cells_physical_sel', 'cells_voltage_sel'].map((id) => {
      const select = document.getElementById(id);
      const field = select.closest('.md-setting-field');
      const box = select.getBoundingClientRect();
      const divider = field.previousElementSibling?.getBoundingClientRect();
      return {
        start: Math.round(box.left - card.left),
        end: Math.round(card.right - box.right),
        gapToDivider: divider ? Math.round(box.top - divider.bottom) : null,
      };
    });
  });
  check(
    deviceSelectInset.every(
      (inset) => inset.start === 16 && inset.end === 16 && inset.gapToDivider === 8
    ),
    '设置：设备自检两个下拉与列表项同留白，并与分隔线留出间距',
    JSON.stringify(deviceSelectInset)
  );
  await selectOption(page, 'cells_physical_sel', '2');
  await page.waitForFunction(
    () =>
      document
        .querySelector('#page_settings [data-field="dev_physical_src"]')
        ?.textContent.trim() === 'Manual',
    null,
    { timeout: 5000 }
  );
  check(
    (await page.evaluate(
      () => window.__crCommands.filter((cmd) => cmd.includes('batteryd cells set 2')).length
    )) === 1 &&
      (await page.locator('#page_settings [data-field="dev_cells"]').innerText()) === '2' &&
      (await page.locator('#page_settings .cells-status[role="status"]').innerText()).includes(
        'Saved and verified'
      ),
    '设置：手动指定物理电芯后回读确认并刷新读数'
  );
  await selectOption(page, 'cells_physical_sel', 'auto');
  await page.waitForFunction(
    () =>
      document
        .querySelector('#page_settings [data-field="dev_physical_src"]')
        ?.textContent.trim() === 'No evidence',
    null,
    { timeout: 5000 }
  );
  check(
    (await page.evaluate(
      () =>
        window.__crCommands.filter((cmd) => cmd.includes('batteryd cells clear physical')).length
    )) === 1 &&
      (await page.locator('#page_settings [data-field="dev_voltage_src"]').innerText()) ===
        'Per-cell reading',
    '设置：只恢复物理电芯自动识别，电压口径保持不变'
  );
  // 写入失败必须给错误回执（role=alert），不能静默。
  await page.evaluate(() => {
    window.__crCellsFail = true;
  });
  await page.locator('#cells_voltage_sel').click();
  await page.locator('#cells_voltage_sel md-select-option[data-value="2"]').click();
  await page.locator('#page_settings .cells-status[role="alert"]').waitFor({ timeout: 5000 });
  check(
    (await page.locator('#page_settings .cells-status[role="alert"]').innerText()).includes(
      'Write failed'
    ),
    '设置：电芯配置写入失败给出错误回执'
  );
  await page.evaluate(() => {
    window.__crCellsFail = false;
  });
  check(
    (await page
      .locator('#page_settings .export-actions :is(md-outlined-button, md-filled-tonal-button)')
      .count()) === 3,
    '设置：CSV/JSON/SQLite 三个导出动作'
  );
  check(
    (await page
      .locator('md-outlined-button#export-csv, md-outlined-button#export-json')
      .count()) === 2 && (await page.locator('md-filled-tonal-button#export-db').count()) === 1,
    '设置：导出使用 Material Web 描边和色调按钮'
  );
  await page.locator('#export-csv').scrollIntoViewIfNeeded();
  await shotNoScroll(page, 'settings-export.png');
  await page.locator('#export-db').click();
  await page.getByText('Export saved: export-smoke.db', { exact: true }).waitFor({ timeout: 7000 });
  check(
    (await page.evaluate(
      () => window.__crCommands.filter((cmd) => cmd.includes('batteryd export')).length
    )) === 1,
    '设置：第 5 秒回调成功，导出只派发一次'
  );
  await page.evaluate(() => {
    window.__crExportLost = true;
  });
  await page.locator('#export-db').click();
  await page.getByText('Export result unconfirmed.', { exact: false }).waitFor({ timeout: 17000 });
  check(
    (await page.evaluate(
      () => window.__crCommands.filter((cmd) => cmd.includes('batteryd export')).length
    )) === 2,
    '设置：回执丢失显示结果未确认，导出没有重发'
  );
  check((await page.locator('#page_settings #diag').count()) === 1, '设置：诊断复制按钮');
  await page.locator('#sample-power').click();
  await page
    .getByText('No power rail data — this needs a Pixel on Android 15+ with ODPM support', {
      exact: true,
    })
    .waitFor();
  check((await page.locator('.power-rails').count()) === 0, '设置：无电源轨数据时省略读数');
  await page.evaluate(() => {
    window.__powerRails = [
      { rail: 'S2M_VDD_CPUCL2', subsystem: 'CPU', duration_ms: 2000, energy_uj: 12345 },
    ];
  });
  await page.locator('#sample-power').click();
  await page
    .locator('.power-rails th[scope=row]')
    .filter({ hasText: 'CPU' })
    .getByText('S2M_VDD_CPUCL2')
    .waitFor();
  check(
    (await page.locator('.power-rails th[scope=col]').allInnerTexts()).join('|') ===
      'Power rail|Energy (mJ)|Time (s)' &&
      (await page.locator('.power-rails td').allInnerTexts()).join('|') === '12.345|2.00' &&
      (await page.evaluate(
        () => window.__crCommands.filter((cmd) => cmd.includes('batteryd power')).length
      )) === 2,
    '设置：显示电源轨能耗和测量时长，慢回执不重发'
  );
  await page.locator('#diag').evaluate((el) => el.scrollIntoView({ block: 'center' }));
  await page.click('#page_settings #diag');
  await page.waitForSelector('#page_settings #diag-status', { timeout: 5000 });
  check(
    (await page.locator('#page_settings #diag-status').innerText()).length > 0,
    '设置：诊断复制结果提示'
  );
  check(
    (await page.evaluate(
      () => window.__crCommands.filter((c) => c.indexOf('batteryd diag') >= 0).length
    )) === 1,
    '设置：诊断命令已执行'
  );
  check(
    (await page.locator('#page_settings #diag-text').count()) === 0,
    '设置：复制成功无手动文本'
  );
  const about = page.locator('[data-section="about"]');
  check(
    (await about.locator('.about-hero').isVisible()) &&
      !(await about.locator('md-list-item[type=button]').count()),
    '设置：关于品牌卡常驻，无折叠控件'
  );
  check((await dataControl.innerText()).trim() === 'App data', '设置：软件数据英文标题');
  check(
    (await page.locator('#page_settings .about-name').innerText()) === 'ChargingRecord Evolution',
    '设置：关于卡使用完整品牌名'
  );
  check(
    (await page.locator('#page_settings .about-chips').count()) === 0,
    '设置：关于卡不再重复版本/通道小字'
  );
  check(
    (await page.locator('#page_settings [data-field="version"]').innerText()).includes('1.4.0'),
    '设置：关于版本信息'
  );
  await selectOption(page, 'theme_seg', 'light');
  await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'light');
  check(true, '设置：切换浅色主题');
  const lightSurface = await cardSurface(page);
  check(
    lightSurface.shadow === 'none' && lightSurface.outlined && lightSurface.scheme === 'light',
    '卡片：elevation 0，描边勾勒、无阴影（MD3 cards）',
    JSON.stringify(lightSurface)
  );
  await selectOption(page, 'theme_seg', 'dark');
  await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'dark');
  check(true, '设置：切换深色主题');
  const darkSurface = await cardSurface(page);
  check(
    darkSurface.shadow === 'none' &&
      darkSurface.outlined &&
      darkSurface.scheme === 'dark' &&
      darkSurface.card !== lightSurface.card &&
      darkSurface.bg !== lightSurface.bg,
    '卡片：深色主题靠表面色阶与描边区分，不投阴影',
    JSON.stringify(darkSurface)
  );
  // 卡片阴影画在内部 md-elevation 子元素上：卡片自身或任一祖先的 paint containment
  // 都会把它裁掉（浅色下表现为「有的卡有阴影、有的没有」），这里守住这条回归。
  const paintedOver = await page.evaluate(() => {
    const clips = (node) => {
      const style = getComputedStyle(node);
      return (
        style.contentVisibility === 'auto' ||
        style.contentVisibility === 'hidden' ||
        /paint|strict|content/.test(style.contain)
      );
    };
    const bad = [];
    for (const card of document.querySelectorAll('#app md-outlined-card')) {
      if (clips(card)) bad.push('self:' + card.className);
      for (
        let node = card.parentElement;
        node && node !== document.documentElement;
        node = node.parentElement
      ) {
        if (clips(node)) bad.push(node.className || node.tagName);
      }
    }
    return [...new Set(bad)];
  });
  check(
    paintedOver.length === 0,
    '卡片：卡片与其祖先都不使用会裁掉阴影的 containment',
    JSON.stringify(paintedOver.slice(0, 4))
  );
  // 卡片里的可点行不再各自画圆角：由卡片按自身圆角裁剪，展开后中间行的
  // 按压/悬停状态层保持平角，不会在展开内容上方留下圆角「阴影」。
  const rowShape = await page.evaluate(() => {
    const row = document.querySelector('#app md-outlined-card md-list-item');
    const card = row && row.closest('md-outlined-card');
    if (!row || !card) return null;
    const c = getComputedStyle(card);
    return {
      row: getComputedStyle(row).borderRadius,
      overflow: c.overflow,
      radius: c.borderRadius,
    };
  });
  check(
    rowShape && rowShape.row === '0px' && rowShape.overflow === 'clip',
    '卡片：内部行的状态层由卡片圆角裁剪',
    JSON.stringify(rowShape)
  );

  check(
    (await page.locator('md-outlined-select#theme_seg').count()) === 1 &&
      (await page.locator('md-outlined-card[data-section="data"]').count()) === 1 &&
      (await page.locator('#settings-content-data').isVisible()),
    '设置：使用 Material Web 选择器与官方卡片，切换深浅色后保留展开状态'
  );
  const officialShapes = await page.evaluate(() => {
    const reference = document.createElement('md-outlined-card');
    reference.hidden = true;
    document.body.append(reference);
    const expected = getComputedStyle(reference).borderRadius;
    const panels = Array.from(document.querySelectorAll('#app md-outlined-card'));
    const inherited =
      panels.length > 10 &&
      panels.every((panel) => getComputedStyle(panel).borderRadius === expected);
    reference.remove();
    return { inherited, expected, count: panels.length };
  });
  check(
    officialShapes.inherited,
    '卡片：四页使用 Material Web 默认圆角',
    JSON.stringify(officialShapes)
  );
  await shotView(page, 'settings-md3.png');

  // 宿主取色：切到第 4 档 Material You，data-theme=my + 宿主调色板变量生效。
  await selectOption(page, 'theme_seg', 'my');
  await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'my');
  const myBg = await page.evaluate(() =>
    getComputedStyle(document.documentElement).getPropertyValue('--bg').trim()
  );
  check(myBg === '#f4fbfb', '设置：取色主题使用宿主 --background', myBg);
  check(
    (await page.evaluate(() => document.documentElement.getAttribute('data-scheme'))) === 'light',
    '设置：取色明暗从浅色调色板推导'
  );
  check(
    (await page.evaluate(() => document.querySelector('meta[name="theme-color"]').content)) ===
      '#f4fbfb',
    '设置：取色主题色同步宿主背景'
  );
  check(
    (await page.locator('#theme_seg').evaluate((el) => el.value)) === 'my',
    '设置：Material Web 选择器显示取色档'
  );
  await shotView(page, 'my-light-settings.png');
  const myNav = await navStyle(page);
  check(
    myNav.background === 'rgb(232, 240, 240)',
    '底栏：取色容器使用 surfaceContainer',
    myNav.background
  );
  check(
    myNav.indicator === 'rgb(204, 232, 234)',
    '底栏：取色指示器使用 secondaryContainer',
    myNav.indicator
  );
  await shotView(page, 'my-light-classic.png');

  await selectOption(page, 'theme_seg', 'dark');
  await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'dark');
  check(true, '设置：取色后切回深色');

  await selectOption(page, 'accent_seg', 'blue');
  await page.waitForFunction(() => document.documentElement.dataset.accent === 'blue');
  const accentTokens = () =>
    page.evaluate(() => {
      const css = getComputedStyle(document.documentElement);
      const tokens = Object.fromEntries(
        ['--accent', '--card', '--btn', '--btn-fg', '--chart-dim'].map((key) => [
          key,
          css.getPropertyValue(key).trim(),
        ])
      );
      return tokens;
    });
  const blue = await accentTokens();
  check(blue['--accent'] !== '#4ade80', '设置：蓝色预设应用到界面与图表', blue['--accent']);
  await selectOption(page, 'accent_seg', 'custom');
  const hexInput = page.locator('#accent-hex input');
  await hexInput.fill(' 3B82F6 ');
  await hexInput.press('Enter');
  check(
    (await hexInput.inputValue()) === '#3B82F6' &&
      (await page.locator('#accent-color').inputValue()) === '#3b82f6',
    '设置：十六进制输入即时同步取色器'
  );
  await hexInput.fill('#nothex');
  await hexInput.press('Enter');
  await page.waitForFunction(() => document.querySelector('#accent-hex').error);
  check(
    (await page.evaluate(() => localStorage.getItem('cre_accent_color'))) === '#3b82f6',
    '设置：无效色号不覆盖已保存的颜色'
  );
  await page.locator('#accent-color').fill('#ffffff');
  check(
    (await hexInput.inputValue()) === '#FFFFFF' &&
      !(await page.locator('#accent-hex').evaluate((el) => el.error)),
    '设置：取色器反向同步色号并清除错误'
  );
  await selectOption(page, 'font_seg', 'system');
  await selectOption(page, 'theme_seg', 'light');
  await page.waitForFunction(() => document.documentElement.dataset.scheme === 'light');
  const custom = await accentTokens();
  check(
    custom['--accent'] !== '#ffffff' &&
      contrastRatio(custom['--accent'], custom['--card']) >= 4.5 &&
      contrastRatio(custom['--btn-fg'], custom['--btn']) >= 4.5 &&
      contrastRatio(custom['--chart-dim'], custom['--card']) >= 3,
    '设置：自定义低对比色在浅色主题自动调整',
    JSON.stringify(custom)
  );
  check(
    await page.evaluate(
      () =>
        localStorage.getItem('cre_accent_mode') === 'custom' &&
        localStorage.getItem('cre_accent_color') === '#ffffff' &&
        localStorage.getItem('cre_font') === 'system' &&
        getComputedStyle(document.body).fontFamily.startsWith('system-ui')
    ),
    '设置：系统字体立即应用，字体和自定义颜色均保存'
  );
  // 字体偏好必须由 boot.js 在首帧前写上 <html data-font>（issue #18：
  // 「Font option does not work even with WebUI restarted」）。这里请求 boot.js
  // 的源码做断言，而不是重载页面——重载会打断后续断言依赖的设置状态。
  check(
    await page.evaluate(async () => {
      const text = await (await fetch('./boot.js')).text();
      return /setAttribute\(\s*'data-font'/.test(text);
    }),
    '设置：boot.js 首帧前写入 data-font（重启后字体偏好生效）'
  );
  await selectOption(page, 'theme_seg', 'my');
  await page.waitForFunction(() => document.documentElement.dataset.theme === 'my');
  const dynamicAccent = await accentTokens();
  check(
    contrastRatio(dynamicAccent['--accent'], dynamicAccent['--card']) >= 4.5 &&
      dynamicAccent['--accent'] !== '#00696d',
    '设置：自定义强调色可叠加动态主题',
    dynamicAccent['--accent']
  );
  await selectOption(page, 'accent_seg', 'default');
  await selectOption(page, 'font_seg', 'default');
  await selectOption(page, 'theme_seg', 'dark');
  await page.waitForFunction(() => document.documentElement.dataset.theme === 'dark');
  check((await accentTokens())['--accent'] === '#4ade80', '设置：恢复默认强调色');

  // 纯黑开关：仅在深色上把 --bg 压到 #000，关掉立即恢复。
  await page.locator('#amoled_seg').click();
  await page.waitForFunction(() => document.documentElement.getAttribute('data-black') === '1');
  const amoledBg = await page.evaluate(() =>
    getComputedStyle(document.documentElement).getPropertyValue('--bg').trim()
  );
  check(amoledBg === '#000000', '设置：纯黑背景生效（--bg=#000）');
  check((await cardSurface(page)).outlined, '卡片：纯黑模式卡面与背景几乎同色，恢复描边');
  check(
    (await page.evaluate(() => document.querySelector('meta[name="theme-color"]').content)) ===
      '#000000',
    '设置：纯黑主题色同步'
  );
  await page.locator('#amoled_seg').click();
  await page.waitForFunction(() => document.documentElement.getAttribute('data-black') === '0');
  check(true, '设置：关闭纯黑背景');

  // localStorage 不可用（隐私模式/配额）：偏好写不进去时给一次 role=status 回执，
  // 恢复写入后回执消失。
  await page.evaluate(() => {
    window.__origSetItem = Storage.prototype.setItem;
    Storage.prototype.setItem = function () {
      throw new Error('quota');
    };
  });
  await page.locator('#amoled_seg').click();
  await page.waitForSelector('#page_settings .set-notice[role="status"]', { timeout: 5000 });
  check(
    (await page.locator('#page_settings .set-notice[role="status"]').innerText()).length > 0,
    '设置：偏好写入失败时给出回执'
  );
  await page.evaluate(() => {
    Storage.prototype.setItem = window.__origSetItem;
  });
  await page.locator('#amoled_seg').click();
  await page.waitForFunction(() => !document.querySelector('#page_settings .set-notice'), null, {
    timeout: 5000,
  });
  check(true, '设置：偏好写入恢复后清除回执');

  const classic = await navStyle(page);
  check(
    classic.height === 80 &&
      classic.iconSize === '24px' &&
      classic.labelSize === '12px' &&
      Math.abs(classic.indicatorWidth - 64) < 1 &&
      Math.abs(classic.indicatorHeight - 32) < 1,
    '底栏：Material Web 使用默认高度、图标、文字和指示器尺寸',
    JSON.stringify(classic)
  );
  await shotView(page, 'classic-bar.png');

  await selectOption(page, 'lang_seg', 'zh');
  await page.waitForFunction(() => document.documentElement.lang === 'zh-CN');
  check(
    (await page.locator('#page_settings .settings-title').first().innerText()) === '外观',
    '设置：切换中文'
  );
  check(
    (await page.locator('#page_settings [data-field="daemon"]').innerText()).includes(
      '重启手机后生效'
    ),
    '设置：daemon 待重启中文文案'
  );
  check(
    (
      await page.evaluate(() => {
        const el = document.querySelector('#page_overview .hero-temp');
        return el ? el.textContent : '';
      })
    ).includes('温度'),
    '概览：温度行中文文案'
  );
  const chargeZh = await page.evaluate(() => {
    const el = document.querySelector('#page_overview .charge-card');
    return el ? el.textContent : '';
  });
  check(
    chargeZh.includes('充电中') && chargeZh.includes('电流') && chargeZh.includes('分钟充满'),
    '概览：实时卡中文文案'
  );
  await page.waitForFunction(
    () => window.__crCommands.some((c) => c.indexOf('batteryd once') >= 0),
    null,
    { timeout: 5000 }
  );
  check(
    await page.evaluate(() => window.__crCommands.some((c) => c.indexOf('batteryd once') >= 0)),
    '设置：切换语言后刷新模块描述'
  );
  // 写 data/lang 失败（只读 data 目录）：语言已切换，但模块描述没跟上，必须就地提示。
  await page.evaluate(() => {
    window.__crLangFail = true;
  });
  await selectOption(page, 'lang_seg', 'en');
  await page.waitForFunction(() => document.getElementById('lang_seg')?.error === true, null, {
    timeout: 5000,
  });
  check(
    await page.locator('#lang_seg').evaluate((el) => !!el.error && (el.errorText || '').length > 0),
    '设置：语言写入失败时给出错误提示'
  );
  await page.evaluate(() => {
    window.__crLangFail = false;
  });
  await selectOption(page, 'lang_seg', 'zh');
  await page.waitForFunction(() => document.documentElement.lang === 'zh-CN');
  await page.waitForFunction(() => document.getElementById('lang_seg')?.error === false, null, {
    timeout: 5000,
  });
  check(true, '设置：语言写入恢复后清除错误');
  await toggleSettingsGroup(page, 'data');
  await shot(page, 'settings.png');
  await toggleSettingsGroup(page, 'data');
  await page.locator('#export-csv').scrollIntoViewIfNeeded();
  await shotNoScroll(page, 'settings-export-dark.png');

  // 无 live/daemon 场景：设置页刷新后，实时卡与待重启行都必须消失。
  await page.evaluate(() => {
    delete window.__crData.json.live;
    delete window.__crData.json.daemon;
  });
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  await page.click('#refresh');
  await page.waitForFunction(() => !document.querySelector('#refresh').disabled, null, {
    timeout: 10000,
  });
  await page.click('#nav_overview');
  await page.waitForSelector('#page_overview.is-active');
  await page.waitForFunction(
    () => document.querySelectorAll('#page_overview .charge-card').length === 0,
    null,
    { timeout: 10000 }
  );
  check(
    (await page.locator('#page_overview .charge-card').count()) === 0,
    '概览：无 live 时充电卡隐藏'
  );
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  check(
    (await page.locator('#page_settings [data-field="daemon"]').count()) === 0,
    '设置：无 daemon 时不显示待重启行'
  );

  // 中文文案：重新激活历史页后切回记录视图，校验温度单位空格与记录数文案
  await page.click('#nav_history');
  await page.waitForSelector('#page_history.is-active');
  await page.locator('#hist_mode_seg md-outlined-segmented-button').nth(0).click();
  await page.waitForSelector('#page_history .tl-item', { timeout: 15000 });
  // content-visibility 会跳过离屏条目，innerText 可能为空；用 textContent 断言文案。
  const zhSub = await page.locator('#page_history .tl-sub').first().textContent();
  check(/温度 \d+ ℃/.test(zhSub || ''), '历史：中文温度单位空格', zhSub || '');
  const zhCounts = await page.locator('#page_history .tl-count').allInnerTexts();
  check(
    zhCounts.every((s) => /^共 \d+ 条$/.test(s)),
    '历史：中文记录数文案',
    zhCounts.join(',')
  );

  const sessions = SMOKE_DATA.trends.sessions.filter((session) => session.valid);
  const batterySwitch = sessions[2].start_ts - 1;
  const oldSessionID = `${sessions[1].start_ts}-${sessions[1].end_ts}`;
  const newSessionID = `${sessions[2].start_ts}-${sessions[2].end_ts}`;
  await page.evaluate(
    ({ since, oldId }) => {
      const evidence = window.__crData.json.evidence;
      evidence.battery_since = since;
      evidence.battery_epoch = '#2';
      evidence.status = 'learning';
      delete evidence.value_mah;
      delete evidence.source;
      delete evidence.sample_count;
      delete evidence.updated_at;
      evidence.session_ids = [oldId];
    },
    { since: batterySwitch, oldId: oldSessionID }
  );
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  await page.click('#refresh');
  await page.waitForSelector('#refresh:not([disabled])');
  await page.click('#nav_health');
  await page.waitForSelector('#page_health.is-active');
  const switchedHealth = page.locator('#page_health');
  await switchedHealth.getByText('学习中', { exact: true }).waitFor();
  check(
    (await switchedHealth.locator('.health-evidence-source, .health-evidence-meta').count()) ===
      0 && (await switchedHealth.locator('.health-evidence-note').innerText()).includes('积累'),
    '换电池：估算依据说明学习中，不展示旧来源和时间'
  );
  await page.click('#nav_history');
  await page.waitForSelector('#page_history.is-active');
  check(
    (await page.locator('#page_history .tl-item').filter({ hasText: '4,510 mAh' }).count()) === 1,
    '换电池：历史仍保留旧会话'
  );
  await page.evaluate(
    ({ oldId, newId, end }) => {
      const evidence = window.__crData.json.evidence;
      evidence.status = 'ready';
      evidence.value_mah = 4500;
      evidence.source = 'counter';
      evidence.sample_count = 1;
      evidence.updated_at = end;
      evidence.session_ids = [oldId, newId];
    },
    { oldId: oldSessionID, newId: newSessionID, end: sessions[2].end_ts }
  );
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  await page.click('#refresh');
  await page.waitForSelector('#refresh:not([disabled])');
  await page.click('#nav_health');
  await page.waitForSelector('#page_health.is-active');
  await switchedHealth.locator('.health-evidence-source').waitFor();
  await switchedHealth.locator('.health-versions md-list-item[type=button] button').press('Enter');
  check(
    (await switchedHealth.locator('.health-version-list').innerText()).includes('#2') &&
      (await switchedHealth
        .locator('.health-evidence')
        .getByRole('button', { name: '查看对应会话' })
        .count()) === 0,
    '换电池：证据依据展示新档案版本且无会话按钮'
  );

  // 深色调色板：明暗必须从 --background 亮度推导，不能依赖 prefers-color-scheme
  //（无头浏览器默认 light，但宿主给的是深色板）。
  await page.request.get(base + '/__colors/dark');
  await page.evaluate(() => localStorage.setItem('cre_theme', 'my'));
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForSelector('#page_overview.is-active', { timeout: 15000 });
  await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'my');
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  await page.waitForFunction(
    () => document.documentElement.getAttribute('data-scheme') === 'dark',
    null,
    { timeout: 10000 }
  );
  check(true, '设置：取色明暗从深色调色板推导（不用 prefers-color-scheme）');
  const darkMyBg = await page.evaluate(() =>
    getComputedStyle(document.documentElement).getPropertyValue('--bg').trim()
  );
  check(darkMyBg === '#111318', '设置：深色取色主题背景', darkMyBg);
  check(
    (await page.evaluate(() => document.querySelector('meta[name="theme-color"]').content)) ===
      '#111318',
    '设置：深色取色主题色同步'
  );
  await shotView(page, 'my-dark-settings.png');
  const myDarkNav = await navStyle(page);
  check(
    myDarkNav.background === 'rgb(29, 32, 36)',
    '底栏：深色取色容器使用 surfaceContainer',
    myDarkNav.background
  );
  check(
    myDarkNav.indicator === 'rgb(63, 71, 89)',
    '底栏：深色取色指示器使用 secondaryContainer',
    myDarkNav.indicator
  );
  await shotView(page, 'my-dark-classic.png');
  await page.request.get(base + '/__colors/light');

  // Monochrome 调色板（issue #13）：宿主 --tertiary 纯黑、--secondary 深灰，按角色
  // 直接当图表颜色会融进卡片底；取色主题必须把 accent/系列 token 纠偏到可读对比度。
  await page.request.get(base + '/__colors/mono');
  await page.evaluate(() => {
    localStorage.setItem('cre_theme', 'my');
    localStorage.setItem('cre_amoled', '1');
  });
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForSelector('#page_overview.is-active', { timeout: 15000 });
  await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'my');
  await page.click('#nav_history');
  await page.waitForSelector('#page_history.is-active');
  await page.locator('#hist_mode_seg md-outlined-segmented-button').nth(1).click();
  await page.waitForSelector('#page_history .trend-wrap', { timeout: 15000 });
  await page.waitForFunction(() => {
    const hero = document.querySelectorAll('#page_history .trend-hero')[2];
    return hero && hero.querySelectorAll('svg rect').length > 0;
  });
  const monoContrast = await page.evaluate(() => {
    function parse(s) {
      s = String(s || '')
        .trim()
        .toLowerCase();
      if (s.charAt(0) === '#') {
        let h = s.slice(1);
        if (h.length === 3 || h.length === 4)
          h = h
            .split('')
            .map((c) => c + c)
            .join('');
        return [
          parseInt(h.slice(0, 2), 16),
          parseInt(h.slice(2, 4), 16),
          parseInt(h.slice(4, 6), 16),
        ];
      }
      const m = s.match(/rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)/);
      return m ? [+m[1], +m[2], +m[3]] : null;
    }
    function lin(v) {
      v = v / 255;
      return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
    }
    function lum(c) {
      return 0.2126 * lin(c[0]) + 0.7152 * lin(c[1]) + 0.0722 * lin(c[2]);
    }
    function ratio(a, b) {
      const ca = parse(a);
      const cb = parse(b);
      if (!ca || !cb) return null;
      const la = lum(ca);
      const lb = lum(cb);
      return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
    }
    const root = getComputedStyle(document.documentElement);
    const hero = document.querySelectorAll('#page_history .trend-hero')[2];
    const bar = hero.querySelector('svg rect');
    const card = getComputedStyle(hero).backgroundColor;
    const blue = root.getPropertyValue('--blue').trim();
    const dim = root.getPropertyValue('--chart-dim').trim();
    return {
      scheme: document.documentElement.getAttribute('data-scheme'),
      blue: blue,
      blueRatio: ratio(blue, card),
      card: card,
      fill: getComputedStyle(bar).fill,
      fillRatio: ratio(getComputedStyle(bar).fill, card),
      dim: dim,
      dimRatio: ratio(dim, card),
    };
  });
  check(monoContrast.scheme === 'dark', '取色：Monochrome 深色板推导', monoContrast.scheme);
  check(
    monoContrast.blueRatio != null && monoContrast.blueRatio >= 4.4,
    '取色：Monochrome 系列色对卡片可读',
    JSON.stringify(monoContrast)
  );
  check(
    monoContrast.fillRatio != null && monoContrast.fillRatio >= 4.4,
    '取色：Monochrome 会话柱不融进卡片底',
    JSON.stringify({
      fill: monoContrast.fill,
      card: monoContrast.card,
      ratio: monoContrast.fillRatio,
    })
  );
  // 低强调色由 --accent 朝 --card 混合到 3:1 下限：既拉开选中层次，又不把未选中柱压没。
  check(
    monoContrast.dimRatio != null && monoContrast.dimRatio >= 2.9 && monoContrast.dimRatio < 3.5,
    '取色：低强调色收敛到 3:1 下限',
    JSON.stringify({ dim: monoContrast.dim, ratio: monoContrast.dimRatio })
  );
  await shot(page, 'my-mono-trends.png');
  // 会话柱在首屏之外：滚到 Sessions 卡片再截一张，便于人工核对柱色。
  await appScrollTo(page, 760);
  await sleep(250);
  await shotNoScroll(page, 'my-mono-sessions.png');
  // 深色/AMOLED 下的选中态视觉核对：选中柱满色、其余柱淡化，且不再有高亮圈。
  const monoHero = page.locator('#page_history .trend-hero').nth(2);
  await monoHero.locator('rect.pt[data-i="1"]').dispatchEvent('click');
  await page.waitForFunction(
    () => {
      const el = document
        .querySelectorAll('#page_history .trend-hero')[2]
        .querySelector('.trend-det');
      return el && /SOC|电量/.test(el.textContent);
    },
    null,
    { timeout: 3000 }
  );
  const darkDim = await monoHero.locator('rect.bar[style*="chart-dim"]').count();
  check(darkDim === 2, '趋势：深色会话柱选中后其余用低强调色', String(darkDim));
  await monoHero.evaluate((el) => el.scrollIntoView({ block: 'center' }));
  await shotNoScroll(page, 'trends-session-dark.png');
  await monoHero.locator('rect.pt[data-i="1"]').dispatchEvent('click');
  await page.evaluate(() => localStorage.setItem('cre_amoled', '0'));
  await page.request.get(base + '/__colors/light');

  // 不支持取色的宿主（旧版本或缺调色板）：隐藏第 4 档，已存取色偏好降级回 auto。
  await page.request.get(base + '/__colors/off');
  await page.evaluate(() => localStorage.setItem('cre_theme', 'my'));
  await page.reload({ waitUntil: 'domcontentloaded' });
  await page.waitForSelector('#page_overview.is-active', { timeout: 15000 });
  await page.click('#nav_settings');
  await page.waitForSelector('#page_settings.is-active');
  await page.waitForFunction(
    () => document.querySelectorAll('#theme_seg md-select-option').length === 3,
    null,
    { timeout: 10000 }
  );
  check(true, '设置：无取色宿主不显示取色档');
  await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') !== 'my');
  check(true, '设置：无取色宿主降级回系统主题');
  await page.request.get(base + '/__colors/on');

  check(consoleErrors.length === 0, '控制台无报错', consoleErrors.join(' | '));
  check(external.length === 0, '无远程网络请求', external.join(' | '));

  await context.close();

  for (const lang of ['en', 'zh']) {
    const narrow = await browser.newContext({
      locale: lang === 'en' ? 'en-US' : 'zh-CN',
      viewport: { width: 320, height: 740 },
    });
    await narrow.addInitScript(HOST_STUB(SMOKE_DATA));
    await narrow.addInitScript((language) => {
      localStorage.setItem('cre_lang', language);
    }, lang);
    const narrowPage = await narrow.newPage();
    await narrowPage.goto(base + '/', { waitUntil: 'domcontentloaded' });
    await narrowPage.waitForSelector('#page_overview.is-active .charge-card');
    const narrowChargeFits = await narrowPage.locator('.charge-meta').evaluate((el) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      const bounds = el.getBoundingClientRect();
      return Array.from(range.getClientRects()).every((rect) => rect.right <= bounds.right + 1);
    });
    check(narrowChargeFits, `概览：${lang} 320px 不截断充满预估`);
    const overviewTab = narrowPage.locator('#nav_overview');
    for (let attempt = 0; attempt < 20; attempt++) {
      await narrowPage.keyboard.press('Tab');
      if (await overviewTab.evaluate((el) => el === document.activeElement)) break;
    }
    check(
      await overviewTab.evaluate(
        (el) =>
          document.activeElement === el &&
          el.shadowRoot.activeElement?.matches(':focus-visible') &&
          document.querySelector('#app').scrollLeft === 0
      ),
      `导航：${lang} Tab 跳过屏外页面且焦点可见`
    );
    await overviewTab.locator('[role=tab]').press('ArrowRight');
    await narrowPage.waitForSelector('#page_health.is-active');
    check(
      (await narrowPage.locator('#nav_health [role=tab]').getAttribute('aria-selected')) ===
        'true' && (await narrowPage.locator('section[role="tabpanel"][inert]').count()) === 3,
      `导航：${lang} 方向键切页，只有当前页可聚焦`
    );
    await narrowPage.evaluate(() => {
      window.__crData.json.evidence.sample_count = 158;
      window.__crData.json.est_age_sec = 14 * 86400;
    });
    await narrowPage.click('#nav_settings');
    await narrowPage.waitForSelector('#page_settings.is-active');
    await narrowPage.click('#refresh');
    await narrowPage.click('#nav_health');
    await narrowPage.waitForSelector('#page_health.is-active .health-archive .chart');
    await narrowPage.waitForFunction(() =>
      document.querySelector('.health-evidence-meta')?.textContent.includes('158')
    );
    const narrowHealthFits = await narrowPage
      .locator('#page_health :is(.health-evidence, .health-hero, .health-advanced)')
      .evaluateAll((cards) => cards.every((card) => card.scrollWidth <= card.clientWidth + 1));
    check(narrowHealthFits, `健康：${lang} 320px 容量、估算依据和观测无横向溢出`);
    const resultAlignment = await narrowPage
      .locator('.health-adv-result')
      .evaluateAll((results) =>
        results.every(
          (result) =>
            getComputedStyle(result).textAlign === 'right' &&
            (!result.children[1] || result.children[1].offsetTop > result.children[0].offsetTop)
        )
      );
    check(resultAlignment, `健康：${lang} 高级观测主值与说明分行右对齐`);
    await shot(narrowPage, `health-narrow-${lang}.png`);
    const explainLabels =
      lang === 'en'
        ? ['Fly & Chen', 'Lin et al.', 'Zhang et al.', 'He & Shin']
        : ['Fly 与 Chen', 'Lin 等', 'Zhang 等', 'He 与 Shin'];
    const observations = narrowPage.locator('#page_health .health-adv-row');
    for (const [index, source] of explainLabels.entries()) {
      const row = observations.nth(index);
      await row.locator('md-list-item[type=button] button').press('Enter');
      check(
        (await row.evaluate((el) => el.dataset.expanded === 'true')) &&
          (await row.locator('.health-adv-reference').innerText()).includes(source),
        `健康：${lang} 高级观测第 ${index + 1} 项可键盘展开且标注文献`
      );
      if (index < 3) await row.locator('md-list-item[type=button] button').press('Enter');
    }
    await observations.last().evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await shotNoScroll(narrowPage, `health-explainer-${lang}.png`);
    await narrowPage.click('#nav_settings');
    await narrowPage.waitForSelector('#page_settings.is-active');
    check(
      (
        await narrowPage.locator('[data-section="data"] > md-list-item[type=button]').innerText()
      ).trim() === (lang === 'en' ? 'App data' : '软件数据'),
      `设置：${lang} 软件数据标题`
    );
    await toggleSettingsGroup(narrowPage, 'device');
    const featureLayout = await narrowPage.locator('.set-feature-list').evaluate((list) => {
      const edge = list.getBoundingClientRect().right;
      return (
        list.children.length === 6 &&
        [...list.children].every(
          (item) =>
            item.getBoundingClientRect().right <= edge && item.scrollWidth <= item.clientWidth
        )
      );
    });
    check(featureLayout, `设置：${lang} 320px 六个支持项完整展示`);
    const physical = await narrowPage.locator('[data-field="dev_cells"]').innerText();
    const voltage = await narrowPage.locator('[data-field="dev_voltage"]').innerText();
    check(
      physical === (lang === 'en' ? 'Unknown' : '未知') &&
        voltage === (lang === 'en' ? 'Per-cell voltage' : '单芯电压'),
      `设置：${lang} 物理电芯未知与单芯电压分开展示`
    );
    await narrowPage.locator('[data-field="dev_cells"]').evaluate((el) => {
      el.scrollIntoView({ block: 'center' });
      el.closest('.page').scrollTop += 160;
    });
    await shotNoScroll(narrowPage, `settings-device-narrow-${lang}.png`);
    await narrowPage.click('#nav_history');
    await narrowPage.waitForSelector('#page_history.is-active');
    await narrowPage.locator('#hist_mode_seg md-outlined-segmented-button').nth(1).click();
    const capChart = narrowPage.locator('.trend-hero').first();
    const nextChart = narrowPage.locator('.trend-hero').nth(1);
    const chartPosition = (el) => el.offsetTop;
    await capChart.locator('.chart circle.pt').first().waitFor();
    await checkTrendNavigation(narrowPage);
    const nextChartTop = await nextChart.evaluate(chartPosition);
    // 等待采信点选中后关联入口启用，避免历史重新取数或关闭筛选时选中被清空。
    function selectAcceptedEvidence() {
      return narrowPage.waitForFunction(
        () => {
          const chart = document.querySelector('#page_history .trend-hero');
          if (chart?.querySelector('.trend-evidence:not([disabled])')) return true;
          chart
            ?.querySelector('.chart circle.pt[data-i]:not([data-rej])')
            ?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
          return false;
        },
        null,
        { timeout: 5000 }
      );
    }
    await selectAcceptedEvidence();
    check(
      (await nextChart.evaluate(chartPosition)) === nextChartTop,
      `趋势：${lang} 320px 选中后下方卡片位置稳定`
    );
    const rejected = capChart.locator('.evidence-toggle');
    await rejected.evaluate((el) => el.scrollIntoView({ block: 'center', inline: 'nearest' }));
    await rejected.click();
    const rejectedPoints = capChart.locator('.chart circle.pt[data-rej="1"]');
    await rejectedPoints.first().waitFor({ state: 'attached' });
    const expandedChartTop = await nextChart.evaluate(chartPosition);
    const detail = capChart.locator('.trend-det');
    for (const point of await rejectedPoints.all()) {
      const before = await detail.textContent();
      await point.dispatchEvent('click');
      await narrowPage.waitForFunction(
        (value) => document.querySelector('.trend-hero .trend-det')?.textContent !== value,
        before,
        { timeout: 3000 }
      );
      const readout = await detail.textContent();
      const top = await nextChart.evaluate(chartPosition);
      check(
        /mAh/.test(readout) && top === expandedChartTop,
        `趋势：${lang} 320px 未采信读数不推移下方卡片`,
        `${expandedChartTop} → ${top} · ${readout}`
      );
    }
    await rejected.click();
    await capChart.locator('.chart circle.pt[data-rej="1"]').first().waitFor({ state: 'detached' });
    await capChart.locator('.trend-evidence[disabled]').waitFor({ state: 'attached' });
    await selectAcceptedEvidence();
    const evidenceButton = capChart.locator('.trend-evidence:not([disabled])');
    const evidenceStyle = await evidenceButton.evaluate((el) => {
      const touch = el.shadowRoot.querySelector('.touch');
      return {
        upstream: el.localName === 'md-outlined-button',
        height: touch.getBoundingClientRect().height,
        fits: el.scrollWidth <= el.clientWidth,
      };
    });
    check(
      evidenceStyle.upstream && evidenceStyle.height >= 44 && evidenceStyle.fits,
      `历史：${lang} 关联会话使用官方描边按钮及触控区`,
      JSON.stringify(evidenceStyle)
    );
    await evidenceButton.dispatchEvent('click');
    const session = narrowPage.locator('md-dialog.sd-sheet[open]');
    await session.locator('md-slider.sd-scrubber input').waitFor();
    check(
      (await session.locator('.sd-screen-summary').innerText()) ===
        (lang === 'en' ? 'On 45 s · Not covered 15 s' : '亮屏 45 秒 · 未覆盖 15 秒'),
      `会话：${lang} 屏幕覆盖范围使用当前语言显示`
    );
    const sheetStyle = await session.evaluate((el) => ({
      viewport: document.documentElement.clientWidth,
      width: el.shadowRoot.querySelector('dialog').getBoundingClientRect().width,
      scrollOverflow:
        el.querySelector('.sd-scroll').scrollWidth > el.querySelector('.sd-scroll').clientWidth,
    }));
    check(
      sheetStyle.width <= sheetStyle.viewport &&
        !sheetStyle.scrollOverflow &&
        (await narrowPage.locator('md-dialog.sd-sheet').count()) === 1,
      `会话：${lang} 320px Material Web 对话框无溢出`,
      JSON.stringify(sheetStyle)
    );
    // 全局 `*{margin:0;padding:0}` 会压过 md-dialog 的 ::slotted 内边距；
    // 槽位元素必须自己补回来，否则内容贴边、右侧读数被圆角裁掉。
    const sheetPadding = await session.evaluate((el) => {
      const dialog = el.shadowRoot.querySelector('dialog').getBoundingClientRect();
      const toolbar = el.querySelector('.sd-toolbar');
      const scroll = el.querySelector('.sd-scroll');
      const close = el.querySelector('.sd-close').getBoundingClientRect();
      return {
        toolbar: getComputedStyle(toolbar).paddingLeft,
        scroll: getComputedStyle(scroll).paddingLeft,
        closeRightGap: Math.round(dialog.right - close.right),
      };
    });
    check(
      sheetPadding.toolbar === '24px' &&
        sheetPadding.scroll === '24px' &&
        sheetPadding.closeRightGap >= 16,
      `会话：${lang} 对话框槽位内边距与关闭按钮贴右`,
      JSON.stringify(sheetPadding)
    );
    // 刻度文字在轨道左侧刻度列（图内不写文字），窄屏仍是 12px。
    const firstAxis = session.locator('.sd-track-scale span').first();
    const narrowAxisSize = await firstAxis.evaluate((el) =>
      parseFloat(getComputedStyle(el).fontSize)
    );
    check(Math.abs(narrowAxisSize - 12) < 0.2, `会话：${lang} 窄屏刻度为 12px`);
    const slider = session.locator('md-slider.sd-scrubber input');
    await checkSampleNavigation(session);
    await slider.press('ArrowLeft');
    check(
      (await session.locator('.sd-sample-position').innerText()) === '4 / 5',
      `会话：${lang} 官方采样滑块支持键盘操作`
    );
    await session
      .locator('dialog')
      .screenshot({ path: join(SHOTS, `session-curves-narrow-${lang}.png`) });
    if (lang === 'en') {
      await narrowPage.setViewportSize({ width: 844, height: 390 });
      await narrowPage.addStyleTag({
        content:
          ':root{--safe-area-inset-left:48px;--safe-area-inset-right:28px;--safe-area-inset-bottom:48px}',
      });
      await narrowPage.waitForFunction(() => {
        const label = document.querySelector('.sd-track-scale span');
        return Math.abs(parseFloat(getComputedStyle(label).fontSize) - 12) < 0.2;
      });
      const padding = await session.locator('.sd-scroll').evaluate((el) => {
        const style = getComputedStyle(el);
        return [style.paddingLeft, style.paddingRight, style.paddingBottom].join('/');
      });
      check(padding === '72px/52px/72px', '会话：横屏刻度为 12px 且内容避开三侧安全区', padding);
    }
    await session.locator('.sd-close').click();
    await session.waitFor({ state: 'hidden' });
    await narrow.close();
  }

  // 普通浏览器（无 ksu）：必须显示 gate 页而不是白屏
  const gateCtx = await browser.newContext({
    locale: 'en-US',
    viewport: { width: 390, height: 844 },
  });
  const gatePage = await gateCtx.newPage();
  const gateErrors = [];
  gatePage.on('pageerror', (e) => gateErrors.push(String(e)));
  await gatePage.goto(base + '/', { waitUntil: 'domcontentloaded' });
  await gatePage.waitForSelector('.gate', { timeout: 10000 });
  check((await gatePage.locator('.gate-title').innerText()).length > 0, '无宿主：显示 gate 页');
  check((await gatePage.locator('#page_overview').count()) === 0, '无宿主：不渲染数据页');
  await shot(gatePage, 'gate.png');
  check(gateErrors.length === 0, 'gate 页无 JS 报错', gateErrors.join(' | '));
  await gateCtx.close();
} finally {
  await browser.close();
  server.close();
}

if (failures.length) {
  console.error(`\n${failures.length} 项失败：${failures.join('、')}`);
  process.exit(1);
}
console.log(`\n冒烟检查通过，截图在 ${SHOTS}`);
