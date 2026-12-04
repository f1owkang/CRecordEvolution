const COLLAPSE_RANGE = 72;
const BG_END = 0.58;
const TITLE_END_SCALE = 20 / 28;
const TITLE_END_Y = -39;

function createCollapsingTopbar(app, pages, reducedMotion) {
  const bg = app.querySelector('.topbar-bg');
  const titles = app.querySelector('.topbar-titles');
  const root = document.documentElement;
  let progress = 0;
  let raf = 0;
  let collapse;
  let scrolled;

  function render() {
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
    const next = reducedMotion.matches
      ? 1
      : startCollapse + (endCollapse - startCollapse) * fraction;
    if (next === collapse) return;
    collapse = next;
    const bgScale = 1 + (BG_END - 1) * collapse;
    const titleScale = 1 + (TITLE_END_SCALE - 1) * collapse;
    bg.style.transform = 'scale3d(1,' + bgScale + ',1)';
    titles.style.transform =
      'translate3d(0,' + TITLE_END_Y * collapse + 'px,0) scale(' + titleScale + ')';
  }

  function sync(nextProgress) {
    progress = nextProgress;
    render();
  }

  function schedule() {
    if (!raf) {
      raf = requestAnimationFrame(function () {
        raf = 0;
        render();
      });
    }
  }

  for (const page of pages) page.addEventListener('scroll', schedule, { passive: true });
  if (reducedMotion.addEventListener) reducedMotion.addEventListener('change', schedule);
  else if (reducedMotion.addListener) reducedMotion.addListener(schedule);

  function destroy() {
    for (const page of pages) page.removeEventListener('scroll', schedule);
    if (reducedMotion.removeEventListener) reducedMotion.removeEventListener('change', schedule);
    else if (reducedMotion.removeListener) reducedMotion.removeListener(schedule);
    if (raf) cancelAnimationFrame(raf);
  }

  return { sync, destroy };
}

export { createCollapsingTopbar };
