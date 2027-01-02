import { generateKeyPairSync } from "node:crypto";
import { createServer } from "node:http";

/** A fake OpenID Connect identity provider on loopback: its discovery document and its JWKS. */
export interface FakeOidc {
  /** Base URL of the provider, which is its issuer. */
  issuer: string;
  close: () => void;
}

export async function startFakeOidc(): Promise<FakeOidc> {
  const { publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const jwks = {
    keys: [
      {
        ...publicKey.export({ format: "jwk" }),
        kid: "e2e-oidc-key",
        alg: "RS256",
        use: "sig",
      },
    ],
  };
  let issuer = "";
  const server = createServer((request, response) => {
    const documents: Record<string, unknown> = {
      "/.well-known/openid-configuration": {
        issuer,
        authorization_endpoint: `${issuer}/authorize`,
        token_endpoint: `${issuer}/token`,
        jwks_uri: `${issuer}/jwks`,
      },
      "/jwks": jwks,
    };
    const document = documents[request.url ?? ""];
    response.writeHead(document === undefined ? 404 : 200, {
      "content-type": "application/json",
    });
    response.end(JSON.stringify(document ?? {}));
  });
  await new Promise<void>((resolve) =>
    server.listen(0, "127.0.0.1", () => resolve()),
  );
  const address = server.address();
  if (address === null || typeof address !== "object") {
    throw new Error("the fake identity provider has no port");
  }
  issuer = `http://127.0.0.1:${address.port}`;
  return { issuer, close: () => void server.close() };
}
