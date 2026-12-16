export async function loadStyle(name) {
  if (name === 'md3') return import('./materialRuntime.js');
  // 避免 Vite 将 HyperOS 样式合入默认主题的首屏 CSS。
  const { default: css } = await import('./hyperos.css?inline');
  if (document.getElementById('cre-hyperos-style')) return;
  const style = document.createElement('style');
  style.id = 'cre-hyperos-style';
  style.textContent = css;
  document.head.appendChild(style);
}
