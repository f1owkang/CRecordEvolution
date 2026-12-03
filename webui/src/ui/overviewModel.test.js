import { describe, expect, it } from 'vitest';
import { translate } from '../i18n.js';
import { buildOverviewModel } from './overviewModel.js';

const zh = (key, vars) => translate('zh', key, vars);
const en = (key, vars) => translate('en', key, vars);

// 概览 JSON 的最小夹具：只保留模型读取的字段，其余由用例覆盖。
function doc(extra) {
  return {
    channel: 'stable',
    design_mah: 5000,
    est_mah: 4600,
    full_mah: 4800,
    cycles: 300,
    pct: 96,
    samples: 12,
    cycle_equiv: 120.5,
    r_moh: 35.2,
    temp_c: 31.5,
    samples_n: 4200,
    recent: [{ ts: 1700000000, mah: 4600 }],
    ...extra,
  };
}

describe('buildOverviewModel 健康度主卡', () => {
  it('有实测估算时健康度与副标题取估算/设计', () => {
    const m = buildOverviewModel(doc(), 'zh', zh);
    expect(m.pctText).toBe('92');
    expect(m.subText).toBe('4600 / 5000 mAh');
    expect(m.tempText).toBe('温度 31.5 ℃');
  });

  it('没有实测估算时回退内核健康度，但状态是学习中', () => {
    const m = buildOverviewModel(doc({ est_mah: null }), 'zh', zh);
    expect(m.pctText).toBe('96');
    expect(m.healthState).toBe('learning');
    expect(m.badgeText).toBe('学习中');
  });

  it('健康度状态覆盖正常/不可用/存疑/过期', () => {
    expect(buildOverviewModel(doc({}), 'zh', zh)).toMatchObject({
      healthState: 'ready',
      badgeText: '实测',
      badgeClass: 'badge meas',
    });
    expect(buildOverviewModel(doc({ design_mah: null }), 'zh', zh)).toMatchObject({
      healthState: 'unavailable',
      badgeText: '不可用',
      badgeClass: 'badge muted',
    });
    expect(
      buildOverviewModel(doc({ quality: { ok: false, spread_pct: 20 } }), 'zh', zh)
    ).toMatchObject({ healthState: 'uncertain', badgeText: '存疑', badgeClass: 'badge warn' });
    expect(buildOverviewModel(doc({ est_age_sec: 15 * 86400 }), 'zh', zh)).toMatchObject({
      healthState: 'stale',
      badgeText: '已过期',
      badgeClass: 'badge muted',
    });
    // 14 天内仍视为正常，边界不提前告警
    expect(buildOverviewModel(doc({ est_age_sec: 13 * 86400 }), 'zh', zh).healthState).toBe(
      'ready'
    );
  });

  it('后端 evidence.status 优先，旧文档仍回退前端推导', () => {
    const stale = buildOverviewModel(doc({ evidence: { status: 'stale' } }), 'zh', zh);
    expect(stale).toMatchObject({ healthState: 'stale', badgeText: '已过期' });
    // 后端说 ready 时即使本地口径看起来存疑，也以后端为准。
    const ready = buildOverviewModel(
      doc({ quality: { ok: false }, evidence: { status: 'ready' } }),
      'zh',
      zh
    );
    expect(ready).toMatchObject({ healthState: 'ready', badgeText: '实测' });
    expect(buildOverviewModel(doc({ evidence: { status: 'error' } }), 'zh', zh).healthState).toBe(
      'error'
    );
  });

  it('解释行展示样本/来源/更新时间/质量，缺失字段自动省略', () => {
    const m = buildOverviewModel(
      doc({
        est_source: 'counter',
        est_age_sec: 7200,
        quality: { ok: true, spread_pct: 12, grade: 'good' },
      }),
      'zh',
      zh
    );
    expect(m.estMetaText).toBe('依据 有效样本 12 · 更新于 2 小时前');
    const minimal = buildOverviewModel(doc({}), 'zh', zh);
    expect(minimal.estMetaText).toBe('依据 有效样本 12');
    const english = buildOverviewModel(
      doc({ est_source: 'integral', est_age_sec: 900, quality: { ok: false, grade: 'poor' } }),
      'en',
      en
    );
    expect(english.estMetaText).toBe('Based on 12 samples · Updated 15 min ago');
  });

  it('缺设计容量和内核健康度时展示原因，不把旧估算来源套给缺失值', () => {
    const m = buildOverviewModel(
      doc({ design_mah: null, pct: null, est_source: 'counter' }),
      'zh',
      zh
    );
    expect(m.pctText).toBeNull();
    expect(m.estMetaText).toBe('');
    expect(m.unavailableText).toBe('设计容量未知，暂无法计算健康度');
    expect(m.badgeText).toBe('不可用');
  });

  it('放电显示实时电量和带符号读数，不显示残留的充电进度', () => {
    const m = buildOverviewModel(
      doc({
        live: {
          status: 'Discharging',
          cap: 0,
          current_ua: -850000,
          power_mw: -3400,
          charging: { start_cap: 20, eta_min: 30 },
        },
      }),
      'en',
      en
    );
    expect(m.charge).toMatchObject({ cap: 0, statusText: 'Discharging', metaText: null });
    expect(m.charge.metrics.map(({ value }) => value)).toEqual(['-0.85 A', '-3.4 W']);
  });
});

describe('buildOverviewModel 趋势与终点预测', () => {
  it('显著衰减展示每周斜率与周级终点预测', () => {
    const m = buildOverviewModel(
      doc({ trend_state: 'significant', trend_mah_per_week: -3.5, weeks_to_80: 4 }),
      'zh',
      zh
    );
    expect(m.trendText).toBe('每周衰减 3.5 mAh');
    expect(m.lifeText).toBe('约 4 周后降至 80%');
  });

  it('终点预测按月换算，英文单周用单数', () => {
    const months = buildOverviewModel(
      doc({ trend_state: 'significant', trend_mah_per_week: -3.5, weeks_to_80: 100 }),
      'en',
      en
    );
    expect(months.lifeText).toBe('About 23 months to 80% at this rate');
    const week = buildOverviewModel(doc({ weeks_to_80: 1 }), 'en', en);
    expect(week.lifeText).toBe('About 1 week to 80% at this rate');
  });

  it('缺 weeks_to_80 或非正数时不显示预测', () => {
    expect(buildOverviewModel(doc(), 'zh', zh).lifeText).toBeNull();
    expect(buildOverviewModel(doc({ weeks_to_80: 0 }), 'zh', zh).lifeText).toBeNull();
  });

  it('稳定与积累中趋势的文案与天数', () => {
    expect(buildOverviewModel(doc({ trend_state: 'stable' }), 'zh', zh).trendText).toBe(
      '无显著变化'
    );
    const ins = buildOverviewModel(
      doc({ trend_state: 'insufficient', trend_span_day: 5 }),
      'zh',
      zh
    );
    expect(ins.trendText).toBe('数据积累中 · 5/28 天');
  });
});
