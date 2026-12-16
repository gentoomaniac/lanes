import { api } from "../api";
import { FormError } from "../components/FormError";
import { useConfirm } from "../components/Confirm";
import { formatBytes } from "../formatBytes";
import type { LinkPreviewCacheStats } from "../types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";

interface Cleanup {
  action: "unused" | "images" | "all";
  button: string;
  message: string;
}

const CLEANUPS: Cleanup[] = [
  { action: "unused", button: "Delete unused previews", message: "Deletes the saved previews (and their pictures) that no card links to any more." },
  { action: "images", button: "Delete all preview pictures", message: "Deletes the pictures and icons of all previews and keeps their texts. Pictures come back when a preview is fetched again." },
  { action: "all", button: "Clear the whole preview cache", message: "Deletes every saved preview with its pictures. They are fetched again as cards need them." },
];

interface CleanupBatch {
  is_done: boolean;
}

/** The size of the cache of link previews and the clean-ups of it, which need the password again. */
export function LinkPreviewCache() {
  const { data: stats, reload, error: loadError } = useLoad<LinkPreviewCacheStats>("/admin/link-previews/cache");
  const { run, error, isBusy } = useAction();
  const confirm = useConfirm();

  const clean = (cleanup: Cleanup) =>
    run(async () => {
      const isConfirmed = await confirm({ title: cleanup.button, message: cleanup.message, confirmLabel: cleanup.button, danger: true });
      if (!isConfirmed) return;
      // The server handles a bounded batch per request.
      for (;;) {
        const batch = await api.post<CleanupBatch>("/admin/link-previews/cache/cleanup", { action: cleanup.action });
        if (batch.is_done) break;
      }
      await reload();
    });

  return (
    <div className="stack">
      <p className="hint link-preview-cache-size">
        {stats ? `${stats.entries} saved previews, ${stats.image_files} pictures and icons, ${formatBytes(stats.size_bytes)}.` : "Loading the cache size…"}
      </p>
      <div className="row">
        {CLEANUPS.map((cleanup) => (
          <button key={cleanup.action} className="button" disabled={isBusy} onClick={() => void clean(cleanup)}>
            {cleanup.button}
          </button>
        ))}
      </div>
      <FormError message={error || loadError} />
    </div>
  );
}
