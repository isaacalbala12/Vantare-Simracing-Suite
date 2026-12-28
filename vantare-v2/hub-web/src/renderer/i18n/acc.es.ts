const folder = "Documentos\\Assetto Corsa Competizione\\Config";

export const acc = {
  group: "Assetto Corsa Competizione",
  row: "Ver a tus rivales",
  off: "Hace falta un ajuste del juego. Sin él solo se ve tu coche.",
  offOpen: "Cierra ACC para activarlo. Ahora solo se ve tu coche.",
  byVantare: "Activado por Vantare. Se aplica al abrir ACC.",
  byVantareOpen: "Activado por Vantare. Cierra ACC si quieres quitarlo.",
  already: "Ya estaba activado en ACC.",
  blocked: {
    noFolder: "Abre ACC una vez, ciérralo y vuelve aquí.",
    unreadable:
      "No se toca: Vantare no entiende el archivo broadcasting.json de ACC.",
    link: "No se toca: broadcasting.json es un enlace a otro archivo.",
    readOnly: "No se toca: broadcasting.json es de solo lectura.",
    tooLarge: "No se toca: broadcasting.json es demasiado grande.",
    copy: "No se toca: falta la copia que guardó Vantare al activarlo.",
  },
  failed: "No se ha podido cambiar. El archivo sigue como estaba.",
  enable: "Activar…",
  disable: "Quitar…",
  cancel: "Cancelar",
  askEnable: "¿Activar los rivales en ACC?",
  confirmEnable: "Activar",
  enableText: (port: boolean, password: boolean) =>
    `Vantare pondrá ${[
      port && "el puerto 9000",
      password && "una contraseña nueva",
    ]
      .filter(Boolean)
      .join(
        " y ",
      )} en broadcasting.json, en ${folder}. Lo demás no se toca. Antes guarda una copia al lado, y se quita desde aquí.`,
  askDisable: "¿Quitar el ajuste de ACC?",
  confirmDisable: "Quitar",
  disableText: `Vantare deja broadcasting.json, en ${folder}, como estaba. Si otro programa lo ha cambiado después, solo quita lo que puso Vantare. Dejarás de ver a tus rivales.`,
  attention: "ACC: faltan tus rivales",
  attentionDetail: "Se activa en Ajustes",
  // Lo que ACC no publica, dicho donde se echa en falta.
  noDamage: "ACC no da los daños del coche.",
  noFuel: "En ACC solo salen el consumo por vuelta y las vueltas que quedan.",
  noRecordedFuel:
    "De ACC no se guardan el combustible, los neumáticos ni las paradas.",
  noEngineer: "En ACC no avisa de daños ni de combustible.",
  noStrategy:
    "ACC no da el combustible del depósito: con él no hay estrategia en directo.",
} as const;
