import { useRef, useState } from 'preact/hooks';
import { useTr } from './context.js';
import { normalizeAccentColor } from '../appearance.js';
import { Seg, SetGroup, SetStack, SetRow } from './components.jsx';
import {
  CHANNEL_KEY,
  CMD_DIAG,
  CMD_EXPORT_CSV,
  CMD_EXPORT_DB,
  CMD_EXPORT_JSON,
  copyText,
  fmtFix,
  fmtInt,
  run,
  runJsonDoc,
} from '../core.js';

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
const BAR_OPTIONS = [
  { value: 'floating', key: 'bar_floating' },
  { value: 'classic', key: 'bar_classic' },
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

// 导出卡片：CSV / JSON / SQLite 快照三个固定命令（不拼用户输入）。
function exportItem(t, exp, onExport) {
  const buttons = [
    { id: 'export-csv', cmd: CMD_EXPORT_CSV, label: t('export_csv') },
    { id: 'export-json', cmd: CMD_EXPORT_JSON, label: t('export_json') },
    { id: 'export-db', cmd: CMD_EXPORT_DB, label: t('export_db') },
  ];
  const control = (
    <div class="export-box">
      <div class="export-actions">
        {buttons.map(function (b) {
          return (
            <button
              key={b.id}
              id={b.id}
              type="button"
              disabled={exp.busy}
              onClick={() => onExport(b.cmd)}
            >
              {b.label}
            </button>
          );
        })}
      </div>
      <div class="export-hint">{t('export_hint')}</div>
      {exp.busy ? (
        <div class="export-msg">{t('export_busy')}</div>
      ) : exp.text ? (
        <div class="export-msg">{exp.text}</div>
      ) : exp.message ? (
        <div
          class={'export-msg' + (exp.error ? ' is-err' : '')}
          role={exp.error ? 'alert' : 'status'}
        >
          {t(exp.message.key, exp.message.vars)}
        </div>
      ) : null}
    </div>
  );
  return {
    key: 'export',
    kind: 'stack',
    title: t('settings_export'),
    desc: t('settings_export_desc'),
    control,
  };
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

// 诊断复制：按钮 + 结果提示；剪贴板失败时回退成可选中的只读文本框（长按复制）。
function diagItem(t, diag, onCopy) {
  const control = (
    <div class="diag-box">
      <button id="diag" type="button" disabled={diag.busy} onClick={onCopy}>
        {diag.busy ? t('diag_busy') : t('diag_copy')}
      </button>
      {diag.message ? (
        <div id="diag-status" class={'diag-msg' + (diag.error ? ' is-err' : '')} role="status">
          {t(diag.message.key, diag.message.vars)}
        </div>
      ) : null}
      {diag.text ? <textarea id="diag-text" class="diag-text" readOnly value={diag.text} /> : null}
    </div>
  );
  return {
    key: 'diag',
    kind: 'stack',
    title: t('settings_diag'),
    desc: t('settings_diag_desc'),
    control,
  };
}

function PowerObservation({ t }) {
  const pending = useRef(false);
  const [state, setState] = useState({ busy: false, rails: null });
  function sample() {
    if (pending.current) return;
    pending.current = true;
    setState({ busy: true, rails: null });
    runJsonDoc(
      '/data/adb/modules/CRecordEvolution/bin/batteryd power',
      { rails: 'array' },
      { singleDispatch: true }
    ).then(({ doc }) => {
      pending.current = false;
      setState({
        busy: false,
        rails: (doc?.rails ?? []).filter(
          (row) =>
            typeof row?.rail === 'string' &&
            Number.isSafeInteger(row.energy_uj) &&
            row.energy_uj >= 0 &&
            Number.isSafeInteger(row.duration_ms) &&
            row.duration_ms > 0
        ),
      });
    });
  }
  return (
    <div class="diag-box">
      <button type="button" id="sample-power" disabled={state.busy} onClick={sample}>
        {t(state.busy ? 'power_busy' : 'power_sample')}
      </button>
      {state.rails?.length ? (
        <dl class="power-rails" aria-live="polite">
          {state.rails.map((row, i) => (
            <div key={row.rail + i}>
              <dt>{row.subsystem ? `${row.subsystem} · ${row.rail}` : row.rail}</dt>
              <dd>
                {fmtFix(row.energy_uj / 1000, 3)} mJ · {fmtFix(row.duration_ms / 1000, 2)} s
              </dd>
            </div>
          ))}
        </dl>
      ) : state.rails ? (
        <div class="diag-msg" role="status">
          {t('power_unavailable')}
        </div>
      ) : null}
    </div>
  );
}

function CustomAccent({ t, color, onColorChange }) {
  const [draft, setDraft] = useState(null);
  const [invalid, setInvalid] = useState(false);
  function parse(value) {
    const text = value.trim();
    return normalizeAccentColor(text.startsWith('#') ? text : '#' + text);
  }
  function commit(value) {
    const parsed = parse(value);
    setInvalid(!parsed);
    if (parsed) {
      onColorChange(parsed);
      setDraft(null);
    }
  }
  return (
    <div class="accent-custom">
      <input
        type="color"
        id="accent-color"
        value={color}
        aria-label={t('accent_custom_color')}
        onInput={(event) => {
          onColorChange(event.currentTarget.value);
          setDraft(null);
          setInvalid(false);
        }}
      />
      <input
        type="text"
        id="accent-hex"
        spellcheck={false}
        autocomplete="off"
        autocapitalize="off"
        enterkeyhint="done"
        aria-label={t('accent_hex')}
        aria-invalid={invalid}
        aria-describedby={invalid ? 'accent-hex-error' : undefined}
        value={draft ?? color.toUpperCase()}
        onInput={(event) => {
          const value = event.currentTarget.value;
          setDraft(value);
          setInvalid(false);
          const parsed = parse(value);
          if (parsed) onColorChange(parsed);
        }}
        onBlur={(event) => commit(event.currentTarget.value)}
        onKeyDown={(event) => {
          if (event.key === 'Enter') event.currentTarget.blur();
          if (event.key === 'Escape') {
            setDraft(null);
            setInvalid(false);
          }
        }}
      />
      {invalid && (
        <small id="accent-hex-error" role="status">
          {t('accent_hex_error')}
        </small>
      )}
    </div>
  );
}

function AccentPicker({ t, accent, onModeChange, onColorChange }) {
  return (
    <div class="accent-picker">
      <Seg
        id="accent_seg"
        label={t('settings_accent')}
        value={accent.mode}
        options={trOptions(ACCENT_OPTIONS, t)}
        onChange={onModeChange}
      />
      {accent.mode === 'custom' && (
        <CustomAccent t={t} color={accent.color} onColorChange={onColorChange} />
      )}
    </div>
  );
}

// 动态取色仅在宿主注入 Material You 调色板时可选。
function themeOptions(dynamicColor) {
  return dynamicColor ? THEME_OPTIONS.concat([THEME_DYNAMIC_OPTION]) : THEME_OPTIONS;
}

function appearanceItems(props, t, lang) {
  const rows = [
    {
      id: 'theme_seg',
      label: t('settings_theme'),
      options: themeOptions(props.dynamicColor),
      value: props.themeMode,
      onChange: props.onThemeChange,
    },
    {
      id: 'amoled_seg',
      label: t('settings_amoled'),
      desc: t('settings_amoled_desc'),
      options: AMOLED_OPTIONS,
      value: props.amoled ? 'on' : 'off',
      onChange: function (next) {
        props.onAmoledChange(next === 'on');
      },
    },
    {
      id: 'accent_seg',
      label: t('settings_accent'),
      control: (
        <AccentPicker
          t={t}
          accent={props.accent}
          onModeChange={props.onAccentModeChange}
          onColorChange={props.onAccentColorChange}
        />
      ),
    },
    {
      id: 'font_seg',
      label: t('settings_font'),
      desc: t('settings_font_desc'),
      options: FONT_OPTIONS,
      value: props.fontMode,
      onChange: props.onFontChange,
    },
    {
      id: 'lang_seg',
      label: t('settings_language'),
      desc: t('settings_language_desc'),
      options: LANG_OPTIONS,
      value: lang,
      onChange: props.onLangChange,
    },
    {
      id: 'bar_mode_seg',
      label: t('settings_bar_mode'),
      options: BAR_OPTIONS,
      value: props.barMode,
      onChange: props.onBarChange,
    },
  ];
  return rows.map(function (row) {
    return {
      key: row.id,
      kind: 'stack',
      title: row.label,
      inline: row.id !== 'theme_seg' && !row.control,
      desc: row.desc,
      control: row.control || (
        <Seg
          id={row.id}
          label={row.label}
          value={row.value}
          options={trOptions(row.options, t)}
          onChange={row.onChange}
        />
      ),
    };
  });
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
      value: fmtInt(doc.samples_n),
      field: 'samples',
    },
    {
      key: 'sessions',
      kind: 'row',
      label: t('settings_sessions'),
      // sessions 数组只是最近 10 条，数量必须用后端 sessions_n；旧 daemon 没有
      // 该字段时才回退数组长度。
      value: fmtInt(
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

// 关于页品牌卡：图标 + 名称 + 一句话说明 + 通道/版本胶囊。
function AboutHero(props) {
  return (
    <div class="about-hero">
      <span class="about-mark" aria-hidden="true" />
      <div class="about-name">ChargingRecord Evolution</div>
      <div class="about-tagline">{props.tagline}</div>
      <div class="about-chips">
        {props.chips.map(function (chip) {
          return (
            <span key={chip.label} class={'about-chip' + (chip.accent ? ' is-accent' : '')}>
              {chip.label}
            </span>
          );
        })}
      </div>
    </div>
  );
}

// 子项：stack = 标题/说明 + 控件，row = 左标签 + 右值，hero = 关于页品牌卡。
function SettingsItem({ item }) {
  if (item.kind === 'hero') {
    return <AboutHero tagline={item.tagline} chips={item.chips} />;
  }
  if (item.kind === 'row') {
    return <SetRow label={item.label} value={item.value} field={item.field} cls={item.cls} />;
  }
  if (item.kind === 'features') {
    return (
      <div class="set-features" data-field={item.field}>
        <div class="set-title">{item.label}</div>
        {item.value.length ? (
          <ul class="set-feature-list">
            {item.value.map((label) => (
              <li key={label}>{label}</li>
            ))}
          </ul>
        ) : (
          <div class="set-desc">{item.empty}</div>
        )}
      </div>
    );
  }
  return (
    <SetStack title={item.title} desc={item.desc} control={item.control} inline={item.inline} />
  );
}

// 设置页分区：标题 + 卡片；卡片子项间的 Divider 由 SetGroup 统一插入。
function SettingsSection({ section }) {
  const { key, title, items, collapsible } = section;
  const content = items.map((item) => <SettingsItem key={item.key} item={item} />);
  if (collapsible) {
    return (
      <details class="set-group settings-details" data-section={key}>
        <summary class="settings-summary">{title}</summary>
        <SetGroup>{content}</SetGroup>
      </details>
    );
  }
  return (
    <div class="settings-section" data-section={key}>
      <div class="settings-title">{title}</div>
      <SetGroup>{content}</SetGroup>
    </div>
  );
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

// 「刷新」段：页内手动刷新按钮（设置页顶栏不显示刷新按钮）。
function refreshSection(props, doc, t) {
  const items = [
    {
      key: 'refresh_now',
      kind: 'stack',
      title: t('settings_manual_refresh'),
      desc: t('settings_refresh_desc'),
      control: (
        <button id="refresh" type="button" disabled={props.busy} onClick={props.onRefresh}>
          {props.busy ? t('refreshing') : t('refresh_now')}
        </button>
      ),
    },
  ];
  // 待重启提示始终可见，避免被折叠的数据区隐藏。
  if (doc.daemon?.stale) {
    items.push({
      key: 'daemon',
      kind: 'row',
      label: t('settings_daemon'),
      value: t('settings_daemon_stale'),
      field: 'daemon',
    });
  }
  return { key: 'refresh', title: t('settings_refresh'), items };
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

// 外观与刷新直接可用，设备自检和软件数据按需展开，关于常驻。
function Settings(props) {
  const { t, lang } = useTr();
  const doc = props.doc || {};
  const channelKey = CHANNEL_KEY[doc.channel];
  const channel = channelKey ? t(channelKey) : doc.channel || '—';
  const { diag, copyDiag } = useDiagCopy();
  const { exp, triggerExport } = useExport();
  const dataRows = dataItems(doc, channel, t);
  dataRows.push(exportItem(t, exp, triggerExport));
  dataRows.push(diagItem(t, diag, copyDiag), {
    key: 'power',
    kind: 'stack',
    title: t('power_title'),
    desc: t('power_desc'),
    control: <PowerObservation t={t} />,
  });
  const deviceRows = deviceItems(doc, t);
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
  return (
    <section
      class={'page' + (props.active ? ' is-active' : '')}
      id="page_settings"
      role="tabpanel"
      aria-labelledby="nav_settings"
      inert={!props.active}
    >
      {sections.map(function (section) {
        return <SettingsSection key={section.key} section={section} />;
      })}
    </section>
  );
}
export { Settings, diagOutcome, deviceItems, exportOutcome };
