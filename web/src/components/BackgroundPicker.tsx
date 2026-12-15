import { backgroundStyle, COLOR_BACKGROUNDS, GRADIENT_BACKGROUNDS } from "../backgrounds";

interface BackgroundPickerProps {
  value: string;
  onChange: (background: string) => void;
}

export function BackgroundPicker({ value, onChange }: BackgroundPickerProps) {
  const options = [...COLOR_BACKGROUNDS.map((color) => `color:${color}`), ...Object.keys(GRADIENT_BACKGROUNDS).map((name) => `gradient:${name}`)];
  return (
    <div className="swatches">
      {options.map((option) => (
        <button
          key={option}
          type="button"
          className={`swatch ${option === value ? "selected" : ""}`}
          style={backgroundStyle(option)}
          aria-label={`Background ${option.replace(":", " ")}`}
          onClick={() => onChange(option)}
        />
      ))}
    </div>
  );
}
