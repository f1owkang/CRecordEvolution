import { describe, expect, it } from 'vitest';
import { plural, translate } from './i18n.js';

describe('plural 占位符与数量语义', () => {
  it('调用方传入的 n（如千分位文本）不被实际数量覆盖', () => {
    expect(
      plural('zh', 1234, 'overview_meta_samples_one', 'overview_meta_samples', { n: '1,234' })
    ).toBe('采信样本 1,234');
    expect(
      plural('en', 2, 'overview_meta_samples_one', 'overview_meta_samples', { n: '1,200' })
    ).toBe('1,200 counted samples');
  });

  it('未传 vars.n 时用实际数量填充，且不修改调用方对象', () => {
    const vars = {};
    expect(plural('en', 3, 'hist_records_count_one', 'hist_records_count', vars)).toBe('3 records');
    expect(vars).toEqual({});
    expect(plural('en', 1, 'hist_records_count_one', 'hist_records_count')).toBe('1 record');
  });

  it('_one/_many 按实际数量选择，零值可走 zeroKey', () => {
    expect(plural('en', 1, 'overview_meta_samples_one', 'overview_meta_samples', { n: '1' })).toBe(
      '1 counted sample'
    );
    expect(plural('en', 2, 'overview_meta_samples_one', 'overview_meta_samples', { n: '2' })).toBe(
      '2 counted samples'
    );
    expect(plural('en', 0, 'samples_one', 'samples_many', null, 'samples_zero')).toBe(
      'No samples yet'
    );
  });
});

describe('新增/调整文案的中英文对齐', () => {
  for (const key of [
    'refresh_data_fail',
    'power_error',
    'power_rail_value',
    'sd_error',
    'hist_empty_sessions_chart',
    'health_meta_samples',
    'health_archive_error',
  ]) {
    it(key + ' 中英都有文案', () => {
      expect(translate('zh', key)).not.toBe(key);
      expect(translate('en', key)).not.toBe(key);
    });
  }

  it('sd_error 说明下一步（关闭重开、设置页刷新）', () => {
    expect(translate('zh', 'sd_error')).toContain('重试');
    expect(translate('zh', 'sd_error')).toContain('设置页');
    expect(translate('en', 'sd_error').toLowerCase()).toContain('retry');
    expect(translate('en', 'sd_error').toLowerCase()).toContain('settings');
  });

  it('采信样本与采信会话使用统一的采信词汇', () => {
    expect(translate('zh', 'health_meta_samples')).toBe('采信样本');
    expect(translate('en', 'health_meta_samples')).toBe('Counted samples');
    expect(translate('zh', 'hist_empty_sessions_chart')).toContain('采信');
    expect(translate('en', 'hist_empty_sessions_chart')).toContain('counted');
  });

  it('power_rail_value 保留数值参数供列头单位下的单元格格式化', () => {
    expect(translate('zh', 'power_rail_value', { n: '12.345' })).toBe('12.345');
    expect(translate('en', 'power_rail_value', { n: '2.00' })).toBe('2.00');
  });
});
