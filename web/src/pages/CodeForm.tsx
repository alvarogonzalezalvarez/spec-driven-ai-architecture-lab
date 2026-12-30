import { Code, ConnectError } from "@connectrpc/connect";
import type { FormEvent } from "react";
import { useI18n } from "../i18n";

export function failedWith(error: Error | null, code: Code) {
  return error !== null && ConnectError.from(error).code === code;
}

// The field for a code that was mailed, and why the last check of it failed.
export function CodeForm({
  code,
  onChange,
  onCheck,
  disabled,
  error,
}: {
  code: string;
  onChange: (code: string) => void;
  onCheck: (code: string) => void;
  disabled: boolean;
  error: Error | null;
}) {
  const { t } = useI18n();
  const check = (event: FormEvent) => {
    event.preventDefault();
    onCheck(code.trim());
  };
  return (
    <form onSubmit={check}>
      <label className="stack">
        {t.code}
        <input
          inputMode="numeric"
          autoComplete="one-time-code"
          required
          maxLength={8}
          value={code}
          onChange={(event) => onChange(event.target.value)}
        />
      </label>
      <button type="submit" disabled={disabled}>
        {t.verify}
      </button>
      {error && (
        <p role="alert">
          {failedWith(error, Code.InvalidArgument)
            ? t.invalidCode
            : t.requestFailed}
        </p>
      )}
    </form>
  );
}
