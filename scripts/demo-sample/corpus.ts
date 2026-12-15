/**
 * The fictional corpus of the demo ("Altamira Logística S.L."): 14 internal policies, short excerpts
 * of the public example corpus of ctxflow-edge (examples/ingest/corpus, Apache-2.0). A document
 * changes by listing a later version; a version with no entry equals the one before it.
 */
import { createHash } from "node:crypto";

/** One revision of a document: its label and the text of each chunk. */
export interface DocVersion {
  label: string;
  chunks: readonly string[];
}

/** A document of the corpus. */
export interface CorpusDoc {
  /** Stable id in the source system (the path without extension). */
  id: string;
  title: string;
  /** Revisions, oldest first. */
  versions: readonly DocVersion[];
}

const sha256 = (text: string): string =>
  createHash("sha256").update(text, "utf8").digest("hex");

/** Hash of a chunk text as the SDK computes it: NFC, whitespace runs as one space, trimmed. */
export function textHash(text: string): string {
  return sha256(text.normalize("NFC").replace(/\s+/g, " ").trim());
}

/** Stand-in for the hash of the original bytes of a revision: deterministic and unique per content. */
export function sourceHash(doc: CorpusDoc, version: DocVersion): string {
  return sha256(`${doc.id}\n${version.label}\n${version.chunks.join("\n")}`);
}

/** Deterministic chunk id: the same document and position keep their id across revisions. */
export function chunkId(doc: CorpusDoc, position: number): string {
  return sha256(`altamira:${doc.id}#${position}`).slice(0, 32);
}

/** The revision of `doc` with `label`. */
export function versionOf(doc: CorpusDoc, label: string): DocVersion {
  const found = doc.versions.find((v) => v.label === label);
  if (found === undefined) throw new Error(`${doc.id} has no ${label}`);
  return found;
}

const v = (label: string, ...chunks: string[]): DocVersion => ({
  label,
  chunks,
});

/** The corpus, in the order of the initial ingestion. */
export const CORPUS: readonly CorpusDoc[] = [
  {
    id: "politicas/vacaciones",
    title: "Política de vacaciones",
    versions: [
      v(
        "v1",
        "Toda persona empleada tiene derecho a 22 días laborables de vacaciones retribuidas por año natural. En caso de incorporación o salida a mitad de año, los días se calculan de forma proporcional. No existen días adicionales por antigüedad.",
        "Las vacaciones se solicitan a través del portal de personas con una antelación mínima de 15 días naturales respecto a la fecha de inicio. La persona responsable directa dispone de cinco días laborables para aprobar o rechazar la solicitud.",
        "Durante la campaña de Navidad y el cierre trimestral logístico, las ausencias se limitan a un máximo del 30 % de cada equipo. Las solicitudes en esos periodos se resuelven por orden de entrada, con rotación anual.",
      ),
      v(
        "v2",
        "Toda persona empleada tiene derecho a 25 días laborables de vacaciones retribuidas por año natural. En caso de incorporación o salida a mitad de año, los días se calculan de forma proporcional. A partir del quinto año de antigüedad se añaden 2 días laborables adicionales.",
        "Las vacaciones se solicitan a través del portal de personas con una antelación mínima de 15 días naturales respecto a la fecha de inicio. La persona responsable directa dispone de cinco días laborables para aprobar o rechazar la solicitud.",
        "Durante la campaña de Navidad y el cierre trimestral logístico, las ausencias se limitan a un máximo del 30 % de cada equipo. Las solicitudes en esos periodos se resuelven por orden de entrada, con rotación anual.",
      ),
    ],
  },
  {
    id: "politicas/viajes-y-gastos",
    title: "Política de viajes y gastos",
    versions: [
      v(
        "v1",
        "Los gastos de viaje y representación se reembolsan contra justificante. Se admiten gastos sin justificante hasta 50 euros por día, con un límite mensual por persona.",
        "Los billetes de tren y avión se reservan a través de la agencia corporativa, en clase turista, con la máxima antelación posible.",
        "La liquidación de gastos se presenta en el portal de personas en los diez días siguientes al viaje y se abona en la nómina del mes siguiente.",
      ),
    ],
  },
  {
    id: "politicas/teletrabajo",
    title: "Política de teletrabajo",
    versions: [
      v(
        "v1",
        "Pueden teletrabajar las personas con más de tres meses de antigüedad cuyo puesto no requiera presencia física constante. Quedan excluidos los puestos de almacén, reparto y atención presencial.",
        "Se pueden teletrabajar hasta dos días a la semana. Los días presenciales se acuerdan con el equipo, y se evita que todo el equipo coincida en teletrabajo el mismo día.",
        "La empresa facilita portátil, auriculares y acceso a la VPN corporativa. La persona es responsable de disponer de una conexión estable y de un espacio adecuado.",
      ),
    ],
  },
  {
    id: "politicas/seguridad-informacion",
    title: "Política de seguridad de la información",
    versions: [
      v(
        "v1",
        "Las contraseñas tienen una longitud mínima de 10 caracteres y no pueden reutilizar ninguna de las cinco últimas. Las contraseñas se renuevan cada 90 días. Queda prohibido compartir credenciales por correo, chat o papel.",
        "El segundo factor de autenticación es obligatorio para acceso remoto y para administradores. Se admiten aplicaciones de autenticación y llaves de seguridad físicas; los SMS solo como respaldo temporal.",
        "Los equipos se bloquean automáticamente tras cinco minutos de inactividad. No se permite instalar software no incluido en el catálogo corporativo sin autorización de Tecnología.",
      ),
      v(
        "v3",
        "Las contraseñas tienen una longitud mínima de 14 caracteres y no pueden reutilizar ninguna de las cinco últimas. Ya no se exige rotación periódica; la contraseña solo se cambia ante sospecha de compromiso.",
        "El segundo factor de autenticación es obligatorio para todos los accesos a sistemas corporativos. Se admiten aplicaciones de autenticación y llaves de seguridad físicas; los SMS solo como respaldo temporal.",
        "Los equipos se bloquean automáticamente tras cinco minutos de inactividad. No se permite instalar software no incluido en el catálogo corporativo sin autorización de Tecnología.",
      ),
    ],
  },
  {
    id: "politicas/coche-empresa",
    title: "Política de vehículo de empresa",
    versions: [
      v(
        "v1",
        "Tienen derecho a vehículo de empresa las personas del equipo comercial con cartera regional y los responsables de zona logística. La asignación se aprueba por la dirección general y se revisa cada dos años.",
        "Se permite el uso personal del vehículo fuera del horario laboral, con una aportación mensual de 85 euros descontada en nómina. El límite anual es de 25000 kilómetros.",
        "Las revisiones periódicas y las reparaciones se gestionan con el taller concertado a través del portal de flota. Cualquier avería se comunica en las 24 horas siguientes.",
      ),
    ],
  },
  {
    id: "rrhh/onboarding",
    title: "Guía de incorporación",
    versions: [
      v(
        "v1",
        "Una semana antes de la incorporación, Personas envía la documentación de bienvenida. Tecnología prepara el portátil, la cuenta de correo y los accesos mínimos, activos desde las 9:00 del primer día.",
        "La persona recién incorporada es recibida por su responsable directo, que asigna un compañero de referencia (buddy). Por la tarde hay una sesión de bienvenida con Personas.",
        "El periodo de prueba es de 6 meses para el personal técnico y de gestión, y de dos meses para el resto de categorías. Hay reuniones de seguimiento a los 30, 60 y 90 días.",
      ),
    ],
  },
  {
    id: "rrhh/evaluacion-desempeno",
    title: "Evaluación del desempeño",
    versions: [
      v(
        "v1",
        "La evaluación se realiza una vez al año, entre el 15 de enero y el 15 de marzo, y cubre el desempeño del año natural anterior. A mitad de año hay una revisión informal sin calificación.",
        "Se utiliza una escala de 5 niveles: 1 por debajo de lo esperado, 3 cumple lo esperado y 5 excepcional. Toda valoración de nivel 1 o 5 debe incluir ejemplos concretos.",
        "Cada persona mantiene una reunión de feedback de al menos 45 minutos con su responsable, en la que se acuerda un plan de desarrollo y los objetivos del año siguiente.",
      ),
    ],
  },
  {
    id: "rrhh/formacion",
    title: "Política de formación y desarrollo",
    versions: [
      v(
        "v1",
        "Cada persona dispone de un presupuesto anual de 800 euros para formación externa relacionada con su puesto. El presupuesto no se acumula de un año a otro. No se financian cursos de idiomas fuera del plan corporativo.",
        "La solicitud se presenta en el portal de personas con descripción del curso, coste, fechas y justificación. Requiere la aprobación del responsable directo y la validación de Personas.",
        "Para formaciones cuyo coste supere los 2.000 euros, la persona se compromete a permanecer en la empresa durante doce meses tras su finalización.",
      ),
    ],
  },
  {
    id: "it/soporte-incidencias",
    title: "Servicio de soporte y gestión de incidencias",
    versions: [
      v(
        "v1",
        "Las incidencias se registran en el portal de tickets o por correo a soporte@altamira.example. Para incidencias críticas fuera del horario de oficina existe un teléfono de guardia publicado en la intranet.",
        "El tiempo máximo de primera respuesta para incidencias críticas es de 4 horas, y para incidencias de prioridad alta, de 1 día laborable. Las medias se atienden en dos días laborables y las bajas en cinco.",
        "Si una incidencia no se resuelve en el doble del tiempo de respuesta, se escala al responsable de Tecnología. Las incidencias críticas abren además un canal de crisis en el chat corporativo.",
      ),
      v(
        "v2",
        "Las incidencias se registran en el portal de tickets o por correo a soporte@altamira.example. Para incidencias críticas fuera del horario de oficina existe un teléfono de guardia publicado en la intranet.",
        "El tiempo máximo de primera respuesta para incidencias críticas es de 2 horas, y para incidencias de prioridad alta, de 8 horas laborables. Las medias se atienden en dos días laborables y las bajas en cinco.",
        "Si una incidencia no se resuelve en el doble del tiempo de respuesta, se escala al responsable de Tecnología. Las incidencias críticas abren además un canal de crisis en el chat corporativo.",
      ),
    ],
  },
  {
    id: "it/equipos-y-dispositivos",
    title: "Equipos y dispositivos corporativos",
    versions: [
      v(
        "v1",
        "Cada persona recibe un portátil corporativo adecuado a su perfil: estándar, avanzado para perfiles técnicos o robusto para almacén. El equipo permanece en propiedad de la empresa.",
        "Los portátiles se renuevan cada 4 años, o antes si una avería irreparable lo justifica. Los equipos retirados se borran de forma segura y se reciclan a través de un gestor autorizado.",
        "La pérdida o el robo se comunican a soporte en cuanto se detecten y, como máximo, en dos horas. Tecnología bloquea el equipo de forma remota.",
      ),
    ],
  },
  {
    id: "it/copias-de-seguridad",
    title: "Política de copias de seguridad",
    versions: [
      v(
        "v1",
        "Se copian los servidores de aplicación, las bases de datos corporativas, los repositorios de documentos y la configuración de los servicios en la nube. Los portátiles no se copian de forma centralizada.",
        "Las copias incrementales son automáticas y el objetivo de punto de recuperación es de 24 horas. Cada domingo se hace una copia completa.",
        "Las copias diarias se conservan durante 30 días. Las copias completas mensuales se conservan doce meses y las anuales cinco años.",
      ),
    ],
  },
  {
    id: "compliance/proteccion-datos",
    title: "Política de protección de datos personales",
    versions: [
      v(
        "v1",
        "El tratamiento de datos personales se rige por los principios de licitud, minimización, exactitud y confidencialidad. Solo se recogen los datos necesarios para la finalidad declarada.",
        "Las personas pueden ejercer sus derechos de acceso, rectificación, supresión, oposición, limitación y portabilidad escribiendo a privacidad@altamira.example. La empresa responde en un mes como máximo.",
        "Ante una brecha que afecte a datos personales, el delegado notifica a la autoridad de control en un máximo de 72 horas desde que se tiene conocimiento. Cada brecha queda documentada.",
      ),
    ],
  },
  {
    id: "operaciones/compras-proveedores",
    title: "Política de compras y proveedores",
    versions: [
      v(
        "v1",
        "Cualquier responsable de equipo puede iniciar una solicitud de compra dentro de su presupuesto anual. Las compras realizadas sin solicitud previa no se reembolsan, salvo urgencia justificada.",
        "Las compras de hasta 500 euros las aprueba el responsable de equipo. Las compras de hasta 3.000 euros requieren la aprobación del director de área. Las compras superiores a 3.000 euros requieren además un segundo firmante de dirección general.",
        "Para compras superiores a 1.500 euros se solicitan al menos tres ofertas comparables. Si se elige una oferta que no es la más económica, se documenta el motivo.",
      ),
    ],
  },
  {
    id: "operaciones/atencion-cliente",
    title: "Protocolo de atención al cliente",
    versions: [
      v(
        "v1",
        "La atención se ofrece por teléfono, correo electrónico y portal de clientes, en horario laborable de 9:00 a 18:00. Todas las interacciones se registran en el CRM.",
        "Toda consulta recibe una primera respuesta en un máximo de 24 horas. Las reclamaciones por retrasos o daños en mercancía se confirman por escrito el mismo día laborable.",
        "Si un envío lleva más de 24 horas sin actualización, atención al cliente abre una incidencia con el centro de origen y avisa al cliente antes de que este tenga que preguntar.",
      ),
    ],
  },
];

/** The document with `id`. */
export function docOf(id: string): CorpusDoc {
  const doc = CORPUS.find((d) => d.id === id);
  if (doc === undefined) throw new Error(`unknown document ${id}`);
  return doc;
}
