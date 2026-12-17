import { useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent } from "react";
import { api, errorMessage } from "../api";
import { CardPicker, type CardPickerHandle } from "../components/CardPicker";
import { FormError } from "../components/FormError";
import { Icon } from "../components/Icon";
import { useOnline } from "../online";
import { useSession } from "../session";
import type { SearchResult } from "../types";
import { ComposerFiles, MAX_FILES_PER_MESSAGE, type UploadingFile } from "./ChatFiles";
import { MemberPicker } from "./MemberPicker";
import { buildChip, cardToken, splitBody, userToken } from "./refs";
import { isTypingAnnouncementDue } from "./typing";
import type { ChatFile, ChatMember, ChatRefs } from "./types";

/**
 * Cleans up a file this composer uploaded. Only a draft is deleted: if a message took the file
 * meanwhile (a send whose answer got lost), it stays.
 */
function deleteDraft(fileId: string) {
  api.delete(`/chat/files/${fileId}?draft=true`).catch(() => {});
}

/** The `#` or `@` the user is typing, with the text of the editor it sits in. */
interface Trigger {
  kind: "card" | "user";
  query: string;
  node: Text;
  /** Offsets of the trigger character and of the caret in node. */
  start: number;
  end: number;
}

const TRIGGER_PATTERN = /(?:^|\s)([#@])([^\s#@]*)$/;

function findTrigger(editor: HTMLElement): Trigger | null {
  const selection = window.getSelection();
  const node = selection?.anchorNode;
  if (!selection?.isCollapsed || node?.nodeType !== Node.TEXT_NODE || !editor.contains(node)) return null;
  const end = selection.anchorOffset;
  const match = TRIGGER_PATTERN.exec((node as Text).data.slice(0, end));
  if (!match) return null;
  return { kind: match[1] === "#" ? "card" : "user", query: match[2], node: node as Text, start: end - match[2].length - 1, end };
}

/** The message text the editor shows: chips become their tokens, line breaks become newlines. */
function serialize(root: Node): string {
  let text = "";
  for (const node of root.childNodes) {
    if (node.nodeType === Node.TEXT_NODE) {
      text += (node as Text).data.replaceAll(" ", " ");
    } else if (node instanceof HTMLElement && node.dataset.ref) {
      text += node.dataset.ref;
    } else if (node instanceof HTMLBRElement) {
      text += "\n";
    } else if (node instanceof HTMLElement) {
      // Browsers wrap lines they create themselves in divs.
      if (text && !text.endsWith("\n")) text += "\n";
      text += serialize(node);
    }
  }
  return text;
}

function makeChip(part: Parameters<typeof buildChip>[0], refs: ChatRefs, meId: string): HTMLSpanElement {
  const chip = buildChip(part, refs, meId);
  chip.contentEditable = "false";
  return chip;
}

function fillEditor(editor: HTMLElement, body: string, refs: ChatRefs, meId: string) {
  const nodes: Node[] = [];
  for (const part of splitBody(body)) {
    if ("text" in part) {
      part.text.split("\n").forEach((line, index) => {
        if (index > 0) nodes.push(document.createElement("br"));
        if (line) nodes.push(document.createTextNode(line));
      });
    } else {
      nodes.push(makeChip(part, refs, meId));
    }
  }
  editor.replaceChildren(...nodes);
}

function moveCaretToEnd(editor: HTMLElement) {
  const selection = window.getSelection();
  selection?.selectAllChildren(editor);
  selection?.collapseToEnd();
}

interface ChatComposerProps {
  /** The channel files are uploaded to. */
  channelId: string;
  /** The people `@` offers. */
  members: ChatMember[];
  placeholder: string;
  /** A message to edit; refs give its chips their titles, files are the ones it already has. */
  initial?: { body: string; refs: ChatRefs; files: ChatFile[] };
  autoFocus?: boolean;
  /**
   * Sends the text with the ids of the files uploaded meanwhile; either may be empty, not both. It
   * rejects only when the message was not created or changed: whatever it does after that (a
   * reload) must not throw, or the files would be taken for unsent ones.
   */
  onSubmit: (body: string, fileIds: string[]) => Promise<void>;
  /** Called while the user types, at most every few seconds. */
  onTyping?: () => void;
  /** Called when a file the edited message already had was removed from it (that is done at once). */
  onFileRemoved?: (file: ChatFile) => void;
  /** Shows a cancel button and makes Escape cancel. */
  onCancel?: () => void;
}

/**
 * The message editor. Enter sends and Shift+Enter starts a new line. `#` offers cards (search)
 * and `@` the members of the channel; the choice becomes a chip in the text and is stored as
 * #card:<id> / @user:<id>. It is a contenteditable element because a textarea cannot hold chips.
 * Files (button, paste, drop) are uploaded as drafts at once and belong to the message when it
 * is sent.
 */
export function ChatComposer({ channelId, members, placeholder, initial, autoFocus, onSubmit, onTyping, onFileRemoved, onCancel }: ChatComposerProps) {
  const { user } = useSession();
  const meId = user?.id ?? "";
  const editorRef = useRef<HTMLDivElement>(null);
  const pickerRef = useRef<CardPickerHandle>(null);
  const [trigger, setTrigger] = useState<Trigger | null>(null);
  const [isEmpty, setIsEmpty] = useState(!initial);
  const [isSending, setIsSending] = useState(false);
  const { isOffline } = useOnline();
  const [error, setError] = useState("");
  const [files, setFiles] = useState<ChatFile[]>(initial?.files ?? []);
  const [uploading, setUploading] = useState<UploadingFile[]>([]);
  const fileInputRef = useRef<HTMLInputElement>(null);
  // Files the edited message had before: they are not sent again.
  const keptFileIds = useRef(new Set(initial?.files.map((file) => file.id)));
  // Uploaded files no message has taken yet. Whatever is left when the composer goes away is
  // deleted, so that abandoned drafts do not count against the quota and the limit of unsent files.
  const unsentFileIds = useRef(new Set<string>());
  const isMounted = useRef(true);
  // The state the limit of files is checked against, which a second drop must not see stale.
  const filesRef = useRef(files);
  const uploadsInFlight = useRef(0);
  const nextUploadId = useRef(0);

  useEffect(() => {
    isMounted.current = true;
    const unsentIds = unsentFileIds.current;
    return () => {
      isMounted.current = false;
      for (const fileId of unsentIds) deleteDraft(fileId);
    };
  }, []);

  const changeFiles = (change: (current: ChatFile[]) => ChatFile[]) => {
    filesRef.current = change(filesRef.current);
    if (isMounted.current) setFiles(filesRef.current);
  };

  useLayoutEffect(() => {
    const editor = editorRef.current!;
    if (initial) fillEditor(editor, initial.body, initial.refs, meId);
    if (autoFocus) {
      editor.focus();
      moveCaretToEnd(editor);
    }
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- only the first render sets the text up; later changes belong to the user
  }, []);

  const lastTypingAnnouncementMs = useRef<number | null>(null);

  const updateState = () => {
    const editor = editorRef.current!;
    setIsEmpty(serialize(editor).trim() === "");
    setTrigger(findTrigger(editor));
  };

  const onInput = () => {
    updateState();
    const isTyping = serialize(editorRef.current!).trim() !== "";
    if (onTyping && isTyping && isTypingAnnouncementDue(lastTypingAnnouncementMs.current, Date.now())) {
      lastTypingAnnouncementMs.current = Date.now();
      onTyping();
    }
  };

  const insertChip = (part: Parameters<typeof buildChip>[0], refs: ChatRefs) => {
    if (!trigger) return;
    const range = document.createRange();
    range.setStart(trigger.node, trigger.start);
    range.setEnd(trigger.node, trigger.end);
    range.deleteContents();
    const chip = makeChip(part, refs, meId);
    const space = document.createTextNode(" ");
    range.insertNode(space);
    range.insertNode(chip);
    const selection = window.getSelection();
    selection?.collapse(space, 1);
    setTrigger(null);
    setIsEmpty(false);
  };

  const pickCard = (card: SearchResult) =>
    insertChip({ kind: "card", id: card.id, token: cardToken(card.id) }, { cards: { [card.id]: { number: card.number, ref: card.ref, title: card.title, board_id: card.board_id } }, users: {} });

  const pickMember = (member: ChatMember) =>
    insertChip({ kind: "user", id: member.id, token: userToken(member.id) }, { cards: {}, users: { [member.id]: { name: member.name, avatar_color: member.avatar_color, avatar_url: member.avatar_url, bot: member.bot } } });

  const uploadFile = async (file: File) => {
    const uploadId = nextUploadId.current++;
    const setPercent = (percent: number) =>
      isMounted.current && setUploading((current) => current.map((upload) => (upload.id === uploadId ? { ...upload, percent } : upload)));
    uploadsInFlight.current++;
    setUploading((current) => [...current, { id: uploadId, name: file.name, percent: 0 }]);
    try {
      const uploaded = await api.upload<ChatFile>(`/chat/channels/${channelId}/files`, file, (fraction) => setPercent(Math.round(fraction * 100)));
      if (isMounted.current) {
        unsentFileIds.current.add(uploaded.id);
        changeFiles((current) => [...current, uploaded]);
      } else {
        // The composer went away while this was on its way.
        deleteDraft(uploaded.id);
      }
    } catch (problem) {
      if (isMounted.current) setError(errorMessage(problem));
    } finally {
      uploadsInFlight.current--;
      if (isMounted.current) setUploading((current) => current.filter((upload) => upload.id !== uploadId));
    }
  };

  const uploadFiles = (picked: File[]) => {
    setError("");
    const room = Math.max(0, MAX_FILES_PER_MESSAGE - filesRef.current.length - uploadsInFlight.current);
    if (picked.length > room) setError(`A message has at most ${MAX_FILES_PER_MESSAGE} files.`);
    // uploadFile counts itself in before its first await, so a second drop sees the places these take.
    for (const file of picked.slice(0, room)) void uploadFile(file);
  };

  // Taking a file out of an edited message deletes it at once; Cancel does not bring it back.
  const removeFile = async (file: ChatFile) => {
    if (isSending) return;
    setError("");
    try {
      // A file of the edited message is really deleted; the others only while they are drafts.
      await api.delete(`/chat/files/${file.id}${keptFileIds.current.has(file.id) ? "" : "?draft=true"}`);
      unsentFileIds.current.delete(file.id);
      changeFiles((current) => current.filter((existing) => existing.id !== file.id));
      if (keptFileIds.current.delete(file.id)) onFileRemoved?.(file);
    } catch (problem) {
      if (isMounted.current) setError(errorMessage(problem));
    }
  };

  const hasContent = !isEmpty || files.length > 0;

  const submit = async () => {
    const editor = editorRef.current!;
    const body = serialize(editor).trim();
    if (!hasContent || uploading.length > 0 || isSending) return;
    setIsSending(true);
    setError("");
    // The request may be on its way when the composer goes away; its files are the message's from
    // the moment it is sent, so the cleanup on unmount must not touch them.
    const sentFileIds = files.filter((file) => !keptFileIds.current.has(file.id)).map((file) => file.id);
    sentFileIds.forEach((fileId) => unsentFileIds.current.delete(fileId));
    try {
      await onSubmit(body, sentFileIds);
      editor.replaceChildren();
      setIsEmpty(true);
      changeFiles(() => []);
    } catch (problem) {
      // The message was not created, so the files are unsent drafts again.
      sentFileIds.forEach((fileId) => unsentFileIds.current.add(fileId));
      setError(errorMessage(problem));
    } finally {
      setIsSending(false);
    }
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.nativeEvent.isComposing) return;
    if (trigger) {
      if (event.key === "Escape") {
        event.preventDefault();
        setTrigger(null);
        return;
      }
      if (pickerRef.current?.handleKeyDown(event)) {
        event.preventDefault();
        return;
      }
    }
    if (event.key === "Enter" && event.shiftKey) {
      event.preventDefault();
      document.execCommand("insertLineBreak");
    } else if (event.key === "Enter") {
      event.preventDefault();
      void submit();
    } else if (event.key === "Escape" && onCancel) {
      onCancel();
    }
  };

  // Pasted formatting would bring markup into the editor that serialize does not know. Files
  // (a screenshot) are uploaded instead.
  const onPaste = (event: ClipboardEvent) => {
    event.preventDefault();
    // Both are taken when the clipboard has both: the text is pasted and the files uploaded.
    const text = event.clipboardData.getData("text/plain");
    if (text) document.execCommand("insertText", false, text);
    if (event.clipboardData.files.length > 0) uploadFiles([...event.clipboardData.files]);
  };

  const onDragOver = (event: DragEvent) => {
    if (event.dataTransfer.types.includes("Files")) event.preventDefault();
  };

  const onDrop = (event: DragEvent) => {
    if (event.dataTransfer.files.length === 0) return;
    event.preventDefault();
    uploadFiles([...event.dataTransfer.files]);
  };

  return (
    <div className="chat-composer" onDragOver={onDragOver} onDrop={onDrop}>
      {trigger && (
        <div className="chat-picker">
          {trigger.kind === "card" ? (
            <CardPicker ref={pickerRef} query={trigger.query} onPick={pickCard} />
          ) : (
            <MemberPicker ref={pickerRef} members={members} query={trigger.query} onPick={pickMember} />
          )}
        </div>
      )}
      <div
        ref={editorRef}
        className={`chat-editor ${isEmpty ? "is-empty" : ""}`}
        contentEditable={!isSending && !isOffline}
        role="textbox"
        aria-multiline="true"
        aria-label={placeholder}
        data-placeholder={isOffline ? "Offline" : placeholder}
        onInput={onInput}
        onKeyUp={(event) => event.key.startsWith("Arrow") && updateState()}
        onClick={updateState}
        onKeyDown={onKeyDown}
        onPaste={onPaste}
        suppressContentEditableWarning
      />
      <ComposerFiles files={files} uploading={uploading} isLocked={isSending} onRemove={(file) => void removeFile(file)} />
      <FormError message={error} />
      <div className="chat-composer-actions">
        <input
          ref={fileInputRef}
          type="file"
          multiple
          hidden
          aria-label="Upload files"
          onChange={(event) => {
            uploadFiles([...(event.target.files ?? [])]);
            event.target.value = "";
          }}
        />
        <button
          type="button"
          className="icon-button"
          title="Attach files"
          aria-label="Attach files"
          disabled={isOffline || files.length + uploading.length >= MAX_FILES_PER_MESSAGE}
          onClick={() => fileInputRef.current?.click()}
        >
          <Icon name="attachment" />
        </button>
        <span className="chat-composer-hint">Enter sends · Shift+Enter new line · # card · @ person</span>
        {onCancel && (
          <button type="button" className="button" onClick={onCancel}>
            Cancel
          </button>
        )}
        <button type="button" className="button primary" disabled={!hasContent || uploading.length > 0 || isSending || isOffline} onClick={() => void submit()}>
          {initial ? "Save" : "Send"}
        </button>
      </div>
    </div>
  );
}
