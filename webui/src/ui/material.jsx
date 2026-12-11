import '@material/web/button/filled-button.js';
import '@material/web/button/filled-tonal-button.js';
import '@material/web/button/outlined-button.js';
import '@material/web/chips/filter-chip.js';
import '@material/web/labs/card/outlined-card.js';
import '@material/web/list/list-item.js';
import './material.css';

const BUTTONS = {
  default: 'md-filled-button',
  secondary: 'md-filled-tonal-button',
  outline: 'md-outlined-button',
};

function Button({ variant = 'default', ...props }) {
  const Element = BUTTONS[variant];
  return <Element type="button" {...props} />;
}

function Card(props) {
  return <md-outlined-card {...props} />;
}

function RowButton(props) {
  return <md-list-item type="button" {...props} />;
}

function FilterChip({ active, exclusive, onClick, children, icon, ...props }) {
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
    >
      {icon && <span slot="icon">{icon}</span>}
    </md-filter-chip>
  );
}

export { Button, Card, FilterChip, RowButton };
