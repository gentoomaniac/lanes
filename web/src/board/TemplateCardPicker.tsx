import { Popover } from "../components/Popover";
import type { CardSummary } from "../types";

interface TemplateCardPickerProps {
  /** The template cards of the board. */
  templates: CardSummary[];
  onPick: (template: CardSummary) => void;
}

/** "From template…" below a list: a menu of the board's template cards, which makes a copy of the one picked. */
export function TemplateCardPicker({ templates, onPick }: TemplateCardPickerProps) {
  if (templates.length === 0) return null;
  return (
    <Popover button="From template…" buttonClassName="composer-open" title="Add a card from a template">
      {(close) => (
        <div className="menu">
          {templates.map((template) => (
            <button
              key={template.id}
              className="menu-item"
              onClick={() => {
                close();
                onPick(template);
              }}
            >
              {template.title}
            </button>
          ))}
        </div>
      )}
    </Popover>
  );
}
