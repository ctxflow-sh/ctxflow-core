/**
 * The fictional corpus of the demo ("Altamira Logistics Ltd."): 14 internal policies, short excerpts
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
    id: "policies/vacation",
    title: "Vacation policy",
    versions: [
      v(
        "v1",
        "Every employee is entitled to 22 paid working days of vacation per calendar year. For people who join or leave part-way through the year, the days are calculated pro rata. There are no extra days for length of service.",
        "Vacation is requested through the people portal at least 15 calendar days before the start date. The direct manager has five working days to approve or reject the request.",
        "During the Christmas campaign and the quarterly logistics close, absences are limited to a maximum of 30% of each team. Requests for those periods are resolved in order of arrival, with annual rotation.",
      ),
      v(
        "v2",
        "Every employee is entitled to 25 paid working days of vacation per calendar year. For people who join or leave part-way through the year, the days are calculated pro rata. From the fifth year of service, 2 additional working days are added.",
        "Vacation is requested through the people portal at least 15 calendar days before the start date. The direct manager has five working days to approve or reject the request.",
        "During the Christmas campaign and the quarterly logistics close, absences are limited to a maximum of 30% of each team. Requests for those periods are resolved in order of arrival, with annual rotation.",
      ),
    ],
  },
  {
    id: "policies/travel-and-expenses",
    title: "Travel and expenses policy",
    versions: [
      v(
        "v1",
        "Travel and entertainment expenses are reimbursed against receipts. Expenses without a receipt are accepted up to 50 euros per day, with a monthly limit per person.",
        "Train and plane tickets are booked through the corporate agency, in economy class, as far in advance as possible.",
        "The expense report is submitted in the people portal within ten days of the trip and is paid with the following month's payroll.",
      ),
    ],
  },
  {
    id: "policies/remote-work",
    title: "Remote work policy",
    versions: [
      v(
        "v1",
        "People with more than three months of service whose role does not require constant physical presence can work remotely. Warehouse, delivery and in-person service roles are excluded.",
        "Up to two days a week can be worked remotely. On-site days are agreed with the team, and the whole team should not work remotely on the same day.",
        "The company provides a laptop, a headset and access to the corporate VPN. The employee is responsible for having a stable connection and a suitable workspace.",
      ),
    ],
  },
  {
    id: "policies/information-security",
    title: "Information security policy",
    versions: [
      v(
        "v1",
        "Passwords must be at least 10 characters long and cannot reuse any of the last five. Passwords are renewed every 90 days. Sharing credentials by email, chat or on paper is forbidden.",
        "Two-factor authentication is mandatory for remote access and for administrators. Authenticator apps and physical security keys are accepted; SMS only as a temporary fallback.",
        "Devices lock automatically after five minutes of inactivity. Installing software that is not in the corporate catalog is not allowed without approval from Technology.",
      ),
      v(
        "v3",
        "Passwords must be at least 14 characters long and cannot reuse any of the last five. Periodic rotation is no longer required; a password is changed only when a compromise is suspected.",
        "Two-factor authentication is mandatory for all access to corporate systems. Authenticator apps and physical security keys are accepted; SMS only as a temporary fallback.",
        "Devices lock automatically after five minutes of inactivity. Installing software that is not in the corporate catalog is not allowed without approval from Technology.",
      ),
    ],
  },
  {
    id: "policies/company-vehicle",
    title: "Company vehicle policy",
    versions: [
      v(
        "v1",
        "Sales team members with a regional portfolio and logistics area managers are entitled to a company vehicle. The assignment is approved by general management and reviewed every two years.",
        "Personal use of the vehicle outside working hours is allowed, with a monthly contribution of 85 euros deducted from payroll. The annual limit is 25000 kilometers.",
        "Periodic servicing and repairs are handled with the contracted garage through the fleet portal. Any breakdown is reported within 24 hours.",
      ),
    ],
  },
  {
    id: "hr/onboarding",
    title: "Onboarding guide",
    versions: [
      v(
        "v1",
        "One week before the start date, People sends the welcome documentation. Technology prepares the laptop, the email account and the minimum access, active from 9:00 on the first day.",
        "The new hire is welcomed by their direct manager, who assigns a reference colleague (buddy). In the afternoon there is a welcome session with People.",
        "The probation period is 6 months for technical and management staff, and two months for all other categories. There are follow-up meetings at 30, 60 and 90 days.",
      ),
    ],
  },
  {
    id: "hr/performance-review",
    title: "Performance review",
    versions: [
      v(
        "v1",
        "The review takes place once a year, between January 15 and March 15, and covers performance in the previous calendar year. Mid-year there is an informal check-in with no rating.",
        "A 5-level scale is used: 1 below expectations, 3 meets expectations and 5 exceptional. Any rating of level 1 or 5 must include concrete examples.",
        "Each person holds a feedback meeting of at least 45 minutes with their manager, in which a development plan and the goals for the following year are agreed.",
      ),
    ],
  },
  {
    id: "hr/training",
    title: "Training and development policy",
    versions: [
      v(
        "v1",
        "Each person has an annual budget of 800 euros for external training related to their role. The budget does not carry over from one year to the next. Language courses outside the corporate plan are not funded.",
        "The request is submitted in the people portal with the course description, cost, dates and justification. It requires approval from the direct manager and validation from People.",
        "For training that costs more than 2,000 euros, the employee commits to staying with the company for twelve months after completing it.",
      ),
    ],
  },
  {
    id: "it/support-incidents",
    title: "Support service and incident management",
    versions: [
      v(
        "v1",
        "Incidents are logged in the ticket portal or by email to support@altamira.example. For critical incidents outside office hours there is an on-call phone number published on the intranet.",
        "The maximum first-response time for critical incidents is 4 hours, and for high-priority incidents, 1 working day. Medium ones are handled within two working days and low ones within five.",
        "If an incident is not resolved within twice the response time, it is escalated to the head of Technology. Critical incidents also open a crisis channel in the corporate chat.",
      ),
      v(
        "v2",
        "Incidents are logged in the ticket portal or by email to support@altamira.example. For critical incidents outside office hours there is an on-call phone number published on the intranet.",
        "The maximum first-response time for critical incidents is 2 hours, and for high-priority incidents, 8 working hours. Medium ones are handled within two working days and low ones within five.",
        "If an incident is not resolved within twice the response time, it is escalated to the head of Technology. Critical incidents also open a crisis channel in the corporate chat.",
      ),
    ],
  },
  {
    id: "it/devices",
    title: "Corporate devices",
    versions: [
      v(
        "v1",
        "Each person receives a corporate laptop suited to their profile: standard, advanced for technical profiles or rugged for the warehouse. The device remains the property of the company.",
        "Laptops are renewed every 4 years, or sooner if an unrepairable failure justifies it. Retired devices are securely wiped and recycled through an authorized handler.",
        "Loss or theft is reported to support as soon as it is detected and within two hours at the latest. Technology locks the device remotely.",
      ),
    ],
  },
  {
    id: "it/backups",
    title: "Backup policy",
    versions: [
      v(
        "v1",
        "Application servers, corporate databases, document repositories and cloud service configuration are backed up. Laptops are not backed up centrally.",
        "Incremental backups are automatic and the recovery point objective is 24 hours. A full backup is made every Sunday.",
        "Daily backups are kept for 30 days. Monthly full backups are kept for twelve months and yearly ones for five years.",
      ),
    ],
  },
  {
    id: "compliance/data-protection",
    title: "Personal data protection policy",
    versions: [
      v(
        "v1",
        "The processing of personal data follows the principles of lawfulness, minimization, accuracy and confidentiality. Only the data needed for the stated purpose is collected.",
        "People can exercise their rights of access, rectification, erasure, objection, restriction and portability by writing to privacy@altamira.example. The company answers within one month at most.",
        "In the event of a breach affecting personal data, the data protection officer notifies the supervisory authority within 72 hours at most of becoming aware of it. Every breach is documented.",
      ),
    ],
  },
  {
    id: "operations/procurement",
    title: "Procurement and suppliers policy",
    versions: [
      v(
        "v1",
        "Any team lead can start a purchase request within their annual budget. Purchases made without a prior request are not reimbursed, except in a justified emergency.",
        "Purchases of up to 500 euros are approved by the team lead. Purchases of up to 3,000 euros require approval from the area director. Purchases above 3,000 euros also require a second signatory from general management.",
        "For purchases above 1,500 euros, at least three comparable quotes are requested. If a quote that is not the cheapest is chosen, the reason is documented.",
      ),
    ],
  },
  {
    id: "operations/customer-service",
    title: "Customer service protocol",
    versions: [
      v(
        "v1",
        "Service is offered by phone, email and the customer portal, during working hours from 9:00 to 18:00. All interactions are logged in the CRM.",
        "Every inquiry receives a first response within 24 hours at most. Complaints about delays or damaged goods are confirmed in writing on the same working day.",
        "If a shipment has gone more than 24 hours without an update, customer service opens an incident with the origin hub and notifies the customer before they have to ask.",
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
