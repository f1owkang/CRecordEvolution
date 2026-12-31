import { describe, expect, it } from 'vitest';
import {
  deviceItems,
  diagOutcome,
  exportOutcome,
  powerItem,
  powerOutcome,
} from './settingsModel.js';

// 导出结果：成功显示后端路径原文，失败只保留错误 key（切语言生效）。
describe('exportOutcome 数据导出结果', () => {
  it('成功 → 显示后端输出的文件路径行', () => {
    const out = exportOutcome({
      errno: 0,
      stdout: '导出完成：/data/adb/modules/CRecordEvolution/data/export-1.json（JSON，1 条会话）',
    });
    expect(out.error).toBe(false);
    expect(out.text).toContain('export-1.json');
    expect(out.message).toBe(null);
  });
  it('已确认失败 → export_fail 错误 key', () => {
    [null, { errno: 1, stdout: '' }].forEach(function (r) {
      const out = exportOutcome(r);
      expect(out.error).toBe(true);
      expect(out.message).toEqual({ key: 'export_fail' });
      expect(out.text).toBe('');
    });
  });
  it('回执丢失或成功回执缺少文件路径 → 结果未确认', () => {
    for (const result of [
      { errno: -1, unconfirmed: true },
      { errno: 0, stdout: '  ' },
    ]) {
      expect(exportOutcome(result)).toMatchObject({
        error: false,
        message: { key: 'export_unconfirmed' },
      });
    }
  });
});

describe('deviceItems 设备自检', () => {
  const t = (key) => key;

  it('完整 device 块按固定顺序输出行', () => {
    const doc = {
      device: {
        supply: 'battery',
        cells_physical: 2,
        cells_report: 2,
        cell_evidence: 'voltage',
        current_unit: 'ma',
        current_scale: 1000,
        counter_unit: 'uah',
        design_source: 'sysfs',
        design_mismatch: true,
        calibrated: true,
        features: [
          { key: 'charge_session', ok: true },
          { key: 'ica', ok: false },
        ],
      },
    };
    const rows = deviceItems(doc, t);
    expect(rows.map((row) => row.field)).toEqual([
      'dev_supply',
      'dev_cells',
      'dev_voltage',
      'dev_current',
      'dev_counter',
      'dev_design',
      'dev_cal',
      'dev_feat',
    ]);
    const byField = Object.fromEntries(rows.map((row) => [row.field, row.value]));
    expect(byField.dev_supply).toBe('battery');
    expect(byField.dev_cells).toBe('2');
    expect(byField.dev_voltage).toBe('settings_device_voltage_series');
    expect(byField.dev_current).toBe('mA ×1000');
    expect(byField.dev_counter).toBe('µAh');
    expect(byField.dev_design).toBe('settings_device_design_sysfs · settings_device_mismatch');
    expect(byField.dev_cal).toBe('settings_device_calibrated_yes');
    expect(byField.dev_feat).toEqual(['device_feat_charge_session']);
  });

  it('单芯电压保留物理电芯未知状态', () => {
    const rows = deviceItems({ device: { cells_report: 1 } }, t);
    expect(rows.find((row) => row.field === 'dev_cells').value).toBe('settings_device_unknown');
    expect(rows.find((row) => row.field === 'dev_voltage').value).toBe(
      'settings_device_voltage_single'
    );
  });

  it('旧 daemon 没有 device 块 → 输出空数组（整段不渲染）', () => {
    expect(deviceItems({}, t)).toEqual([]);
    expect(deviceItems({ device: null }, t)).toEqual([]);
  });
});

describe('diagOutcome 诊断复制结果', () => {
  it('命令失败或空输出 → diag_error，带标记 error', () => {
    expect(diagOutcome({ errno: 1, stdout: '', stderr: 'x' }, false)).toEqual({
      busy: false,
      message: { key: 'diag_error' },
      text: '',
      error: true,
    });
    expect(diagOutcome({ errno: 0, stdout: '   ' }, false).message).toEqual({ key: 'diag_error' });
    expect(diagOutcome(null, false).message).toEqual({ key: 'diag_error' });
  });

  it('复制成功 → diag_copied，无兜底文本', () => {
    expect(diagOutcome({ errno: 0, stdout: 'diag text' }, true)).toEqual({
      busy: false,
      message: { key: 'diag_copied' },
      text: '',
      error: false,
    });
  });

  it('复制失败 → diag_copy_fail，并把文本放进只读文本框兜底', () => {
    const state = diagOutcome({ errno: 0, stdout: 'diag text' }, false);
    expect(state.message).toEqual({ key: 'diag_copy_fail' });
    expect(state.text).toBe('diag text');
    expect(state.error).toBe(true);
  });

  it('message 始终是 {key} 而不是已翻译字符串（切语言后渲染时再翻译）', () => {
    const states = [
      diagOutcome({ errno: 1 }, false),
      diagOutcome({ errno: 0, stdout: 'ok' }, true),
      diagOutcome({ errno: 0, stdout: 'ok' }, false),
    ];
    states.forEach(function (state) {
      expect(typeof state.message).toBe('object');
      expect(typeof state.message.key).toBe('string');
      expect(state.message.key.length).toBeGreaterThan(0);
    });
  });
});

describe('powerOutcome 电源轨测量结果', () => {
  const t = (key) => key;

  it('成功只保留结构与取值完整的电源轨', () => {
    const out = powerOutcome({
      doc: {
        rails: [
          { rail: 'A', subsystem: 'CPU', energy_uj: 12345, duration_ms: 2000 },
          { rail: 'B', energy_uj: -1, duration_ms: 2000 },
          { rail: 'C', energy_uj: 1, duration_ms: 0 },
          { rail: 5, energy_uj: 1, duration_ms: 1 },
        ],
      },
    });
    expect(out.error).toBe(false);
    expect(out.rails).toHaveLength(1);
    expect(out.rails[0].rail).toBe('A');
  });

  it('传输/解析/超时错误与设备无可用轨分开标记', () => {
    expect(powerOutcome({ error: { key: 'err_run', vars: { detail: 'timeout' } } })).toEqual({
      busy: false,
      rails: null,
      error: true,
    });
    expect(powerOutcome(null)).toEqual({ busy: false, rails: null, error: true });
    expect(powerOutcome({ doc: { rails: [] } })).toEqual({ busy: false, rails: [], error: false });
  });

  it('电源轨读数走 i18n，错误态用统一错误回执且不显示旧轨', () => {
    const failed = powerItem(t, { busy: false, rails: null, error: true });
    expect(failed.status).toEqual({ text: 'power_error', error: true });
    expect(failed.rails).toBeUndefined();
    expect(powerItem(t, { busy: false, rails: [], error: false }).status).toEqual({
      text: 'power_unavailable',
      error: false,
    });
    const ok = powerItem(t, {
      busy: false,
      rails: [{ rail: 'A', subsystem: 'CPU', energy_uj: 12345, duration_ms: 2000 }],
      error: false,
    });
    expect(ok.status).toBeNull();
    expect(ok.rails[0]).toEqual({
      label: 'CPU',
      rail: 'A',
      energy: 'power_rail_value',
      duration: 'power_rail_value',
    });
  });
});
