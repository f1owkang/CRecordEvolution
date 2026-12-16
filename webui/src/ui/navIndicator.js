// 坐标以单个标签的宽度为单位，横竖屏切换时无需重测动画位置。
export function createNavIndicator(bar, initial) {
  const thumb = bar.querySelector('.hx-nav-indicator');
  const tabs = bar.querySelectorAll('.hx-nav-btn');
  const motion = window.matchMedia('(prefers-reduced-motion: reduce)');
  let left = initial;
  let right = initial;
  let leftSpeed = 0;
  let rightSpeed = 0;
  let target = initial;
  let frame = 0;
  let last = 0;
  let pressed = null;

  function paint() {
    thumb.style.transform = `translateX(${left * 100}%) scaleX(${1 + right - left})`;
  }

  function stop() {
    cancelAnimationFrame(frame);
    frame = 0;
  }

  function snap(value) {
    stop();
    left = right = target = value;
    leftSpeed = rightSpeed = 0;
    paint();
  }

  function step(now) {
    let dt = Math.max(0, Math.min(now - last, 48)) / 1000;
    last = now;
    // 前缘先行，后缘稍慢。限制伸长量，跨多页时仍能看清目标。
    while (dt > 0) {
      const h = Math.min(dt, 1 / 240);
      const l = target < left ? 45 : 30;
      const r = target > right ? 45 : 30;
      leftSpeed += h * (l * l * (target - left) - 1.8 * l * leftSpeed);
      rightSpeed += h * (r * r * (target - right) - 1.8 * r * rightSpeed);
      left = Math.max(0, Math.min(tabs.length - 1, left + h * leftSpeed));
      right = Math.max(left, Math.min(tabs.length - 1, right + h * rightSpeed));
      if (right - left > 0.32) {
        if (target > left) left = right - 0.32;
        else right = left + 0.32;
      }
      dt -= h;
    }
    if (
      Math.max(Math.abs(left - target), Math.abs(right - target)) < 0.002 &&
      Math.max(Math.abs(leftSpeed), Math.abs(rightSpeed)) < 0.1
    ) {
      snap(target);
      return;
    }
    paint();
    frame = requestAnimationFrame(step);
  }

  function select(value) {
    if (motion.matches) return snap(value);
    target = value;
    if (frame) return;
    last = performance.now();
    frame = requestAnimationFrame(step);
  }

  function press(x, bounds) {
    const value = Math.max(0, Math.min(tabs.length - 1, (x - bounds.left) / bounds.width - 0.5));
    const tab = tabs[Math.round(value)];
    if (pressed !== tab) {
      pressed?.removeAttribute('data-pressed');
      pressed = tab;
      tab.setAttribute('data-pressed', '');
      bar.setAttribute('data-press', '');
    }
    select(value);
    return value;
  }

  function release() {
    pressed?.removeAttribute('data-pressed');
    pressed = null;
    bar.removeAttribute('data-press');
    select(
      Math.max(
        0,
        Array.from(tabs).findIndex((tab) => tab.getAttribute('aria-selected') === 'true')
      )
    );
  }

  paint();
  return {
    press,
    release,
    select,
    stop,
    follow(value) {
      if (!pressed) snap(value);
    },
  };
}
