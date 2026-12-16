import { useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { translate } from '../i18n.js';
import { useStyle, useTr } from './context.js';
import { Card } from './material.jsx';
import { createNavIndicator } from './navIndicator.js';

function Icon({ name, slot }) {
  return <span class={'icon icon-' + name} slot={slot} aria-hidden="true" />;
}

function ErrorBanner(props) {
  const { t, lang } = useTr();
  if (!props.err) return null;
  return (
    <section class="err" role="alert">
      {translate(lang, props.err.key, props.err.vars)}
    </section>
  );
}

function TopBar(props) {
  const { lang } = useTr();
  const titles = [
    'CRecord Evolution',
    translate(lang, 'page_health'),
    translate(lang, 'page_history'),
    translate(lang, 'page_settings'),
  ];
  return (
    <header class="topbar">
      <div class="topbar-status" aria-hidden="true" />
      <div class="topbar-bg" aria-hidden="true" />
      <div class="topbar-inner">
        <div class="topbar-titles">
          <div class="topbar-title-track" id="titleTrack">
            {titles.map(function (title, i) {
              return (
                <h1
                  key={i}
                  class="topbar-title"
                  id={props.page === i ? 'pageTitle' : null}
                  aria-hidden={props.page === i ? 'false' : 'true'}
                >
                  {title}
                </h1>
              );
            })}
          </div>
        </div>
      </div>
    </header>
  );
}

function Dock(props) {
  const { t, lang } = useTr();
  const style = useStyle();
  const innerRef = useRef(null);
  const { navigation } = props;
  const dragRef = useRef(null);
  const suppressClick = useRef(false);

  // 玻璃底栏只预览指示器，松手提交；Material 底栏直接带动页面。
  // 触摸走 touch 事件（Android WebView 更可靠），鼠标走 pointer 事件，避免两边重复。
  useLayoutEffect(
    function () {
      const inner = innerRef.current;
      if (!inner) return undefined;
      const glass = inner.querySelector('.hx-nav');
      const indicator = glass && createNavIndicator(glass, props.page);
      let clearClick = 0;

      function startDrag(x, id) {
        if (dragRef.current) return;
        clearTimeout(clearClick);
        suppressClick.current = false;
        dragRef.current = { id, x, moved: false };
        if (indicator) {
          const bounds = glass.querySelector('.navitem').getBoundingClientRect();
          dragRef.current.bounds = bounds;
          indicator.press(x, bounds);
        }
      }

      function moveDrag(x) {
        const drag = dragRef.current;
        const pager = navigation.current;
        if (!drag || !pager) return false;
        const dx = x - drag.x;
        if (!drag.moved) {
          if (Math.abs(dx) < 6) return false;
          if (!indicator) drag.startProgress = pager.startDrag();
          drag.moved = true;
          suppressClick.current = true;
        }
        if (indicator) {
          drag.progress = indicator.press(x, drag.bounds);
          return true;
        }
        // 一个 tab 的宽度对应一页：拖过一个 tab 的距离就翻一页，和原生的手感一致。
        drag.progress =
          drag.startProgress + dx / (inner.querySelector('.navitem')?.offsetWidth || 1);
        pager.dragTo(drag.progress);
        return true;
      }

      function settleDrag(cancelled) {
        const drag = dragRef.current;
        dragRef.current = null;
        if (drag) indicator?.release();
        if (!drag?.moved) return;
        if (indicator) {
          if (!cancelled) navigation.current?.endDrag(drag.progress, false);
        } else navigation.current?.endDrag(drag.progress, cancelled);
        clearClick = setTimeout(function () {
          suppressClick.current = false;
        }, 0);
      }

      function cancelDrag() {
        settleDrag(true);
      }

      function onPointerDown(event) {
        if (event.pointerType === 'touch') return;
        if (event.pointerType === 'mouse' && event.button !== 0) return;
        startDrag(event.clientX, event.pointerId);
      }

      function onPointerMove(event) {
        if (event.pointerType === 'touch') return;
        const drag = dragRef.current;
        if (!drag || drag.id !== event.pointerId) return;
        if (moveDrag(event.clientX)) event.preventDefault();
      }

      function onPointerUp(event) {
        if (event.pointerType === 'touch') return;
        const drag = dragRef.current;
        if (!drag || drag.id !== event.pointerId) return;
        settleDrag(false);
      }

      function onPointerCancel(event) {
        if (event.pointerType === 'touch') return;
        const drag = dragRef.current;
        if (!drag || drag.id !== event.pointerId) return;
        settleDrag(true);
      }

      function onTouchStart(event) {
        if (event.touches.length !== 1) return cancelDrag();
        startDrag(event.touches[0].clientX, 'touch');
      }

      function onTouchMove(event) {
        const drag = dragRef.current;
        if (!drag || drag.id !== 'touch' || event.touches.length !== 1) return;
        if (moveDrag(event.touches[0].clientX)) event.preventDefault();
      }

      function onTouchEnd(event) {
        const drag = dragRef.current;
        if (!drag || drag.id !== 'touch') return;
        // 只有真正拖动过才 preventDefault；普通点按必须保留 click，否则底栏不响应单击。
        if (drag.moved && event.cancelable) event.preventDefault();
        settleDrag(false);
      }

      function onTouchCancel() {
        const drag = dragRef.current;
        if (!drag || drag.id !== 'touch') return;
        settleDrag(true);
      }

      function onClickCapture(event) {
        if (!suppressClick.current) return;
        suppressClick.current = false;
        event.preventDefault();
        event.stopPropagation();
      }

      const bar = inner.querySelector('md-navigation-bar');
      if (indicator) navigation.indicator = indicator;
      const followPager = (event) => event.stopPropagation();
      bar?.addEventListener('navigation-tab-interaction', followPager, true);
      inner.addEventListener('pointerdown', onPointerDown);
      window.addEventListener('pointermove', onPointerMove, { passive: false });
      window.addEventListener('pointerup', onPointerUp);
      window.addEventListener('pointercancel', onPointerCancel);
      window.addEventListener('blur', cancelDrag);
      inner.addEventListener('touchstart', onTouchStart, { passive: true });
      inner.addEventListener('touchmove', onTouchMove, { passive: false });
      inner.addEventListener('touchend', onTouchEnd, { passive: false });
      inner.addEventListener('touchcancel', onTouchCancel, { passive: true });
      inner.addEventListener('click', onClickCapture, true);
      return function () {
        indicator?.stop();
        navigation.indicator = null;
        dragRef.current = null;
        suppressClick.current = false;
        bar?.removeEventListener('navigation-tab-interaction', followPager, true);
        inner.removeEventListener('pointerdown', onPointerDown);
        window.removeEventListener('pointermove', onPointerMove);
        window.removeEventListener('pointerup', onPointerUp);
        window.removeEventListener('pointercancel', onPointerCancel);
        window.removeEventListener('blur', cancelDrag);
        inner.removeEventListener('touchstart', onTouchStart);
        inner.removeEventListener('touchmove', onTouchMove);
        inner.removeEventListener('touchend', onTouchEnd);
        inner.removeEventListener('touchcancel', onTouchCancel);
        inner.removeEventListener('click', onClickCapture, true);
        clearTimeout(clearClick);
      };
    },
    [style]
  );

  const items = [
    { id: 'overview', label: 'nav_overview' },
    { id: 'health', label: 'nav_health' },
    { id: 'history', label: 'nav_history' },
    { id: 'settings', label: 'nav_settings' },
  ];
  function onTabKeyDown(event, index) {
    const last = items.length - 1;
    let next;
    switch (event.key) {
      case 'ArrowLeft':
        next = index === 0 ? last : index - 1;
        break;
      case 'ArrowRight':
        next = index === last ? 0 : index + 1;
        break;
      case 'Home':
        next = 0;
        break;
      case 'End':
        next = last;
        break;
      default:
        return;
    }
    event.preventDefault();
    event.stopPropagation();
    innerRef.current.querySelectorAll('.navitem')[next].focus();
    navigation.current?.goTo(next);
  }
  // Selection follows pager progress, including swipe and interrupted spring motion.
  return (
    <nav class="dock md-dock" aria-label={t('nav_aria')}>
      <div class="dock-inner" ref={innerRef}>
        {style === 'hyperos' ? (
          <div class="hx-nav" role="tablist" aria-label={t('nav_aria')}>
            <span class="hx-nav-indicator" aria-hidden="true" />
            {items.map((item, i) => (
              <button
                key={item.id}
                type="button"
                id={'nav_' + item.id}
                role="tab"
                class={'hx-nav-btn navitem' + (props.page === i ? ' is-active' : '')}
                aria-selected={props.page === i ? 'true' : 'false'}
                aria-controls={'page_' + item.id}
                onKeyDown={(event) => {
                  if (event.key === 'Enter' || event.key === ' ') event.stopPropagation();
                  else onTabKeyDown(event, i);
                }}
                onClick={() => navigation.current?.goTo(i)}
              >
                <Icon name={item.id} />
                <span class="hx-nav-label">{translate(lang, item.label)}</span>
              </button>
            ))}
          </div>
        ) : (
          <md-navigation-bar activeIndex={props.page} aria-label={t('nav_aria')}>
            {items.map((item, i) => (
              <md-navigation-tab
                key={item.id}
                id={'nav_' + item.id}
                class="navitem"
                label={translate(lang, item.label)}
                aria-controls={'page_' + item.id}
                onKeyDown={(event) => {
                  if (event.key === 'Enter' || event.key === ' ') event.stopPropagation();
                  else onTabKeyDown(event, i);
                }}
                onClick={() => navigation.current?.goTo(i)}
              >
                {/* 四个图标同一套字形：选中态由指示器 + 字重表达，避免两实心两空心。 */}
                <Icon name={item.id} slot="inactive-icon" />
                <Icon name={item.id} slot="active-icon" />
              </md-navigation-tab>
            ))}
          </md-navigation-bar>
        )}
      </div>
    </nav>
  );
}

function HyperosSeg(props) {
  const trackRef = useRef(null);
  const buttonsRef = useRef([]);
  const activeRef = useRef(0);
  const measureRef = useRef(null);
  const active = Math.max(
    0,
    props.options.findIndex((option) => option.value === props.value)
  );
  activeRef.current = active;

  function measure() {
    const track = trackRef.current;
    const button = buttonsRef.current[activeRef.current];
    if (!track || !button) return;
    track.style.setProperty('--hx-seg-x', button.offsetLeft + 'px');
    track.style.setProperty('--hx-seg-y', button.offsetTop + 'px');
    track.style.setProperty('--hx-seg-w', button.offsetWidth + 'px');
    track.style.setProperty('--hx-seg-h', button.offsetHeight + 'px');
  }
  measureRef.current = measure;

  useLayoutEffect(
    function () {
      measure();
    },
    [active, props.options]
  );

  useEffect(function () {
    const track = trackRef.current;
    function resize() {
      measureRef.current?.();
    }
    window.addEventListener('resize', resize);
    const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(resize) : null;
    if (track) observer?.observe(track);
    return function () {
      window.removeEventListener('resize', resize);
      observer?.disconnect();
    };
  }, []);

  return (
    <div class="hx-seg" id={props.id} role="group" aria-label={props.label} ref={trackRef}>
      <span class="hx-seg-rail" aria-hidden="true">
        <span class="hx-seg-thumb" />
      </span>
      {props.options.map((option, index) => (
        <button
          key={option.value}
          ref={(element) => {
            buttonsRef.current[index] = element;
          }}
          type="button"
          class="hx-seg-btn"
          aria-pressed={option.value === props.value ? 'true' : 'false'}
          onClick={() => props.onChange(option.value)}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}

function Seg(props) {
  const style = useStyle();
  if (style === 'hyperos') {
    return (
      <HyperosSeg
        id={props.id}
        label={props.label}
        value={props.value}
        options={props.options}
        onChange={props.onChange}
      />
    );
  }
  return (
    <md-outlined-segmented-button-set id={props.id} aria-label={props.label}>
      {props.options.map((option) => (
        <md-outlined-segmented-button
          key={option.value}
          label={option.label}
          selected={option.value === props.value}
          onClick={() => props.onChange(option.value)}
        />
      ))}
    </md-outlined-segmented-button-set>
  );
}

function Gate() {
  const { t, lang } = useTr();
  return (
    <Card class="gate">
      <h2 class="gate-title">{t('gate_title')}</h2>
      <div class="gate-desc">{t('gate_desc')}</div>
    </Card>
  );
}

export { Icon, ErrorBanner, TopBar, Dock, Seg, Gate };
