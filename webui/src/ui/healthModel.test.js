import { describe, expect, it } from 'vitest';
import { translate } from '../i18n.js';
import { buildHealthModel } from './healthModel.js';

const t = (key, vars) => translate('zh', key, vars);

function doc(extra) {
  return {
    design_mah: 5000,
    est_mah: 4500,
    full_mah: 4800,
    cycles: 210,
    cycle_equiv: 1.42,
    samples: 42,
    sessions_n: 37,
    samples_n: 1420,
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

describe('buildHealthModel 健康页证据摘录', () => {
  it('健康度、容量与证据链来自电池快照', () => {
    const m = buildHealthModel(doc(), trends, 'zh', t);
    expect(m.pctText).toBe('90');
    expect(m.ringPct).toBe(90);
    expect(m.capacities.map((row) => row.value)).toEqual(['4,500 mAh', '5,000 mAh']);
    expect(m.evidence.summary).toBe('有效样本 42 · 更新于 2 小时前');
    expect(m.evidence.source).toBe('电量计');
    expect(m.evidence.grade).toBe('质量良好');
    expect(m.evidence.tech).toEqual(['算法 stable-1', '校准 v3', '档案 #1']);
    expect(m.chain.map((row) => row.value)).toEqual(['42', '37', '1,420', '2']);
  });

  it('档案学习中隐藏旧来源、旧更新时间与旧会话，只链接新档案会话', () => {
    const battery_since = 2000;
    const evidence = {
      battery_since,
      status: 'learning',
      source: 'counter',
      updated_at: 1500,
      session_ids: ['1000-1500', '2000-2100'],
    };
    const learning = buildHealthModel(
      doc({ est_mah: null, samples: null, evidence }),
      null,
      'zh',
      t
    );
    expect(learning.evidence).toMatchObject({ source: '', summary: '', session: null });
    const ready = buildHealthModel(
      doc({
        evidence: {
          ...evidence,
          status: 'ready',
          source: 'integral',
          updated_at: 2700,
          session_ids: [...evidence.session_ids, '2200-2700'],
        },
      }),
      null,
      'zh',
      t
    );
    expect(ready.evidence.session).toEqual({
      kind: 'charge',
      ts: 2700,
      charge: { start_ts: 2200 },
    });
    expect(ready.evidence.summary).toContain('更新于');
  });

  it('四路互检保留原始 mAh，并以相对柱长辅助阅读', () => {
    const m = buildHealthModel(doc(), trends, 'zh', t);
    expect(m.quality.rows.map((row) => row.text)).toEqual([
      '4500 mAh',
      '4600 mAh',
      '4480 mAh',
      '4800 mAh',
    ]);
    expect(m.quality.rows[3].pct).toBe(100);
    expect(m.quality.grade).toBe('质量良好');
    expect(m.quality.spread).toContain('4%');
    expect(m.quality.calibration).toBe('已校准');
  });

  it('长期档案取最新值、范围与点数，空档案不编造', () => {
    const m = buildHealthModel(doc(), trends, 'zh', t);
    expect(m.archive.value).toBe('4500 mAh');
    expect(m.archive.count).toBe(2);
    expect(m.archive.caption).toContain('2 个点');
    expect(m.archive.caption).toContain('每日汇总');
    expect(m.archive.svg).toContain('<svg');
    const empty = buildHealthModel(doc(), { archive: [] }, 'zh', t);
    expect(empty.archive.value).toBe('—');
    expect(empty.archive.caption).toBe('');
    expect(empty.archive.svg).toBe('');
  });

  it('高级观测取最新特征并标注计算口径', () => {
    const m = buildHealthModel(doc(), trends, 'zh', t);
    expect(m.advanced[0].value).toBe('1.12×');
    expect(m.advanced[0].note).toBe('峰位 4.210 V');
    expect(m.advanced[1].value).toBe('13.0 min');
    expect(m.advanced[1].note).toBe('4.201 → 4.303 V');
    expect(m.advanced[2].value).toBe('2350 mAh');
    expect(m.advanced[2].note).toContain('4480 mAh');
    expect(m.advanced[3]).toMatchObject({ value: '3.951 V', note: '当时电量 62%' });
  });

  it('没有快照或趋势时全部降级为不可用/积累中，不把缺失当 0', () => {
    const m = buildHealthModel(null, null, 'zh', t);
    expect(m.pctText).toBeNull();
    expect(m.ringPct).toBe(0);
    expect(m.capacities.map((row) => row.value)).toEqual(['—', '—']);
    expect(m.evidence.summary).toBe('');
    expect(m.chain.map((row) => row.value)).toEqual(['—', '—', '—', '—']);
    expect(m.quality).toBeNull();
    expect(m.archive.count).toBe(0);
    expect(m.advanced.map((row) => row.value)).toEqual(Array(4).fill('数据积累中'));
  });

  it('未校准证据不拼成「校准 未校准」', () => {
    const m = buildHealthModel(
      doc({
        evidence: {
          algorithm_version: 'ml-1',
          calibration_version: 'uncalibrated',
          battery_epoch: '#2',
        },
      }),
      trends,
      'zh',
      t
    );
    expect(m.evidence.tech).toEqual(['算法 ml-1', '未校准', '档案 #2']);
  });

  it('健康度超过 100% 时环形进度夹到 100，不改数字文本', () => {
    const m = buildHealthModel(doc({ est_mah: 5200 }), trends, 'zh', t);
    expect(m.pctText).toBe('104');
    expect(m.ringPct).toBe(100);
  });
});
