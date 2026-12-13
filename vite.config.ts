import { defineConfig, loadEnv, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

/** Allows React Fast Refresh's inline preamble only during `vite` dev server, keeping production CSP strict. */
function devCspHmrPlugin(): Plugin {
  return {
    name: 'dev-csp-hmr',
    apply: 'serve',
    transformIndexHtml(html) {
      return html.replace("script-src 'self'", "script-src 'self' 'unsafe-inline'");
    },
  };
}

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  const apiPort = process.env.API_PORT || env.API_PORT || '5000';
  const proxy = { '/api': { target: env.API_PROXY_TARGET || `http://127.0.0.1:${apiPort}`, changeOrigin: true } };
  return {
    base: './',
    plugins: [devCspHmrPlugin(), react(), tailwindcss()],
    define: {
      'import.meta.env.VITE_LOCAL_API_PORT': JSON.stringify(apiPort),
      'import.meta.env.VITE_ALWAYS_ONBOARDING': JSON.stringify((process.env.ALWAYS_ONBOARDING ?? env.ALWAYS_ONBOARDING ?? '').trim().toLowerCase() === 'true'),
    },
    build: {
      rollupOptions: {
        output: {
          manualChunks(id) {
            if (!id.includes('node_modules')) return undefined;
            if (id.includes('/react/') || id.includes('/react-dom/') || id.includes('/react-router')) {
              return 'react-vendor';
            }
            if (id.includes('/@tanstack/') || id.includes('/zustand/') || id.includes('/zod/')) {
              return 'query-vendor';
            }
            if (id.includes('/lucide-react/')) {
              return 'icons-vendor';
            }
            return undefined;
          },
        },
      },
    },
    server: {
      host: '127.0.0.1',
      port: 5173,
      strictPort: true,
      hmr: { host: '127.0.0.1', port: 5173 },
      proxy,
    },
    preview: { port: 4173, proxy },
  };
});
