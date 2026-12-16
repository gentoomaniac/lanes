import { useRef } from "react";
import { api } from "../../api";
import { BackgroundPicker } from "../../components/BackgroundPicker";
import type { BackgroundPhoto, Board } from "../../types";
import { useLoad } from "../../useLoad";
import { useAttempt, useBoard } from "../BoardContext";
import { SettingsSection } from "./SettingsSection";

/** Colour, gradient or photo behind the board, for editors. */
export function BackgroundSection() {
  const { view, setView, patchBoard } = useBoard();
  const attempt = useAttempt();
  const boardId = view.board.id;
  const { data: photos, reload: loadPhotos } = useLoad<BackgroundPhoto[]>(`/boards/${boardId}/background-photos`, []);

  const changeBackground = (background: string) =>
    attempt(async () => {
      await patchBoard({ background });
      await loadPhotos(); // which photo is in use decides what can be deleted
    });

  const photoInput = useRef<HTMLInputElement>(null);
  const uploadPhoto = (file: File) =>
    attempt(async () => {
      const updated = await api.upload<Board>(`/boards/${boardId}/background-image`, file, () => {});
      setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
      await loadPhotos();
    });

  const removePhoto = (photo: BackgroundPhoto) =>
    attempt(async () => {
      await api.delete(`/background-photos/${photo.id}`);
      await loadPhotos();
    });

  return (
    <SettingsSection title="Background">
      <BackgroundPicker
        value={view.board.background}
        onChange={(background) => void changeBackground(background)}
        photos={photos}
        onRemovePhoto={(photo) => void removePhoto(photo)}
      />
      <div className="row photo-upload">
        <button className="button" onClick={() => photoInput.current?.click()}>
          Upload photo
        </button>
        <input
          ref={photoInput}
          type="file"
          accept="image/png,image/jpeg,image/gif,image/webp"
          hidden
          aria-label="Upload background photo"
          onChange={(event) => {
            const file = event.target.files?.[0];
            event.target.value = "";
            if (file) void uploadPhoto(file);
          }}
        />
      </div>
    </SettingsSection>
  );
}
