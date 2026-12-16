import { useAttempt, useBoard } from "../BoardContext";

/** The switch that turns link previews off for the whole board. */
export function LinkPreviewsSection() {
  const { view, patchBoard, reload } = useBoard();
  const attempt = useAttempt();

  return (
    <>
      <label className="switch-row">
        <input
          type="checkbox"
          checked={view.board.link_previews_enabled}
          onChange={(e) =>
            void attempt(async () => {
              await patchBoard({ link_previews_enabled: e.target.checked });
              // The cards on the board still carry the previews that were deleted (or none yet).
              await reload();
            })
          }
        />
        Show link previews on cards
      </label>
      <p className="hint">Cards that link to a web page show its picture, title and site. Turning this off for the board hides them at once and deletes the saved previews in the background.</p>
    </>
  );
}
