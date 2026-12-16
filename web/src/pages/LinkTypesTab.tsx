import { LinkTypeEditor } from "../components/LinkTypeEditor";

export function LinkTypesTab() {
  return (
    <section className="admin-section">
      <p className="hint">Global types can link cards of any board. Boards can add their own types in their settings.</p>
      <LinkTypeEditor boardId={null} />
    </section>
  );
}
