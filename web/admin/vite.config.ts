import { defineConfig } from 'vite';

export default defineConfig({
  base: '/admin/',
  build: {
    outDir: '../../internal/web/dist/admin',
    emptyOutDir: true,
  },
});
