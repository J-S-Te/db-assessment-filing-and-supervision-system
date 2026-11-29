import { defineConfig } from 'vite';

export default defineConfig({
  // 用相对路径打包，方便部署到任意子目录
  base: './',
  server: {
    host: '127.0.0.1',
    port: 5273,
  },
  build: {
    target: 'es2020',
    outDir: 'dist',
    assetsInlineLimit: 0,
    chunkSizeWarningLimit: 1200,
  },
});
