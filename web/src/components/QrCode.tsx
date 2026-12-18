import { useEffect, useState } from "react";
import { qrMatrix, qrPath } from "../twoFactor";

/** Modules of empty margin around the code, which scanners need (the QR standard asks for four). */
const QUIET_ZONE = 4;

/**
 * The QR code of a text, drawn here from the modules that the library works out: one SVG path of
 * squares, no markup of the library. Black on white whatever the theme, which is what scanners read.
 */
export function QrCode({ text, label }: { text: string; label: string }) {
  const [matrix, setMatrix] = useState<boolean[][] | null>(null);
  useEffect(() => {
    let isCurrent = true;
    void qrMatrix(text).then((made) => isCurrent && setMatrix(made));
    return () => {
      isCurrent = false;
    };
  }, [text]);
  if (!matrix) return <div className="qr-code" aria-hidden="true" />;
  const size = matrix.length + 2 * QUIET_ZONE;
  return (
    <svg className="qr-code" viewBox={`${-QUIET_ZONE} ${-QUIET_ZONE} ${size} ${size}`} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect x={-QUIET_ZONE} y={-QUIET_ZONE} width={size} height={size} fill="#fff" />
      <path d={qrPath(matrix)} fill="#000" />
    </svg>
  );
}
