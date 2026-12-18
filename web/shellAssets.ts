// Which files of a build the service worker keeps for the offline app shell (see vite.config.ts).

/** Packages that only a page which needs the server loads (the QR code of the two-step setup): their chunks stay out of the shell. */
const ONLINE_ONLY_PACKAGES = ["/node_modules/qrcode-generator/"];

interface BundleEntry {
  type: string;
  /** The modules a chunk is made of. */
  moduleIds?: string[];
}

/** The built files under assets/ that belong to the shell, as paths of the site. Decided by what a chunk contains, not by its name. */
export function shellAssets(bundle: Record<string, BundleEntry>): string[] {
  return Object.entries(bundle)
    .filter(([name]) => name.startsWith("assets/"))
    .filter(([, entry]) => !(entry.moduleIds ?? []).some((id) => ONLINE_ONLY_PACKAGES.some((pkg) => id.includes(pkg))))
    .map(([name]) => `/${name}`);
}
