import {
  CHART_H,
  CHART_W,
  REASON_KEY,
  fmtGroup,
  fmtFix,
  fmtInt,
  fmtMah,
  fmtShortDate,
  fmtTs,
} from '../core.js';
import { plural } from '../i18n.js';
import {
  ascByTs,
  pickPairs,
  svgBars,
  svgEvidence,
  svgLine,
  svgScatter,
  svgTsLine,
} from '../charts.js';

// 迷你图与大图成对生成：无数据点时都返回空串，TrendTile 据此判「不可点」。
// draw(height, sel) 由各图决定画法；sel 是选中下标（小图永远不传）。
function chartPair(points, draw, sel) {
  if (!points.length) return { small: '', big: '' };
  return { small: draw(64, null), big: draw(CHART_H, sel) };
}

// 升序数据行 + 有效值过滤：图表内部按 ts 升序绘制，点按用的 data-i 必须与
// 同一份过滤后的行数组对齐，否则会读成相邻的点。
function ascRows(rows, key) {
  return pickPairs(ascByTs(rows), 'ts', key).map(function (pair) {
    return pair.row;
  });
}

// 点按读数统一为「时间 · 数值」，单位只在展示层拼。
function timeValue(lang, ts, value) {
  return fmtTs(lang, ts) + ' · ' + value;
}

function capacityReadout(lang, row) {
  return timeValue(lang, row.ts, fmtMah(row.mah));
}

// 未采信原因走 core.REASON_KEY 的机器码映射；未知/旧数据不编造原因。
function rejectedReasonText(t, reason) {
  const key = REASON_KEY[reason];
  return key ? t(key) : t('hist_evidence_reason_unknown');
}

// 容量证据点读数：时间 · 容量 · 是否采信 · （未采信时的原因）。
// 已采信点不重复打印「已采信」，用户从图例与点形已能识别；未采信点显式标注，
// 避免把灰色点误读成普通数据。
function evidenceReadout(lang, t, row) {
  const parts = [fmtTs(lang, row.end_ts), fmtMah(row.mah)];
  if (row.rejected) {
    parts.push(t('hist_evidence_rejected_tag'));
    parts.push(rejectedReasonText(t, row.invalid_reason));
  }
  return parts.join(' · ');
}

function sessionReadout(lang, t, row) {
  const parts = [fmtTs(lang, row.end_ts)];
  if (row.start_cap != null && row.end_cap != null) {
    parts.push(t('hist_session_soc', { a: fmtInt(row.start_cap), b: fmtInt(row.end_cap) }));
  } else if (row.delta_pct != null) {
    parts.push(t('hist_session_gain', { n: fmtInt(row.delta_pct) }));
  }
  if (row.est_mah != null) parts.push(t('hist_session_est', { n: fmtGroup(row.est_mah) }));
  return parts.join(' · ');
}

function dischargeReadout(lang, row) {
  return timeValue(lang, row.ts, fmtMah(row.uah_mah));
}

function restReadout(lang, row) {
  return timeValue(lang, row.ts, (Number(row.uv) / 1e6).toFixed(3) + ' V');
}

function ccctReadout(lang, t, row) {
  return timeValue(lang, row.ts, t('health_ccct_value', { n: fmtFix(Number(row.secs) / 60, 1) }));
}

function icaReadout(lang, row) {
  return timeValue(lang, row.ts, Number(row.peak_h_rel).toFixed(2) + '×');
}

// 小多图/大图的选中下标；没选中时返回 null，由 charts 忽略。
function tileSel(sel, key) {
  return sel && sel.tiles ? sel.tiles[key] : null;
}

// 会话结束时间唯一匹配才有入口：旧库同秒会话无法确认是哪一条时省略。
// 未采信会话也保留入口——用户需要从灰色点追溯到原始记录与拒绝原因。
function chargeEvidence(sessions, ts) {
  if (!Number.isSafeInteger(ts) || ts <= 0) return null;
  const matches = sessions.filter((session) => session?.end_ts === ts);
  return matches.length === 1 ? { ts, kind: 'charge', charge: matches[0] } : null;
}

// 「N 个点 · 起–止日期」：容量 hero 与小多图共用；sessions 用 sessionsCaption。
function pointsCaption(lang, points) {
  let text = plural(
    lang,
    points.length,
    'hist_point_one',
    'hist_point_many',
    { n: points.length },
    'hist_point_zero'
  );
  if (points.length >= 2) {
    text +=
      ' · ' +
      fmtShortDate(lang, points[0].x) +
      ' – ' +
      fmtShortDate(lang, points[points.length - 1].x);
  }
  return text;
}

// 会话柱图的 caption 按「次充电」计数，不沿用容量图的「个点」。
function sessionsCaption(lang, rows) {
  let text = plural(lang, rows.length, 'hist_session_count_one', 'hist_session_count_many', {
    n: rows.length,
  });
  if (rows.length >= 2) {
    text +=
      ' · ' +
      fmtShortDate(lang, rows[0].end_ts) +
      ' – ' +
      fmtShortDate(lang, rows[rows.length - 1].end_ts);
  }
  return text;
}

// 趋势页的派生模型：纯函数，把 trends 文档收敛成两张 hero 卡与小多图的
// 文案/SVG/点按读数，组件只负责排版。第 4 个参数 sel = { cap, ses, tiles }
// 传入各图的选中下标（用于画高亮圈），越界下标由 charts 内部忽略。
function buildTrendModel(trends, t, lang, sel, opts) {
  const trendData = trends || {};
  sel = sel || {};
  // 默认只看有效样本：未采信样本可能远离基线，默认展开会把有效点压扁、看起来
  // 像数据出错；想看时由 `未采信 N` 胶囊显式打开。
  const showRejected = !!(opts && opts.showRejected);
  const renderedWidth =
    opts && Number(opts.renderedWidth) > 0 ? Number(opts.renderedWidth) : undefined;

  // 容量证据：会话估算散点叠在采信基线上。保留未采信样本能看到估算的形成过程，
  // 而不是只给一条平滑曲线；开关只影响散点，采信基线始终保留。
  const estRows = Array.isArray(trendData.estimates) ? trendData.estimates : [];
  const capRows = ascRows(estRows, 'mah');
  const latestEst = capRows.length ? capRows[capRows.length - 1] : null;
  // 基线是「当前采信值」的水平参考线，不再把整段 EMA 历史画进同一张散点图：
  // 后者横跨的时间比会话更早、纵轴又被旧值拉宽，容易看起来像两套对不上的数据。
  // 长期 EMA 轨迹由下方「长期容量档案」承担。
  const baselineLevel = latestEst ? latestEst.mah : null;
  const allSessions = Array.isArray(trendData.sessions) ? trendData.sessions : [];
  const evidenceAll = allSessions
    .filter(function (session) {
      const endTs = Number(session?.end_ts);
      const rawMah = session?.est_mah;
      const mah = Number(rawMah);
      return (
        Number.isSafeInteger(endTs) &&
        endTs > 0 &&
        rawMah != null &&
        rawMah !== '' &&
        isFinite(mah) &&
        mah > 0
      );
    })
    .slice()
    .sort(function (a, b) {
      return Number(a.end_ts) - Number(b.end_ts);
    })
    .map(function (session) {
      return {
        ...session,
        x: Number(session.end_ts),
        y: Number(session.est_mah),
        mah: Number(session.est_mah),
        rejected: session.valid !== true,
      };
    });
  const evidenceValid = evidenceAll.filter(function (row) {
    return !row.rejected;
  });
  const evidenceRejected = evidenceAll.filter(function (row) {
    return row.rejected;
  });
  const evidenceRows = showRejected ? evidenceAll : evidenceValid;
  // 水平基线只取会话可见时间范围；没有会话时退到估算点的时间范围。
  const lineXs = evidenceRows.length
    ? [evidenceRows[0].x, evidenceRows[evidenceRows.length - 1].x]
    : capRows.length
      ? [capRows[0].ts, capRows[capRows.length - 1].ts]
      : [];
  const baselineLine =
    baselineLevel != null && lineXs.length === 2 && lineXs[0] !== lineXs[1]
      ? [
          { x: lineXs[0], y: baselineLevel },
          { x: lineXs[1], y: baselineLevel },
        ]
      : [];
  const capSvg = svgEvidence(evidenceRows, baselineLine, CHART_W, CHART_H, {
    color: 'var(--accent)',
    sel: sel.cap,
    renderedWidth,
  });
  const capVal = latestEst ? fmtMah(latestEst.mah) : '—';
  let estDelta = null;
  if (latestEst && capRows.length >= 2) {
    const diff = latestEst.mah - capRows[capRows.length - 2].mah;
    estDelta = t('hist_est_delta', { n: (diff >= 0 ? '+' : '') + fmtGroup(diff) });
  }
  let capSummary = null;
  if (evidenceValid.length) {
    const firstCounted = evidenceValid[0];
    const lastCounted = evidenceValid[evidenceValid.length - 1];
    let change = null;
    if (evidenceValid.length >= 2 && firstCounted.mah > 0) {
      const diff = lastCounted.mah - firstCounted.mah;
      const pct = (diff / firstCounted.mah) * 100;
      change = t('hist_cap_change', {
        v: (diff > 0 ? '+' : '') + fmtMah(diff),
        pct: (diff > 0 ? '+' : '') + fmtFix(pct, 1) + '%',
      });
    }
    capSummary = {
      latest: t('hist_cap_latest', {
        date: fmtShortDate(lang, lastCounted.end_ts),
        v: fmtMah(lastCounted.mah),
      }),
      change,
    };
  }
  // 摘要给出实际数据范围。图中另有纵轴刻度，足以显示更宽的量程。
  const visibleY = evidenceRows.map(function (row) {
    return row.y;
  });
  if (baselineLevel != null) visibleY.push(baselineLevel);
  const yRange = visibleY.length
    ? t('hist_cap_range', {
        lo: fmtGroup(Math.round(Math.min.apply(null, visibleY))),
        hi: fmtGroup(Math.round(Math.max.apply(null, visibleY))),
      })
    : '';
  const capCaption = evidenceRows.length
    ? pointsCaption(lang, evidenceRows) + (yRange ? ' · ' + yRange : '')
    : '';

  // 长期容量档案：来自永久保留的每日汇总（daily 表），不受 --days 范围筛选影响，
  // 因此始终展示本机有史以来的容量点；点按读数与容量趋势卡同格式。
  const archiveRows = ascRows(Array.isArray(trendData.archive) ? trendData.archive : [], 'mah');
  const archiveSvg = archiveRows.length
    ? svgLine(archiveRows, CHART_W, CHART_H, 'var(--accent)', null, sel.archive)
    : '';
  const archivedEnd = archiveRows.at(-1);
  const rawArchive = trendData.archive_latest;
  const latestArchive =
    rawArchive?.mah > 0 && rawArchive.ts >= archivedEnd?.ts ? rawArchive : archivedEnd;
  const archiveVal = latestArchive ? fmtMah(latestArchive.mah) : '—';
  const archiveCap = archiveRows.length
    ? pointsCaption(lang, pickPairs(archiveRows, 'ts', 'mah')) + ' · ' + t('hist_archive_note')
    : '';

  // 充电会话：只取结算有效、且有涨幅的会话，值优先展示最近一次的涨幅。
  // delta_pct 为 null/undefined/'' 时 Number() 会得到 0，不能当成 0 涨幅参与排序。
  const sessions = allSessions.filter(
    (session) =>
      session &&
      session.valid &&
      session.delta_pct != null &&
      session.delta_pct !== '' &&
      isFinite(Number(session.delta_pct))
  );
  // svgBars 按传入顺序画柱，data-i 即数组下标：这里显式按结束时间升序，
  // 与图表从左到右的时间轴一致。
  const sesRows = sessions.slice().sort(function (a, b) {
    return Number(a.end_ts) - Number(b.end_ts);
  });
  const sesBig = sesRows.length
    ? svgBars(sesRows, CHART_W, CHART_H, 'var(--accent)', sel.ses, 'var(--chart-dim)')
    : '';
  let sesVal = '—';
  const latestSession = sesRows.length ? sesRows[sesRows.length - 1] : null;
  if (latestSession) {
    if (latestSession.start_cap != null && latestSession.end_cap != null) {
      sesVal = t('hist_session_soc', {
        a: fmtInt(latestSession.start_cap),
        b: fmtInt(latestSession.end_cap),
      });
    } else if (latestSession.delta_pct != null) {
      sesVal = t('hist_session_gain', { n: fmtInt(latestSession.delta_pct) });
    }
  }
  const sesCap = sessionsCaption(lang, sesRows);

  // 放电：折线小图，值取区间内放电容量之和。
  const disRows = Array.isArray(trendData.discharge) ? trendData.discharge : [];
  const disPoints = pickPairs(ascByTs(disRows), 'ts', 'uah_mah');
  const disAsc = disPoints.map(function (pair) {
    return pair.row;
  });
  const disPair = chartPair(
    disPoints,
    function (height, selected) {
      return svgTsLine(
        disAsc,
        CHART_W,
        height,
        'var(--orange)',
        'uah_mah',
        null,
        selected,
        null,
        false,
        false,
        renderedWidth
      );
    },
    tileSel(sel, 'discharge')
  );
  let disSum = 0;
  disAsc.forEach((row) => {
    const value = Number(row && row.uah_mah);
    if (isFinite(value)) disSum += value;
  });
  const disVal = disAsc.length ? fmtMah(Math.round(disSum)) : '—';

  // 静置电压：散点小图，最新一点换算成 V。
  const restRows = Array.isArray(trendData.rest_points) ? trendData.rest_points : [];
  const restPoints = pickPairs(ascByTs(restRows), 'ts', 'uv');
  const restAsc = restPoints.map(function (pair) {
    return pair.row;
  });
  const restPair = chartPair(
    restPoints,
    function (height, selected) {
      return svgScatter(restAsc, CHART_W, height, 'var(--rest-dot)', selected);
    },
    tileSel(sel, 'rest')
  );
  const latestRest = restAsc.length ? restAsc[restAsc.length - 1] : null;
  const restVal = latestRest ? (Number(latestRest.uv) / 1e6).toFixed(3) + ' V' : '—';

  // CCCT：恒流充电时长，最新一点换算成 min。
  const ccctRows = Array.isArray(trendData.ccct) ? trendData.ccct : [];
  const ccctPoints = pickPairs(ascByTs(ccctRows), 'ts', 'secs');
  const ccctAsc = ccctPoints.map(function (pair) {
    return pair.row;
  });
  const ccctPair = chartPair(
    ccctPoints,
    function (height, selected) {
      return svgTsLine(
        ccctAsc,
        CHART_W,
        height,
        'var(--purple)',
        'secs',
        null,
        selected,
        null,
        false,
        false,
        renderedWidth
      );
    },
    tileSel(sel, 'ccct')
  );
  const latestCcct = ccctAsc.length ? ccctAsc[ccctAsc.length - 1] : null;
  const ccctVal = latestCcct
    ? t('health_ccct_value', { n: fmtFix(Number(latestCcct.secs) / 60, 1) })
    : '—';

  // ICA：峰值相对高度，参考线固定在 1。
  const icaRows = (Array.isArray(trendData.ica_peaks) ? trendData.ica_peaks : []).filter(
    (row) => row && row.peak_h_rel != null
  );
  const icaPoints = pickPairs(ascByTs(icaRows), 'ts', 'peak_h_rel');
  const icaAsc = icaPoints.map(function (pair) {
    return pair.row;
  });
  const icaPair = chartPair(
    icaPoints,
    function (height, selected) {
      return svgTsLine(
        icaAsc,
        CHART_W,
        height,
        'var(--orange)',
        'peak_h_rel',
        1,
        selected,
        null,
        false,
        false,
        renderedWidth
      );
    },
    tileSel(sel, 'ica')
  );
  const latestIca = icaAsc.length ? icaAsc[icaAsc.length - 1] : null;
  const icaVal = latestIca ? Number(latestIca.peak_h_rel).toFixed(2) + '×' : '—';

  const hasAnyData =
    capRows.length ||
    evidenceAll.length ||
    archiveRows.length ||
    sesRows.length ||
    disAsc.length ||
    restAsc.length ||
    ccctAsc.length ||
    icaAsc.length;

  // 四张小多图同构：用一张表描述数据源、文案与点按读数格式，渲染处只写一次。
  const tiles = [
    {
      key: 'discharge',
      title: t('hist_trend_discharge'),
      value: disVal,
      ...disPair,
      rows: disAsc,
      format: function (row) {
        return dischargeReadout(lang, row);
      },
      cap: pointsCaption(lang, disPoints),
      empty: t('hist_empty_discharge_chart'),
    },
    {
      key: 'rest',
      title: t('hist_trend_rest'),
      value: restVal,
      ...restPair,
      rows: restAsc,
      format: function (row) {
        return restReadout(lang, row);
      },
      cap: pointsCaption(lang, restPoints),
      empty: t('hist_empty_trends'),
    },
    {
      key: 'ccct',
      title: t('hist_trend_ccct'),
      value: ccctVal,
      ...ccctPair,
      rows: ccctAsc,
      format: function (row) {
        return ccctReadout(lang, t, row);
      },
      cap: pointsCaption(lang, ccctPoints),
      empty: t('hist_empty_trends'),
    },
    {
      key: 'ica',
      title: t('hist_trend_ica'),
      value: icaVal,
      ...icaPair,
      rows: icaAsc,
      format: function (row) {
        return icaReadout(lang, row);
      },
      cap: pointsCaption(lang, icaPoints),
      empty: t('hist_empty_trends'),
    },
  ];

  return {
    capSvg,
    capVal,
    capCaption,
    capRows: evidenceRows,
    capSummary,
    capEvidence: chargeEvidence(allSessions, evidenceRows[sel.cap]?.end_ts),
    capFormat: function (row) {
      return evidenceReadout(lang, t, row);
    },
    evidenceCounts: {
      valid: evidenceValid.length,
      rejected: evidenceRejected.length,
    },
    baselineCount: baselineLine.length ? 1 : 0,
    estDelta,
    archiveSvg,
    archiveVal,
    archiveCap,
    archiveRows,
    archiveFormat: function (row) {
      const reading = capacityReadout(lang, row);
      return row.average_days > 1 ? `${reading} · ${t('health_archive_average')}` : reading;
    },
    sesBig,
    sesVal,
    sesCap,
    sesNote: sesRows.length ? t('hist_sessions_note') : null,
    sesRows,
    sesEvidence: chargeEvidence(allSessions, sesRows[sel.ses]?.end_ts),
    sesFormat: function (row) {
      return sessionReadout(lang, t, row);
    },
    tiles,
    hasAnyData,
  };
}

// 小多图选中状态按 tile key 保存：切换图时保留前一张的选中，清空一张不影响其它图。
function setTileSelected(sel, key, index) {
  const base = sel && typeof sel === 'object' ? sel : {};
  const tiles = base.tiles && typeof base.tiles === 'object' ? base.tiles : {};
  if (index == null) {
    if (!(key in tiles)) return base;
    const nextTiles = { ...tiles };
    delete nextTiles[key];
    return { ...base, tiles: nextTiles };
  }
  if (tiles[key] === index) return base;
  return { ...base, tiles: { ...tiles, [key]: index } };
}

export { buildTrendModel, setTileSelected };
