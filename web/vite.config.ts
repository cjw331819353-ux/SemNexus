import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

/**
 * Vite 配置。
 * 開發時把 /api、/docs、/openapi.json、/healthz 代理到後端 service，
 * 前端與 API 同源，無需處理 CORS。後端地址由 VITE_API_TARGET 指定
 * （本機默認 http://localhost:8000；compose 內為 http://service:8000）。
 */
const target = process.env.VITE_API_TARGET ?? "http://localhost:8000";

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api": target,
      "/docs": target,
      "/openapi.json": target,
      "/healthz": target,
    },
  },
  build: {
    outDir: "dist",
    chunkSizeWarningLimit: 1500,
  },
});
