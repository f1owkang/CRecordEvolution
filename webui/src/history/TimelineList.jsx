import { useTr } from '../ui/index.js';
import { Button } from '../ui/material.jsx';
import { plural } from '../i18n.js';
import { fmtDayLabel } from '../core.js';
import { TimelineEvent } from './timeline.jsx';
import { groupEventsByDay } from './timelineModel.js';

// 记录视图：按日期分组的时间轴 + 底部「加载更早 / 重试 / 已全部加载」。
// error 只在已有数据（分页失败）时由调用方传入：底部给一行错误 + 重试，
// 首屏与整页重载失败由 HistoryBody 顶部的错误行承担。
// busy 为整页重载在途/上一轮重载失败：禁用「加载更早」与重试，避免点出并行请求。
function TimelineList({
  events,
  hasMore,
  loadingMore,
  busy,
  error,
  openKey,
  preview,
  onToggleEvent,
  onOpenDetail,
  onLoadMore,
  onRetry,
}) {
  const { t, lang } = useTr();
  const groups = groupEventsByDay(events);

  return (
    <div>
      <div class="timeline" aria-busy={loadingMore || busy ? 'true' : 'false'}>
        {groups.map((group) => (
          <section class="tl-group" key={group.day} aria-labelledby={'tl-day-' + group.day}>
            <h2 class="tl-date" id={'tl-day-' + group.day}>
              <span>{fmtDayLabel(lang, group.events[0].event.ts)}</span>
              <span class="tl-count">
                {plural(lang, group.events.length, 'hist_records_count_one', 'hist_records_count')}
              </span>
            </h2>
            {group.events.map((item) => (
              <TimelineEvent
                key={item.key}
                event={item.event}
                kind={item.event.kind}
                open={openKey === item.key}
                preview={preview?.event === item.event ? preview.result : null}
                onToggle={() =>
                  openKey === item.key
                    ? onToggleEvent(null, null)
                    : onToggleEvent(item.key, item.event)
                }
                onOpenDetail={onOpenDetail}
              />
            ))}
          </section>
        ))}
      </div>
      <div class="hist-foot">
        {error ? (
          <div class="hist-more-err" role="alert">
            <div class="t">{t(error.key, error.vars)}</div>
            <Button
              variant="outline"
              class="load-more"
              disabled={loadingMore || busy}
              onClick={onRetry}
            >
              {t('hist_retry')}
            </Button>
          </div>
        ) : hasMore ? (
          <Button
            variant="outline"
            class="load-more"
            disabled={loadingMore || busy}
            onClick={onLoadMore}
          >
            {loadingMore ? t('loading') : t('hist_load_more')}
          </Button>
        ) : (
          <div class="note">{t('hist_all_loaded')}</div>
        )}
      </div>
    </div>
  );
}

export { TimelineList };
