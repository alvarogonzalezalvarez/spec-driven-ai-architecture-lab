// Spanish is the fallback language, and its keys are what every other
// dictionary must have (spec 02, "Languages").
export const es = {
  language: "Idioma",
  signOut: "Cerrar sesión",
  signOutFailed: "No se ha podido cerrar la sesión. Inténtalo de nuevo.",
  greeting: (name: string) => `Hola, ${name}`,
  family: (name: string) => `Familia: ${name}`,
  pageFailed: "Algo ha fallado. Recarga la página.",
  notFound: "Esta página no existe.",
  backHome: "Volver al inicio",
};

export type Messages = typeof es;
