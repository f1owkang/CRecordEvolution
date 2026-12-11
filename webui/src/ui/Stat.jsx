import { Card } from './material.jsx';

// 历史页摘要：一张 KPI 条，三列「标签在上、数值在下」，与概览指标格同一解剖。
// 单位统一写在标签里（如「总充入（mAh）」），数值列只放纯数字，窄屏不会断行。
export function HistStat({ value, label }) {
  return (
    <div class="hist-stat">
      <div class="l">{label}</div>
      <div class="n">{value}</div>
    </div>
  );
}

export function HistStrip({ label, children }) {
  return (
    <Card class="hist-strip" role="group" aria-label={label}>
      {children}
    </Card>
  );
}
