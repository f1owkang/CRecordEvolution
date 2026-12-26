import { mergeHistoryEvents } from './historyCommand.js';

function historyParamsKey(days, filter, mode) {
  return days + '|' + filter + '|' + mode;
}

function createHistoryQueryState() {
  return { key: '', data: null, err: null };
}

// 历史数据与错误都属于发起请求时的参数键：切换天数/筛选/视图后，旧键的数据和
// 错误不再参与渲染，避免请求失败时把旧参数的摘要、列表或趋势当成新查询的结果。
// 同一参数键下刷新或追加失败时仍保留已有数据。
function historyQueryScoped(state, key) {
  if (!state || state.key !== key) return { data: null, err: null };
  return { data: state.data, err: state.err };
}

function historyQueryReducer(state, action) {
  if (action.type === 'reset-start') {
    if (state.key !== action.key || state.err == null) return state;
    return { ...state, err: null };
  }
  if (action.type === 'loaded') {
    return {
      key: action.key,
      data: action.reset
        ? action.doc
        : mergeHistoryEvents(state.key === action.key ? state.data : null, action.doc),
      err: null,
    };
  }
  if (action.type === 'failed') {
    return {
      key: action.key,
      data: state.key === action.key ? state.data : null,
      err: { key: action.error.key, vars: action.error.vars, reset: !!action.reset },
    };
  }
  return state;
}

export { historyParamsKey, createHistoryQueryState, historyQueryScoped, historyQueryReducer };
