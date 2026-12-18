import { useAttempt, useBoard } from "../BoardContext";

/** The switch that hides the covers of the board's cards, for editors. */
export function CoversSection() {
  const { view, patchBoard } = useBoard();
  const attempt = useAttempt();

  return (
    <>
      <label className="switch-row">
        <input type="checkbox" checked={view.board.show_covers} onChange={(e) => void attempt(() => patchBoard({ show_covers: e.target.checked }))} />
        Show card covers
      </label>
      <p className="hint">Hides cover images and colours on the cards of this board. Nothing is deleted.</p>
    </>
  );
}
