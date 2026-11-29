/**
 * 登录区交互：密码显隐、提交态、其他认证方式、Toast 提示
 * 本项目是「设计稿」，不连接真实认证服务，
 * 所有提交动作都会明确告知当前处于演示状态。
 */
export function createLoginUI() {
  const toastEl = document.getElementById('toast');
  const form = document.getElementById('login-form');
  const submitBtn = document.getElementById('submit-btn');
  const toggleBtn = document.getElementById('toggle-password');
  const passwordInput = document.getElementById('password');
  const usernameInput = document.getElementById('username');

  let toastTimer = 0;

  function toast(message, duration = 2600) {
    toastEl.textContent = message;
    toastEl.hidden = false;
    // 重播动画
    toastEl.style.animation = 'none';
    void toastEl.offsetWidth;
    toastEl.style.animation = '';
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      toastEl.hidden = true;
    }, duration);
  }

  // 密码显隐
  toggleBtn.addEventListener('click', () => {
    const shown = passwordInput.type === 'text';
    passwordInput.type = shown ? 'password' : 'text';
    toggleBtn.textContent = shown ? '显示' : '隐藏';
    passwordInput.focus();
  });

  // 提交
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    const user = usernameInput.value.trim();
    const pass = passwordInput.value;

    if (!user || !pass) {
      toast('请先填写用户名与密码');
      (!user ? usernameInput : passwordInput).focus();
      return;
    }

    submitBtn.classList.add('is-loading');
    // 模拟一次认证握手
    setTimeout(() => {
      submitBtn.classList.remove('is-loading');
      toast('设计稿演示：未接入真实认证服务，不会发送任何请求');
    }, 1100);
  });

  document.getElementById('forgot').addEventListener('click', () => {
    toast('设计稿演示：密码找回流程待接入统一身份认证平台');
  });

  document.getElementById('method-biometric').addEventListener('click', () => {
    toast('设计稿演示：指纹 / 人脸认证将在接入统一认证中心后启用');
  });
  document.getElementById('method-sms').addEventListener('click', () => {
    toast('设计稿演示：短信验证码需先在平台绑定手机号');
  });
  document.getElementById('method-ca').addEventListener('click', () => {
    toast('设计稿演示：证书认证需部署 CA 与 UKey 驱动');
  });

  // 顶部时钟
  const clockEl = document.getElementById('clock');
  function tickClock() {
    const d = new Date();
    const p = (n) => String(n).padStart(2, '0');
    clockEl.textContent = `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
  }
  tickClock();
  const timer = setInterval(tickClock, 1000);

  return {
    toast,
    dispose() {
      clearInterval(timer);
      clearTimeout(toastTimer);
    },
  };
}
