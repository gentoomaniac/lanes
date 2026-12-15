import { backgroundStyle, COLOR_BACKGROUNDS, GRADIENT_BACKGROUNDS } from "../backgrounds";
import type { BackgroundPhoto } from "../types";

interface BackgroundPickerProps {
  value: string;
  onChange: (background: string) => void;
  /** The photo library of the board's owner, shown as tiles after the colours and gradients. */
  photos?: BackgroundPhoto[];
  /** Offered on the tiles of photos that the person may delete and that no board uses. */
  onRemovePhoto?: (photo: BackgroundPhoto) => void;
}

export function BackgroundPicker({ value, onChange, photos = [], onRemovePhoto }: BackgroundPickerProps) {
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
      {photos.length > 0 && <span className="swatches-heading">Photos</span>}
      {photos.map((photo) => {
        const option = `image:${photo.id}`;
        return (
          <span key={photo.id} className="swatch-photo">
            <button
              type="button"
              className={`swatch ${option === value ? "selected" : ""}`}
              title={photo.filename}
              aria-label={`Background photo ${photo.filename}`}
              aria-pressed={option === value}
              onClick={() => onChange(option)}
            >
              <img src={`/api/background-photos/${photo.id}`} alt="" loading="lazy" decoding="async" draggable={false} />
            </button>
            {onRemovePhoto && photo.can_delete && option !== value && (
              <button type="button" className="swatch-remove" title={`Remove ${photo.filename}`} aria-label={`Remove photo ${photo.filename}`} onClick={() => onRemovePhoto(photo)}>
                ×
              </button>
            )}
          </span>
        );
      })}
    </div>
  );
}
