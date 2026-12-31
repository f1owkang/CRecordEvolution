import { describe, expect, it } from 'vitest';
import { fmtShortDate } from '../core.js';
import { translate } from '../i18n.js';
import { buildTrendModel, setTileSelected } from './trendsModel.js';

const t = (key, vars) => translate('zh', key, vars);

describe('趋势到会话证据', () => {
  const charge = {
    start_ts: 1000,
    end_ts: 2000,
    delta_pct: 30,
    est_mah: 4500,
    valid: true,
  };
  const estimate = { ts: 2000, mah: 4500 };

  it('按结束时间关联会话，不把每日档案作为单次会话', () => {
    const trends = { estimates: [estimate], archive: [estimate], sessions: [charge] };
    const model = buildTrendModel(trends, t, 'zh', { cap: 0, ses: 0 });
    const evidence = { ts: 2000, kind: 'charge', charge };
    expect(model.capEvidence).toEqual(evidence);
    expect(model.sesEvidence).toEqual(evidence);
    const archive = buildTrendModel(trends, t, 'zh', { archive: 0 });
    expect(archive.capEvidence).toBeNull();
    expect(archive.sesEvidence).toBeNull();
  });

  it('未采信会话仍可从灰色点追溯，但不会出现在会话柱里', () => {
    const rejected = {
      ...charge,
      start_ts: 1100,
      valid: false,
      invalid_reason: 'temp_out_of_range',
    };
    const model = buildTrendModel(
      { estimates: [estimate], sessions: [rejected] },
      t,
      'zh',
      { cap: 0 },
      { showRejected: true }
    );
    expect(model.capEvidence).toEqual({ ts: 2000, kind: 'charge', charge: rejected });
    expect(model.sesEvidence).toBeNull();
    expect(model.capFormat(model.capRows[0])).toContain('未采信');
    expect(model.capFormat(model.capRows[0])).toContain('温度出界');
  });

  it('没有会话或同秒记录无法唯一确认时省略入口', () => {
    const none = buildTrendModel({ estimates: [estimate], sessions: [] }, t, 'zh', { cap: 0 });
    expect(none.capEvidence).toBeNull();
    const duplicate = { ...charge, start_ts: 1100 };
    const ambiguous = buildTrendModel(
      { estimates: [estimate], sessions: [charge, duplicate] },
      t,
      'zh',
      { cap: 0 }
    );
    expect(ambiguous.capEvidence).toBeNull();
  });
});

describe('容量证据散点', () => {
  const sessions = [
    {
      start_ts: 900,
      end_ts: 1000,
      start_cap: 20,
      end_cap: 40,
      delta_pct: 20,
      est_mah: 4600,
      valid: true,
    },
    {
      start_ts: 1900,
      end_ts: 2000,
      start_cap: 20,
      end_cap: 60,
      delta_pct: 40,
      est_mah: 9800,
      valid: false,
      invalid_reason: 'outlier',
    },
    {
      start_ts: 2900,
      end_ts: 3000,
      start_cap: 20,
      end_cap: 65,
      delta_pct: 45,
      est_mah: 4500,
      valid: true,
    },
  ];
  const estimates = [
    { ts: 1000, mah: 4620 },
    { ts: 3000, mah: 4500 },
  ];

  it('默认只画有效样本 + 采信基线，未采信只保留计数', () => {
    const model = buildTrendModel({ estimates, sessions }, t, 'zh', {});
    expect(
      model.capRows.map(function (row) {
        return row.end_ts;
      })
    ).toEqual([1000, 3000]);
    expect(model.evidenceCounts).toEqual({ valid: 2, rejected: 1 });
    expect(model.baselineCount).toBe(1);
    expect(model.capSvg).not.toContain('data-rej');
    expect(model.capSvg).toContain('stroke-opacity=".55"');
    expect(model.capCaption).toContain('2 个点');
    expect(model.capCaption).toContain('4,500–4,600 mAh');
    // 计数只在胶囊/图例出现一次，caption 不重复
    expect(model.capCaption).not.toContain('未采信');
  });

  it('打开未采信后加入离群点，计数与量程同步变化', () => {
    const model = buildTrendModel({ estimates, sessions }, t, 'zh', {}, { showRejected: true });
    expect(
      model.capRows.map(function (row) {
        return row.end_ts;
      })
    ).toEqual([1000, 2000, 3000]);
    expect(model.capSvg).toContain('data-rej="1"');
    expect(model.capCaption).toContain('3 个点');
    expect(model.capCaption).toContain('4,500–9,800 mAh');
  });

  it('缺少估算值的会话不画点，未采信原因未知时不编造', () => {
    const model = buildTrendModel(
      {
        estimates,
        sessions: [
          null,
          { end_ts: 1000, est_mah: null, valid: false, invalid_reason: 'mystery' },
          { end_ts: 2000, est_mah: 4500, valid: false, invalid_reason: 'mystery' },
        ],
      },
      t,
      'zh',
      {},
      { showRejected: true }
    );
    expect(model.capRows).toHaveLength(1);
    expect(model.capFormat(model.capRows[0])).toContain('原因未记录');
  });
});

describe('容量趋势未选中摘要', () => {
  const sessions = [
    {
      start_ts: 900,
      end_ts: 1000,
      start_cap: 20,
      end_cap: 40,
      delta_pct: 20,
      est_mah: 4480,
      valid: true,
    },
    {
      start_ts: 2900,
      end_ts: 3000,
      start_cap: 20,
      end_cap: 65,
      delta_pct: 45,
      est_mah: 4530,
      valid: true,
    },
    {
      start_ts: 3900,
      end_ts: 4000,
      start_cap: 20,
      end_cap: 40,
      delta_pct: 20,
      est_mah: 9800,
      valid: false,
      invalid_reason: 'outlier',
    },
  ];
  const estimates = [
    { ts: 1000, mah: 4480 },
    { ts: 3000, mah: 4530 },
  ];

  it('显示最近采信点与采信区间的容量变化', () => {
    const model = buildTrendModel({ sessions, estimates }, t, 'zh', {});
    expect(model.capSummary).toEqual({
      latest: `最近采信 ${fmtShortDate('zh', 3000)} · 4,530 mAh`,
      change: '区间变化 +50 mAh（+1.1%）',
    });
  });

  it('展开未采信点不改变摘要的采信口径', () => {
    const hidden = buildTrendModel({ sessions, estimates }, t, 'zh', {});
    const expanded = buildTrendModel({ sessions, estimates }, t, 'zh', {}, { showRejected: true });
    expect(expanded.capRows).toHaveLength(3);
    expect(expanded.capSummary).toEqual(hidden.capSummary);
  });

  it('只有一个采信点时不编造区间变化', () => {
    const model = buildTrendModel(
      { sessions: [sessions[1]], estimates: [estimates[1]] },
      t,
      'zh',
      {}
    );
    expect(model.capSummary.latest).toContain('4,530 mAh');
    expect(model.capSummary.change).toBeNull();
  });

  it('没有采信点时不给摘要', () => {
    const model = buildTrendModel(
      { sessions: [sessions[2]], estimates: [estimates[1]] },
      t,
      'zh',
      {},
      { showRejected: true }
    );
    expect(model.capSummary).toBeNull();
  });

  it('英文摘要使用同一组数据的本地化文案', () => {
    const en = (key, vars) => translate('en', key, vars);
    const model = buildTrendModel({ sessions, estimates }, en, 'en', {});
    expect(model.capSummary.latest).toBe(`Latest counted ${fmtShortDate('en', 3000)} · 4,530 mAh`);
    expect(model.capSummary.change).toBe('Range change +50 mAh (+1.1%)');
  });
});

describe('趋势图实际宽度传给轴标签', () => {
  const sessions = [
    { start_ts: 900, end_ts: 1000, delta_pct: 20, est_mah: 4500, valid: true },
    { start_ts: 2900, end_ts: 3000, delta_pct: 30, est_mah: 4530, valid: true },
  ];
  const trends = {
    sessions,
    estimates: [
      { ts: 1000, mah: 4500 },
      { ts: 3000, mah: 4530 },
    ],
    discharge: [{ ts: 2000, uah_mah: 120 }],
  };

  it('容量散点与折线瓦片都按渲染宽度得到接近 12px 的轴字号', () => {
    const model = buildTrendModel(trends, t, 'zh', {}, { renderedWidth: 264 });
    const sizes = Array.from(model.capSvg.matchAll(/font-size="([\d.]+)"/g), (match) =>
      Number(match[1])
    );
    expect(sizes).toHaveLength(2);
    for (const size of sizes) expect((size * 264) / 320).toBeCloseTo(12, 1);
    const tileSizes = Array.from(model.tiles[0].big.matchAll(/font-size="([\d.]+)"/g), (match) =>
      Number(match[1])
    );
    expect(tileSizes).toHaveLength(2);
    for (const size of tileSizes) expect((size * 264) / 320).toBeCloseTo(12, 1);
  });
});

describe('buildTrendModel 长期容量档案', () => {
  it('档案点按时间升序、最新值折算为 mAh 并标注永久保留', () => {
    const model = buildTrendModel(
      {
        archive: [
          { ts: 2000, mah: 4500 },
          { ts: 1000, mah: 4600 },
        ],
      },
      t,
      'zh',
      {}
    );
    expect(
      model.archiveRows.map(function (row) {
        return row.ts;
      })
    ).toEqual([1000, 2000]);
    expect(model.archiveVal).toBe('4,500 mAh');
    expect(model.archiveSvg).toContain('<svg');
    expect(model.archiveCap).toContain('2 个点');
    expect(model.archiveCap).toContain('每日汇总，永久保留');
    // 档案是独立数据源：只有档案时趋势页也要有内容。
    expect(model.hasAnyData).toBeTruthy();
  });

  it('档案卡使用原始最新值并为聚合点标注均值', () => {
    const archive = [{ ts: 2000, mah: 4500, average_days: 2 }];
    const archive_latest = { ts: 2000, mah: 4000 };
    const model = buildTrendModel({ archive, archive_latest }, t, 'zh', {});
    expect(model.archiveVal).toBe('4,000 mAh');
    expect(model.archiveFormat(model.archiveRows[0])).toContain('4,500 mAh · 区间均值');
  });

  it('单个档案点只给点数和说明，不拼日期区间', () => {
    const model = buildTrendModel({ archive: [{ ts: 1000, mah: 4600 }] }, t, 'zh', {});
    expect(model.archiveCap).toBe('1 个点 · 每日汇总，永久保留');
    expect(model.archiveVal).toBe('4,600 mAh');
  });

  it('无档案时不出图，空文档返回 hasAnyData=false', () => {
    const empty = buildTrendModel({ archive: [] }, t, 'zh', {});
    expect(empty.archiveSvg).toBe('');
    expect(empty.archiveRows).toEqual([]);
    expect(empty.hasAnyData).toBeFalsy();
  });

  it('档案点按读数复用容量格式（时间 · mAh）', () => {
    const model = buildTrendModel({ archive: [{ ts: 1000, mah: 4600 }] }, t, 'zh', {});
    const text = model.archiveFormat(model.archiveRows[0]);
    expect(text).toContain('4,600 mAh');
    expect(text).toContain('·');
  });
});

describe('充电会话 delta_pct 缺值过滤', () => {
  it('null/undefined/空串/非数字不进入会话柱，0 与数字字符串仍保留', () => {
    const sessions = [
      { end_ts: 1000, delta_pct: null, valid: true, est_mah: 4500 },
      { end_ts: 2000, valid: true, est_mah: 4500 },
      { end_ts: 3000, delta_pct: '', valid: true, est_mah: 4500 },
      { end_ts: 4000, delta_pct: 'abc', valid: true, est_mah: 4500 },
      { end_ts: 5000, delta_pct: 0, valid: true, est_mah: 4500 },
      { end_ts: 6000, delta_pct: '20', valid: true, est_mah: 4500 },
      { end_ts: 7000, delta_pct: 30, valid: false, est_mah: 4500 },
    ];
    const model = buildTrendModel({ sessions }, t, 'zh', {});
    expect(model.sesRows.map((row) => row.end_ts)).toEqual([5000, 6000]);
    expect(model.sesVal).toBe('电量 +20%');
    expect(model.sesCap).toContain('2 次充电');
    expect(model.sesBig).toContain('<svg');
  });
});

describe('CCCT 文案走 i18n', () => {
  const trends = { ccct: [{ ts: 1000, secs: 780 }] };

  it('最新值与逐点读数都通过 health_ccct_value 本地化', () => {
    const zhTile = buildTrendModel(trends, t, 'zh', {}).tiles.find((tile) => tile.key === 'ccct');
    expect(zhTile.value).toBe('13.0 分钟');
    expect(zhTile.format(zhTile.rows[0])).toContain('13.0 分钟');
    const en = (key, vars) => translate('en', key, vars);
    const enTile = buildTrendModel(trends, en, 'en', {}).tiles.find((tile) => tile.key === 'ccct');
    expect(enTile.value).toBe('13.0 min');
    expect(enTile.format(enTile.rows[0])).toContain('13.0 min');
  });

  it('使用调用方传入的 t，不按 lang 硬编码单位', () => {
    const marked = (key, vars) => key + '=' + (vars?.n ?? '');
    const tile = buildTrendModel(trends, marked, 'en', {}).tiles.find(
      (item) => item.key === 'ccct'
    );
    expect(tile.value).toBe('health_ccct_value=13.0');
    expect(tile.format(tile.rows[0])).toContain('health_ccct_value=13.0');
  });
});

describe('setTileSelected 小图选中按 key 保存', () => {
  const base = { cap: null, archive: null, ses: null, tiles: {} };

  it('切换图不丢前一张选中，点空白只清当前图', () => {
    const discharge = setTileSelected(base, 'discharge', 0);
    const both = setTileSelected(discharge, 'rest', 1);
    expect(both.tiles).toEqual({ discharge: 0, rest: 1 });
    expect(discharge.tiles).toEqual({ discharge: 0 });
    expect(setTileSelected(both, 'rest', null).tiles).toEqual({ discharge: 0 });
    expect(setTileSelected(both, 'discharge', null).tiles).toEqual({ rest: 1 });
    expect(setTileSelected(both, 'rest', 1)).toBe(both);
  });

  it('模型按 sel.tiles 同时高亮多张小图的选中点', () => {
    const trends = {
      discharge: [
        { ts: 1000, uah_mah: 100 },
        { ts: 2000, uah_mah: 200 },
      ],
      rest_points: [
        { ts: 1000, uv: 4000000 },
        { ts: 2000, uv: 3900000 },
      ],
    };
    const model = buildTrendModel(trends, t, 'zh', { tiles: { discharge: 0, rest: 1 } });
    const discharge = model.tiles.find((tile) => tile.key === 'discharge');
    const rest = model.tiles.find((tile) => tile.key === 'rest');
    expect(discharge.big).toContain('pt-sel');
    expect(rest.big).toContain('pt-sel');
    const onlyDischarge = buildTrendModel(trends, t, 'zh', { tiles: { discharge: 0 } });
    expect(onlyDischarge.tiles.find((tile) => tile.key === 'rest').big).not.toContain('pt-sel');
  });
});
