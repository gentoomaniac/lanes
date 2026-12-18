import { useSession } from "../../session";
import { parseTheme } from "../../theme/engine";
import { ThemeSection, themeName } from "../../theme/ThemeSection";
import { useAttempt, useBoard } from "../BoardContext";
import { BackgroundSection } from "./BackgroundSection";
import { CoversSection } from "./CoversSection";

/** The background, the covers switch and the colour theme of the board, for editors. */
export function AppearanceSection() {
  const { view, patchBoard } = useBoard();
  const { user } = useSession();
  const attempt = useAttempt();
  const boardTheme = parseTheme(view.board.color_theme);
  if (!user) return null;

  // Failures show as a toast, so the picker has nothing to report itself.
  const saveTheme = async (colorTheme: string) => {
    await attempt(() => patchBoard({ color_theme: colorTheme }));
    return true;
  };

  return (
    <>
      <BackgroundSection />
      <CoversSection />
      <ThemeSection
        user={user}
        legend="Colour theme of this board"
        summary={
          (boardTheme ? `This board wears the ${themeName(boardTheme)} theme.` : "This board has no theme of its own: everybody keeps their own theme.") +
          " People who turned off board themes in their settings keep theirs."
        }
        value={view.board.color_theme}
        fallback={null}
        resetLabel="None (use each person's own theme)"
        save={saveTheme}
      />
    </>
  );
}
