import { Link } from "@tanstack/react-router";
import { useI18n } from "../i18n";

export function NotFound() {
  const { t } = useI18n();
  return (
    <>
      <p>{t.notFound}</p>
      <Link to="/">{t.backHome}</Link>
    </>
  );
}
