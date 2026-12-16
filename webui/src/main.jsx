import { storedStyle } from './stylePref.js';
import { loadStyle } from './ui/styleResources.js';

async function prepareStyle(name) {
  try {
    await loadStyle(name);
    return name;
  } catch {
    const fallback = name === 'hyperos' ? 'md3' : 'hyperos';
    await loadStyle(fallback);
    return fallback;
  }
}

const preferred = storedStyle();
Promise.all([import('./app.jsx'), prepareStyle(preferred)]).then(([app, style]) => {
  app.start(style, style !== preferred);
});
