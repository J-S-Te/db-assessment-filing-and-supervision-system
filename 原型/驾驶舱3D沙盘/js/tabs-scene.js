/* 设计稿页面：实时预警 / 统计分析 两个页签的三维布局演示（演示数据） */

import * as THREE from 'three';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { loadGeo, projectDistricts } from './geo.js';

const ELEVATION = 0.6;
const OVERRIDES = {
  alerts: { '柯城区': 6, '衢江区': 4, '常山县': 3, '龙游县': 2, '开化县': 0, '江山市': 2 },
  stats: {
    filings: { '柯城区': 3, '衢江区': 2, '常山县': 2, '龙游县': 2, '开化县': 2, '江山市': 1 },
    hazards: { '柯城区': 8, '衢江区': 6, '常山县': 4, '龙游县': 2, '开化县': 1, '江山市': 0 },
    alerts: { '柯城区': 6, '衢江区': 4, '常山县': 3, '龙游县': 2, '开化县': 0, '江山市': 2 }
  }
};

function easeInOutCubic(t) { return t < 0.5 ? 4 * t * t * t : 1 - (-2 * t + 2) ** 3 / 2; }

function radialGlow() {
  const c = document.createElement('canvas');
  c.width = c.height = 256;
  const ctx = c.getContext('2d');
  const g = ctx.createRadialGradient(128, 128, 10, 128, 128, 128);
  g.addColorStop(0, 'rgba(53,214,255,.16)');
  g.addColorStop(.5, 'rgba(53,214,255,.05)');
  g.addColorStop(1, 'rgba(53,214,255,0)');
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, 256, 256);
  return new THREE.CanvasTexture(c);
}

function gridTexture(anisotropy) {
  const c = document.createElement('canvas');
  c.width = c.height = 128;
  const ctx = c.getContext('2d');
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, 128, 128);
  ctx.strokeStyle = 'rgba(0,20,45,0.18)';
  ctx.lineWidth = 2;
  for (let i = 0; i <= 128; i += 32) {
    ctx.beginPath(); ctx.moveTo(i, 0); ctx.lineTo(i, 128); ctx.stroke();
    ctx.beginPath(); ctx.moveTo(0, i); ctx.lineTo(128, i); ctx.stroke();
  }
  const tex = new THREE.CanvasTexture(c);
  tex.wrapS = tex.wrapT = THREE.RepeatWrapping;
  tex.repeat.set(0.5, 0.5);
  tex.anisotropy = anisotropy;
  tex.colorSpace = THREE.SRGBColorSpace;
  return tex;
}

function sideMaterial(colorHex, height) {
  return new THREE.ShaderMaterial({
    transparent: true, depthWrite: false,
    uniforms: { uColor: { value: new THREE.Color(colorHex) }, uHeight: { value: height }, uOpacity: { value: 0.85 } },
    vertexShader: `
      varying float vFrac; varying vec3 vNormal; uniform float uHeight;
      void main() {
        vFrac = clamp(position.z / uHeight, 0.0, 1.0);
        vNormal = normalize(normalMatrix * normal);
        gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
      }`,
    fragmentShader: `
      varying float vFrac; varying vec3 vNormal;
      uniform vec3 uColor; uniform float uOpacity;
      void main() {
        vec3 col = mix(uColor * 0.16, uColor, vFrac * 0.8 + 0.08);
        col += uColor * (pow(1.0 - abs(vNormal.z), 2.0) * 0.28 + smoothstep(0.7, 1.0, vFrac) * 0.4);
        gl_FragColor = vec4(col, uOpacity);
      }`,
  });
}

/*
 * 通用沙盘：mode = 'alerts'（块高=活跃预警数+脉冲信标）或 'stats'（每区县三根指标柱）。
 * 数据与几何全部来自演示值与真实衢州边界投影。
 */
function createSandbox({ container, canvas, labelsEl, tipEl, mode, shapes, values }) {
  const renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: true, preserveDrawingBuffer: true });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.setClearColor(0x000000, 0);
  renderer.toneMapping = THREE.ACESFilmicToneMapping;

  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(42, 1, 0.1, 900);
  camera.position.set(220, 40, 300);

  const controls = new OrbitControls(camera, renderer.domElement);
  controls.enableDamping = true;
  controls.dampingFactor = 0.07;
  controls.maxPolarAngle = 1.42;
  controls.minPolarAngle = 0.15;

  scene.add(new THREE.HemisphereLight(0x8ab4ff, 0x0a1630, 0.9));
  const dir = new THREE.DirectionalLight(0xffffff, 0.85);
  dir.position.set(18, 42, 16);
  scene.add(dir);

  /* 地台 */
  const ground = new THREE.Mesh(
    new THREE.CircleGeometry(46, 72).rotateX(-Math.PI / 2),
    new THREE.MeshStandardMaterial({ color: 0x0a1a33, roughness: 0.9, metalness: 0.25 }));
  ground.position.set(220, -0.02, 155);
  scene.add(ground);
  const glow = new THREE.Mesh(
    new THREE.CircleGeometry(44, 64).rotateX(-Math.PI / 2),
    new THREE.MeshBasicMaterial({ map: radialGlow(), transparent: true, depthWrite: false, blending: THREE.AdditiveBlending }));
  glow.position.set(220, 0.01, 155);
  scene.add(glow);
  const gridPts = [];
  for (let v = -44; v <= 44; v += 2) {
    const half = Math.sqrt(44 * 44 - v * v);
    if (half <= 0) continue;
    gridPts.push(220 - half, 0.03, 155 + v, 220 + half, 0.03, 155 + v);
    gridPts.push(220 + v, 0.03, 155 - half, 220 + v, 0.03, 155 + half);
  }
  const gridGeo = new THREE.BufferGeometry();
  gridGeo.setAttribute('position', new THREE.BufferAttribute(new Float32Array(gridPts), 3));
  scene.add(new THREE.LineSegments(gridGeo,
    new THREE.LineBasicMaterial({ color: 0x2a4a74, transparent: true, opacity: 0.3 })));

  const scan = new THREE.Mesh(
    new THREE.RingGeometry(0.97, 1.0, 96).rotateX(-Math.PI / 2),
    new THREE.MeshBasicMaterial({ color: 0x5fd8ff, transparent: true, opacity: 0.35, depthWrite: false, blending: THREE.AdditiveBlending, side: THREE.DoubleSide }));
  scene.add(scan);
  let scanT = 0;

  /* 区县块 / 指标柱 */
  const tex = gridTexture(renderer.capabilities.getMaxAnisotropy());
  const group = new THREE.Group();
  scene.add(group);
  const pickMeshes = [];
  const entries = [];
  const ovSamples = [];
  let maxH = 1;

  for (const shape of shapes) {
    if (mode === 'alerts') {
      const value = values.alerts[shape.name] || 0;
      const h = 0.5 + value * 0.55;
      maxH = Math.max(maxH, h);
      const color = value >= 4 ? 0xd9505e : value >= 2 ? 0xd9a441 : value > 0 ? 0x4f9dd8 : 0x35507a;
      const topMat = new THREE.MeshStandardMaterial({
        color, emissive: color, emissiveIntensity: 0.16, metalness: 0.12, roughness: 0.5, map: tex });
      const sideMat = sideMaterial(color, h);
      const groupXZ = new THREE.Group();
      groupXZ.rotation.x = -Math.PI / 2;
      for (const polygon of shape.polys) {
        const shapeObj = new THREE.Shape(polygon.outer.map(([x, y]) => new THREE.Vector2(x, -y)));
        for (const hole of polygon.holes) shapeObj.holes.push(new THREE.Path(hole.map(([x, y]) => new THREE.Vector2(x, -y))));
        const geo = new THREE.ExtrudeGeometry(shapeObj, { depth: h, bevelEnabled: false, steps: 1 });
        const mesh = new THREE.Mesh(geo, [topMat, sideMat]);
        mesh.userData.district = shape.name;
        groupXZ.add(mesh);
        pickMeshes.push(mesh);
      }
      group.add(groupXZ);
      const [cx, cy] = shape.centroid;
      const center = new THREE.Vector3(cx, h, -cy);
      entries.push({ district: shape.name, value, center, topMat });
      ovSamples.push(new THREE.Vector3(cx, 0, -cy), new THREE.Vector3(cx, h, -cy));

      if (value > 0) { /* 待处理脉冲信标 */
        const beacon = new THREE.Mesh(
          new THREE.RingGeometry(0.5, 0.62, 40).rotateX(-Math.PI / 2),
          new THREE.MeshBasicMaterial({ color: 0xff8a8a, transparent: true, opacity: 0.8, depthWrite: false, blending: THREE.AdditiveBlending, side: THREE.DoubleSide }));
        beacon.position.set(cx, h + 0.15, -cy);
        beacon.userData.pulse = true;
        scene.add(beacon);
        entries[entries.length - 1].beacon = beacon;
      }
    } else {
      /* 统计柱阵：每区县三根圆柱 */
      const spec = [
        { key: 'filings', label: '备案系统', color: 0x58afff },
        { key: 'hazards', label: '未销项隐患', color: 0xe0685a },
        { key: 'alerts', label: '活跃预警', color: 0xd9a441 },
      ];
      const [cx, cy] = shape.centroid;
      let districtMax = 0;
      spec.forEach((s) => { districtMax = Math.max(districtMax, values[s.key][shape.name] || 0); });
      spec.forEach((s, i) => {
        const v = values[s.key][shape.name] || 0;
        const h = 1.2 + v * 1.5;
        maxH = Math.max(maxH, h);
        const bar = new THREE.Mesh(
          new THREE.CylinderGeometry(2.3, 2.3, 1, 28),
          new THREE.MeshStandardMaterial({ color: s.color, emissive: s.color, emissiveIntensity: 0.18, metalness: 0.12, roughness: 0.5 }));
        bar.scale.y = h;
        const ox = (i - 1) * 5.6;
        bar.position.set(cx + ox, h / 2, -cy);
        bar.userData = { district: shape.name, metric: s.label, value: v };
        group.add(bar);
        pickMeshes.push(bar);
        ovSamples.push(new THREE.Vector3(cx + ox, h, -cy));
      });
      entries.push({ district: shape.name, value: districtMax, center: new THREE.Vector3(cx, districtMax + 0.5, -cy) });
    }
  }

  /* 默认视角：极值采样二分拟合，底部预留 90px 说明带 */
  mapCenterFit(camera, controls, ovSamples);

  /* 标签 */
  for (const entry of entries) {
    const el = document.createElement('div');
    el.className = 'td-label';
    el.textContent = entry.district;
    labelsEl.appendChild(el);
    entry.labelEl = el;
  }

  /* 交互 */
  const raycaster = new THREE.Raycaster();
  const pointer = new THREE.Vector2();
  const tip = tipEl;
  renderer.domElement.addEventListener('pointermove', (ev) => {
    const rect = renderer.domElement.getBoundingClientRect();
    pointer.x = ((ev.clientX - rect.left) / rect.width) * 2 - 1;
    pointer.y = -((ev.clientY - rect.top) / rect.height) * 2 + 1;
    raycaster.setFromCamera(pointer, camera);
    const hits = raycaster.intersectObjects(pickMeshes, false);
    if (hits.length) {
      const o = hits[0].object;
      const district = o.userData.district;
      const metric = o.userData.metric;
      const value = mode === 'alerts'
        ? `活跃预警 ${values.alerts[district] || 0} 条 · 待处理 ${values.alerts[district] || 0}`
        : `${metric} ${o.userData.value} 项`;
      tip.hidden = false;
      tip.innerHTML = `<b>${district}</b><span>${value}</span>`;
      tip.style.left = Math.min(ev.clientX - rect.left + 12, rect.width - 190) + 'px';
      tip.style.top = Math.min(ev.clientY - rect.top + 12, rect.height - 70) + 'px';
      renderer.domElement.style.cursor = 'pointer';
    } else {
      tip.hidden = true;
      renderer.domElement.style.cursor = 'grab';
    }
  });
  renderer.domElement.addEventListener('pointerleave', () => { tip.hidden = true; });
  renderer.domElement.addEventListener('click', (ev) => {
    const rect = renderer.domElement.getBoundingClientRect();
    pointer.x = ((ev.clientX - rect.left) / rect.width) * 2 - 1;
    pointer.y = -((ev.clientY - rect.top) / rect.height) * 2 + 1;
    raycaster.setFromCamera(pointer, camera);
    const hits = raycaster.intersectObjects(pickMeshes, false);
    if (hits.length) {
      const o = hits[0].object;
      const district = o.userData.district;
      const metric = o.userData.metric || '活跃预警';
      const count = (o.userData.value !== undefined) ? o.userData.value : (values.alerts[district] || 0);
      tip.hidden = false;
      tip.innerHTML = `<b>${district}</b><span>${metric}：${count} 项 — 点击跳转对应业务列表（设计稿演示）</span>`;
    }
  });

  /* 尺寸与主循环 */
  function resize() {
    const w = container.clientWidth || 1;
    const h = container.clientHeight || 1;
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    renderer.setSize(w, h, false);
  }
  const ro = new ResizeObserver(resize);
  ro.observe(container);
  resize();

  const clock = new THREE.Clock();
  let rafId = 0;
  function frame() {
    rafId = requestAnimationFrame(frame);
    const dt = Math.min(clock.getDelta(), 0.1);
    scanT = (scanT + dt / 7) % 1;
    scan.scale.setScalar(3 + scanT * 40);
    scan.material.opacity = 0.4 * (1 - scanT) ** 1.6;
    const t = clock.elapsedTime;
    for (const entry of entries) {
      if (entry.beacon) {
        const s = 1 + Math.sin(t * 3) * 0.25;
        entry.beacon.scale.setScalar(s);
        entry.beacon.material.opacity = 0.5 + Math.sin(t * 3) * 0.3;
      }
    }
    controls.update();
    updateLabels();
    renderer.render(scene, camera);
  }

  function updateLabels() {
    const w = container.clientWidth, h = container.clientHeight;
    const v = new THREE.Vector3();
    for (const entry of entries) {
      v.copy(entry.center).setY(entry.center.y + 0.8).project(camera);
      if (v.z > 1 || Math.abs(v.x) > 1.2 || Math.abs(v.y) > 1.2) { entry.labelEl.style.opacity = '0'; continue; }
      entry.labelEl.style.opacity = '1';
      entry.labelEl.style.left = ((v.x * 0.5 + 0.5) * w) + 'px';
      entry.labelEl.style.top = ((-v.y * 0.5 + 0.5) * h) + 'px';
    }
  }

  document.addEventListener('visibilitychange', () => {
    if (document.hidden) cancelAnimationFrame(rafId);
    else { clock.getDelta(); frame(); }
  });
  frame();
}

/* 默认视角拟合：极值采样二分搜索（底部预留 90px） */
function mapCenterFit(camera, controls, samples) {
  if (!samples.length) return;
  const cx = samples.reduce((s, p) => s + p.x, 0) / samples.length;
  const cz = samples.reduce((s, p) => s + p.z, 0) / samples.length;
  const cy = Math.max(...samples.map((p) => p.y));
  const center = new THREE.Vector3(cx, 1, cz);
  let radius = 12;
  for (const p of samples) radius = Math.max(radius, Math.hypot(p.x - cx, p.z - cz));
  radius += 2;
  const fits = (D, w, h) => {
    camera.position.set(cx, 1 + D * ELEVATION, cz + D);
    camera.lookAt(center);
    camera.updateMatrixWorld();
    const v = new THREE.Vector3();
    for (const p of samples) {
      v.copy(p).project(camera);
      if (v.z > 1) return false;
      const sx = (v.x * 0.5 + 0.5) * w;
      const sy = (-v.y * 0.5 + 0.5) * h;
      if (sx < 20 || sx > w - 20 || sy < 16 || sy > h - 90) return false;
    }
    return true;
  };
  const w = 640, h = 420;
  let lo = radius / Math.tan(THREE.MathUtils.degToRad(21)) * 0.4;
  let hi = lo * 6;
  for (let i = 0; i < 18; i++) {
    const mid = (lo + hi) / 2;
    if (fits(mid, w, h)) hi = mid; else lo = mid;
  }
  camera.position.set(cx, 1 + hi * ELEVATION, cz + hi);
  controls.target.copy(center);
  controls.minDistance = hi * 0.4;
  controls.maxDistance = hi * 1.5;
}

/* ---------- 页面装配 ---------- */
const ALERT_COUNTS = { '柯城区': 6, '衢江区': 4, '常山县': 3, '龙游县': 2, '开化县': 0, '江山市': 2 };
const STAT_VALUES = {
  filings: { '柯城区': 3, '衢江区': 2, '常山县': 2, '龙游县': 2, '开化县': 2, '江山市': 1 },
  hazards: { '柯城区': 8, '衢江区': 6, '常山县': 4, '龙游县': 2, '开化县': 1, '江山市': 0 },
  alerts: { '柯城区': 6, '衢江区': 4, '常山县': 3, '龙游县': 2, '开化县': 0, '江山市': 2 }
};

const geo = await loadGeo('./assets/districts.geojson');
const geoResult = projectDistricts(geo, 34);
const shapes = Array.isArray(geoResult) ? geoResult : geoResult.districts;

createSandbox({
  container: document.getElementById('alert-stage'),
  canvas: document.getElementById('gl-alerts'),
  labelsEl: document.getElementById('labels-alerts'),
  tipEl: document.getElementById('tip-alerts'),
  mode: 'alerts',
  shapes,
  values: { alerts: ALERT_COUNTS },
});

createSandbox({
  container: document.getElementById('stat-stage'),
  canvas: document.getElementById('gl-stats'),
  labelsEl: document.getElementById('labels-stats'),
  tipEl: document.getElementById('tip-stats'),
  mode: 'stats',
  shapes,
  values: STAT_VALUES,
});
