import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import type { Visibility } from "../types";
import { Dialog } from "./Dialog";
import { FormError } from "./FormError";
import { useCancelOnEscape } from "./useCancelOnEscape";

/** Widening goes members -> instance -> world. */
const REACH: Record<Visibility, number> = { members: 0, instance: 1, world: 2 };

interface Wording {
  message: string;
  confirmLabel: string;
}

const WIDENING: Partial<Record<Visibility, Wording>> = {
  instance: {
    message: "Everyone with an account on this instance can see this board, its cards, comments and attachments.",
    confirmLabel: "Show to everyone on this instance",
  },
  world: {
    message: "Anyone with the link can see this board, its cards, comments and attachments without logging in.",
    confirmLabel: "Make public",
  },
};

const NARROWING: Partial<Record<Visibility, Wording>> = {
  instance: {
    message: "People without an account on this instance will no longer see this board.",
    confirmLabel: "Limit to this instance",
  },
  members: {
    message: "People on this instance who aren't members will no longer see this board.",
    confirmLabel: "Limit to members",
  },
};

interface Props {
  board: { title: string; visibility: Visibility };
  next: Visibility;
  /** Does the change; a thrown error stays in the dialog. */
  onConfirm: () => Promise<void>;
  onCancel: () => void;
}

/**
 * Asks before the visibility of a board changes, in GitHub's style: widening needs the board's
 * title typed, making it public also the password, which the server wants confirmed shortly
 * before the change. The title is a guard against mis-clicks; the password is enforced by the server.
 */
export function ConfirmVisibilityDialog({ board, next, onConfirm, onCancel }: Props) {
  const isWidening = REACH[next] > REACH[board.visibility];
  const { message, confirmLabel } = (isWidening ? WIDENING : NARROWING)[next]!;
  const needsPassword = next === "world";
  const [typedTitle, setTypedTitle] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [isSubmitting, setIsSubmitting] = useState(false);
  const isConfirmable = (!isWidening || typedTitle === board.title) && (!needsPassword || password !== "");

  useCancelOnEscape(onCancel);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!isConfirmable || isSubmitting) return;
    setIsSubmitting(true);
    setError("");
    try {
      if (needsPassword) await api.post("/me/sudo", { password });
      await onConfirm();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setIsSubmitting(false);
    }
  };

  return (
    <Dialog title="Change board visibility" onClose={onCancel} role="alertdialog" className="confirm-dialog">
      <form className="dialog-body stack" onSubmit={submit}>
        <h2>Change board visibility</h2>
        <p>{message}</p>
        {isWidening && (
          <label>
            <span>
              Type <strong>{board.title}</strong> to confirm
            </span>
            <input aria-label="Board title" value={typedTitle} onChange={(e) => setTypedTitle(e.target.value)} autoFocus autoComplete="off" />
          </label>
        )}
        {needsPassword && (
          <label>
            Your password
            <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" />
          </label>
        )}
        <FormError message={error} />
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onCancel}>
            Cancel
          </button>
          <button className={`button ${isWidening ? "danger-solid" : "primary"}`} disabled={!isConfirmable || isSubmitting} autoFocus={!isWidening}>
            {confirmLabel}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
