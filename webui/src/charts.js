function spanPad(p) {
  return 0.05 + p * 0.9;
}

// pts: [{x,y}] 已归一化到 [0,1]
function ptsToPath(pts, w, h) {
  return pts
    .map(function (p, i) {
      return (i ? 'L' : 'M') + (p.x * w).toFixed(1) + ',' + ((1 - p.y) * h).toFixed(1);
    })
    .join('');
}

// 单调三次插值（Fritsch–Carlson）：曲线平滑但不过冲，适合容量/耗时这类
// 不该在相邻数据点之间冒出虚假峰谷的序列；两点时退化为直线，重复 x 或
// 非正间隔的段落回退为直线段。输入 pts 已归一化到 [0,1]。
function smoothPath(pts, w, h) {
  const n = pts.length;
  if (n < 2) return '';
  let xs = [],
    ys = [],
    i;
  for (i = 0; i < n; i++) {
    xs.push(pts[i].x * w);
    ys.push((1 - pts[i].y) * h);
  }
  const d = [],
    m = [];
  for (i = 0; i < n - 1; i++) {
    let dx = xs[i + 1] - xs[i];
    d.push(dx > 0 ? (ys[i + 1] - ys[i]) / dx : 0);
  }
  m[0] = d[0];
  for (i = 1; i < n - 1; i++) {
    // 极值点切线归零，避免曲线在点间冲出数据范围
    m[i] = d[i - 1] * d[i] <= 0 ? 0 : (d[i - 1] + d[i]) / 2;
  }
  m[n - 1] = d[n - 2];
  // Fritsch–Carlson 限幅：|m| ≤ 3·|delta|
  for (i = 0; i < n - 1; i++) {
    if (d[i] === 0) {
      m[i] = 0;
      m[i + 1] = 0;
      continue;
    }
    let a = m[i] / d[i],
      b = m[i + 1] / d[i];
    let s = a * a + b * b;
    if (s > 9) {
      let sc = 3 / Math.sqrt(s);
      m[i] = sc * a * d[i];
      m[i + 1] = sc * b * d[i];
    }
  }
  let out = 'M' + xs[0].toFixed(1) + ',' + ys[0].toFixed(1);
  for (i = 0; i < n - 1; i++) {
    let dx2 = xs[i + 1] - xs[i];
    if (!(dx2 > 0)) {
      out += 'L' + xs[i + 1].toFixed(1) + ',' + ys[i + 1].toFixed(1);
      continue;
    }
    let c1x = xs[i] + dx2 / 3,
      c1y = ys[i] + (m[i] * dx2) / 3;
    let c2x = xs[i + 1] - dx2 / 3,
      c2y = ys[i + 1] - (m[i + 1] * dx2) / 3;
    out +=
      'C' +
      c1x.toFixed(1) +
      ',' +
      c1y.toFixed(1) +
      ' ' +
      c2x.toFixed(1) +
      ',' +
      c2y.toFixed(1) +
      ' ' +
      xs[i + 1].toFixed(1) +
      ',' +
      ys[i + 1].toFixed(1);
  }
  return out;
}

// 图表统一按装饰性处理：卡片标题/最新值/点按读数文本已承载同一信息，而读屏
// 无法操作 SVG 数据点；无名称的 role="img" 只会在读屏里留下一个空图噪音。
function svgOpen(w, h) {
  return (
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ' + w + ' ' + h + '" aria-hidden="true">'
  );
}

// 纵轴刻度文本：按数据键决定精度（单位由卡片标题/读数行承担，轴只给量级）。
// 未知键退化为整数。电流/电压在 JSON 里是 µA/µV，先换算成 A/V 再格式化。
function axisValue(v, key) {
  const n = Number(v);
  if (!isFinite(n)) return '';
  const value = key === 'current_ua' || key === 'voltage_uv' ? n / 1e6 : n;
  const abs = Math.abs(value);
  if (abs >= 1000) return Math.round(value).toString();
  if (abs >= 10 || key === 'temp_c' || key === 'power_w') return value.toFixed(abs >= 100 ? 0 : 1);
  return value.toFixed(1);
}

function chartBase(w, h) {
  return (
    '<line x1="0" y1="' +
    (h - 0.5) +
    '" x2="' +
    w +
    '" y2="' +
    (h - 0.5) +
    '" style="stroke:var(--chart-base)" stroke-width="1"/>'
  );
}

// 沿实际折线封闭面积，CSS 负责渐隐；整块填充不参与点按命中。
function lineArea(path, pts, w, h, color) {
  const startX = (pts[0].x * w).toFixed(1);
  const endX = (pts[pts.length - 1].x * w).toFixed(1);
  const base = h - 0.5;
  if (startX === endX) return '';
  return `<path class="chart-area" d="${path}L${endX},${base}L${startX},${base}Z" style="fill:${color}"/>`;
}

function dotEl(x, y, colorVar) {
  return (
    '<circle cx="' +
    x.toFixed(1) +
    '" cy="' +
    y.toFixed(1) +
    '" r="3" style="fill:' +
    colorVar +
    '" fill-opacity=".9"/>'
  );
}

// 选中点高亮：只拼内部坐标，颜色引用主题变量。
// pointer-events 关闭，避免高亮圈盖住下面带 data-i 的透明命中圈。
// SVG 根节点默认按 viewBox 裁剪，最高/最低点若贴着上下边，固定 r=6.5 的圈会被
// 切掉一截：按到四条边的距离收小半径，保证整圈都在画布内。
function selRing(cx, cy, w, h) {
  const margin = 2; // 预留 stroke-width/2 再加 1px 余量
  const r = Math.max(2.5, Math.min(6.5, Math.min(cx, w - cx, cy, h - cy) - margin)).toFixed(1);
  return (
    '<circle class="pt-sel" cx="' +
    cx +
    '" cy="' +
    cy +
    '" r="' +
    r +
    '" fill="none" style="stroke:var(--fg)" stroke-width="2" stroke-opacity=".85" pointer-events="none"/>'
  );
}

// 选中下标只有在整数且落在数据范围内才生效；越界/未选返回 -1。
function selIndex(sel, count) {
  const i = Number(sel);
  if (sel == null || !Number.isInteger(i) || i < 0 || i >= count) return -1;
  return i;
}

// 取 {x,y} 数值对：null/undefined/空串缺失值直接跳过（Number(null)=0 会造出
// ts=0 的假点并污染量程），其余可转成有限数的才计入。
function pickPairs(rows, kx, ky) {
  let out = [],
    i,
    r,
    xv,
    yv,
    x,
    y;
  for (i = 0; i < rows.length; i++) {
    r = rows[i];
    xv = r == null ? null : r[kx];
    yv = r == null ? null : r[ky];
    if (xv == null || xv === '' || yv == null || yv === '') continue;
    x = Number(xv);
    y = Number(yv);
    if (isFinite(x) && isFinite(y)) out.push({ x: x, y: y, row: r });
  }
  return out;
}

// 图表内部按 ts 升序绘制；点按详情必须用同一份升序数组，否则 data-i 会
// 与后端倒序数组错位（点最左的数据点却显示最右那条记录）。
function ascByTs(rows) {
  return (Array.isArray(rows) ? rows : []).slice().sort(function (a, b) {
    return Number(a && a.ts) - Number(b && b.ts);
  });
}

function minMax(vals) {
  let mn = Infinity,
    mx = -Infinity,
    i;
  for (i = 0; i < vals.length; i++) {
    if (vals[i] < mn) mn = vals[i];
    if (vals[i] > mx) mx = vals[i];
  }
  return { min: mn, max: mx };
}

// 坐标轴文本按 Material data visualization 的排版：轴标签 12px / 图例 12px，
// 颜色用 on-surface-variant（即 --mute）。图表本身仍是 aria-hidden 的装饰层，
// 文字不新增读屏负担；但能看到量程，用户不必再把鼠标悬到点上猜单位。
const AXIS_LABEL_PX = 12;

// viewBox 宽度为 w 的 SVG 在页面上会缩放到 renderedWidth 个 CSS 像素。
// 按同样的比例放大用户单位，缩放后的实际字号保持 12px；未量到宽度时沿用
// 「画布约缩到 320px」的历史假设，避免未接入测量的调用方字号变小。
const AXIS_FALLBACK_PX = 320;
function axisFontSize(w, renderedWidth) {
  const width = Number(renderedWidth);
  const scale = width > 0 && isFinite(width) ? width / w : AXIS_FALLBACK_PX / w;
  return Math.round((AXIS_LABEL_PX / scale) * 100) / 100;
}

// 图内文字（轴标签 / 数值刻度），右对齐到 x，基线对齐到 y。
function axisText(text, x, y, anchor, size) {
  return (
    '<text x="' +
    Number(x).toFixed(1) +
    '" y="' +
    Number(y).toFixed(1) +
    '" text-anchor="' +
    anchor +
    '" font-size="' +
    size +
    '" fill="var(--mute)">' +
    text +
    '</text>'
  );
}

function normPt(v, mn, mx) {
  if (!(mx > mn)) return 0.5;
  return (v - mn) / (mx - mn);
}

// data: [{ts,v}]，自动 min/max 归一化；0 点返回 ''（由调用方决定占位/隐藏），仅 1 点渲染单点
// trend: {from,to} 为后端拟合线在首/末数据点时刻上的容量（mAh）；给出时画虚线。
// 不要把斜率交给前端外推：只给斜率时只能拿首个实际点当锚点，虚线会整体偏移，
// 也和后端拟合窗口（与 data 同一份 estimates）对不上。
function svgLine(data, w, h, color, trend, sel) {
  const raw = pickPairs(Array.isArray(data) ? data : [], 'ts', 'mah');
  if (!raw.length) return '';
  raw.sort(function (a, b) {
    return a.x - b.x;
  });
  const si = selIndex(sel, raw.length);
  if (raw.length === 1) {
    const sx = spanPad(0.5) * w,
      sy = (1 - spanPad(0.5)) * h;
    return (
      svgOpen(w, h) +
      chartBase(w, h) +
      dotEl(sx, sy, color) +
      (si === 0 ? selRing(sx.toFixed(1), sy.toFixed(1), w, h) : '') +
      '<circle class="pt" data-i="0" cx="' +
      sx.toFixed(1) +
      '" cy="' +
      sy.toFixed(1) +
      '" r="12" fill="transparent"/></svg>'
    );
  }
  const tx = minMax(
    raw.map(function (p) {
      return p.x;
    })
  );
  const ys = raw.map(function (p) {
    return p.y;
  });
  let trendPts = null;
  if (trend && isFinite(trend.from) && isFinite(trend.to)) {
    trendPts = [
      { x: raw[0].x, y: trend.from },
      { x: tx.max, y: trend.to },
    ];
    ys.push(trendPts[0].y, trendPts[1].y);
  }
  const ty = minMax(ys);
  function toXY(p) {
    return { x: spanPad(normPt(p.x, tx.min, tx.max)), y: spanPad(normPt(p.y, ty.min, ty.max)) };
  }
  const pts = raw.map(toXY);
  // 可见数据点 + 透明命中圈：点按看该次明细（与 svgScatter 同口径）。
  // 长历史（>40 点）缩小可见点半径，避免点连成一片；命中圈保持 12px。
  const dotR = pts.length > 40 ? 2 : 3;
  let dots = '',
    ring = '';
  for (let i = 0; i < pts.length; i++) {
    let cx = (pts[i].x * w).toFixed(1);
    let cy = ((1 - pts[i].y) * h).toFixed(1);
    if (i === si) ring = selRing(cx, cy, w, h);
    dots +=
      '<circle class="pt" data-i="' +
      i +
      '" cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="12" fill="transparent"/>' +
      '<circle cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="' +
      dotR +
      '" style="fill:' +
      color +
      '" fill-opacity=".85" pointer-events="none"/>';
  }
  let overlay = '';
  if (trendPts) {
    overlay =
      '<path d="' +
      ptsToPath(trendPts.map(toXY), w, h) +
      '" fill="none" style="stroke:var(--blue)" stroke-width="1.5" stroke-dasharray="6,4" stroke-linecap="round"/>';
  }
  const path = smoothPath(pts, w, h);
  return (
    svgOpen(w, h) +
    chartBase(w, h) +
    lineArea(path, pts, w, h, color) +
    overlay +
    '<path d="' +
    path +
    '" fill="none" style="stroke:' +
    color +
    '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>' +
    dots +
    ring +
    '</svg>'
  );
}

// rest_points 散点：每点一个可见 <circle> 叠一层透明命中圈（点按看详情）；
// 仅 1 点也渲染（单点居中）
function svgScatter(data, w, h, color, sel) {
  const raw = pickPairs(Array.isArray(data) ? data : [], 'ts', 'uv');
  if (!raw.length) return '';
  const tx = minMax(
    raw.map(function (p) {
      return p.x;
    })
  );
  const ty = minMax(
    raw.map(function (p) {
      return p.y;
    })
  );
  const si = selIndex(sel, raw.length);
  let dots = '',
    ring = '';
  for (let i = 0; i < raw.length; i++) {
    let cx = (spanPad(normPt(raw[i].x, tx.min, tx.max)) * w).toFixed(1);
    let cy = ((1 - spanPad(normPt(raw[i].y, ty.min, ty.max))) * h).toFixed(1);
    if (i === si) ring = selRing(cx, cy, w, h);
    dots +=
      '<circle class="pt" data-i="' +
      i +
      '" cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="12" fill="transparent"/>' +
      '<circle cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="3" style="fill:' +
      color +
      '" fill-opacity=".85" pointer-events="none"/>';
  }
  return svgOpen(w, h) + chartBase(w, h) + dots + ring + '</svg>';
}

// 容量证据散点：会话估算点叠在采信基线上。有效样本实心、未采信样本空心
// （不只靠颜色区分，兼顾色觉可访问性）；data-rej=1 既标在可见空心圆上也标在
// 透明命中圈上，供样式与冒烟/调试定位。baseline 为 estimates 的采信时间序列，
// 缺失时只画散点。
function svgEvidence(points, baseline, w, h, opts) {
  // null / 空串不参与 Number() 转换（Number(null)=0 会在时间轴左端造出假点）。
  function hasXY(p) {
    return (
      p &&
      p.x != null &&
      p.x !== '' &&
      p.y != null &&
      p.y !== '' &&
      isFinite(Number(p.x)) &&
      isFinite(Number(p.y))
    );
  }
  const raw = (Array.isArray(points) ? points : []).filter(hasXY);
  const base = (Array.isArray(baseline) ? baseline : []).filter(hasXY);
  if (!raw.length && !base.length) return '';
  const xs = raw.concat(base).map(function (p) {
    return Number(p.x);
  });
  const ys = raw.concat(base).map(function (p) {
    return Number(p.y);
  });
  const tx = minMax(xs);
  const ty = minMax(ys);
  const mid = (ty.min + ty.max) / 2;
  const yMin = Math.max(0, Math.floor(Math.min(ty.min, mid - 100) / 50) * 50);
  const yMax = Math.ceil(Math.max(ty.max, mid + 100, yMin + 200) / 50) * 50;
  const plotTop = 0.16;
  const plotBottom = 0.9;
  const plotWidth = 0.88;
  function toXY(p) {
    return {
      x: plotWidth * spanPad(normPt(Number(p.x), tx.min, tx.max)),
      y: 1 - plotBottom + (plotBottom - plotTop) * normPt(Number(p.y), yMin, yMax),
    };
  }
  let baselinePath = '';
  if (base.length >= 2) {
    const asc = base.slice().sort(function (a, b) {
      return Number(a.x) - Number(b.x);
    });
    baselinePath =
      '<path d="' +
      ptsToPath(
        asc.map(function (p) {
          return toXY(p);
        }),
        w,
        h
      ) +
      '" fill="none" style="stroke:var(--accent)" stroke-width="1.5" stroke-opacity=".55" stroke-linejoin="round"/>';
  }
  const color = opts && opts.color ? opts.color : 'var(--accent)';
  const si = selIndex(opts ? opts.sel : null, raw.length);
  // 长历史缩小可见点，避免点连成一片；命中圈仍保持 12px。
  const dotR = raw.length > 40 ? 2.5 : 4;
  let dots = '',
    ring = '';
  for (let i = 0; i < raw.length; i++) {
    const p = toXY(raw[i]);
    const cx = (p.x * w).toFixed(1);
    const cy = ((1 - p.y) * h).toFixed(1);
    if (i === si) ring = selRing(cx, cy, w, h);
    if (raw[i].rejected) {
      dots +=
        '<circle data-rej="1" cx="' +
        cx +
        '" cy="' +
        cy +
        '" r="' +
        dotR +
        '" fill="none" style="stroke:var(--mute)" stroke-width="1.8" pointer-events="none"/>';
    } else {
      dots +=
        '<circle cx="' +
        cx +
        '" cy="' +
        cy +
        '" r="' +
        dotR +
        '" style="fill:' +
        color +
        '" fill-opacity=".9" pointer-events="none"/>';
    }
    dots +=
      '<circle class="pt" data-i="' +
      i +
      '"' +
      (raw[i].rejected ? ' data-rej="1"' : '') +
      ' cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="12" fill="transparent"/>';
  }
  const size = axisFontSize(w, opts && opts.renderedWidth);
  const axes = [
    {
      value: yMax,
      grid: plotTop * h,
      baseline: Math.max(plotTop * h + size * 0.35, size * 0.9),
    },
    {
      value: yMin,
      grid: plotBottom * h,
      baseline: Math.min(plotBottom * h + size * 0.35, h - size * 0.25),
    },
  ]
    .map(({ value, grid, baseline }) => {
      return chartBase(plotWidth * w, grid + 0.5) + axisText(value, w - 1, baseline, 'end', size);
    })
    .join('');
  return svgOpen(w, h) + axes + baselinePath + dots + ring + '</svg>';
}

// sessions delta 条形：每条会话一个 <rect>，高度按 delta_pct 占比；仅 1 条也渲染。
// 可见柱不接事件，命中用铺满槽位的透明 <rect>（data-i 与传入的升序数组对齐）。
// 选中态：选中柱保持系列色，其余柱改用调用方传入的低强调色（core.js 按 3:1 下限
// 从 --accent 算出的 --chart-dim），不画高亮圈——圈是折线/散点定位单点的记号。
// 无选中时全部用系列色；rx=4 对齐 M3 shape 的 extra-small 4dp 圆角下限。
function svgBars(data, w, h, color, sel, dimColor) {
  const rows = Array.isArray(data) ? data : [];
  let vals = [],
    i,
    v;
  for (i = 0; i < rows.length; i++) {
    v = Number(rows[i] == null ? null : rows[i].delta_pct);
    if (isFinite(v)) vals.push(v);
  }
  if (!vals.length) return '';
  let mx = minMax(vals).max;
  if (!(mx > 0)) mx = 1;
  const slot = w / vals.length;
  // 槽位的 75% 给柱、25% 留分隔：会话最多 120 个时柱宽仍有 2px（320 宽画布）、
  // 间隔约 0.7px，密而不粘；少数据时用 26px 上限避免柱子过宽。
  const bw = Math.min(slot * 0.75, 26);
  const si = selIndex(sel, vals.length);
  let rects = '',
    hits = '';
  for (i = 0; i < vals.length; i++) {
    let bh = Math.max((vals[i] / mx) * (h - 6), 2);
    let bx = i * slot + (slot - bw) / 2;
    let by = h - bh;
    // 只有一个选中项：选中柱用系列色，其余用低强调色
    const fill = si >= 0 && i !== si && dimColor ? dimColor : color;
    rects +=
      '<rect class="bar" x="' +
      bx.toFixed(1) +
      '" y="' +
      by.toFixed(1) +
      '" width="' +
      bw.toFixed(1) +
      '" height="' +
      bh.toFixed(1) +
      '" rx="4" style="fill:' +
      fill +
      '" pointer-events="none"/>';
    hits +=
      '<rect class="pt" data-i="' +
      i +
      '" x="' +
      (i * slot).toFixed(1) +
      '" y="0" width="' +
      slot.toFixed(1) +
      '" height="' +
      h +
      '" fill="transparent"/>';
  }
  return svgOpen(w, h) + chartBase(w, h) + rects + hits + '</svg>';
}

// 折线分段：缺值、gaps_before 与 guide_before 同时分段，返回 path/guides/area/dots。
// svgTsLine 与 svgTrack 共用，保证两条渲染路径的缺口口径一致。
function tsSeriesPaths(rows, raw, pts, key, w, h, color, wantArea) {
  let path = '',
    guides = '',
    area = '',
    dots = '',
    run = [];
  function finishRun() {
    if (!run.length) return;
    const segment = smoothPath(run, w, h);
    path += segment;
    if (wantArea && segment) area += lineArea(segment, run, w, h, color);
    if (!wantArea && !segment) dots += dotEl(run[0].x * w, (1 - run[0].y) * h, color);
    run = [];
  }
  let index = 0;
  for (const row of rows) {
    const hasValue = raw[index]?.row === row;
    const gap = Array.isArray(row.gaps_before) && row.gaps_before.includes(key);
    if (hasValue && !gap && row.guide_before === true && run.length) {
      const left = run.at(-1);
      const right = pts[index];
      guides += `M${(left.x * w).toFixed(1)},${((1 - left.y) * h).toFixed(1)}L${(right.x * w).toFixed(1)},${((1 - right.y) * h).toFixed(1)}`;
    }
    if (!hasValue || gap || row.guide_before === true) finishRun();
    if (hasValue) run.push(pts[index++]);
  }
  finishRun();
  return { path: path, guides: guides, area: area, dots: dots };
}

// ts→key 通用曲线：自动 min/max 归一化；refY 有效时纳入取值范围并以虚线画出参考线；
// domain 给出时强制使用同一时间横轴（会话详情的统一时间轴：某条序列缺采样点时，
// 游标仍与其它图对齐）；仅 1 点渲染单点（含参考线）。
// 缺值与 gaps_before 将折线和填充同时分段。sel 有效时绘制垂直游标，compact 只保留轮廓线和单点。
function svgTsLine(data, w, h, color, key, refY, sel, domain, compact, noAxis, renderedWidth) {
  const rows = (Array.isArray(data) ? data : [])
    .filter((row) => row?.ts != null && row.ts !== '' && Number.isFinite(Number(row.ts)))
    .sort((a, b) => Number(a.ts) - Number(b.ts));
  const raw = pickPairs(rows, 'ts', key);
  if (!raw.length) return '';
  const tx =
    domain && isFinite(domain.min) && isFinite(domain.max) && domain.max >= domain.min
      ? { min: Number(domain.min), max: Number(domain.max) }
      : minMax(
          raw.map(function (p) {
            return p.x;
          })
        );
  const ys = raw.map(function (p) {
    return p.y;
  });
  const hasRef = typeof refY === 'number' && isFinite(refY);
  if (hasRef) ys.push(refY);
  const ty = minMax(ys);
  function toXY(p) {
    return { x: spanPad(normPt(p.x, tx.min, tx.max)), y: spanPad(normPt(p.y, ty.min, ty.max)) };
  }
  const pts = raw.map(toXY);
  const series = tsSeriesPaths(rows, raw, pts, key, w, h, color, !compact);
  const path = series.path,
    guides = series.guides,
    area = series.area,
    dots = series.dots;
  const stroke = path
    ? `<path d="${path}" fill="none" style="stroke:${color}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>`
    : '';
  const guideStroke = guides
    ? `<path class="ts-guide" d="${guides}" fill="none" style="stroke:${color}" stroke-width="2" stroke-dasharray="4 3"/>`
    : '';
  if (compact) return svgOpen(w, h) + stroke + guideStroke + dots + '</svg>';
  let refLine = '';
  if (hasRef) {
    const ry = ((1 - toXY({ x: 0, y: refY }).y) * h).toFixed(1);
    refLine =
      '<line x1="' +
      (w * 0.05).toFixed(1) +
      '" y1="' +
      ry +
      '" x2="' +
      (w * 0.95).toFixed(1) +
      '" y2="' +
      ry +
      '" style="stroke:var(--chart-ref)" stroke-width="1.5" stroke-dasharray="5,4"/>';
  }
  // 数据点标记 + 透明命中圈（点按看详情），与折线同色
  const si = selIndex(sel, raw.length);
  let marks = '',
    ring = '',
    cursor = '';
  if (si >= 0) {
    const sx = (toXY(raw[si]).x * w).toFixed(1);
    cursor =
      '<line class="ts-cursor" x1="' +
      sx +
      '" y1="0" x2="' +
      sx +
      '" y2="' +
      h +
      '" style="stroke:var(--mute)" stroke-opacity=".35" stroke-width="1" stroke-dasharray="3,3" pointer-events="none"/>';
  }
  for (let i = 0; i < raw.length; i++) {
    let p = toXY(raw[i]);
    let cx = (p.x * w).toFixed(1),
      cy = ((1 - p.y) * h).toFixed(1);
    if (i === si) ring = selRing(cx, cy, w, h);
    marks +=
      '<circle class="pt" data-i="' +
      i +
      '" cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="12" fill="transparent"/>' +
      '<circle cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="2.5" style="fill:' +
      color +
      '" pointer-events="none"/>';
  }
  // 纵轴刻度：量程上限贴着折线最高点、下限贴着基线，右对齐到图右边缘。
  // 取「最高点的 y 抬半行，不低于基线 + 1 行」；单点时上下行都落在该点。
  const size = axisFontSize(w, renderedWidth);
  const maxY = 1 - spanPad(1);
  const minY = 1 - spanPad(0);
  const topY = Math.max(maxY * h + Number(size) / 2, minY * h - 2 * Number(size));
  const axes = noAxis
    ? ''
    : axisText(axisValue(ty.max, key), w - 1, topY, 'end', size) +
      axisText(axisValue(ty.min, key), w - 1, h - 1, 'end', size);
  return (
    svgOpen(w, h) +
    chartBase(w, h) +
    area +
    refLine +
    stroke +
    guideStroke +
    cursor +
    marks +
    ring +
    axes +
    '</svg>'
  );
}

// 多轨图的一行轨道：与 svgTsLine 共用同一时间横轴映射（spanPad(normPt)），纵向按
// ticks（量程上限/中值/下限，缺省按数据自动算）画水平网格线。图内不写文字：刻度
// 由调用方放在轨道左侧的刻度列里，垂直游标也由调用方按同一映射画在轨道上，
// 这样游标不会压住刻度文字。这里只保留折线、命中圈与选中点高亮。
function svgTrack(data, w, h, color, key, refY, sel, domain, ticks) {
  const rows = (Array.isArray(data) ? data : [])
    .filter((row) => row?.ts != null && row.ts !== '' && Number.isFinite(Number(row.ts)))
    .sort((a, b) => Number(a.ts) - Number(b.ts));
  const raw = pickPairs(rows, 'ts', key);
  if (!raw.length) return '';
  const tx =
    domain && isFinite(domain.min) && isFinite(domain.max) && domain.max >= domain.min
      ? { min: Number(domain.min), max: Number(domain.max) }
      : minMax(
          raw.map(function (p) {
            return p.x;
          })
        );
  const ys = raw.map(function (p) {
    return p.y;
  });
  const hasRef = typeof refY === 'number' && isFinite(refY);
  if (hasRef) ys.push(refY);
  const ty = minMax(ys);
  function toXY(p) {
    return { x: spanPad(normPt(p.x, tx.min, tx.max)), y: spanPad(normPt(p.y, ty.min, ty.max)) };
  }
  const pts = raw.map(toXY);
  const series = tsSeriesPaths(rows, raw, pts, key, w, h, color, false);
  const stroke = series.path
    ? `<path d="${series.path}" fill="none" style="stroke:${color}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>`
    : '';
  const guideStroke = series.guides
    ? `<path class="ts-guide" d="${series.guides}" fill="none" style="stroke:${color}" stroke-width="2" stroke-dasharray="4 3"/>`
    : '';
  const gridTicks =
    Array.isArray(ticks) && ticks.length
      ? ticks
      : ty.max > ty.min
        ? [ty.max, (ty.min + ty.max) / 2, ty.min]
        : [ty.max];
  let grid = '';
  for (const value of gridTicks) {
    const y = (1 - toXY({ x: 0, y: value }).y) * h;
    grid += `<line class="ts-grid" x1="0" y1="${y.toFixed(1)}" x2="${w}" y2="${y.toFixed(1)}"/>`;
  }
  const si = selIndex(sel, raw.length);
  let marks = '',
    ring = '';
  for (let i = 0; i < raw.length; i++) {
    const p = toXY(raw[i]);
    const cx = (p.x * w).toFixed(1),
      cy = ((1 - p.y) * h).toFixed(1);
    if (i === si) {
      ring = selRing(cx, cy, w, h);
      marks +=
        '<circle class="ts-dot" cx="' +
        cx +
        '" cy="' +
        cy +
        '" r="3" style="fill:' +
        color +
        '" pointer-events="none"/>';
    }
    marks +=
      '<circle class="pt" data-i="' +
      i +
      '" cx="' +
      cx +
      '" cy="' +
      cy +
      '" r="12" fill="transparent"/>';
  }
  // 孤立点（缺测两侧的单点）没有折线可画，单独画点，避免数据在轨道上消失。
  return svgOpen(w, h) + grid + stroke + guideStroke + series.dots + marks + ring + '</svg>';
}

export { pickPairs, ascByTs, svgLine, svgScatter, svgEvidence, svgBars, svgTsLine, svgTrack };
