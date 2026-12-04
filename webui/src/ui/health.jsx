import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { runJsonDoc } from '../core.js';
import { buildHistoryCmd } from '../history/historyCommand.js';
import { SessionDetail } from '../history/SessionDetail.jsx';
import { useSessionDetail } from '../history/useSessionDetail.js';
import { useTr } from './context.js';
import { ChartSurface } from './ChartSurface.jsx';
import { buildHealthModel } from './healthModel.js';

// 健康页只额外拉一次 history 趋势：长期档案、ICA/CCCT/放电观测不在 json 概览里。
// 用同样的固定模板命令与 JSON 校验；首次激活或手动刷新时取数，其他时候不重复请求。
function useHealthTrends(active, reloadKey, batterySince, learning) {
  const [state, setState] = useState(null);
  const seq = useRef(0);
  const lastRequest = useRef('');
  const key = `${reloadKey}:${batterySince}:${learning}`;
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

function ignoreSelect() {}

function HealthSessionLink({ session }) {
  const { t } = useTr();
  const { detail, openDetail, closeDetail } = useSessionDetail();
  return (
    <div>
      <button type="button" class="health-retry" onClick={() => openDetail(session)}>
        {t('hist_open_evidence')}
      </button>
      <SessionDetail detail={detail} onClose={closeDetail} />
    </div>
  );
}

function Health(props) {
  const { t, lang } = useTr();
  const batterySince = props.doc?.evidence?.battery_since;
  const learning = props.doc?.evidence?.status === 'learning';
  const { data, loading, err, retry } = useHealthTrends(
    props.active,
    props.reloadKey,
    batterySince,
    learning
  );
  const m = buildHealthModel(props.doc, data, lang, t);
  const sourceLine = [m.evidence.source, m.evidence.grade].filter(Boolean).join(' · ');
  const ringLabel =
    m.pctText != null
      ? t('health_title') + ' ' + m.pctText + '%'
      : m.unavailableText || t('health_unavailable');
  return (
    <section class={'page' + (props.active ? ' is-active' : '')} id="page_health" role="tabpanel">
      <section class="health-hero">
        <div
          class="health-ring"
          style={{ '--pct': m.ringPct + '%' }}
          role="img"
          aria-label={ringLabel}
        >
          <div class="health-ring-core">
            {m.pctText != null ? (
              <span class="health-pct">
                {m.pctText}
                <i>%</i>
              </span>
            ) : (
              <span class="health-pct is-na">—</span>
            )}
          </div>
        </div>
        <div class="health-summary">
          <div class="health-head">
            <span>{t('health_title')}</span>
            {m.overview.badgeText ? (
              <span class={m.overview.badgeClass}>{m.overview.badgeText}</span>
            ) : null}
          </div>
          <dl class="health-capacities">
            {m.capacities.map(({ key, label, value }) => (
              <div key={key}>
                <dt>{label}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
        </div>
        {m.pctText == null && m.unavailableText ? (
          <div class="health-status-note">{m.unavailableText}</div>
        ) : null}
        {m.evidence.summary ? <div class="health-meta">{m.evidence.summary}</div> : null}
        {sourceLine ? <div class="health-source">{sourceLine}</div> : null}
      </section>

      <section class="panel health-card health-chain">
        <div class="ptitle">{t('health_chain_title')}</div>
        <dl class="health-chain-row">
          {m.chain.map((step) => (
            <div class="health-chain-step" key={step.key}>
              <dt>{step.label}</dt>
              <dd>{step.value}</dd>
            </div>
          ))}
        </dl>
        <div class="health-chain-flow">{m.flow}</div>
        {m.evidence.session ? (
          <HealthSessionLink
            key={`${batterySince}:${m.evidence.session.ts}`}
            session={m.evidence.session}
          />
        ) : null}
        {m.evidence.tech.length ? (
          <ul class="health-chain-tech">
            {m.evidence.tech.map((label) => (
              <li key={label}>{label}</li>
            ))}
          </ul>
        ) : null}
      </section>

      <section class="panel health-card health-quality">
        <div class="health-card-head">
          <span class="ptitle">{t('health_quality_title')}</span>
          {m.quality ? (
            <span class={'badge ' + (m.quality.good ? 'meas' : 'warn')}>{m.quality.grade}</span>
          ) : null}
        </div>
        {m.quality ? (
          <div>
            <div class="health-channels">
              {m.quality.rows.map(function (row) {
                return (
                  <div class="health-channel" key={row.key}>
                    <span class="health-channel-label">{row.label}</span>
                    <span class="health-channel-track" aria-hidden="true">
                      <span class="health-channel-fill" style={{ width: row.pct + '%' }} />
                    </span>
                    <span class="health-channel-value">{row.text}</span>
                  </div>
                );
              })}
            </div>
            <div class="health-quality-meta">
              {m.quality.spread} · {m.quality.calibration}
            </div>
          </div>
        ) : (
          <div class="health-empty">{t('health_quality_empty')}</div>
        )}
      </section>

      <section class="panel health-card health-archive">
        <div class="health-card-head">
          <span class="ptitle">{t('health_archive_title')}</span>
          {m.archive.count ? <span class="health-archive-value">{m.archive.value}</span> : null}
        </div>
        {loading && data == null ? (
          <div class="health-empty">{t('health_loading')}</div>
        ) : err && data == null ? (
          <div class="health-empty is-err" role="alert">
            <div>{t('health_archive_error')}</div>
            <button type="button" class="health-retry" onClick={retry}>
              {t('health_retry')}
            </button>
          </div>
        ) : m.archive.count ? (
          <div>
            <ChartSurface
              className="chart"
              html={m.archive.svg}
              count={m.archive.count}
              onSelect={ignoreSelect}
            />
            <div class="health-archive-caption">{m.archive.caption}</div>
          </div>
        ) : (
          <div class="health-empty">{t('health_archive_empty')}</div>
        )}
      </section>

      <section class="panel health-card health-advanced">
        <div class="ptitle">{t('health_advanced_title')}</div>
        <div class="health-adv-list">
          {m.advanced.map(function (row) {
            return (
              <details class="health-adv-row" key={row.key}>
                <summary class="health-adv-summary">
                  <span class="health-adv-label">
                    <span class="health-adv-info" aria-hidden="true">
                      i
                    </span>
                    {row.label}
                  </span>
                  <span class="health-adv-result">
                    <span class={'health-adv-value' + (row.pending ? ' is-pending' : '')}>
                      {row.value}
                    </span>
                    {row.note ? <span class="health-adv-note">{row.note}</span> : null}
                  </span>
                </summary>
                <div class="health-adv-explainer">
                  <p>{t('health_explain_' + row.key)}</p>
                  <p class="health-adv-reference">{t('health_reference_' + row.key)}</p>
                </div>
              </details>
            );
          })}
        </div>
        <div class="health-advanced-note">{t('health_advanced_note')}</div>
      </section>
    </section>
  );
}

export { Health, useHealthTrends };
