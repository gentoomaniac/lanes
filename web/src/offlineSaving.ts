// Whether this device keeps what the user read, so that it can be read offline (see "Offline
// reading" in docs/design.md). It is a choice per device: on by default in an installed app, off in a
// browser tab, where the computer may be shared.

const STORAGE_KEY = "lanes-offline-saving";
const WORKER_ANSWER_TIMEOUT_MS = 2000;
const SAVED_CACHES = ["lanes-data", "lanes-images"];

// The choice lives here first: storing it may fail, and the switch must show what is in force.
let choice: boolean | null = null;
// Set when the worker did not confirm who is logged in: nothing is saved until it does.
let isWorkerUnconfirmed = false;
let lastOperationId = 0;

export function isOfflineSavingOn(): boolean {
  if (isWorkerUnconfirmed) return false;
  if (choice !== null) return choice;
  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    if (stored) return stored === "on";
  } catch {
    // no storage: fall back to the default
  }
  return window.matchMedia("(display-mode: standalone)").matches;
}

/** Returns false when the choice could not be stored: it then holds until the page closes. */
export function setOfflineSaving(isOn: boolean): boolean {
  choice = isOn;
  try {
    localStorage.setItem(STORAGE_KEY, isOn ? "on" : "off");
    return true;
  } catch {
    return false;
  }
}

/** The page can empty the saved data itself, also when the worker cannot be reached. */
async function deleteSavedData() {
  if ("caches" in window) await Promise.all(SAVED_CACHES.map((name) => caches.delete(name)));
}

/** Sends the message to the service worker and resolves whether it answered in time (false also without a worker). */
export async function askWorker(message: object): Promise<boolean> {
  const worker = navigator.serviceWorker?.controller;
  if (!worker) return false;
  const channel = new MessageChannel();
  const isAnswered = new Promise<boolean>((resolve) => {
    channel.port1.onmessage = () => resolve(true);
    setTimeout(() => resolve(false), WORKER_ANSWER_TIMEOUT_MS);
  });
  worker.postMessage(message, [channel.port2]);
  return isAnswered;
}

/**
 * Tells the service worker who is logged in (null: nobody) and whether to save; it deletes what it
 * saved for anyone else. Resolves once the worker has acted, so that a login can wait for it before
 * the first board is read. If the worker does not answer, the page fails closed: it deletes the
 * saved data itself (a logout, a 401), saves nothing until the worker answers, and sends a newer
 * message that switches saving off, so that the one it gave up on cannot switch it on late.
 * Without a service worker there is nothing to save, so nothing to tell, unless somebody leaves.
 */
export async function syncWorker(userId: string | null): Promise<void> {
  const nextOperationId = () => (lastOperationId = Math.max(lastOperationId + 1, Date.now()));
  const isAnswered = await askWorker({ type: "identity", userId, isSaving: isOfflineSavingOn(), operationId: nextOperationId() });
  if (!navigator.serviceWorker?.controller) {
    if (userId === null) await deleteSavedData();
    return;
  }
  isWorkerUnconfirmed = !isAnswered;
  if (isAnswered) return;
  navigator.serviceWorker.controller.postMessage({ type: "identity", userId, isSaving: false, operationId: nextOperationId() });
  if (userId === null) await deleteSavedData();
}

/**
 * Has the worker delete the saved copies of boards the user cannot open any more (it asks the
 * server). Called when the app starts online and when it comes back online; a worker that cannot
 * be reached or a failed check leaves the saved boards for the next time.
 */
export async function dropSavedBoardsWithoutAccess(): Promise<void> {
  await askWorker({ type: "check-board-access" });
}

/** Has the worker delete everything it saved for these boards, because the server said access ended. */
export async function forgetSavedBoards(boardIds: string[]): Promise<void> {
  await askWorker({ type: "forget-boards", boardIds });
}
