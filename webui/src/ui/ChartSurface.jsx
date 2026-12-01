import { useRef } from 'preact/hooks';
import { tapIndex } from '../chartTap.js';
import { clientXToViewBox, hitCenters, nearestIndex } from '../chartScrub.js';

// 图表交互面：点按选点 + 选中后横向拖动切换点/柱（seekbar 式）。
// 概览估算图与历史趋势图共用，避免两处各写一套指针状态机。
//
// - 未选中时不接管手势：横滑仍交给 pager 切页，纵向滚动始终放行。
// - 已选中时由调用方加 `scrubbable`，CSS 给图表 `touch-action: pan-y`，
//   横向手势进入这里的 pointermove，只更新最近命中项，不滚页面。
// - 只有明确横向拖动（≥6px 且水平分量更大）才 setPointerCapture；
//   普通点按不捕获，避免破坏 tapIndex 的 event target。
// - 拖动结束吞掉紧随的 click，避免把刚拖到的选择清掉。
function ChartSurface(props) {
  const ref = useRef(null);
  const drag = useRef(null);
  const suppress = useRef(false);
  const lastIndex = useRef(-1);
  const clickTimer = useRef(0);

  function pointIndex(e) {
    const root = ref.current;
    if (!root) return -1;
    return nearestIndex(clientXToViewBox(root.querySelector('svg'), e.clientX), hitCenters(root));
  }

  function onPointerDown(e) {
    suppress.current = false;
    clearTimeout(clickTimer.current);
    if (!props.scrubbable) return;
    if (e.pointerType === 'mouse' && e.button !== 0) return;
    drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, moved: false };
    lastIndex.current = -1;
  }

  function onPointerMove(e) {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    const dx = e.clientX - d.x;
    const dy = e.clientY - d.y;
    if (!d.moved) {
      // 只接管明确的横向拖动；纵向手势留给页面滚动。
      if (Math.abs(dx) < 6 || Math.abs(dx) <= Math.abs(dy)) return;
      d.moved = true;
      try {
        e.currentTarget.setPointerCapture(e.pointerId);
      } catch (err) {
        /* 老 WebView 没有捕获也能收到容器内的 move */
      }
    }
    if (e.cancelable) e.preventDefault();
    const index = pointIndex(e);
    if (index < 0 || index === lastIndex.current) return;
    lastIndex.current = index;
    props.onScrub(index);
  }

  function endDrag(e) {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    drag.current = null;
    try {
      e.currentTarget.releasePointerCapture(e.pointerId);
    } catch (err) {
      /* 未捕获时无需释放 */
    }
    if (d.moved) {
      // 拖动结束后浏览器可能补一个 click；吞掉它，避免把选择清掉。
      // 用短定时器兜底（click 在同一次输入任务内派发），下次 pointerdown 也会清除。
      suppress.current = true;
      clickTimer.current = setTimeout(function () {
        suppress.current = false;
      }, 250);
    }
  }

  function onClick(e) {
    if (suppress.current) {
      suppress.current = false;
      e.preventDefault();
      e.stopPropagation();
      return;
    }
    if (props.stopPropagation) e.stopPropagation();
    props.onSelect(tapIndex(e, props.count));
  }

  return (
    <div
      ref={ref}
      class={props.className + (props.scrubbable ? ' is-scrubbable' : '')}
      onClick={onClick}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      dangerouslySetInnerHTML={{ __html: props.html }}
    />
  );
}

export { ChartSurface };
