/// <reference types="vitest/config" />
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

const backend = 'http://127.0.0.1:8080';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': '/src' } },
  server: {
    host: '127.0.0.1',
    proxy: { '/v1': backend, '/healthz': backend },
  },
  preview: { proxy: { '/v1': backend, '/healthz': backend } },
  build: { sourcemap: false, chunkSizeWarningLimit: 400 },
  test: { environment: 'node', include: ['src/**/*.test.ts'] },
});
