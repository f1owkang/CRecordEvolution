import { useRef, useState } from 'preact/hooks';
import { CMD_JSON, run, runJsonDoc } from '../core.js';

const BIN = '/data/adb/modules/CRecordEvolution/bin/batteryd';
// 子命令与清除目标一一对应：物理电芯用 set/clear physical，电压口径用 voltage/clear voltage。
const SUBCOMMAND = { physical: 'set', voltage: 'voltage' };
const VALUES = ['auto', '1', '2'];
// 自动识别只接受 daemon 实际下发的来源；manual 与 unknown 都不算回读成功。
const AUTO_SOURCES = {
  physical: ['serial_voltage', 'design_mismatch', 'model'],
  voltage: ['vmax', 'vmin', 'vnow', 'single_voltage'],
};

// 命令拼装：只接受固定枚举，任何其它入参返回 null，不拼进 root shell。
function buildCellsCmd(kind, value) {
  const sub = Object.prototype.hasOwnProperty.call(SUBCOMMAND, kind) ? SUBCOMMAND[kind] : null;
  if (!sub || !VALUES.includes(value)) return null;
  if (value === 'auto') return BIN + ' cells clear ' + kind;
  return BIN + ' cells ' + sub + ' ' + value;
}

function field(kind, dev, name) {
  return kind === 'physical' ? dev['cells_physical' + name] : dev['cells_report' + name];
}

// 当前选项：依据为 manual 时取手动值，否则是自动识别。
function cellsSelection(kind, dev) {
  if (!dev || typeof dev !== 'object') return 'auto';
  const value = field(kind, dev, '');
  if (field(kind, dev, '_src') === 'manual' && (value === 1 || value === 2)) return String(value);
  return 'auto';
}

// 回读校验：写入后重新取一份 json，确认依据与取值符合预期。
function cellsReadbackOK(kind, value, dev) {
  if (!dev || typeof dev !== 'object') return false;
  const src = field(kind, dev, '_src');
  if (value === 'auto') {
    const sources = AUTO_SOURCES[kind];
    return Array.isArray(sources) && sources.includes(src);
  }
  return src === 'manual' && Number(field(kind, dev, '')) === Number(value);
}

// 写入 → 回读确认 → 通知页面重取数据。同一时刻只允许一个写入在途，避免连续
// 切换时旧写入覆盖新选择；回执只存 i18n key，切语言后提示立即更新。
function useCellsSetting(onReload) {
  const pending = useRef(false);
  const [state, setState] = useState({ busy: false, message: null, error: false });

  function finish(message, error) {
    pending.current = false;
    setState({ busy: false, message: message, error: error });
    if (typeof onReload === 'function') onReload();
  }

  function apply(kind, value) {
    if (pending.current) return;
    const cmd = buildCellsCmd(kind, value);
    if (!cmd) return;
    pending.current = true;
    setState({ busy: true, message: null, error: false });
    run(cmd, { sideEffect: true }).then(function (result) {
      if (result && result.unconfirmed) {
        finish({ key: 'cells_unconfirmed' }, true);
        return;
      }
      const errno = Number(result && result.errno);
      if (!isFinite(errno) || errno !== 0) {
        finish({ key: 'cells_write_fail' }, true);
        return;
      }
      runJsonDoc(CMD_JSON, { channel: 'string' }).then(function (parsed) {
        if (parsed.error) {
          finish({ key: 'cells_readback_fail' }, true);
          return;
        }
        const ok = cellsReadbackOK(kind, value, parsed.doc && parsed.doc.device);
        finish({ key: ok ? 'cells_saved' : 'cells_mismatch' }, !ok);
      });
    });
  }

  return { busy: state.busy, message: state.message, error: state.error, apply: apply };
}

export { buildCellsCmd, cellsSelection, cellsReadbackOK, useCellsSetting };
