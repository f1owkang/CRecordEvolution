import { describe, expect, it } from 'vitest';
import { fmtTs } from '../core.js';
import { translate } from '../i18n.js';
import { buildHealthModel, healthTrendRevision } from './healthModel.js';

const t = (key, vars) => translate('zh', key, vars);

function doc(extra) {
  return {
    design_mah: 5000,
    est_mah: 4500,
    full_mah: 4800,
    samples: 42,
    est_source: 'counter',
    est_age_sec: 7200,
    evidence: {
      algorithm_version: 'stable-1',
      calibration_version: 'v3',
      battery_epoch: '#1',
    },
    quality: {
      ok: true,
      spread_pct: 4,
      grade: 'good',
      channels: 4,
      calibrated: true,
      ema_mah: 4500,
      mid_mah: 4600,
      dis_mah: 4480,
      full_mah: 4800,
    },
    ...extra,
  };
}

const trends = {
  archive: [
    { ts: 1700000000, mah: 4620 },
    { ts: 1701000000, mah: 4500 },
  ],
  ica_peaks: [
    { ts: 1700000000, peak_uv: 4200000, peak_h_rel: 1.08 },
    { ts: 1701000000, peak_uv: 4210000, peak_h_rel: 1.12 },
  ],
  ccct: [{ ts: 1701000000, secs: 780, vw_lo: 4201000, vw_hi: 4303000 }],
  rest_points: [{ ts: 1701000000, uv: 3951000, cap: 62 }],
  discharge: [{ ts: 1701000000, uah_mah: 2350, implied_mah: 4480 }],
};

describe('healthTrendRevision 观测更新信号', () => {
  it('只响应估算和各自观测变化，跳过常规轮询以及旧档案', () => {
    const input = {
      evidence: { battery_since: 100, updated_at: 180, value_mah: 4500 },
      discharge_recent: [{ ts: 140, secs: 20, uah_mah: 500 }],
      rest_points: [{ ts: 150, uv: 4000000 }],
      ccct: [{ ts: 160, secs: 780 }],
      ica_peaks: [{ ts: 170, peak_h_rel: 1.05 }],
    };
    const key = healthTrendRevision(input);
    expect(healthTrendRevision({ ...input, updated: 'later', live: { current_ua: -99 } })).toBe(
      key
    );
    expect(
      healthTrendRevision({ ...input, evidence: { ...input.evidence, updated_at: 190 } })
    ).not.toBe(key);
    for (const field of ['discharge_recent', 'rest_points', 'ccct', 'ica_peaks']) {
      const [point] = input[field];
      expect(healthTrendRevision({ ...input, [field]: [{ ...point, ts: 200 }, point] })).not.toBe(
        key
      );
      expect(healthTrendRevision({ ...input, [field]: [{ ...point, ts: 99 }, point] })).toBe(key);
    }
  });
});

describe('buildHealthModel 健康页', () => {
  it('主卡及默认档案读数使用原始最新值，聚合末点保留均值', () => {
    const archive = [
      { ts: 1700000000, mah: 5000 },
      { ts: 1701000000, mah: 4500, average_days: 2 },
    ];
    const archive_latest = { ts: 1701000000, mah: 4000 };
    const model = buildHealthModel(doc(), { archive, archive_latest }, 'zh', t);
    expect(model.archive.preview.value).toBe('4,000 mAh');
    expect(model.archive.latest).toMatchObject({ value: '4,000 mAh', exact: true });
    expect(model.archive.points.at(-1)).toMatchObject({ value: '4,500 mAh', averaged: true });
    const legacy = buildHealthModel(doc(), { archive }, 'zh', t);
    expect(legacy.archive.latest).toMatchObject({ value: '4,500 mAh', exact: false });
  });
  it('沿用旧快照的容量、来源和相对更新时间', () => {
    const model = buildHealthModel(doc(), trends, 'zh', t);
    expect(model.pctText).toBe('90');
    expect(model.capacities.map((row) => row.value)).toEqual(['4,500 mAh', '5,000 mAh']);
    expect(model.evidence).toEqual({
      samples: '42',
      updated: '2 小时前',
      source: '电量计',
      note: '充入电量取自电量计起止读数之差。',
      versions: ['算法 stable-1', '校准 v3', '电池档案 #1'],
    });
  });

  it('用本次校准解释估算更新，兼容最近充电来源字段', () => {
    const evidence = {
      battery_since: 0,
      value_mah: 4900,
      source: 'counter',
      update_source: 'discharge',
      updated_at: 1701000000,
    };
    const model = buildHealthModel(
      doc({ evidence, est_updated: evidence.updated_at }),
      null,
      'zh',
      t
    );
    expect(model.evidence).toMatchObject({
      updated: '2 小时前',
      sourceLabel: '最近估算更新来源',
      source: '放电差分校准',
      note: '当前估算最近一次更新采用了放电期间的电量计差分。',
    });
  });

  it('当前电池的容量、健康度和估算依据使用同一证据快照', () => {
    const battery_since = 1690000000;
    const updated_at = 1701000000;
    const evidence = {
      battery_since,
      status: 'ready',
      value_mah: 5200,
      design_mah: 5600,
      sample_count: 8,
      source: 'integral',
      updated_at,
    };
    const input = doc({ evidence, est_updated: updated_at });
    const current = buildHealthModel(input, null, 'zh', t);
    expect(current.pctText).toBe('93');
    expect(current.capacities.map((row) => row.value)).toEqual(['5,200 mAh', '5,600 mAh']);
    expect(current.evidence).toMatchObject({
      samples: '8',
      updated: '2 小时前',
      source: '电流积分',
      note: '充入电量由会话中的电流按时间累计得出。',
    });
    const mismatched = buildHealthModel({ ...input, est_updated: battery_since }, null, 'zh', t);
    expect(mismatched.evidence.updated).toBe(fmtTs('zh', updated_at));
  });

  it('换电池学习时不显示旧估算、来源或采信时间，内核值保留口径标签', () => {
    const learning = buildHealthModel(
      doc({
        pct: 97,
        evidence: {
          battery_since: 2000,
          status: 'learning',
          design_mah: 5000,
          source: 'counter',
          updated_at: 1500,
          sample_count: 3,
          battery_epoch: '#2',
        },
      }),
      null,
      'zh',
      t
    );
    expect(learning.pctText).toBe('97');
    expect(learning.outcomeNote).toBe('内核报告');
    expect(learning.capacities.map((row) => row.value)).toEqual(['—', '5,000 mAh']);
    expect(learning.evidence).toEqual({
      source: '',
      samples: '3',
      updated: '',
      note: '正在积累可用于估算的充电记录。',
      versions: ['电池档案 #2'],
    });
  });

  it('四路互检保留原始 mAh，所有柱使用同一比例', () => {
    const model = buildHealthModel(doc(), trends, 'zh', t);
    expect(model.quality.rows.map((row) => row.text)).toEqual([
      '4,500 mAh',
      '4,600 mAh',
      '4,480 mAh',
      '4,800 mAh',
    ]);
    expect(model.quality.rows[0].pct).toBe(93.75);
    expect(model.quality.rows[3].pct).toBe(100);
    expect(model.quality.grade).toBe('质量良好');
    expect(model.quality.spread).toBe('差异 4%');
    expect(model.quality.calibration).toBe('已校准');
  });

  it('长期档案按日期排序，使用实际容量范围并跳过缺失值', () => {
    const archive = [
      { ts: 1701000000, mah: 4500 },
      { ts: 1720000000, mah: null },
      { ts: 1700000000, mah: 4620 },
      { ts: null, mah: 5000 },
    ];
    const model = buildHealthModel(doc(), { archive }, 'zh', t);
    expect(model.archive.points.map((point) => point.value)).toEqual(['4,620 mAh', '4,500 mAh']);
    expect(model.archive.scale).toEqual(['4,620', '4,500']);
    expect(model.archive.caption).toBe('每日汇总 · 2 个点');
    expect(model.archive.svg(1)).toContain('pt-sel');
    const empty = buildHealthModel(doc(), { archive: [] }, 'zh', t);
    expect(empty.archive).toBeNull();
  });

  it('长期档案的跨年日期可辨，单点英语文案使用单数', () => {
    const archive = [
      { ts: Date.UTC(2024, 5, 1) / 1000, mah: 4620 },
      { ts: Date.UTC(2025, 5, 1) / 1000, mah: 4500 },
    ];
    const en = (key, vars) => translate('en', key, vars);
    const model = buildHealthModel(doc(), { archive }, 'en', en);
    expect(model.archive.range).toMatch(/2024.*2025/);
    const one = buildHealthModel(doc(), { archive: archive.slice(0, 1) }, 'en', en);
    expect(one.archive.caption).toBe('Daily summary · 1 point');
    expect(one.archive.scale).toEqual([]);
  });

  it('高级观测保留最新特征及计算口径', () => {
    const model = buildHealthModel(doc(), trends, 'zh', t);
    expect(model.advanced[0]).toMatchObject({ value: '1.12×', note: '峰位 4.210 V' });
    expect(model.advanced[1]).toMatchObject({ value: '13.0 分钟', note: '4.201 → 4.303 V' });
    expect(model.advanced[2]).toMatchObject({ value: '2,350 mAh', note: '隐含容量 4,480 mAh' });
    expect(model.advanced[3]).toMatchObject({ value: '3.951 V', note: '当时电量 62%' });
  });

  it('没有快照或趋势时全部降级，缺失字段不会显示为 0', () => {
    const model = buildHealthModel(null, null, 'zh', t);
    expect(model.pctText).toBeNull();
    expect(model.capacities.map((row) => row.value)).toEqual(['—', '—']);
    expect(model.evidence).toEqual({
      source: '',
      samples: '',
      updated: '',
      note: '',
      versions: [],
    });
    expect(model.quality).toBeNull();
    expect(model.archive).toBeNull();
    expect(model.advanced.map((row) => row.value)).toEqual(Array(4).fill('数据积累中'));
  });

  it('明确的未校准标记可读，缺失版本保持省略', () => {
    const model = buildHealthModel(
      doc({ evidence: { algorithm_version: 'ml-1', calibration_version: 'uncalibrated' } }),
      trends,
      'zh',
      t
    );
    expect(model.evidence.versions).toEqual(['算法 ml-1', '未校准']);
    const omitted = buildHealthModel(
      doc({ evidence: { algorithm_version: 'stable-1' } }),
      null,
      'zh',
      t
    );
    expect(omitted.evidence.versions).toEqual(['算法 stable-1']);
  });

  it('主卡只缩略绘制最近的档案记录，保留完整档案和超 100% 读数', () => {
    const now = 1750000000;
    const archive = [
      { ts: now, mah: 5100 },
      { ts: now - 220 * 86400, mah: 5300 },
      { ts: now - 8 * 86400, mah: 5200 },
    ];
    const model = buildHealthModel(doc({ est_mah: 5200 }), { archive }, 'zh', t);
    expect(model.pctText).toBe('104');
    expect(model.archive.points).toHaveLength(3);
    expect(model.archive.preview.value).toBe('5,100 mAh');
    expect(model.archive.preview.start).toBe(model.archive.points[1].date);
    expect(model.archive.preview.end).toBe(model.archive.points[2].date);
    expect(model.archive.preview.svg().match(/class="pt"/g)).toHaveLength(2);
    const one = buildHealthModel(doc(), { archive: archive.slice(0, 2) }, 'zh', t);
    expect(one.archive.preview).toBeFalsy();
  });
});
