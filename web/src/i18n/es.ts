// Spanish is the fallback language, and its keys are what every other
// dictionary must have (spec 02, "Languages").
export const es = {
  language: "Idioma",
  signOut: "Cerrar sesión",
  signOutFailed: "No se ha podido cerrar la sesión. Inténtalo de nuevo.",
  greeting: (name: string) => `Hola, ${name}`,
  family: (name: string) => `Familia: ${name}`,
  pageFailed: "Algo ha fallado. Recarga la página.",
  signIn: "Entrar",
  signInTitle: "Entra en Giftlist",
  google: "Continuar con Google",
  email: "Correo electrónico",
  sendCode: "Enviarme un código",
  codeSent: (address: string) =>
    `Si ${address} puede recibir un código, lo hemos enviado. Caduca en 10 minutos.`,
  code: "Código de 8 dígitos",
  verify: "Comprobar el código",
  resend: "Enviar otro código",
  otherEmail: "Usar otro correo",
  otherAccount: "Usar otra cuenta",
  invalidAddress: "Esa dirección de correo no es válida.",
  invalidCode: "El código no es válido o ha caducado.",
  requestFailed: "No se ha podido completar. Inténtalo de nuevo.",
  retry: "Reintentar",
  loading: "Cargando…",
  outcomeFailed: "No se ha podido iniciar sesión.",
  outcomeAskOperator:
    "Esta dirección ya está unida a otra cuenta de Google. Pide ayuda a quien administra la aplicación.",
  outcomeAskOperatorOrCode:
    "Esta dirección ya está unida a otra cuenta de Google. Puedes entrar con un código por correo o pedir ayuda a quien administra la aplicación.",
  outcomeUseGoogle: "Esta dirección entra con Google.",
  outcomeNeedsInvitation:
    "Necesitas una invitación. Pídesela a quien administra tu familia.",
  outcomeEmailUnverified:
    "Google no ha verificado esa dirección. Entra con un código por correo.",
  confirmLink:
    "Ya tienes una cuenta con la dirección de tu cuenta de Google. Confirma con un código por correo para unirlas.",
  joinTitle: (family: string) => `Únete a la familia ${family}`,
  displayName: "Tu nombre en la familia",
  accept: "Unirme",
  reject: "No unirme",
  invalidName: "El nombre debe tener entre 1 y 80 caracteres.",
  alreadyMember: "Ya formas parte de esta familia.",
  continue: "Continuar",
  pendingInvitation: "Tienes una invitación pendiente",
  invited: "Tienes una invitación. Entra para unirte a la familia.",
  invalidInvitation:
    "No hemos podido abrir la invitación: puede que ya no sirva o que haya sido un fallo pasajero. Vuelve a abrir el enlace dentro de un momento. Si ya eres de la familia, entra aquí.",
  webview:
    "Estás en el navegador de otra aplicación, donde no se puede entrar con Google.",
  openInBrowser: "Abrir en el navegador",
  openInBrowserHelp:
    "Abre el menú de esta aplicación y elige abrir en el navegador, o copia el enlace y pégalo en él.",
  browserLink: "Enlace para el navegador",
  copyLink: "Copiar enlace",
  copied: "Enlace copiado.",
  notFound: "Esta página no existe.",
  backHome: "Volver al inicio",
  account: "Cuenta",
  accountTitle: "Tu cuenta",
  familyTitle: "Familia",
  yourFamilies: "Tus familias",
  membersOf: (family: string) => `Miembros de la familia ${family}`,
  roleAdmin: "Administra",
  roleMember: "Miembro",
  you: "Tú",
  verifyIntro: (address: string) =>
    `Para ver y cambiar tu cuenta, confirma que eres tú con un código enviado a ${address}.`,
  noAddress:
    "Tu cuenta no tiene ninguna dirección de correo verificada. Pide ayuda a quien administra la aplicación.",
  sessions: "Sesiones abiertas",
  thisSession: "Esta sesión",
  unknownDevice: "Dispositivo desconocido",
  signedInAt: (date: string) => `Iniciada: ${date}`,
  lastUsedAt: (date: string) => `Último uso: ${date}`,
  endSession: "Terminar",
  endOtherSessions: "Cerrar las demás sesiones",
  signOutEverywhere: "Cerrar todas las sesiones",
  identities: "Formas de entrar",
  emailIdentity: "Código por correo",
  noVerifiedAddress: "Sin dirección verificada",
  unlink: "Desenlazar",
  lastIdentity:
    "No se puede quitar lo que dejaría tu cuenta sin forma de entrar o sin una dirección verificada.",
  addEmail: "Añadir un correo",
  changeEmail: "Cambiar el correo",
  sendCodeThere: "Enviar un código a esa dirección",
  refreshFailed: "No se ha podido actualizar la página.",
  addressTaken: "Esa dirección es de otra cuenta.",
  linkGoogle: "Enlazar con Google",
  linked: "Cuenta de Google enlazada.",
  linkRefused:
    "No se ha podido enlazar esa cuenta de Google. No ha cambiado nada.",
  offerEndOthers:
    "Has cambiado cómo entras. ¿Quieres cerrar tus demás sesiones?",
  verifyFirst: "Para cerrarlas, confirma primero que eres tú.",
  endThem: "Sí, cerrarlas",
  keepThem: "No, dejarlas abiertas",
  othersEnded: "Las demás sesiones se han cerrado.",
};

export type Messages = typeof es;
