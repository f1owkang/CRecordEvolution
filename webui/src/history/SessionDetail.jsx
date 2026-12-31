import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useStyle, useTr } from '../ui/index.js';
import { Icon } from '../ui/components.jsx';
import { Card, IconButton } from '../ui/material.jsx';
import { ChartSurface } from '../ui/ChartSurface.jsx';
import { fmtFix, fmtTs } from '../core.js';
import { plural } from '../i18n.js';
import {
  fmtScreenDuration,
  fmtSessionClock,
  nearestSampleIndex,
  seriesValue,
  sessionChartRows,
  sessionDetailSeries,
  sessionTimeValue,
  sessionTrackChart,
  sessionTrackTicks,
  stepTrackPoint,
  trackCursorPct,
  sessionScreenDomain,
  sessionScreenSegments,
  sessionScreenTotals,
} from './sessionDetailModel.js';
import { SessionFacts, toTimelineRow } from './timeline.jsx';

// 屏幕状态条带：与曲线共用时间窗，放在吸顶检查器里，滚动时仍能看到当前时刻的
// 屏幕状态；未覆盖段用斜纹，游标跟随选中采样点。
function SessionScreenStrip({ summary, timeDomain, selectedTs }) {
  const segments = useMemo(() => sessionScreenSegments(summary, timeDomain), [summary, timeDomain]);
  if (!segments.length) return null;
  const selectedPct = ((selectedTs - timeDomain.min) / (timeDomain.max - timeDomain.min)) * 100;
  return (
    <div class="sd-screen-strip" aria-hidden="true">
      {segments.map(({ state, width }, index) => (
        <span key={index} class={'sd-screen-seg ' + state} style={{ width: width + '%' }} />
      ))}
      {selectedTs != null && (
        <span
          class="sd-screen-cursor"
          style={{ left: Math.max(0, Math.min(100, selectedPct)) + '%' }}
        />
      )}
    </div>
  );
}

// 屏幕专题：各状态采样时长与电池侧能量。条带本身在检查器里，这里只放汇总。
function SessionScreen({ summary, timeDomain, t }) {
  const segments = useMemo(() => sessionScreenSegments(summary, timeDomain), [summary, timeDomain]);
  const totals = useMemo(() => sessionScreenTotals(summary), [summary]);
  if (!segments.length) return null;
  const durations = totals
    .map(({ state, secs }) => t('sd_screen_' + state) + ' ' + fmtScreenDuration(secs, t))
    .join(' · ');
  const energy = totals
    .filter(({ state }) => state !== 'unknown' && state !== 'uncovered')
    .map(
      ({ state, energyUWh }) => t('sd_screen_' + state) + ' ' + fmtFix(energyUWh / 1e6, 2) + ' Wh'
    )
    .join(' · ');
  return (
    <Card class="sd-screen-panel" aria-label={t('sd_screen_section')}>
      <h3>{t('sd_screen_section')}</h3>
      {durations && <div class="sd-screen-summary">{durations}</div>}
      {energy && (
        <>
          <div class="sd-energy-summary">
            {t('sd_energy_by_screen')} · {energy}
          </div>
          <div class="sd-energy-note">{t('sd_energy_note')}</div>
        </>
      )}
    </Card>
  );
}

function SessionCharts({ samples, screenSummary, screenDomain, lang, t }) {
  const style = useStyle();
  const [index, setIndex] = useState(samples.length - 1);
  const selected = samples[index] || samples[samples.length - 1];
  const time = fmtTs(lang, selected.ts, true);
  const screenText =
    selected.screen === 'on'
      ? t('sd_screen_on')
      : selected.screen === 'off'
        ? t('sd_screen_off')
        : selected.screen === 'doze'
          ? t('sd_screen_doze')
          : t('sd_screen_unknown');
  // 同一横轴包含会话首尾的缺口。旧 JSON 的时间轴仍按首末采样点确定。
  const timeDomain = screenDomain || { min: samples[0].ts, max: samples[samples.length - 1].ts };
  const midTs = Math.round((timeDomain.min + timeDomain.max) / 2);
  const series = useMemo(() => sessionDetailSeries(samples), [samples]);
  const duration = timeDomain.max - timeDomain.min;
  const sliderValue = sessionTimeValue(selected.ts, timeDomain);
  const sliderActive = duration > 0;
  const fillRatio = sliderActive ? sliderValue / duration : 0;
  const cursorPct = trackCursorPct(selected.ts, timeDomain);
  function onSliderInput(e) {
    const slider = e.currentTarget;
    const target = nearestSampleIndex(samples, timeDomain.min + Number(slider.value));
    if (target < 0) return;
    const snapped = sessionTimeValue(samples[target].ts, timeDomain);
    // 吸附回当前采样时状态不变、不会重绘；仍要把两套滑块的手柄归位到采样时间。
    if (Number(slider.value) !== snapped) slider.value = snapped;
    if (target !== index) setIndex(target);
  }
  function onSliderKeyDown(e) {
    // 原生滑块的 1 秒步进吸附后仍会落回当前采样，方向键直接按采样索引逐点移动。
    let target = index;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') target = index - 1;
    else if (e.key === 'ArrowRight' || e.key === 'ArrowUp') target = index + 1;
    else if (e.key === 'Home') target = 0;
    else if (e.key === 'End') target = samples.length - 1;
    else return;
    e.preventDefault();
    const next = Math.max(0, Math.min(samples.length - 1, target));
    if (next !== index) setIndex(next);
  }
  return (
    <div class="sd-charts">
      <p class="sd-chart-hint">
        {t('sd_chart_hint')}
        {samples.some((sample) => sample.guide_before === true) && ` ${t('sd_gap_guide')}`}
      </p>
      <div class="sd-inspector">
        <label class="sd-timeline" onKeyDown={onSliderKeyDown}>
          <span>{t('sd_time')}</span>
          <strong aria-live="polite">{time}</strong>
          {sliderActive &&
            (style === 'hyperos' ? (
              <input
                type="range"
                min="0"
                max={duration}
                step="1"
                value={sliderValue}
                disabled={samples.length < 2}
                class="hx-range sd-scrubber"
                style={{ '--hx-progress': fillRatio }}
                aria-label={t('sd_time')}
                aria-valuetext={time}
                onInput={onSliderInput}
                onChange={onSliderInput}
              />
            ) : (
              <md-slider
                min="0"
                max={duration}
                step="1"
                value={sliderValue}
                disabled={samples.length < 2}
                class="sd-scrubber"
                aria-label={t('sd_time')}
                aria-valuetext={time}
                onInput={onSliderInput}
                onChange={onSliderInput}
              />
            ))}
        </label>
        <SessionScreenStrip
          summary={screenSummary}
          timeDomain={timeDomain}
          selectedTs={selected.ts}
        />
        <div class="sd-inspector-meta">
          <span class="sd-screen" aria-live="polite">
            {t('sd_screen')} · {screenText}
          </span>
          <span class="sd-sample-position" aria-hidden="true">
            {index + 1} / {samples.length}
          </span>
        </div>
      </div>
      {/* 五条轨道叠在一张卡里：共用时间横轴与一条十字线，读数在各自轨道标题行。 */}
      <Card class="sd-tracks-card">
        <div class="sd-tracks">
          {series.map((config) => {
            if (!config.points.length) return null;
            const ticks = sessionTrackTicks(samples, config);
            const digits = ticks[0].digits;
            const pointIndex = config.points.findIndex((point) => point.x === Number(selected.ts));
            const point = config.points[pointIndex];
            function selectPoint(next) {
              const target = config.points[next];
              if (target) setIndex(samples.findIndex((sample) => sample.ts === target.x));
            }
            function stepMissing(direction) {
              selectPoint(stepTrackPoint(config.points, selected.ts, direction));
            }
            return (
              <div class="sd-track" key={config.field} data-series={config.field}>
                <div class="sd-track-head">
                  <h3>{t(config.label)}</h3>
                  <span class="sd-last" aria-live="polite">
                    {seriesValue(point, config, t, digits)}
                  </span>
                </div>
                <div class="sd-track-body">
                  <div class="sd-track-scale" aria-hidden="true">
                    {ticks.map((tick) => (
                      <span key={tick.value} style={{ top: tick.top + '%' }}>
                        {tick.text}
                      </span>
                    ))}
                  </div>
                  <div class="sd-track-plot">
                    <ChartSurface
                      className="chart"
                      html={sessionTrackChart(samples, config, pointIndex, timeDomain)}
                      count={config.points.length}
                      scrubbable={config.points.length > 1}
                      onSelect={selectPoint}
                      onScrub={selectPoint}
                      onStepMissing={stepMissing}
                      selected={pointIndex >= 0 ? pointIndex : null}
                      label={t('chart_controls', { name: t(config.label) })}
                    />
                    <span
                      class="sd-crosshair"
                      aria-hidden="true"
                      style={{ left: cursorPct + '%' }}
                    />
                  </div>
                </div>
                {config.note ? <div class="sd-note">{t(config.note)}</div> : null}
              </div>
            );
          })}
        </div>
        {timeDomain.max > timeDomain.min && (
          <div class="sd-time-range">
            <span aria-label={screenDomain ? undefined : t('sd_range_start')}>
              {fmtSessionClock(timeDomain.min)}
            </span>
            <span class="sd-time-mid">{fmtSessionClock(midTs)}</span>
            <span aria-label={screenDomain ? undefined : t('sd_range_end')}>
              {fmtSessionClock(timeDomain.max)}
            </span>
          </div>
        )}
      </Card>
      <SessionScreen summary={screenSummary} timeDomain={timeDomain} t={t} />
    </div>
  );
}

// 单次会话详情底部弹层：记录摘要 + 功率/电流/电压/温度/SOC 五条曲线。
// 五条线共用同一采样时间轴和一条垂直游标，点按/拖动任一图都会同步所有读数。
// 数据来自 `batteryd session <end_ts> <kind>`，曲线最多 1200 点，屏幕汇总独立返回。
// 图表仍由 charts.js 生成 SVG、ChartSurface 承载，不在组件里拼字符串。
function SessionDetail(props) {
  const { t, lang } = useTr();
  const style = useStyle();
  const detail = props.detail;
  const rawSamples = detail?.doc?.samples;
  const samples = useMemo(() => sessionChartRows(rawSamples), [rawSamples]);
  const dialogRef = useRef(null);
  const drag = useRef(null);
  const isOpen = detail != null;
  useEffect(() => {
    if (!isOpen) return;
    const opener = document.activeElement;
    const dialog = dialogRef.current;
    function closed() {
      props.onClose();
      opener?.focus({ preventScroll: true });
    }
    const eventName = style === 'hyperos' ? 'close' : 'closed';
    dialog.addEventListener(eventName, closed);
    // Material 的 show() 内部走原生 showModal()（top layer + 遮罩 + 焦点陷阱）；
    // 定位由 app.css 给宿主补的 auto 外边距决定（全局 reset 会把宿主 margin 清 0，
    // 原生 dialog 的 margin:inherit 就把它贴到左上角）。
    if (style === 'hyperos') dialog.showModal();
    else dialog.show();
    return () => dialog.removeEventListener(eventName, closed);
  }, [isOpen]);
  if (!detail) return null;
  const doc = detail.doc || {};
  const screenSummary = doc.screen_summary;
  const screenDomain = sessionScreenDomain(screenSummary);
  const charge = doc.charge;
  const discharge = doc.discharge;
  const event = charge
    ? { kind: 'charge', ts: charge.end_ts, charge: charge }
    : discharge
      ? { kind: 'discharge', ts: discharge.ts, discharge: discharge }
      : null;
  const row = event ? toTimelineRow(event, t, lang) : null;
  function startDrag(e) {
    if (!e.isPrimary || e.button !== 0) return;
    drag.current = { id: e.pointerId, y: e.clientY, dy: 0 };
    e.currentTarget.setPointerCapture(e.pointerId);
    if (style === 'hyperos') dialogRef.current.classList.add('is-dragging');
  }

  function moveDrag(e) {
    const state = drag.current;
    if (!state || state.id !== e.pointerId) return;
    state.dy = Math.max(0, e.clientY - state.y);
    if (style === 'hyperos') {
      dialogRef.current.style.transform = 'translateY(' + state.dy + 'px)';
    }
  }

  function endDrag(e) {
    const state = drag.current;
    if (!state || state.id !== e.pointerId) return;
    drag.current = null;
    if (style === 'hyperos') {
      dialogRef.current.classList.remove('is-dragging');
      dialogRef.current.style.transform = '';
    }
    const shouldClose = e.type === 'pointerup' && state.dy >= 80;
    if (shouldClose) dialogRef.current.close();
  }

  function onDialogClick(e) {
    const dialog = dialogRef.current;
    if (!dialog || e.target !== dialog) return;
    const rect = dialog.getBoundingClientRect();
    if (
      e.clientX < rect.left ||
      e.clientX > rect.right ||
      e.clientY < rect.top ||
      e.clientY > rect.bottom
    ) {
      dialog.close();
    }
  }

  const toolbar = (
    <div
      class={style === 'hyperos' ? 'sd-toolbar hx-sheet-header' : 'sd-toolbar'}
      slot={style === 'hyperos' ? undefined : 'headline'}
    >
      <div
        class="sd-grip"
        aria-hidden="true"
        onTouchStart={(event) => event.preventDefault()}
        onPointerDown={startDrag}
        onPointerMove={moveDrag}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
        onLostPointerCapture={endDrag}
      />
      <div class="sd-head">
        <div class="sd-heading">
          <span id="sd-title" class="sd-title">
            {t('sd_title')}
          </span>
        </div>
        <IconButton
          autoFocus
          class="sd-close"
          onClick={() => dialogRef.current.close()}
          aria-label={t('sd_close')}
        >
          <Icon name="close" />
        </IconButton>
      </div>
    </div>
  );

  const body = (
    <>
      {detail.busy ? (
        <div class="sd-state" role="status">
          {t('loading')}
        </div>
      ) : detail.err ? (
        <div class="sd-state is-err" role="alert">
          {t(detail.err.key, detail.err.vars)}
        </div>
      ) : row ? (
        <div class="sd-body">
          <Card class="sd-overview">
            <div class="sd-summary">
              <span class="sd-primary">{row.primary}</span>
              <span class={'sd-status' + (row.statusOk ? ' is-ok' : '')}>{row.status}</span>
            </div>
            <SessionFacts rows={row.detail} />
          </Card>
          {samples.length ? (
            <SessionCharts
              key={(charge?.end_ts || discharge?.ts || 'detail') + ':' + samples.length}
              samples={samples}
              screenSummary={screenSummary}
              screenDomain={screenDomain}
              lang={lang}
              t={t}
            />
          ) : (
            <>
              <div class="sd-state">{t('sd_empty')}</div>
              <SessionScreen summary={screenSummary} timeDomain={screenDomain} t={t} />
            </>
          )}
          <div class="sd-note">
            {plural(lang, samples.length, 'sd_samples_one', 'sd_samples', {
              n: samples.length,
            })}
          </div>
        </div>
      ) : (
        <div class="sd-state is-err" role="alert">
          {t('sd_error')}
        </div>
      )}
    </>
  );

  if (style === 'hyperos') {
    return (
      <dialog
        ref={dialogRef}
        class="hx-dialog sd-sheet"
        aria-labelledby="sd-title"
        onClick={onDialogClick}
      >
        {toolbar}
        <div class="sd-scroll hx-sheet-body" tabIndex="0">
          {body}
        </div>
      </dialog>
    );
  }

  return (
    <md-dialog
      ref={dialogRef}
      class="sd-sheet"
      quick={window.matchMedia('(prefers-reduced-motion: reduce)').matches}
    >
      {toolbar}
      <div slot="content" class="sd-scroll" tabindex="0">
        {body}
      </div>
    </md-dialog>
  );
}

export { SessionDetail };
