import { useMemo } from 'preact/hooks';
import { useTr } from '../ui/index.js';
import { fmtClock } from '../core.js';
import { Card, RowButton } from '../ui/material.jsx';
import { Icon } from '../ui/components.jsx';
import { sessionScreenDomain } from './sessionDetailModel.js';
import { sessionPreviewCharts } from './sessionPreviewModel.js';
import { toTimelineRow } from './timelineModel.js';

// SOC 区间条：淡色「当前电量」0~to% + 本次变化段。充电用实心绿（新增电量），
// 放电用空心橙（已消耗，不再存在于当前电量里），所以两条不只靠颜色区分，也能
// 一眼看出方向。条对读屏隐藏，起止值由文字与卡片 aria-label 承担。
function SocBar({ soc, kind }) {
  const width = Math.max(soc.hi - soc.lo, 0) + '%';
  return (
    <span class="tl-soc" aria-hidden="true">
      <span class="tl-soc-track">
        <span class="tl-soc-level" style={{ width: soc.to + '%' }} />
        {kind === 'charge' ? (
          <span class="tl-soc-add" style={{ left: soc.lo + '%', width: width }} />
        ) : (
          <span class="tl-soc-lost" style={{ left: soc.lo + '%', width: width }} />
        )}
      </span>
    </span>
  );
}

function SessionPreview({ preview, onOpen, t }) {
  const doc = preview?.doc;
  const charts = useMemo(
    () => (doc ? sessionPreviewCharts(doc.samples, sessionScreenDomain(doc.screen_summary)) : []),
    [doc]
  );
  const ready = charts.some((chart) => chart.svg);
  const state =
    !preview || preview.busy ? 'loading' : preview.err ? 'error' : ready ? 'ready' : 'empty';
  const statusKeys = {
    loading: 'loading',
    error: 'hist_preview_error',
    empty: 'hist_preview_empty',
  };
  const status = statusKeys[state] ? t(statusKeys[state]) : '';
  const action = t('hist_detail_curves');
  return (
    <>
      <RowButton
        class="tl-preview"
        data-preview-state={state}
        aria-haspopup="dialog"
        aria-label={status ? `${action} · ${status}` : action}
        aria-busy={state === 'loading' ? 'true' : undefined}
        onClick={onOpen}
      >
        <span class="tl-preview-head">
          <strong>{t('sd_title')}</strong>
          <Icon name="chevron-right" />
        </span>
        {state === 'ready' ? (
          <span class="tl-preview-series">
            {charts.map(({ field, label, svg }) => (
              <span class="tl-preview-row" key={field} data-series={field}>
                <span>{t(label)}</span>
                {svg ? (
                  <span class="tl-preview-graph" dangerouslySetInnerHTML={{ __html: svg }} />
                ) : (
                  <span>—</span>
                )}
              </span>
            ))}
          </span>
        ) : (
          <span class="tl-preview-status" aria-hidden="true">
            {status}
          </span>
        )}
      </RowButton>
      {/* 预览加载/失败由独立区域播报：状态文本放进按钮里既不会被读屏单独发现，
          也会混进按钮的无障碍名称。 */}
      <span class="sr-only" role={state === 'error' ? 'alert' : 'status'} aria-atomic="true">
        {state === 'ready' ? '' : status}
      </span>
    </>
  );
}

// 时间轴一行：默认只显示标题/时间/主指标/两个副指标，点按展开详情。
function TimelineEvent({ event, kind, open, preview, onToggle, onOpenDetail }) {
  const { t, lang } = useTr();
  const row = toTimelineRow(event, t, lang);
  if (!row) return null;

  // 详情按「标签 / 值」两列平铺，key 由下标与列标记组成（行内容稳定）。
  const detailEls = [];
  if (open) {
    row.detail.forEach((detailRow, index) => {
      detailEls.push(
        <div key={'k' + index} class="k">
          {detailRow[0]}
        </div>
      );
      detailEls.push(
        <div key={'v' + index} class="v">
          {detailRow[1]}
        </div>
      );
    });
  }

  return (
    <div class={'tl-item ' + kind + (row.invalid ? ' is-invalid' : '')}>
      <div class="tl-rail">
        <span class="tl-dot" />
      </div>
      <Card class={'tl-card' + (open ? ' is-open' : '') + (row.invalid ? ' is-invalid' : '')}>
        <RowButton
          class="tl-toggle"
          aria-expanded={open}
          aria-label={
            row.socText && row.socText !== row.primary
              ? row.title + ' ' + row.primary + ' ' + row.socText
              : row.title + ' ' + row.primary
          }
          onClick={onToggle}
        >
          <span class="tl-top">
            <span class="tl-kind">{row.title}</span>
            <span class="tl-time">{fmtClock(event.ts)}</span>
            {row.status ? (
              <span class={'pill ' + (row.statusOk ? 'ok' : 'warn')}>{row.status}</span>
            ) : null}
            <span class="tl-row-chevron">
              <Icon name={open ? 'expand-less' : 'expand-more'} />
            </span>
          </span>
          <span class="tl-value">{row.primary}</span>
          {row.soc ? <SocBar soc={row.soc} kind={kind} /> : null}
          {row.sub.length ? (
            <span class="tl-sub">
              {row.sub.map((text, index) => (
                <span key={index}>{text}</span>
              ))}
            </span>
          ) : null}
        </RowButton>
        {open ? (
          <div class="tl-det">
            {detailEls}
            {onOpenDetail ? (
              <SessionPreview preview={preview} onOpen={() => onOpenDetail(event)} t={t} />
            ) : null}
          </div>
        ) : null}
      </Card>
    </div>
  );
}

export { TimelineEvent, toTimelineRow };
