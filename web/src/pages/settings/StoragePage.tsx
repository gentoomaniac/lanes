import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router";
import { api, errorMessage } from "../../api";
import { useConfirm } from "../../components/Confirm";
import { FormError } from "../../components/FormError";
import { formatDateTime } from "../../board/dates";
import { formatBytes } from "../../formatBytes";
import { OPEN_CHAT_EVENT } from "../../notifications/NotificationBell";
import type { CleanupResult, CleanupSummary, MyFile, MyFilesPage } from "../../types";
import { OnlineOnly } from "./OnlineOnly";
import { CLEANUP_PRESET_DAYS, KIND_LABELS, cutoffAtEndOf, cutoffDaysAgo, fileKey, placeOf, toggled } from "./myFiles";
import "./storage.css";

type Sort = "size" | "date";
type Cutoff = `${number}` | "date";

const MIB = 1024 * 1024;

function Quota({ usedBytes, limitMb }: { usedBytes: number; limitMb: number }) {
  return (
    <div className="stack storage-quota">
      <p>
        <strong>{formatBytes(usedBytes)}</strong> used{limitMb > 0 ? ` of ${limitMb} MiB` : ", no limit"}
      </p>
      {limitMb > 0 && <progress value={usedBytes} max={limitMb * MIB} aria-label="Storage used" />}
    </div>
  );
}

function PlaceLink({ file }: { file: MyFile }) {
  const place = placeOf(file);
  if (place.path) return <Link to={place.path}>{place.label}</Link>;
  const channelId = place.chatChannelId;
  if (channelId) {
    return (
      <button className="link-button" onClick={() => window.dispatchEvent(new CustomEvent(OPEN_CHAT_EVENT, { detail: channelId }))}>
        {place.label}
      </button>
    );
  }
  return <span className="hint">{place.label}</span>;
}

/** What the user uploaded, with the quota on top, and the ways to free space: delete, or clean up what is old. */
function Storage() {
  const confirm = useConfirm();
  const [sort, setSort] = useState<Sort>("size");
  const [files, setFiles] = useState<MyFile[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [quota, setQuota] = useState<{ usedBytes: number; limitMb: number } | null>(null);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [isBusy, setIsBusy] = useState(false);
  const [cutoff, setCutoff] = useState<Cutoff>("90");
  const [cutoffDay, setCutoffDay] = useState("");

  const loadFirstPage = useCallback(async () => {
    try {
      const page = await api.get<MyFilesPage>(`/me/files?sort=${sort}`);
      setFiles(page.items);
      setNextCursor(page.next_cursor);
      setQuota({ usedBytes: page.storage_used_bytes, limitMb: page.storage_limit_mb });
      setSelected(new Set());
      setError("");
    } catch (e) {
      setError(errorMessage(e));
    }
  }, [sort]);
  useEffect(() => void loadFirstPage(), [loadFirstPage]);

  const loadMore = async () => {
    try {
      const page = await api.get<MyFilesPage>(`/me/files?sort=${sort}&cursor=${encodeURIComponent(nextCursor ?? "")}`);
      setFiles((current) => [...current, ...page.items]);
      setNextCursor(page.next_cursor);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  /** Runs a change, then reads the list again, so that it shows what the server now has. */
  const change = async (work: () => Promise<string>) => {
    setIsBusy(true);
    setMessage("");
    try {
      setMessage(await work());
      setError("");
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await loadFirstPage();
      setIsBusy(false);
    }
  };

  const deleteFiles = async (toDelete: MyFile[]) => {
    const size = toDelete.reduce((sum, file) => sum + file.size_bytes, 0);
    const confirmed = await confirm({
      title: toDelete.length === 1 ? "Delete file?" : `Delete ${toDelete.length} files?`,
      message: `${toDelete.length === 1 ? `"${toDelete[0].filename}"` : `${toDelete.length} files`} (${formatBytes(size)}) will be deleted. Where they were shown, a "Deleted file" note stays in their place.`,
      confirmLabel: "Delete",
      danger: true,
    });
    if (!confirmed) return;
    await change(async () => {
      // One that fails (it changed meanwhile) does not stop the others.
      let deleted = 0;
      let lastProblem = "";
      for (const file of toDelete) {
        try {
          await api.delete(`/me/files/${fileKey(file)}`);
          deleted++;
        } catch (e) {
          lastProblem = errorMessage(e);
        }
      }
      if (deleted < toDelete.length) throw new Error(`${deleted} of ${toDelete.length} deleted, ${toDelete.length - deleted} failed: ${lastProblem}`);
      return `Deleted ${deleted} ${deleted === 1 ? "file" : "files"}.`;
    });
  };

  const cutoffTime = cutoff === "date" ? cutoffAtEndOf(cutoffDay) : cutoffDaysAgo(Number(cutoff), new Date());

  const cleanUp = async () => {
    if (!cutoffTime) return;
    const query = `?before=${encodeURIComponent(cutoffTime.toISOString())}`;
    setIsBusy(true);
    setMessage("");
    let found: CleanupSummary;
    try {
      found = await api.get<CleanupSummary>(`/me/files/cleanup${query}`);
    } catch (e) {
      setError(errorMessage(e));
      return;
    } finally {
      setIsBusy(false);
    }
    if (found.count === 0) {
      setMessage(`No files you may delete were uploaded before ${formatDateTime(cutoffTime.toISOString())}.`);
      return;
    }
    const confirmed = await confirm({
      title: "Clean up old files?",
      message: `${found.count} ${found.count === 1 ? "file" : "files"} (${formatBytes(found.bytes)}) uploaded before ${formatDateTime(cutoffTime.toISOString())} will be deleted. Where they were shown, a "Deleted file" note stays in their place. Board photos that a board uses are left out; delete those one by one.`,
      confirmLabel: `Delete ${found.count} ${found.count === 1 ? "file" : "files"}`,
      danger: true,
    });
    if (!confirmed) return;
    await change(async () => {
      // The server deletes a batch at a time; go on until nothing is left, or nothing could be deleted.
      let deleted = 0;
      let freedBytes = 0;
      for (;;) {
        const run = await api.post<CleanupResult>(`/me/files/cleanup${query}`);
        deleted += run.count;
        freedBytes += run.bytes;
        if (run.remaining === 0 || run.count === 0) {
          if (run.remaining > 0) throw new Error(`Deleted ${deleted} of ${found.count} files; ${run.remaining} could not be deleted.`);
          break;
        }
        setMessage(`Deleted ${deleted} of ${found.count} files…`);
      }
      return `Deleted ${deleted} ${deleted === 1 ? "file" : "files"}, freeing ${formatBytes(freedBytes)}.`;
    });
  };

  const selectedFiles = files.filter((file) => selected.has(fileKey(file)));
  const deletable = files.filter((file) => file.can_delete);
  const areAllDeletableSelected = deletable.length > 0 && deletable.every((file) => selected.has(fileKey(file)));

  return (
    <>
      {quota && <Quota usedBytes={quota.usedBytes} limitMb={quota.limitMb} />}
      <FormError message={error} />
      {message && <p className="form-ok">{message}</p>}

      <fieldset className="storage-cleanup">
        <legend>Clean up</legend>
        <div className="row storage-cleanup-row">
          <label>
            <span>Delete my files older than</span>
            <select value={cutoff} onChange={(event) => setCutoff(event.target.value as Cutoff)}>
              {CLEANUP_PRESET_DAYS.map((days) => (
                <option key={days} value={days}>
                  {days === 365 ? "a year" : `${days} days`}
                </option>
              ))}
              <option value="date">a date…</option>
            </select>
          </label>
          {cutoff === "date" && <input type="date" aria-label="Delete files uploaded before the end of this day" value={cutoffDay} onChange={(event) => setCutoffDay(event.target.value)} />}
          <button className="button" disabled={isBusy || !cutoffTime} onClick={() => void cleanUp()}>
            Clean up…
          </button>
        </div>
      </fieldset>

      <div className="row storage-toolbar">
        <label className="row">
          <span>Sort by</span>
          <select value={sort} onChange={(event) => setSort(event.target.value as Sort)}>
            <option value="size">Largest first</option>
            <option value="date">Newest first</option>
          </select>
        </label>
        <span className="spacer" />
        {deletable.length > 0 && (
          <label className="row">
            <input
              type="checkbox"
              checked={areAllDeletableSelected}
              onChange={() => setSelected(areAllDeletableSelected ? new Set() : new Set(deletable.map(fileKey)))}
            />
            <span>Select all</span>
          </label>
        )}
        <button className="button danger" disabled={isBusy || selectedFiles.length === 0} onClick={() => void deleteFiles(selectedFiles)}>
          Delete selected{selectedFiles.length > 0 ? ` (${selectedFiles.length})` : ""}
        </button>
      </div>

      {quota && files.length === 0 && <p className="hint">You have not uploaded any files.</p>}
      <ul className="storage-files">
        {files.map((file) => (
          <li key={fileKey(file)} className="storage-file">
            <input
              type="checkbox"
              aria-label={`Select ${file.filename}`}
              disabled={!file.can_delete}
              checked={selected.has(fileKey(file))}
              onChange={() => setSelected((current) => toggled(current, fileKey(file)))}
            />
            <div className="storage-file-main">
              <span className="storage-file-name">{file.filename}</span>
              <span className="hint">
                {KIND_LABELS[file.kind]} · <PlaceLink file={file} />
              </span>
            </div>
            <div className="storage-file-meta">
              <span>{formatBytes(file.size_bytes)}</span>
              <span className="hint">{formatDateTime(file.created_at)}</span>
            </div>
            <button className="button danger" disabled={isBusy || !file.can_delete} title={file.can_delete ? undefined : "You may not delete this file where it is"} onClick={() => void deleteFiles([file])}>
              Delete
            </button>
          </li>
        ))}
      </ul>
      {nextCursor && (
        <button className="button" onClick={() => void loadMore()}>
          Show more
        </button>
      )}
    </>
  );
}

export function StoragePage() {
  return (
    <div className="stack storage-page">
      <h1>Storage</h1>
      <OnlineOnly what="Your files">
        <Storage />
      </OnlineOnly>
    </div>
  );
}
