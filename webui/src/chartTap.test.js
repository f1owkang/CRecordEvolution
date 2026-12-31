import { describe, expect, it } from 'vitest';
import { chartKeyCommand } from './chartTap.js';

describe('chartKeyCommand 图表键盘导航', () => {
  it('方向键与 Home/End 在有效范围内移动', () => {
    expect(chartKeyCommand('ArrowLeft', 2, 4)).toEqual({ type: 'move', index: 1 });
    expect(chartKeyCommand('ArrowRight', 2, 4)).toEqual({ type: 'move', index: 3 });
    expect(chartKeyCommand('ArrowLeft', 0, 4)).toEqual({ type: 'move', index: 0 });
    expect(chartKeyCommand('ArrowRight', 3, 4)).toEqual({ type: 'move', index: 3 });
    expect(chartKeyCommand('Home', 2, 4)).toEqual({ type: 'move', index: 0 });
    expect(chartKeyCommand('End', 0, 4)).toEqual({ type: 'move', index: 3 });
  });

  it('未选中时从末点开始逐点查看', () => {
    expect(chartKeyCommand('ArrowLeft', null, 4)).toEqual({ type: 'move', index: 2 });
    expect(chartKeyCommand('ArrowRight', undefined, 4)).toEqual({ type: 'move', index: 3 });
  });

  it('Escape 始终交给图表消费，选中与未选中都不关闭宿主 dialog', () => {
    expect(chartKeyCommand('Escape', 2, 4)).toEqual({ type: 'clear' });
    expect(chartKeyCommand('Escape', null, 4)).toEqual({ type: 'clear' });
  });

  it('未知按键与空图表不产生动作', () => {
    expect(chartKeyCommand('Enter', 2, 4)).toBeNull();
    expect(chartKeyCommand('ArrowLeft', 2, 0)).toBeNull();
    expect(chartKeyCommand('End', null, null)).toBeNull();
  });
});
