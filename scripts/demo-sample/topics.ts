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

const VAC = "policies/vacation";
const SOP = "it/support-incidents";
const SEG = "policies/information-security";

/** Orders the MCP tool knows, with what it answers. */
export const ORDERS: readonly OrderInfo[] = [
  { id: "ORD-48210", status: "delivered to the Zaragoza warehouse" },
  { id: "ORD-48211", status: "in transit, delivery expected tomorrow" },
  { id: "ORD-48212", status: "awaiting pickup at the Valencia hub" },
  {
    id: "ORD-48213",
    status: "delayed at the Madrid hub because of a routing issue",
  },
  { id: "ORD-48214", status: "out for delivery, arriving today before 18:00" },
  { id: "ORD-48215", status: "delivered and signed for by the recipient" },
  { id: "ORD-48216", status: "in transit, with a stop in Seville" },
  {
    id: "ORD-48217",
    status: "packed at the warehouse, leaving on the next truck",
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
      "How many vacation days do I get per year?",
      "How much vacation am I entitled to this year?",
    ],
    search: {
      query: "vacation days per year",
      items: [
        [VAC, 0],
        [VAC, 2],
        [VAC, 1],
      ],
    },
    model: "gpt-4o-mini",
    answer: ({ served }) =>
      served(VAC) === "v1"
        ? "You get 22 paid working days of vacation per calendar year, with no extra days for length of service."
        : "You get 25 working days of vacation per year, and 2 more from your fifth year of service.",
  },
  vac_request: {
    questions: [
      "How far in advance do I have to request vacation?",
      "How do I request vacation?",
    ],
    search: {
      query: "vacation request notice",
      items: [
        [VAC, 1],
        [VAC, 2],
        [VAC, 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "You request it in the people portal at least 15 calendar days in advance. Your manager has five working days to approve it.",
  },
  remote_work: {
    questions: [
      "How many days a week can I work remotely?",
      "Can I work remotely if I work in the warehouse?",
    ],
    search: {
      query: "remote work days per week",
      items: [
        ["policies/remote-work", 1],
        ["policies/remote-work", 0],
        ["policies/remote-work", 2],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "You can work remotely up to two days a week, if your role does not require constant physical presence. Warehouse and delivery roles are excluded.",
  },
  expenses: {
    questions: [
      "How much can I spend without a receipt on a trip?",
      "How do I submit expenses for a trip?",
    ],
    search: {
      query: "travel expenses without receipt",
      items: [
        ["policies/travel-and-expenses", 0],
        ["policies/travel-and-expenses", 2],
        ["policies/travel-and-expenses", 1],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Expenses without a receipt are accepted up to 50 euros per day. The rest is reimbursed against receipts, which you submit in the portal within ten days of the trip.",
  },
  training: {
    questions: [
      "What training budget do I have?",
      "How do I request a course?",
    ],
    search: {
      query: "annual training budget",
      items: [
        ["hr/training", 0],
        ["hr/training", 1],
        ["hr/training", 2],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Each person has 800 euros a year for external training. The request is made in the people portal and requires approval from your manager and validation from People.",
  },
  support: {
    questions: [
      "My laptop will not boot, how soon will someone help me?",
      "What is the response time for a critical incident?",
    ],
    search: {
      query: "critical incident response time",
      items: [
        [SOP, 1],
        [SOP, 2],
        [SOP, 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: ({ served }) =>
      served(SOP) === "v1"
        ? "Critical incidents get a first response within 4 hours, and high-priority ones within 1 working day."
        : "Critical incidents get a first response within 2 hours, and high-priority ones within 8 working hours.",
  },
  password: {
    questions: [
      "What is the minimum length of my password?",
      "How often do I have to change my password?",
    ],
    search: {
      query: "minimum password length",
      items: [
        [SEG, 0],
        [SEG, 1],
        ["compliance/data-protection", 2],
      ],
    },
    model: "gpt-4o-mini",
    answer: ({ served }) =>
      served(SEG) === "v1"
        ? "The password must be at least 10 characters long and renewed every 90 days. Two-factor authentication is mandatory for remote access and administrators."
        : "The password must be at least 14 characters long and is no longer renewed periodically.",
  },
  procurement: {
    questions: [
      "When do I need a second signatory for a purchase?",
      "How many quotes do I need to request to buy something for 2,000 euros?",
    ],
    search: {
      query: "purchase approval and signatories",
      items: [
        ["operations/procurement", 1],
        ["operations/procurement", 2],
        ["operations/procurement", 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Purchases above 3,000 euros also require a second signatory from general management. Above 1,500 euros you must request at least three comparable quotes.",
  },
  breaches: {
    questions: [
      "We lost a laptop with customer data, what do I do?",
      "How soon do we have to report a data breach?",
    ],
    search: {
      query: "personal data breach notification",
      items: [
        ["compliance/data-protection", 2],
        ["compliance/data-protection", 1],
        ["it/devices", 2],
      ],
    },
    model: "gpt-4o",
    answer: () =>
      "Notify support and the data protection officer immediately. If personal data is affected, the supervisory authority must be notified within 72 hours at most of becoming aware of it.",
  },
  customer_service: {
    questions: [
      "How quickly do we have to answer a customer?",
      "What do I do if a shipment has not been updated for days?",
    ],
    search: {
      query: "customer service deadlines",
      items: [
        ["operations/customer-service", 1],
        ["operations/customer-service", 2],
        ["operations/customer-service", 0],
      ],
    },
    model: "gpt-4o-mini",
    answer: () =>
      "Every inquiry gets a first response within 24 hours at most. If a shipment has gone more than 24 hours without an update, an incident is opened with the origin hub and the customer is notified.",
  },
  order: {
    questions: [
      "Can you tell me how the order is going?",
      "What is the status of my customer's order?",
      "The customer is asking about their shipment, can you locate it?",
    ],
    tool: "order",
    model: "gpt-4o",
    answer: ({ order }) =>
      order === undefined
        ? "I could not look up the order right now."
        : `Order ${order.id} is ${order.status}.`,
  },
  ticket: {
    questions: [
      "Please open an incident.",
      "Create a ticket with what I have told you.",
    ],
    tool: "ticket",
    model: "gpt-4o",
    answer: ({ ticket }) =>
      ticket === undefined
        ? "I could not create the ticket right now because the incident system is not responding. Try again in a few minutes or write to support@altamira.example."
        : `I opened ticket ${ticket} with the appropriate priority. You will receive a confirmation email.`,
  },
  hello: {
    questions: ["Hello, what can you do for me?"],
    model: "gpt-4o-mini",
    answer: () =>
      "Hello, I am Trix, the Altamira Logistics assistant. I can look up internal policies, check the status of an order and open support incidents.",
  },
} satisfies Record<string, TopicSpec>;

/** Key of a topic. */
export type TopicKey = keyof typeof TOPICS;
