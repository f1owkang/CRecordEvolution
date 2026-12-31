import { describe, expect, it, vi } from 'vitest';
import { buildCellsCmd, cellsReadbackOK, cellsSelection } from './cellsSetting.js';
import { cellsItems } from './settingsModel.js';

const BIN = '/data/adb/modules/CRecordEvolution/bin/batteryd';

describe('buildCellsCmd 命令拼装', () => {
  it('手动值与恢复自动识别各走固定模板', () => {
    expect(buildCellsCmd('physical', '1')).toBe(BIN + ' cells set 1');
    expect(buildCellsCmd('physical', '2')).toBe(BIN + ' cells set 2');
    expect(buildCellsCmd('voltage', '1')).toBe(BIN + ' cells voltage 1');
    expect(buildCellsCmd('voltage', '2')).toBe(BIN + ' cells voltage 2');
    // 两项分别恢复自动识别：只清对应的一项。
    expect(buildCellsCmd('physical', 'auto')).toBe(BIN + ' cells clear physical');
    expect(buildCellsCmd('voltage', 'auto')).toBe(BIN + ' cells clear voltage');
  });

  it('白名单外的入参不拼命令', () => {
    for (const [kind, value] of [
      ['physical', '3'],
      ['physical', '2; id'],
      ['voltage', ''],
      ['cells', '1'],
      [undefined, '1'],
      // 原型链键不是合法子命令，不能借 SUBCOMMAND[kind] 判真进入拼装分支。
      ['__proto__', '1'],
      ['constructor', '1'],
      ['toString', 'auto'],
      ['hasOwnProperty', '1'],
    ]) {
      expect(buildCellsCmd(kind, value)).toBe(null);
    }
  });
});

describe('cellsSelection 当前选项', () => {
  it('依据为 manual 时取手动值，否则是自动识别', () => {
    expect(cellsSelection('physical', { cells_physical: 2, cells_physical_src: 'manual' })).toBe(
      '2'
    );
    expect(cellsSelection('physical', { cells_physical: 2, cells_physical_src: 'model' })).toBe(
      'auto'
    );
    expect(cellsSelection('voltage', { cells_report: 1, cells_report_src: 'manual' })).toBe('1');
    expect(cellsSelection('voltage', { cells_report: 2, cells_report_src: 'vmax' })).toBe('auto');
  });

  it('手动依据但取值非法时回退自动识别', () => {
    expect(cellsSelection('physical', { cells_physical: 3, cells_physical_src: 'manual' })).toBe(
      'auto'
    );
    expect(cellsSelection('voltage', {})).toBe('auto');
    expect(cellsSelection('physical', null)).toBe('auto');
  });
});

describe('cellsReadbackOK 回读校验', () => {
  it('手动值要求依据与取值同时匹配', () => {
    expect(
      cellsReadbackOK('physical', '2', { cells_physical: 2, cells_physical_src: 'manual' })
    ).toBe(true);
    expect(
      cellsReadbackOK('physical', '2', { cells_physical: 1, cells_physical_src: 'manual' })
    ).toBe(false);
    expect(
      cellsReadbackOK('physical', '2', { cells_physical: 2, cells_physical_src: 'model' })
    ).toBe(false);
    expect(cellsReadbackOK('voltage', '1', { cells_report: 1, cells_report_src: 'manual' })).toBe(
      true
    );
  });

  it('恢复自动识别要求依据是该项的合法自动来源', () => {
    expect(cellsReadbackOK('physical', 'auto', { cells_physical_src: 'model' })).toBe(true);
    expect(cellsReadbackOK('physical', 'auto', { cells_physical_src: 'serial_voltage' })).toBe(
      true
    );
    expect(cellsReadbackOK('physical', 'auto', { cells_physical_src: 'design_mismatch' })).toBe(
      true
    );
    expect(cellsReadbackOK('physical', 'auto', { cells_physical_src: 'manual' })).toBe(false);
    expect(cellsReadbackOK('voltage', 'auto', { cells_report_src: 'single_voltage' })).toBe(true);
    expect(cellsReadbackOK('voltage', 'auto', { cells_report_src: 'vmax' })).toBe(true);
    expect(cellsReadbackOK('voltage', 'auto', { cells_report_src: 'vmin' })).toBe(true);
    expect(cellsReadbackOK('voltage', 'auto', { cells_report_src: 'vnow' })).toBe(true);
    expect(cellsReadbackOK('voltage', 'auto', undefined)).toBe(false);
    // src 缺失、空串、unknown、未知值或串到另一项的来源都不算确认。
    for (const src of [undefined, null, '', 'unknown', 'mystery', 'vmax']) {
      expect(cellsReadbackOK('physical', 'auto', { cells_physical_src: src })).toBe(false);
    }
    for (const src of [undefined, null, '', 'unknown', 'mystery', 'model']) {
      expect(cellsReadbackOK('voltage', 'auto', { cells_report_src: src })).toBe(false);
    }
  });
});

describe('cellsItems 设置项', () => {
  const t = (key, vars) => (vars ? key + ':' + JSON.stringify(vars) : key);
  const cells = { busy: false, message: null, error: false, apply: vi.fn() };
  const doc = {
    device: {
      cells_physical: 2,
      cells_physical_src: 'manual',
      cells_physical_auto: 0,
      cells_report: 1,
      cells_report_src: 'single_voltage',
      cells_report_auto: 1,
    },
  };

  it('依据行与两个下拉按固定顺序输出，自动选项带当前自动识别结果', () => {
    const items = cellsItems(doc, t, cells);
    expect(items.map((item) => item.key)).toEqual([
      'dev_physical_src',
      'dev_voltage_src',
      'cells_physical_sel',
      'cells_voltage_sel',
    ]);
    expect(items[0].value).toBe('cells_src_manual');
    expect(items[1].value).toBe('cells_src_single_voltage');
    const physical = items[2];
    expect(physical.value).toBe('2');
    expect(physical.options.map((option) => option.value)).toEqual(['auto', '1', '2']);
    expect(physical.options[0].label).toBe('cells_opt_auto:{"value":"settings_device_unknown"}');
    expect(items[3].value).toBe('auto');
    expect(items[3].options[0].label).toBe(
      'cells_opt_auto:{"value":"settings_device_voltage_single"}'
    );
  });

  it('下拉回调按项分发到写入 hook', () => {
    const items = cellsItems(doc, t, cells);
    items[2].onChange('auto');
    items[3].onChange('2');
    expect(cells.apply).toHaveBeenNthCalledWith(1, 'physical', 'auto');
    expect(cells.apply).toHaveBeenNthCalledWith(2, 'voltage', '2');
  });

  it('在途与结果回执各渲染一条提示，错误用 alert', () => {
    expect(cellsItems(doc, t, { ...cells, busy: true }).at(-1)).toEqual({
      key: 'cells_status',
      kind: 'notice',
      cls: 'cells-status',
      text: 'cells_busy',
    });
    expect(
      cellsItems(doc, t, { ...cells, message: { key: 'cells_write_fail' }, error: true }).at(-1)
    ).toEqual({
      key: 'cells_status',
      kind: 'notice',
      cls: 'cells-status is-err',
      text: 'cells_write_fail',
      alert: true,
    });
  });

  it('旧 daemon 没有依据字段或 device 块时整段省略', () => {
    expect(cellsItems({ device: { cells_physical: 2 } }, t, cells)).toEqual([]);
    expect(cellsItems({}, t, cells)).toEqual([]);
    expect(cellsItems({ device: null }, t, cells)).toEqual([]);
  });
});
