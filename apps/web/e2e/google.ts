import { createPrivateKey, generateKeyPairSync, sign, type KeyObject } from "node:crypto";
import { createServer } from "node:http";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Page } from "@playwright/test";
import { readWorld } from "./world";

/**
 * A fake Google for the tests: the server gets the keys of its ID tokens
 * from a local JWKS, and the page gets a stub of Google Identity Services
 * whose button gives the token that the test signed.
 */
export const GOOGLE_CLIENT_ID = "web-e2e.apps.googleusercontent.com";
/** The script of Google Identity Services, as the app loads it. */
export const GIS_URL = "https://accounts.google.com/gsi/client";
const JWKS_PORT = 18097;
const KEY_ID = "e2e-key";

function keyFile(dir: string): string {
  return join(dir, "google-key.pem");
}

/** Starts the JWKS in the process of the setup, and keeps the private key for the tests. */
export async function startGoogle(dir: string): Promise<{ jwksURL: string }> {
  const { publicKey, privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  writeFileSync(keyFile(dir), privateKey.export({ type: "pkcs8", format: "pem" }));
  const jwk = { ...publicKey.export({ format: "jwk" }), kid: KEY_ID, alg: "RS256", use: "sig" };
  const server = createServer((_req, res) => {
    res.writeHead(200, { "Content-Type": "application/json", "Cache-Control": "max-age=3600" });
    res.end(JSON.stringify({ keys: [jwk] }));
  });
  await new Promise<void>((resolve) => server.listen(JWKS_PORT, "127.0.0.1", resolve));
  server.unref();
  return { jwksURL: `http://127.0.0.1:${JWKS_PORT}/certs` };
}

const b64 = (v: unknown) => Buffer.from(JSON.stringify(v)).toString("base64url");

/** A valid Google ID token of the account for the web client. */
export function googleToken(sub: string, email: string, name: string): string {
  const key: KeyObject = createPrivateKey(readFileSync(keyFile(readWorld().dir)));
  const now = Math.floor(Date.now() / 1000);
  const head = b64({ alg: "RS256", typ: "JWT", kid: KEY_ID });
  const body = b64({
    iss: "https://accounts.google.com",
    aud: GOOGLE_CLIENT_ID,
    sub,
    email,
    email_verified: true,
    name,
    picture: `https://lh3.example/${sub}`,
    iat: now,
    exp: now + 3600,
  });
  const signature = sign("RSA-SHA256", Buffer.from(`${head}.${body}`), key).toString("base64url");
  return `${head}.${body}.${signature}`;
}

/** Makes the page load a stub of Google Identity Services that signs in with the token. */
export async function stubGoogle(page: Page, token: string): Promise<void> {
  await page.route(GIS_URL, (route) =>
    route.fulfill({
      contentType: "text/javascript",
      body: `(() => {
        let config;
        window.google = { accounts: { id: {
          initialize(c) { config = c; },
          renderButton(el) {
            const b = document.createElement("button");
            b.type = "button";
            b.textContent = "Continue with Google";
            b.onclick = () => config.callback({ credential: ${JSON.stringify(token)} });
            el.appendChild(b);
          },
        } } };
      })();`,
    }),
  );
}
