export const accountText = {
  title: "Cuenta",
  navigationLabel: (letters: string) =>
    letters ? `${letters}, cuenta` : "Cuenta",
  connected: "Cuenta conectada",
  active: "Acceso verificado · activo",
  testerAccess: "Tester · acceso gratuito durante la beta",
  testerTitle: "Tester",
  testerLead: "acceso gratuito durante la beta",
  verified: "Acceso verificado",
  unverified: "Acceso sin verificar",
  photo: "Cambiar foto",
  check: "Comprobar acceso",
  checking: "Comprobando…",
  logout: "Cerrar sesión",
  loggingOut: "Cerrando sesión…",
  login: "Iniciar sesión",
  waiting: "Esperando…",
  checkoutNotice: "Se abrirá tu navegador en la página de pago de Polar",
  purchaseWaiting: "Ya hay una compra en espera de comprobación.",
  notConfigured: "El acceso no está configurado en esta versión.",
  busy: "Operación en curso",
  beta: "Acceso beta",
  betaHelp: "La sesión valida tu acceso; no muestra ni copia claves privadas.",
  betaHelpTester:
    "Como tester, usas Vantare gratis durante la beta. No tienes que comprar nada.",
  modules: "Módulos",
  included: "Incluido",
  soon: "Próximamente",
  news: "Novedades de la beta",
  failed: "No se pudo cargar la cuenta.",
  reload: "Volver a cargar",
  state: "Estado",
  reauthenticate: "Vuelve a iniciar sesión",
  validUntil: "Válido hasta",
  renewsOnline: "Se renueva solo cuando el Hub tiene conexión.",
  // El host ya eligió `status`; la pantalla solo escribe la fecha.
  expiring: (date: string) =>
    `Tu acceso caduca el ${date}. Conéctate a internet y se renovará solo, o pulsa Comprobar acceso.`,
  grace: (time: string) =>
    `Estás en carrera: el acceso sigue hasta que acabe la sesión, como mucho hasta las ${time}.`,
  channel: "Canal",
  reset: "Restablecer dispositivo",
  cancel: "Cancelar",
  mail: "Avisos por email",
  data: "Tus datos",
  // Fuente: docs/vantare-program/product-contract.md:81,102,170 y native/hub/src/services/view/founders.rs:26,151-152.
} as const;
// Ms Unix del host, en la zona del equipo; `timeZone` solo lo fijan los tests.
export const licenseDate = (ms: number, timeZone?: string) =>
  new Intl.DateTimeFormat("es-ES", {
    dateStyle: "long",
    timeStyle: "short",
    timeZone,
  }).format(ms);
export const licenseTime = (ms: number, timeZone?: string) =>
  new Intl.DateTimeFormat("es-ES", { timeStyle: "short", timeZone }).format(ms);
// Precios y copia: native/hub/src/services/view/founders.rs; catálogo futuro en el contrato.
export const foundersCopy = {
  ES: {
    button: "Founders · 50 € · precio de fundador",
    included:
      "Todos los módulos y widgets presentes y futuros, para siempre. Incluye Nightly. Pago único. Disponible desde la beta pública. Este precio subirá más adelante, sin fecha prevista.",
    subscription:
      "Founders se activa al instante. Si tienes Pro o Pro Plus, se desactiva su renovación al terminar el periodo pagado, sin reembolso automático. El servidor confirma la disponibilidad.",
    owned: "Founders · todo para siempre",
  },
  EN: {
    button: "Founders · €50 · founder price",
    included:
      "All current and future modules and widgets, forever. Includes Nightly. One-time payment. Available from the public beta. This price will rise later, with no date set.",
    subscription:
      "Founders activates immediately. If you have Pro or Pro Plus, renewal stops at the end of the paid period, with no automatic refund. The server confirms availability.",
    owned: "Founders · everything forever",
  },
  IT: {
    button: "Founders · 50 € · prezzo fondatore",
    included:
      "Tutti i moduli e widget presenti e futuri, per sempre. Include Nightly. Pagamento unico. Disponibile dalla beta pubblica. Il prezzo aumenterà in futuro, senza una data prevista.",
    subscription:
      "Founders si attiva subito. Con Pro o Pro Plus, il rinnovo termina alla fine del periodo pagato, senza rimborso automatico. Il server conferma la disponibilità.",
    owned: "Founders · tutto per sempre",
  },
  "PT-BR": {
    button: "Founders · € 50 · preço de fundador",
    included:
      "Todos os módulos e widgets atuais e futuros, para sempre. Inclui Nightly. Pagamento único. Disponível a partir da beta pública. O preço aumentará no futuro, sem data prevista.",
    subscription:
      "Founders é ativado imediatamente. Com Pro ou Pro Plus, a renovação termina ao final do período pago, sem reembolso automático. O servidor confirma a disponibilidade.",
    owned: "Founders · tudo para sempre",
  },
} as const;
export type FoundersLanguage = keyof typeof foundersCopy;

export const foundersLanguages = {
  ES: "es",
  EN: "en",
  IT: "it",
  "PT-BR": "pt-BR",
} as const;

const day = (ms: number) =>
  new Intl.DateTimeFormat("es-ES", { day: "numeric", month: "long" }).format(
    ms,
  );
const money = (cents: number, currency: string) =>
  new Intl.NumberFormat("es-ES", {
    style: "currency",
    currency: currency.toUpperCase(),
    maximumFractionDigits: cents % 100 ? 2 : 0,
  }).format(cents / 100);

const proGets =
  "Todos los widgets, y Estrategia, Análisis e Ingeniero cuando salgan de pruebas";

/** La pantalla de Cuenta. */
export const cuentaText = {
  enter: "Entra en tu cuenta",
  enterHelp: "Hace falta para usar Vantare.",
  rename: "Cambiar el nombre",
  nameLabel: "Tu nombre",
  noName: "Escribe un nombre.",
  save: "Guardar",
  cancel: "Cancelar",
  photoChange: "Cambiar la foto",
  photoAdd: "Añadir una foto",
  photoNew: "Elegir otra foto",
  photoCrop: "Recortar",
  photoRemove: "Quitar la foto",
  photoTitle: "Recorta la foto",
  hiddenEmail: "Correo tapado",
  mask: "••••••••••••",
  showEmail: "Ver el correo",
  hideEmail: "Tapar el correo",
  changeEmail: "Cambiar el correo",
  loading: "Cargando tu cuenta…",
  loadFailed: "No se han podido cargar los datos de tu cuenta",
  retry: "Volver a intentarlo",
  planTitle: "Plan y pagos",
  planNames: {
    free: "Gratis",
    tester: "Tester",
    pro: "Pro",
    proPlus: "Pro Plus",
    founders: "Founders",
    unknown: "Sin comprobar",
  },
  testerPlan: "Todo Vantare, gratis durante la beta",
  noPurchase: "No tienes que comprar nada.",
  renewsUntil: (ms: number) => `Hasta el ${day(ms)}. Se renueva solo.`,
  expiring: (ms: number) => `Tu acceso caduca el ${day(ms)}`,
  expiringHelp: "Se renueva solo en cuanto haya internet.",
  renewNow: "Renovar ahora",
  foundersPlan: "Todo Vantare, para siempre",
  receipt: "Ver el recibo",
  foundersPaid: "Un solo pago, ya hecho.",
  price: (
    name: string,
    cents: number | null,
    currency: string | null,
    interval: "month" | "year" | null,
  ) =>
    cents !== null && currency && interval
      ? `${money(cents, currency)} ${interval === "month" ? "al mes" : "al año"}`
      : `Plan ${name}`,
  paidUntil: (ms: number, renews: boolean) =>
    renews
      ? `Pagado hasta el ${day(ms)}. Ese día se renueva solo.`
      : `Pagado hasta el ${day(ms)}. No se renueva.`,
  card: "Tarjeta y cancelación",
  upgrade: "Founders, 50 €",
  upgradeHelp: "Un solo pago, para siempre. Tu Pro deja de renovarse.",
  upgradeAction: "Pasar a Founders",
  verified: "Tu acceso está comprobado",
  unverified: "Tu acceso no está comprobado",
  check: "Comprobar acceso",
  freePlan: "Cuatro widgets, «Llego o no llego», el Lanzador y el Calendario",
  freeHelp: "Sin límite de tiempo.",
  waiting: "Termina de pagar en tu navegador",
  stopWaiting: "Dejar de esperar",
  offers: "Planes de pago",
  tariffs: {
    proMonthly: {
      name: "Pro, cada mes",
      price: "5,99 €",
      per: "al mes",
      gets: proGets,
      buy: "Comprar Pro mensual",
    },
    proAnnual: {
      name: "Pro, cada año",
      price: "59,99 €",
      per: "al año",
      gets: proGets,
      buy: "Comprar Pro anual",
    },
    founders: {
      name: "Founders",
      price: "50 €",
      per: "un solo pago, para siempre",
      gets: "Todo, lo de hoy y lo que venga",
      buy: "Comprar Founders",
    },
  },
  renewsNote: "Se renueva solo hasta que lo canceles. ",
  polarNote: "Se paga en Polar, en tu navegador.",
  pilotTitle: "Datos de piloto",
  pilotEdit: "Cambiar tus datos",
  pilotFill: "Rellenar tus datos",
  pilotSave: "Guardar tus datos",
  pilotPrivate: "De momento solo los ves tú.",
  unset: "Sin poner",
  country: "País",
  simulators: "Simuladores",
  car: "Coche favorito",
  team: "Equipo favorito",
  about: "Sobre ti",
  signInTitle: "Cómo entras",
  google: "Google",
  discord: "Discord",
  password: "Correo y contraseña",
  connected: "Conectado",
  notConnected: "Sin conectar",
  remove: "Quitar",
  removeName: (provider: string) => `Quitar ${provider}`,
  connect: "Conectar",
  connectName: (provider: string) => `Conectar ${provider}`,
  changePassword: "Cambiar la contraseña",
  signInOnWeb: "Se cambian en la web de tu cuenta",
  openWeb: "Abrir la web",
  devicesTitle: "Equipos",
  thisDevice: "Este equipo",
  thisDeviceUsed: "Es el que usa tu cuenta. Vantare va en uno a la vez.",
  thisDeviceUnchecked: "Sin acceso comprobado",
  thisDeviceNone: "Sin acceso",
  elsewhere: "Tu cuenta está en otro equipo",
  elsewhereHelp:
    "Vantare va en uno a la vez y solo puedes cambiar una vez cada 24 horas. El otro dejará de funcionar cuando tenga que renovar su acceso.",
  useHere: "Mantén pulsado para usarla aquí",
  cooldown: (ms: number) =>
    `Vantare va en uno a la vez. Podrás cambiar a este equipo a partir del ${licenseDate(ms)}.`,
  deleteRow: "Borrar tus datos y tu plan",
  deleteRowHelp: "No se puede deshacer.",
  deleteAction: "Eliminar la cuenta",
  deleteTitle: "¿Eliminar tu cuenta?",
  deleteBillingTitle: (plan: string) => `Se cancela tu ${plan}`,
  deleteBilling: "No se te vuelve a cobrar. Lo ya pagado no se devuelve.",
  deleteErasedTitle: "Se borran",
  deleteErased:
    "Tu nombre, tu correo, tu foto, los informes que has enviado y los datos de piloto de este PC.",
  deleteLostTitle: "Pierdes",
  deleteLost: "El acceso a Vantare.",
  deleteLostPro: "El acceso a Vantare, también los días de Pro que te queden.",
  deleteLostFounders: "Founders, y los 50 € no se devuelven.",
  deleteKeptTitle: "Se quedan en este PC",
  deleteKept: "Tus vueltas, tus perfiles, tus overlays y tus ajustes.",
  deleteType: "Escribe tu correo para confirmarlo",
  deleteHold: "Mantén pulsado para eliminarla",
  deletion: {
    working: "Eliminando tu cuenta…",
    unconfirmed:
      "Se cortó antes de saber si se ha eliminado. Vuelve a intentarlo.",
    incomplete:
      "El borrado ha quedado a medias. Hay que terminarlo: vuelve a intentarlo.",
    checkoutPending:
      "Hay un pago sin terminar. Termínalo o espera a que caduque antes de eliminar la cuenta.",
    protected:
      "Esta cuenta no se puede eliminar desde aquí. Escríbenos en Discord.",
    mismatch: "Ese no es el correo de tu cuenta.",
    rateLimited: "Demasiados intentos. Espera un momento.",
    forbidden: "No se ha podido eliminar. No se ha borrado nada.",
    failed: "No se ha podido eliminar. No se ha borrado nada.",
  },
  halfDeleted: "El borrado de tu cuenta quedó a medias",
  halfDeletedHelp: "Hay que terminarlo.",
  finishDelete: "Terminar de eliminarla",
  deleted:
    "Cuenta eliminada. Tus vueltas, tus perfiles y tus overlays siguen en este PC.",
} as const;
