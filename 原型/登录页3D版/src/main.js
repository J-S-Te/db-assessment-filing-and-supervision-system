import './styles.css';
import { createStage } from './scene/index.js';
import { createHud } from './ui/hud.js';
import { createFuiOverlay } from './ui/fui.js';
import { createLoginUI } from './ui/login.js';

const canvas = document.getElementById('stage');
const bootEl = document.getElementById('boot');
const tipEl = document.getElementById('tip');

async function boot() {
  let stage;
  try {
    stage = await createStage(canvas);
  } catch (err) {
    console.error('[三维场景] 初始化失败', err);
    bootEl.innerHTML =
      `<p class="boot__text">三维场景初始化失败：${(err && err.message) || err}<br/>请确认浏览器已开启 WebGL 后重试。</p>`;
    return;
  }

  const fuiOverlay = createFuiOverlay(
    document.getElementById('hud-layer'),
    stage.camera,
    canvas,
    stage.fui,
    {
      isNarrow: () => window.innerWidth <= 900 || window.innerHeight <= 620,
      getSafeBottom: () => {
        if (window.innerWidth > 900 && window.innerHeight > 620) return canvas.clientHeight;
        const r = document.querySelector('.login-card').getBoundingClientRect();
        return r.top > 0 ? r.top : canvas.clientHeight;
      },
    }
  );

  const loginCard = document.querySelector('.login-card');
  const hud = createHud(
    document.getElementById('hud-layer'),
    stage.camera,
    canvas,
    // 窄屏时登录卡盖住下半屏，卡片上沿以下的标签一律隐藏
    () => {
      if (window.innerWidth > 900 && window.innerHeight > 620) return canvas.clientHeight;
      const rect = loginCard.getBoundingClientRect();
      return rect.top > 0 ? rect.top : canvas.clientHeight;
    },
    () => window.innerWidth <= 900 || window.innerHeight <= 620
  );
  const login = createLoginUI();

  // ---- 悬停提示 ----
  stage.onHover = (info, x, y) => {
    if (!info) {
      tipEl.hidden = true;
      return;
    }
    tipEl.textContent = info.name;
    tipEl.hidden = false;
    tipEl.style.left = `${x}px`;
    tipEl.style.top = `${y}px`;
  };
  stage.onHoverMove = (x, y) => {
    if (tipEl.hidden) return;
    tipEl.style.left = `${x}px`;
    tipEl.style.top = `${y}px`;
  };

  // ---- 点击物体：不再弹详情面板，只保留核心部件的推近 ----
  stage.onSelect = (info, point, object) => {
    if (!info) return;
    // 只有核心部件会推近镜头
    stage.focus(point, object);
  };

  // ---- HUD 需要跟随每帧更新，单独跑一条轻量循环 ----
  const rafLoop = () => {
    hud.update();
    fuiOverlay.update();
    requestAnimationFrame(rafLoop);
  };
  rafLoop();

  stage.start();

  // 场景就绪，撤掉加载遮罩
  requestAnimationFrame(() => {
    bootEl.classList.add('is-done');
    setTimeout(() => bootEl.remove(), 700);
  });

  // ---- 渲染倍率切换 ----
  const qualityBox = document.getElementById('quality');
  const qualityOpts = document.getElementById('quality-opts');
  const qualityOut = document.getElementById('quality-out');

  function syncQualityUI() {
    const scale = stage.getResolution();
    qualityOpts.querySelectorAll('button').forEach((b) => {
      b.classList.toggle('is-active', Math.abs(parseFloat(b.dataset.res) - scale) < 0.01);
    });
    const canvasEl = stage.renderer.domElement;
    qualityOut.textContent = `${canvasEl.width} × ${canvasEl.height}`;
  }

  qualityOpts.addEventListener('click', (e) => {
    const btn = e.target.closest('button[data-res]');
    if (!btn) return;
    stage.setResolution(parseFloat(btn.dataset.res));
    syncQualityUI();
  });

  window.addEventListener('resize', () => syncQualityUI());
  // 画布尺寸变化（含首帧布局稳定后）都要刷新分辨率显示
  stage.onResize = syncQualityUI;
  syncQualityUI();

  // 页面隐藏时暂停渲染，省电；回来后继续
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) stage.stop();
    else stage.start();
  });

  // 便于调试
  window.__stage = stage;
}

boot();
