import { runJsonDoc } from '../core.js';
import { buildSessionCmd } from './historyCommand.js';

const CACHE_LIMIT = 12;
const DETAIL_ERROR = { busy: false, err: { key: 'sd_error' }, doc: null };

function matchesSession(doc, { kind, ts, charge, discharge }) {
  if (kind === 'charge') {
    const record = doc?.charge;
    return (
      record?.end_ts === ts &&
      (charge?.id == null || record.id === charge.id) &&
      (charge?.start_ts == null || record.start_ts === charge.start_ts)
    );
  }
  const record = doc?.discharge;
  return (
    record?.ts === ts &&
    (discharge?.secs == null || record.secs === discharge.secs) &&
    (discharge?.start_cap == null || record.start_cap === discharge.start_cap)
  );
}

// 同一命令只发一次。每个入口仍独立核对记录，避免把同秒的另一条会话当成当前记录。
function createSessionReader(read = runJsonDoc) {
  const cache = new Map();
  const pending = new Map();

  function remember(cmd, result) {
    cache.delete(cmd);
    cache.set(cmd, result);
    if (cache.size > CACHE_LIMIT) cache.delete(cache.keys().next().value);
  }

  return function readSession(event) {
    const cmd = buildSessionCmd(event?.ts, event?.kind, event?.charge?.id);
    if (!cmd) return Promise.resolve(DETAIL_ERROR);
    const cached = cache.get(cmd);
    if (cached && matchesSession(cached.doc, event)) {
      remember(cmd, cached);
      return Promise.resolve(cached);
    }

    let request = pending.get(cmd);
    if (!request) {
      const { kind, ts } = event;
      request = Promise.resolve()
        .then(() => read(cmd, { samples: 'array' }))
        .then(({ doc, error }) => {
          if (error) return { ...DETAIL_ERROR, err: error };
          if (!matchesSession(doc, { kind, ts })) return DETAIL_ERROR;
          const result = { busy: false, err: null, doc };
          remember(cmd, result);
          return result;
        })
        .catch(() => DETAIL_ERROR)
        .finally(() => pending.delete(cmd));
      pending.set(cmd, request);
    }
    return request.then((result) =>
      result.err || matchesSession(result.doc, event) ? result : DETAIL_ERROR
    );
  };
}

export { createSessionReader };
