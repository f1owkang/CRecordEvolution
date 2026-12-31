import { describe, expect, it } from 'vitest';
import { refreshReceipt } from './refreshModel.js';

describe('refreshReceipt 手动刷新回执', () => {
  it('once 与取数都成功才显示 refresh_done', () => {
    expect(refreshReceipt({ fetched: true, failed: false, unconfirmed: false })).toEqual({
      key: 'refresh_done',
      error: false,
    });
  });

  it('取数失败使用错误回执，不会同时显示刷新完成', () => {
    const receipt = refreshReceipt({ fetched: false, failed: false, unconfirmed: false });
    expect(receipt).toEqual({ key: 'refresh_data_fail', error: true });
    expect(receipt.key).not.toBe('refresh_done');
    expect(refreshReceipt({ fetched: false, failed: true, unconfirmed: false })).toEqual({
      key: 'refresh_fail',
      error: true,
    });
    expect(refreshReceipt({ fetched: false, failed: false, unconfirmed: true })).toEqual({
      key: 'refresh_data_fail',
      error: true,
    });
  });

  it('取数成功时保持 once 失败/未确认的既有回执优先级', () => {
    expect(refreshReceipt({ fetched: true, failed: true, unconfirmed: false })).toEqual({
      key: 'refresh_fail',
      error: true,
    });
    expect(refreshReceipt({ fetched: true, failed: true, unconfirmed: true })).toEqual({
      key: 'refresh_unconfirmed',
      error: false,
    });
    expect(refreshReceipt({ fetched: true, failed: false, unconfirmed: true })).toEqual({
      key: 'refresh_unconfirmed',
      error: false,
    });
  });
});
