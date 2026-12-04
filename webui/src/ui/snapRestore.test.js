import { describe, expect, it } from 'vitest';
import { createSnapRestore } from './snapRestore.js';

describe('createSnapRestore', () => {
  it('从拖动交接到弹簧时保持 snap 暂停，停稳后恢复', () => {
    const app = { style: { scrollSnapType: '' } };
    const snap = createSnapRestore(app);
    snap.suspend();
    expect(app.style.scrollSnapType).toBe('none');
    snap.suspend();
    expect(app.style.scrollSnapType).toBe('none');
    snap.restore();
    expect(app.style.scrollSnapType).toBe('');
  });

  it('只点不拖或重复恢复时保留原有内联值', () => {
    const app = { style: { scrollSnapType: 'x mandatory' } };
    const snap = createSnapRestore(app);
    snap.restore();
    expect(app.style.scrollSnapType).toBe('x mandatory');
    snap.suspend();
    expect(app.style.scrollSnapType).toBe('none');
    snap.restore();
    snap.restore();
    expect(app.style.scrollSnapType).toBe('x mandatory');
  });
});
