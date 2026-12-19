import vue from "@vitejs/plugin-vue";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [
    vue(),
    {
      name: "monitor-refresh-interval",
      transformIndexHtml(html, context) {
        if (!context.server) return html.replace(/\r\n/g, "\n");
        return html.replace('data-refresh-interval-ms="{{.}}"', 'data-refresh-interval-ms="5000"');
      },
    },
  ],
  build: {
    outDir: "dist",
    assetsDir: "assets",
  },
  server: {
    proxy: {
      "/docs": "http://127.0.0.1:8080", "/v1": "http://127.0.0.1:8080",
      "/api": {
        target: "http://127.0.0.1:8080",
        changeOrigin: true,
      },
    },
  },
  test: {
    environment: "jsdom",
    restoreMocks: true,
    unstubGlobals: true,
  },
});
