/** View helpers of the version banner. The server compares the versions; the UI only words the answer. */
import type { AlertStatus } from "@/components/ui/alert";
import type { VersioncheckStatusBody } from "@/generated/api/types.gen";

/** A link of the version banner. */
interface VersionLink {
  kind: "notes" | "advisory" | "guide";
  label: string;
  href: string;
}

/** What the app-wide version banner says. */
export interface VersionNotice {
  state: "security" | "unsupported" | "outdated";
  tone: AlertStatus;
  title: string;
  text: string;
  links: VersionLink[];
  /** The version a dismissal is remembered for; null when the notice cannot be closed. */
  dismissFor: string | null;
}

/** The first notice that applies to the answer (security, unsupported, outdated), or null. */
export function versionNotice(
  body: VersioncheckStatusBody,
): VersionNotice | null {
  const { currentVersion: current, latest, advisories } = body;
  const guide: VersionLink = {
    kind: "guide",
    label: "Upgrade guide",
    href: body.upgradeUrl,
  };
  const releaseLinks: VersionLink[] =
    latest === null
      ? [guide]
      : [
          { kind: "notes", label: "Release notes", href: latest.notesUrl },
          guide,
        ];
  // The server sends the most severe advisory first.
  const [worst] = advisories;
  if (worst !== undefined) {
    const { severity } = worst;
    return {
      state: "security",
      tone:
        severity === "high" || severity === "critical"
          ? "destructive"
          : "warning",
      title: `Security update: upgrade to ${latest?.version ?? worst.fixedIn}`,
      text:
        advisories.length === 1
          ? `This server runs ${current}, which has a known ${severity} severity vulnerability.`
          : `This server runs ${current}, which has ${advisories.length} known vulnerabilities, the worst of ${severity} severity.`,
      links: [
        { kind: "advisory", label: "View advisory", href: worst.url },
        guide,
      ],
      dismissFor: null,
    };
  }
  if (body.supported === false) {
    return {
      state: "unsupported",
      tone: "warning",
      title: `Version ${current} is no longer supported`,
      text: `Upgrade to ${latest?.version ?? "a newer version"} to keep getting fixes.`,
      links: releaseLinks,
      dismissFor: null,
    };
  }
  // Without the newer release there is no version to name or to remember the dismissal for.
  if (body.outdated === true && latest !== null) {
    return {
      state: "outdated",
      tone: "info",
      title: `ctxflow ${latest.version} is available`,
      text: `This server runs ${current}.`,
      links: releaseLinks,
      dismissFor: latest.version,
    };
  }
  return null;
}
