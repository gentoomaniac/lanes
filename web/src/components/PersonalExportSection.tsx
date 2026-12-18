import { useState } from "react";
import { api } from "../api";
import { formatBytes } from "../formatBytes";
import { checkExport } from "../personalExport";
import { useAction } from "../useAction";
import { FormError } from "./FormError";

/** Hands the text to the browser as a file to save. */
function saveAsFile(file: Blob, filename: string) {
  const url = URL.createObjectURL(file);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

/**
 * "Download my data": the server streams one JSON file of what is stored about the person. It
 * needs the password confirmed recently (api.ts asks for it and retries). A file that is not
 * complete is not saved: the server ends a failed export so that it looks cut.
 */
export function PersonalExportSection() {
  const [result, setResult] = useState("");
  const { run, error, isBusy } = useAction();

  const download = async () => {
    setResult("");
    await run(async () => {
      const text = await api.postForText("/me/export");
      const checked = checkExport(text);
      if (!checked) throw new Error("The download was cut off, try again.");
      const file = new Blob([text], { type: "application/json" });
      saveAsFile(file, `lanes-export-${checked.date}.json`);
      const size = `Downloaded ${formatBytes(file.size)}.`;
      setResult(checked.truncated.length > 0 ? `${size} Some sections were cut, see the file.` : size);
    });
  };

  return (
    <fieldset id="personal-export">
      <legend>Personal data export</legend>
      <div className="stack">
        <p className="hint">Download a .json file containing your personal information. Keep it like a password: it is not encrypted.</p>
        <div>
          <button className="button" onClick={() => void download()} disabled={isBusy}>
            {isBusy ? "Preparing…" : "Download my data"}
          </button>
        </div>
        {result && (
          <p className="hint" role="status">
            {result}
          </p>
        )}
        <FormError message={error} />
      </div>
    </fieldset>
  );
}
