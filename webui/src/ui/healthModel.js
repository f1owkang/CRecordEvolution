import { CHART_H, CHART_W, fmtFix, fmtGroup, fmtInt, fmtShortDate } from '../core.js';
import { ascByTs, svgLine } from '../charts.js';
import { buildOverviewModel, overviewAgeText } from './overviewModel.js';

const QUAL_CHANNELS = ['ema', 'mid', 'dis', 'full'];

function sourceText(doc, t) {
  if (!doc) return '';
  const evidence = doc.evidence;
  const source =
    evidence?.battery_since != null ? evidence.source : (evidence?.source ?? doc.est_source);
  if (source === 'counter') return t('health_source_counter');
  if (source === 'integral') return t('health_source_integral');
  return t('health_source_unknown');
}

// 四路容量转成可比较的行：保留原始 mAh，柱长按本组最大值归一，仅辅助阅读。
function qualityModel(doc, t) {
  const quality = doc?.quality;
  if (!quality) return null;
  const rows = QUAL_CHANNELS.map(function (key) {
    return { key: key, value: quality[key + '_mah'], label: t('ch_' + key) };
  }).filter(function (row) {
    return row.value != null && isFinite(Number(row.value));
  });
  if (!rows.length) return null;
  const max = Math.max.apply(
    null,
    rows.map(function (row) {
      return Number(row.value);
    })
  );
  rows.forEach(function (row) {
    row.text = fmtInt(row.value) + ' mAh';
    row.pct = max > 0 ? Math.max(6, Math.round((Number(row.value) / max) * 100)) : 0;
  });
  const gradeKey = quality.grade ? 'health_grade_' + quality.grade : '';
  const grade = gradeKey
    ? t(gradeKey)
    : quality.ok
      ? t('health_grade_good')
      : t('health_grade_poor');
  return {
    rows: rows,
    grade: grade,
    good: quality.grade ? quality.grade === 'good' : quality.ok === true,
    spread: t('health_quality_spread', {
      n: fmtInt(quality.spread_pct),
      channels: fmtInt(quality.channels != null ? quality.channels : rows.length),
    }),
    calibration: quality.calibrated
      ? t('health_quality_calibrated')
      : t('health_quality_uncalibrated'),
    empty: false,
  };
}

function archiveModel(trends, lang, t) {
  const rows = ascByTs(Array.isArray(trends?.archive) ? trends.archive : []).filter(function (row) {
    return (
      row &&
      Number.isSafeInteger(Number(row.ts)) &&
      Number(row.ts) > 0 &&
      isFinite(Number(row.mah)) &&
      Number(row.mah) > 0
    );
  });
  if (!rows.length) {
    return { rows: [], count: 0, svg: '', value: '—', caption: '' };
  }
  const latest = rows[rows.length - 1];
  const range =
    rows.length > 1 ? fmtShortDate(lang, rows[0].ts) + ' – ' + fmtShortDate(lang, latest.ts) : '';
  const caption =
    rows.length > 1
      ? t('health_archive_caption', { n: fmtGroup(rows.length), range: range })
      : t('health_archive_caption_one', { n: fmtGroup(rows.length) });
  return {
    rows: rows,
    count: rows.length,
    svg: svgLine(rows, CHART_W, CHART_H, 'var(--accent)', null, null),
    value: fmtInt(latest.mah) + ' mAh',
    caption: caption,
  };
}

function lastWith(rows, key) {
  if (!Array.isArray(rows)) return null;
  for (let i = rows.length - 1; i >= 0; i--) {
    const row = rows[i];
    if (row && row[key] != null && isFinite(Number(row[key]))) return row;
  }
  return null;
}

function advancedModel(trends, t) {
  const ica = lastWith(trends?.ica_peaks, 'peak_h_rel');
  const ccct = lastWith(trends?.ccct, 'secs');
  const discharge = lastWith(trends?.discharge, 'uah_mah');
  const rest = lastWith(trends?.rest_points, 'uv');
  return [
    {
      key: 'ica',
      label: t('hist_trend_ica'),
      pending: !ica,
      value: ica ? fmtFix(Number(ica.peak_h_rel), 2) + '×' : t('health_pending'),
      note:
        ica && isFinite(Number(ica.peak_uv)) && Number(ica.peak_uv) > 0
          ? t('health_ica_voltage', { n: fmtFix(Number(ica.peak_uv) / 1e6, 3) })
          : '',
    },
    {
      key: 'ccct',
      label: t('hist_trend_ccct'),
      pending: !ccct,
      value: ccct ? fmtFix(Number(ccct.secs) / 60, 1) + ' min' : t('health_pending'),
      note:
        ccct && Number(ccct.vw_lo) > 0 && Number(ccct.vw_hi) > Number(ccct.vw_lo)
          ? fmtFix(Number(ccct.vw_lo) / 1e6, 3) + ' → ' + fmtFix(Number(ccct.vw_hi) / 1e6, 3) + ' V'
          : '',
    },
    {
      key: 'discharge',
      label: t('hist_trend_discharge'),
      pending: !discharge,
      value: discharge ? fmtInt(discharge.uah_mah) + ' mAh' : t('health_pending'),
      note:
        discharge && discharge.implied_mah != null
          ? t('health_discharge_note', { n: fmtInt(discharge.implied_mah) })
          : '',
    },
    {
      key: 'rest',
      label: t('hist_trend_rest'),
      pending: !rest,
      value: rest ? fmtFix(Number(rest.uv) / 1e6, 3) + ' V' : t('health_pending'),
      note:
        rest?.cap != null && Number.isFinite(Number(rest.cap))
          ? t('health_rest_soc', { n: fmtInt(rest.cap) })
          : '',
    },
  ];
}

function latestEvidenceSession(evidence) {
  const since = evidence?.battery_since;
  if (!Number.isSafeInteger(since) || !Array.isArray(evidence.session_ids)) return null;
  for (const id of evidence.session_ids) {
    const match = typeof id === 'string' && /^(\d+)-(\d+)$/.exec(id);
    if (!match) continue;
    const start = Number(match[1]);
    const end = Number(match[2]);
    if (Number.isSafeInteger(start) && Number.isSafeInteger(end) && start > since && end >= start) {
      return { kind: 'charge', ts: end, charge: { start_ts: start } };
    }
  }
  return null;
}

function capacityText(value) {
  return Number(value) > 0 && Number.isFinite(Number(value)) ? fmtGroup(value) + ' mAh' : '—';
}

// 健康页的派生模型：复用概览的健康/质量字段，再叠加历史命令带来的档案与高级观测。
// 所有字段缺失时都返回可渲染的空值，不把缺失伪装成 0。
function buildHealthModel(doc, trends, lang, t) {
  const overview = buildOverviewModel(doc, lang, t);
  const pct = overview.pctText != null ? Number(overview.pctText) : null;
  const ringPct = pct != null && isFinite(pct) ? Math.max(0, Math.min(100, pct)) : 0;
  const quality = qualityModel(doc, t);
  const archive = archiveModel(trends, lang, t);
  const evidence = doc?.evidence;
  const learning = overview.healthState === 'learning';
  const age =
    !learning &&
    doc?.est_age_sec != null &&
    (evidence?.battery_since == null || evidence.updated_at > evidence.battery_since)
      ? overviewAgeText(Number(doc.est_age_sec), t)
      : '';
  const grade = !learning && doc?.quality?.grade ? t('health_grade_' + doc.quality.grade) : '';
  const samples = evidence?.sample_count ?? doc?.samples;
  const tech = [];
  if (evidence?.algorithm_version) {
    tech.push(t('health_algorithm', { v: evidence.algorithm_version }));
  }
  if (evidence?.calibration_version) {
    tech.push(
      evidence.calibration_version === 'uncalibrated'
        ? t('health_quality_uncalibrated')
        : t('health_calibration', { v: evidence.calibration_version })
    );
  }
  if (evidence?.battery_epoch) {
    tech.push(t('health_battery_epoch', { v: evidence.battery_epoch }));
  }
  return {
    overview: overview,
    pct: pct,
    ringPct: ringPct,
    pctText: overview.pctText,
    unavailableText: overview.unavailableText,
    capacities: [
      {
        key: 'estimate',
        label: t('health_capacity_estimate'),
        value: capacityText(evidence?.value_mah ?? doc?.est_mah),
      },
      {
        key: 'design',
        label: t('health_capacity_design'),
        value: capacityText(evidence?.design_mah ?? doc?.design_mah),
      },
    ],
    evidence: {
      summary: [
        samples != null ? t('health_meta_samples', { n: fmtGroup(samples) }) : '',
        age ? t('overview_meta_updated', { age }) : '',
      ]
        .filter(Boolean)
        .join(' · '),
      source: learning ? '' : sourceText(doc, t),
      session: learning ? null : latestEvidenceSession(evidence),
      grade,
      tech,
    },
    chain: [
      {
        key: 'samples',
        label: t('health_chain_samples'),
        value: samples != null ? fmtGroup(samples) : '—',
      },
      {
        key: 'sessions',
        label: t('health_chain_sessions'),
        value: doc?.sessions_n != null ? fmtGroup(doc.sessions_n) : '—',
      },
      {
        key: 'raw',
        label: t('health_chain_raw'),
        value: doc?.samples_n != null ? fmtGroup(doc.samples_n) : '—',
      },
      {
        key: 'archive',
        label: t('health_chain_archive'),
        value: archive.count ? fmtGroup(archive.count) : '—',
      },
    ],
    flow: t('health_chain_flow'),
    quality: quality,
    archive: archive,
    advanced: advancedModel(trends, t),
  };
}

export { buildHealthModel };
