import assert from 'node:assert/strict';
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { ROOT } from './lib/root.mjs';
import { createSmokeServer, HOST_STUB, launch, SMOKE_DATA } from './lib/smoke-host.mjs';
import { checkSampleNavigation, checkTrendNavigation } from './lib/chart-checks.mjs';

const shots = join(ROOT, 'artifacts', 'smoke', 'hyperos');
mkdirSync(shots, { recursive: true });
const server = createSmokeServer(join(ROOT, 'webroot'));
const browser = await launch();

async function checkLayout(page, name) {
  const panel = page.locator('.page.is-active');
  assert.equal(await panel.evaluate((el) => el.scrollWidth > el.clientWidth + 1), false, name);
  assert.ok(
    await page.evaluate(() => {
      const dock = document.querySelector('.dock-inner').getBoundingClientRect();
      const tabs = [...document.querySelectorAll('.hx-nav-btn')];
      return (
        dock.left >= 16 &&
        dock.right <= innerWidth - 16 &&
        dock.bottom <= innerHeight - 12 &&
        tabs.length === 4 &&
        tabs.every((tab) => tab.offsetHeight >= 48 && tab.offsetWidth >= 48) &&
        !document.elementFromPoint(4, dock.top + 24)?.closest('.dock')
      );
    }),
    `${name} 悬浮底栏边距和命中区域`
  );
  const icons = await page.locator('.hx-nav-btn .icon').evaluateAll((nodes) =>
    nodes.map((node) => {
      const css = getComputedStyle(node);
      const variant = css.getPropertyValue('--hx-icon').trim();
      return css.maskImage === variant ? css.maskImage : '';
    })
  );
  assert.ok(
    new Set(icons).size === 4 && icons.every((icon) => icon.includes('data:image/svg+xml')),
    `${name} 四个图标均为离线线框资源`
  );
  await page.waitForFunction(() => {
    const indicator = document.querySelector('.hx-nav-indicator').getBoundingClientRect();
    const active = document
      .querySelector('.hx-nav-btn[aria-selected=true]')
      .getBoundingClientRect();
    return (
      indicator.height === 48 &&
      Math.abs(indicator.left - active.left) < 0.5 &&
      Math.abs(indicator.right - active.right) < 0.5
    );
  });
  await page.screenshot({ path: join(shots, `${name}.png`), animations: 'disabled' });
}

async function visit(page, id) {
  await page.locator(`#nav_${id}`).click();
  await page.locator(`#page_${id}.is-active`).waitFor();
}

async function choose(page, id, value) {
  const trigger = page.locator(`#${id}`);
  await trigger.evaluate((el) => el.scrollIntoView({ block: 'center', inline: 'nearest' }));
  await trigger.click();
  const option = page.locator(`[role="listbox"] [role="option"][data-value="${value}"]`);
  await option.click();
  await option.waitFor({ state: 'hidden' });
}

async function checkSwitch(page) {
  const toggle = page.locator('#amoled_seg');
  await toggle.scrollIntoViewIfNeeded();
  const { x, y, width, height } = await toggle.boundingBox();
  assert.deepEqual([width, height], [49, 28]);
  const drag = async (from, to) => {
    await page.mouse.move(x + from, y + height / 2);
    await page.mouse.down();
    await page.mouse.move(x + to, y + height / 2, { steps: 8 });
    await page.mouse.up();
  };
  await drag(6, 14);
  assert.equal(await toggle.isChecked(), false);
  await drag(6, width - 5);
  assert.equal(await toggle.isChecked(), true);
  await drag(width - 6, width - 24);
  assert.equal(await toggle.isChecked(), false);
  await toggle.press('Space');
  assert.equal(await toggle.isChecked(), true);
  await drag(width - 6, 6);
  assert.equal(await toggle.isChecked(), false);
}

async function checkStyle(width, height, locale, colorScheme) {
  const context = await browser.newContext({
    viewport: { width, height },
    locale,
    colorScheme,
    isMobile: true,
    hasTouch: true,
    reducedMotion: width === 320 ? 'reduce' : 'no-preference',
  });
  await context.addInitScript(HOST_STUB(SMOKE_DATA));
  await context.addInitScript(() => {
    if (!sessionStorage.getItem('initialized')) {
      localStorage.setItem('cre_style', 'hyperos');
      sessionStorage.setItem('initialized', '1');
    }
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('response', (response) => {
    if (response.status() >= 400) errors.push(response.url());
  });
  page.setDefaultTimeout(5000);
  const name = `${width}-${locale}-${colorScheme}`;
  try {
    await page.goto(`http://127.0.0.1:${server.address().port}/`);
    await page.locator('#page_overview .hero-line .unit').waitFor();
    assert.equal(await page.locator('html').getAttribute('data-style'), 'hyperos');
    assert.equal(await page.locator('.dock .navitem').count(), 4);
    assert.equal(
      await page.evaluate(() => !!customElements.get('md-outlined-card')),
      false,
      'HyperOS 首屏加载了 Material Web'
    );
    await checkLayout(page, `${name}-overview`);
    assert.ok(
      await page.evaluate(() => {
        const panel = document.querySelector('#page_overview');
        const root = document.documentElement;
        root.style.setProperty('--inset-bottom', '32px');
        panel.scrollTop = panel.scrollHeight;
        const nav = document.querySelector('.dock-inner').getBoundingClientRect();
        const end = panel.lastElementChild.getBoundingClientRect().bottom;
        panel.scrollTop = 0;
        root.style.removeProperty('--inset-bottom');
        return end <= nav.top - 8 && nav.bottom <= innerHeight - 44;
      }),
      `${name} 系统手势区和末行无遮挡`
    );
    assert.equal(await page.locator('.charge-level progress').evaluate((el) => el.value), 0.76);
    const firstTab = await page.locator('#nav_overview').boundingBox();
    const tabX = firstTab.x + firstTab.width / 2;
    const tabY = firstTab.y + firstTab.height / 2;
    if (width === 390) {
      const cdp = await context.newCDPSession(page);
      const touch = (type, x, y) =>
        cdp.send('Input.dispatchTouchEvent', {
          type,
          touchPoints: x == null ? [] : [{ x, y }],
        });
      await touch('touchStart', tabX, tabY);
      await touch('touchMove', tabX + 3 * firstTab.width, tabY);
      await touch('touchMove', tabX + firstTab.width, tabY);
      await page.locator('#nav_health[data-pressed]').waitFor();
      await page.waitForFunction(
        () =>
          document.querySelector('.hx-nav-indicator').getBoundingClientRect().left >
          document.querySelector('#nav_overview').getBoundingClientRect().right - 5
      );
      await touch('touchCancel');
      await page.waitForFunction(
        () =>
          !document.querySelector('.hx-nav[data-press]') &&
          Math.abs(
            document.querySelector('.hx-nav-indicator').getBoundingClientRect().left -
              document.querySelector('#nav_overview').getBoundingClientRect().left
          ) < 0.5
      );
      assert.equal(await page.locator('#app').evaluate((el) => el.scrollLeft), 0);
      await touch('touchStart', width * 0.85, 180);
      for (let step = 1; step <= 9; step++)
        await touch('touchMove', width * (0.85 - step * 0.07), 180);
      await page.waitForFunction(() => {
        const pager = document.querySelector('#app');
        const tab = document.querySelector('#nav_overview').getBoundingClientRect();
        const pos = document.querySelector('.hx-nav-indicator').getBoundingClientRect().left;
        return (
          pager.scrollLeft > 0 &&
          Math.abs(pos - tab.left - (tab.width * pager.scrollLeft) / pager.clientWidth) < 1
        );
      });
      await touch('touchEnd');
      await page.locator('#page_health.is-active').waitFor();
      await visit(page, 'overview');
      await cdp.detach();
    }
    await page.mouse.move(tabX, tabY);
    await page.mouse.down();
    await page.mouse.move(tabX + firstTab.width, tabY, { steps: 8 });
    await page.waitForFunction(() =>
      document.querySelector('#nav_health').hasAttribute('data-pressed')
    );
    assert.equal(await page.locator('#nav_overview').getAttribute('aria-selected'), 'true');
    assert.equal(await page.locator('#app').evaluate((el) => el.scrollLeft), 0);
    await page.mouse.up();
    await page.locator('#page_health.is-active').waitFor();
    assert.equal(await page.locator('#nav_health').getAttribute('aria-selected'), 'true');
    await page.locator('#page_health svg').first().waitFor();
    await page.locator('.health-channels th[scope=row]').nth(3).waitFor();
    const tracks = await page
      .locator('.health-channels progress')
      .evaluateAll((els) => els.map((el) => el.offsetWidth));
    assert.ok(tracks.length === 4 && tracks[0] > 0 && new Set(tracks).size === 1);
    await checkLayout(page, `${name}-health`);
    await visit(page, 'history');
    await page.locator('.tl-toggle').first().waitFor();
    await checkLayout(page, `${name}-history`);
    if (width === 320 && locale === 'en-US') {
      const rows = await page.locator('.tl-top').evaluateAll((nodes) =>
        nodes.slice(0, 2).map((row) => {
          const kind = row.querySelector('.tl-kind').getBoundingClientRect();
          const arrow = row.querySelector('.tl-row-chevron').getBoundingClientRect();
          return {
            offset: arrow.top + arrow.height / 2 - (kind.top + kind.height / 2),
            right: arrow.right,
          };
        })
      );
      assert.ok(
        rows.every((row) => Math.abs(row.offset) < 3),
        `箭头未与标题首行对齐 ${rows}`
      );
      assert.ok(Math.abs(rows[0].right - rows[1].right) < 1, `箭头未固定在尾部列 ${rows}`);
    }
    await page.locator('.tl-toggle').first().click();
    await page.locator('.tl-preview-graph svg').first().waitFor();
    await page.locator('.tl-preview').first().press('Enter');
    const sheet = page.locator('.sd-sheet[open]');
    await sheet.waitFor();
    const bounds = await sheet.boundingBox();
    assert.ok(bounds.width <= 640 && Math.abs(bounds.x + bounds.width / 2 - width / 2) < 2);
    assert.equal(await sheet.locator('.sd-track').count(), 5);
    assert.equal(
      await sheet.locator('.sd-track[data-series="power_w"] .sd-track-scale span').count(),
      3
    );
    assert.equal(await sheet.locator('.sd-crosshair').count(), 5);
    assert.equal(await sheet.locator('.sd-inspector .sd-screen-strip').count(), 1);
    const slider = sheet.locator('input[type=range]');
    await slider.press('Home');
    const start = await slider.inputValue();
    await slider.press('End');
    assert.notEqual(await slider.inputValue(), start);
    assert.equal(
      await sheet.locator('.sd-scroll').evaluate((el) => el.scrollWidth > el.clientWidth + 1),
      false
    );
    await page.screenshot({ path: join(shots, `${name}-session.png`), animations: 'disabled' });
    if (height === 390) {
      const plot = await sheet.locator('.sd-track-plot').first().boundingBox();
      assert.ok(plot.y + plot.height <= height, '横屏首屏应能查看完整的功率曲线');
    }
    if (width === 320) await checkSampleNavigation(sheet);
    if (width === 390) {
      const session = await context.newCDPSession(page);
      const box = await sheet.locator('.sd-grip').boundingBox();
      const finger = (type, dy) =>
        session.send('Input.dispatchTouchEvent', {
          type,
          touchPoints:
            dy == null ? [] : [{ x: box.x + box.width / 2, y: box.y + box.height / 2 + dy }],
        });
      await finger('touchStart', 0);
      for (let dy = 30; dy <= 300; dy += 30) await finger('touchMove', dy);
      await finger('touchEnd');
      await session.detach();
    } else await page.keyboard.press('Escape');
    await sheet.waitFor({ state: 'hidden' });
    await page.locator('#hist_mode_seg button').nth(1).tap();
    await page.locator('.trend-tile svg').first().waitFor();
    await checkLayout(page, `${name}-trends`);
    if (width === 320) await checkTrendNavigation(page);
    await visit(page, 'settings');
    await checkLayout(page, `${name}-settings`);
    if (width === 320 && locale === 'en-US') {
      const group = page.locator('details[data-section=data]');
      await group.locator('summary').press('Enter');
      await page.evaluate(
        () =>
          (window.__powerRails = [
            { rail: 'S2M_VDD_CPUCL2', subsystem: 'CPU', duration_ms: 2000, energy_uj: 12345 },
            {
              rail: 'S3M_VDD_GPU_LONG_NAME_2',
              subsystem: 'GPU',
              duration_ms: 2030,
              energy_uj: 2375000,
            },
          ])
      );
      await page.locator('#sample-power').click();
      const table = group.locator('table.power-rails');
      await table.locator('tbody tr').nth(1).waitFor({ timeout: 10000 });
      assert.deepEqual(await table.locator('td').allTextContents(), [
        '12.345',
        '2.00',
        '2375.000',
        '2.03',
      ]);
      assert.ok(
        await table.evaluate(
          (el) =>
            el.offsetWidth <= el.parentElement.clientWidth &&
            [...el.querySelectorAll('td')].every(
              (td) => getComputedStyle(td).textAlign === 'end' && td.scrollWidth <= td.clientWidth
            )
        )
      );
      await group.locator('summary').press('Space');
      await table.waitFor({ state: 'hidden' });
      await page.locator('#page_settings').evaluate((el) => (el.scrollTop = 0));
    }
    const theme = page.locator('#theme_seg');
    await theme.press('Enter');
    const list = page.getByRole('listbox');
    await list.waitFor();
    await page.keyboard.press('End');
    await page.screenshot({ path: join(shots, `${name}-menu.png`), animations: 'disabled' });
    const menu = await list.boundingBox();
    assert.ok(
      menu.x >= 0 &&
        menu.y >= 0 &&
        menu.x + menu.width <= width + 1 &&
        menu.y + menu.height <= height + 1
    );
    await page.keyboard.press('Escape');
    await list.waitFor({ state: 'hidden' });
    await page.locator('#theme_seg:focus').waitFor();
    await choose(page, 'theme_seg', 'dark');
    if (width === 390) await checkSwitch(page);
    await page.locator('#amoled_seg').click();
    await page.locator('html[data-black="1"]').waitFor();
    await choose(page, 'accent_seg', 'blue');
    // 电芯手动设置与 MD3 共用同一套模型：HyperOS 下拉写入后同样回读确认。
    if (width === 390 && locale === 'zh-CN') {
      const device = page.locator('details[data-section=device]');
      await device.locator('summary').press('Enter');
      await page.locator('#cells_physical_sel').waitFor();
      await choose(page, 'cells_physical_sel', '2');
      await page.waitForFunction(
        () => window.__crCommands.some((cmd) => cmd.includes('batteryd cells set 2')),
        null,
        { timeout: 5000 }
      );
      await page.waitForFunction(
        () =>
          document
            .querySelector('#page_settings [data-field="dev_physical_src"]')
            ?.textContent.trim() === '手动指定',
        null,
        { timeout: 5000 }
      );
      console.log('通过 HyperOS 电芯手动设置写入与回读');
    }
    await visit(page, 'overview');
    await checkLayout(page, `${name}-black`);
    await page.reload();
    await page
      .locator('html[data-style="hyperos"][data-black="1"] #page_overview .hero-line .unit')
      .waitFor();
    if (width === 390) {
      await visit(page, 'settings');
      await choose(page, 'style_seg', 'md3');
      await page.locator('md-navigation-bar').waitFor();
      await visit(page, 'settings');
      await page.locator('md-outlined-select#style_seg').click();
      await page.locator('#style_seg md-select-option[data-value="hyperos"]').click();
      await page.locator('html[data-style="hyperos"] #nav_overview').waitFor();
      await page.reload();
      await page.locator('html[data-style="hyperos"][data-black="1"] .hero-line .unit').waitFor();
      assert.equal(await page.evaluate(() => localStorage.getItem('cre_accent_mode')), 'blue');
    }
    assert.deepEqual(errors, []);
    console.log('通过', name);
  } finally {
    await context.close();
  }
}

try {
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  for (const args of [
    [390, 844, 'zh-CN', 'light'],
    [320, 680, 'en-US', 'dark'],
    [320, 680, 'zh-CN', 'light'],
    [844, 390, 'en-US', 'light'],
    [768, 1024, 'zh-CN', 'dark'],
  ])
    await checkStyle(...args);
  const fallback = await browser.newPage();
  await fallback.addInitScript(HOST_STUB(SMOKE_DATA));
  await fallback.addInitScript(() => localStorage.setItem('cre_style', 'hyperos'));
  await fallback.route('**/assets/hyperos-*.js', (route) => route.abort());
  await fallback.goto(`http://127.0.0.1:${server.address().port}/`);
  await fallback.locator('html[data-style="md3"] md-navigation-bar').waitFor({ timeout: 5000 });
  assert.equal(await fallback.evaluate(() => localStorage.getItem('cre_style')), 'hyperos');
  console.log('通过 HyperOS 资源缺失时使用 MD3 并保留原偏好');
} finally {
  await browser.close();
  server.close();
}
