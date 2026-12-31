import {
  REASON_KEY,
  dayStart,
  fmtGroup,
  fmtInt,
  fmtMah,
  fmtRange,
  fmtTemp,
  fmtTs,
} from '../core.js';
import { historyEventKey } from './historyCommand.js';

// 记录里的 SOC 用「0~100% 轴上的区间条」表示：充放电都只占其中一段，既看得出
// 本次移动了多少个百分点，也看得出发生在电池的哪一段（顶部 80~100% 的读数本来
// 就更不可信）。条本身不带刻度，数值由上方「电量 52% → 88%」文字承担——图形是
// 文本的冗余编码，既满足不靠颜色/位置传达信息的要求，也避免窄区间标签互相挤压。
function clampPct(value) {
  return Math.max(0, Math.min(100, value));
}

function socRange(fromCap, toCap) {
  if (fromCap == null || toCap == null) return null;
  const from = Number(fromCap);
  const to = Number(toCap);
  if (!isFinite(from) || !isFinite(to)) return null;
  const cf = clampPct(from);
  const ct = clampPct(to);
  return { from: cf, to: ct, lo: Math.min(cf, ct), hi: Math.max(cf, ct) };
}

// 把一条 history 事件（charge / discharge）转换成时间轴一行的视图模型：
// { title, primary, status, statusOk, invalid, sub, detail, soc, socText }。
// t / lang 由调用方从 LangCtx 传入；event 为 history 接口返回的单条事件。
function toTimelineRow(event, t, lang) {
  const charge = event && event.charge;
  const discharge = event && event.discharge;
  let invalid = false;
  let title, primary, status, socText;
  let soc = null;
  let statusOk = false;
  const sub = [],
    detail = [];

  function addDetail(label, value) {
    if (value != null && value !== '') detail.push([label, value]);
  }

  if (charge) {
    title = t('panel_ses');
    primary =
      charge.start_cap != null && charge.end_cap != null
        ? t('hist_session_soc', {
            a: fmtInt(charge.start_cap),
            b: fmtInt(charge.end_cap),
          })
        : charge.delta_pct != null
          ? t('hist_session_gain', { n: fmtInt(charge.delta_pct) })
          : t('panel_ses');
    if (charge.start_cap != null && charge.end_cap != null) {
      soc = socRange(charge.start_cap, charge.end_cap);
      socText = t('hist_session_soc', { a: fmtInt(charge.start_cap), b: fmtInt(charge.end_cap) });
    }
    invalid = charge.valid === false;
    if (invalid) {
      status =
        charge.invalid_reason && REASON_KEY[charge.invalid_reason]
          ? t(REASON_KEY[charge.invalid_reason])
          : t('session_not_counted');
    } else {
      status = t('session_counted');
      statusOk = true;
    }
    if (charge.est_mah != null) sub.push(t('hist_session_est', { n: fmtGroup(charge.est_mah) }));
    if (charge.temp_avg != null) sub.push(t('hist_session_temp', { n: fmtInt(charge.temp_avg) }));
    const minutes = Math.round((Number(charge.end_ts) - Number(charge.start_ts)) / 60);
    if (isFinite(minutes) && minutes > 0) sub.push(t('hist_duration', { n: minutes }));
    addDetail(t('hist_detail_time'), fmtRange(lang, charge.start_ts, charge.end_ts));
    if (charge.temp_avg != null) addDetail(t('hist_detail_temp'), fmtTemp(lang, charge.temp_avg));
    if (charge.temp_min != null && charge.temp_max != null)
      // 温度区间是两条读数之间的「到」，中英统一用留空的 en dash；~（摇量程）
      // 在温度这种两个观测值之间是错的写法，也和模块描述的「% - mAh」不一致。
      addDetail(
        t('hist_detail_temp_range'),
        fmtInt(charge.temp_min) + ' – ' + fmtTemp(lang, charge.temp_max)
      );
    if (charge.c_rate != null)
      addDetail(t('hist_detail_rate'), Number(charge.c_rate).toFixed(2) + ' C');
    if (charge.est_mah != null) addDetail(t('hist_detail_estimate'), fmtMah(charge.est_mah));
  } else if (discharge) {
    title = t('panel_dis');
    primary = fmtMah(discharge.uah_mah);
    if (discharge.start_cap != null && discharge.end_cap != null) {
      soc = socRange(discharge.start_cap, discharge.end_cap);
      socText = t('hist_session_soc', {
        a: fmtInt(discharge.start_cap),
        b: fmtInt(discharge.end_cap),
      });
    }
    if (discharge.invalid_reason && REASON_KEY[discharge.invalid_reason]) {
      status = t(REASON_KEY[discharge.invalid_reason]);
      invalid = true;
    } else {
      status = t('hist_status_recorded');
      statusOk = true;
    }
    if (discharge.start_cap != null && discharge.end_cap != null)
      sub.push(fmtInt(discharge.start_cap) + '→' + fmtInt(discharge.end_cap) + '%');
    // 时长：secs 缺失/非数字/非正时不渲染（Number(null)=0 也不能造出 "0/NaN 分钟"）；
    // 副指标与详情共用同一个 minutes 判定，避免一边省略一边显示 "NaN min"。
    const seconds = Number(discharge.secs);
    const minutes = Number.isFinite(seconds) && seconds > 0 ? Math.round(seconds / 60) : 0;
    if (minutes > 0) sub.push(t('hist_duration', { n: minutes }));
    if (discharge.implied_mah != null)
      sub.push(t('hist_implied', { n: fmtGroup(discharge.implied_mah) }));
    addDetail(t('hist_detail_time'), fmtTs(lang, discharge.ts));
    if (minutes > 0) addDetail(t('hist_detail_duration'), t('hist_duration', { n: minutes }));
    if (discharge.start_cap != null && discharge.end_cap != null)
      addDetail(
        t('hist_detail_soc'),
        fmtInt(discharge.start_cap) + '→' + fmtInt(discharge.end_cap) + '%'
      );
    addDetail(t('hist_detail_released'), fmtMah(discharge.uah_mah));
    if (discharge.implied_mah != null)
      addDetail(t('hist_detail_implied'), fmtMah(discharge.implied_mah));
  } else {
    return null;
  }

  return { title, primary, status, statusOk, invalid, sub, detail, soc, socText };
}

// 可点记录的无障碍名称：标题、时间、主读数、区间文字与状态，读屏不依赖视觉排列。
function timelineRowLabel(row, clockText) {
  const parts = [row.title, clockText, row.primary];
  if (row.socText && row.socText !== row.primary) parts.push(row.socText);
  if (row.status) parts.push(row.status);
  return parts.filter(Boolean).join(' ');
}

// 事件按「显示日」分组；同一秒的多条事件用 kind:ts:序号 作为展开状态 key。
function groupEventsByDay(events) {
  const groups = [];
  const groupMap = new Map();
  events.forEach((event, index) => {
    const day = dayStart(event.ts);
    if (!groupMap.has(day)) {
      const group = { day: day, events: [] };
      groupMap.set(day, group);
      groups.push(group);
    }
    const key =
      event.charge?.id != null ? historyEventKey(event) : event.kind + ':' + event.ts + ':' + index;
    groupMap.get(day).events.push({ event, key });
  });
  return groups;
}

export { groupEventsByDay, timelineRowLabel, toTimelineRow };
