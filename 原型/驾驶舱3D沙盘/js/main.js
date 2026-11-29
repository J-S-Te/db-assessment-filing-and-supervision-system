/* 入口：装配数据、场景与 UI */

import { loadGeo, projectDistricts } from './geo.js';
import { DISTRICTS } from './data.js';
import { initUI, renderMapStats, renderDetail, setHeadScope } from './ui.js';
import { createScene } from './scene.js';

async function boot() {
  initUI();

  const geo = await loadGeo('./assets/districts.geojson');
  const geoResult = projectDistricts(geo, 34);
  const shapes = geoResult.districts;
  const dataMap = Object.fromEntries(DISTRICTS.map((d) => [d.name, d]));

  const api = createScene({
    container: document.getElementById('map-wrap'),
    canvas: document.getElementById('gl'),
    labelsEl: document.getElementById('labels'),
    tooltipEl: document.getElementById('tooltip'),
    hintEl: document.getElementById('rotate-hint'),
    scaleEl: document.getElementById('scale-bar'),
    northEl: document.getElementById('north-arrow'),
    metersPerUnit: geoResult.metersPerUnit,
    shapes,
    data: dataMap,
    onSelect: (name) => {
      renderMapStats(name);
      renderDetail(name);
      setHeadScope(name);
    }
  });
  window.__scene = api;

  /* 键盘 */
  window.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && api.selected) api.reset();
  });

  /* 就绪 */
  const bootEl = document.getElementById('boot');
  bootEl.classList.add('done');
  setTimeout(() => bootEl.remove(), 600);
}

boot().catch((err) => {
  console.error(err);
  const bootEl = document.getElementById('boot');
  if (bootEl) {
    bootEl.classList.add('error');
    bootEl.textContent = '初始化失败：' + (err && err.message ? err.message : err);
  }
});
