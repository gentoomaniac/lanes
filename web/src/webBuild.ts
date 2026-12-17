import type { BuildInfo } from "./buildInfo";

/** Baked in by the image build (deploy/Containerfile.web); a local build says dev. */
export const webBuild: BuildInfo = {
  version: import.meta.env.VITE_LANES_VERSION || "dev",
  commit: import.meta.env.VITE_LANES_COMMIT || "unknown",
};
