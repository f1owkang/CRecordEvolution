import { useState } from 'preact/hooks';
import { runJsonDoc } from '../core.js';
import { buildSessionCmd } from './historyCommand.js';

// 记录、趋势和健康证据都验证返回的是请求的那条记录。
export function useSessionDetail() {
  const [detail, setDetail] = useState(null);

  function openDetail(event) {
    const cmd = buildSessionCmd(event?.ts, event?.kind);
    if (!cmd) return;
    const pending = { busy: true, err: null, doc: null };
    setDetail(pending);
    runJsonDoc(cmd, { samples: 'array' }).then(function (res) {
      const record = res.doc?.[event.kind];
      const sameRecord =
        event.kind === 'charge'
          ? record?.end_ts === event.ts &&
            (event.charge?.start_ts == null || record.start_ts === event.charge.start_ts)
          : record?.ts === event.ts;
      const next =
        res.error || !sameRecord
          ? { busy: false, err: res.error || { key: 'sd_error' }, doc: null }
          : { busy: false, err: null, doc: res.doc };
      setDetail((current) => (current === pending ? next : current));
    });
  }

  return { detail, openDetail, closeDetail: () => setDetail(null) };
}
