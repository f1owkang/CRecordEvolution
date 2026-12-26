import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { selectedText } from '../chartTap.js';
import { fmtInt } from '../core.js';
import { ChartSurface } from '../ui/ChartSurface.jsx';
import { useStyle, useTr } from '../ui/index.js';
import { Button, Card, FilterChip } from '../ui/material.jsx';
import { buildTrendModel } from './trendsModel.js';
import './trendReadout.css';

// 读数行：未选中显示点按提示，选中后显示该点的「时间 · 数值」。
// aria-live 让键盘逐点查看时读屏能跟着读出新读数（普通轮询不会改这一行）。
function TrendDet({ text, hint }) {
  return (
    <div class="trend-det" aria-live="polite">
      {text == null ? <span class="hint">{hint}</span> : text}
    </div>
  );
}

// 卡片的图表宽度会随视口、界面风格的卡片内边距变化；同步给模型，让 SVG
// 用户单位的轴字号按实际缩放比例补偿，渲染后仍是 12px。
function useTrendChartWidth(trends, showRejected, style) {
  const wrapRef = useRef(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(
    function () {
      const wrap = wrapRef.current;
      if (!wrap) return;
      function measure() {
        const chart = wrap.querySelector('.chart, .trend-big');
        if (!chart) return;
        const next = Math.round(chart.getBoundingClientRect().width * 10) / 10;
        if (next > 0) setWidth((old) => (old === next ? old : next));
      }
      measure();
      const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(measure) : null;
      if (observer) {
        wrap.querySelectorAll('.chart, .trend-big').forEach((chart) => observer.observe(chart));
      }
      window.addEventListener('resize', measure);
      return function () {
        observer?.disconnect();
        window.removeEventListener('resize', measure);
      };
    },
    [trends, showRejected, style]
  );
  return [wrapRef, width];
}

function TrendReadout({ det, hint, summary }) {
  const idle = det == null && summary;
  return (
    <div class="trend-readout-copy">
      {idle ? (
        <div class="trend-idle" key="summary">
          <span class="trend-idle-fact">{summary.latest}</span>
          {summary.change ? <span class="trend-idle-fact">{summary.change}</span> : null}
        </div>
      ) : null}
      <TrendDet key="det" text={det} hint={hint} />
    </div>
  );
}

// 小多图卡片：标题 + 最新值 + 可交互大图 + 读数行。默认就是展开的大图，
// 不再做折叠：四张图都在首屏可点按、可拖动、可用键盘选点。
function TrendTile(props) {
  const interactive = !!props.big && props.bigCount > 0;
  return (
    <Card class="trend-tile">
      <div class="trend-head">
        <span class="trend-title">{props.title}</span>
        <span class="trend-value">{props.value}</span>
      </div>
      {interactive ? (
        <>
          <ChartSurface
            className="trend-big"
            html={props.big}
            count={props.bigCount}
            scrubbable={props.det != null || !!props.onSelect}
            onSelect={props.onSelect}
            onScrub={props.onSelect}
            selected={props.selected}
            label={props.label}
          />
          <TrendDet text={props.det} hint={props.hint} />
        </>
      ) : (
        <div class="trend-empty">{props.empty || '—'}</div>
      )}
      {props.cap ? <div class="trend-cap">{props.cap}</div> : null}
    </Card>
  );
}

// 大图卡片：容量与充电会话共用；extra 是容量卡独有的估算变化行。
function TrendHero(props) {
  return (
    <Card class="trend-hero">
      <div class="trend-head">
        <span class="trend-title">{props.title}</span>
        <span class="trend-value">{props.value}</span>
      </div>
      {props.svg ? (
        <ChartSurface
          className="chart"
          html={props.svg}
          count={props.points.length}
          scrubbable={props.det != null}
          onSelect={props.onSelect}
          onScrub={props.onScrub || props.onSelect}
          selected={props.selected}
          label={props.label}
        />
      ) : (
        <div class="trend-empty">{props.empty}</div>
      )}
      {props.svg && props.evidenceLabel ? (
        <div class={'trend-readout' + (props.det == null && props.summary ? ' has-summary' : '')}>
          <TrendReadout det={props.det} hint={props.hint} summary={props.summary} />
          <Button
            variant="outline"
            class="load-more trend-evidence"
            disabled={!props.openEvidence}
            onClick={props.openEvidence}
          >
            {props.evidenceLabel}
          </Button>
        </div>
      ) : props.svg ? (
        <TrendDet text={props.det} hint={props.hint} />
      ) : null}
      {props.controls || null}
      <div class="trend-cap">{props.caption}</div>
      {props.extra ? <div class="trend-cap">{props.extra}</div> : null}
    </Card>
  );
}

// 四张可交互大图：全部直接展开，按整行排列（不再有「点开才出现大图」的折叠态）。
function TrendList({ tiles }) {
  return (
    <div class="trend-list">
      {tiles.map((tile) => (
        <TrendTile
          key={tile.key}
          title={tile.title}
          value={tile.value}
          big={tile.big}
          cap={tile.cap}
          empty={tile.empty}
          bigCount={tile.rows.length}
          det={tile.det}
          hint={tile.hint}
          selected={tile.selected}
          label={tile.label}
          onSelect={tile.onSelect}
        />
      ))}
    </div>
  );
}

// 趋势空态：整页只有一个提示，独立成组件让 TrendsView 少一层 JSX 缩进。
function TrendEmpty({ message }) {
  return (
    <div class="hist-empty">
      <div class="t">{message}</div>
    </div>
  );
}

const NO_SEL = { cap: null, archive: null, ses: null, tileKey: null, tileIndex: null };

// 趋势视图：派生数据全部在 buildTrendModel，这里只维护「哪张图的哪个点被选中」
// 并把模型排成三张 hero + 四张可交互大图。
function TrendsView({ trends, onOpenDetail }) {
  const { t, lang } = useTr();
  const style = useStyle();
  const [sel, setSel] = useState(NO_SEL);
  // 未采信样本默认收起：默认画面只留有效样本与基线，避免离群点压扁量程；
  // `未采信 N` 胶囊可随时打开，数据没有被删除。
  const [showRejected, setShowRejected] = useState(false);
  const [wrapRef, chartWidth] = useTrendChartWidth(trends, showRejected, style);
  // 数据换了一份（切范围/筛选/刷新）就清空选中，避免旧下标指向新的点。
  useEffect(
    function () {
      setSel(NO_SEL);
      setShowRejected(false);
    },
    [trends]
  );
  const selMap = { cap: sel.cap, archive: sel.archive, ses: sel.ses, tiles: {} };
  if (sel.tileKey != null) selMap.tiles[sel.tileKey] = sel.tileIndex;
  const model = buildTrendModel(trends, t, lang, selMap, {
    showRejected,
    renderedWidth: chartWidth,
  });
  if (!model.hasAnyData) return <TrendEmpty message={t('hist_empty_trends')} />;

  const hint = t('tap_hint');
  const evidenceLabel = t('hist_open_evidence');
  const counts = model.evidenceCounts;
  const hasRejected = counts.rejected > 0;
  function selectCap(index) {
    setSel((old) => (old.cap === index ? old : { ...old, cap: index }));
  }
  // 切换未采信样本时清空容量选中：下标所指的行在两种视图里不同。
  function toggleRejected() {
    setShowRejected((value) => !value);
    setSel((old) => (old.cap == null ? old : { ...old, cap: null }));
  }
  const capacityControls =
    counts.valid + counts.rejected > 0 ? (
      <div class="evidence-controls">
        <div class="evidence-legend">
          <span class="evidence-key">
            <span class="evidence-dot" aria-hidden="true" />
            {t('hist_evidence_valid', { n: fmtInt(counts.valid) })}
          </span>
          {model.baselineCount > 0 && (
            <span class="evidence-key">
              <span class="evidence-line" aria-hidden="true" />
              {t('hist_evidence_baseline')}
            </span>
          )}
        </div>
        {/* 未采信点既是图例也是开关：按压态=已显示，计数始终保留 */}
        {hasRejected && (
          <FilterChip
            class="evidence-toggle"
            active={showRejected}
            onClick={toggleRejected}
            icon={<span class="evidence-dot is-rejected" aria-hidden="true" />}
          >
            {t('hist_evidence_rejected', { n: fmtInt(counts.rejected) })}
          </FilterChip>
        )}
      </div>
    ) : null;
  function selectArchive(index) {
    setSel((old) => (old.archive === index ? old : { ...old, archive: index }));
  }
  // 拖动用 setSes（只切到最近柱），点按用 selectSes（再点同一柱取消）；
  // 两种入口共用同一选中状态，但拖动经过当前柱时不能把它 toggle 掉。
  function setSes(index) {
    setSel((old) => (old.ses === index ? old : { ...old, ses: index }));
  }
  function selectSes(index) {
    setSel((old) => ({ ...old, ses: old.ses === index ? null : index }));
  }
  function selectTile(key, index) {
    setSel((old) =>
      index == null
        ? { ...old, tileKey: null, tileIndex: null }
        : { ...old, tileKey: key, tileIndex: index }
    );
  }

  const capacityHero = {
    title: t('hist_trend_capacity'),
    value: t('hist_cap_baseline_value', { v: model.capVal }),
    svg: model.capSvg,
    empty: t('hist_empty_trends'),
    caption: model.capCaption,
    extra: model.estDelta,
    summary: model.capSummary,
    points: model.capRows,
    det: selectedText(model.capRows, model.capFormat, sel.cap),
    selected: sel.cap,
    label: t('chart_controls', { name: t('hist_trend_capacity') }),
    hint,
    controls: capacityControls,
    onSelect: selectCap,
    onScrub: selectCap,
    evidenceLabel,
    openEvidence: model.capEvidence ? () => onOpenDetail(model.capEvidence) : null,
  };
  const archiveHero = {
    title: t('hist_trend_archive'),
    value: model.archiveVal,
    svg: model.archiveSvg,
    empty: t('hist_empty_trends'),
    caption: model.archiveCap,
    points: model.archiveRows,
    det: selectedText(model.archiveRows, model.archiveFormat, sel.archive),
    selected: sel.archive,
    label: t('chart_controls', { name: t('hist_trend_archive') }),
    hint,
    onSelect: selectArchive,
    onScrub: selectArchive,
  };
  const sessionsHero = {
    title: t('hist_trend_sessions'),
    value: model.sesVal,
    svg: model.sesBig,
    empty: t('hist_empty_sessions_chart'),
    caption: model.sesCap,
    extra: model.sesNote,
    points: model.sesRows,
    det: selectedText(model.sesRows, model.sesFormat, sel.ses),
    selected: sel.ses,
    label: t('chart_controls', { name: t('hist_trend_sessions') }),
    hint,
    onSelect: selectSes,
    onScrub: setSes,
    evidenceLabel,
    openEvidence: model.sesEvidence ? () => onOpenDetail(model.sesEvidence) : null,
  };
  const tiles = model.tiles.map(function (tile) {
    const selected = sel.tileKey === tile.key ? sel.tileIndex : null;
    return {
      ...tile,
      hint,
      selected,
      label: t('chart_controls', { name: tile.title }),
      det: selectedText(tile.rows, tile.format, selected),
      onSelect: (index) => selectTile(tile.key, index),
    };
  });
  return (
    <div class="trend-wrap" ref={wrapRef}>
      <TrendHero {...capacityHero} />
      <TrendHero {...archiveHero} />
      <TrendHero {...sessionsHero} />
      <TrendList tiles={tiles} />
    </div>
  );
}

export { TrendsView };
