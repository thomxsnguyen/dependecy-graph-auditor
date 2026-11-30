import { defineConfig } from "vitest/config";
export default defineConfig({
  server: {
    proxy: {
      "/scans": "http://127.0.0.1:8080",
      "/watchlist": "http://127.0.0.1:8080",
      "/history": "http://127.0.0.1:8080",
      "/metrics": "http://127.0.0.1:8080",
      "/compare": "http://127.0.0.1:8080",
    },
  },
  test: { environment: "jsdom", globals: true },
});
