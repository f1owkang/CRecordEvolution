import { useMemo, useState } from 'preact/hooks';
import { createSessionReader } from './sessionReader.js';

const LOADING = { busy: true, err: null, doc: null };

// 展开的记录和完整弹层复用读取；手动刷新后下一次打开会重新读取。
export function useSessionDetail(reloadKey) {
  const readSession = useMemo(() => createSessionReader(), [reloadKey]);
  const [detail, setDetail] = useState(null);
  const [preview, setPreview] = useState(null);
  const currentPreview = preview?.reader === readSession ? preview : null;

  function showPreview(event, request = event && readSession(event)) {
    if (!event) {
      setPreview(null);
      return;
    }
    const pending = { event, request, reader: readSession, result: LOADING };
    setPreview(pending);
    request.then((result) => {
      setPreview((current) => (current === pending ? { ...pending, result } : current));
    });
  }

  function openDetail(event) {
    const source = currentPreview?.event === event ? currentPreview : null;
    if (source?.result.doc) {
      setDetail(source.result);
      return;
    }
    const request = source?.result.busy ? source.request : readSession(event);
    if (source?.result.err) showPreview(event, request);
    const pending = { ...LOADING };
    setDetail(pending);
    request.then((result) => {
      setDetail((current) => (current === pending ? result : current));
    });
  }

  return {
    detail,
    preview: currentPreview,
    showPreview,
    openDetail,
    closeDetail: () => setDetail(null),
  };
}
