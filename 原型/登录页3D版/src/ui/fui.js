import * as THREE from 'three';

/**
 * FUI 文字叠层
 *
 * 三维面板负责线条、雷达、条形这些「图形」，
 * 中文读数交给 DOM，用投影定位到 3D 面板上——保证任何缩放下都清晰。
 */

export function createFuiOverlay(layerEl, camera, canvas, fui, opts = {}) {
  const isNarrow = opts.isNarrow || (() => false);
  const getSafeBottom = opts.getSafeBottom || (() => canvas.clientHeight);

  const root = document.createElement('div');
  root.className = 'fui-layer';
  layerEl.appendChild(root);

  const items = [];
  const v = new THREE.Vector3();

  fui.resolveAnchors().forEach((a) => {
    const el = document.createElement('div');
    el.className = `fui-text fui-text--${a.kind}`;
    el.textContent = a.text;
    if (a.offsetY) el.style.marginTop = `${a.offsetY}px`;
    root.appendChild(el);
    items.push({ el, anchor: a, visible: true });
  });

  function update() {
    const w = canvas.clientWidth;
    const h = canvas.clientHeight;
    const narrow = isNarrow();
    const safeBottom = getSafeBottom();

    items.forEach((item) => {
      if (narrow) {
        // 窄屏没有空间展示全息仪表，直接隐藏
        if (item.visible) {
          item.el.style.display = 'none';
          item.visible = false;
        }
        return;
      }
      if (!item.visible) {
        item.el.style.display = '';
        item.visible = true;
      }

      v.copy(item.anchor.world).project(camera);
      const behind = v.z > 1;
      const x = (v.x * 0.5 + 0.5) * w;
      const y = (-v.y * 0.5 + 0.5) * h;
      const inView = x > -120 && x < w + 120 && y > -60 && y < h + 60 && y < safeBottom - 4;

      item.el.style.opacity = behind || !inView ? '0' : '1';
      const originX = item.anchor.align === 'left' ? '0%' : item.anchor.align === 'right' ? '-100%' : '-50%';
      item.el.style.transform = `translate(${originX}, -50%) translate(${x}px, ${y}px)`;
    });
  }

  return {
    root,
    update,
    dispose() {
      root.remove();
    },
  };
}
