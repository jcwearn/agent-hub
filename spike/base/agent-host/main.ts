// Phase 0 spike: a throwaway agent-host. Drives one Claude Agent SDK session in streaming-input
// mode and exposes it over plain HTTP + SSE so the spike checklist can be exercised from a
// browser through `kubectl port-forward`. Not production code: no auth, one session per pod.
import { createServer } from "node:http";
import type { IncomingMessage, ServerResponse } from "node:http";
import { mkdirSync, readFileSync, writeFileSync, existsSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { query } from "@anthropic-ai/claude-agent-sdk";
import type { PermissionMode, PermissionResult, SDKMessage, SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";

const PORT = Number(process.env.PORT ?? 8080);
const WORKSPACE = process.env.WORKSPACE ?? "/workspace";
const STATE_DIR = `${WORKSPACE}/.agent-host`;
const SESSION_FILE = `${STATE_DIR}/session-id`;
const PAGE = readFileSync(new URL("./index.html", import.meta.url), "utf8");

// ---- events: append-only log with seq ids, replayed to SSE clients via Last-Event-ID ----
type HostEvent = { seq: number; kind: string; data: unknown };
const events: HostEvent[] = [];
const subscribers = new Set<ServerResponse>();

function emit(kind: string, data: unknown): void {
  const ev: HostEvent = { seq: events.length + 1, kind, data };
  events.push(ev);
  for (const res of subscribers) writeEvent(res, ev);
}

function writeEvent(res: ServerResponse, ev: HostEvent): void {
  res.write(`id: ${ev.seq}\nevent: ${ev.kind}\ndata: ${JSON.stringify(ev.data)}\n\n`);
}

// ---- streaming input: user messages are pushed onto a queue the SDK iterates ----
const pending: SDKUserMessage[] = [];
let wake: (() => void) | null = null;

async function* inputStream(): AsyncGenerator<SDKUserMessage> {
  for (;;) {
    while (pending.length > 0) yield pending.shift()!;
    await new Promise<void>((r) => (wake = r));
    wake = null;
  }
}

function sendUser(text: string): void {
  pending.push({ type: "user", message: { role: "user", content: text }, parent_tool_use_id: null });
  wake?.();
}

// ---- permission prompts: canUseTool parks a promise until the UI decides ----
// answers: AskUserQuestion's replies, keyed by question text (multi-select joined with ", ").
type Decision = { allow: boolean; message?: string; mode?: PermissionMode; answers?: Record<string, string> };
const approvals = new Map<string, (d: Decision) => void>();

async function canUseTool(toolName: string, input: Record<string, unknown>, opts: { signal: AbortSignal; title?: string; decisionReason?: string }): Promise<PermissionResult> {
  const id = randomUUID();
  emit("permission_request", { id, toolName, input, title: opts.title, reason: opts.decisionReason, isPlan: toolName === "ExitPlanMode" });
  const decision = await new Promise<Decision>((resolve) => {
    approvals.set(id, resolve);
    opts.signal.addEventListener("abort", () => resolve({ allow: false, message: "aborted" }), { once: true });
  });
  approvals.delete(id);
  emit("permission_decision", { id, ...decision });
  if (!decision.allow) return { behavior: "deny", message: decision.message ?? "Denied by the user." };
  if (decision.mode) queueMicrotask(() => void q.setPermissionMode(decision.mode!).then((r) => emit("mode", r ?? { requested: decision.mode })));
  return { behavior: "allow", updatedInput: decision.answers ? { ...input, answers: decision.answers } : input };
}

// ---- the session ----
mkdirSync(STATE_DIR, { recursive: true });
const resume = existsSync(SESSION_FILE) ? readFileSync(SESSION_FILE, "utf8").trim() : undefined;
const startMode = (process.env.START_MODE ?? "default") as PermissionMode;

// Direct mode mounts the OAuth token as a file and hands it to the CLI subprocess only. Proxy
// mode mounts nothing: ANTHROPIC_BASE_URL points at the cred-proxy sidecar instead.
const sdkEnv: Record<string, string | undefined> = { ...process.env, CLAUDE_AGENT_SDK_CLIENT_APP: "agent-hub-spike/0.0.0" };
if (process.env.CLAUDE_TOKEN_FILE) sdkEnv.CLAUDE_CODE_OAUTH_TOKEN = readFileSync(process.env.CLAUDE_TOKEN_FILE, "utf8").trim();

const q = query({
  prompt: inputStream(),
  options: {
    cwd: WORKSPACE,
    resume,
    permissionMode: startMode,
    canUseTool,
    includePartialMessages: true,
    settingSources: ["user", "project", "local"],
    skills: "all",
    model: process.env.MODEL || undefined,
    env: sdkEnv,
    stderr: (line) => emit("stderr", line),
  },
});

emit("host", { resume: resume ?? null, startMode, auth: process.env.CLAUDE_TOKEN_FILE ? "direct" : process.env.ANTHROPIC_BASE_URL ? "proxy" : "inherited" });

void (async () => {
  try {
    for await (const msg of q as AsyncIterable<SDKMessage>) {
      if (msg.type === "system" && msg.subtype === "init") writeFileSync(SESSION_FILE, msg.session_id);
      emit("sdk", msg);
    }
    emit("host", { ended: true });
  } catch (err) {
    emit("host", { error: String(err) });
  }
})();

// ---- HTTP ----
async function body(req: IncomingMessage): Promise<Record<string, unknown>> {
  let raw = "";
  for await (const chunk of req) raw += chunk;
  return raw ? JSON.parse(raw) : {};
}

function json(res: ServerResponse, status: number, data: unknown): void {
  res.writeHead(status, { "content-type": "application/json" }).end(JSON.stringify(data));
}

createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://localhost");
  try {
    if (req.method === "GET" && url.pathname === "/") {
      res.writeHead(200, { "content-type": "text/html; charset=utf-8" }).end(PAGE);
    } else if (req.method === "GET" && url.pathname === "/events") {
      res.writeHead(200, { "content-type": "text/event-stream", "cache-control": "no-cache", connection: "keep-alive" });
      const after = Number(req.headers["last-event-id"] ?? 0);
      for (const ev of events) if (ev.seq > after) writeEvent(res, ev);
      subscribers.add(res);
      const ping = setInterval(() => res.write(": ping\n\n"), 20_000);
      req.on("close", () => { clearInterval(ping); subscribers.delete(res); });
    } else if (req.method === "POST" && url.pathname === "/message") {
      const { text } = await body(req);
      if (typeof text !== "string" || !text.trim()) return json(res, 400, { error: "text required" });
      sendUser(text);
      emit("user", { text });
      json(res, 202, { ok: true });
    } else if (req.method === "POST" && url.pathname === "/interrupt") {
      json(res, 200, (await q.interrupt()) ?? { ok: true });
    } else if (req.method === "POST" && url.pathname === "/mode") {
      const { mode } = await body(req);
      json(res, 200, (await q.setPermissionMode(mode as PermissionMode)) ?? { ok: true });
    } else if (req.method === "POST" && url.pathname.startsWith("/permissions/")) {
      const resolve = approvals.get(url.pathname.slice("/permissions/".length));
      if (!resolve) return json(res, 404, { error: "no such pending request" });
      resolve((await body(req)) as Decision);
      json(res, 200, { ok: true });
    } else if (req.method === "GET" && url.pathname === "/commands") {
      json(res, 200, await q.supportedCommands());
    } else {
      json(res, 404, { error: "not found" });
    }
  } catch (err) {
    json(res, 500, { error: String(err) });
  }
}).listen(PORT, () => emit("host", { listening: PORT }));
