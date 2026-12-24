const timeText = {
  lessThanMinute: "menos de un minuto",
  hours: (n: number) => `${n} ${n === 1 ? "hora" : "horas"}`,
  minutes: (n: number) => `${n} ${n === 1 ? "minuto" : "minutos"}`,
  stops: (n: number) =>
    n === 0 ? "sin paradas" : `${n} ${n === 1 ? "parada" : "paradas"}`,
  stints: (n: number) => `${n} ${n === 1 ? "tramo" : "tramos"}`,
};

export const draftsRecovered = "Lo que tenías a medias sigue aquí.";
export const strategyCloseUnsaved =
  "Tienes una estrategia a medio escribir. Vuelve a cerrar para salir sin guardarla.";

export const strategy = {
  symbols: { more: "⋯", add: "+", flag: "⚑", next: "›" },
  returnToCollection: "← Tus estrategias",
  variantName: (name: string) => `Estrategia «${name}»`,
  dataReady: "Datos listos",
  noData: "Sin datos",
  title: "Estrategia",
  collection: "Tus estrategias",
  description:
    "Prepara el plan de paradas de una carrera con tus propios datos: combustible, energía virtual, neumáticos y boxes.",
  continue: "Continuar",
  back: "Atrás",
  leave: "Cancelar",
  new: "Nueva estrategia",
  newDetail: "Cinco pasos: carrera, reglas, piloto y revisión.",
  start: "Empezar",
  savedRaces: "Guardadas",
  onDevice: "En el archivo de estrategias de este equipo",
  opened: "Abierta",
  counts: (drivers: number, strategies: number) =>
    `${drivers} ${drivers === 1 ? "piloto" : "pilotos"} · ${strategies} ${strategies === 1 ? "estrategia" : "estrategias"}`,
  empty: "Aún no tienes estrategias",
  emptyDetail:
    "Crea la primera con el asistente o abre un archivo de estrategias que tengas en este equipo.",
  imported: "Hemos traído tu último borrador del Hub anterior",
  importedDetail:
    "Ya está en tu archivo de estrategias. El archivo antiguo sigue igual: no lo hemos cambiado ni borrado.",
  recovered: "Tu archivo de estrategias estaba dañado y no se podía leer",
  recoveredDetail:
    "Hemos guardado una copia aparte, con el final «.invalid», en la carpeta de datos de Vantare, y empezado con un archivo vacío. La copia no se toca.",
  protected: "Este archivo es de una versión más nueva de Vantare",
  protectedDetail:
    "Para no estropearlo, no lo hemos abierto ni cambiado. Actualiza Vantare para usarlo. Mientras tanto no se guarda nada encima.",
  understood: "Entendido",
  dirtySwitch: "Guarda o descarta antes de cambiar de carrera",
  dirtyRace: (current: string, target: string) =>
    `Tienes cambios sin guardar en «${current}». Para abrir «${target}», primero guárdalos o descártalos.`,
  saveAndOpen: "Guardar y abrir",
  discardAndOpen: "Descartar y abrir",
  stay: (name: string) => `Seguir en ${name}`,
  more: "Más acciones de archivo",
  fileActions: "Archivo",
  file: {
    saved: "Guardado",
    dirty: "Sin guardar",
    pending: "Datos sin confirmar",
    empty: "Archivo vacío",
    protected: "Protegido",
  },
  save: "Guardar",
  saveAs: "Guardar como…",
  open: "Abrir archivo…",
  openOther: "Abrir otro archivo…",
  discard: "Descartar cambios",
  conflict: "No se ha guardado: el archivo ha cambiado fuera de esta pantalla.",
  confirmConflict:
    "Los datos de la carrera han cambiado fuera de esta pantalla. Revisa lo que has escrito y vuelve a confirmar.",
  saved: "Guardado.",
  created: "Carrera creada.",
  loading: "Abriendo estrategias…",
  errors: {
    strategyFileUnavailable: "No se puede usar ese archivo.",
    strategyFileTooLarge: "Ese archivo de estrategias es demasiado grande.",
    strategyTargetExists:
      "Ya existe un archivo con ese nombre. Elige otro nombre.",
    strategyDirty: "Guarda o descarta los cambios antes de continuar.",
    strategyEditPending:
      "Tienes ajustes del plan sin recalcular. Recalcula o restablece antes de continuar.",
    strategyInvalidText:
      "No se han podido usar esos datos. Revisa lo que has escrito: un texto demasiado largo o con caracteres que no se ven (como las marcas de dirección de escritura) no se puede guardar.",
    strategyInvalidInput: "El cálculo no ha aceptado los datos. Revísalos.",
    strategyImportFailed: "No hemos podido traer los datos del Hub anterior.",
    busy: "El archivo está ocupado. Vuelve a intentarlo.",
    protected:
      "Este archivo es de una versión más nueva de Vantare: no se puede cambiar el plan aceptado.",
    strategyNotAcceptable:
      "Este plan no se puede aceptar: no tiene un calendario de paradas. Calcula el plan de nuevo.",
    strategyNoAcceptedPlan: "Ya no hay un plan aceptado en esta estrategia.",
    denied:
      "Inicia sesión con una cuenta verificada y que no esté bloqueada para usar Estrategia.",
    other: "No se ha podido completar la acción.",
  },
  steps: ["Inicio", "Combinación", "Reglas", "Pilotos", "Revisa y crea"],
  stepsLabel: "Pasos de la nueva estrategia",
  step: (n: number) => `Paso ${n} de 5`,
  stepHeading: (n: number) => `Paso ${n} de 5 · ${strategy.steps[n - 1]}`,
  headings: [
    "Prepara tu próxima carrera",
    "¿Dónde y con qué coche?",
    "Reglas de la carrera",
    "Tu piloto",
    "Revisa y crea la carrera",
  ],
  introduction:
    "Escribes tú los datos de la carrera y del coche; Vantare calcula cuándo parar y cuánto cargar en cada parada.",
  manual: "Con tus datos",
  manualDetail:
    "Combustible, energía virtual, neumáticos y tiempos de boxes escritos a mano. No necesita telemetría.",
  combination: "Elige el circuito y escribe la clase o el coche.",
  fuelAndEnergy: "Combustible y energía virtual",
  advanced: "Neumáticos y boxes",
  service: "En la parada",
  parallel: "A la vez",
  sequential: "Uno tras otro",
  serviceHelp: "Repostar, recargar y cambiar ruedas a la vez o seguidos",
  driver: "Piloto",
  driverDetail:
    "El cálculo con tus datos usa un solo piloto durante toda la carrera.",
  review:
    "Esta estrategia usa solo los datos que has escrito; no usa sesiones grabadas.",
  unsaved: "Si cierras sin guardar, la carrera se pierde.",
  create: "Crear carrera",
  edit: "Editar",
  editing: "Editando los datos de la carrera",
  editingDetail:
    "Los cambios no cuentan hasta que pulses «Confirmar datos» o «Confirmar y calcular». Mientras haya datos sin confirmar no puedes guardar el archivo ni cambiar de carrera.",
  cancelEdit: "Cancelar edición",
  confirm: "Confirmar datos",
  confirmed: "Datos confirmados.",
  unconfirmed: (count: number) =>
    count === 1 ? "1 dato sin confirmar" : `${count} datos sin confirmar`,
  noForm: "No se pueden mostrar los datos de esta carrera.",
  lapEstimate: (estimate: string) =>
    `Vueltas ≈ duración ÷ ritmo: unas ${estimate} vueltas. El plan usa las vueltas que indiques.`,
  before: (value: string) => `Antes: ${value}`,
  driverAndStrategy: "Piloto y estrategia",
  noFormation: "No hay",
  noWear: "sin desgaste",
  noLimit: "sin límite",
  together: "Todo a la vez",
  loads: (fuel: string, energy: string) =>
    `de ${fuel} L en ${fuel} L · de ${energy} % en ${energy} %`,
  perLap: (time: string) => `${time} por vuelta`,
  editBlock: (block: string) => `Editar ${block.toLowerCase()}`,
  yourRace: "Tu carrera",
  summaryHelp: "Se guarda al crear la carrera en el último paso.",
  race: "Carrera",
  car: "Coche",
  pits: "Boxes",
  plan: "Plan",
  data: "Datos",
  live: "En directo e Ingeniero",
  upcomingLive: {
    title: "En pista te dirá cuándo parar.",
    detail:
      "Próximamente. Solo aconseja: no toca el menú de boxes. Saber si llegas o no llegas será gratis.",
    live: "Estrategia en directo",
    lives: [
      ["Cuándo parar", "La vuelta, la carga y las ruedas de la parada"],
      ["Si algo cambia", "Amarilla, lluvia o que no llegues"],
    ],
    engineer: "Ingeniero",
    engineers: [
      ["Habla solo cuando hace falta", "Con frases cortas mientras conduces"],
      ["Al acabar", "Cada consejo, lo que hiciste y lo que pasó"],
    ],
  },
  pickOne: "Elige una estrategia",
  pickTrack: "Elige circuito",
  writtenByHand: (track: string) => `${track} (escrito a mano)`,
  dataTitle: "Los datos de tu carrera",
  dataDetail:
    "El consumo y el ritmo los escribes tú. Cambia lo que quieras y confirma.",
  variant: "Estrategia",
  issue: (n: number) =>
    n === 1
      ? "Revisa 1 dato antes de continuar"
      : `Revisa ${n} datos antes de continuar`,
  issueDetail:
    "Los campos marcados están vacíos o no son válidos. No se ha guardado nada a medias.",
  required: "Completa este campo.",
  length: "Acorta este texto.",
  control: "No uses saltos de línea ni caracteres invisibles.",
  positive: "Tiene que ser mayor que 0.",
  integer: "Escribe un número entero mayor que 0.",
  range: "Escribe un número dentro del intervalo indicado.",
  date: "Escribe una fecha y una hora válidas.",
  labels: {
    track: "Circuito",
    class: "Clase o coche",
    name: "Nombre de la carrera",
    startAt: "Salida",
    durationMinutes: "Duración",
    raceLaps: "Vueltas que vas a dar",
    formationSeconds: "Vuelta de formación",
    fuelCapacityLiters: "Depósito",
    fuelPerLapLiters: "Consumo por vuelta",
    reserveLaps: "Reserva de combustible",
    veCapacityPercent: "Energía virtual máxima",
    vePerLapPercent: "Energía virtual por vuelta",
    tyreLifeLaps: "Vida del neumático",
    degradationSeconds: "Pérdida por desgaste",
    pitTransitSeconds: "Tránsito por boxes",
    refuelRate: "Velocidad de repostaje",
    veRate: "Velocidad de recarga de energía",
    tyreServiceSeconds: "Cambio de neumáticos",
    fuelStep: "Cargar combustible de",
    veStep: "Cargar energía de",
    driverName: "Nombre del piloto",
    driverInitials: "Iniciales",
    basePaceSeconds: "Ritmo por vuelta",
    variantName: "Nombre de esta estrategia",
    variantNote: "Nota",
    serviceMode: "En la parada",
  },
  help: {
    startAt: "Fecha y hora de inicio",
    raceLaps: "El plan reparte estas vueltas",
    formationSeconds: "0 si no hay",
    reserveLaps:
      "Vueltas de combustible que quieres que sobren. 0 = sin reserva",
    veCapacityPercent: "0 si tu coche no la usa",
    tyreLifeLaps: "0 = sin límite",
    degradationSeconds: "Cuánto más lento vas cada vuelta con la misma goma",
    pitTransitSeconds: "Entrar, parar y salir, sin servicio",
    fuelStep: "Cantidades que se prueban en cada parada",
    variantName: "El cálculo con tus datos es para pista seca",
  },
  reviewLabels: {
    name: "Nombre",
    combo: "Circuito · clase",
    duration: "Duración · vueltas",
    laps: "Vueltas",
    lap: "vuelta",
    fuel: "Depósito · consumo",
    energy: "Energía virtual",
    tyres: "Neumáticos",
    transit: "Tránsito",
    service: "Repostaje · recarga",
    wheels: "Ruedas",
    pace: "Ritmo",
    loads: "Cargas",
  },
  optional: "Opcional",
  calc: {
    confirmAndCalculate: "Confirmar y calcular",
    changedOutside:
      "Los datos de la carrera han cambiado fuera de esta pantalla. Vuelve a calcular el plan.",
    calculate: "Calcular plan",
    again: "Calcular de nuevo",
    headline: (result: {
      metrics: { pitCount: number; laps: number } | null;
    }) => {
      const { pitCount, laps } = result.metrics ?? { pitCount: 0, laps: 0 };
      if (!pitCount) return `No hace falta parar: ${lapsWord(laps)}.`;
      const stops =
        pitCount === 1
          ? "Una parada"
          : `${numberWords[pitCount] ?? pitCount} paradas`;
      return `${stops} y ${lapsWord(laps)}.`;
    },
    noStops: "Sin paradas",
    // la línea de aviso bajo el título: corta, y el detalle al abrirla
    alerts: {
      pending: "Sin recalcular: abre para ver qué cambia",
      stale: "Los datos han cambiado desde que aceptaste",
      unreachable: "Con los datos nuevos no llega a meta",
      reserve: "Con los datos nuevos no queda tu reserva",
      unchecked: "No sabemos si con los datos nuevos llega a meta",
      other: "Distinto de tu plan aceptado",
      slower: "Más lento que el automático",
      faster: "Más rápido que el automático",
      same: "Igual de rápido que el automático",
      unproven: "Sin garantía de ser el más rápido",
      saved: "Cuándo lo aceptaste",
      unsaved: "Aceptado, pero sin guardar",
      fixedPlan: "No se puede ajustar",
    },
    table: {
      stint: "Tramo",
      laps: "Vueltas",
      stopAt: "Paras en",
      load: "Cargas",
      tyres: "Ruedas",
      pit: "En boxes",
      fresh: "Nuevas",
      same: "Las mismas",
      finish: "Meta",
      range: (from: number, to: number) =>
        from === to ? `${from}` : `${from} a ${to}`,
    },
    retry: "Reintentar",
    review: "Revisar datos",
    cancel: "Cancelar",
    eyebrow: (name: string) => `Plan · estrategia «${name}»`,
    uncalculated: {
      heading: "Sin calcular",
      sub: "Aún no hay plan para esta estrategia.",
      title: "Calcula tu plan",
      detail: (laps: string) =>
        `Vantare reparte ${laps === "1" ? "la vuelta" : laps ? `las ${laps} vueltas` : "las vueltas"} en tramos y decide en qué vuelta parar y cuánto cargar en cada parada, con los datos de la pestaña Datos.`,
    },
    changed: {
      heading: "Datos cambiados",
      sub: "El plan anterior ya no corresponde a los datos.",
      title: "Vuelve a calcular el plan",
      detail:
        "Has cambiado los datos de la carrera desde el último cálculo. Calcula el plan otra vez para que cuadre con ellos.",
    },
    calculating: {
      heading: "Calculando…",
      sub: "Con los datos confirmados en Carrera.",
      title: "Calculando el plan",
      detail:
        "Puedes cancelar cuando quieras: no se guarda nada a medias y tus datos no cambian.",
    },
    done: {
      heading: "Plan calculado",
      noStops: (laps: number) => `Sin paradas para ${lapsWord(laps)}.`,
      summary: (stints: string, stops: string, laps: number) =>
        `${stints} y ${stops} para ${lapsWord(laps)}.`,
      stopsOnly: (stops: string, laps: number) =>
        `${stops} para ${lapsWord(laps)}.`,
    },
    unfinished: {
      heading: "Cálculo sin terminar",
      sub: "No se ha encontrado un plan completo.",
    },
    failed: {
      heading: "No se pudo calcular",
      sub: "Tus datos están intactos.",
      title: "No se pudo calcular el plan",
      detail:
        "Algo falló durante el cálculo. Tus datos no han cambiado. Prueba otra vez; si se repite, revisa los datos de la pestaña Datos.",
    },
    rejected: {
      heading: "Revisa los datos",
      sub: "El cálculo no ha aceptado alguno de los datos.",
      title: "El cálculo no ha aceptado los datos",
      detail: "Revisa los datos de la pestaña Datos y vuelve a calcular.",
      field: (label: string) => `Revisa «${label}» en la pestaña Datos.`,
      inField: "El cálculo no ha aceptado este dato. Revísalo.",
      general: "El cálculo no ha aceptado los datos. Revísalos.",
    },
    noSolution: {
      heading: "Sin plan posible",
      sub: "Con estos datos no se puede terminar la carrera.",
      hint: "Revisa el depósito, los consumos, la reserva o las vueltas en la pestaña Datos.",
    },
    certificate: {
      label: "Qué garantiza este plan",
      proven: "Comprobado: es el plan más rápido con estos datos",
      provenDetail: (steps: string) =>
        `Vantare ha revisado todas las formas de repartir las paradas y las cargas${steps ? `, ${steps}` : ""}, y ninguna termina antes.`,
      coarse: "El paso de carga es más grueso que el que pediste",
      coarseDetail: (steps: string) =>
        steps
          ? `Es el plan más rápido de los que se pueden hacer cargando ${steps}. Con el paso que pediste podría haber uno algo más rápido.`
          : "Es el plan más rápido con el paso de carga que ha usado el cálculo. Con el paso que pediste podría haber uno algo más rápido.",
      coarseLine: (steps: string) =>
        steps
          ? `El paso de carga es más grueso que el que pediste: ${steps}.`
          : "El paso de carga es más grueso que el que pediste.",
      partial: "Plan válido, pero sin garantía de que sea el más rápido",
      unfinished: "El cálculo no ha terminado",
      noSolution: "Ningún plan termina la carrera con estos datos",
      reasons: {
        searchBudgetExhausted:
          "La búsqueda se detuvo antes de poder comprobarlo",
        fineGridNoFallback:
          "Con pasos de carga tan finos no se pudo completar el cálculo; prueba con pasos más gruesos",
        constraintsUnsatisfiable:
          "Las reglas del evento o el calendario editado no lo permiten",
        noFeasiblePlan: "No hay plan posible con estos datos y pasos",
      },
      searchStopped: "La búsqueda se detuvo antes de encontrar un plan",
      steps: (fuel: string, energy: string) =>
        [
          fuel && `de ${fuel} L en ${fuel} L`,
          energy && `de ${energy} % en ${energy} %`,
        ]
          .filter(Boolean)
          .join(" y "),
    },
    figures: {
      label: "Cifras del plan",
      duration: "Duración",
      durationNote: "horas : min : s",
      laps: "Vueltas",
      asked: "las que pediste",
      stops: "Paradas",
      allTyres: "todas con ruedas nuevas",
      noTyres: "sin cambio de ruedas",
      someTyres: (some: number, all: number) =>
        `ruedas nuevas en ${some} de ${all}`,
      left: "Sobra al final",
      leftNote: "de sobra al final",
      askedReserve: (value: string) => `pediste ${value} v`,
    },
    full: "Carrera completa",
    timeline: (stints: number, stops: number, laps: number) =>
      `Línea de tiempo: ${timeText.stints(stints)} y ${timeText.stops(stops)} en ${lapsWord(laps)}`,
    tooLong: "Este plan tiene demasiadas paradas para dibujarlo.",
    unreadable: {
      title: "No se puede saber cómo va el cálculo",
      detail:
        "No hemos podido leer el resultado. Puedes volver a intentarlo o cancelar el cálculo.",
    },
    list: "Tramos y paradas",
    stint: (n: number) => `Tramo ${n}`,
    stop: (n: number) => `Parada ${n}`,
    lapsRange: (from: number, to: number) =>
      from === to ? `Vuelta ${from}` : `Vueltas ${from}–${to}`,
    lap: (n: number) => `Vuelta ${n}`,
    lapCount: (n: number) => lapsWord(n),
    leaves: (load: string) => `sale con ${load}`,
    arrives: (load: string) => `llega con ${load}`,
    noLoad: "sin carga",
    freshTyres: "ruedas nuevas",
    sameTyres: "mismas ruedas",
    services: { parallel: "a la vez", sequential: "uno tras otro" },
    adjust: {
      view: "Vista del plan",
      modes: {
        summary: "Resumen",
        stints: "Ajustar tramos",
        stops: "Ajustar paradas",
      },
      notEditable: "Este plan no se puede ajustar a mano.",
      noStops: "Este plan no tiene paradas que ajustar.",
      notSaved:
        "Estos ajustes son de prueba hasta que recalcules y aceptes el plan.",
      conflict: "El plan ha cambiado. Te mostramos el actual.",
      pendingFromRace:
        "Tienes ajustes del plan sin recalcular. Ve a la pestaña Plan para recalcular o restablecer.",
      recalculate: "Recalcular",
      reset: "Restablecer",
      previous: "valor anterior",
      modified: "Plan modificado",
      moved: (stop: number, from: number, to: number) =>
        `La parada ${stop} pasa de la vuelta ${from} a la ${to}.`,
      movedMany: (count: number) =>
        `Has movido ${count} paradas respecto al plan calculado.`,
      backAtStart:
        "Las paradas están donde las dejó el cálculo. Puedes recalcular o restablecer.",
      pending: {
        title: "Cambios pendientes de recalcular",
        detail:
          "Las cifras de abajo son del plan anterior. Recalcula para actualizar tiempos y cargas y comprobar que el plan sigue siendo posible. «Restablecer» vuelve al último plan válido.",
        // with amounts fixed by hand: what recalculating does with them
        fixed:
          "Las cifras de abajo son del plan anterior. Al recalcular, Vantare respeta lo que fijaste y decide el resto.",
        accept: "Recalcula para poder aceptar el plan.",
      },
      recalculating: {
        heading: "Recalculando…",
        sub: "Con los ajustes que has hecho.",
        title: "Recalculando el plan",
        detail:
          "Puedes cancelar cuando quieras: tus ajustes se quedan como están.",
      },
      errors: {
        invalidSchedule: {
          title: "Ese calendario no es válido",
          detail:
            "Las paradas no se pueden colocar así. Mueve alguna parada o pulsa «Restablecer».",
        },
        eventRulesConflict: {
          title: "Las reglas del evento no permiten este calendario",
          detail:
            "El número de paradas choca con el mínimo o el máximo que pide el evento. Pulsa «Restablecer» para volver al plan calculado.",
        },
        scheduleNotPreserved: {
          title: "El cálculo no ha respetado tus ajustes",
          detail:
            "El resultado no coincide con las paradas que pediste, así que no se ha aplicado. Puedes recalcular otra vez o pulsar «Restablecer».",
        },
        failed: {
          title: "No se pudo recalcular",
          detail:
            "Algo falló durante el recálculo. Tus ajustes siguen ahí. Prueba otra vez o pulsa «Restablecer».",
        },
      },
      stints: {
        heading: "Ajustar tramos",
        sub: "Mueve dónde termina un tramo. La parada se mueve con él.",
        pick: "Elige el tramo",
        laps: "Vueltas",
        total: "Total",
        leaves: "Sale con",
        arrives: "Llega con",
        endsWith: "Termina con",
        endsIn: "Termina en la vuelta",
        proposal: (lap: number) => `propuesta: ${lap}`,
        valueText: (lap: number, stint: number, laps: number, next: number) =>
          `Vuelta ${lap}: el tramo ${stint} tiene ${lapsWord(laps)} y el tramo ${stint + 1}, ${lapsWord(next)}`,
        keys: {
          left: "←",
          right: "→",
          home: "Inicio",
          end: "Fin",
          step: "una vuelta ·",
          ends: "al extremo · también puedes arrastrar.",
          drag: "Cada tramo conserva al menos 1 vuelta.",
        },
        pinned:
          "Este final de tramo no se puede mover: los tramos vecinos se quedarían sin vueltas.",
        last: "El último tramo termina con la carrera. Para cambiarlo, mueve el final del tramo anterior.",
      },
      stops: {
        heading: "Ajustar paradas",
        sub: "Mueve una parada o fija a mano lo que se carga en ella.",
        pick: "Elige la parada",
        service: "En la parada",
        move: "Mover la parada",
        earlier: "− 1 vuelta",
        later: "+ 1 vuelta",
        lap: "Vuelta de la parada",
        drag: "Arrastra la parada",
        valueText: (lap: number, stop: number, laps: number, next: number) =>
          `Vuelta ${lap}: el tramo ${stop} tiene ${lapsWord(laps)} y el tramo ${stop + 1}, ${lapsWord(next)}`,
        range: (from: number, to: number) =>
          `Puede ir entre la vuelta ${from} y la ${to}`,
        was: (lap: number) => `antes en la ${lap} · pendiente de recalcular`,
        atFirst:
          "No se puede adelantar más: el tramo anterior se quedaría sin vueltas.",
        atLast:
          "No se puede retrasar más: el tramo siguiente se quedaría sin vueltas.",
        pinned:
          "Esta parada no se puede mover: los tramos vecinos se quedarían sin vueltas.",
      },
    },
    card: {
      eyebrow: "Plan",
      done: (duration: string, stops: string) =>
        `Calculado · ${duration} · ${stops}`,
      accepted: (duration: string, stops: string) => `${duration} · ${stops}`,
      acceptedOutdated: (duration: string, stops: string) =>
        `Aceptado · ${duration} · ${stops}`,
      differs: (difference: string) =>
        difference
          ? `Es distinta de tu plan aceptado: ${difference}.`
          : "Es distinta de tu plan aceptado.",
      changedOne: (label: string, before: string, after: string) =>
        `Has cambiado «${label}»: ${before} → ${after}.`,
      changedMany: (count: number) =>
        `Has cambiado ${count} datos desde que aceptaste el plan.`,
      changedHidden: (label: string) =>
        `Has cambiado «${label}» desde que aceptaste el plan.`,
      outdatedSame:
        "Tu plan aceptado está desactualizado; esta propuesta lo pone al día.",
      changedUnknown: "Han cambiado datos desde que aceptaste el plan.",
      staleReaches:
        "Con los datos nuevos sigue llegando a meta, pero puede que ya no sea el más rápido.",
      staleRecalculate: "Calcula de nuevo y acepta la nueva propuesta.",
      modified: "Plan modificado · pendiente de recalcular",
      recalculating: "Recalculando el plan…",
      noSolution: "Sin plan posible",
      unfinished: "Cálculo sin terminar",
      view: "Ver plan",
    },
    announce: {
      calculating: "Calculando el plan.",
      recalculating: "Recalculando el plan.",
      cancelled: "Cálculo cancelado.",
      recalcCancelled: "Recálculo cancelado. Tus ajustes siguen pendientes.",
      recalculated: (duration: string, stops: string) =>
        `Plan recalculado: ${duration}; ${stops}.`,
      recalculatedUnproven:
        "Plan recalculado sin garantía de ser el más rápido.",
      moved: (stop: number, lap: number) =>
        `Parada ${stop} en la vuelta ${lap}. Cambios pendientes de recalcular.`,
      reset: "Ajustes restablecidos.",
      done: (duration: string, stops: string) =>
        `Plan calculado: ${duration}; ${stops}.`,
      unproven: "Plan calculado sin garantía de ser el más rápido.",
      failed: "No se pudo calcular el plan.",
      unfinished: "No se pudo completar el cálculo del plan.",
      noSolution: "Ningún plan termina la carrera con estos datos.",
      accepted: "Plan aceptado.",
      replaced: "Plan sustituido.",
      removed: "Plan aceptado quitado.",
      showing: "Mostrando el plan aceptado.",
    },
    accept: {
      action: "Aceptar propuesta",
      tags: {
        proposal: "Propuesta",
        accepted: "Aceptado",
        stale: "Desactualizado",
        unreachable: "No llega a meta",
      },
      acceptedHeading: "Plan aceptado",
      // on the row of a strategy of the collection
      rowAccepted: "Plan aceptado",
      proposal:
        "Es una propuesta: no se guarda en el archivo hasta que la aceptes.",
      unproven: {
        before: "Es una propuesta: no se guarda hasta que la aceptes. ",
        strong: "Puedes aceptarla aunque no tenga garantía",
        after: "; el plan aceptado lo seguirá diciendo.",
      },
      // the plan has just been accepted and the file is not saved yet
      unsaved: {
        strong: "Plan aceptado.",
        rest: " Guarda el archivo para conservarlo; hasta entonces es solo de esta sesión.",
      },
      undo: "Deshacer",
      savedOn: (day: string, time: string) =>
        `Aceptado el ${day} a las ${time}.`,
      menu: "Más acciones del plan aceptado",
      remove: "Quitar plan aceptado",
      removeKeeps: "Vuelve a ser una propuesta; no se borra nada de la carrera",
      removeAlone: "No se borra nada de la carrera",
      calculateAgain: "Calcular con los datos nuevos",
      review: "Revisar datos",
      oldData: "datos antiguos",
      noAdjust: "Para ajustar las paradas, calcula el plan de nuevo.",
      compare: {
        title: "Ya tienes un plan aceptado",
        accepted: (summary: string, day: string, outdated: boolean) =>
          `Plan aceptado: ${summary}${outdated ? " · desactualizado" : ""} · aceptado el ${day}`,
        proposal: (summary: string, difference: string, sameStops = false) =>
          `Esta propuesta: ${summary}${sameStops ? " · mismas paradas" : ""}${difference ? ` · ${difference}` : ""}`,
        // the plan accepted is outdated and the proposal has its stops
        outdatedHint:
          "Los datos de la carrera han cambiado desde que lo aceptaste. Si aceptas esta propuesta, esta pasa a ser tu plan aceptado.",
        // the accepted plan no longer reaches the finish with the new data
        unreachable: {
          // only for the causes that say the plan does not reach the finish
          lead: "Con los datos nuevos, el plan aceptado ya no llega a meta.",
          reserveNotMet: "Llega a meta, pero sin la reserva que pides.",
        },
        slower: (amount: string) => `${amount} más lenta`,
        faster: (amount: string) => `${amount} más rápida`,
        same: "misma duración",
        figureSlower: (amount: string) => `${amount} más que tu plan aceptado`,
        figureFaster: (amount: string) =>
          `${amount} menos que tu plan aceptado`,
        back: "Volver al plan aceptado",
      },
      confirm: {
        replaceTitle: "¿Sustituir tu plan aceptado por esta propuesta?",
        // «Descartar cambios» goes back to the FILE: it brings the plan back only
        // when the file holds it
        replaceDetail: (summary: string, saved: boolean) =>
          saved
            ? `El plan aceptado de ahora (${summary}) se pierde cuando guardes el archivo. Hasta entonces, «Descartar cambios» lo recupera.`
            : `El plan aceptado de ahora (${summary}) se pierde y no se puede recuperar: todavía no está guardado en el archivo.`,
        replace: "Sustituir plan aceptado",
        removeTitle: "¿Quitar el plan aceptado?",
        removeDetail: (summary: string, saved: boolean) =>
          saved
            ? `El plan aceptado (${summary}) se pierde cuando guardes el archivo. Hasta entonces, «Descartar cambios» lo recupera.`
            : `El plan aceptado (${summary}) se pierde y no se puede recuperar: todavía no está guardado en el archivo.`,
        remove: "Quitar plan aceptado",
        cancel: "Cancelar",
      },
      stale: {
        title:
          "Los datos de la carrera han cambiado desde que aceptaste este plan",
        reaches:
          "Con los datos nuevos, este plan sigue llegando a meta, pero puede que ya no sea el más rápido.",
        changes: "Datos que han cambiado",
        more: (count: number) =>
          count === 1 ? "y otro dato más" : `y otros ${count} datos`,
        hidden: "ha cambiado (texto largo)",
      },
      unreachable: {
        title: "Con los datos nuevos, este plan no llega a meta",
        reserveTitle:
          "Con los datos nuevos, este plan llega a meta, pero sin la reserva que pides",
        unknownTitle:
          "No hemos podido comprobar si este plan llega a meta con los datos nuevos",
        // `failLap` is null until the solver crate reports it; the lap is said
        // only when the host sends it
        resourceExhausted: (lap: number | null) =>
          lap === null
            ? "Se quedaría sin combustible, energía o neumáticos antes de llegar a meta."
            : `Se quedaría sin combustible, energía o neumáticos en la vuelta ${lap}.`,
        reserveNotMet: "Llegaría a meta sin la reserva que pides.",
        scheduleMismatch: "El plan ya no cubre las vueltas de la carrera.",
        other:
          "No hemos podido comprobar si llega a meta con los datos nuevos.",
      },
      otherFields: {
        team: "Equipo",
        variantMode: "Tipo de estrategia",
      },
    },
    // Exportar el plan (E5d): copiarlo como texto o guardarlo como hoja de cálculo.
    // The renderer never sees a path: it only says the NAME of the file.
    export: {
      action: "Exportar",
      working: "Exportando…",
      menu: "Exportar el plan",
      proposalNote:
        "Es una propuesta sin aceptar. Lo que exportes lo dirá en la primera línea.",
      text: {
        title: "Copiar como texto",
        detail: "Para pegarlo en un chat, un correo o una nota",
      },
      file: {
        title: "Guardar como hoja de cálculo…",
        detail: "Archivo CSV para Excel, Google Sheets o Numbers",
      },
      copied: "Copiado",
      waiting: {
        title: "Elige dónde guardar el archivo",
        detail:
          "Se ha abierto la ventana para guardar. Elige la carpeta y el nombre; si la cierras, no se guarda nada.",
      },
      saved: {
        title: "Plan exportado",
        detail: (name: string) =>
          `Guardado como «${name}». Ábrelo con Excel, Google Sheets o Numbers.`,
      },
      expired: {
        title: "No se guardó nada",
        detail:
          "La ventana para guardar estuvo abierta demasiado tiempo y se cerró. Vuelve a exportar cuando quieras.",
      },
      failed: {
        title: "No se pudo exportar el plan",
        copyTitle: "No se pudo copiar el plan",
      },
      dismiss: "Cerrar aviso",
      // for the single status line
      announce: {
        copied: "Plan copiado como texto.",
        waiting: "Elige dónde guardar el archivo.",
        saved: (name: string) => `Guardado como ${name}.`,
        cancelled: "Exportación cancelada.",
        expired: "No se guardó nada: la ventana para guardar se cerró.",
      },
      // what each refusal says, and the button that tries again when trying again
      // can help; none of them says where on the disk
      errors: {
        strategyNothingToExport: {
          detail:
            "No hay ningún plan que exportar. Calcula el plan o acepta una propuesta y vuelve a intentarlo.",
        },
        strategyExportNotCsv: {
          detail: "El archivo tiene que terminar en «.csv». Elige otro nombre.",
          retry: "Elegir otro nombre…",
        },
        strategyFileInUse: {
          detail:
            "Otro programa tiene ese archivo abierto, por ejemplo Excel. Ciérralo en el otro programa y vuelve a intentarlo.",
          retry: "Volver a intentarlo",
        },
        strategyFileUnavailable: {
          detail:
            "No se pudo escribir el archivo en esa carpeta. El plan no ha cambiado. Prueba en otra carpeta, como Documentos.",
          retry: "Elegir otra carpeta…",
        },
        strategyFileTooLarge: {
          detail:
            "El plan es demasiado grande para guardarlo como hoja de cálculo. Cópialo como texto.",
        },
        strategyTargetExists: {
          detail:
            "Ese archivo es el de tus estrategias y no se puede sobrescribir. Elige otro nombre.",
          retry: "Elegir otro nombre…",
        },
        busy: {
          detail:
            "Vantare está ocupado. Espera un momento y vuelve a intentarlo.",
          retry: "Volver a intentarlo",
        },
        strategyEditPending: {
          detail:
            "Tienes ajustes sin recalcular. Recalcula o restablece el plan antes de exportarlo.",
        },
        protected: {
          detail:
            "Este archivo es de una versión más nueva de Vantare y no se puede exportar desde esta versión.",
        },
        denied: {
          detail:
            "Ahora mismo no tienes acceso a esta función. Revisa tu sesión e inténtalo de nuevo.",
        },
        copyFailed: {
          detail:
            "No se pudo copiar el texto. El plan no ha cambiado. Vuelve a intentarlo.",
          retry: "Volver a intentarlo",
        },
        other: {
          detail:
            "No se ha podido completar la exportación. El plan no ha cambiado. Vuelve a intentarlo.",
          retry: "Volver a intentarlo",
        },
      },
    },
    time: timeText,
  },
};

const numberWords: Partial<Record<number, string>> = {
  2: "Dos",
  3: "Tres",
  4: "Cuatro",
  5: "Cinco",
  6: "Seis",
  7: "Siete",
  8: "Ocho",
  9: "Nueve",
  10: "Diez",
};

function lapsWord(laps: number) {
  return `${laps} ${laps === 1 ? "vuelta" : "vueltas"}`;
}
