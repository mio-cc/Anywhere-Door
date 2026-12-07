import { fileURLToPath, URL } from 'node:url';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

const rootDir = fileURLToPath(new URL('.', import.meta.url));
const repoRoot = fileURLToPath(new URL('..', import.meta.url));

const sharedResolve = {
  alias: {
    '@': fileURLToPath(new URL('./src', import.meta.url)),
    '@tests/kit': fileURLToPath(new URL('./tests/kit/index.ts', import.meta.url)),
    eslint: fileURLToPath(new URL('./node_modules/eslint/lib/api.js', import.meta.url)),
    vitest: fileURLToPath(new URL('./node_modules/vitest/dist/index.js', import.meta.url)),
  },
};

const NODE_DIRS = [
  'src/ops/**/*.test.{ts,tsx}',
  'src/state/**/*.test.{ts,tsx}',
  'src/lib/protocol/**/*.test.{ts,tsx}',
  'src/canvas/core/geom/**/*.test.{ts,tsx}',
  'src/canvas/core/layout/**/*.test.{ts,tsx}',
  'src/lib/i18n/zh.test.ts',
  'tests/kit/lint.test.{ts,tsx}',
  'tests/kit/time.tz.test.{ts,tsx}',
];

// W.12.01：会通过 ESLint Node API 加载完整配置的四个测试文件，放进串行的 lint-heavy 项目（P.09 K440/Q81）。
// 逐个写出文件，不用通配，避免其他测试被意外串行化；普通项目必须同时 exclude 这四个文件。
const LINT_HEAVY = [
  'src/routes/nav.test.ts',
  'src/shell/keys/registry.test.ts',
  'src/components/ui/button/Button.test.tsx',
  'src/lib/i18n/zh.test.ts',
];

export default defineConfig({
  plugins: [react()],
  resolve: sharedResolve,
  server: {
    fs: {
      allow: [rootDir, repoRoot],
    },
  },
  test: {
    projects: [
      {
        extends: true,
        test: {
          name: 'jsdom',
          environment: 'jsdom',
          setupFiles: ['./tests/kit/setup.ts'],
          include: ['src/**/*.test.{ts,tsx}', 'tests/kit/**/*.test.{ts,tsx}'],
          exclude: ['node_modules', 'dist', 'tests/lint/**', ...NODE_DIRS, ...LINT_HEAVY],
        },
      },
      {
        extends: true,
        test: {
          name: 'node',
          environment: 'node',
          setupFiles: ['./tests/kit/setup.ts'],
          include: [...NODE_DIRS, '../tools/lint/eslint/**/*.test.{ts,tsx}'],
          exclude: ['node_modules', 'dist', 'tests/lint/**', ...LINT_HEAVY],
        },
      },
      {
        extends: true,
        test: {
          name: 'lint-heavy',
          environment: 'node',
          setupFiles: ['./tests/kit/setup.ts'],
          include: [...LINT_HEAVY],
          exclude: ['node_modules', 'dist', 'tests/lint/**'],
          fileParallelism: false,
          sequence: { groupOrder: 1 },
        },
      },
    ],
  },
});
