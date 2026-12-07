// Phase 0 spike: credential-injecting proxy for the Anthropic API. The agent container points
// ANTHROPIC_BASE_URL here with a placeholder credential; this process swaps in the real OAuth
// token, so the agent container never holds it. Experiment only: answers "does Claude Code work
// with OAuth through a base-URL proxy at all?"
import { createServer } from "node:http";
import { request } from "node:https";
import { readFileSync } from "node:fs";

const PORT = Number(process.env.PORT ?? 8787);
const UPSTREAM = new URL(process.env.UPSTREAM ?? "https://api.anthropic.com");
const TOKEN = readFileSync(process.env.TOKEN_FILE ?? "/var/run/claude/token", "utf8").trim();
const OAUTH_BETA = "oauth-2025-04-20";

createServer((req, res) => {
  const headers = { ...req.headers };
  delete headers["x-api-key"];
  delete headers.host;
  headers.authorization = `Bearer ${TOKEN}`;
  const betas = String(headers["anthropic-beta"] ?? "").split(",").map((s) => s.trim()).filter(Boolean);
  if (!betas.includes(OAUTH_BETA)) betas.push(OAUTH_BETA);
  headers["anthropic-beta"] = betas.join(",");

  const up = request(new URL(req.url ?? "/", UPSTREAM), { method: req.method, headers }, (upRes) => {
    console.log(`${req.method} ${req.url} -> ${upRes.statusCode}`);
    res.writeHead(upRes.statusCode ?? 502, upRes.headers);
    upRes.pipe(res);
  });
  up.on("error", (err) => {
    console.log(`${req.method} ${req.url} -> error ${err.message}`);
    if (!res.headersSent) res.writeHead(502);
    res.end();
  });
  req.pipe(up);
}).listen(PORT, "127.0.0.1", () => console.log(`cred-proxy on 127.0.0.1:${PORT} -> ${UPSTREAM.origin}`));
