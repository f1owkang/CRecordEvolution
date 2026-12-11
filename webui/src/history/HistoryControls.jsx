import { useState } from 'preact/hooks';
import { Icon, Seg, useTr } from '../ui/index.js';

const RANGE_DAYS = [7, 30, 90];
const RECORD_FILTERS = [
  ['all', 'hist_filter_all'],
  ['charge', 'hist_filter_charge'],
  ['discharge', 'hist_filter_discharge'],
];

// 紧凑下拉：按钮显示当前值，点开是同一列的选项列表。
// 不用 md-outlined-select：它在 ~90px 宽度下会把「30 天」拆成两行。
function CompactSelect({ id, label, value, options, onChange }) {
  const [open, setOpen] = useState(false);
  const current = options.find((option) => option.value === value) || options[0];
  return (
    <div class="cselect">
      <button
        id={id}
        type="button"
        class="cselect-btn"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={label}
        onClick={() => setOpen((value) => !value)}
      >
        <span class="cselect-value">{current.short || current.label}</span>
        <Icon name="expand-more" />
      </button>
      {open && (
        <>
          <div class="cselect-scrim" onClick={() => setOpen(false)} />
          <ul class="cselect-menu" role="listbox" aria-label={label}>
            {options.map((option) => (
              <li key={option.value}>
                <button
                  type="button"
                  role="option"
                  aria-selected={option.value === value}
                  onClick={() => {
                    onChange(option.value);
                    setOpen(false);
                  }}
                >
                  {option.label}
                </button>
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

// 历史页工具条：一行里放「记录/趋势」切换 + 时间范围 + 记录类型。
// 窄屏（<360px）退回两行，避免三个控件互相挤压。
function HistoryControls({ mode, days, filter, onMode, onDays, onFilter }) {
  const { t } = useTr();
  // 按钮里用紧凑写法（30d / 30天），菜单仍用完整标签；否则英文「30 d」在窄按钮里会被截断。
  const rangeOptions = RANGE_DAYS.map((dayCount) => {
    const label = t('hist_range_' + dayCount);
    return { value: String(dayCount), label, short: label.replace(/\s+/g, '') };
  });
  const typeOptions = RECORD_FILTERS.map(([value, labelKey]) => ({
    value,
    label: t(labelKey),
  }));
  return (
    <div class="hist-toolbar" data-mode={mode}>
      <Seg
        id="hist_mode_seg"
        label={t('page_history')}
        value={mode}
        options={[
          { value: 'records', label: t('hist_mode_records') },
          { value: 'trends', label: t('hist_mode_trends') },
        ]}
        onChange={onMode}
      />
      <CompactSelect
        id="hist_days_select"
        label={t('hist_range_label')}
        value={String(days)}
        options={rangeOptions}
        onChange={(value) => onDays(Number(value))}
      />
      {mode === 'records' && (
        <CompactSelect
          id="hist_filter_select"
          label={t('hist_record_type_label')}
          value={filter}
          options={typeOptions}
          onChange={onFilter}
        />
      )}
    </div>
  );
}

export { HistoryControls };
