import { describe, expect, it } from 'vitest';
import {
  createHistoryQueryState,
  historyParamsKey,
  historyQueryReducer,
  historyQueryScoped,
} from './historyQueryModel.js';

const OLD_KEY = historyParamsKey(30, 'all', 'records');
const NEW_KEY = historyParamsKey(7, 'charge', 'trends');

function doc(tag, extra) {
  return {
    events: [{ kind: 'charge', ts: tag, charge: { id: String(tag) } }],
    summary: { valid_sessions: tag },
    trends: { tag: tag },
    has_more: true,
    next_before: tag,
    ...extra,
  };
}

function load(state, key, data, reset) {
  return historyQueryReducer(state, { type: 'loaded', key: key, doc: data, reset: reset });
}

function fail(state, key, reset) {
  return historyQueryReducer(state, {
    type: 'failed',
    key: key,
    error: { key: 'err_run', vars: { detail: 'boom' } },
    reset: reset,
  });
}

describe('historyQueryModel 查询参数作用域', () => {
  it('天数、筛选、视图任一变化都会生成新的参数键', () => {
    expect(historyParamsKey(30, 'all', 'records')).not.toBe(historyParamsKey(7, 'all', 'records'));
    expect(historyParamsKey(30, 'all', 'records')).not.toBe(
      historyParamsKey(30, 'charge', 'records')
    );
    expect(historyParamsKey(30, 'all', 'records')).not.toBe(historyParamsKey(30, 'all', 'trends'));
  });

  it('切换查询后旧键的摘要、列表与错误都不再可见', () => {
    const old = load(createHistoryQueryState(), OLD_KEY, doc(1), true);
    expect(historyQueryScoped(old, OLD_KEY).data).toEqual(doc(1));
    expect(historyQueryScoped(old, NEW_KEY)).toEqual({ data: null, err: null });
  });

  it('新查询失败后只展示新键的错误，不残留旧摘要和内容', () => {
    const old = load(createHistoryQueryState(), OLD_KEY, doc(1), true);
    const failed = fail(old, NEW_KEY, true);
    const next = historyQueryScoped(failed, NEW_KEY);
    expect(next.data).toBeNull();
    expect(next.err).toEqual({
      key: 'err_run',
      vars: { detail: 'boom' },
      reset: true,
    });
    expect(historyQueryScoped(failed, OLD_KEY)).toEqual({ data: null, err: null });
    // 重试新查询时清掉错误，但仍不会把旧参数的数据拿回来。
    const retrying = historyQueryReducer(failed, { type: 'reset-start', key: NEW_KEY });
    expect(historyQueryScoped(retrying, NEW_KEY)).toEqual({ data: null, err: null });
  });

  it('新查询重试成功后替换为当前参数的数据', () => {
    const old = load(createHistoryQueryState(), OLD_KEY, doc(1), true);
    const failed = fail(old, NEW_KEY, true);
    const loaded = load(failed, NEW_KEY, doc(2), true);
    expect(historyQueryScoped(loaded, NEW_KEY)).toEqual({ data: doc(2), err: null });
  });
});

describe('historyQueryModel 同参数刷新、重试与分页', () => {
  it('同参数刷新失败保留旧数据，并在重试时继续展示', () => {
    const old = load(createHistoryQueryState(), OLD_KEY, doc(1), true);
    const failed = fail(old, OLD_KEY, true);
    const view = historyQueryScoped(failed, OLD_KEY);
    expect(view.data).toEqual(doc(1));
    expect(view.err).toEqual({
      key: 'err_run',
      vars: { detail: 'boom' },
      reset: true,
    });
    const retrying = historyQueryReducer(failed, { type: 'reset-start', key: OLD_KEY });
    expect(historyQueryScoped(retrying, OLD_KEY)).toEqual({ data: doc(1), err: null });
    const loaded = load(retrying, OLD_KEY, doc(2), true);
    expect(historyQueryScoped(loaded, OLD_KEY)).toEqual({ data: doc(2), err: null });
  });

  it('同参数刷新在途时保留旧数据', () => {
    const old = load(createHistoryQueryState(), OLD_KEY, doc(1), true);
    const retrying = historyQueryReducer(old, { type: 'reset-start', key: OLD_KEY });
    expect(historyQueryScoped(retrying, OLD_KEY)).toEqual({ data: doc(1), err: null });
  });

  it('追加分页失败保留当前列表，重试成功合并下一页事件', () => {
    const first = doc(1, {
      events: [{ kind: 'charge', ts: 100, charge: { start_ts: 10, id: '1' } }],
      next_before: 100,
    });
    const old = load(createHistoryQueryState(), OLD_KEY, first, true);
    const failed = fail(old, OLD_KEY, false);
    const view = historyQueryScoped(failed, OLD_KEY);
    expect(view.data).toEqual(first);
    expect(view.err.reset).toBe(false);

    const second = doc(2, {
      events: [{ kind: 'charge', ts: 90, charge: { start_ts: 20, id: '2' } }],
      next_before: 90,
      has_more: false,
    });
    const merged = load(failed, OLD_KEY, second, false);
    const loaded = historyQueryScoped(merged, OLD_KEY);
    expect(loaded.err).toBeNull();
    expect(loaded.data.events.map((event) => event.ts)).toEqual([100, 90]);
    expect(loaded.data.summary).toEqual(first.summary);
    expect(loaded.data.has_more).toBe(false);
    expect(loaded.data.next_before).toBe(90);
  });
});
