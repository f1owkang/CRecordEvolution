import { useRef, useState } from 'preact/hooks';
import {
  CHANNEL_KEY,
  CMD_DIAG,
  CMD_EXPORT_CSV,
  CMD_EXPORT_DB,
  CMD_EXPORT_JSON,
  copyText,
  fmtFix,
  fmtGroup,
  fmtInt,
  run,
  runJsonDoc,
} from '../core.js';
import { cellsSelection, useCellsSetting } from './cellsSetting.js';

const THEME_OPTIONS = [
  { value: 'auto', key: 'theme_auto' },
  { value: 'light', key: 'theme_light' },
  { value: 'dark', key: 'theme_dark' },
];
const THEME_DYNAMIC_OPTION = { value: 'my', key: 'theme_my' };
const AMOLED_OPTIONS = [
  { value: 'off', key: 'amoled_off' },
  { value: 'on', key: 'amoled_on' },
];
const ACCENT_OPTIONS = [
  { value: 'default', key: 'accent_default' },
  { value: 'blue', key: 'accent_blue' },
  { value: 'purple', key: 'accent_purple' },
  { value: 'custom', key: 'accent_custom' },
];
const FONT_OPTIONS = [
  { value: 'default', key: 'font_default' },
  { value: 'system', key: 'font_system' },
];
const LANG_OPTIONS = [
  { value: 'zh', key: 'lang_zh' },
  { value: 'en', key: 'lang_en' },
];
const STYLE_OPTIONS = [
  { value: 'md3', key: 'style_md3' },
  { value: 'hyperos', key: 'style_hyperos' },
];
const CELLS_OPTIONS = [
  { value: 'auto', key: 'cells_opt_auto' },
  { value: '1', key: 'cells_opt_single' },
  { value: '2', key: 'cells_opt_dual' },
];
const VOLTAGE_OPTIONS = [
  { value: 'auto', key: 'cells_opt_auto' },
  { value: '1', key: 'cells_opt_voltage_single' },
  { value: '2', key: 'cells_opt_voltage_series' },
];
const STORAGE_PATH = '/data/adb/modules/CRecordEvolution/data';
// 电流单位缩写是固定符号；auto 表示没有 ×1/×1000 的量纲初判或刻度非整幂次。
const CALIB_UNIT_LABEL = { ua: 'µA', ma: 'mA' };

// Seg 的 options 只存 i18n key，渲染时再翻译，避免在模块级捕获 t。
function trOptions(options, t) {
  return options.map(function (option) {
    return { value: option.value, label: t(option.key) };
  });
}

// 电流刻度单位：ua/ma 是量纲符号，auto（或缺失）回落到“量纲未知”文案。
function calibUnitLabel(t, unit) {
  return CALIB_UNIT_LABEL[unit] || t('calib_unit_auto');
}

// 校准诊断行：Go 侧未下发 calib 时整段省略。
function calibItems(doc, t) {
  const calib = doc.calib;
  if (!calib || typeof calib !== 'object') return [];
  const unit = calibUnitLabel(t, calib.current_unit);
  // 刻度数值（×1000 还是 ×1）有值时一并展示
  const scaling =
    calib.current_scale == null
      ? t('calib_auto', { unit })
      : t('calib_calibrated', { scale: calib.current_scale, unit });
  return [
    {
      key: 'current_node',
      kind: 'row',
      label: t('settings_current_node'),
      value: calib.current_node || '—',
      field: 'current_node',
      cls: 'set-value--path',
    },
    {
      key: 'current_calib',
      kind: 'row',
      label: t('settings_current_calib'),
      value: scaling,
      field: 'current_calib',
    },
  ];
}

// 设备自检行：Go 侧 device 块缺失（旧 daemon）时整段省略。单位/设计容量来源
// 只做展示映射，判定与取值全部由后端完成。
const DEVICE_COUNTER_LABEL = { uah: 'µAh', mah: 'mAh' };
const DEVICE_DESIGN_KEYS = {
  sysfs: 'settings_device_design_sysfs',
  dtb: 'settings_device_design_dtb',
  manual: 'settings_device_design_manual',
  missing: 'settings_device_design_missing',
};

function deviceItems(doc, t) {
  const dev = doc && doc.device;
  if (!dev || typeof dev !== 'object') return [];
  const rows = [];
  if (dev.supply) {
    rows.push({
      key: 'dev_supply',
      kind: 'row',
      label: t('settings_device_supply'),
      value: dev.supply,
      field: 'dev_supply',
      cls: 'set-value--path',
    });
  }
  rows.push(
    {
      key: 'dev_cells',
      kind: 'row',
      label: t('settings_device_cells'),
      value: dev.cells_physical > 0 ? fmtInt(dev.cells_physical) : t('settings_device_unknown'),
      field: 'dev_cells',
    },
    {
      key: 'dev_voltage',
      kind: 'row',
      label: t('settings_device_voltage'),
      value:
        dev.cells_report === 1
          ? t('settings_device_voltage_single')
          : dev.cells_report === 2
            ? t('settings_device_voltage_series')
            : t('settings_device_unknown'),
      field: 'dev_voltage',
    }
  );
  const unit = calibUnitLabel(t, dev.current_unit);
  const scale = dev.current_scale != null ? ' ×' + dev.current_scale : '';
  rows.push({
    key: 'dev_current',
    kind: 'row',
    label: t('settings_device_current'),
    value: unit + scale,
    field: 'dev_current',
  });
  rows.push({
    key: 'dev_counter',
    kind: 'row',
    label: t('settings_device_counter'),
    value: DEVICE_COUNTER_LABEL[dev.counter_unit] || t('settings_device_unknown'),
    field: 'dev_counter',
  });
  const designKey = DEVICE_DESIGN_KEYS[dev.design_source] || DEVICE_DESIGN_KEYS.missing;
  rows.push({
    key: 'dev_design',
    kind: 'row',
    label: t('settings_device_design'),
    value: t(designKey) + (dev.design_mismatch ? ' · ' + t('settings_device_mismatch') : ''),
    field: 'dev_design',
  });
  rows.push({
    key: 'dev_cal',
    kind: 'row',
    label: t('settings_device_calibrated'),
    value: dev.calibrated
      ? t('settings_device_calibrated_yes')
      : t('settings_device_calibrated_no'),
    field: 'dev_cal',
  });
  if (Array.isArray(dev.features)) {
    const supported = dev.features
      .filter(function (feature) {
        return feature && feature.ok;
      })
      .map(function (feature) {
        return t('device_feat_' + feature.key);
      });
    rows.push({
      key: 'dev_feat',
      kind: 'features',
      label: t('settings_device_features'),
      value: supported,
      empty: t('settings_device_none'),
      field: 'dev_feat',
    });
  }
  return rows;
}

// 依据行与手动设置入口：旧 daemon 不下发 *_src 字段时整段省略（命令也不存在）。
function cellsValueText(kind, value, t) {
  if (kind === 'physical') {
    if (value === 1) return t('cells_opt_single');
    if (value === 2) return t('cells_opt_dual');
    return t('settings_device_unknown');
  }
  if (value === 1) return t('settings_device_voltage_single');
  if (value === 2) return t('settings_device_voltage_series');
  return t('settings_device_unknown');
}

function cellsOptions(kind, dev, t) {
  const auto = kind === 'physical' ? dev.cells_physical_auto : dev.cells_report_auto;
  const base = kind === 'physical' ? CELLS_OPTIONS : VOLTAGE_OPTIONS;
  return base.map(function (option) {
    return {
      value: option.value,
      label:
        option.value === 'auto'
          ? t('cells_opt_auto', { value: cellsValueText(kind, auto, t) })
          : t(option.key),
    };
  });
}

function cellsItems(doc, t, cells) {
  const dev = doc && doc.device;
  if (!dev || typeof dev !== 'object') return [];
  if (!dev.cells_physical_src && !dev.cells_report_src) return [];
  const items = [];
  if (dev.cells_physical_src) {
    items.push({
      key: 'dev_physical_src',
      kind: 'row',
      label: t('settings_device_physical_src'),
      value: t('cells_src_' + dev.cells_physical_src),
      field: 'dev_physical_src',
    });
  }
  if (dev.cells_report_src) {
    items.push({
      key: 'dev_voltage_src',
      kind: 'row',
      label: t('settings_device_voltage_src'),
      value: t('cells_src_' + dev.cells_report_src),
      field: 'dev_voltage_src',
    });
  }
  items.push({
    key: 'cells_physical_sel',
    id: 'cells_physical_sel',
    kind: 'choice',
    title: t('settings_cells_physical'),
    desc: t('settings_cells_physical_desc'),
    options: cellsOptions('physical', dev, t),
    value: cellsSelection('physical', dev),
    onChange: function (value) {
      cells.apply('physical', value);
    },
  });
  items.push({
    key: 'cells_voltage_sel',
    id: 'cells_voltage_sel',
    kind: 'choice',
    title: t('settings_cells_voltage'),
    desc: t('settings_cells_voltage_desc'),
    options: cellsOptions('voltage', dev, t),
    value: cellsSelection('voltage', dev),
    onChange: function (value) {
      cells.apply('voltage', value);
    },
  });
  if (cells.busy) {
    items.push({ key: 'cells_status', kind: 'notice', cls: 'cells-status', text: t('cells_busy') });
  } else if (cells.message) {
    items.push({
      key: 'cells_status',
      kind: 'notice',
      cls: cells.error ? 'cells-status is-err' : 'cells-status',
      text: t(cells.message.key),
      alert: cells.error,
    });
  }
  return items;
}

// 导出结果：成功时展示后端返回的「导出完成：路径」原文，失败只保留错误 key，
// 切语言后错误提示立即更新；导出文件固定在模块 data/ 目录（后端生成路径）。
function exportOutcome(result) {
  const out = String((result && result.stdout) || '').trim();
  if (result?.unconfirmed || (Number(result?.errno) === 0 && !out)) {
    return { busy: false, message: { key: 'export_unconfirmed' }, text: '', error: false };
  }
  if (!result || Number(result.errno) !== 0) {
    return { busy: false, message: { key: 'export_fail' }, text: '', error: true };
  }
  return { busy: false, message: null, text: out, error: false };
}

// 导出按钮共用一条互斥状态：同一时刻只允许一个导出在途，避免重复写文件。
function useExport() {
  const [exp, setExp] = useState({ busy: false, message: null, text: '', error: false });
  const inFlight = useRef(false);
  function triggerExport(cmd) {
    if (inFlight.current) return;
    inFlight.current = true;
    setExp({ busy: true, message: null, text: '', error: false });
    run(cmd, { sideEffect: true }).then(function (r) {
      inFlight.current = false;
      setExp(exportOutcome(r));
    });
  }
  return { exp, triggerExport };
}

// 诊断复制的结果提示只存 i18n key（渲染时再翻译），切语言后提示立即更新；
// 已翻译字符串存进 state 会在切换语言后停留在旧语言。
function diagOutcome(result, copied) {
  const out = String((result && result.stdout) || '').trim();
  if (!result || Number(result.errno) !== 0 || !out) {
    return { busy: false, message: { key: 'diag_error' }, text: '', error: true };
  }
  if (copied) return { busy: false, message: { key: 'diag_copied' }, text: '', error: false };
  return { busy: false, message: { key: 'diag_copy_fail' }, text: out, error: true };
}

// 复制诊断：Go 侧生成脱敏短文本 → 剪贴板；失败时把文本放进只读 textarea 兜底。
// 提示状态只存 {key}，翻译发生在渲染时（切语言立即生效）。
function useDiagCopy() {
  const [diag, setDiag] = useState({ busy: false, message: null, text: '', error: false });
  function copyDiag() {
    if (diag.busy) return;
    setDiag({ busy: true, message: null, text: '', error: false });
    run(CMD_DIAG).then(function (r) {
      const out = String((r && r.stdout) || '').trim();
      if (!r || Number(r.errno) !== 0 || !out) {
        setDiag(diagOutcome(r, false));
        return;
      }
      copyText(out).then(function (ok) {
        setDiag(diagOutcome(r, ok));
      });
    });
  }
  return { diag, copyDiag };
}

// 电源轨测量结果：传输/解析/超时错误与「设备没有可用轨」分开保存，
// 前者给统一错误回执，后者才显示设备不支持的空态。
function powerOutcome(parsed) {
  if (!parsed || parsed.error) return { busy: false, rails: null, error: true };
  return {
    busy: false,
    rails: (parsed.doc?.rails ?? []).filter(
      (row) =>
        typeof row?.rail === 'string' &&
        Number.isSafeInteger(row.energy_uj) &&
        row.energy_uj >= 0 &&
        Number.isSafeInteger(row.duration_ms) &&
        row.duration_ms > 0
    ),
    error: false,
  };
}

function usePowerObservation() {
  const pending = useRef(false);
  const [state, setState] = useState({ busy: false, rails: null, error: false });
  function sample() {
    if (pending.current) return;
    pending.current = true;
    setState({ busy: true, rails: null, error: false });
    runJsonDoc(
      '/data/adb/modules/CRecordEvolution/bin/batteryd power',
      { rails: 'array' },
      { singleDispatch: true }
    ).then((parsed) => {
      pending.current = false;
      setState(powerOutcome(parsed));
    });
  }
  return { ...state, sample };
}

function message(text, error = false) {
  return { text, error };
}

function exportItem(t, state, onExport) {
  const options = [
    ['export-csv', CMD_EXPORT_CSV, 'export_csv', 'outline'],
    ['export-json', CMD_EXPORT_JSON, 'export_json', 'outline'],
    ['export-db', CMD_EXPORT_DB, 'export_db', 'secondary'],
  ];
  return {
    key: 'export',
    kind: 'action',
    title: t('settings_export'),
    desc: t('settings_export_desc'),
    hint: t('export_hint'),
    actions: options.map(([id, command, key, variant]) => ({
      id,
      label: t(key),
      variant,
      disabled: state.busy,
      onClick: () => onExport(command),
    })),
    status: state.busy
      ? message(t('export_busy'))
      : state.text
        ? message(state.text)
        : state.message
          ? message(t(state.message.key, state.message.vars), state.error)
          : null,
  };
}

function diagItem(t, state, onCopy) {
  return {
    key: 'diag',
    kind: 'action',
    title: t('settings_diag'),
    desc: t('settings_diag_desc'),
    actions: [
      {
        id: 'diag',
        label: t(state.busy ? 'diag_busy' : 'diag_copy'),
        disabled: state.busy,
        onClick: onCopy,
      },
    ],
    status: state.message ? message(t(state.message.key, state.message.vars), state.error) : null,
    text: state.text,
  };
}

function powerItem(t, power) {
  return {
    key: 'power',
    kind: 'action',
    title: t('power_title'),
    desc: t('power_desc'),
    actions: [
      {
        id: 'sample-power',
        label: t(power.busy ? 'power_busy' : 'power_sample'),
        disabled: power.busy,
        onClick: power.sample,
      },
    ],
    status: power.error
      ? message(t('power_error'), true)
      : power.rails?.length === 0
        ? message(t('power_unavailable'))
        : null,
    columns: [t('power_rail'), t('power_energy'), t('power_duration')],
    rails: power.rails?.map((row) => ({
      label: row.subsystem || row.rail,
      rail: row.subsystem && row.subsystem !== row.rail ? row.rail : null,
      energy: t('power_rail_value', { n: fmtFix(row.energy_uj / 1000, 3) }),
      duration: t('power_rail_value', { n: fmtFix(row.duration_ms / 1000, 2) }),
    })),
  };
}

function appearanceItems(props, t, lang) {
  function choice(id, key, options, value, onChange, desc) {
    return {
      key: id,
      id,
      kind: 'choice',
      title: t(key),
      options: trOptions(options, t),
      value,
      onChange,
      desc,
    };
  }
  return [
    choice(
      'theme_seg',
      'settings_theme',
      props.dynamicColor ? [...THEME_OPTIONS, THEME_DYNAMIC_OPTION] : THEME_OPTIONS,
      props.themeMode,
      props.onThemeChange
    ),
    {
      key: 'amoled_seg',
      id: 'amoled_seg',
      kind: 'switch',
      title: t('settings_amoled'),
      desc: t('settings_amoled_desc'),
      value: props.amoled,
      onChange: props.onAmoledChange,
      options: trOptions(AMOLED_OPTIONS, t),
    },
    choice(
      'style_seg',
      'settings_style',
      STYLE_OPTIONS,
      props.style,
      props.onStyleChange,
      props.styleError ? t('settings_style_error') : t('settings_style_desc')
    ),
    {
      ...choice(
        'accent_seg',
        'settings_accent',
        ACCENT_OPTIONS,
        props.accent.mode,
        props.onAccentModeChange
      ),
      kind: 'accent',
      color: props.accent.color,
      onColorChange: props.onAccentColorChange,
      colorLabel: t('accent_custom_color'),
      hexLabel: t('accent_hex'),
      hexError: t('accent_hex_error'),
    },
    choice(
      'font_seg',
      'settings_font',
      FONT_OPTIONS,
      props.fontMode,
      props.onFontChange,
      t('settings_font_desc')
    ),
    Object.assign(
      choice(
        'lang_seg',
        'settings_language',
        LANG_OPTIONS,
        lang,
        props.onLangChange,
        t('settings_language_desc')
      ),
      // data/lang 写失败时语言已切换、模块描述没跟上：就地提示，不留静默失败。
      props.langError ? { error: true, errorText: t('settings_lang_write_fail') } : {}
    ),
    // 主题/强调色/字体等偏好写不进 localStorage（隐私模式、配额）时给一次回执。
    ...(props.prefError
      ? [{ key: 'pref_notice', kind: 'notice', text: t('settings_pref_write_fail') }]
      : []),
  ];
}

function refreshSection(props, doc, t) {
  const items = [
    {
      key: 'refresh_now',
      kind: 'action',
      title: t('settings_manual_refresh'),
      desc: t('settings_refresh_desc'),
      actions: [
        {
          id: 'refresh',
          label: t(props.busy ? 'refreshing' : 'refresh_now'),
          disabled: props.busy,
          onClick: props.onRefresh,
        },
      ],
      // 刷新结果（成功/失败/未确认）在按钮下方播报；按钮标签只负责在途状态。
      status: props.refresh
        ? { text: t(props.refresh.key), error: !!props.refresh.error }
        : undefined,
    },
  ];
  if (doc.daemon?.stale) {
    items.push({
      key: 'daemon',
      kind: 'row',
      label: t('settings_daemon'),
      value: t('settings_daemon_stale'),
      field: 'daemon',
      live: true,
    });
  }
  return { key: 'refresh', title: t('settings_refresh'), items };
}

// 数据分区：字段名与 data-field 一一对应，只有路径类行带额外 class。
function dataItems(doc, channel, t) {
  const rows = [
    { key: 'channel', kind: 'row', label: t('settings_channel'), value: channel, field: 'channel' },
    {
      key: 'updated',
      kind: 'row',
      label: t('settings_updated'),
      value: doc.updated || '—',
      field: 'updated',
    },
  ];
  rows.push(
    {
      key: 'samples',
      kind: 'row',
      label: t('settings_samples'),
      value: fmtGroup(doc.samples_n),
      field: 'samples',
    },
    {
      key: 'sessions',
      kind: 'row',
      label: t('settings_sessions'),
      // sessions 数组只是最近 10 条，数量必须用后端 sessions_n；旧 daemon 没有
      // 该字段时才回退数组长度。
      value: fmtGroup(
        doc.sessions_n != null
          ? doc.sessions_n
          : Array.isArray(doc.sessions)
            ? doc.sessions.length
            : null
      ),
      field: 'sessions',
    }
  );
  rows.push(
    {
      key: 'retention',
      kind: 'row',
      label: t('settings_retention'),
      value: t('settings_retention_value'),
    },
    {
      key: 'storage',
      kind: 'row',
      label: t('settings_storage'),
      value: STORAGE_PATH,
      cls: 'set-value--path',
    }
  );
  return rows.concat(calibItems(doc, t));
}

// 「关于」段：品牌卡（通道 + 版本胶囊）+ 版本 / WebUI / 网络 / 许可 / 第三方信息行。
function aboutSection(doc, channel, t) {
  const version = doc.version || '';
  const chips = [{ label: channel, accent: true }];
  if (version) chips.push({ label: 'v' + version });
  return {
    key: 'about',
    title: t('settings_about'),
    items: [
      { key: 'about_hero', kind: 'hero', tagline: t('settings_about_desc'), chips: chips },
      {
        key: 'version',
        kind: 'row',
        label: t('about_version'),
        value: version || '—',
        field: 'version',
      },
      { key: 'webui', kind: 'row', label: t('settings_webui'), value: t('settings_webui_value') },
      { key: 'network', kind: 'row', label: t('about_network'), value: t('about_network_value') },
      { key: 'license', kind: 'row', label: t('about_license'), value: t('about_license_value') },
      {
        key: 'third_party',
        kind: 'row',
        label: t('about_third_party'),
        value: t('about_third_party_value'),
      },
    ],
  };
}

function useSettings(props, t, lang) {
  const doc = props.doc || {};
  const channelKey = CHANNEL_KEY[doc.channel];
  const channel = channelKey ? t(channelKey) : doc.channel || '—';
  const { diag, copyDiag } = useDiagCopy();
  const { exp, triggerExport } = useExport();
  const power = usePowerObservation();
  const cells = useCellsSetting(props.onReload);
  const dataRows = dataItems(doc, channel, t);
  dataRows.push(
    exportItem(t, exp, triggerExport),
    diagItem(t, diag, copyDiag),
    powerItem(t, power)
  );
  const deviceRows = deviceItems(doc, t).concat(cellsItems(doc, t, cells));
  const sections = [
    { key: 'appearance', title: t('settings_appearance'), items: appearanceItems(props, t, lang) },
    refreshSection(props, doc, t),
    { key: 'data', title: t('settings_data'), items: dataRows, collapsible: true },
    aboutSection(doc, channel, t),
  ];
  if (deviceRows.length) {
    sections.splice(2, 0, {
      key: 'device',
      title: t('settings_device'),
      items: deviceRows,
      collapsible: true,
    });
  }
  return { sections };
}

export {
  useSettings,
  appearanceItems,
  cellsItems,
  diagOutcome,
  deviceItems,
  exportOutcome,
  powerItem,
  powerOutcome,
};
