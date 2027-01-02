// @ts-check
import path from "node:path";
import { fileURLToPath } from "node:url";

/** The repository root: this file is in eslint-rules/, so the paths do not depend on where ESLint runs. */
const REPO_ROOT = fileURLToPath(new URL("..", import.meta.url));

const SPDX = "SPDX-License-Identifier: LicenseRef-ctxflow-SUL";

/** The comments (`//`, block, and HTML for .vue) that open a file, before any code (after a `#!` line). */
const LEADING_COMMENTS =
  /^(?:#![^\n]*)?(?:\s*(?:\/\/[^\n]*|\/\*[\s\S]*?\*\/|<!--[\s\S]*?-->))*/;

/**
 * Whether a path (relative to the repository) is enterprise code: a file under an `ee/` directory, anywhere in
 * the repository, or a file whose name contains `.ee.`. The root LICENSE puts both under ee/LICENSE.
 * @param {string} rel Path relative to the repository root, with `/` separators.
 * @returns {boolean} True for enterprise code.
 */
function isEnterprisePath(rel) {
  return (
    rel.split("/").slice(0, -1).includes("ee") ||
    path.posix.basename(rel).includes(".ee.")
  );
}

/** @type {import("eslint").Rule.RuleModule} */
const rule = {
  meta: {
    type: "problem",
    docs: {
      description: `Enterprise files (under an ee/ directory, or named *.ee.*) must start with ${SPDX}; no other file may carry it.`,
    },
    schema: [],
    messages: {
      missing: `Enterprise file (under an ee/ directory or named *.ee.*) must start with a comment holding ${SPDX}.`,
      misplaced: `The enterprise header ${SPDX} is only allowed in enterprise files (under an ee/ directory or named *.ee.*).`,
    },
  },
  /**
   * @param {import("eslint").Rule.RuleContext} context ESLint rule context.
   * @returns {import("eslint").Rule.RuleListener} Listener that checks the header once per file.
   */
  create(context) {
    const rel = path
      .relative(REPO_ROOT, context.filename)
      .split(path.sep)
      .join("/");
    const enterprise = isEnterprisePath(rel);
    return {
      Program(node) {
        const leading =
          LEADING_COMMENTS.exec(context.sourceCode.text)?.[0] ?? "";
        const header = leading.includes(SPDX);
        if (enterprise && !header) {
          context.report({
            node,
            loc: { line: 1, column: 0 },
            messageId: "missing",
          });
        } else if (!enterprise && header) {
          context.report({
            node,
            loc: { line: 1, column: 0 },
            messageId: "misplaced",
          });
        }
      },
    };
  },
};

export default { rules: { "enterprise-header": rule } };
