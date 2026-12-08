import { fileURLToPath, URL } from 'node:url';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// 配置保持对象导出（tests/kit/lint.test.ts 直接展开 viteConfig.build）。
// __HX_PERF__（W.11 §4.2、W.06.01 §6.5）：开发服务器为 true；`vite build --mode perf` 为 true；
// 默认 production 构建为 false。命令与 mode 从 argv 读取。
const argv = process.argv;
const isBuild = argv.includes('build');
const modeIdx = argv.indexOf('--mode');
const explicitMode =
  modeIdx >= 0 ? argv[modeIdx + 1] : argv.find((a) => a.startsWith('--mode='))?.slice('--mode='.length);
const mode = explicitMode ?? (isBuild ? 'production' : 'development');
const perf = mode === 'perf' || mode === 'development';

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  define: {
    __HX_VERSION__: JSON.stringify(process.env['ANYDOOR_VERSION'] ?? '0.0.0-dev'),
    __HX_PERF__: JSON.stringify(perf),
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
  },
});
