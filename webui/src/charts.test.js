import { describe, expect, it } from 'vitest';
import {
  pickPairs,
  svgBars,
  svgEvidence,
  svgLine,
  svgScatter,
  svgTrack,
  svgTsLine,
} from './charts.js';

// 会话柱（svgBars）的选中态：选中柱用系列色、其余柱换成低强调色、无高亮圈。
// 高亮圈是折线/散点单点定位用的，柱有整段填充，用颜色层次区分即可。
const rows = [{ delta_pct: 10 }, { delta_pct: 30 }, { delta_pct: 20 }];
const ACCENT = 'var(--accent)';
const DIM = 'var(--chart-dim)';

function barTags(svg) {
  return svg.match(/<rect class="bar"[^>]*>/g) || [];
}

function fills(tags) {
  return tags.map(function (tag) {
    return /style="fill:([^"]+)"/.exec(tag)[1];
  });
}

describe('svgBars 会话柱选中态', () => {
  it('无选中时全部用系列色、不画高亮圈', () => {
    const svg = svgBars(rows, 320, 110, ACCENT, null, DIM);
    const tags = barTags(svg);
    expect(fills(tags)).toEqual([ACCENT, ACCENT, ACCENT]);
    expect(svg).not.toContain('pt-sel');
    expect(svg).toContain('data-i="2"');
  });

  it('选中一柱时该柱用系列色，其余两柱换成低强调色且无高亮圈', () => {
    const svg = svgBars(rows, 320, 110, ACCENT, 1, DIM);
    const tags = barTags(svg);
    expect(tags).toHaveLength(3);
    expect(fills(tags)).toEqual([DIM, ACCENT, DIM]);
    expect(svg).not.toContain('pt-sel');
  });

  it('不传低强调色时全部保持系列色（向后兼容）', () => {
    const svg = svgBars(rows, 320, 110, ACCENT, 1);
    expect(fills(barTags(svg))).toEqual([ACCENT, ACCENT, ACCENT]);
  });

  it('只有一条会话且被选中时全部用系列色', () => {
    const svg = svgBars([{ delta_pct: 42 }], 320, 110, ACCENT, 0, DIM);
    expect(fills(barTags(svg))).toEqual([ACCENT]);
    expect(svg).not.toContain('pt-sel');
  });

  it('越界/非整数选中下标不生效', () => {
    [99, -1, 1.5, null, undefined, 'x'].forEach(function (sel) {
      const svg = svgBars(rows, 320, 110, ACCENT, sel, DIM);
      expect(fills(barTags(svg))).toEqual([ACCENT, ACCENT, ACCENT]);
      expect(svg).not.toContain('pt-sel');
    });
  });

  it('没有有效 delta_pct 时返回空串', () => {
    expect(svgBars([], 320, 110, ACCENT)).toBe('');
    expect(
      svgBars([{ delta_pct: undefined }, { foo: 1 }, { delta_pct: 'x' }], 320, 110, ACCENT)
    ).toBe('');
  });

  it('最大点数 120 时柱宽占槽位 75%、保留可见间隔，圆角对齐 4dp', () => {
    const many = Array.from({ length: 120 }, function (_, i) {
      return { delta_pct: (i % 60) + 1 };
    });
    const tags = barTags(svgBars(many, 320, 110, ACCENT, null, DIM));
    expect(tags).toHaveLength(120);
    const widths = tags.map(function (tag) {
      return Number(/width="([\d.]+)"/.exec(tag)[1]);
    });
    // 320 / 120 * 0.75 = 2.0；小于槽位 2.67，柱间仍有约 0.7px 间隔。
    expect(Math.min.apply(null, widths)).toBeCloseTo(2.0, 5);
    expect(Math.max.apply(null, widths)).toBeCloseTo(2.0, 5);
    expect(tags.every((tag) => tag.includes('rx="4"'))).toBe(true);
  });
});

// 数据点计数：命中圈的 data-i 只在真正绘制的点出现，用来断言 null 行被跳过。
function pointCount(svg) {
  return (svg.match(/data-i=/g) || []).length;
}

describe('pickPairs 缺失值过滤', () => {
  it('null / undefined / 空串 / 缺键直接跳过，不经过 Number(null)=0', () => {
    const rows = [
      { ts: 1000, mah: 4400 },
      { ts: 2000, mah: null },
      { ts: null, mah: 4500 },
      { ts: 3000, mah: '' },
      { ts: '', mah: 4600 },
      { mah: 4700 },
      { ts: 4000 },
      { ts: 'x', mah: 4500 },
      { ts: 5000, mah: 'y' },
      { ts: 6000, mah: 4800 },
    ];
    expect(pickPairs(rows, 'ts', 'mah')).toEqual([
      { x: 1000, y: 4400, row: rows[0] },
      { x: 6000, y: 4800, row: rows[9] },
    ]);
  });

  it('行本身为 null 时跳过', () => {
    expect(pickPairs([null, { ts: 1, v: 2 }, undefined], 'ts', 'v')).toEqual([
      { x: 1, y: 2, row: { ts: 1, v: 2 } },
    ]);
  });

  it('全无效数据返回空数组', () => {
    expect(pickPairs([{ ts: null, v: null }, { ts: '', v: '' }, { foo: 1 }], 'ts', 'v')).toEqual(
      []
    );
  });
});

describe('svgLine / svgTsLine / svgScatter 对缺失值降级', () => {
  it('全无效数据返回空串（由调用方决定占位/隐藏）', () => {
    expect(svgLine([{ ts: null, mah: null }], 320, 110, ACCENT)).toBe('');
    expect(svgLine([], 320, 110, ACCENT)).toBe('');
    expect(svgTsLine([{ ts: 1, v: null }], 320, 110, ACCENT, 'v')).toBe('');
    expect(svgScatter([{ ts: 1, uv: '' }], 320, 110, ACCENT)).toBe('');
    expect(svgScatter([], 320, 110, ACCENT)).toBe('');
  });

  it('混有 null 行的折线只画有效点，且不会把 ts=0 假点算进量程', () => {
    const data = [
      { ts: null, mah: 9999 },
      { ts: 1000, mah: 4400 },
      { ts: null, mah: 4500 },
      { ts: 2000, mah: null },
      { ts: 3000, mah: 4600 },
    ];
    const svg = svgLine(data, 320, 110, ACCENT);
    expect(svg).toContain('<svg');
    expect(pointCount(svg)).toBe(2);
    // 两点 x 归一化后分别落在 5% / 95% 两端：ts=0 的假点不存在。
    expect(svg).toContain('M16.0,');
    expect(svg).toContain('304.0,');
    expect(svg).toMatch(/class="chart-area" d="M16\.0,[^\"]*L304\.0,109\.5L16\.0,109\.5Z"/);
  });

  it('只有一个时间坐标时不生成面积图形', () => {
    const single = [{ ts: 1, mah: 4400 }];
    expect(svgLine(single, 320, 110, ACCENT)).not.toContain('chart-area');
    expect(svgTsLine([...single, { ts: 1, mah: 4600 }], 320, 110, ACCENT, 'mah')).not.toContain(
      'chart-area'
    );
  });

  it('svgTsLine 把缺测两侧的孤立点画成独立点', () => {
    const data = [
      { ts: 2, v: 3 },
      { ts: 1, v: null },
      { ts: 0, v: 0 },
    ];
    const svg = svgTsLine(data, 320, 110, ACCENT, 'v');
    expect(pointCount(svg)).toBe(2);
    expect(svg).not.toContain('<path');
    const compact = svgTsLine(data, 320, 110, ACCENT, 'v', null, null, null, true);
    expect(compact.match(/<circle/g)).toHaveLength(2);
    expect(compact).not.toContain('<path');
  });

  it('svgScatter 混有 null 行时只画有效点', () => {
    const svg = svgScatter(
      [
        { ts: 1, uv: 4000 },
        { ts: 2, uv: null },
        { ts: 3, uv: 4200 },
      ],
      320,
      110,
      ACCENT
    );
    expect(pointCount(svg)).toBe(2);
  });

  it('放电稀疏点之间绘制无填充虚线，缺测优先断开', () => {
    const data = [
      { ts: 1, v: 1 },
      { ts: 401, v: 2, guide_before: true },
      { ts: 801, v: 3, guide_before: true, gaps_before: ['v'] },
      { ts: 1201, v: null },
      { ts: 1601, v: 5, guide_before: true },
    ];
    for (const compact of [false, true]) {
      const svg = svgTsLine(data, 320, 110, ACCENT, 'v', null, null, null, compact);
      const guide = svg.match(/class="ts-guide" d="([^"]+)" fill="none"/);
      expect(guide?.[1].match(/M/g)).toHaveLength(1);
      expect(svg).not.toContain('chart-area');
    }
  });

  it('svgTsLine 选中时画垂直游标，并用 domain 固定共享时间轴', () => {
    const data = [
      { ts: 1000, v: 1 },
      { ts: 2000, v: 2 },
      { ts: 3000, v: 3 },
    ];
    const svg = svgTsLine(data, 320, 110, ACCENT, 'v', null, 1, {
      min: 1000,
      max: 5000,
    });
    expect(svg).toContain('class="ts-cursor"');
    const cursorX = Number(/class="ts-cursor" x1="([\d.]+)"/.exec(svg)[1]);
    // domain 1000–5000 时 ts=2000 落在 27.5% 处（5% 留白 + 25%×90%），即 x=88
    expect(cursorX).toBeCloseTo(88, 0);
    expect(svg).toContain('class="pt-sel"');
    // 未选中时不应有游标；没有 domain 时仍在 5%–95% 的自动量程里
    expect(svgTsLine(data, 320, 110, ACCENT, 'v')).not.toContain('ts-cursor');
    const auto = svgTsLine(data, 320, 110, ACCENT, 'v', null, 1);
    expect(Number(/class="ts-cursor" x1="([\d.]+)"/.exec(auto)[1])).toBeCloseTo(160, 0);
  });
});

describe('svgTrack 多轨图轨道', () => {
  const data = [
    { ts: 1000, v: 1 },
    { ts: 2000, v: 3 },
    { ts: 3000, v: 2 },
  ];
  const hitXs = (svg) =>
    [...svg.matchAll(/class="pt" data-i="\d+" cx="([\d.]+)"/g)].map((match) => match[1]);

  it('全无效数据返回空串', () => {
    expect(svgTrack([{ ts: 1, v: null }], 600, 100, ACCENT, 'v')).toBe('');
  });

  it('画三档网格线，图内不写文字、不画面积与独立游标', () => {
    const svg = svgTrack(data, 600, 100, ACCENT, 'v', null, 1, { min: 1000, max: 3000 });
    expect(svg.match(/class="ts-grid"/g)).toHaveLength(3);
    expect(svg).not.toContain('<text');
    expect(svg).not.toContain('chart-area');
    expect(svg).not.toContain('ts-cursor');
    expect(svg).toContain('class="pt-sel"');
    expect(svg).toContain('class="ts-dot"');
    expect(pointCount(svg)).toBe(3);
  });

  it('与 svgTsLine 共用横轴映射：同一 domain 下命中圈 x 一致', () => {
    const domain = { min: 1000, max: 5000 };
    const track = svgTrack(data, 600, 100, ACCENT, 'v', null, null, domain);
    const line = svgTsLine(data, 600, 100, ACCENT, 'v', null, null, domain);
    expect(hitXs(track)).toEqual(hitXs(line));
  });

  it('量程退化时只画一条网格线', () => {
    const svg = svgTrack(
      [
        { ts: 1000, v: 2 },
        { ts: 2000, v: 2 },
      ],
      600,
      100,
      ACCENT,
      'v'
    );
    expect(svg.match(/class="ts-grid"/g)).toHaveLength(1);
  });

  it('调用方给定刻度时按给定值画网格线', () => {
    const svg = svgTrack(data, 600, 100, ACCENT, 'v', null, null, null, [3, 1]);
    expect(svg.match(/class="ts-grid"/g)).toHaveLength(2);
  });

  it('参考值纳入量程', () => {
    const svg = svgTrack(
      [
        { ts: 1, v: -2 },
        { ts: 2, v: -1 },
      ],
      600,
      100,
      ACCENT,
      'v',
      0
    );
    expect(svg.match(/class="ts-grid"/g)).toHaveLength(3);
  });
});

describe('svgEvidence 容量证据散点', () => {
  const points = [
    { x: 1000, y: 4600, rejected: false },
    { x: 2000, y: 9800, rejected: true },
    { x: 3000, y: 4500, rejected: false },
  ];
  const baseline = [
    { x: 1000, y: 4620 },
    { x: 3000, y: 4500 },
  ];

  it('有效点实心、未采信点空心且不靠颜色区分，基线单独画线', () => {
    const svg = svgEvidence(points, baseline, 320, 110, { color: ACCENT, sel: 1 });
    expect(pointCount(svg)).toBe(3);
    expect(svg).toContain('data-rej="1"');
    expect(svg).toContain('stroke-opacity=".55"');
    expect(svg).toMatch(/class="pt-sel"/);
    // 未采信点的可见圆是描边圆，不是实心填充。
    expect(svg).toMatch(/data-rej="1"[^>]*fill="none"/);
  });

  it('容量接近时仍保留至少 200 mAh 纵轴跨度', () => {
    const svg = svgEvidence(
      [
        { x: 1000, y: 4480 },
        { x: 2000, y: 4530 },
      ],
      [],
      320,
      110,
      {}
    );
    const ticks = Array.from(svg.matchAll(/<text[^>]*>(\d+)<\/text>/g), (match) =>
      Number(match[1])
    );
    expect(ticks).toEqual([4650, 4400]);
  });

  it('没有会话点但有基线时仍返回图；两者都为空返回空串', () => {
    const onlyBaseline = svgEvidence([], baseline, 320, 110, {});
    expect(onlyBaseline).toContain('<svg');
    expect(pointCount(onlyBaseline)).toBe(0);
    expect(svgEvidence([], [], 320, 110, {})).toBe('');
  });

  it('缺失坐标的点被跳过，不影响命中下标连续性', () => {
    const svg = svgEvidence(
      [
        { x: null, y: 4600, rejected: false },
        { x: 2000, y: 4500, rejected: false },
        { x: 3000, y: 'x', rejected: true },
      ],
      [],
      320,
      110,
      {}
    );
    expect(pointCount(svg)).toBe(1);
    expect(svg).toContain('data-i="0"');
  });

  it('按实际渲染宽度补偿轴字号，窄屏缩放后仍接近 12px 且不越出画布', () => {
    for (const renderedWidth of [256, 264, 305, 334, 390]) {
      const svg = svgEvidence(points, baseline, 320, 110, {
        color: ACCENT,
        renderedWidth,
      });
      const labels = Array.from(
        svg.matchAll(/<text[^>]*y="([\d.]+)"[^>]*font-size="([\d.]+)"/g),
        (match) => ({ y: Number(match[1]), size: Number(match[2]) })
      );
      expect(labels).toHaveLength(2);
      for (const label of labels) {
        const renderedSize = (label.size * renderedWidth) / 320;
        const renderedY = (label.y * renderedWidth) / 320;
        const renderedHeight = (110 * renderedWidth) / 320;
        expect(renderedSize).toBeCloseTo(12, 1);
        expect(renderedY - renderedSize * 0.9).toBeGreaterThanOrEqual(0);
        expect(renderedY).toBeLessThanOrEqual(renderedHeight);
      }
    }
  });
});

describe('svgTsLine 轴字号随渲染宽度补偿', () => {
  const data = [
    { ts: 1000, v: 1 },
    { ts: 2000, v: 3 },
    { ts: 3000, v: 2 },
  ];

  it('320px 双主题卡片宽度下实际字号仍为 12px', () => {
    for (const renderedWidth of [256, 264, 305, 334]) {
      const svg = svgTsLine(
        data,
        320,
        110,
        ACCENT,
        'v',
        null,
        null,
        null,
        false,
        false,
        renderedWidth
      );
      const sizes = Array.from(svg.matchAll(/font-size="([\d.]+)"/g), (match) => Number(match[1]));
      expect(sizes).toHaveLength(2);
      for (const size of sizes) {
        expect((size * renderedWidth) / 320).toBeCloseTo(12, 1);
      }
    }
  });
});
