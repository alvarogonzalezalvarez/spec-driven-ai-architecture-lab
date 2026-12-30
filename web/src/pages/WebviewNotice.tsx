import { useI18n } from "../i18n";
import { CopyLink } from "./CopyLink";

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
  return (
    <section className="stack notice">
      <p>{t.webview}</p>
      {intentLink ? (
        <a href={intentLink}>{t.openInBrowser}</a>
      ) : (
        <p>{t.openInBrowserHelp}</p>
      )}
      <CopyLink key={link} label={t.browserLink} link={link} />
    </section>
  );
}
