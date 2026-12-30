import { useState } from "react";
import { useI18n } from "../i18n";

// A link to read and copy. Give it the link as key: "copied" is about one.
export function CopyLink({ label, link }: { label: string; link: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(link);
      setCopied(true);
    } catch {
      // Some webviews refuse: the link stays on the page to copy by hand.
    }
  };
  return (
    <>
      <label className="stack">
        {label}
        <input
          readOnly
          value={link}
          onFocus={(event) => event.target.select()}
        />
      </label>
      <button type="button" onClick={copy}>
        {t.copyLink}
      </button>
      {copied && <p role="status">{t.copied}</p>}
    </>
  );
}
