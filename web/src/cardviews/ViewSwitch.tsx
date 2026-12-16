import { Icon, type IconName } from "../components/Icon";

interface Option<T extends string> {
  value: T;
  label: string;
  /** With an icon, phones show the icon alone. */
  icon?: IconName;
}

/** A row of buttons of which one is on, in the style of the board header buttons. */
export function ViewSwitch<T extends string>({ label, options, value, onChange }: { label: string; options: Option<T>[]; value: T; onChange: (value: T) => void }) {
  return (
    <div className="view-switch" role="group" aria-label={label}>
      {options.map((option) => (
        <button key={option.value} className={`board-button ${value === option.value ? "active" : ""}`} aria-pressed={value === option.value} title={option.label} onClick={() => onChange(option.value)}>
          {option.icon && <Icon name={option.icon} size={16} />}
          <span className={option.icon ? "board-button-label" : undefined}>{option.label}</span>
        </button>
      ))}
    </div>
  );
}
