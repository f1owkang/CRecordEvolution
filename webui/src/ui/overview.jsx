import { useState, useEffect } from 'preact/hooks';
import { fmtMah, fmtTs } from '../core.js';
import { ChartSurface } from './ChartSurface.jsx';
import { useTr } from './context.js';
import { Card, Progress, RowButton } from './material.jsx';
import { buildOverviewModel } from './overviewModel.js';
import './overviewTrend.css';

function ChartCard(props) {
  const { t } = useTr();
  const [idx, setIdx] = useState(null);
  const points = props.points || [];
  // 只有「数据窗口本身」变了才清空选中（点数变化或最后一个点的时间戳变化）；
  // 不要依赖整个 doc 引用——温度每变 0.1℃ 都会换一份 doc，那样选中的点会被
  // 下一轮轮询清掉。
  const lastTs = points.length ? points[points.length - 1].row.ts : 0;
  useEffect(
    function () {
      setIdx(null);
    },
    [points.length, lastTs]
  );
  if (props.hidden) return null;
  const hasSvg = typeof props.svg === 'function' && points.length > 0;
  const selected = idx == null || idx >= points.length ? null : idx;
  return (
    <Card class="panel">
      <h2 class="ptitle">{props.title}</h2>
      {hasSvg ? (
        <ChartSurface
          className="chart"
          html={props.svg(selected)}
          count={points.length}
          scrubbable={selected != null}
          onSelect={setIdx}
          onScrub={setIdx}
          selected={selected}
          label={t('chart_controls', { name: props.title })}
        />
      ) : (
        <div class="row empty">{props.empty}</div>
      )}
      {hasSvg ? (
        <div class="det" aria-live="polite">
          {selected == null ? (
            <span class="hint">{t('tap_hint')}</span>
          ) : (
            props.format(points[selected].row)
          )}
        </div>
      ) : null}
      {props.cap ? <div class="cap">{props.cap}</div> : null}
    </Card>
  );
}
function Cell(props) {
  const Label = props.onClick ? RowButton : 'div';
  return (
    <Card class={'cell' + (props.pt ? ' pt' : '')} style={props.style}>
      <Label title={props.title} aria-expanded={props.expanded} onClick={props.onClick}>
        <div class="label">{props.label}</div>
        <div class="val">{props.value}</div>
        {props.detail || null}
      </Label>
    </Card>
  );
}

// 实时卡放在健康度下方；model 为 null 时整卡不渲染。
// 各分段（状态/指标/会话/预计）缺失时各自省略，占位符不进入 DOM。
function ChargeCard(props) {
  const model = props.model;
  if (!model) return null;
  return (
    <Card class="charge-card" data-field="live">
      <div class="charge-head">
        <h2>{model.title}</h2>
        {model.cap != null && <strong>{model.cap}%</strong>}
        {model.statusText ? (
          <span class={'badge ' + model.statusClass}>{model.statusText}</span>
        ) : null}
      </div>
      {model.cap != null && (
        <div class="charge-level">
          <span>{model.cap}%</span>
          <Progress value={model.cap / 100} aria-label={model.title} />
        </div>
      )}
      {model.metrics.length ? (
        <dl class="charge-metrics">
          {model.metrics.map(function (metric) {
            return (
              <div key={metric.key} class="charge-metric">
                <dt class="label">{metric.label}</dt>
                <dd class="val">{metric.value}</dd>
              </div>
            );
          })}
        </dl>
      ) : null}
      {(model.metaText || model.etaText) && (
        <div class="charge-meta">
          {model.metaText}
          {model.etaText && (
            <>
              {model.metaText && ' '}
              <span class="charge-eta">{(model.metaText ? '· ' : '') + model.etaText}</span>
            </>
          )}
        </div>
      )}
    </Card>
  );
}
function OverviewLoading({ t }) {
  return (
    <>
      <Card class="hero hero-loading" aria-hidden="true">
        <div class="hero-head">
          <h2>{t('health_title')}</h2>
        </div>
        <div class="skeleton skeleton-value" />
        <div class="skeleton skeleton-wide" />
        <div class="hero-footer">
          <div class="skeleton skeleton-wide" />
        </div>
      </Card>
      <Card class="charge-card charge-loading" aria-hidden="true">
        <div class="charge-head">
          <h2>{t('charge_title')}</h2>
        </div>
        <div class="skeleton skeleton-track" />
        <div class="charge-metrics">
          <div class="skeleton" />
          <div class="skeleton" />
          <div class="skeleton" />
        </div>
      </Card>
    </>
  );
}

function DeviceCard({ model }) {
  if (!model) return null;
  return (
    <Card class="panel overview-device" data-field="device">
      <h2 class="ptitle">{model.title}</h2>
      <dl class="overview-device-list">
        {model.rows.map(({ key, label, value }) => (
          <div key={key} class="overview-device-row" data-field={key}>
            <dt class="label">{label}</dt>
            <dd class="val">{value}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

function EstimateTrend({ trend, t }) {
  return (
    <figure class="overview-trend" data-field="est-trend">
      <figcaption class="overview-trend-caption">{t('panel_est')}</figcaption>
      <div
        class="overview-trend-plot"
        role="img"
        aria-label={trend.label}
        dangerouslySetInnerHTML={{ __html: trend.svg }}
      />
    </figure>
  );
}

function OverviewHero({ m, t }) {
  return (
    <Card class="hero">
      <div class="hero-head">
        <h2>{t('health_title')}</h2>
        {m.badgeText ? <span class={m.badgeClass}>{m.badgeText}</span> : null}
      </div>
      <div class="overview-hero-reading">
        {m.pctText != null ? (
          <div class="hero-line">
            {m.pctText}
            <span class="unit">%</span>
          </div>
        ) : m.unavailableText ? (
          <div class="hero-unavailable">{m.unavailableText}</div>
        ) : null}
        {m.pctText != null && m.estTrend ? <EstimateTrend trend={m.estTrend} t={t} /> : null}
      </div>
      {m.capacities && (
        <dl class="health-capacities">
          {Object.entries(m.capacities).map(([key, value]) => (
            <div key={key}>
              <dt>{t('health_capacity_' + key)}</dt>
              <dd>{value} mAh</dd>
            </div>
          ))}
        </dl>
      )}
      <div class="sub">{m.subText}</div>
      {(m.estMetaText || m.tempText) && (
        <div class="hero-footer">
          {m.estMetaText ? <div class="hero-meta">{m.estMetaText}</div> : null}
          {m.tempText ? <div class="hero-temp">{m.tempText}</div> : null}
        </div>
      )}
    </Card>
  );
}

function Overview(props) {
  const { t, lang } = useTr();
  const [qualOpen, setQualOpen] = useState(false);
  const m = buildOverviewModel(props.doc, lang, t);
  return (
    <section
      class={'page' + (props.active ? ' is-active' : '')}
      id="page_overview"
      role="tabpanel"
      aria-labelledby="nav_overview"
      inert={!props.active}
    >
      <div class={'overview-cards' + (props.doc ? ' data-reveal' : '')}>
        {props.initialPending ? (
          <OverviewLoading t={t} />
        ) : (
          <>
            <OverviewHero m={m} t={t} />
            <ChargeCard model={m.charge} />
          </>
        )}
      </div>
      {props.initialPending && (
        <div class="sr-only" role="status">
          {t('loading')}
        </div>
      )}
      {/* 主卡已给出「实测 / 设计」与样本量，指标格不再重复设计容量与实测估算 */}
      <section class="grid">
        <Cell label={t('label_full')} value={m.fullText} />
        <Cell label={t('label_cycles')} value={m.cyclesText} />
        <Cell label={t('label_cyceq')} value={m.cyceqText} />
        <Cell label={t('label_rmoh')} value={m.rmohText} />
        <Cell label={t('label_trend')} value={m.trendText} style={{ gridColumn: 'span 2' }} />
        <Cell
          label={t('label_qual')}
          value={m.qualityText}
          style={{
            gridColumn: 'span 2',
          }}
          pt={m.qualityOk}
          title={m.qualityOk ? m.qualityDetailText : null}
          expanded={m.qualityOk ? qualOpen : null}
          onClick={
            m.qualityOk
              ? function () {
                  setQualOpen(!qualOpen);
                }
              : null
          }
          detail={
            m.qualityOk ? (
              qualOpen ? (
                <div class="det">{m.qualityDetailText}</div>
              ) : (
                <div class="det">
                  <span class="hint">{t('qual_tap_hint')}</span>
                </div>
              )
            ) : null
          }
        />
      </section>
      <DeviceCard model={m.device} />
      <ChartCard
        hidden={!m.showEst}
        title={t('panel_est')}
        svg={m.estSvg}
        points={m.estPoints}
        empty={t('est_empty')}
        cap={m.estCap}
        format={function (r) {
          return fmtTs(lang, r.ts) + ' · ' + fmtMah(r.mah);
        }}
      />
    </section>
  );
}
export { Overview };
