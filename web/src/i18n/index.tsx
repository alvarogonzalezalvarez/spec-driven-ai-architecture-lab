import {
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useState,
} from "react";
import { en } from "./en";
import { es, type Messages } from "./es";

export type Language = "es" | "en";

export const languages: Language[] = ["es", "en"];

const dictionaries: Record<Language, Messages> = { es, en };

const storageKey = "language";

function asLanguage(value: string | null | undefined): Language | undefined {
  return languages.find((language) => language === value);
}

// Storage can be missing or refuse access, as in some webviews and private
// windows: the choice then lasts as long as the page.
function stored(): Language | undefined {
  try {
    return asLanguage(window.localStorage.getItem(storageKey));
  } catch {
    return undefined;
  }
}

function store(language: Language) {
  try {
    window.localStorage.setItem(storageKey, language);
  } catch {
    // Nothing to do: see stored().
  }
}

// The choice kept on the device, else the browser's preferred language if it is
// one of ours, else Spanish.
function initialLanguage(): Language {
  const preferred = navigator.language.toLowerCase().split("-")[0];
  return stored() ?? asLanguage(preferred) ?? "es";
}

type I18n = {
  language: Language;
  t: Messages;
  setLanguage: (language: Language) => void;
};

const I18nContext = createContext<I18n | null>(null);

export function I18nProvider({ children }: { children: ReactNode }) {
  const [language, setCurrent] = useState(initialLanguage);
  useEffect(() => {
    document.documentElement.lang = language;
  }, [language]);
  const setLanguage = (next: Language) => {
    store(next);
    setCurrent(next);
  };
  return (
    <I18nContext value={{ language, t: dictionaries[language], setLanguage }}>
      {children}
    </I18nContext>
  );
}

export function useI18n(): I18n {
  const i18n = useContext(I18nContext);
  if (i18n === null) {
    throw new Error("useI18n needs an I18nProvider");
  }
  return i18n;
}
