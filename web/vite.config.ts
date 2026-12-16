import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

// The dev and preview servers proxy /api to a running `lanes serve` (LANES_API, default :8000).
const apiProxy = { "/api": process.env.LANES_API ?? "http://127.0.0.1:8000" };

/** Files outside the bundle that the service worker keeps for the app shell (all of web/public that the page needs). */
const PUBLIC_SHELL_FILES = ["/favicon.svg", "/fonts/inter-latin-wght-normal.woff2", "/lanes-motif.svg", "/theme-paint.js", "/manifest.webmanifest", "/offline.html", "/icon-192.png", "/icon-512.png"];

/**
 * Emits sw.js from sw.template.js with the list of files of this build. The version in the cache
 * name comes from that list: the file names carry content hashes, so it changes with every change.
 */
function serviceWorker(): Plugin {
  return {
    name: "lanes-service-worker",
    apply: "build",
    generateBundle(_, bundle) {
      const files = ["/", ...PUBLIC_SHELL_FILES, ...Object.keys(bundle).filter((name) => name.startsWith("assets/")).map((name) => `/${name}`)];
      const version = createHash("sha256").update(files.join("\n")).digest("hex").slice(0, 12);
      const source = readFileSync(new URL("./sw.template.js", import.meta.url), "utf8")
        .replace("__BUILD_VERSION__", () => version)
        .replace("__SHELL_FILES__", () => JSON.stringify(files));
      this.emitFile({ type: "asset", fileName: "sw.js", source });
    },
  };
}

/** The policy of deploy/nginx.conf, so that the preview server of `make e2e` sends what ships and the test fails on anything the browser blocks. */
function nginxContentSecurityPolicy(): string {
  const nginxConf = readFileSync(new URL("../deploy/nginx.conf", import.meta.url), "utf8");
  const policy = /add_header Content-Security-Policy "([^"]+)"/.exec(nginxConf)?.[1];
  if (!policy) throw new Error("no Content-Security-Policy in deploy/nginx.conf");
  return policy;
}

// Only the preview reads it: the image build has no deploy/ folder in its context.
export default defineConfig(({ isPreview }) => ({
  plugins: [react(), serviceWorker()],
  server: { proxy: apiProxy },
  preview: { proxy: apiProxy, headers: isPreview ? { "Content-Security-Policy": nginxContentSecurityPolicy(), "Referrer-Policy": "same-origin" } : {} },
}));
