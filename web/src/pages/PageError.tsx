import { useI18n } from "../i18n";

// What a render error shows, instead of the router's own English text. The
// error itself is not rendered.
export function PageError() {
  const { t } = useI18n();
  return <p role="alert">{t.pageFailed}</p>;
}
