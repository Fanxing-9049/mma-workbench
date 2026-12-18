import { defineConfig } from 'vite';

export default defineConfig({
  base: '/',
  build: {
    outDir: '../../internal/web/dist/viewer',
    emptyOutDir: true,
  },
});
