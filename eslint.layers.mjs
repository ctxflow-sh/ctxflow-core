// @ts-check
// The layering rules of server/ (see AGENTS.md): which zone may import what, used by
// eslint.config.mjs. Do not edit to make code pass.
import eslintComments from "@eslint-community/eslint-plugin-eslint-comments";
import jsdoc from "eslint-plugin-jsdoc";
import { createNodeResolver, importX } from "eslint-plugin-import-x";
import sonarjs from "eslint-plugin-sonarjs";
import tseslint from "typescript-eslint";

/** Zone "transport": adapts the protocol (h3, oRPC) to services. */
export const TRANSPORT = [
  "server/orpc/**",
  "server/api/**",
  "server/routes/**",
  "server/middleware/**",
  "server/plugins/**",
  "server/tasks/**",
  "server/http/**",
  "server/cli/**",
  "server/error-handler.ts",
  "server/spa-renderer.ts",
  "server/test-build/**",
  // Matches the routes of the test build only (`test-route.ts`, `test-limit-route.ts`, mounted by
  // nitro.config.ts when `CTXFLOW_TEST_BUILD=1`); other `ee` code is classified by its role like any other.
  "server/ee/test-*.ts",
];

/** Zone "data": the only code that talks to Postgres. */
export const DATA = [
  "**/*.repo.ts",
  "server/db/**",
  "server/utils/db.ts",
  "server/utils/tenant.ts",
];

/** Zone "domain": everything else under server/ (services, rules, helpers). */
const SERVER = ["server/**/*.{ts,mts,cts}"];
/** The only file that may open a transaction over several tenants (`withTenantSwitch`). */
const TENANT_SWITCH_USER = "server/purge/purge.service.ts";
/** The error class of the domain reads the catalogue's types, the one allowed import of shared/contract. */
const DOMAIN_ERRORS = "server/errors.ts";

/** The packages and paths of the data layer. */
const SQL_PATHS = ["drizzle-orm", "postgres"].map((name) => ({
  name,
  message: "SQL and drivers belong to the data layer (*.repo.ts).",
}));
const SQL_PATTERNS = {
  group: ["drizzle-orm/*"],
  message: "SQL and drivers belong to the data layer (*.repo.ts).",
};
const SCHEMA_PATTERN = {
  group: ["**/db/schema", "**/db/schema/*"],
  message: "The table definitions belong to the data layer (*.repo.ts).",
};
/** `utils/tenant.ts`, as a path from anywhere or as a same-folder import (`./tenant`). */
const TENANT_MODULE = [
  "**/utils/tenant",
  "**/utils/tenant.ts",
  "./tenant",
  "./tenant.ts",
];
const DB_HANDLES = [
  {
    group: ["**/utils/db", "**/utils/db.ts"],
    importNames: ["useDb"],
    message: "Only the data layer opens a connection: use a repo.",
  },
  {
    group: TENANT_MODULE,
    importNames: ["dbOf", "TenantTx"],
    message: "Only the data layer (*.repo.ts) reads a transaction: use a repo.",
  },
];
const NO_TENANT_SWITCH = {
  group: TENANT_MODULE,
  importNames: ["withTenantSwitch"],
  message:
    "Only server/purge/purge.service.ts (the account delete) may enter several tenants in one transaction.",
};
const PROTOCOL_PATHS = ["h3", "better-auth", "better-auth/api"].map((name) => ({
  name,
  message: "The protocol belongs to transport (server/orpc, server/api, ...).",
}));
const NO_ORPC = {
  group: ["@orpc/*"],
  message: "oRPC belongs to transport (server/orpc).",
};
const NO_SERVICE = {
  group: ["**/*.service", "**/*.service.ts"],
  message: "The data layer does not call use cases: services call repos.",
};
const NO_REPO = {
  group: ["**/*.repo", "**/*.repo.ts"],
  message: "Rules are pure: they do not read or write.",
};
const NO_CONTRACT = {
  // A regex: in gitignore syntax a pattern that starts with `#` is a comment, so `#shared/...` would never match.
  regex: "(?:^|[/#])shared/contract(?:/|$)",
  message:
    "The domain does not know the wire: DTOs are the contract; map them in transport.",
};

/** @param {string[]} target @param {string[]} from @param {string} message */
const zone = (target, from, message) => ({ target, from, message });

/**
 * The boundary zones of `import-x/no-restricted-paths` that hold for every file (app/, server/,
 * shared/); each layer block repeats them because a rule's options are replaced, not merged.
 */
export const BOUNDARY_ZONES = [
  zone(
    ["./app"],
    ["./server"],
    "app/ must not import server/: share code through shared/.",
  ),
  zone(
    ["./server"],
    ["./app"],
    "server/ must not import app/: share code through shared/.",
  ),
  zone(["./shared"], ["./server"], "shared/ must not import server/."),
  zone(["./shared"], ["./app"], "shared/ must not import app/."),
];

const call = (/** @type {string} */ name, /** @type {string} */ message) => ({
  selector: `CallExpression[callee.name='${name}']`,
  message,
});
const NO_CREATE_ERROR = call(
  "createError",
  "Throw a DomainError (server/errors.ts); transport maps it once.",
);
const NO_NEW = [
  ["ORPCError", "oRPC errors belong to transport."],
  ["APIError", "Better Auth errors belong to transport."],
].map(([name, message]) => ({
  selector: `NewExpression[callee.name='${name}']`,
  message,
}));

/** `import("x")` is an import too: the same packages are banned as in the static form. */
const dynamicImport = (
  /** @type {string} */ names,
  /** @type {string} */ message,
) => ({
  selector: `ImportExpression[source.value=/^(?:${names})/]`,
  message,
});
const NO_DYNAMIC_SQL = dynamicImport(
  "drizzle-orm|postgres|.*\\/db\\/schema",
  "SQL and the tables belong to the data layer (*.repo.ts).",
);
/** A dynamic import cannot name what it takes, so the whole module is banned outside the data layer. */
const NO_DYNAMIC_TENANT = dynamicImport(
  ".*\\/utils\\/tenant(?:\\.ts)?$|\\.\\/tenant(?:\\.ts)?$",
  "Dynamic import of utils/tenant is banned outside the data layer.",
);
const NO_DYNAMIC_PROTOCOL = dynamicImport(
  "h3|@orpc\\/|better-auth",
  "The protocol belongs to transport.",
);

/** Disabling a layer rule inline is itself an error. */
const LAYER_RULES = [
  "no-restricted-imports",
  "no-restricted-syntax",
  "import-x/no-restricted-paths",
  "@typescript-eslint/consistent-type-assertions",
];

/** @returns {import("eslint").Linter.Config[]} */
export function layerConfigs() {
  const paths = (
    /** @type {string[]} */ target,
    /** @type {string[]} */ from,
    /** @type {string} */ message,
  ) => [
    "error",
    {
      basePath: import.meta.dirname,
      zones: [
        ...BOUNDARY_ZONES,
        ...from.map((f) => zone(target, [f], message)),
      ],
    },
  ];
  const imports = (
    /** @type {{ paths?: object[]; patterns?: object[] }} */ o,
  ) => ["error", o];
  const domainPatterns = [
    SQL_PATTERNS,
    NO_ORPC,
    SCHEMA_PATTERN,
    ...DB_HANDLES,
    NO_TENANT_SWITCH,
  ];
  const domainRules = {
    "no-restricted-imports": imports({
      paths: [...SQL_PATHS, ...PROTOCOL_PATHS],
      patterns: [...domainPatterns, NO_CONTRACT],
    }),
    "no-restricted-syntax": [
      "error",
      NO_CREATE_ERROR,
      ...NO_NEW,
      NO_DYNAMIC_SQL,
      NO_DYNAMIC_PROTOCOL,
      NO_DYNAMIC_TENANT,
    ],
    "@typescript-eslint/consistent-type-assertions": [
      "error",
      { assertionStyle: "never" },
    ],
  };
  const domainPaths = paths(
    SERVER,
    [
      "./server/orpc",
      "./server/http",
      "./server/api",
      "./server/routes",
      "./server/middleware",
      "./server/plugins",
      "./server/tasks",
      "./server/cli",
      "./server/test-build",
      "./server/ee/test-*.ts",
      "./server/error-handler.ts",
      "./server/spa-renderer.ts",
      "./shared/contract",
      "./server/db/schema",
    ],
    "A domain file may not import transport, the wire contract or the tables.",
  );
  return [
    {
      files: SERVER,
      plugins: {
        "import-x": importX,
        // Registered (no rules) so that `eslint-disable sonarjs/...` comments of the code are valid here.
        jsdoc,
        sonarjs,
        "@typescript-eslint": tseslint.plugin,
        "@eslint-community/eslint-comments": eslintComments,
      },
      languageOptions: { parser: tseslint.parser },
      settings: {
        "import-x/resolver-next": [
          createNodeResolver({
            extensions: [".ts", ".vue", ".js", ".mjs", ".json"],
          }),
        ],
      },
      linterOptions: { reportUnusedDisableDirectives: "off" },
    },
    {
      // Nothing may switch a layer rule off from a comment.
      files: SERVER,
      rules: {
        "@eslint-community/eslint-comments/no-unlimited-disable": "error",
        "@eslint-community/eslint-comments/no-restricted-disable": [
          "error",
          ...LAYER_RULES,
        ],
      },
    },
    {
      // Domain: services, rules and helpers. No protocol, no SQL, no wire types.
      files: SERVER,
      ignores: [...TRANSPORT, ...DATA, DOMAIN_ERRORS, TENANT_SWITCH_USER],
      rules: { ...domainRules, "import-x/no-restricted-paths": domainPaths },
    },
    {
      // The one domain file that may use `withTenantSwitch`: the same rules without that ban.
      files: [TENANT_SWITCH_USER],
      rules: {
        ...domainRules,
        "no-restricted-imports": imports({
          paths: [...SQL_PATHS, ...PROTOCOL_PATHS],
          patterns: [
            ...domainPatterns.filter((p) => p !== NO_TENANT_SWITCH),
            NO_CONTRACT,
          ],
        }),
        "import-x/no-restricted-paths": domainPaths,
      },
    },
    {
      files: [DOMAIN_ERRORS],
      rules: {
        ...domainRules,
        "no-restricted-imports": imports({
          paths: [...SQL_PATHS, ...PROTOCOL_PATHS],
          patterns: domainPatterns,
        }),
        "import-x/no-restricted-paths": paths(
          [DOMAIN_ERRORS],
          ["./server/orpc", "./server/http", "./server/db/schema"],
          "A domain file may not import transport or the tables.",
        ),
      },
    },
    {
      // Rules: pure functions, on top of the domain restrictions.
      files: ["server/**/*.rules.ts"],
      ignores: [...TRANSPORT, ...DATA],
      rules: {
        "no-restricted-imports": imports({
          paths: [...SQL_PATHS, ...PROTOCOL_PATHS],
          patterns: [
            ...domainPatterns,
            NO_CONTRACT,
            NO_REPO,
            {
              group: ["**/*.service", "**/*.service.ts"],
              message: "Rules are pure: they do not call use cases.",
            },
            {
              group: TENANT_MODULE,
              importNames: ["withTenant", "withEnvironment"],
              message: "Rules are pure: they do not open transactions.",
            },
            {
              group: ["**/utils/db", "**/utils/db.ts"],
              message: "Rules are pure: they do not use the database.",
            },
          ],
        }),
      },
    },
    {
      // Transport: protocol in, services out. No SQL.
      files: TRANSPORT,
      rules: {
        "no-restricted-imports": imports({
          paths: SQL_PATHS,
          patterns: [
            SQL_PATTERNS,
            SCHEMA_PATTERN,
            ...DB_HANDLES,
            NO_TENANT_SWITCH,
          ],
        }),
        "no-restricted-syntax": ["error", NO_DYNAMIC_SQL, NO_DYNAMIC_TENANT],
        "import-x/no-restricted-paths": paths(
          TRANSPORT,
          ["./server/db/schema"],
          "Transport does not know the tables: take entities from services and repos.",
        ),
      },
    },
    {
      // Procedures fail only with the errors their contract declares (`errors.CODE(...)`, typed and
      // documented in the spec). `server/orpc/infra/` builds the envelope and may use the raw ones.
      files: ["server/orpc/**/*.{ts,mts,cts}"],
      ignores: ["server/orpc/infra/**"],
      rules: {
        "no-restricted-syntax": [
          "error",
          NO_DYNAMIC_SQL,
          NO_DYNAMIC_TENANT,
          {
            selector: "CallExpression[callee.name='createError']",
            message:
              "Throw a declared error (`errors.CODE(...)`), not an h3 createError.",
          },
          {
            selector: "NewExpression[callee.name='ORPCError']",
            message:
              "Throw a declared error (`errors.CODE(...)`), not a bare ORPCError.",
          },
        ],
      },
    },
    {
      // Data: SQL lives here and knows nothing of the protocol or of use cases.
      files: DATA,
      rules: {
        "no-restricted-imports": imports({
          paths: PROTOCOL_PATHS,
          patterns: [NO_ORPC, NO_SERVICE, NO_TENANT_SWITCH],
        }),
        "no-restricted-syntax": ["error", NO_CREATE_ERROR, NO_DYNAMIC_PROTOCOL],
        "import-x/no-restricted-paths": paths(
          DATA,
          ["./server/orpc", "./server/http"],
          "The data layer does not import transport.",
        ),
      },
    },
  ];
}
