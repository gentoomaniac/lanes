// The personal data export is a file the server streams; a download that was cut can still be
// text. The last member of a good file is meta with complete: true, which a cut file lacks.

export interface ExportCheck {
  /** The sections that were cut at their row cap. */
  truncated: string[];
  /** The UTC date the server named the file after. */
  date: string;
}

/** What a finished export says about itself, or null for text that is no complete export. */
export function checkExport(text: string): ExportCheck | null {
  try {
    const file = JSON.parse(text) as { format?: unknown; exported_at?: unknown; meta?: { complete?: unknown; truncated?: unknown } };
    if (file.format !== "lanes-personal-export" || file.meta?.complete !== true || typeof file.exported_at !== "string") return null;
    return { truncated: Array.isArray(file.meta.truncated) ? file.meta.truncated.map(String) : [], date: file.exported_at.slice(0, 10) };
  } catch {
    return null;
  }
}
