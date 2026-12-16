import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { runJsonDoc } from '../core.js';
import { buildHistoryCmd } from '../history/historyCommand.js';
import { useTr } from './context.js';
import { ChartSurface } from './ChartSurface.jsx';
import { Button, Card, Progress, RowButton } from './material.jsx';
import { Icon } from './components.jsx';
import { buildHealthModel, healthTrendRevision } from './healthModel.js';

// 健康页激活时按采信时间和各类观测的最近记录刷新，概览的其他轮询变化不触发历史查询。
function useHealthTrends(active, reloadKey, batterySince, learning, revision) {
  const [state, setState] = useState(null);
  const seq = useRef(0);
  const lastRequest = useRef('');
  const key = `${reloadKey}:${batterySince}:${learning}:${revision}`;
  const load = useCallback(() => {
    const id = ++seq.current;
    setState((old) => ({
      batterySince,
      data: old?.batterySince === batterySince ? old?.data : null,
      loading: true,
      err: null,
    }));
    const cmd = buildHistoryCmd({ days: 90, type: 'charge' });
    runJsonDoc(batterySince == null ? cmd : cmd + ' --current-battery', { trends: 'object' }).then(
      (res) => {
        if (id !== seq.current) return;
        const sameBattery = batterySince == null || res.doc?.battery_since === batterySince;
        setState((old) => ({
          batterySince,
          data: res.error ? old?.data : sameBattery ? res.doc.trends : null,
          loading: false,
          err: res.error,
        }));
      }
    );
  }, [key, batterySince]);
  useEffect(() => {
    if (!active || lastRequest.current === key) return;
    lastRequest.current = key;
    load();
  }, [active, key, load]);
  return {
    ...(state?.batterySince === batterySince ? state : null),
    retry: load,
  };
}

function HealthHero({ model, t, pending, archivePending }) {
  const preview = model.pctText != null && model.archive?.preview;
  const showArchiveLoading = archivePending && (pending || model.pctText != null);
  return (
    <Card class="health-hero" aria-labelledby="health-title">
      <div class="health-card-head">
        <h2 id="health-title">{t('health_title')}</h2>
        {model.badgeText ? <span class={model.badgeClass}>{model.badgeText}</span> : null}
      </div>
      <div class="health-outcome">
        <p
          class={
            'health-pct' +
            (pending
              ? ' skeleton skeleton-value'
              : model.pctText == null
                ? ' is-na'
                : ' data-reveal')
          }
          aria-hidden={pending || null}
        >
          {model.pctText != null ? (
            <>
              {model.pctText}
              <span>%</span>
            </>
          ) : pending ? null : (
            '—'
          )}
        </p>
        {!pending && model.outcomeNote && <p class="health-outcome-note">{model.outcomeNote}</p>}
        {showArchiveLoading && (
          <div class="health-sparkline sparkline-loading" aria-hidden="true">
            <div class="skeleton skeleton-wide" />
            <div class="skeleton skeleton-spark" />
            <div class="skeleton skeleton-wide" />
          </div>
        )}
        {preview && (
          <figure class="health-sparkline data-reveal">
            <div class="health-archive-caption">
              <span>{t('hist_trend_capacity')}</span>
              <strong>{preview.value}</strong>
            </div>
            <div class="chart" dangerouslySetInnerHTML={{ __html: preview.svg() }} />
            <figcaption class="health-archive-caption">
              <span>{preview.start}</span>
              <span>{preview.end}</span>
            </figcaption>
          </figure>
        )}
      </div>
      <dl class="health-capacities">
        {model.capacities.map(({ key, label, value }) => (
          <div key={key}>
            <dt>{label}</dt>
            <dd>{pending ? <span class="skeleton skeleton-wide" aria-hidden="true" /> : value}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

function ArchiveChart({ archive, t }) {
  const [selectedTs, setSelectedTs] = useState(null);
  const selected = archive.points.findIndex((point) => point.ts === selectedTs);
  const point = archive.points[selected] ?? archive.latest;
  const label = selected < 0 && archive.latest.exact ? t('health_archive_latest') : point.date;
  function scrubPoint(index) {
    setSelectedTs(archive.points[index].ts);
  }
  function selectPoint(index) {
    const ts = archive.points[index]?.ts;
    setSelectedTs(ts === selectedTs || ts == null ? null : ts);
  }
  function onKeyDown(event) {
    const last = archive.points.length - 1;
    const current = selected < 0 ? last : selected;
    const target = {
      ArrowLeft: Math.max(0, current - 1),
      ArrowRight: Math.min(last, current + 1),
      Home: 0,
      End: last,
    }[event.key];
    if (event.key === 'Escape' && selected >= 0) {
      event.stopPropagation();
      setSelectedTs(null);
    }
    if (target == null) return;
    event.preventDefault();
    scrubPoint(target);
  }
  return (
    <figure class="health-archive-figure data-reveal">
      <div class="health-archive-reading" aria-live="polite">
        <span class="health-archive-value">{point.value}</span>
        <span>{point.averaged ? `${label} · ${t('health_archive_average')}` : label}</span>
      </div>
      <div
        class="health-archive-plot"
        role="group"
        aria-label={t('health_archive_controls')}
        tabIndex={0}
        onKeyDown={onKeyDown}
      >
        <ChartSurface
          className="chart"
          html={archive.svg(selected)}
          count={archive.points.length}
          onSelect={selectPoint}
          scrubbable={selected >= 0}
          onScrub={scrubPoint}
        />
        {archive.scale.length ? (
          <div class="health-archive-scale">
            {archive.scale.map((tick) => (
              <span key={tick}>{tick}</span>
            ))}
          </div>
        ) : null}
      </div>
      <figcaption class="health-archive-caption">
        <span>{archive.range}</span>
        <span>{archive.caption}</span>
      </figcaption>
    </figure>
  );
}

function HealthArchive({ archive, batterySince, loading, err, retry, t }) {
  return (
    <Card class="panel health-card health-archive" aria-labelledby="health-archive-title">
      <h2 class="ptitle" id="health-archive-title">
        {t('health_archive_title')}
      </h2>
      {/* 有旧数据但刷新失败：保留图表同时明确提示，不要静默展示过期数据。 */}
      {archive && err ? (
        <div class="health-empty is-err health-archive-stale" role="alert">
          <div>{t('health_archive_stale')}</div>
          <Button variant="outline" class="health-retry" onClick={retry}>
            {t('health_retry')}
          </Button>
        </div>
      ) : null}
      {archive ? (
        <ArchiveChart key={batterySince} archive={archive} t={t} />
      ) : loading ? (
        <div class="archive-loading" role="status">
          <span class="sr-only">{t('health_loading')}</span>
          <div class="skeleton skeleton-wide" aria-hidden="true" />
          <div class="skeleton skeleton-plot" aria-hidden="true" />
          <div class="skeleton skeleton-wide" aria-hidden="true" />
        </div>
      ) : err ? (
        <div class="health-empty is-err" role="alert">
          <div>{t('health_archive_error')}</div>
          <Button variant="outline" class="health-retry" onClick={retry}>
            {t('health_retry')}
          </Button>
        </div>
      ) : (
        <div class="health-empty">{t('health_archive_empty')}</div>
      )}
    </Card>
  );
}

function HealthQuality({ quality, t }) {
  const meta = [quality?.spread, quality?.calibration].filter(Boolean).join(' · ');
  return (
    <Card class="panel health-card health-quality" aria-labelledby="health-quality-title">
      <div class="health-card-head">
        <h2 class="ptitle" id="health-quality-title">
          {t('health_quality_title')}
        </h2>
        {quality?.grade ? (
          <span class={'badge ' + (quality.good ? 'meas' : 'warn')}>{quality.grade}</span>
        ) : null}
      </div>
      {quality ? (
        <>
          <table class="health-channels" aria-labelledby="health-quality-title">
            <tbody>
              {quality.rows.map((row) => (
                <tr class="health-channel" data-channel={row.key} key={row.key}>
                  <th scope="row">{row.label}</th>
                  <td>
                    <div class="health-channel-reading">
                      <Progress
                        class="health-channel-track"
                        value={row.pct / 100}
                        aria-hidden="true"
                      />
                      <span class="health-channel-value">{row.text}</span>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {meta ? <p class="health-quality-meta">{meta}</p> : null}
        </>
      ) : (
        <div class="health-empty">{t('health_quality_empty')}</div>
      )}
    </Card>
  );
}

function HealthDisclosure({ className, label, children }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div class={className} data-expanded={expanded ? 'true' : undefined}>
      <RowButton aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        {label}
        <span slot="end">
          <Icon name={expanded ? 'expand-less' : 'expand-more'} />
        </span>
      </RowButton>
      {expanded && children}
    </div>
  );
}

function HealthEvidence({ evidence, t }) {
  const { source, sourceLabel, note, samples, updated, versions } = evidence;
  if (!source && !note && !samples && !updated && !versions.length) return null;
  return (
    <Card class="panel health-card health-evidence" aria-labelledby="health-evidence-title">
      <h2 class="ptitle" id="health-evidence-title">
        {t('health_evidence_title')}
      </h2>
      {source && (
        <dl class="health-evidence-source">
          <dt>{sourceLabel ?? t('health_evidence_source')}</dt>
          <dd>{source}</dd>
        </dl>
      )}
      {note && <p class="health-evidence-note">{note}</p>}
      {(samples || updated) && (
        <dl class="health-evidence-meta">
          {samples && (
            <div>
              <dt>{t('health_meta_samples')}</dt>
              <dd>{samples}</dd>
            </div>
          )}
          {updated && (
            <div>
              <dt>{t('health_evidence_updated')}</dt>
              <dd>{updated}</dd>
            </div>
          )}
        </dl>
      )}
      {versions.length ? (
        <HealthDisclosure className="health-versions" label={t('health_versions_title')}>
          <ul class="health-version-list">
            {versions.map((version) => (
              <li key={version}>{version}</li>
            ))}
          </ul>
        </HealthDisclosure>
      ) : null}
    </Card>
  );
}

function HealthAdvanced({ rows, t }) {
  return (
    <Card class="panel health-card health-advanced" aria-labelledby="health-advanced-title">
      <h2 class="ptitle" id="health-advanced-title">
        {t('health_advanced_title')}
      </h2>
      <div class="health-adv-list">
        {rows.map((row) => (
          <HealthDisclosure
            className="health-adv-row"
            key={row.key}
            label={
              <span class="health-adv-summary">
                <span class="health-adv-label">{row.label}</span>
                <span class="health-adv-result">
                  <span class={'health-adv-value' + (row.pending ? ' is-pending' : '')}>
                    {row.value}
                  </span>
                  {row.note ? <span class="health-adv-note">{row.note}</span> : null}
                </span>
              </span>
            }
          >
            <div class="health-adv-explainer">
              <p>{t('health_explain_' + row.key)}</p>
              <p class="health-adv-reference">{t('health_reference_' + row.key)}</p>
            </div>
          </HealthDisclosure>
        ))}
      </div>
    </Card>
  );
}

function Health({ active, doc, reloadKey, initialPending }) {
  const { t, lang } = useTr();
  const batterySince = doc?.evidence?.battery_since;
  const learning = doc?.evidence?.status === 'learning';
  const { data, loading, err, retry } = useHealthTrends(
    active && !initialPending,
    reloadKey,
    batterySince,
    learning,
    healthTrendRevision(doc)
  );
  const model = buildHealthModel(doc, data, lang, t);
  const archivePending = !data && loading !== false;
  return (
    <section
      class={'page' + (active ? ' is-active' : '')}
      id="page_health"
      role="tabpanel"
      aria-labelledby="nav_health"
      inert={!active}
    >
      <HealthHero model={model} t={t} pending={initialPending} archivePending={archivePending} />
      <HealthArchive
        archive={model.archive}
        batterySince={batterySince}
        loading={archivePending}
        err={err}
        retry={retry}
        t={t}
      />
      <HealthQuality quality={model.quality} t={t} />
      <HealthEvidence evidence={model.evidence} t={t} />
      <HealthAdvanced rows={model.advanced} t={t} />
    </section>
  );
}

export { Health, useHealthTrends };
