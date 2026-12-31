import type { ReactNode } from "react";
import { Navigate, useParams } from "react-router";
import { LinkTypeEditor } from "../components/LinkTypeEditor";
import type { SettingsSection } from "../pages/settings/sections";
import { SettingsShell } from "../pages/settings/SettingsShell";
import { useBoard } from "./BoardContext";
import { boardPath, boardSettingsPath } from "./paths";
import { LabelList } from "./LabelList";
import { ActivitySection } from "./settings/ActivitySection";
import { ArchiveSection } from "./settings/ArchiveSection";
import { AppearanceSection } from "./settings/AppearanceSection";
import { DangerSection } from "./settings/DangerSection";
import { LinkPreviewsSection } from "./settings/LinkPreviewsSection";
import { LogSection } from "./settings/LogSection";
import { OwnerSection } from "./settings/OwnerSection";
import { PeopleSection, TeamsSection } from "./settings/PeopleSection";
import { SlugSection } from "./settings/SlugSection";
import "./board-settings.css";

/** The /b/<slug>/settings/<page> pages: the settings of the open board, one page per sidebar entry. */
export function BoardSettingsPage() {
  const { view, canEdit } = useBoard();
  // Matched by the section alone: the address may still be an id, an old slug or in lower case.
  const { page: section } = useParams();
  const { board } = view;

  // A reader has no board menu, so there is nothing to open for them.
  if (view.my_role === "reader") return <Navigate to={boardPath(board, view.my_role)} replace />;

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
                <LinkTypeEditor boardId={board.id} />
              </>
            ),
          },
        ]
      : []),
    ...(canEdit ? [{ slug: "link-previews", label: "Link previews", content: <LinkPreviewsSection /> }] : []),
    { slug: "archive", label: "Archive", content: <ArchiveSection /> },
    { slug: "activity", label: "Activity", content: <ActivitySection /> },
    ...(view.can_see_log ? [{ slug: "log", label: "Log", content: <LogSection /> }] : []),
    { slug: "danger", label: "Danger zone", content: <DangerSection /> },
  ];
  const sections: SettingsSection[] = [
    { id: "board", title: "Board settings", items: pages.map(({ slug, label }) => ({ path: boardSettingsPath(board, view.my_role, slug), label })) },
  ];

  // /settings alone, or a page this role does not have, opens the first one.
  const page = pages.find(({ slug }) => slug === section);
  if (!page) return <Navigate to={sections[0].items[0].path} replace />;

  return (
    <SettingsShell sections={sections} closeTo={boardPath(board, view.my_role)} closeLabel="Close board settings" fallbackTitle="Board settings">
      <div className="stack">
        <h1>{page.label}</h1>
        {page.content}
      </div>
    </SettingsShell>
  );
}
