// A fake GitHub for the setup URL of the server: the OAuth token of a code
// and the installations that the person of the token can access. The code
// is the list of those installations, separated by commas.
import { createServer } from "node:http";

const port = Number(process.env.PORT);

// The accounts of the installations that the tests name; any other id is an
// installation of a user on all repositories.
const known = {
  9001: { repository_selection: "selected", account: { login: "acme-labs", type: "Organization" } },
};

createServer((req, res) => {
  const url = new URL(req.url ?? "/", `http://127.0.0.1:${port}`);
  const json = (status, body) => {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(JSON.stringify(body));
  };
  if (req.method === "POST" && url.pathname === "/login/oauth/access_token") {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      const code = new URLSearchParams(body).get("code");
      json(200, code ? { access_token: "token:" + code } : { error: "bad_verification_code" });
    });
    return;
  }
  if (req.method === "GET" && url.pathname === "/user/installations") {
    const auth = req.headers.authorization ?? "";
    if (!auth.startsWith("Bearer token:")) return json(401, {});
    const installations = auth
      .slice("Bearer token:".length)
      .split(",")
      .map((id) => ({
        id: Number(id),
        ...(known[id] ?? { repository_selection: "all", account: { login: "acct-" + id, type: "User" } }),
      }));
    return json(200, { total_count: installations.length, installations });
  }
  json(404, {});
}).listen(port, "127.0.0.1");
