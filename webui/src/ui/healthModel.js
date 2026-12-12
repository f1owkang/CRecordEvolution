import { CHART_W, fmtFix, fmtGroup, fmtInt, fmtMah, fmtShortDate, fmtTs } from '../core.js';
import { ascByTs, svgLine } from '../charts.js';
import { plural } from '../i18n.js';
import { buildOverviewModel, overviewAgeText } from './overviewModel.js';

const QUAL_CHANNELS = ['ema', 'mid', 'dis', 'full'];
const ARCHIVE_CHART_H = 144;

function isPositive(value) {
  return Number.isFinite(Number(value)) && Number(value) > 0;
}

function capacityText(value) {
  return isPositive(value) ? fmtGroup(value) + ' mAh' : '—';
}

// 保留原始 mAh，柱长以同组最大容量为基准，仅辅助比较。
function qualityModel(quality, t) {
  if (!quality) return null;
  const measures = QUAL_CHANNELS.map((key) => ({
    key,
    value: quality[key + '_mah'],
    label: t('ch_' + key),
  })).filter((row) => isPositive(row.value));
  if (!measures.length) return null;
  const max = Math.max(...measures.map((row) => Number(row.value)));
  const rows = measures.map((row) => ({
    ...row,
    text: capacityText(row.value),
    pct: (Number(row.value) / max) * 100,
  }));
  const good = quality.grade ? quality.grade === 'good' : quality.ok === true;
  const grade = quality.grade || (quality.ok == null ? '' : good ? 'good' : 'poor');
  return {
    rows,
    grade: grade ? t('health_grade_' + grade) : '',
    good,
    spread:
      quality.spread_pct != null
        ? t('health_quality_spread', { n: fmtInt(quality.spread_pct) })
        : '',
    calibration:
      quality.calibrated == null
        ? ''
        : t(quality.calibrated ? 'health_quality_calibrated' : 'health_quality_uncalibrated'),
  };
}

function archiveDate(lang, ts, showYear) {
  const date = fmtShortDate(lang, ts);
  if (!showYear) return date;
  const year = new Date(Number(ts) * 1000).getFullYear();
  return lang === 'zh' ? `${year}/${date}` : `${date}, ${year}`;
}

function archiveModel(trends, lang) {
  const archived = Array.isArray(trends?.archive) ? trends.archive : [];
  const rows = ascByTs(
    archived.filter(
      (row) => Number.isSafeInteger(Number(row?.ts)) && Number(row.ts) > 0 && isPositive(row.mah)
    )
  );
  if (!rows.length) return null;
  const firstTs = rows[0].ts;
  const rawLatest = trends?.archive_latest;
  const exact =
    Number.isSafeInteger(rawLatest?.ts) &&
    rawLatest.ts >= rows.at(-1).ts &&
    isPositive(rawLatest.mah);
  const latestRow = exact ? rawLatest : rows.at(-1);
  const lastTs = latestRow.ts;
  const showYear =
    new Date(Number(firstTs) * 1000).getFullYear() !==
    new Date(Number(lastTs) * 1000).getFullYear();
  const capacities = rows.map((row) => Number(row.mah));
  const high = Math.max(...capacities);
  const low = Math.min(...capacities);
  const firstDate = archiveDate(lang, firstTs, showYear);
  const lastDate = archiveDate(lang, lastTs, showYear);
  const recent = rows.filter((row) => row.ts >= lastTs - 180 * 86400);
  const preview = recent[0].ts < lastTs && {
    start: archiveDate(lang, recent[0].ts, showYear),
    end: lastDate,
    value: capacityText(latestRow.mah),
    svg: () => svgLine(recent, CHART_W, 72, 'var(--accent)'),
  };
  return {
    preview,
    latest: { value: capacityText(latestRow.mah), date: lastDate, exact },
    points: rows.map((row) => ({
      ts: row.ts,
      date: archiveDate(lang, row.ts, showYear),
      value: capacityText(row.mah),
      averaged: row.average_days > 1,
    })),
    range: firstDate === lastDate ? lastDate : `${firstDate} – ${lastDate}`,
    scale: high === low ? [] : [fmtGroup(high), fmtGroup(low)],
    caption: plural(lang, rows.length, 'health_archive_caption_one', 'health_archive_caption'),
    svg: (selected) => svgLine(rows, CHART_W, ARCHIVE_CHART_H, 'var(--accent)', null, selected),
  };
}

function lastWith(rows, key) {
  if (!Array.isArray(rows)) return null;
  for (let i = rows.length - 1; i >= 0; i--) {
    const row = rows[i];
    if (row && row[key] != null && row[key] !== '' && Number.isFinite(Number(row[key]))) return row;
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
        ica && isPositive(ica.peak_uv)
          ? t('health_ica_voltage', { n: fmtFix(Number(ica.peak_uv) / 1e6, 3) })
          : '',
    },
    {
      key: 'ccct',
      label: t('hist_trend_ccct'),
      pending: !ccct,
      value: ccct
        ? t('health_ccct_value', { n: fmtFix(Number(ccct.secs) / 60, 1) })
        : t('health_pending'),
      note:
        ccct && Number(ccct.vw_lo) > 0 && Number(ccct.vw_hi) > Number(ccct.vw_lo)
          ? fmtFix(Number(ccct.vw_lo) / 1e6, 3) + ' → ' + fmtFix(Number(ccct.vw_hi) / 1e6, 3) + ' V'
          : '',
    },
    {
      key: 'discharge',
      label: t('hist_trend_discharge'),
      pending: !discharge,
      value: discharge ? fmtMah(discharge.uah_mah) : t('health_pending'),
      note:
        discharge && discharge.implied_mah != null
          ? t('health_discharge_note', { n: fmtGroup(discharge.implied_mah) })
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

function evidenceModel(doc, estimate, healthState, lang, t) {
  const evidence = doc?.evidence;
  const profiled = evidence?.battery_since != null;
  const samples = evidence?.sample_count ?? (profiled ? null : doc?.samples);
  const updated = evidence?.updated_at ?? (profiled ? null : doc?.est_updated);
  const ageSec = doc?.est_age_sec;
  const currentUpdate = isPositive(updated) && updated > (evidence?.battery_since ?? 0);
  // 相对时长必须对应同一笔估算。新版缺失更新时间时不沿用旧读数。
  const useAge =
    ageSec != null &&
    Number(ageSec) >= 0 &&
    (updated != null ? currentUpdate && doc.est_updated === updated : !profiled);
  const hasEstimate = isPositive(estimate);
  const age = hasEstimate
    ? (useAge && overviewAgeText(Number(ageSec), t)) || (currentUpdate && fmtTs(lang, updated))
    : '';
  const source = evidence?.update_source ?? evidence?.source ?? (profiled ? null : doc?.est_source);
  const calibrated = source === 'mid' || source === 'discharge';
  const sourceKey =
    calibrated || source === 'counter' || source === 'integral' ? source : 'unknown';
  const versions = [];
  if (evidence?.algorithm_version) {
    versions.push(t('health_algorithm', { v: evidence.algorithm_version }));
  }
  if (evidence?.calibration_version) {
    versions.push(
      evidence.calibration_version === 'uncalibrated'
        ? t('health_quality_uncalibrated')
        : t('health_calibration', { v: evidence.calibration_version })
    );
  }
  if (evidence?.battery_epoch) {
    versions.push(t('health_battery_epoch', { v: evidence.battery_epoch }));
  }
  return {
    samples: isPositive(samples) ? fmtGroup(samples) : '',
    updated: age || '',
    source: hasEstimate ? t('health_source_' + sourceKey) : '',
    ...(calibrated ? { sourceLabel: t('health_evidence_update_source') } : {}),
    note:
      healthState === 'learning'
        ? t('health_evidence_learning')
        : hasEstimate && sourceKey !== 'unknown'
          ? t('health_evidence_' + sourceKey)
          : '',
    versions,
  };
}

// 百分比、容量和证据使用同一电池档案的快照。没有档案字段的旧数据保留原有回退。
function buildHealthModel(doc, trends, lang, t) {
  const evidence = doc?.evidence;
  const profiled = evidence?.battery_since != null;
  const learning = evidence?.status === 'learning';
  const estimate = learning ? null : (evidence?.value_mah ?? (profiled ? null : doc?.est_mah));
  const design = evidence?.design_mah ?? (profiled ? null : doc?.design_mah);
  const { healthState, badgeClass, badgeText, pctText, unavailableText } = buildOverviewModel(
    doc ? { ...doc, est_mah: estimate, design_mah: design } : null,
    lang,
    t
  );
  return {
    badgeClass,
    badgeText,
    pctText,
    outcomeNote:
      pctText != null
        ? isPositive(estimate) && isPositive(design)
          ? ''
          : t('health_kernel_reading')
        : healthState === 'learning'
          ? ''
          : unavailableText || t('health_unavailable'),
    capacities: [
      { key: 'estimate', label: t('health_capacity_estimate'), value: capacityText(estimate) },
      { key: 'design', label: t('health_capacity_design'), value: capacityText(design) },
    ],
    evidence: evidenceModel(doc, estimate, healthState, lang, t),
    quality: qualityModel(learning ? null : doc?.quality, t),
    archive: archiveModel(trends, lang),
    advanced: advancedModel(trends, t),
  };
}

// 复用概览已下发的更新信号，无需为轮询增加历史查询。
function healthTrendRevision(doc) {
  const start = doc?.evidence?.battery_since ?? 0;
  const latest = (rows, accept) => Array.isArray(rows) && rows.find((row) => row && accept(row));
  const currentBattery = (row) => row.ts > start;
  return JSON.stringify([
    doc?.evidence?.updated_at ?? doc?.est_updated,
    doc?.evidence?.value_mah ?? doc?.est_mah,
    latest(doc?.discharge_recent, (row) => row.ts - row.secs > start),
    latest(doc?.rest_points, currentBattery),
    latest(doc?.ccct, currentBattery),
    latest(doc?.ica_peaks, (row) => currentBattery(row) && row.peak_h_rel != null),
  ]);
}

export { buildHealthModel, healthTrendRevision };
