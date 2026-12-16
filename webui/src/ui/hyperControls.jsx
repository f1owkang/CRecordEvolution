import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from './components.jsx';

const VIEW_GAP = 6;
const VIEW_EDGE = 8;

function optionId(item, index) {
  return item.id + '-opt-' + index;
}

// 自绘下拉：trigger 保留原 id，焦点始终留在 trigger 上，用 aria-activedescendant
// 标记当前项；菜单 fixed 定位，空间不足时向上翻转并夹在视口内。
function HyperSelect({ item }) {
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const [pos, setPos] = useState(null);
  const rootRef = useRef(null);
  const triggerRef = useRef(null);
  const menuRef = useRef(null);
  const menuId = item.id + '-menu';
  const selectedIndex = Math.max(
    0,
    item.options.findIndex((option) => option.value === item.value)
  );
  const current = item.options[selectedIndex] || item.options[0];
  const describedBy =
    [item.desc ? item.id + '-desc' : '', item.error && item.errorText ? item.id + '-error' : '']
      .filter(Boolean)
      .join(' ') || undefined;

  function place() {
    const trigger = triggerRef.current;
    const menu = menuRef.current;
    if (!trigger || !menu) return;
    const view = window.visualViewport;
    const vw = view ? view.width : window.innerWidth;
    const vh = view ? view.height : window.innerHeight;
    const ox = view ? view.offsetLeft : 0;
    const oy = view ? view.offsetTop : 0;
    const rect = trigger.getBoundingClientRect();
    const width = Math.min(Math.max(rect.width, 200), vw - VIEW_EDGE * 2);
    const left = Math.max(
      ox + VIEW_EDGE,
      Math.min(rect.left + rect.width - width, ox + vw - VIEW_EDGE - width)
    );
    // 顶栏与底栏都是 fixed；菜单留在二者之间的可见区域，避免被覆盖或只能露出一半。
    const topbar = document.querySelector('.topbar');
    const dock = document.querySelector('.dock');
    const minTop = Math.max(
      oy + VIEW_EDGE,
      topbar ? topbar.getBoundingClientRect().bottom + VIEW_EDGE : 0
    );
    const maxBottom = Math.min(
      oy + vh - VIEW_EDGE,
      dock ? dock.getBoundingClientRect().top - VIEW_EDGE : oy + vh
    );
    const natural = menu.scrollHeight + 2;
    const below = maxBottom - rect.bottom - VIEW_GAP;
    const above = rect.top - VIEW_GAP - minTop;
    const down = below >= Math.min(natural, 200) || below >= above;
    const room = Math.max(48, Math.min(down ? below : above, maxBottom - minTop));
    const height = Math.min(natural, room);
    const top = Math.max(
      minTop,
      Math.min(down ? rect.bottom + VIEW_GAP : rect.top - VIEW_GAP - height, maxBottom - height)
    );
    setPos({
      top: Math.round(top),
      left: Math.round(left),
      width: Math.round(width),
      maxHeight: Math.floor(room),
    });
  }

  function openMenu() {
    setActive(selectedIndex);
    setPos(null);
    setOpen(true);
  }

  function closeMenu(restoreFocus) {
    setOpen(false);
    setPos(null);
    if (restoreFocus) triggerRef.current?.focus();
  }

  function choose(index) {
    const option = item.options[index];
    closeMenu(true);
    if (option && option.value !== item.value) item.onChange(option.value);
  }

  function onKeyDown(event) {
    if (!open) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        openMenu();
      }
      return;
    }
    const last = item.options.length - 1;
    let next = active;
    if (event.key === 'ArrowDown') next = active >= last ? 0 : active + 1;
    else if (event.key === 'ArrowUp') next = active <= 0 ? last : active - 1;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = last;
    else if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      choose(active);
      return;
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      closeMenu(true);
      return;
    } else if (event.key === 'Tab') {
      closeMenu(false);
      return;
    } else return;
    event.preventDefault();
    setActive(next);
  }

  useLayoutEffect(() => {
    if (open) place();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    function onOutside(event) {
      if (!rootRef.current?.contains(event.target)) closeMenu(false);
    }
    function onViewportChange() {
      place();
    }
    document.addEventListener('pointerdown', onOutside, true);
    window.addEventListener('resize', onViewportChange);
    window.addEventListener('scroll', onViewportChange, true);
    window.visualViewport?.addEventListener('resize', onViewportChange);
    window.visualViewport?.addEventListener('scroll', onViewportChange);
    return () => {
      document.removeEventListener('pointerdown', onOutside, true);
      window.removeEventListener('resize', onViewportChange);
      window.removeEventListener('scroll', onViewportChange, true);
      window.visualViewport?.removeEventListener('resize', onViewportChange);
      window.visualViewport?.removeEventListener('scroll', onViewportChange);
    };
  }, [open]);

  useLayoutEffect(() => {
    if (!open) return;
    const menu = menuRef.current;
    const option = menu?.children[active];
    if (!menu || !option) return;
    const top = option.offsetTop;
    const bottom = top + option.offsetHeight;
    if (top < menu.scrollTop) menu.scrollTop = top;
    else if (bottom > menu.scrollTop + menu.clientHeight)
      menu.scrollTop = bottom - menu.clientHeight;
  }, [active, open]);

  return (
    <div class="hx-picker" ref={rootRef}>
      <button
        ref={triggerRef}
        type="button"
        id={item.id}
        class="hx-picker-trigger"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={menuId}
        aria-activedescendant={open ? optionId(item, active) : undefined}
        aria-autocomplete="none"
        aria-labelledby={item.id + '-label ' + item.id + '-value'}
        aria-describedby={describedBy}
        aria-invalid={item.error ? 'true' : undefined}
        onClick={() => (open ? closeMenu(true) : openMenu())}
        onKeyDown={onKeyDown}
      >
        <span id={item.id + '-label'} class="hx-setting-label">
          {item.title}
        </span>
        <span id={item.id + '-value'} class="hx-picker-value">
          {current?.label ?? ''}
        </span>
        <span class="hx-picker-arrow" aria-hidden="true">
          <Icon name="expand-more" />
        </span>
      </button>
      {item.desc && (
        <div id={item.id + '-desc'} class="hx-field-desc">
          {item.desc}
        </div>
      )}
      {item.error && item.errorText && (
        <div id={item.id + '-error'} class="hx-field-error" role="alert">
          {item.errorText}
        </div>
      )}
      {open && (
        <div
          ref={menuRef}
          id={menuId}
          class="hx-picker-menu"
          role="listbox"
          aria-labelledby={item.id + '-label'}
          style={
            pos
              ? {
                  top: pos.top + 'px',
                  left: pos.left + 'px',
                  width: pos.width + 'px',
                  maxHeight: pos.maxHeight + 'px',
                }
              : { visibility: 'hidden' }
          }
        >
          {item.options.map((option, index) => (
            <div
              key={option.value}
              id={optionId(item, index)}
              class="hx-picker-option"
              role="option"
              data-value={option.value}
              data-active={index === active ? '1' : undefined}
              aria-selected={option.value === item.value}
              onClick={() => choose(index)}
              onPointerEnter={() => setActive(index)}
            >
              <span class="hx-picker-option-label">{option.label}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

// 原生 checkbox 保留语义与 id，视觉轨道/拇指用独立节点；拖动只改自定义属性，
// 松手移除内联属性后由 CSS 弹簧过渡到目标位置；拖动结束吞掉随后的 click。
function HyperSwitch({ item }) {
  const rootRef = useRef(null);
  const thumbRef = useRef(null);
  const dragRef = useRef(null);
  const suppressClickRef = useRef(false);

  function onPointerDown(event) {
    if (event.pointerType === 'mouse' && event.button !== 0) return;
    suppressClickRef.current = false;
    const track = rootRef.current;
    const thumb = thumbRef.current;
    if (!track || !thumb) return;
    const range = Math.max(1, track.clientWidth - thumb.offsetWidth - 8);
    dragRef.current = {
      id: event.pointerId,
      x: event.clientX,
      start: item.value ? 1 : 0,
      range,
      moved: false,
      progress: item.value ? 1 : 0,
    };
  }

  function onPointerMove(event) {
    const drag = dragRef.current;
    if (!drag || drag.id !== event.pointerId) return;
    const dx = event.clientX - drag.x;
    if (!drag.moved) {
      if (Math.abs(dx) < 6) return;
      drag.moved = true;
      try {
        event.currentTarget.setPointerCapture(event.pointerId);
      } catch {
        // 部分 WebView 不支持捕获；窗口级指针事件仍可继续拖动。
      }
      rootRef.current?.setAttribute('data-dragging', '1');
    }
    event.preventDefault();
    const progress = Math.max(0, Math.min(1, drag.start + dx / drag.range));
    drag.progress = progress;
    const thumb = thumbRef.current;
    if (thumb) thumb.style.setProperty('--hx-thumb-x', (progress * drag.range).toFixed(1) + 'px');
    const root = rootRef.current;
    if (root) {
      if (progress >= 0.5) root.setAttribute('data-active', '1');
      else root.removeAttribute('data-active');
    }
  }

  function finishDrag(event, cancelled) {
    const drag = dragRef.current;
    if (!drag || drag.id !== event.pointerId) return;
    dragRef.current = null;
    const root = rootRef.current;
    const thumb = thumbRef.current;
    root?.removeAttribute('data-dragging');
    root?.removeAttribute('data-active');
    thumb?.style.removeProperty('--hx-thumb-x');
    if (!drag.moved) return;
    try {
      event.currentTarget.releasePointerCapture(event.pointerId);
    } catch {
      // 已释放。
    }
    if (cancelled) return;
    suppressClickRef.current = true;
    const next = drag.progress >= 0.5;
    if (next !== !!item.value) item.onChange(next);
  }

  function onClickCapture(event) {
    if (!suppressClickRef.current) return;
    suppressClickRef.current = false;
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <span class="hx-switch" ref={rootRef}>
      <input
        type="checkbox"
        role="switch"
        class="hx-switch-input"
        id={item.id}
        aria-label={item.title}
        aria-describedby={item.desc ? item.id + '-desc' : undefined}
        checked={!!item.value}
        onChange={(event) => item.onChange(event.currentTarget.checked)}
        onKeyDown={() => {
          suppressClickRef.current = false;
        }}
        onClickCapture={onClickCapture}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={(event) => finishDrag(event, false)}
        onPointerCancel={(event) => finishDrag(event, true)}
        onLostPointerCapture={(event) => finishDrag(event, true)}
      />
      <span class="hx-switch-track" aria-hidden="true">
        <span class="hx-switch-thumb" ref={thumbRef} />
      </span>
    </span>
  );
}

export { HyperSelect, HyperSwitch };
