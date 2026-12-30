import { useQueryClient } from "@tanstack/react-query";
import { useI18n } from "../i18n";
import { viewerKey } from "../session";

// What the page shows about the caller is from before a refresh that failed.
export function Outdated() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  return (
    <div className="stack">
      <p role="alert">{t.refreshFailed}</p>
      <button
        type="button"
        onClick={() => queryClient.invalidateQueries({ queryKey: viewerKey })}
      >
        {t.retry}
      </button>
    </div>
  );
}
