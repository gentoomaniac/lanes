import type { ReactNode } from "react";
import { Navigate, useLocation } from "react-router";
import { LinkTypeEditor } from "../components/LinkTypeEditor";
import { boardPath, boardSettingsPath, type SettingsSection } from "../pages/settings/sections";
import { SettingsShell } from "../pages/settings/SettingsShell";
import { useBoard } from "./BoardContext";
import { LabelList } from "./LabelList";
import { ActivitySection } from "./settings/ActivitySection";
import { ArchiveSection } from "./settings/ArchiveSection";
import { AppearanceSection } from "./settings/AppearanceSection";
import { DangerSection } from "./settings/DangerSection";
import { LinkPreviewsSection } from "./settings/LinkPreviewsSection";
import { OwnerSection } from "./settings/OwnerSection";
import { PeopleSection, TeamsSection } from "./settings/PeopleSection";
import { SlugSection } from "./settings/SlugSection";
import "./board-settings.css";

/** The /b/<id>/settings/<page> pages: the settings of the open board, one page per sidebar entry. */
export function BoardSettingsPage() {
  const { view, canEdit } = useBoard();
  const { pathname } = useLocation();
  const boardId = view.board.id;

  // A reader has no board menu, so there is nothing to open for them.
  if (view.my_role === "reader") return <Navigate to={boardPath(boardId)} replace />;

  const pages: { slug: string; label: string; content: ReactNode }[] = [
    ...(canEdit ? [{ slug: "background", label: "Appearance", content: <AppearanceSection /> }] : []),
    {
      slug: "owner",
      label: "Owner and visibility",
      content: (
        <>
          <OwnerSection />
          <SlugSection />
        </>
      ),
    },
    {
      slug: "people",
      label: "People and teams",
      content: (
        <>
          <PeopleSection />
          <TeamsSection />
        </>
      ),
    },
    { slug: "labels", label: "Labels", content: <LabelList /> },
    ...(canEdit
      ? [
          {
            slug: "link-types",
            label: "Link types",
            content: (
              <>
                <p className="hint">Only cards of this board can be linked with these. The global types are set by instance admins.</p>
                <LinkTypeEditor boardId={boardId} />
              </>
            ),
          },
        ]
      : []),
    ...(canEdit ? [{ slug: "link-previews", label: "Link previews", content: <LinkPreviewsSection /> }] : []),
    { slug: "archive", label: "Archive", content: <ArchiveSection /> },
    { slug: "activity", label: "Activity", content: <ActivitySection /> },
    { slug: "danger", label: "Danger zone", content: <DangerSection /> },
  ];
  const sections: SettingsSection[] = [
    { id: "board", title: "Board settings", items: pages.map(({ slug, label }) => ({ path: boardSettingsPath(boardId, slug), label })) },
  ];

  // /settings alone, or a page this role does not have, opens the first one.
  const page = pages.find(({ slug }) => boardSettingsPath(boardId, slug) === pathname);
  if (!page) return <Navigate to={sections[0].items[0].path} replace />;

  return (
    <SettingsShell sections={sections} closeTo={boardPath(boardId)} closeLabel="Close board settings" fallbackTitle="Board settings">
      <div className="stack">
        <h1>{page.label}</h1>
        {page.content}
      </div>
    </SettingsShell>
  );
}
