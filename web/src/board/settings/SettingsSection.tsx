import type { ReactNode, RefObject } from "react";

/** One titled part of the board settings dialog. */
export function SettingsSection({ title, sectionRef, children }: { title: string; sectionRef?: RefObject<HTMLElement>; children: ReactNode }) {
  return (
    <section className="settings-section" ref={sectionRef}>
      <h3>{title}</h3>
      {children}
    </section>
  );
}
