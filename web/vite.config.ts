import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The dev and preview servers proxy /api to a running `lanes serve` (LANES_API, default :8000).
const apiProxy = { "/api": process.env.LANES_API ?? "http://127.0.0.1:8000" };

export default defineConfig({
  plugins: [react()],
  server: { proxy: apiProxy },
  preview: { proxy: apiProxy },
});
