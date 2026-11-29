import * as THREE from 'three';

/**
 * 场景 HUD：把 3D 锚点投影到屏幕坐标，再用 HTML 绘制标签。
 * 用 HTML 而不是 Sprite 文字，是为了让中文在任何分辨率下都保持清晰。
 */

const ANCHORS = [
  { id: 'session', text: 'SESSION · HttpOnly', short: 'SESSION', pos: [1.95, 1.35, 1.35] },
  { id: 'base', text: 'SUPERVISION HUB', short: 'HUB', pos: [-2.15, 1.05, 1.6], warn: true },
];

export function createHud(layerEl, camera, canvas, getSafeBottom, isNarrow) {
  const items = ANCHORS.map((a) => {
    const el = document.createElement('div');
    el.className = `hud-tag${a.warn ? ' hud-tag--warn' : ''}`;
    el.textContent = a.text;
    layerEl.appendChild(el);
    return {
      el,
      full: a.text,
      short: a.short || a.text,
      world: new THREE.Vector3(a.pos[0], a.pos[1], a.pos[2]),
      visible: true,
    };
  });

  const v = new THREE.Vector3();

  return {
    update() {
      const w = canvas.clientWidth;
      const h = canvas.clientHeight;
      // 登录卡覆盖的区域不再显示标签，避免文字被卡片压住
      const safeBottom = getSafeBottom ? getSafeBottom() : h;
      for (const item of items) {
        v.copy(item.world).project(camera);
        const behind = v.z > 1;
        if (behind) {
          item.el.style.opacity = '0';
          continue;
        }
        let x = (v.x * 0.5 + 0.5) * w;
        const y = (-v.y * 0.5 + 0.5) * h;
        const narrow = isNarrow && isNarrow();
        // 窄屏时场景被压缩，标签往中间收一点，避免贴边被切
        if (narrow) {
          x = w * 0.5 + (x - w * 0.5) * 0.5;
          x = Math.min(Math.max(x, 14), w - 14);
          item.el.textContent = item.short;
        } else {
          item.el.textContent = item.full;
        }
        const inView =
          x > -60 && x < w + 60 && y > -40 && y < h + 40 && y < safeBottom - 6;
        item.el.style.opacity = inView ? '1' : '0';
        item.el.style.transform = `translate(${x}px, ${y}px)`;
      }
    },
    dispose() {
      items.forEach((i) => i.el.remove());
    },
  };
}
