import { useStyle } from './context.js';

const BUTTONS = {
  default: 'md-filled-button',
  secondary: 'md-filled-tonal-button',
  outline: 'md-outlined-button',
};
const BUTTON_KIND = {
  default: 'filled',
  secondary: 'tonal',
  outline: 'outlined',
};

function joinClass() {
  return Array.prototype.slice.call(arguments).filter(Boolean).join(' ');
}

// 两种界面风格共用同一组控件接口：MD3 渲染 Material Web 自定义元素，
// HyperOS 渲染轻量原生控件（button / input / div），调用方页面代码保持不变。
function Button({ variant = 'default', class: cls, ...props }) {
  const style = useStyle();
  if (style === 'hyperos') {
    const kind = BUTTON_KIND[variant] || 'filled';
    return <button type="button" {...props} class={joinClass('hx-btn', 'hx-btn--' + kind, cls)} />;
  }
  const Element = BUTTONS[variant];
  return <Element type="button" {...props} class={cls} />;
}

function Card({ class: cls, ...props }) {
  const style = useStyle();
  if (style === 'hyperos') return <div {...props} class={joinClass('hx-card', cls)} />;
  return <md-outlined-card {...props} class={cls} />;
}

function RowButton({ class: cls, ...props }) {
  const style = useStyle();
  if (style === 'hyperos') {
    return <button type="button" {...props} class={joinClass('hx-row', cls)} />;
  }
  return <md-list-item type="button" {...props} class={cls} />;
}

function FilterChip({ active, exclusive, onClick, children, icon, class: cls, ...props }) {
  const style = useStyle();
  if (style === 'hyperos') {
    return (
      <button
        type="button"
        {...props}
        class={joinClass('hx-chip', cls, active && 'is-active')}
        aria-pressed={active ? 'true' : 'false'}
        onClick={onClick}
      >
        {icon}
        {children}
      </button>
    );
  }
  return (
    <md-filter-chip
      label={children}
      selected={active}
      onClick={(event) => {
        // Material filter chips toggle freely. Single-choice app filters retain their selection.
        if (exclusive && active) event.preventDefault();
        onClick();
      }}
      {...props}
      class={cls}
    >
      {icon && <span slot="icon">{icon}</span>}
    </md-filter-chip>
  );
}

function Progress({ class: cls, value, ...props }) {
  const style = useStyle();
  if (style === 'hyperos') {
    return (
      <progress
        {...props}
        class={joinClass('hx-progress', cls)}
        max={1}
        value={Number.isFinite(value) ? value : undefined}
      />
    );
  }
  return <md-linear-progress {...props} class={cls} value={value} />;
}

function IconButton({ class: cls, children, ...props }) {
  const style = useStyle();
  if (style === 'hyperos') {
    const { autoFocus, ...rest } = props;
    return (
      <button
        type="button"
        {...rest}
        autofocus={autoFocus ? true : undefined}
        class={joinClass('hx-icon-btn', cls)}
      >
        {children}
      </button>
    );
  }
  return (
    <md-icon-button {...props} class={cls}>
      {children}
    </md-icon-button>
  );
}

function TextField({
  class: cls,
  type = 'text',
  rows,
  readOnly,
  value,
  error,
  errorText,
  onInput,
  onBlur,
  onKeyDown,
  ...props
}) {
  const style = useStyle();
  if (style === 'hyperos') {
    const isArea = type === 'textarea';
    const shared = {
      ...props,
      class: joinClass(
        'hx-field',
        isArea ? 'hx-textarea' : 'hx-input',
        cls,
        error && 'hx-field--error'
      ),
      'aria-invalid': error ? 'true' : undefined,
      onInput,
      onBlur,
      onKeyDown,
    };
    return (
      <>
        {isArea ? (
          <textarea {...shared} rows={rows} readOnly={readOnly}>
            {value}
          </textarea>
        ) : (
          <input type="text" {...shared} value={value} />
        )}
        {error && errorText ? (
          <div class="hx-field-error" role="alert">
            {errorText}
          </div>
        ) : null}
      </>
    );
  }
  return (
    <md-outlined-text-field
      {...props}
      class={cls}
      type={type}
      rows={rows}
      readOnly={readOnly}
      value={value}
      error={error}
      errorText={errorText}
      onInput={onInput}
      onBlur={onBlur}
      onKeyDown={onKeyDown}
    />
  );
}

export { Button, Card, FilterChip, RowButton, Progress, IconButton, TextField };
