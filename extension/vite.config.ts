import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// dist/ is the unpacked extension: public/manifest.json, the full page
// (app.html), the side panel and the service worker. The manifest names
// background.js, so entry names are fixed, not hashed.
//
// A test build points the pages at a throwaway server, never at the real one
// on 7485: VITE_DEFAULT_SERVER=http://127.0.0.1:<port> npx vite build
// --outDir <scratch>. `npm run dev` / `npm run preview` serve the same pages
// over http on 127.0.0.1 (start the server with --dev-origin <that origin>).
export default defineConfig({
  plugins: [react()],
  base: './',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 2000,
    rollupOptions: {
      input: {
        app: 'app.html',
        sidepanel: 'sidepanel.html',
        background: 'src/background/index.ts',
      },
      output: {
        entryFileNames: '[name].js',
        chunkFileNames: 'assets/[name].js',
        assetFileNames: 'assets/[name][extname]',
      },
    },
  },
});
