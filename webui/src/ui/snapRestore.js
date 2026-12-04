// 底栏拖动和弹簧共用一次 snap 暂停，交接时不触发浏览器的原生吸附。
function createSnapRestore(app) {
  let previous;

  function suspend() {
    if (previous !== undefined) return;
    previous = app.style.scrollSnapType;
    app.style.scrollSnapType = 'none';
  }

  function restore() {
    if (previous === undefined) return;
    app.style.scrollSnapType = previous;
    previous = undefined;
  }

  return { suspend, restore };
}

export { createSnapRestore };
