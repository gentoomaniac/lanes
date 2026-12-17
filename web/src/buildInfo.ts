export interface BuildInfo {
  version: string;
  commit: string;
}

export const BUILD_MISMATCH_WARNING = "The web app and the server are different builds. Update both images to the same release (see the operations docs).";

function isDevelopment({ version }: BuildInfo) {
  return !version || version === "dev" || version === "unknown";
}

function isKnownCommit({ commit }: BuildInfo) {
  return !!commit && commit !== "unknown";
}

/** The server sends the full SHA from the release build and a short one from `make images`, so only the short form counts. */
const shortCommit = (build: BuildInfo) => build.commit.slice(0, 7);

export function buildLabel(build: BuildInfo) {
  if (isDevelopment(build)) return "Lanes development build";
  return isKnownCommit(build) ? `Lanes ${build.version} (commit ${shortCommit(build)})` : `Lanes ${build.version}`;
}

/** Commits tell builds apart best; a build without one is compared by its version. */
export function buildsDiffer(server: BuildInfo, web: BuildInfo) {
  if (isKnownCommit(server) && isKnownCommit(web)) return shortCommit(server) !== shortCommit(web);
  return server.version !== web.version;
}
