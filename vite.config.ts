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
  const proxy = { '/api': { target: env.API_PROXY_TARGET || `http://127.0.0.1:${env.API_PORT || '5000'}`, changeOrigin: true } };
  return {
    base: './',
    plugins: [devCspHmrPlugin(), react(), tailwindcss()],
    define: { 'import.meta.env.VITE_LOCAL_API_PORT': JSON.stringify(env.API_PORT || '5000') },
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
