import { useI18n } from "../i18n";

export function Waiting({
  failed,
  retry,
}: {
  failed: boolean;
  retry: () => void;
}) {
  const { t } = useI18n();
  if (!failed) {
    return <p>{t.loading}</p>;
  }
  return (
    <div className="stack">
      <p role="alert">{t.requestFailed}</p>
      <button type="button" onClick={retry}>
        {t.retry}
      </button>
    </div>
  );
}
