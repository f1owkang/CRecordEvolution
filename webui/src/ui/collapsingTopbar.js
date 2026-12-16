const COLLAPSE_RANGE = 72;
const BG_END = 0.58;
const TITLE_END_SCALE = 20 / 28;
const TITLE_END_Y = -39;
// HyperOS 使用更高的紧凑栏与更小的缩放，并让折叠量按时间常数平滑收敛。
const HX_BG_END = 0.64;
const HX_TITLE_END_SCALE = 24 / 28;
const HX_TITLE_END_Y = -36;
const SMOOTH_TAU = 0.075;

function createCollapsingTopbar(app, pages, reducedMotion) {
  const bg = app.querySelector('.topbar-bg');
  const titles = app.querySelector('.topbar-titles');
  const root = document.documentElement;
  let progress = 0;
  let raf = 0;
  let collapse;
  let painted;
  let paintedHyper;
  let scrolled;
  let lastTime = 0;

  function paint(next, hyper) {
    const bgScale = 1 + ((hyper ? HX_BG_END : BG_END) - 1) * next;
    const titleScale = 1 + ((hyper ? HX_TITLE_END_SCALE : TITLE_END_SCALE) - 1) * next;
    const titleY = (hyper ? HX_TITLE_END_Y : TITLE_END_Y) * next;
    bg.style.transform = 'scale3d(1,' + bgScale + ',1)';
    titles.style.transform = 'translate3d(0,' + titleY + 'px,0) scale(' + titleScale + ')';
  }

  function frame(now) {
    raf = 0;
    const hyper = root.getAttribute('data-style') === 'hyperos';
    const from = Math.floor(progress);
    const fraction = progress - from;
    const start = pages[from].scrollTop;
    const end = fraction > 0 ? pages[from + 1].scrollTop : start;
    const isScrolled = (fraction < 0.5 ? start : end) > 2;
    if (isScrolled !== scrolled) {
      scrolled = isScrolled;
      root.setAttribute('data-scrolled', isScrolled ? '1' : '0');
    }
    // 相邻页各保留自己的垂直滚动位置，横滑时插值两个已限制范围的折叠量。
    const startCollapse = Math.max(0, Math.min(1, start / COLLAPSE_RANGE));
    const endCollapse = Math.max(0, Math.min(1, end / COLLAPSE_RANGE));
    const reduced = Boolean(reducedMotion.matches);
    const target = reduced ? 1 : startCollapse + (endCollapse - startCollapse) * fraction;
    let dt = (now - lastTime) / 1000;
    if (!(dt > 0) || dt > 0.1) dt = 1 / 60;
    dt = Math.min(dt, 0.032);
    lastTime = now;
    if (collapse === undefined || !hyper || reduced) collapse = target;
    else collapse += (target - collapse) * (1 - Math.exp(-dt / SMOOTH_TAU));
    if (Math.abs(target - collapse) < 0.0015) collapse = target;
    if (collapse !== painted || hyper !== paintedHyper) {
      painted = collapse;
      paintedHyper = hyper;
      paint(collapse, hyper);
    }
    if (collapse !== target) raf = requestAnimationFrame(frame);
  }

  function sync(nextProgress) {
    progress = nextProgress;
    const reduced = Boolean(reducedMotion.matches);
    if (root.getAttribute('data-style') !== 'hyperos' || reduced) {
      if (raf) cancelAnimationFrame(raf);
      frame(performance.now());
    } else {
      schedule();
    }
  }

  function schedule() {
    if (raf) return;
    raf = requestAnimationFrame(frame);
  }

  for (const page of pages) page.addEventListener('scroll', schedule, { passive: true });
  if (reducedMotion.addEventListener) reducedMotion.addEventListener('change', schedule);
  else if (reducedMotion.addListener) reducedMotion.addListener(schedule);
  const styleObserver =
    typeof MutationObserver === 'function' ? new MutationObserver(schedule) : null;
  styleObserver?.observe(root, { attributes: true, attributeFilter: ['data-style'] });

  function destroy() {
    for (const page of pages) page.removeEventListener('scroll', schedule);
    if (reducedMotion.removeEventListener) reducedMotion.removeEventListener('change', schedule);
    else if (reducedMotion.removeListener) reducedMotion.removeListener(schedule);
    styleObserver?.disconnect();
    if (raf) cancelAnimationFrame(raf);
  }

  return { sync, destroy };
}

export { createCollapsingTopbar };
