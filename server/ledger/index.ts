/**
 * Evidence ledger. The only module that writes or reads evidence rows, so a mass store can
 * replace Postgres behind `appendSpans` and `verifyChain` later. This file re-exports its public
 * surface (use cases, rules, the hook types and the stored-content read) so importers keep
 * `from "../ledger"`.
 */
export * from "./ledger.rules";
export * from "./ledger.service";
export {
  latestStoredContent,
  type AppendHook,
  type AppendInfo,
} from "./ledger.repo";
