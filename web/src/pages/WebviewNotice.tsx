import { useState } from "react";
import { useI18n } from "../i18n";

// The way out of a webview (spec 02, "Embedded webviews"). The server gives the
// links; only Android has one that opens the browser by itself.
export function WebviewNotice({
  link,
  intentLink,
}: {
  link: string;
  intentLink: string;
}) {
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
    <section className="stack notice">
      <p>{t.webview}</p>
      {intentLink ? (
        <a href={intentLink}>{t.openInBrowser}</a>
      ) : (
        <p>{t.openInBrowserHelp}</p>
      )}
      <label className="stack">
        {t.browserLink}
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
    </section>
  );
}
