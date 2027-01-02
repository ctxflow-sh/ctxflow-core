import {
  createHash,
  generateKeyPairSync,
  randomBytes,
  sign,
} from "node:crypto";
import { createServer, type IncomingMessage } from "node:http";

/** The person the provider signs in. */
export interface OidcPerson {
  sub: string;
  email: string;
}

/**
 * A fake OpenID Connect identity provider on loopback for the authorization code flow with PKCE: its
 * discovery document, its JWKS, and the authorization and token endpoints. The consent is silent: the
 * authorization endpoint sends the browser straight back with a code for the person of `signInAs`.
 */
export interface FakeOidc {
  /** Base URL of the provider, which is its issuer. */
  issuer: string;
  /** The client credentials the token endpoint accepts. */
  clientId: string;
  clientSecret: string;
  signInAs: (person: OidcPerson) => void;
  close: () => void;
}

interface Grant {
  request: URLSearchParams;
  person: OidcPerson;
}

const KID = "e2e-oidc-key";

const encode = (part: object): string =>
  Buffer.from(JSON.stringify(part)).toString("base64url");

async function formOf(request: IncomingMessage): Promise<URLSearchParams> {
  let body = "";
  for await (const chunk of request) body += String(chunk);
  return new URLSearchParams(body);
}

/** The client of a token request: Basic (form-encoded, RFC 6749 2.3.1) or in the body. */
function clientOf(
  request: IncomingMessage,
  form: URLSearchParams,
): [id: string, secret: string] {
  const basic = /^Basic (.+)$/.exec(request.headers.authorization ?? "")?.[1];
  if (basic === undefined) {
    return [form.get("client_id") ?? "", form.get("client_secret") ?? ""];
  }
  const [id = "", secret = ""] = Buffer.from(basic, "base64")
    .toString()
    .split(/:(.*)/s);
  const decode = (value: string) =>
    decodeURIComponent(value.replaceAll("+", " "));
  return [decode(id), decode(secret)];
}

export async function startFakeOidc(): Promise<FakeOidc> {
  const { publicKey, privateKey } = generateKeyPairSync("rsa", {
    modulusLength: 2048,
  });
  const jwks = {
    keys: [
      {
        ...publicKey.export({ format: "jwk" }),
        kid: KID,
        alg: "RS256",
        use: "sig",
      },
    ],
  };
  const clientId = "e2e-client";
  const clientSecret = "e2e-client-secret-9Xq4";
  const grants = new Map<string, Grant>();
  let person: OidcPerson = { sub: "e2e-subject", email: "nobody@example.test" };
  let issuer = "";

  function idToken({ request, person: who }: Grant): string {
    const now = Math.floor(Date.now() / 1000);
    const signed = `${encode({ alg: "RS256", typ: "JWT", kid: KID })}.${encode({
      iss: issuer,
      aud: clientId,
      sub: who.sub,
      email: who.email,
      email_verified: true,
      nonce: request.get("nonce"),
      iat: now,
      exp: now + 300,
    })}`;
    const signature = sign("sha256", Buffer.from(signed), privateKey);
    return `${signed}.${signature.toString("base64url")}`;
  }

  /** The token answer, or undefined when the request does not match its authorization request. */
  async function exchange(
    request: IncomingMessage,
  ): Promise<object | undefined> {
    const form = await formOf(request);
    const [id, secret] = clientOf(request, form);
    const code = form.get("code") ?? "";
    const grant = grants.get(code);
    const challenge = createHash("sha256")
      .update(form.get("code_verifier") ?? "")
      .digest("base64url");
    if (
      id !== clientId ||
      secret !== clientSecret ||
      grant === undefined ||
      form.get("grant_type") !== "authorization_code" ||
      form.get("redirect_uri") !== grant.request.get("redirect_uri") ||
      grant.request.get("code_challenge_method") !== "S256" ||
      grant.request.get("code_challenge") !== challenge
    ) {
      return undefined;
    }
    grants.delete(code);
    return {
      access_token: randomBytes(24).toString("base64url"),
      token_type: "Bearer",
      expires_in: 3600,
      id_token: idToken(grant),
    };
  }

  const server = createServer((request, response) => {
    const url = new URL(request.url ?? "/", issuer);
    const json = (status: number, document: unknown) => {
      response.writeHead(status, { "content-type": "application/json" });
      response.end(JSON.stringify(document));
    };
    if (request.method === "POST" && url.pathname === "/token") {
      void exchange(request).then((token) =>
        token === undefined
          ? json(400, { error: "invalid_grant" })
          : json(200, token),
      );
      return;
    }
    if (url.pathname === "/authorize") {
      const code = randomBytes(24).toString("base64url");
      grants.set(code, { request: url.searchParams, person });
      const back = new URL(url.searchParams.get("redirect_uri") ?? "");
      back.searchParams.set("code", code);
      back.searchParams.set("state", url.searchParams.get("state") ?? "");
      response.writeHead(302, { location: back.href });
      response.end();
      return;
    }
    const documents: Record<string, unknown> = {
      "/.well-known/openid-configuration": {
        issuer,
        authorization_endpoint: `${issuer}/authorize`,
        token_endpoint: `${issuer}/token`,
        jwks_uri: `${issuer}/jwks`,
        response_types_supported: ["code"],
        subject_types_supported: ["public"],
        id_token_signing_alg_values_supported: ["RS256"],
        code_challenge_methods_supported: ["S256"],
      },
      "/jwks": jwks,
    };
    const document = documents[url.pathname];
    json(document === undefined ? 404 : 200, document ?? {});
  });
  await new Promise<void>((resolve) =>
    server.listen(0, "127.0.0.1", () => resolve()),
  );
  const address = server.address();
  if (address === null || typeof address !== "object") {
    throw new Error("the fake identity provider has no port");
  }
  issuer = `http://127.0.0.1:${address.port}`;
  return {
    issuer,
    clientId,
    clientSecret,
    signInAs: (next) => {
      person = next;
    },
    close: () => void server.close(),
  };
}
