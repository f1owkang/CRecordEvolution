import { useEffect, useRef, useState } from 'preact/hooks';
import { Icon, Seg, useStyle, useTr } from '../ui/index.js';

const RANGE_DAYS = [7, 30, 90];
const RECORD_FILTERS = [
  ['all', 'hist_filter_all'],
  ['charge', 'hist_filter_charge'],
  ['discharge', 'hist_filter_discharge'],
];

// 紧凑下拉：按钮显示当前值，点开是同一列的选项列表。
// 不用 md-outlined-select：它在 ~90px 宽度下会把「30 天」拆成两行。
// 读屏与键盘：按钮带 accessible name（「时间范围，30 天」），菜单是真正的 listbox，
// 打开后焦点落到当前项，↑↓/Home/End 移动、Enter/Space 选择、Esc 关闭并交还焦点。
function CompactSelect({ id, label, value, options, onChange }) {
  const { t } = useTr();
  const material = useStyle() === 'md3';
  const [open, setOpen] = useState(false);
  const buttonRef = useRef(null);
  const menuRef = useRef(null);
  const current = options.find((option) => option.value === value) || options[0];
  const currentIndex = Math.max(
    0,
    options.findIndex((option) => option.value === value)
  );

  function close(restoreFocus) {
    setOpen(false);
    if (restoreFocus) buttonRef.current?.focus();
  }

  // 打开时把焦点交给当前项；关闭时（含点遮罩）把焦点还给按钮。
  useEffect(() => {
    if (!open) return;
    const items = menuRef.current?.querySelectorAll('[role="option"]');
    items?.[currentIndex]?.focus();
  }, [open]);

  function onMenuKeyDown(event) {
    const items = Array.from(menuRef.current?.querySelectorAll('[role="option"]') || []);
    const at = items.indexOf(document.activeElement);
    let next;
    if (event.key === 'ArrowDown') next = Math.min(items.length - 1, at + 1);
    else if (event.key === 'ArrowUp') next = Math.max(0, at - 1);
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = items.length - 1;
    else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      close(true);
      return;
    } else return;
    event.preventDefault();
    items[next]?.focus();
  }

  function onButtonKeyDown(event) {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      setOpen(true);
    }
  }

  return (
    <div
      class="cselect"
      onFocusOut={(event) => {
        if (open && !event.currentTarget.contains(event.relatedTarget)) close(false);
      }}
      onKeyDown={(event) => {
        if (event.key !== 'Escape' || !open) return;
        event.preventDefault();
        close(true);
      }}
    >
      <button
        ref={buttonRef}
        id={id}
        type="button"
        class="cselect-btn"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={t('select_current', { label, value: current.label })}
        onClick={() => setOpen((wasOpen) => !wasOpen)}
        onKeyDown={onButtonKeyDown}
      >
        {material && <md-ripple aria-hidden="true" />}
        <span class="cselect-value" aria-hidden="true">
          {current.short || current.label}
        </span>
        <Icon name="expand-more" />
      </button>
      {open && (
        <>
          <div
            class="cselect-scrim"
            onPointerDown={(event) => event.preventDefault()}
            onClick={() => close(true)}
          />
          <ul
            ref={menuRef}
            class="cselect-menu"
            role="listbox"
            aria-label={label}
            onKeyDown={onMenuKeyDown}
          >
            {options.map((option) => (
              <li key={option.value} role="presentation">
                <button
                  type="button"
                  role="option"
                  aria-selected={option.value === value}
                  tabIndex={-1}
                  onClick={() => {
                    onChange(option.value);
                    close(true);
                  }}
                >
                  {material && <md-ripple aria-hidden="true" />}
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
      <div class="hist-filters">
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
    </div>
  );
}

export { HistoryControls };
