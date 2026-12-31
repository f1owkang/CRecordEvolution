// 手动刷新回执：取数失败优先按错误回执，成功才报 refresh_done；
// once 失败/未确认的既有优先级在取数成功时保持不变。
function refreshReceipt({ fetched, failed, unconfirmed }) {
  if (!fetched) {
    return failed
      ? { key: 'refresh_fail', error: true }
      : { key: 'refresh_data_fail', error: true };
  }
  if (unconfirmed) return { key: 'refresh_unconfirmed', error: false };
  if (failed) return { key: 'refresh_fail', error: true };
  return { key: 'refresh_done', error: false };
}

export { refreshReceipt };
