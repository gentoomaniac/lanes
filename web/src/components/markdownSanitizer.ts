import type { DOMPurify } from "dompurify";

// Exactly what `marked` (GFM, line breaks) produces. Anything else, above all forms, controls and
// styling, would let stored text draw a look-alike login form inside the trusted app.
const ALLOWED_TAGS = [
  "a", "blockquote", "br", "code", "del", "em", "h1", "h2", "h3", "h4", "h5", "h6", "hr", "img", "input",
  "li", "ol", "p", "pre", "strong", "table", "tbody", "td", "th", "thead", "tr", "ul",
];
const ALLOWED_ATTR = ["alt", "align", "checked", "disabled", "href", "src", "start", "title", "type"];

/**
 * Returns the Markdown sanitizer working on `purify`; it adds the link and checkbox rules to that instance.
 * It returns the sanitized DOM so that decorate() can work on nodes; the caller serialises once.
 */
export function markdownSanitizer(purify: DOMPurify): (html: string) => DocumentFragment {
  purify.addHook("afterSanitizeAttributes", (node) => {
    // Links in user content open in a new tab and cannot reach back to the app.
    if (node.tagName === "A") {
      node.setAttribute("target", "_blank");
      node.setAttribute("rel", "noopener noreferrer");
    }
    // The policy blocks data: images, so they would only show as broken pictures.
    if (node.tagName === "IMG" && node.getAttribute("src")?.trim().toLowerCase().startsWith("data:")) node.removeAttribute("src");
    // The only input is the checkbox of a task list item, and it is display only.
    if (node.tagName === "INPUT") {
      if (node.getAttribute("type") === "checkbox") node.setAttribute("disabled", "");
      else node.remove();
    }
  });
  return (html) => {
    const fragment = purify.sanitize(html, { ALLOWED_TAGS, ALLOWED_ATTR, ALLOW_DATA_ATTR: false, RETURN_DOM_FRAGMENT: true });
    if (!fragment) throw new Error("DOMPurify does not work in this environment");
    return fragment;
  };
}
