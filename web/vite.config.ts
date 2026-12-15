import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The dev server proxies /api to a locally running `lanes serve` (LANES_API, default :8000).
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: { "/api": process.env.LANES_API ?? "http://127.0.0.1:8000" },
  },
});
