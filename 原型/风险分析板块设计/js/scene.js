/* Three.js 场景：衢州六区县三维风险沙盘（沿用驾驶舱3D沙盘的实现） */

import * as THREE from 'three';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { RoomEnvironment } from 'three/addons/environments/RoomEnvironment.js';

const LEVEL_COLORS = {
  high: { top: 0xd9505e, side: 0x7e2f3a },
  mid: { top: 0xd9a441, side: 0x7e5f26 },
  low: { top: 0x4f9dd8, side: 0x2a5a7e },
  none: { top: 0x35507a, side: 0x1f344f }
};

const SELECT_GROW = { dist: 0.34, height: 0.19 };
const MAP_RADIUS = 24; // 地图与地台的有效可视半径

/* 依据画布尺寸计算“地图刚好完整可见”的相机距离，缩放上下限都由此推导 */
function fitDistance(camera, container) {
  const w = container.clientWidth || 1;
  const h = container.clientHeight || 1;
  camera.aspect = w / h;
  const vFov = THREE.MathUtils.degToRad(camera.fov);
  const distV = MAP_RADIUS / Math.tan(vFov / 2);
  const distH = MAP_RADIUS / (Math.tan(vFov / 2) * camera.aspect);
  return Math.max(distV, distH);
}

function easeInOutCubic(t) {
  return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
}

/* 顶面细网格纹理：白色基底让材质色相保留，格线轻微压暗 */
function gridTexture(renderer) {
  const c = document.createElement('canvas');
  c.width = c.height = 128;
  const ctx = c.getContext('2d');
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, 128, 128);
  ctx.strokeStyle = 'rgba(0,20,45,0.20)';
  ctx.lineWidth = 2;
  for (let i = 0; i <= 128; i += 32) {
    ctx.beginPath(); ctx.moveTo(i, 0); ctx.lineTo(i, 128); ctx.stroke();
    ctx.beginPath(); ctx.moveTo(0, i); ctx.lineTo(128, i); ctx.stroke();
  }
  ctx.strokeStyle = 'rgba(0,20,45,0.32)';
  ctx.lineWidth = 3;
  ctx.strokeRect(0, 0, 128, 128);
  const tex = new THREE.CanvasTexture(c);
  tex.wrapS = tex.wrapT = THREE.RepeatWrapping;
  tex.repeat.set(0.5, 0.5); // 一格约 2 个世界单位
  tex.anisotropy = renderer.capabilities.getMaxAnisotropy();
  tex.colorSpace = THREE.SRGBColorSpace;
  return tex;
}

/* 侧壁渐变发光：底部压暗、顶部提亮，加轻微菲涅尔边缘光 */
function makeSideMaterial(colorHex, height) {
  const c = new THREE.Color(colorHex);
  return new THREE.ShaderMaterial({
    transparent: true,
    depthWrite: false,
    uniforms: {
      uColor: { value: c },
      uHeight: { value: height },
      uOpacity: { value: 0.88 }
    },
    vertexShader: `
      varying float vFrac;
      varying vec3 vNormal;
      uniform float uHeight;
      void main() {
        vFrac = clamp(position.z / uHeight, 0.0, 1.0);
        vNormal = normalize(normalMatrix * normal);
        gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
      }`,
    fragmentShader: `
      varying float vFrac;
      varying vec3 vNormal;
      uniform vec3 uColor;
      uniform float uOpacity;
      void main() {
        vec3 col = mix(uColor * 0.16, uColor, vFrac * 0.8 + 0.08);
        float rim = pow(1.0 - abs(vNormal.z), 2.0) * 0.3;
        float topGlow = smoothstep(0.7, 1.0, vFrac) * 0.45;
        col += uColor * (rim + topGlow);
        gl_FragColor = vec4(col, uOpacity);
      }`
  });
}

function radialGlowTexture() {
  const c = document.createElement('canvas');
  c.width = c.height = 256;
  const ctx = c.getContext('2d');
  const g = ctx.createRadialGradient(128, 128, 10, 128, 128, 128);
  g.addColorStop(0, 'rgba(53,214,255,0.16)');
  g.addColorStop(0.5, 'rgba(53,214,255,0.05)');
  g.addColorStop(1, 'rgba(53,214,255,0)');
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, 256, 256);
  const tex = new THREE.CanvasTexture(c);
  tex.colorSpace = THREE.SRGBColorSpace;
  return tex;
}

export function createScene({ container, canvas, labelsEl, tooltipEl, hintEl, scaleEl, northEl, metersPerUnit, shapes, data, onSelect }) {
  /* ---------- 基础 ---------- */
  const renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: false, preserveDrawingBuffer: true });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.setClearColor(0x050b18, 1);
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.0;

  const scene = new THREE.Scene();
  scene.fog = new THREE.FogExp2(0x050b18, 0.0075);

  /* 环境反射：让金属顶面有真实的高光过渡 */
  const pmrem = new THREE.PMREMGenerator(renderer);
  scene.environment = pmrem.fromScene(new RoomEnvironment(), 0.04).texture;
  scene.environmentIntensity = 0.22;

  const camera = new THREE.PerspectiveCamera(46, 1, 0.1, 600);
  let fit = fitDistance(camera, container);
  camera.position.set(0, fit * 0.6, fit);

  const controls = new OrbitControls(camera, renderer.domElement);
  controls.target.set(0, 1.2, 0);
  controls.enableDamping = true;
  controls.dampingFactor = 0.07;
  controls.minDistance = fit * 0.45;
  controls.maxDistance = fit * 1.3;
  controls.maxPolarAngle = 1.42;
  controls.minPolarAngle = 0.18;

  /* ---------- 灯光 ---------- */
  scene.add(new THREE.HemisphereLight(0x8ab4ff, 0x0a1630, 0.55));
  const dir = new THREE.DirectionalLight(0xffffff, 0.75);
  dir.position.set(18, 42, 16);
  scene.add(dir);
  const center = new THREE.PointLight(0x35d6ff, 40, 90, 1.6);
  center.position.set(0, 12, 0);
  scene.add(center);

  /* ---------- 背景粒子 ---------- */
  function makeStars() {
    const n = 900;
    const pos = new Float32Array(n * 3);
    for (let i = 0; i < n; i++) {
      const r = 150 + Math.random() * 130;
      const th = Math.random() * Math.PI * 2;
      const ph = Math.acos(2 * Math.random() - 1);
      pos[i * 3] = r * Math.sin(ph) * Math.cos(th);
      pos[i * 3 + 1] = Math.abs(r * Math.cos(ph)) * 0.7 - 12;
      pos[i * 3 + 2] = r * Math.sin(ph) * Math.sin(th);
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(pos, 3));
    const m = new THREE.PointsMaterial({
      color: 0x9fc6ff, size: 1.05, sizeAttenuation: true,
      transparent: true, opacity: 0.8, depthWrite: false, fog: false
    });
    return new THREE.Points(g, m);
  }
  const stars = makeStars();
  scene.add(stars);

  const dust = (() => {
    const n = 240;
    const pos = new Float32Array(n * 3);
    const speed = new Float32Array(n);
    for (let i = 0; i < n; i++) {
      const r = Math.sqrt(Math.random()) * 52;
      const th = Math.random() * Math.PI * 2;
      pos[i * 3] = r * Math.cos(th);
      pos[i * 3 + 1] = Math.random() * 26;
      pos[i * 3 + 2] = r * Math.sin(th);
      speed[i] = 0.5 + Math.random() * 1.1;
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(pos, 3));
    const m = new THREE.PointsMaterial({
      color: 0x6ea8ff, size: 0.34, sizeAttenuation: true,
      transparent: true, opacity: 0.5, depthWrite: false, fog: false,
      blending: THREE.AdditiveBlending
    });
    const p = new THREE.Points(g, m);
    p.userData.speed = speed;
    return p;
  })();
  scene.add(dust);

  /* ---------- 地台 ---------- */
  const ground = new THREE.Mesh(
    new THREE.CircleGeometry(46, 72).rotateX(-Math.PI / 2),
    new THREE.MeshStandardMaterial({ color: 0x0a1a33, roughness: 0.9, metalness: 0.25 })
  );
  scene.add(ground);

  const glow = new THREE.Mesh(
    new THREE.CircleGeometry(44, 64).rotateX(-Math.PI / 2),
    new THREE.MeshBasicMaterial({ map: radialGlowTexture(), transparent: true, depthWrite: false, blending: THREE.AdditiveBlending })
  );
  glow.position.y = 0.02;
  scene.add(glow);

  /* 经纬网格：以真实比例的等距网格线铺满地台 */
  function makeGraticule(radius, spacing) {
    const pts = [];
    for (let v = -radius; v <= radius; v += spacing) {
      const half = Math.sqrt(radius * radius - v * v);
      if (half <= 0) continue;
      pts.push(-half, 0.04, v, half, 0.04, v);
      pts.push(v, 0.04, -half, v, 0.04, half);
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(new Float32Array(pts), 3));
    return new THREE.LineSegments(g, new THREE.LineBasicMaterial({ color: 0x2a4a74, transparent: true, opacity: 0.35 }));
  }
  scene.add(makeGraticule(44, 2));

  /* 雷达外环 + 刻度 */
  const radar = new THREE.Group();
  [45.4, 45.9].forEach((r, i) => {
    const ring = new THREE.Mesh(
      new THREE.RingGeometry(r - 0.08, r, 128).rotateX(-Math.PI / 2),
      new THREE.MeshBasicMaterial({ color: 0x1c4a78, transparent: true, opacity: i ? 0.35 : 0.55, depthWrite: false })
    );
    ring.position.y = 0.05;
    radar.add(ring);
  });
  (() => {
    const n = 72, inner = 44.6, outer = 45.2;
    const pos = new Float32Array(n * 2 * 3);
    for (let i = 0; i < n; i++) {
      const a = (i / n) * Math.PI * 2;
      const big = i % 6 === 0;
      const ri = big ? inner - 0.5 : inner;
      pos[i * 6] = Math.cos(a) * ri; pos[i * 6 + 1] = 0.05; pos[i * 6 + 2] = Math.sin(a) * ri;
      pos[i * 6 + 3] = Math.cos(a) * outer; pos[i * 6 + 4] = 0.05; pos[i * 6 + 5] = Math.sin(a) * outer;
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(pos, 3));
    radar.add(new THREE.LineSegments(g, new THREE.LineBasicMaterial({ color: 0x1c4a78, transparent: true, opacity: 0.5 })));
  })();
  scene.add(radar);

  /* 扫描环 */
  const scan = new THREE.Mesh(
    new THREE.RingGeometry(0.97, 1.0, 128).rotateX(-Math.PI / 2),
    new THREE.MeshBasicMaterial({ color: 0x35d6ff, transparent: true, opacity: 0.5, depthWrite: false, blending: THREE.AdditiveBlending, side: THREE.DoubleSide })
  );
  scan.position.y = 0.07;
  scene.add(scan);
  let scanT = 0;
  const SCAN_PERIOD = 6.5;

  /* ---------- 区县立体块 ---------- */
  const districtGroup = new THREE.Group();
  scene.add(districtGroup);
  const pickMeshes = [];
  const entries = []; // { name, data, group, topMats, edgeMats, h, worldCenter, labelEl }

  const topTex = gridTexture(renderer);
  for (const shape of shapes) {
    const d = data[shape.name];
    if (!d) continue;
    const colors = LEVEL_COLORS[d.level] || LEVEL_COLORS.none;
    const h = 0.7 + (d.index / 100) * 3.2;

    const group = new THREE.Group();
    group.rotation.x = -Math.PI / 2; // 形状平面(XY, y=北) → 世界(XZ, -z=北)

    const topMat = new THREE.MeshStandardMaterial({
      color: colors.top, emissive: colors.top, emissiveIntensity: 0.12,
      metalness: 0.14, roughness: 0.5,
      map: topTex
    });
    const sideMat = makeSideMaterial(colors.top, h);

    for (const poly of shape.polys) {
      const s = new THREE.Shape(poly.outer.map(([x, y]) => new THREE.Vector2(x, y)));
      for (const hole of poly.holes) s.holes.push(new THREE.Path(hole.map(([x, y]) => new THREE.Vector2(x, y))));
      const geo = new THREE.ExtrudeGeometry(s, { depth: h, bevelEnabled: false, steps: 1 });
      const mesh = new THREE.Mesh(geo, [topMat, sideMat]);
      mesh.userData.district = shape.name;
      group.add(mesh);
      pickMeshes.push(mesh);

      /* 顶缘描边 */
      const pts = poly.outer.map(([x, y]) => new THREE.Vector3(x, y, h));
      const eg = new THREE.BufferGeometry().setFromPoints(pts);
      const em = new THREE.LineBasicMaterial({ color: 0x9fc4e8, transparent: true, opacity: 0.65 });
      group.add(new THREE.LineLoop(eg, em));
      (shape.__edges ||= []).push(em);
    }

    districtGroup.add(group);

    const [cx, cy] = shape.centroid;
    const worldCenter = new THREE.Vector3(cx, h, -cy);

    entries.push({ name: shape.name, code: shape.code, data: d, group, topMat, sideMat, h, worldCenter, edges: shape.__edges, labelEl: null });
  }

  /* ---------- 区县标签（DOM） ---------- */
  for (const e of entries) {
    const el = document.createElement('div');
    el.className = 'd-label';
    el.innerHTML = `<span class="lv lv-${e.data.level}">${e.data.index}</span><span class="nm">${e.name}</span>`;
    labelsEl.appendChild(el);
    e.labelEl = el;
  }

  /* ---------- 全域默认视角：实测拟合 ----------
   * 取地图东西南北四个极值顶点（地面与块顶两层）作采样点，
   * 二分搜索相机距离，使所有采样点都落在安全区内：
   * 上 30px、左右 24px、下 100px（底部预留说明框与比例尺带，避免遮挡与裁切）。
   */
  const ovSamples = [];
  {
    const ex = { minX: 1e9, maxX: -1e9, minY: 1e9, maxY: -1e9 };
    const pick = { minX: [0, 0], maxX: [0, 0], minY: [0, 0], maxY: [0, 0] };
    for (const s of shapes) {
      for (const poly of s.polys) {
        for (const [x, y] of poly.outer) {
          if (x < ex.minX) { ex.minX = x; pick.minX = [x, y]; }
          if (x > ex.maxX) { ex.maxX = x; pick.maxX = [x, y]; }
          if (y < ex.minY) { ex.minY = y; pick.minY = [x, y]; }
          if (y > ex.maxY) { ex.maxY = y; pick.maxY = [x, y]; }
        }
      }
    }
    const maxH = entries.reduce((m, e) => Math.max(m, e.h), 0);
    for (const [x, y] of Object.values(pick)) {
      ovSamples.push(new THREE.Vector3(x, 0, -y), new THREE.Vector3(x, maxH, -y));
    }
  }
  const ovTmp = new THREE.Vector3();
  let overview = { dist: fit, height: fit * 0.6 };
  let overviewSized = false;

  function overviewFits(D, w, h) {
    camera.position.set(0, D * 0.6, D);
    camera.lookAt(0, 1.2, 0);
    camera.updateMatrixWorld();
    for (const p of ovSamples) {
      ovTmp.copy(p).project(camera);
      if (ovTmp.z > 1) return false;
      const sx = (ovTmp.x * 0.5 + 0.5) * w;
      const sy = (-ovTmp.y * 0.5 + 0.5) * h;
      if (sx < 24 || sx > w - 24 || sy < 30 || sy > h - 100) return false;
    }
    return true;
  }

  function computeOverview(w, h) {
    if (!ovSamples.length) {
      overview = { dist: fit, height: fit * 0.6 };
      return;
    }
    const savedPos = camera.position.clone();
    let lo = fit * 0.4, hi = fit * 3;
    for (let i = 0; i < 18; i++) {
      const mid = (lo + hi) / 2;
      if (overviewFits(mid, w, h)) hi = mid; else lo = mid;
    }
    overview = { dist: hi, height: hi * 0.6 };
    camera.position.copy(savedPos);
    camera.lookAt(controls.target);
    camera.updateMatrixWorld();
  }

  /* ---------- 交互 ---------- */
  const raycaster = new THREE.Raycaster();
  const pointer = new THREE.Vector2();
  let hovered = null;
  let selected = null;
  let downX = 0, downY = 0;

  function pick(ev) {
    const rect = renderer.domElement.getBoundingClientRect();
    pointer.x = ((ev.clientX - rect.left) / rect.width) * 2 - 1;
    pointer.y = -((ev.clientY - rect.top) / rect.height) * 2 + 1;
    raycaster.setFromCamera(pointer, camera);
    const hits = raycaster.intersectObjects(pickMeshes, false);
    return hits.length ? hits[0].object.userData.district : null;
  }

  function setHover(name, ev) {
    if (hovered === name) { if (name && ev) moveTooltip(ev); return; }
    if (hovered) {
      const prev = entries.find((e) => e.name === hovered);
      if (prev && selected !== prev.name) prev.topMat.emissiveIntensity = 0.12;
    }
    hovered = name;
    if (name) {
      const e = entries.find((x) => x.name === name);
      e.topMat.emissiveIntensity = 0.32;
      renderer.domElement.style.cursor = 'pointer';
      showTooltip(e, ev);
    } else {
      renderer.domElement.style.cursor = 'grab';
      hideTooltip();
    }
  }

  function showTooltip(e, ev) {
    tooltipEl.hidden = false;
    tooltipEl.innerHTML = `
      <h4>${e.name} · ${e.data.levelText}</h4>
      <div class="row"><span>区划代码</span><b>${e.code || '—'}</b></div>
      <div class="row"><span>综合风险指数</span><b>${e.data.index}</b></div>
      <div class="row"><span>在册系统</span><b>${e.data.systems}</b></div>
      <div class="row"><span>未销项隐患</span><b>${e.data.hazards}</b></div>
      <div class="row"><span>活跃预警</span><b>${e.data.alerts}</b></div>`;
    moveTooltip(ev);
  }

  function moveTooltip(ev) {
    const rect = container.getBoundingClientRect();
    let x = ev.clientX - rect.left + 14;
    let y = ev.clientY - rect.top + 16;
    x = Math.min(x, rect.width - 200);
    y = Math.min(y, rect.height - 150);
    tooltipEl.style.left = x + 'px';
    tooltipEl.style.top = y + 'px';
  }

  function hideTooltip() { tooltipEl.hidden = true; }

  renderer.domElement.addEventListener('pointermove', (ev) => setHover(pick(ev), ev));
  renderer.domElement.addEventListener('pointerleave', () => setHover(null));

  /* 点击（区分拖拽） */
  renderer.domElement.addEventListener('pointerdown', (ev) => { downX = ev.clientX; downY = ev.clientY; });
  renderer.domElement.addEventListener('click', (ev) => {
    if (Math.hypot(ev.clientX - downX, ev.clientY - downY) > 6) return;
    const name = pick(ev);
    if (name) select(name);
    else onSelect(null);
  });

  /* ---------- 相机飞行 ---------- */
  const fly = { active: false, t0: 0, dur: 1.15, fromPos: new THREE.Vector3(), toPos: new THREE.Vector3(), fromTg: new THREE.Vector3(), toTg: new THREE.Vector3() };

  function flyTo(toTarget, toPos) {
    fly.fromPos.copy(camera.position);
    fly.toPos.copy(toPos);
    fly.fromTg.copy(controls.target);
    fly.toTg.copy(toTarget);
    fly.t0 = performance.now();
    fly.active = true;
    controls.enabled = false;
  }

  function currentHeading() {
    const dirV = camera.position.clone().sub(controls.target);
    dirV.y = 0;
    if (dirV.lengthSq() < 1e-6) dirV.set(0, 0, 1);
    return dirV.normalize();
  }

  /* ---------- 选择 ---------- */
  function select(name) {
    if (selected) {
      const prev = entries.find((e) => e.name === selected);
      prev.topMat.emissiveIntensity = 0.12;
      prev.edges.forEach((m) => { m.color.set(0x9fc4e8); m.opacity = 0.65; });
      prev.labelEl.classList.remove('selected');
    }
    selected = name;
    if (!name) { onSelect(null); return; }
    const e = entries.find((x) => x.name === name);
    e.topMat.emissiveIntensity = 0.4;
    e.edges.forEach((m) => { m.color.set(0x64d9ff); m.opacity = 1; });
    e.labelEl.classList.add('selected');
    const toTg = e.worldCenter.clone().setY(Math.max(1, e.h * 0.5));
    const toPos = toTg.clone().addScaledVector(currentHeading(), fit * SELECT_GROW.dist).add(new THREE.Vector3(0, fit * SELECT_GROW.height, 0));
    flyTo(toTg, toPos);
    onSelect(name);
  }

  function reset() {
    if (selected) {
      const prev = entries.find((e) => e.name === selected);
      prev.topMat.emissiveIntensity = 0.12;
      prev.edges.forEach((m) => { m.color.set(0x9fc4e8); m.opacity = 0.65; });
      prev.labelEl.classList.remove('selected');
      selected = null;
    }
    /* 全域默认视角：北向朝上，距离按实测拟合结果，保证不裁切、不被说明框遮挡 */
    const toTg = new THREE.Vector3(0, 1.2, 0);
    const toPos = new THREE.Vector3(0, overview.height, overview.dist);
    flyTo(toTg, toPos);
    onSelect(null);
  }

  if (hintEl) hintEl.textContent = '北向上 · 拖动旋转 · 滚轮缩放 · 点击区县查看详情';

  /* ---------- 取消选中（不清相机） ---------- */
  function clearSelection() {
    if (!selected) return;
    const prev = entries.find((e) => e.name === selected);
    prev.topMat.emissiveIntensity = 0.12;
    prev.edges.forEach((m) => { m.color.set(0x9fc4e8); m.opacity = 0.65; });
    prev.labelEl.classList.remove('selected');
    selected = null;
    onSelect(null);
  }

  /* ---------- HUD：区县标签投影 + 指北针 + 比例尺 ---------- */
  const ndc = new THREE.Vector3();
  const hudA = new THREE.Vector3();
  const hudB = new THREE.Vector3();
  const SCALE_STEPS = [1000, 2000, 5000, 10000, 20000, 50000, 100000];
  function updateHud() {
    const w = container.clientWidth, hgt = container.clientHeight;
    for (const e of entries) {
      ndc.copy(e.worldCenter).setY(e.worldCenter.y + 1.1).project(camera);
      if (ndc.z > 1 || ndc.x < -1.2 || ndc.x > 1.2 || ndc.y < -1.2 || ndc.y > 1.2) {
        e.labelEl.style.opacity = '0';
        continue;
      }
      e.labelEl.style.opacity = '1';
      e.labelEl.style.left = ((ndc.x * 0.5 + 0.5) * w) + 'px';
      e.labelEl.style.top = ((-ndc.y * 0.5 + 0.5) * hgt) + 'px';
    }
    /* 指北针：把世界北向(-Z)投影成屏幕方向 */
    if (northEl) {
      hudA.set(0, 6, 0).project(camera);
      hudB.set(0, 6, -1).project(camera);
      const ang = Math.atan2(hudB.x - hudA.x, hudB.y - hudA.y);
      northEl.style.transform = `rotate(${ang.toFixed(3)}rad)`;
    }
    /* 比例尺：按当前投影把世界单位换算成屏幕像素 */
    if (scaleEl && metersPerUnit) {
      hudA.set(0, 0, 0).project(camera);
      hudB.set(1, 0, 0).project(camera);
      const pxUnit = Math.hypot((hudB.x - hudA.x) * w / 2, (hudB.y - hudA.y) * hgt / 2);
      let best = SCALE_STEPS[0], bestPx = (SCALE_STEPS[0] / metersPerUnit) * pxUnit;
      for (const m of SCALE_STEPS) {
        const px = (m / metersPerUnit) * pxUnit;
        if (px <= 160) { best = m; bestPx = px; }
      }
      const bar = scaleEl.querySelector('i');
      const label = scaleEl.querySelector('span');
      if (bar) bar.style.width = Math.max(24, Math.min(160, bestPx)).toFixed(0) + 'px';
      if (label) label.textContent = best >= 1000 ? (best / 1000) + ' km' : best + ' m';
    }
  }

  /* ---------- 尺寸 ---------- */
  function resize() {
    const w = container.clientWidth || 1;
    const h = container.clientHeight || 1;
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    renderer.setSize(w, h, false);
    fit = fitDistance(camera, container);
    controls.minDistance = fit * 0.45;
    controls.maxDistance = fit * 1.3;
    computeOverview(w, h);
    if (!overviewSized) {
      camera.position.set(0, overview.height, overview.dist);
      overviewSized = true;
    }
  }
  const ro = new ResizeObserver(resize);
  ro.observe(container);
  resize();

  /* ---------- 主循环 ---------- */
  const clock = new THREE.Clock();
  let rafId = 0;
  let running = true;

  function frame() {
    rafId = requestAnimationFrame(frame);
    if (!running) return;
    const dt = Math.min(clock.getDelta(), 0.1);

    /* 扫描环 */
    scanT = (scanT + dt / SCAN_PERIOD) % 1;
    const r = 3 + scanT * 41;
    scan.scale.setScalar(r);
    scan.material.opacity = 0.55 * Math.pow(1 - scanT, 1.6);

    /* 尘埃 */
    const pos = dust.geometry.attributes.position;
    const sp = dust.userData.speed;
    for (let i = 0; i < sp.length; i++) {
      let y = pos.getY(i) - sp[i] * dt;
      if (y < 0) y = 26;
      pos.setY(i, y);
    }
    pos.needsUpdate = true;

    /* 相机飞行 */
    if (fly.active) {
      const k = Math.min(1, (performance.now() - fly.t0) / (fly.dur * 1000));
      const t = easeInOutCubic(k);
      camera.position.lerpVectors(fly.fromPos, fly.toPos, t);
      controls.target.lerpVectors(fly.fromTg, fly.toTg, t);
      if (k >= 1) { fly.active = false; controls.enabled = true; }
    }

    /* 选中呼吸光 */
    if (selected) {
      const sel = entries.find((x) => x.name === selected);
      if (sel) sel.topMat.emissiveIntensity = 0.4 + Math.sin(performance.now() / 320) * 0.08;
    }

    controls.update();
    updateHud();
    renderer.render(scene, camera);
  }

  document.addEventListener('visibilitychange', () => {
    running = !document.hidden;
    if (running) clock.getDelta();
  });
  frame();

  return {
    select,
    reset,
    clearSelection,
    get selected() { return selected; },
    __dbg: { renderer, scene, camera, districtGroup, entries, getFit: () => fit }
  };
}
