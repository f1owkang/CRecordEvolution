import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { createCollapsingTopbar } from './ui/collapsingTopbar.js';
import { createSnapRestore } from './ui/snapRestore.js';

function usePagerNavigation(initialPage, onPageChange) {
  const [page, setPage] = useState(initialPage);
  const navigation = useRef(null);
  const onChange = useRef(onPageChange);
  onChange.current = onPageChange;

  useLayoutEffect(function () {
    const app = document.getElementById('app');
    const pages = Array.from(app.querySelectorAll('#pager-track > .page'));
    const lastPage = pages.length - 1;
    const titles = document.getElementById('titleTrack');
    const titleItems = titles.children;
    const motion = window.matchMedia?.('(prefers-reduced-motion: reduce)') || {};
    const topbar = createCollapsingTopbar(app, pages, motion);
    const snap = createSnapRestore(app);
    let active = Math.min(lastPage, initialPage);
    let shown;
    let lastProgress;
    let settle = 0;
    let spring = 0;
    let dragging = false;
    let touching = false;

    function width() {
      return app.clientWidth || 1;
    }

    function limit(progress) {
      return Math.max(0, Math.min(lastPage, progress));
    }

    function readProgress() {
      return limit(app.scrollLeft / width());
    }

    function atPage(next) {
      // 浏览器可把小数页宽累积到吸附位置，clientWidth 则是取整后的值。
      return Math.abs(app.scrollLeft - next * width()) <= 2;
    }

    // 视觉跟随 pager 的实际位置；页面激活、读屏选中态和取数等到停稳。
    function syncChrome() {
      const progress = readProgress();
      if (progress === lastProgress) return;
      lastProgress = progress;
      if (!spring) navigation.indicator?.follow(progress);
      topbar.sync(progress);
      titles.style.transform = 'translate3d(' + -progress * 25 + '%,0,0)';
      for (let i = 0; i < titleItems.length; i++) {
        titleItems[i].style.opacity = String(Math.max(0, 1 - Math.abs(progress - i)));
      }
      const nearest = Math.round(progress);
      if (nearest !== shown) {
        // 界面风格可在运行时切换，底栏节点会换成另一套；每次按当前 DOM 取引用。
        const tabs = document.querySelectorAll('.dock .navitem');
        const hxTabs = document.querySelectorAll('.dock .hx-nav-btn');
        const navigationBar = document.querySelector('.dock md-navigation-bar');
        tabs[shown]?.classList.remove('is-active');
        tabs[nearest]?.classList.add('is-active');
        for (let i = 0; i < hxTabs.length; i++) {
          hxTabs[i].setAttribute('aria-selected', i === nearest ? 'true' : 'false');
        }
        if (navigationBar) navigationBar.activeIndex = nearest;
        shown = nearest;
      }
    }

    function commit(next) {
      if (next === active) return;
      active = next;
      setPage(next);
      onChange.current(next);
    }

    function clearSettle() {
      clearTimeout(settle);
      settle = 0;
    }

    function onScroll() {
      syncChrome();
      clearSettle();
      if (spring || dragging || touching) return;
      settle = setTimeout(function () {
        settle = 0;
        const next = Math.round(readProgress());
        if (atPage(next)) commit(next);
      }, 90);
    }

    function cancelSpring() {
      if (spring) cancelAnimationFrame(spring);
      spring = 0;
    }

    function animateTo(next) {
      navigation.indicator?.select(next);
      clearSettle();
      cancelSpring();
      snap.suspend();
      let x = app.scrollLeft;
      let v = 0;
      let last = performance.now();

      function finish(target) {
        app.scrollLeft = target;
        syncChrome();
        spring = 0;
        snap.restore();
        commit(next);
      }

      // 翻页弹簧：stiffness 322.2、damping 32.31、mass 1。
      function step(now) {
        const target = next * width();
        let dt = Math.min(0.032, Math.max(0, (now - last) / 1000));
        last = now;
        while (dt > 0) {
          const h = Math.min(1 / 240, dt);
          const a = -322.2 * (x - target) - 32.31 * v;
          v += a * h;
          x += v * h;
          dt -= h;
        }
        if (motion.matches || (Math.abs(x - target) < 0.5 && Math.abs(v) < 8)) {
          finish(target);
          return;
        }
        app.scrollLeft = x;
        // 同一帧同步标题和指示器，避免等程序滚动的下一次 scroll 事件。
        syncChrome();
        spring = requestAnimationFrame(step);
      }

      const target = next * width();
      if (motion.matches || Math.abs(target - x) < 1) finish(target);
      else spring = requestAnimationFrame(step);
    }

    function goTo(next) {
      if (dragging) return;
      if (!spring && next === active && atPage(next)) {
        pages[next].scrollTo({ top: 0, behavior: motion.matches ? 'instant' : 'smooth' });
        return;
      }
      animateTo(next);
    }

    function startDrag() {
      clearSettle();
      cancelSpring();
      dragging = true;
      snap.suspend();
      return readProgress();
    }

    function dragTo(progress) {
      app.scrollLeft = limit(progress) * width();
      syncChrome();
    }

    function endDrag(progress, cancelled) {
      dragging = false;
      animateTo(cancelled ? active : Math.round(limit(progress)));
    }

    function interruptSpring() {
      if (!spring) return;
      cancelSpring();
      navigation.indicator?.follow(readProgress());
      snap.restore();
      onScroll();
    }

    function onTouchStart() {
      touching = true;
      clearSettle();
      interruptSpring();
    }

    function onTouchEnd(event) {
      touching = event.touches.length > 0;
      onScroll();
    }

    navigation.current = { goTo, startDrag, dragTo, endDrag };
    if (active > 0) {
      snap.suspend();
      app.scrollLeft = active * width();
      snap.restore();
    }
    onScroll();
    app.addEventListener('scroll', onScroll, { passive: true });
    app.addEventListener('pointerdown', interruptSpring, { passive: true });
    app.addEventListener('wheel', interruptSpring, { passive: true });
    app.addEventListener('touchstart', onTouchStart, { passive: true });
    app.addEventListener('touchend', onTouchEnd, { passive: true });
    app.addEventListener('touchcancel', onTouchEnd, { passive: true });
    window.addEventListener('resize', onScroll);
    return function () {
      app.removeEventListener('scroll', onScroll);
      app.removeEventListener('pointerdown', interruptSpring);
      app.removeEventListener('wheel', interruptSpring);
      app.removeEventListener('touchstart', onTouchStart);
      app.removeEventListener('touchend', onTouchEnd);
      app.removeEventListener('touchcancel', onTouchEnd);
      window.removeEventListener('resize', onScroll);
      navigation.current = null;
      clearSettle();
      cancelSpring();
      snap.restore();
      topbar.destroy();
    };
  }, []);

  return { page, navigation };
}

export { usePagerNavigation };
