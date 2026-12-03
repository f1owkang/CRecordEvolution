import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useTr } from '../ui/index.js';
import { ChartSurface } from '../ui/ChartSurface.jsx';
import { ascByTs, pickPairs, svgTsLine } from '../charts.js';
import { fmtFix, fmtInt, fmtTs } from '../core.js';
import { toTimelineRow } from './timeline.jsx';

const SERIES = [
  {
    field: 'power_w',
    label: 'sd_power',
    color: 'var(--data-power)',
    divisor: 1,
    unit: ' W',
    digits: 1,
    note: 'sd_power_basis',
  },
  {
    field: 'current_ua',
    label: 'sd_current',
    color: 'var(--data-current)',
    ref: 0,
    divisor: 1e6,
    unit: ' A',
    digits: 2,
  },
  {
    field: 'voltage_uv',
    label: 'sd_voltage',
    color: 'var(--data-voltage)',
    divisor: 1e6,
    unit: ' V',
    digits: 2,
  },
  {
    field: 'temp_c',
    label: 'sd_temp',
    color: 'var(--data-temp)',
    divisor: 1,
    unit: ' °C',
    digits: 0,
  },
  { field: 'cap', label: 'sd_soc', color: 'var(--data-soc)', divisor: 1, unit: '%', digits: 0 },
];

// 历史采样保存电流幅值；只用同一采样的有效电压与电流换算功率。
function samplePowerW({ current_ua, voltage_uv }) {
  if (!Number.isFinite(current_ua) || !Number.isFinite(voltage_uv) || voltage_uv <= 0) return null;
  return Math.abs(current_ua) * (voltage_uv / 1e12);
}

// 序列读数统一走这里：SOC 用整数，电流/电压/功率保留各自小数位。
function seriesValue(point, config) {
  if (!point) return '—';
  const value = point.y / config.divisor;
  return (config.digits === 0 ? fmtInt(value) : fmtFix(value, config.digits)) + config.unit;
}

function fmtScreenDuration(seconds, t) {
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return t('sd_dur_min', { n: minutes });
  return t('sd_dur_hm', { h: Math.floor(minutes / 60), m: minutes % 60 });
}

function SessionCharts({ samples, lang, t }) {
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
  // 功率是同一采样点电流×电压的派生序列；缺电压的采样不画功率点。
  const seriesSamples = useMemo(
    () =>
      samples.map(function (sample) {
        return { ...sample, power_w: samplePowerW(sample) };
      }),
    [samples]
  );
  // 所有序列共用采样窗口的横轴：某条序列缺点时，共享游标仍与其它图对齐。
  const timeDomain = useMemo(
    function () {
      const xs = samples.map((sample) => Number(sample.ts)).filter((ts) => isFinite(ts));
      return xs.length ? { min: Math.min.apply(null, xs), max: Math.max.apply(null, xs) } : null;
    },
    [samples]
  );
  const series = useMemo(
    () =>
      SERIES.map((config) => ({
        ...config,
        points: pickPairs(seriesSamples, 'ts', config.field).filter(
          // temp_c=0 表示该拍没读到温度，不是 0℃；不画假点（负温度合法）。
          (point) => config.field !== 'temp_c' || point.y !== 0
        ),
      })),
    [seriesSamples]
  );
  const screenSegments = useMemo(
    function () {
      if (!timeDomain || timeDomain.max <= timeDomain.min) return [];
      const out = [];
      for (let i = 0; i < samples.length; i++) {
        const start = Number(samples[i].ts);
        const end = i + 1 < samples.length ? Number(samples[i + 1].ts) : timeDomain.max;
        if (!isFinite(start) || !isFinite(end) || end <= start) continue;
        const state = samples[i].screen || 'unknown';
        const last = out[out.length - 1];
        if (last && last.state === state && last.end === start) last.end = end;
        else out.push({ state, start, end });
      }
      return out;
    },
    [samples, timeDomain]
  );
  const selectedPct =
    timeDomain && timeDomain.max > timeDomain.min
      ? ((Number(selected.ts) - timeDomain.min) / (timeDomain.max - timeDomain.min)) * 100
      : 0;
  const screenTotals = useMemo(
    function () {
      const totals = { on: 0, off: 0, doze: 0 };
      for (const segment of screenSegments) {
        if (totals[segment.state] != null) totals[segment.state] += segment.end - segment.start;
      }
      return totals;
    },
    [screenSegments]
  );
  const screenSummary = ['on', 'off', 'doze']
    .filter((state) => screenTotals[state] > 0)
    .map((state) => t('sd_screen_' + state) + ' ' + fmtScreenDuration(screenTotals[state], t))
    .join(' · ');
  const screenEnergy = useMemo(
    function () {
      const totals = { on: 0, off: 0, doze: 0 };
      const hasPower = (sample) =>
        Number(sample.voltage_uv) > 0 &&
        sample.current_ua != null &&
        Number.isFinite(Number(sample.current_ua));
      for (let i = 0; i + 1 < samples.length; i++) {
        const state = samples[i].screen;
        if (totals[state] == null) continue;
        if (!hasPower(samples[i]) || !hasPower(samples[i + 1])) continue;
        const seconds = Number(samples[i + 1].ts) - Number(samples[i].ts);
        if (!(seconds > 0)) continue;
        const power = (samplePowerW(samples[i]) + samplePowerW(samples[i + 1])) / 2;
        totals[state] += (power * seconds) / 3600;
      }
      return totals;
    },
    [samples]
  );
  const energySummary = ['on', 'off', 'doze']
    .filter((state) => screenEnergy[state] > 0.001)
    .map((state) => t('sd_screen_' + state) + ' ' + screenEnergy[state].toFixed(2) + ' Wh')
    .join(' · ');
  return (
    <div class="sd-charts">
      <p class="sd-chart-hint">{t('sd_chart_hint')}</p>
      <div class="sd-inspector">
        <label class="sd-timeline">
          <span>{t('sd_time')}</span>
          <strong>{time}</strong>
          {samples.length > 1 && (
            <input
              type="range"
              min="0"
              max={samples.length - 1}
              value={index}
              class="sd-scrubber"
              style={{ '--sample-progress': index / (samples.length - 1) }}
              aria-label={t('sd_time')}
              aria-valuetext={time}
              onInput={(e) => setIndex(Number(e.currentTarget.value))}
            />
          )}
        </label>
        <div class="sd-inspector-meta">
          <span class="sd-screen">
            {t('sd_screen')} · {screenText}
          </span>
          <span class="sd-sample-position" aria-hidden="true">
            {index + 1} / {samples.length}
          </span>
        </div>
      </div>
      {timeDomain.max > timeDomain.min && (
        <div class="sd-time-range">
          <span aria-label={t('sd_range_start')}>{fmtTs(lang, timeDomain.min, true)}</span>
          <span aria-label={t('sd_range_end')}>{fmtTs(lang, timeDomain.max, true)}</span>
        </div>
      )}
      {series.map((config) => {
        if (!config.points.length) return null;
        const pointIndex = config.points.findIndex((point) => point.x === Number(selected.ts));
        const point = config.points[pointIndex];
        function selectPoint(next) {
          const target = config.points[next];
          if (target) setIndex(samples.findIndex((sample) => sample.ts === target.x));
        }
        // 温度列用 0 表示“该拍未读到”，不能交给 svgTsLine 画成 0℃ 假点；
        // 只过滤该序列的绘图行，时间轴仍使用完整采样窗口。
        const chartRows =
          config.field === 'temp_c'
            ? seriesSamples.filter((sample) => Number(sample.temp_c) !== 0)
            : seriesSamples;
        return (
          <div class="sd-chart" key={config.field} data-series={config.field}>
            <div class="sd-chart-head">
              <h3>{t(config.label)}</h3>
              <span class="sd-last">{seriesValue(point, config)}</span>
            </div>
            <ChartSurface
              className="chart"
              html={svgTsLine(
                chartRows,
                600,
                150,
                config.color,
                config.field,
                config.ref,
                pointIndex,
                timeDomain
              )}
              count={config.points.length}
              scrubbable={config.points.length > 1}
              onSelect={selectPoint}
              onScrub={selectPoint}
            />
            {config.note ? <div class="sd-note">{t(config.note)}</div> : null}
          </div>
        );
      })}
      {screenSegments.length > 0 && (
        <section class="sd-screen-panel" aria-label={t('sd_screen_section')}>
          <h3>{t('sd_screen_section')}</h3>
          <div class="sd-screen-strip" role="img" aria-label={t('sd_screen')}>
            {screenSegments.map((segment, segmentIndex) => (
              <span
                key={segmentIndex}
                class={'sd-screen-seg ' + segment.state}
                style={{
                  width:
                    ((segment.end - segment.start) / (timeDomain.max - timeDomain.min)) * 100 + '%',
                }}
              />
            ))}
            <span
              class="sd-screen-cursor"
              style={{ left: Math.max(0, Math.min(100, selectedPct)) + '%' }}
            />
          </div>
          {screenSummary ? <div class="sd-screen-summary">{screenSummary}</div> : null}
          {energySummary && (
            <>
              <div class="sd-energy-summary">
                {t('sd_energy_by_screen')} · {energySummary}
              </div>
              <div class="sd-energy-note">{t('sd_energy_note')}</div>
            </>
          )}
        </section>
      )}
    </div>
  );
}

// 单次会话详情底部弹层：记录摘要 + 功率/电流/电压/温度/SOC 五条曲线。
// 五条线共用同一采样时间轴和一条垂直游标，点按/拖动任一图都会同步所有读数。
// 数据只来自 `batteryd session <end_ts> <kind>`，后端最多返回 1200 个点；
// 图表仍由 charts.js 生成 SVG、ChartSurface 承载，不在组件里拼字符串。
function SessionDetail(props) {
  const { t, lang } = useTr();
  const detail = props.detail;
  const dialogRef = useRef(null);
  const closeButton = useRef(null);
  const drag = useRef(null);
  const isOpen = detail != null;
  useEffect(() => {
    if (!isOpen) return;
    const opener = document.activeElement;
    const dialog = dialogRef.current;
    if (!dialog.open) dialog.showModal();
    closeButton.current?.focus({ preventScroll: true });
    return () => {
      dialog.close();
      drag.current = null;
      opener?.focus({ preventScroll: true });
    };
  }, [isOpen]);
  if (!detail) return null;
  const doc = detail.doc || {};
  const samples = ascByTs(doc.samples).filter(
    (sample) => Number.isSafeInteger(sample?.ts) && sample.ts > 0
  );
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
    drag.current = { id: e.pointerId, y: e.clientY };
    e.currentTarget.setPointerCapture(e.pointerId);
  }

  function moveDrag(e) {
    if (drag.current?.id !== e.pointerId) return;
    const offset = Math.max(0, e.clientY - drag.current.y);
    dialogRef.current.style.setProperty('--sd-drag', offset + 'px');
  }

  function endDrag(e) {
    if (drag.current?.id !== e.pointerId) return;
    const shouldClose = e.type === 'pointerup' && e.clientY - drag.current.y >= 80;
    drag.current = null;
    dialogRef.current.style.removeProperty('--sd-drag');
    if (shouldClose) props.onClose();
  }

  return (
    <dialog
      ref={dialogRef}
      class="sd-sheet"
      aria-labelledby="sd-title"
      onCancel={(e) => {
        e.preventDefault();
        props.onClose();
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) props.onClose();
      }}
    >
      <header class="sd-toolbar">
        <div
          class="sd-grip"
          aria-hidden="true"
          onPointerDown={startDrag}
          onPointerMove={moveDrag}
          onPointerUp={endDrag}
          onPointerCancel={endDrag}
          onLostPointerCapture={endDrag}
        />
        <div class="sd-head">
          <div class="sd-heading">
            <h2 id="sd-title" class="sd-title">
              {t('sd_title')}
            </h2>
            {row && <div class="sd-subtitle">{row.title}</div>}
          </div>
          <button
            ref={closeButton}
            type="button"
            class="sd-close"
            onClick={props.onClose}
            aria-label={t('sd_close')}
          >
            ×
          </button>
        </div>
      </header>
      <div class="sd-scroll" tabindex="0">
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
            <div class="sd-overview">
              <div class="sd-summary">
                <span class="sd-primary">{row.primary}</span>
                <span class={'sd-status' + (row.statusOk ? ' is-ok' : '')}>{row.status}</span>
              </div>
              {row.detail.length > 0 && (
                <dl class="sd-facts">
                  {row.detail.map(([label, value]) => (
                    <div key={label}>
                      <dt>{label}</dt>
                      <dd>{value}</dd>
                    </div>
                  ))}
                </dl>
              )}
            </div>
            {samples.length ? (
              <SessionCharts
                key={(charge?.end_ts || discharge?.ts || 'detail') + ':' + samples.length}
                samples={samples}
                lang={lang}
                t={t}
              />
            ) : (
              <div class="sd-state">{t('sd_empty')}</div>
            )}
            <div class="sd-note">{t('sd_samples', { n: samples.length })}</div>
          </div>
        ) : (
          <div class="sd-state is-err">{t('sd_error')}</div>
        )}
      </div>
    </dialog>
  );
}

export { SessionDetail };
