/**
 * What the users of the sample ask `trix` about, and what each question needs: the chunks a
 * search returns, the tool it calls and the answer, which depends on the revision of each document
 * that the index served at that moment.
 */

/** The order the MCP tool `get_order_status` answers about. */
export interface OrderInfo {
  id: string;
  status: string;
}

/** What an answer can quote besides the documents. */
export interface AnswerContext {
  /** Revision label the index served for a document. */
  served: (docId: string) => string;
  order?: OrderInfo;
  /** Id of the ticket created, or undefined when the tool failed. */
  ticket?: string;
}

/** A chunk of a document a search returns: document id and position. */
type ChunkRef = readonly [docId: string, position: number];

/** One kind of question. */
export interface TopicSpec {
  questions: readonly string[];
  /** The search the agent runs: its query and the chunks it gets, best first. */
  search?: { query: string; items: readonly ChunkRef[] };
  tool?: "order" | "ticket";
  /** Model the turn runs on. */
  model: "gpt-4o-mini" | "gpt-4o";
  answer: (ctx: AnswerContext) => string;
}

const VAC = "politicas/vacaciones";
const SOP = "it/soporte-incidencias";
const SEG = "politicas/seguridad-informacion";

/** Orders the MCP tool knows, with what it answers. */
export const ORDERS: readonly OrderInfo[] = [
  { id: "ORD-48210", status: "entregado en el almacén de Zaragoza" },
  { id: "ORD-48211", status: "en tránsito, entrega prevista mañana" },
  { id: "ORD-48212", status: "pendiente de recogida en el centro de Valencia" },
  {
    id: "ORD-48213",
    status: "retrasado en el centro de Madrid por una incidencia de ruta",
  },
  { id: "ORD-48214", status: "en reparto, llegará hoy antes de las 18:00" },
  { id: "ORD-48215", status: "entregado y firmado por el destinatario" },
  { id: "ORD-48216", status: "en tránsito, con parada en Sevilla" },
  {
    id: "ORD-48217",
    status: "preparado en almacén, sale en el próximo camión",
  },
];

/** Ids of the orders the nightly job writes (a superset of the ones the tool reads). */
export const ORDER_POOL: readonly string[] = Array.from(
  { length: 30 },
  (_, i) => `ORD-${48210 + i}`,
);

/** The topics, by key. */
export const TOPICS = {
  vac_days: {
    questions: [
      "¿Cuántos días de vacaciones tengo al año?",
      "¿Cuántas vacaciones me corresponden este año?",
    ],
    search: {
      query: "días de vacaciones al año",
      items: [
        [VAC, 0],
        [VAC, 2],
        [VAC, 1],
      ],
    },
    model: "gpt-4o-mini",
    answer: ({ served }) =>
      served(VAC) === "v1"
        ? "Tienes 22 días laborables de vacaciones retribuidas por año natural, sin días extra por antigüedad."
        : "Tienes 25 días laborables de vacaciones al año, y 2 días más a partir del quinto año de antigüedad.",
  },
  vac_request: {
    questions: [
      "¿Con cuánta antelación tengo que pedir las vacaciones?",
      "¿Cómo solicito unas vacaciones?",
    ],
    search: {
      query: "solicitud de vacaciones antelación",
      items: [
        [VAC, 1],
        [VAC, 2],
        [VAC, 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Se piden en el portal de personas con al menos 15 días naturales de antelación. Tu responsable tiene cinco días laborables para aprobarlas.",
  },
  tele: {
    questions: [
      "¿Cuántos días a la semana puedo teletrabajar?",
      "¿Puedo teletrabajar si estoy en almacén?",
    ],
    search: {
      query: "días de teletrabajo por semana",
      items: [
        ["politicas/teletrabajo", 1],
        ["politicas/teletrabajo", 0],
        ["politicas/teletrabajo", 2],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Puedes teletrabajar hasta dos días a la semana, si tu puesto no requiere presencia física constante. Los puestos de almacén y reparto quedan excluidos.",
  },
  gastos: {
    questions: [
      "¿Hasta cuánto puedo gastar sin justificante en un viaje?",
      "¿Cómo liquido los gastos de un viaje?",
    ],
    search: {
      query: "gastos de viaje sin justificante",
      items: [
        ["politicas/viajes-y-gastos", 0],
        ["politicas/viajes-y-gastos", 2],
        ["politicas/viajes-y-gastos", 1],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Se admiten gastos sin justificante hasta 50 euros por día. El resto se reembolsa contra justificante, que se presenta en el portal en los diez días siguientes al viaje.",
  },
  formacion: {
    questions: ["¿Qué presupuesto de formación tengo?", "¿Cómo pido un curso?"],
    search: {
      query: "presupuesto anual de formación",
      items: [
        ["rrhh/formacion", 0],
        ["rrhh/formacion", 1],
        ["rrhh/formacion", 2],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Cada persona tiene 800 euros al año para formación externa. La solicitud se hace en el portal de personas y requiere la aprobación de tu responsable y la validación de Personas.",
  },
  soporte: {
    questions: [
      "Mi portátil no arranca, ¿en cuánto tiempo me atienden?",
      "¿Cuál es el tiempo de respuesta de una incidencia crítica?",
    ],
    search: {
      query: "tiempo de respuesta incidencia crítica",
      items: [
        [SOP, 1],
        [SOP, 2],
        [SOP, 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: ({ served }) =>
      served(SOP) === "v1"
        ? "Las incidencias críticas tienen una primera respuesta en 4 horas, y las de prioridad alta en 1 día laborable."
        : "Las incidencias críticas tienen una primera respuesta en 2 horas, y las de prioridad alta en 8 horas laborables.",
  },
  password: {
    questions: [
      "¿Qué longitud mínima debe tener mi contraseña?",
      "¿Cada cuánto tengo que cambiar la contraseña?",
    ],
    search: {
      query: "longitud mínima de la contraseña",
      items: [
        [SEG, 0],
        [SEG, 1],
        ["compliance/proteccion-datos", 2],
      ],
    },
    model: "gpt-4o-mini",
    answer: ({ served }) =>
      served(SEG) === "v1"
        ? "La contraseña debe tener al menos 10 caracteres y renovarse cada 90 días. El segundo factor es obligatorio para acceso remoto y administradores."
        : "La contraseña debe tener al menos 14 caracteres y ya no se renueva periódicamente.",
  },
  compras: {
    questions: [
      "¿Cuándo necesito un segundo firmante para una compra?",
      "¿Cuántas ofertas tengo que pedir para comprar algo de 2.000 euros?",
    ],
    search: {
      query: "aprobación de compras y firmantes",
      items: [
        ["operaciones/compras-proveedores", 1],
        ["operaciones/compras-proveedores", 2],
        ["operaciones/compras-proveedores", 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Las compras por encima de 3.000 euros requieren además un segundo firmante de dirección general. Por encima de 1.500 euros hay que pedir al menos tres ofertas comparables.",
  },
  brechas: {
    questions: [
      "Hemos perdido un portátil con datos de clientes, ¿qué hago?",
      "¿En cuánto tiempo hay que notificar una brecha de datos?",
    ],
    search: {
      query: "notificación de brechas de datos personales",
      items: [
        ["compliance/proteccion-datos", 2],
        ["compliance/proteccion-datos", 1],
        ["it/equipos-y-dispositivos", 2],
      ],
    },
    model: "gpt-4o",
    answer: () =>
      "Avisa de inmediato a soporte y al delegado de protección de datos. Si afecta a datos personales, la autoridad de control debe ser notificada en un máximo de 72 horas desde que se tiene conocimiento.",
  },
  atencion: {
    questions: [
      "¿En cuánto tiempo hay que responder a un cliente?",
      "¿Qué hago si un envío lleva días sin actualizarse?",
    ],
    search: {
      query: "plazos de atención al cliente",
      items: [
        ["operaciones/atencion-cliente", 1],
        ["operaciones/atencion-cliente", 2],
        ["operaciones/atencion-cliente", 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Toda consulta recibe una primera respuesta en un máximo de 24 horas. Si un envío lleva más de 24 horas sin actualización, se abre una incidencia con el centro de origen y se avisa al cliente.",
  },
  order: {
    questions: [
      "¿Puedes decirme cómo va el pedido?",
      "¿En qué estado está el pedido de mi cliente?",
      "El cliente pregunta por su envío, ¿lo tienes localizado?",
    ],
    tool: "order",
    model: "gpt-4o",
    answer: ({ order }) =>
      order === undefined
        ? "No he podido consultar el pedido en este momento."
        : `El pedido ${order.id} está ${order.status}.`,
  },
  ticket: {
    questions: [
      "Abre una incidencia, por favor.",
      "Crea un ticket con lo que te he contado.",
    ],
    tool: "ticket",
    model: "gpt-4o",
    answer: ({ ticket }) =>
      ticket === undefined
        ? "No he podido crear el ticket ahora mismo porque el sistema de incidencias no responde. Inténtalo de nuevo en unos minutos o escribe a soporte@altamira.example."
        : `He abierto el ticket ${ticket} con la prioridad que corresponde. Recibirás un correo de confirmación.`,
  },
  hello: {
    questions: ["Hola, ¿qué puedes hacer por mí?"],
    model: "gpt-4o-mini",
    answer: () =>
      "Hola, soy Trix, el asistente de Altamira Logística. Puedo consultar las políticas internas, ver el estado de un pedido y abrir incidencias de soporte.",
  },
} satisfies Record<string, TopicSpec>;

/** Key of a topic. */
export type TopicKey = keyof typeof TOPICS;
