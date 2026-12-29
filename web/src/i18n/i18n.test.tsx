import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderAt, viewer } from "../testing";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.localStorage.clear();
});

function prefer(language: string) {
  vi.spyOn(window.navigator, "language", "get").mockReturnValue(language);
}

describe("02AC48 languages", () => {
  it.each([
    { preferred: "en-US", button: "Sign out", lang: "en" },
    { preferred: "es-ES", button: "Cerrar sesión", lang: "es" },
    { preferred: "fr-FR", button: "Cerrar sesión", lang: "es" },
  ])(
    "02AC48 a browser that prefers $preferred",
    async ({ preferred, button, lang }) => {
      prefer(preferred);
      renderAt("/", { getViewer: viewer });

      await screen.findByRole("button", { name: button });
      expect(document.documentElement.lang).toBe(lang);
    },
  );

  it("02AC48 the switch changes the page and survives a reload", async () => {
    prefer("es-ES");
    renderAt("/", { getViewer: viewer });
    await screen.findByRole("button", { name: "Cerrar sesión" });

    fireEvent.click(screen.getByRole("button", { name: "EN" }));
    await screen.findByRole("button", { name: "Sign out" });
    expect(screen.getByText("Family: The Lees")).toBeDefined();

    // A reload mounts the app again over the same storage.
    cleanup();
    renderAt("/", { getViewer: viewer });
    await screen.findByRole("button", { name: "Sign out" });
  });

  it("02AC48 works when the device refuses storage", async () => {
    prefer("en-GB");
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("denied");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("denied");
    });
    renderAt("/", { getViewer: viewer });
    await screen.findByRole("button", { name: "Sign out" });

    fireEvent.click(screen.getByRole("button", { name: "ES" }));
    await screen.findByRole("button", { name: "Cerrar sesión" });
  });
});
