import { useState } from 'preact/hooks';
import { normalizeAccentColor } from '../appearance.js';
import { Icon } from './components.jsx';
import { Button, TextField } from './material.jsx';
import { useStyle, useTr } from './context.js';
import { useSettings } from './settingsModel.js';
import { HyperSelect, HyperSwitch } from './hyperControls.jsx';

function CustomAccent({ item }) {
  const [draft, setDraft] = useState(null);
  const [invalid, setInvalid] = useState(false);
  function parse(value) {
    const text = value.trim();
    return normalizeAccentColor(text.startsWith('#') ? text : '#' + text);
  }
  function reset() {
    setDraft(null);
    setInvalid(false);
  }
  const field = {
    id: 'accent-hex',
    spellcheck: 'false',
    autocomplete: 'off',
    autocapitalize: 'off',
    enterkeyhint: 'done',
    'aria-label': item.hexLabel,
    value: draft ?? item.color.toUpperCase(),
    onInput(event) {
      const value = event.currentTarget.value;
      setDraft(value);
      setInvalid(false);
      const parsed = parse(value);
      if (parsed) item.onColorChange(parsed);
    },
    onBlur(event) {
      const parsed = parse(event.currentTarget.value);
      setInvalid(!parsed);
      if (parsed) {
        item.onColorChange(parsed);
        setDraft(null);
      }
    },
    onKeyDown(event) {
      if (event.key === 'Enter') event.currentTarget.blur();
      if (event.key === 'Escape') reset();
    },
  };
  return (
    <div class="accent-custom">
      <input
        type="color"
        id="accent-color"
        value={item.color}
        aria-label={item.colorLabel}
        onInput={(event) => {
          item.onColorChange(event.currentTarget.value);
          reset();
        }}
      />
      <TextField {...field} error={invalid} errorText={item.hexError} />
    </div>
  );
}

function SelectSetting({ item }) {
  return (
    <md-outlined-select
      id={item.id}
      label={item.title}
      supportingText={item.desc}
      error={!!item.error}
      errorText={item.errorText}
      value={item.value}
      onChange={(event) => item.onChange(event.currentTarget.value)}
    >
      {item.options.map((option) => (
        <md-select-option
          key={option.value}
          data-value={option.value}
          value={option.value}
          selected={option.value === item.value}
        >
          <span slot="headline">{option.label}</span>
        </md-select-option>
      ))}
    </md-outlined-select>
  );
}

function Actions({ item }) {
  const exporting = item.key === 'export';
  return (
    <div class={exporting ? 'export-box' : 'diag-box'}>
      <div class={exporting ? 'export-actions' : 'settings-action'}>
        {item.actions.map(({ id, label, ...action }) => (
          <Button key={id} id={id} {...action}>
            {label}
          </Button>
        ))}
      </div>
      {item.hint && <div class="export-hint">{item.hint}</div>}
      {item.status && (
        <div
          id={item.key === 'diag' ? 'diag-status' : undefined}
          class={(exporting ? 'export-msg' : 'diag-msg') + (item.status.error ? ' is-err' : '')}
          role={item.status.error ? 'alert' : 'status'}
        >
          {item.status.text}
        </div>
      )}
      {item.text && (
        <TextField
          id="diag-text"
          type="textarea"
          rows={5}
          readOnly
          aria-label={item.title}
          value={item.text}
        />
      )}
      {item.rails?.length > 0 && (
        <table class="power-rails" aria-live="polite">
          <caption class="sr-only">{item.title}</caption>
          <thead>
            <tr>
              {item.columns.map((label) => (
                <th key={label} scope="col">
                  {label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {item.rails.map((row, i) => (
              <tr key={(row.rail || row.label) + i}>
                <th scope="row">
                  {row.label}
                  {row.rail && <span>{row.rail}</span>}
                </th>
                <td>{row.energy}</td>
                <td>{row.duration}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

// 品牌、说明之外不再重复版本/通道小字（下方「版本」行已经给出）。
function AboutHero({ tagline }) {
  return (
    <div class="about-hero">
      <span class="about-mark" aria-hidden="true" />
      <div class="about-name">ChargingRecord Evolution</div>
      <div class="about-tagline">{tagline}</div>
    </div>
  );
}

function Divider({ inset }) {
  const style = useStyle();
  if (style === 'hyperos') {
    return <hr class={'hx-divider' + (inset ? ' hx-divider--inset' : '')} />;
  }
  return inset ? <md-divider inset /> : <md-divider />;
}

function SettingsItem({ item }) {
  const style = useStyle();
  if (item.kind === 'hero') return <AboutHero tagline={item.tagline} />;
  if (item.kind === 'notice') {
    return (
      <p class={item.cls || 'set-notice'} role={item.alert ? 'alert' : 'status'}>
        {item.text}
      </p>
    );
  }
  if (item.kind === 'row') {
    if (style === 'hyperos') {
      return (
        <div class="hx-list-item md-setting-row">
          <span class="hx-list-label">{item.label}</span>
          <span
            class="hx-list-value md-setting-value"
            data-field={item.field}
            role={item.live ? 'status' : undefined}
          >
            {item.value}
          </span>
        </div>
      );
    }
    return (
      <md-list-item>
        <span slot="headline">{item.label}</span>
        <span
          slot="end"
          class="md-setting-value"
          data-field={item.field}
          role={item.live ? 'status' : undefined}
        >
          {item.value}
        </span>
      </md-list-item>
    );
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
  if (item.kind === 'action') {
    return (
      <div class="set-action-item">
        <div class="set-title">{item.title}</div>
        {item.desc && <div class="set-desc">{item.desc}</div>}
        <Actions item={item} />
      </div>
    );
  }
  if (item.kind === 'switch') {
    if (style === 'hyperos') {
      return (
        <label class="hx-list-item hx-switch-row md-setting-switch" for={item.id}>
          <span class="hx-list-label">{item.title}</span>
          {item.desc && (
            <span class="hx-list-desc" id={item.id + '-desc'}>
              {item.desc}
            </span>
          )}
          <HyperSwitch item={item} />
        </label>
      );
    }
    return (
      <md-list-item class="md-setting-switch">
        <label slot="headline" for={item.id}>
          {item.title}
        </label>
        <span slot="supporting-text">{item.desc}</span>
        <md-switch
          slot="end"
          id={item.id}
          aria-label={item.title}
          selected={item.value}
          showOnlySelectedIcon
          onChange={(event) => item.onChange(event.currentTarget.selected)}
        />
      </md-list-item>
    );
  }
  // 带辅助说明的下拉框与下一项多留一档间距，说明文字不会被读成下一个字段的标题。
  if (style === 'hyperos') {
    return (
      <div class={'hx-setting-field' + (item.desc ? ' has-supporting' : '')}>
        <HyperSelect item={item} />
        {item.kind === 'accent' && item.value === 'custom' && (
          <div class="hx-accent-inline">
            <CustomAccent item={item} />
          </div>
        )}
      </div>
    );
  }
  return (
    <div class={'md-setting-field' + (item.desc ? ' has-supporting' : '')}>
      <SelectSetting item={item} />
      {item.kind === 'accent' && item.value === 'custom' && <CustomAccent item={item} />}
    </div>
  );
}

function SettingsSection({ section }) {
  const style = useStyle();
  const { key, title, items, collapsible } = section;
  const [expanded, setExpanded] = useState(false);
  const content = items.map((item) => <SettingsItem key={item.key} item={item} />);
  const contentId = `settings-content-${key}`;
  const titleId = `settings-title-${key}`;
  const rows = content.flatMap((item, i) =>
    i ? [<Divider key={`divider-${i}`} inset />, item] : [item]
  );
  if (collapsible) {
    if (style === 'hyperos') {
      return (
        <section class="settings-section" data-section={key} aria-labelledby={titleId}>
          <details class="hx-card settings-details" data-section={key}>
            <summary class="hx-row hx-expander settings-expander">
              <h2 id={titleId} class="settings-expander-title">
                {title}
              </h2>
              <span class="hx-expander-icon">
                <Icon name="expand-more" />
              </span>
            </summary>
            <div id={contentId}>
              <Divider />
              {rows}
            </div>
          </details>
        </section>
      );
    }
    return (
      <section class="settings-section" data-section={key} aria-labelledby={titleId}>
        {/* 标题树：折叠分组必须有真实的 h2，而且不能是屏外文本——读屏按标题跳转会
             落到不可见的位置。标题元素就放在列表项的 headline 槽里，视觉呈现仍是
             原生列表项（h2 只做排版重置，见 app.css 的 .settings-expander-title）。 */}
        <md-outlined-card class="settings-details" data-section={key}>
          <md-list-item
            class="settings-expander"
            type="button"
            aria-expanded={expanded}
            aria-controls={contentId}
            onClick={() => setExpanded(!expanded)}
          >
            <h2 id={titleId} slot="headline" class="settings-expander-title">
              {title}
            </h2>
            <span slot="end">
              <Icon name={expanded ? 'expand-less' : 'expand-more'} />
            </span>
          </md-list-item>
          <div id={contentId} hidden={!expanded}>
            <md-divider />
            {rows}
          </div>
        </md-outlined-card>
      </section>
    );
  }
  if (style === 'hyperos') {
    return (
      <section class="settings-section" data-section={key} aria-labelledby={titleId}>
        <h2 class="settings-title" id={titleId}>
          {title}
        </h2>
        <div class="hx-card">{rows}</div>
      </section>
    );
  }
  return (
    <section class="settings-section" data-section={key} aria-labelledby={titleId}>
      <h2 class="settings-title" id={titleId}>
        {title}
      </h2>
      <md-outlined-card>{key === 'appearance' ? content : rows}</md-outlined-card>
    </section>
  );
}

function Settings(props) {
  const { t, lang } = useTr();
  const { sections } = useSettings(props, t, lang);
  return (
    <section
      class={'page' + (props.active ? ' is-active' : '')}
      id="page_settings"
      role="tabpanel"
      aria-labelledby="nav_settings"
      inert={!props.active}
    >
      {sections.map((section) => (
        <SettingsSection key={section.key} section={section} />
      ))}
    </section>
  );
}

export { Settings };
