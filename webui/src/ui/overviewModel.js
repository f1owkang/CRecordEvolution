import { plural } from '../i18n.js';
import {
  CHART_W,
  CHART_H,
  chargeActive,
  fmtGroup,
  fmtInt,
  fmtFix,
  fmtMah,
  fmtShortDate,
  fmtTemp,
} from '../core.js';
import { ascByTs, pickPairs, svgLine, svgTsLine } from '../charts.js';

// 质量哨兵的四路容量口径，数组顺序即详情里的展示顺序
const QUAL_CHANNELS = ['ema', 'mid', 'dis', 'full'];
const EST_SPARK_W = 104;
const EST_SPARK_H = 44;

// 估算超过这个时长仍未被新会话刷新就标「已过期」：容量估算本身是慢变量，
// 14 天足以排除一次放电校准的正常间隔，又不会把一个月不充电误报成失效。
const HEALTH_STALE_SEC = 14 * 86400;

// 数值字段可能缺失/为 null：只有有限数才参与展示，其余返回 null 由调用方省略。
function finiteNumber(v) {
  if (v == null || v === '') return null;
  const n = Number(v);
  return isFinite(n) ? n : null;
}

// 充电状态：Charging/Full/Discharging 之外（含未知字符串）统一「未充电」；
// 只有 charging 会话、没有 status 的旧数据按充电中处理（否则卡片没有状态可显示）。
function chargeStatusText(live, t) {
  if (live.status === 'Charging') return t('charge_status_charging');
  if (live.status === 'Full') return t('charge_status_full');
  if (live.status === 'Discharging') return t('charge_status_discharging');
  if (live.status == null && live.charging) return t('charge_status_charging');
  if (live.status != null) return t('charge_status_idle');
  return null;
}

// 实时电流/功率/电压：单位换算只在展示层，数字与单位之间留空格。
function chargeMetric(t, labelKey, value) {
  return value == null ? null : { key: labelKey, label: t(labelKey), value };
}

function chargeCurrent(ua) {
  const n = finiteNumber(ua);
  return n == null ? null : fmtFix(n / 1e6, 2) + ' A';
}

function chargePower(mw) {
  const n = finiteNumber(mw);
  return n == null ? null : fmtFix(n / 1000, 1) + ' W';
}

function chargeVoltage(uv) {
  const n = finiteNumber(uv);
  return n == null ? null : fmtFix(n / 1e6, 2) + ' V';
}

// 本次会话：61% → 76% · 已充 1,234 mAh · 12 分钟；cap 缺失时回退 live.cap，
// start_cap/acc_uah/secs 各自缺失时只省略对应分段，不输出占位符。
function chargeSessionText(live, t) {
  const c = live.charging;
  if (!c || typeof c !== 'object') return null;
  const parts = [];
  const startCap = finiteNumber(c.start_cap);
  const endCap = finiteNumber(c.cap != null ? c.cap : live.cap);
  if (startCap != null && endCap != null) {
    parts.push(t('charge_soc', { a: fmtInt(startCap), b: fmtInt(endCap) }));
  }
  const accUah = finiteNumber(c.acc_uah);
  if (accUah != null) parts.push(t('charge_added', { mah: fmtGroup(accUah / 1000) }));
  const secs = finiteNumber(c.secs);
  if (secs != null && secs >= 0) {
    parts.push(t('charge_duration', { n: fmtInt(Math.round(secs / 60)) }));
  }
  return parts.length ? parts.join(' · ') : null;
}

// 预计充满：<60 分钟按分钟，≥60 分钟拆成「x 小时 y 分钟」，整点小时省略分钟。
function chargeEtaText(live, t) {
  const c = live.charging;
  const n = c && typeof c === 'object' ? finiteNumber(c.eta_min) : null;
  if (n == null || n < 0) return null;
  const min = Math.round(n);
  if (min < 60) return t('charge_eta_min', { n: fmtInt(min) });
  const h = Math.floor(min / 60);
  const m = min % 60;
  return m
    ? t('charge_eta_hm', { h: fmtInt(h), m: fmtInt(m) })
    : t('charge_eta_h', { h: fmtInt(h) });
}

// 实时卡只展示已读到的字段，充电进度与 ETA 仅随充电状态显示。
function buildChargeModel(doc, lang, t) {
  const live = doc?.live;
  if (!live || typeof live !== 'object') return null;
  const rawCap = finiteNumber(live.cap ?? live.charging?.cap);
  const cap = rawCap != null && rawCap >= 0 && rawCap <= 100 ? Math.round(rawCap) : null;
  const active = live.status !== 'Discharging' && chargeActive(doc);
  const metrics = [
    chargeMetric(t, 'charge_current', chargeCurrent(live.current_ua)),
    chargeMetric(t, 'charge_power', chargePower(live.power_mw)),
    chargeMetric(t, 'charge_voltage', chargeVoltage(live.voltage_uv)),
  ].filter(function (item) {
    return item != null;
  });
  const statusText = chargeStatusText(live, t);
  if (cap == null && !statusText && !metrics.length && !active) return null;
  return {
    title: t('charge_title'),
    cap,
    statusText,
    statusClass: active ? 'meas' : 'kernel',
    metrics,
    metaText: active ? chargeSessionText(live, t) : null,
    etaText: active ? chargeEtaText(live, t) : null,
  };
}

const DEVICE_FIELDS = [
  ['model', 'overview_device_model'],
  ['battery_technology', 'overview_battery_technology'],
  ['battery_model', 'overview_battery_model'],
];

function buildDeviceModel(device, t) {
  const rows = [];
  for (const [key, labelKey] of DEVICE_FIELDS) {
    const raw = device?.[key];
    const value = typeof raw === 'string' ? raw.trim() : '';
    if (value) rows.push({ key, label: t(labelKey), value });
  }
  return rows.length ? { title: t('overview_device_title'), rows } : null;
}

// 主卡副标题：优先「估算 / 设计」，其次内核满充容量，最后用一个不换行空格占位
function overviewSubText(doc, hasEst, est, design, t) {
  if (!doc) return t('loading');
  if (hasEst) return fmtGroup(est) + ' / ' + fmtGroup(design) + ' mAh';
  if (doc.full_mah != null) return t('sub_full', { mah: fmtGroup(doc.full_mah) });
  return '\u00a0';
}

// 容量趋势格：stable / insufficient 优先，其次按周斜率走回升 / 衰减文案
function overviewTrendText(doc, hasTrendMahPerWeek, trendMahPerWeek, t) {
  if (doc && doc.trend_state === 'stable') return t('trend_stable');
  if (doc && doc.trend_state === 'insufficient') {
    return (
      t('trend_insufficient') +
      (doc.trend_span_day != null ? t('trend_days', { n: fmtInt(doc.trend_span_day) }) : '')
    );
  }
  if (!hasTrendMahPerWeek) return '—';
  if (trendMahPerWeek < 0) return t('trend_down', { n: fmtFix(Math.abs(trendMahPerWeek), 1) });
  return t('trend_up', { n: fmtFix(trendMahPerWeek, 1) });
}

function overviewQualDetail(quality, t) {
  return QUAL_CHANNELS.filter(function (channelKey) {
    return quality[channelKey + '_mah'] != null;
  }).map(function (channelKey) {
    return t('ch_' + channelKey) + ' ' + fmtMah(quality[channelKey + '_mah']);
  });
}

// 估算解释行只保留「多少证据 + 多新」：来源口径与质量等级各自有独立卡片/状态，
// 不再挤在健康主卡里；两段都缺失时整行不出现。
function overviewAgeText(sec, t) {
  if (sec == null || !isFinite(sec)) return '';
  if (sec < 3600) return t('overview_age_min', { n: Math.max(1, Math.round(sec / 60)) });
  if (sec < 86400) return t('overview_age_hour', { n: Math.round(sec / 3600) });
  return t('overview_age_day', { n: Math.round(sec / 86400) });
}

function overviewEstMeta(doc, lang, t) {
  if (!doc) return '';
  const parts = [];
  if (doc.samples != null && isFinite(Number(doc.samples))) {
    parts.push(
      plural(lang, doc.samples, 'overview_meta_samples_one', 'overview_meta_samples', {
        n: fmtInt(doc.samples),
      })
    );
  }
  if (doc.est_age_sec != null) {
    const age = overviewAgeText(Number(doc.est_age_sec), t);
    if (age) parts.push(t('overview_meta_updated', { age }));
  }
  return parts.length ? t('overview_meta_evidence', { list: parts.join(' · ') }) : '';
}

function overviewSparkRange(lang, firstTs, lastTs) {
  const first = fmtShortDate(lang, firstTs);
  const last = fmtShortDate(lang, lastTs);
  return first === last ? first : first + ' – ' + last;
}

// 健康度状态（ready/learning/unavailable/uncertain/stale）由字段推导：
// 设计容量缺失=不可用；还没有采信估算=学习中；互检不一致=存疑；估算太久未刷新
// =已过期；其余=正常。未知字段不猜测，按已有证据降级。
const BACKEND_HEALTH_CLASS = {
  ready: 'meas',
  learning: 'kernel',
  unavailable: 'muted',
  uncertain: 'warn',
  stale: 'muted',
  error: 'warn',
};

function healthStatus(doc, hasEst, quality) {
  if (!doc) return null;
  // 后端 MetricStatus 是权威状态；只有旧 daemon 没有 evidence 时才退回前端推导。
  const backend = doc.evidence && doc.evidence.status;
  if (backend && BACKEND_HEALTH_CLASS[backend]) {
    return { state: backend, cls: BACKEND_HEALTH_CLASS[backend] };
  }
  if (!(finiteNumber(doc.design_mah) > 0)) return { state: 'unavailable', cls: 'muted' };
  if (!hasEst) return { state: 'learning', cls: 'kernel' };
  if (quality && quality.ok === false) return { state: 'uncertain', cls: 'warn' };
  const age = finiteNumber(doc.est_age_sec);
  if (age != null && age > HEALTH_STALE_SEC) return { state: 'stale', cls: 'muted' };
  return { state: 'ready', cls: 'meas' };
}

// 概览页的派生模型：纯函数，只把 JSON 文档变成可渲染的字符串 / 布尔 / 点集，
// 不调 hook、不碰 DOM，便于单测与逐字符比对。
function buildOverviewModel(doc, lang, t) {
  const design = finiteNumber(doc?.design_mah);
  const est = finiteNumber(doc?.est_mah);
  const full = finiteNumber(doc?.full_mah);
  const hasEst = est > 0 && design > 0;
  const kernelPct = finiteNumber(doc?.pct);
  const pctText = hasEst
    ? String(Math.round((est / design) * 100))
    : kernelPct != null
      ? fmtInt(kernelPct)
      : null;
  const status = healthStatus(doc, hasEst, doc ? doc.quality : null);
  const badgeClass = 'badge ' + (status ? status.cls : 'kernel');
  const badgeText = status ? t('health_status_' + status.state) : '';
  const healthState = status ? status.state : null;
  const subText = overviewSubText(doc, hasEst, est, design, t);
  const trendMahPerWeek = doc ? Number(doc.trend_mah_per_week) : NaN;
  const hasTrendMahPerWeek = doc && doc.trend_mah_per_week != null && isFinite(trendMahPerWeek);
  const trendText = overviewTrendText(doc, hasTrendMahPerWeek, trendMahPerWeek, t);
  // 趋势线端点由后端给出（与 recent 同一份 estimates 拟合）；旧 JSON 没有这两个
  // 字段时不画虚线，避免前端拿首点+斜率外推导致线整体偏移。
  const trendLine =
    doc && doc.trend_from_mah != null && doc.trend_to_mah != null
      ? { from: Number(doc.trend_from_mah), to: Number(doc.trend_to_mah) }
      : null;
  const quality = doc ? doc.quality : null;
  const qualityOk = quality != null && quality.ok != null;
  const qualityDetailText = qualityOk
    ? t('qual_detail', { list: overviewQualDetail(quality, t).join(' / ') })
    : '';
  const qualityText = qualityOk
    ? t('qual_summary', {
        state: quality.ok ? t('qual_ok') : t('qual_bad'),
        n: quality.spread_pct,
      })
    : t('qual_insufficient');
  // 温度 meta 行：temp_c 缺失时整行省略（不显示占位符）；数值与 ℃ 之间留空格。
  const tempC = doc ? Number(doc.temp_c) : NaN;
  const tempText =
    doc != null && doc.temp_c != null && isFinite(tempC)
      ? t('label_temp') + ' ' + fmtTemp(lang, tempC, 1)
      : null;
  const recent = doc && Array.isArray(doc.recent) ? doc.recent : [];
  const recentAsc = ascByTs(recent);
  const designOK = design != null && Number(design) > 0;
  const showEst = designOK || recent.length > 0;
  const estPoints = pickPairs(recentAsc, 'ts', 'mah');
  // recent 已由后端按当前电池档案筛选：直接复用容量估算点，至少两点才构成走势。
  const estTrend =
    estPoints.length >= 2
      ? {
          svg: svgTsLine(
            recentAsc,
            EST_SPARK_W,
            EST_SPARK_H,
            'var(--data-capacity)',
            'mah',
            null,
            null,
            null,
            true,
            true
          ),
          label:
            t('panel_est') +
            ' · ' +
            t('health_capacity_estimate') +
            ' · ' +
            overviewSparkRange(lang, estPoints[0].x, estPoints[estPoints.length - 1].x) +
            ' · ' +
            t('est_cap_latest', {
              mah: fmtGroup(estPoints[estPoints.length - 1].y),
            }),
        }
      : null;
  const latest = recentAsc.length ? recentAsc[recentAsc.length - 1] : null;
  // 选中点高亮要重画 SVG：estSvg 返回一个按选中下标生成图的函数，
  // 组件只负责把当前下标传进来（图表数据仍全部来自这里）。
  const estSvg = function (sel) {
    return estPoints.length
      ? svgLine(recentAsc, CHART_W, CHART_H, 'var(--accent)', trendLine, sel)
      : '';
  };
  const capParts = [];
  if (latest != null) capParts.push(t('est_cap_latest', { mah: fmtGroup(latest.mah) }));
  if (doc && doc.samples_n != null)
    capParts.push(
      plural(
        lang,
        doc.samples_n,
        'samples_one',
        'samples_many',
        { n: fmtGroup(doc.samples_n) },
        'samples_zero'
      )
    );
  const estCap = capParts.join(' · ');
  return {
    healthState,
    badgeClass,
    badgeText,
    pctText,
    subText,
    capacities: hasEst ? { estimate: fmtGroup(est), design: fmtGroup(design) } : null,
    fullText: full > 0 ? fmtMah(full) : '—',
    cyclesText: doc && doc.cycles != null ? t('cycles_value', { n: fmtGroup(doc.cycles) }) : '—',
    cyceqText:
      doc && doc.cycle_equiv != null ? t('cyceq_value', { n: fmtFix(doc.cycle_equiv, 2) }) : '—',
    rmohText: doc && doc.r_moh != null ? fmtFix(doc.r_moh, 1) + ' mΩ' : t('rmoh_collecting'),
    trendText,
    qualityOk,
    qualityText,
    qualityDetailText,
    showEst,
    tempText,
    estMetaText: hasEst ? overviewEstMeta(doc, lang, t) : '',
    unavailableText: doc ? t(design > 0 ? 'health_unavailable' : 'health_design_missing') : null,
    estSvg,
    estPoints,
    estCap,
    estTrend,
    charge: buildChargeModel(doc, lang, t),
    device: buildDeviceModel(doc?.device, t),
  };
}

export { buildOverviewModel, buildChargeModel, overviewAgeText };
