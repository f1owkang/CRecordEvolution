import assert from 'node:assert/strict';

export async function checkTrendNavigation(page) {
  const heroes = page.locator('#page_history .trend-hero');
  const labels = heroes.first().locator('.chart svg text');
  await labels.first().waitFor();
  const sizes = await labels.evaluateAll((nodes) =>
    nodes.map((el) => parseFloat(getComputedStyle(el).fontSize) * el.getScreenCTM().d)
  );
  assert.ok(
    sizes.every((size) => size >= 11.9),
    `窄屏容量刻度过小 ${sizes}`
  );

  const bars = heroes.nth(2);
  const chart = bars.locator('.chart');
  const readout = bars.locator('.trend-det');
  const hint = await readout.textContent();
  for (const [edge, step] of [
    ['Home', 'ArrowLeft'],
    ['End', 'ArrowRight'],
  ]) {
    await chart.press(edge);
    const text = await readout.textContent();
    assert.notEqual(text, hint);
    await chart.press(step);
    assert.equal(await readout.textContent(), text, `${step} 在边界应保留当前柱`);
    await chart.press('Escape');
    assert.equal(await readout.textContent(), hint);
  }
}

export async function checkSampleNavigation(sheet) {
  const power = sheet.locator('[data-series="power_w"] .chart');
  const position = sheet.locator('.sd-sample-position');
  await sheet.locator('[data-series="cap"] .chart').press('Home');
  assert.equal(await position.innerText(), '1 / 5');
  await power.press('ArrowLeft');
  assert.equal(await position.innerText(), '1 / 5');
  await power.press('ArrowRight');
  assert.equal(await position.innerText(), '2 / 5', '首个功率缺测点应移动到相邻有效点');
  await power.press('End');
  const slider = sheet.locator('input[type="range"]');
  await slider.press('ArrowLeft');
  assert.equal(await position.innerText(), '4 / 5');
  const progress = () => slider.evaluate((el) => (el.valueAsNumber - el.min) / (el.max - el.min));
  const ratio = await progress();
  assert.ok(Math.abs(ratio - 0.9) < 0.001, `第 54 秒应位于 60 秒时间轴的 90%，实际为 ${ratio}`);
  const box = await slider.boundingBox();
  const page = slider.page();
  await page.mouse.click(box.x + box.width * 0.98, box.y + box.height / 2);
  assert.equal(await position.innerText(), '5 / 5', '点击轨道末端应选中最后一个采样');
  await page.mouse.click(box.x + box.width * 0.86, box.y + box.height / 2);
  assert.equal(await position.innerText(), '4 / 5');
  assert.equal(await progress(), ratio, '吸附到相同采样点时手柄应回到该点的时间位置');
  await slider.press('End');
  const layout = await sheet.locator('.sd-charts').evaluate((root) => {
    const box = (selector) => root.querySelector(selector).getBoundingClientRect();
    const plot = box('.sd-track-plot');
    const strip = box('.sd-screen-strip');
    const range = box('.sd-time-range');
    return {
      start: strip.left - (plot.left + plot.width * 0.05),
      end: strip.right - (plot.right - plot.width * 0.05),
      rangeStart: range.left - (plot.left + plot.width * 0.05),
      rangeEnd: range.right - (plot.right - plot.width * 0.05),
      heights: [...root.querySelectorAll('.sd-time-range span')].map((el) => el.offsetHeight),
    };
  });
  for (const key of ['start', 'end', 'rangeStart', 'rangeEnd']) {
    assert.ok(Math.abs(layout[key]) < 2, `${key} 未对齐 ${JSON.stringify(layout)}`);
  }
  assert.ok(
    layout.heights.every((height) => height <= 24),
    JSON.stringify(layout)
  );
}
