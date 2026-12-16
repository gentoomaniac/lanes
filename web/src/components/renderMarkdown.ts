import { Marked } from "marked";

const ESCAPES: Record<string, string> = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" };

const escapeHtml = (text: string) => text.replace(/[&<>"']/g, (character) => ESCAPES[character]);

// Raw HTML in Markdown (<h1>, <table>, <img>, <details>, ...) is shown as text: only what Markdown
// itself produces is rendered ("Markdown is enough" in docs/design.md). The sanitizer still guards
// the HTML that marked generates. After an inline <code>, <pre> or <script> tag marked stops
// escaping text and flags the tokens `escaped` (they would be output verbatim), so those are
// escaped here too; returning false leaves every other text token to marked.
const markdown = new Marked({
  async: false,
  breaks: true,
  gfm: true,
  renderer: {
    html: ({ text }) => escapeHtml(text),
    text: (token) => ("escaped" in token && token.escaped && !("tokens" in token && token.tokens) ? escapeHtml(token.text) : false),
  },
});

/** Renders Markdown to HTML (not yet sanitized). */
export function renderMarkdown(source: string): string {
  return markdown.parse(source) as string;
}
