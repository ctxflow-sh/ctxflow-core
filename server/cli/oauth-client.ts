// Registers OAuth clients by hand, with no network and no running server: the way to connect a client
// that cannot use a metadata document (CIMD) or the limited dynamic registration, and the only way on an
// instance that switched both off. Usage: pnpm oauth:client add|list|disable|remove ...
// Connects as the app role (CTXFLOW_DATABASE_URL). BETTER_AUTH_URL names the protected resources the client
// is linked to; it must be the public URL the server runs with.
import { parseArgs } from "node:util";
import { OAUTH_SCOPES } from "#shared/oauth";
import { openClientAdmin } from "../oauth/oauth.repo";
import { clientOrigin, oauthIdentity } from "../oauth/oauth.rules";

const USAGE = `usage: pnpm oauth:client <command> [options]

  add --name <name> --redirect-uri <uri> [--redirect-uri <uri> ...] [--confidential]
      registers a client. A public client (default) uses PKCE and no secret; --confidential also
      prints a client secret, once, for a client that keeps one (a web connector). A loopback
      redirect (http://127.0.0.1/callback) accepts any port.
  list
      every client: id, how it registered (cimd, cli, dcr), state and name.
  disable <client_id>
      the client can no longer authorize or refresh; its existing access tokens stop at the next request.
  remove <client_id>
      deletes the client, its consents and its tokens.`;

/** One line for an error that reaches the command line: the driver's message and code, no query. */
function describe(error: unknown): string {
  if (!(error instanceof Error)) return String(error);
  const cause = error.cause instanceof Error ? error.cause : error;
  const code = "code" in cause ? ` (${String(cause.code)})` : "";
  return `${cause.message.split("\n")[0]}${code}`;
}

/** A redirect URI the plugin will accept at authorize: absolute, no credentials, no fragment. */
function checkRedirect(uri: string): string | undefined {
  try {
    const url = new URL(uri);
    if (url.username !== "" || url.password !== "" || uri.includes("#")) {
      return `${uri}: a redirect URI has no credentials and no fragment`;
    }
    return undefined;
  } catch {
    return `${uri}: not an absolute URI`;
  }
}

async function main(): Promise<number> {
  let parsed: ReturnType<typeof parse>;
  try {
    parsed = parse();
  } catch (error) {
    console.error(`oauth:client: ${describe(error)}\n${USAGE}`);
    return 1;
  }
  const { command, rest, values } = parsed;
  if (values.help === true || command === undefined) {
    console.log(USAGE);
    return values.help === true ? 0 : 1;
  }
  const url = process.env.CTXFLOW_DATABASE_URL?.trim();
  if (!url) {
    console.error(
      "oauth:client: CTXFLOW_DATABASE_URL is not set (Postgres URL of the ctxflow_app role).",
    );
    return 1;
  }
  const admin = openClientAdmin(url);
  try {
    switch (command) {
      case "add": {
        const name = values.name?.trim() ?? "";
        const redirectUris = values["redirect-uri"] ?? [];
        const base = process.env.BETTER_AUTH_URL?.trim() ?? "";
        const problem =
          name === ""
            ? "--name is required"
            : redirectUris.length === 0
              ? "at least one --redirect-uri is required"
              : base === ""
                ? "BETTER_AUTH_URL is not set (the public URL of the server)"
                : redirectUris.map(checkRedirect).find((p) => p !== undefined);
        if (problem !== undefined) {
          console.error(`oauth:client: ${problem}\n${USAGE}`);
          return 1;
        }
        const identity = oauthIdentity(base);
        const created = await admin.add({
          name,
          redirectUris,
          confidential: values.confidential === true,
          scopes: OAUTH_SCOPES,
          resources: [identity.mcpResource, identity.apiResource],
        });
        console.log(`client_id      ${created.clientId}`);
        if (created.clientSecret !== undefined) {
          console.log(`client_secret  ${created.clientSecret}`);
          console.log(
            "Keep the secret now: it is stored hashed and cannot be shown again.",
          );
        }
        return 0;
      }
      case "list": {
        const clients = await admin.list();
        for (const c of clients) {
          const kind = clientOrigin(c);
          const state = c.disabled ? "disabled" : "active";
          console.log(`${c.clientId}\t${kind}\t${state}\t${c.name ?? ""}`);
        }
        console.log(`${clients.length} client(s).`);
        return 0;
      }
      case "disable":
      case "remove": {
        const clientId = rest[0];
        if (clientId === undefined) {
          console.error(`oauth:client: ${command} needs a client_id\n${USAGE}`);
          return 1;
        }
        const done =
          command === "disable"
            ? await admin.setDisabled(clientId, true)
            : await admin.remove(clientId);
        if (!done) {
          console.error(`oauth:client: no client with id ${clientId}`);
          return 1;
        }
        console.log(
          `${command === "disable" ? "disabled" : "removed"} ${clientId}`,
        );
        return 0;
      }
      default:
        console.error(`oauth:client: unknown command "${command}"\n${USAGE}`);
        return 1;
    }
  } catch (error) {
    console.error(`oauth:client: ${describe(error)}`);
    return 1;
  } finally {
    await admin.close();
  }
}

function parse() {
  const { values, positionals } = parseArgs({
    allowPositionals: true,
    options: {
      name: { type: "string" },
      "redirect-uri": { type: "string", multiple: true },
      confidential: { type: "boolean", default: false },
      help: { type: "boolean", default: false },
    },
  });
  const [command, ...rest] = positionals;
  return { command, rest, values };
}

process.exitCode = await main();
