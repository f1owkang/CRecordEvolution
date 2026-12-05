import { useEffect, useState } from 'preact/hooks';
import { selectedText } from '../chartTap.js';
import { fmtInt } from '../core.js';
import { ChartSurface } from '../ui/ChartSurface.jsx';
import { useTr } from '../ui/index.js';
import { buildTrendModel } from './trendsModel.js';

// 读数行：未选中显示点按提示，选中后显示该点的「时间 · 数值」。
function TrendDet({ text, hint }) {
  return <div class="trend-det">{text == null ? <span class="hint">{hint}</span> : text}</div>;
}

// 小多图卡片：标题 + 最新值 + 迷你图；只有 small 存在时才是可点开大图的入口。
// 展开后的大图内点按只更新读数/高亮，不冒泡到卡片（否则会顺手把卡片收起）。
function TrendTile(props) {
  const clickable = !!props.small;
  function onKey(e) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      if (clickable) props.onToggle();
    }
  }
  return (
    <div
      class={'trend-tile' + (props.open ? ' is-open' : '')}
      role={clickable ? 'button' : null}
      tabIndex={clickable ? 0 : null}
      aria-expanded={clickable ? (props.open ? 'true' : 'false') : null}
      onClick={clickable ? props.onToggle : null}
      onKeyDown={clickable ? onKey : null}
    >
      <div class="trend-head">
        <span class="trend-title">{props.title}</span>
        <span class="trend-value">{props.value}</span>
      </div>
      {clickable ? (
        <div class="trend-spark" dangerouslySetInnerHTML={{ __html: props.small }} />
      ) : (
        <div class="trend-empty">{props.empty || '—'}</div>
      )}
      {clickable && props.open && props.big ? (
        <div>
          <ChartSurface
            className="trend-big"
            html={props.big}
            count={props.bigCount}
            scrubbable={props.det != null}
            onSelect={props.onSelect}
            onScrub={props.onSelect}
            stopPropagation
          />
          <TrendDet text={props.det} hint={props.hint} />
        </div>
      ) : null}
      {props.cap ? <div class="trend-cap">{props.cap}</div> : null}
    </div>
  );
}

// 大图卡片：容量与充电会话共用；extra 是容量卡独有的估算变化行。
function TrendHero(props) {
  return (
    <section class="trend-hero">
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
        />
      ) : (
        <div class="trend-empty">{props.empty}</div>
      )}
      {props.svg && props.evidenceLabel ? (
        <div class="trend-readout">
          <TrendDet text={props.det} hint={props.hint} />
          <button
            type="button"
            class="load-more trend-evidence"
            disabled={!props.openEvidence}
            onClick={props.openEvidence}
          >
            {props.evidenceLabel}
          </button>
        </div>
      ) : props.svg ? (
        <TrendDet text={props.det} hint={props.hint} />
      ) : null}
      {props.controls || null}
      <div class="trend-cap">{props.caption}</div>
      {props.extra ? <div class="trend-cap">{props.extra}</div> : null}
    </section>
  );
}

// 四张小多图：点开同一时间只展开一张，再次点按收起。
function TrendGrid({ tiles, openTile, onToggleTile }) {
  return (
    <div class="trend-grid">
      {tiles.map((tile) => (
        <TrendTile
          key={tile.key}
          title={tile.title}
          value={tile.value}
          small={tile.small}
          big={tile.big}
          open={openTile === tile.key}
          onToggle={() => onToggleTile(openTile === tile.key ? null : tile.key)}
          cap={tile.cap}
          empty={tile.empty}
          bigCount={tile.rows.length}
          det={tile.det}
          hint={tile.hint}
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
// 并把模型排成两张 hero + 四张小图。
function TrendsView({ trends, openTile, onToggleTile, onOpenDetail }) {
  const { t, lang } = useTr();
  const [sel, setSel] = useState(NO_SEL);
  // 未采信样本默认收起：默认画面只留有效样本与基线，避免离群点压扁量程；
  // `未采信 N` 胶囊可随时打开，数据没有被删除。
  const [showRejected, setShowRejected] = useState(false);
  // 数据换了一份（切范围/筛选/刷新）就清空选中，避免旧下标指向新的点。
  useEffect(
    function () {
      setSel(NO_SEL);
      setShowRejected(false);
    },
    [trends]
  );
  const selMap = { cap: sel.cap, archive: sel.archive, ses: sel.ses, tiles: {} };
  if (openTile != null && sel.tileKey === openTile) selMap.tiles[openTile] = sel.tileIndex;
  const model = buildTrendModel(trends, t, lang, selMap, { showRejected });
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
          <button
            type="button"
            class="evidence-toggle"
            aria-pressed={showRejected ? 'true' : 'false'}
            onClick={toggleRejected}
          >
            <span class="evidence-dot is-rejected" aria-hidden="true" />
            {t('hist_evidence_rejected', { n: fmtInt(counts.rejected) })}
          </button>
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
  function selectTile(index) {
    setSel((old) =>
      index == null
        ? { ...old, tileKey: null, tileIndex: null }
        : { ...old, tileKey: openTile, tileIndex: index }
    );
  }
  // 展开/收起/换一张小图都清空小图的选中，避免再打开时残留上一次的读数。
  function toggleTile(key) {
    setSel((old) => (old.tileKey == null ? old : { ...old, tileKey: null, tileIndex: null }));
    onToggleTile(key);
  }

  const capacityHero = {
    title: t('hist_trend_capacity'),
    value: t('hist_cap_baseline_value', { v: model.capVal }),
    svg: model.capSvg,
    empty: t('hist_empty_trends'),
    caption: model.capCaption,
    extra: model.estDelta,
    points: model.capRows,
    det: selectedText(model.capRows, model.capFormat, sel.cap),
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
    hint,
    onSelect: selectArchive,
    onScrub: selectArchive,
  };
  const sessionsHero = {
    title: t('hist_trend_sessions'),
    value: model.sesVal,
    svg: model.sesBig,
    empty: t('hist_empty_records'),
    caption: model.sesCap,
    extra: model.sesNote,
    points: model.sesRows,
    det: selectedText(model.sesRows, model.sesFormat, sel.ses),
    hint,
    onSelect: selectSes,
    onScrub: setSes,
    evidenceLabel,
    openEvidence: model.sesEvidence ? () => onOpenDetail(model.sesEvidence) : null,
  };
  const tiles = model.tiles.map(function (tile) {
    const open = openTile === tile.key;
    return {
      ...tile,
      hint,
      det: open
        ? selectedText(tile.rows, tile.format, sel.tileKey === tile.key ? sel.tileIndex : null)
        : null,
      onSelect: selectTile,
    };
  });
  return (
    <div class="trend-wrap">
      <TrendHero {...capacityHero} />
      <TrendHero {...archiveHero} />
      <TrendHero {...sessionsHero} />
      <TrendGrid tiles={tiles} openTile={openTile} onToggleTile={toggleTile} />
    </div>
  );
}

export { TrendsView };
