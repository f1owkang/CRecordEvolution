// 图表拖动选点（seekbar 式）：把指针的横向位置映射到最近的命中中心。
// 命中元素由 charts.js 生成：折线/散点是 circle 的 cx，柱是铺满槽位的 rect 的
// x+width/2；只读内部生成属性，不拼用户输入。

function nearestIndex(x, centers) {
  if (!Array.isArray(centers) || !centers.length || !isFinite(x)) return -1;
  let best = 0;
  let bestD = Math.abs(Number(centers[0]) - x);
  for (let i = 1; i < centers.length; i++) {
    const d = Math.abs(Number(centers[i]) - x);
    if (d < bestD) {
      best = i;
      bestD = d;
    }
  }
  return isFinite(bestD) ? best : -1;
}

// 单个命中元素的中心 x（SVG viewBox 坐标）。
function hitCenter(el) {
  if (!el || !el.getAttribute) return NaN;
  const tag = el.tagName && el.tagName.toLowerCase();
  if (tag === 'rect') {
    return Number(el.getAttribute('x')) + Number(el.getAttribute('width')) / 2;
  }
  return Number(el.getAttribute('cx'));
}

// 图表容器内 .pt[data-i] 的中心列表，下标即 data-i；缺失的槽位留空。
function hitCenters(root) {
  if (!root || !root.querySelectorAll) return [];
  const nodes = root.querySelectorAll('.pt[data-i]');
  const out = [];
  for (let i = 0; i < nodes.length; i++) {
    const node = nodes[i];
    const index = Number(node.getAttribute('data-i'));
    if (Number.isInteger(index) && index >= 0) out[index] = hitCenter(node);
  }
  return out;
}

// 指针 clientX → SVG viewBox 的 x（图表 src 的 svg 带 viewBox）。
function clientXToViewBox(svg, clientX) {
  if (!svg || !svg.getBoundingClientRect) return NaN;
  const rect = svg.getBoundingClientRect();
  const box = svg.viewBox && svg.viewBox.baseVal;
  if (!box || !(box.width > 0) || !(rect.width > 0)) return NaN;
  return ((clientX - rect.left) / rect.width) * box.width;
}

export { nearestIndex, hitCenter, hitCenters, clientXToViewBox };
