// Hand-written examples for the operations people use most, keyed by
// operationId. They take precedence over the examples generated from the
// schemas. Addresses are documentation ranges (RFC 5737) and no value here
// is a real secret.
import { exampleForParameter, exampleFromSchema } from "./generate.ts";
import { parameters, requestBody, responseList } from "./spec.ts";
import type { OpInfo, Spec } from "./types.ts";

export interface CuratedExample {
  /** A sentence or two shown above the examples. */
  note?: string;
  pathParams?: Record<string, string | number>;
  query?: Record<string, string>;
  /** The full request body. */
  request?: unknown;
  /** Merged over the generated request body (for large bodies). */
  requestPatch?: unknown;
  response?: { status: number; body?: unknown };
  /** Merged over the generated response body. */
  responsePatch?: unknown;
  /** Other responses worth showing (an MFA step, an error...). */
  more?: { title: string; status: number; body: unknown }[];
}

const ME = {
  id: 1,
  username: "operator",
  display_name: "Network Operator",
  roles: ["admin"],
  permissions: ["config.read", "config.write", "jobs.read", "services.read", "subscribers.read", "subscribers.write"],
  via: "session",
  mfa_setup_required: false,
  csrf_token: "Zm9yLWRvY3Mtb25seQ",
};
const JOB = {
  id: 42,
  kind: "core.deploy",
  title: "Deploy the core",
  status: "succeeded",
  progress: 100,
  created_at: "2026-01-15T09:30:00Z",
  started_at: "2026-01-15T09:30:01Z",
  finished_at: "2026-01-15T09:31:12Z",
  created_by: 1,
  created_by_name: "operator",
  summary: "Core deployed: 9 files written, 4 services restarted",
  steps: [
    { seq: 1, name: "Check prerequisites", status: "succeeded", started_at: "2026-01-15T09:30:01Z", finished_at: "2026-01-15T09:30:03Z" },
    { seq: 2, name: "Write configuration", status: "succeeded", started_at: "2026-01-15T09:30:03Z", finished_at: "2026-01-15T09:30:20Z" },
    { seq: 3, name: "Restart services", status: "succeeded", started_at: "2026-01-15T09:30:20Z", finished_at: "2026-01-15T09:31:12Z" },
  ],
};

export const CURATED: Record<string, CuratedExample> = {
  login: {
    note:
      "Signs in a browser session: the response sets the easyopen5gs_session cookie (HttpOnly, SameSite=Strict) and returns the CSRF token for writes. Scripts should use an API token instead.",
    request: { username: "operator", password: "example-password" },
    response: { status: 200, body: { status: "signed_in", me: ME } },
    more: [
      {
        title: "Two-factor sign-in required",
        status: 200,
        body: {
          status: "mfa_required",
          mfa: {
            ticket: "mfa-ticket-example",
            methods: ["totp", "passkey"],
            passkey_hosts: ["core.example.net"],
            expires_at: "2026-01-15T09:35:00Z",
          },
        },
      },
      { title: "Wrong password", status: 401, body: { title: "Unauthorized", status: 401, detail: "invalid username or password" } },
    ],
  },
  getMe: {
    note: "Who you are, your permissions, and (for a session) the CSRF token to send as X-CSRF-Token on writes.",
    response: { status: 200, body: ME },
  },
  createToken: {
    note:
      "Only from a signed-in browser session. The token is returned once; store it safely. Omit permissions to give the token all of yours; you can't grant permissions you don't hold.",
    request: { name: "monitoring", permissions: ["services.read", "subscribers.read"], expires_at: "2027-01-01T00:00:00Z" },
    response: { status: 201, body: { id: 7, prefix: "0a1b2c3d", token: "eo5g_0a1b2c3d_EXAMPLE-not-a-real-token-000000000000" } },
  },
  listJobs: { query: { limit: "20" }, response: { status: 200, body: [JOB] } },
  getJob: {
    note: "status is pending, running, succeeded, failed, rolled_back or partial; poll until it is no longer pending or running.",
    pathParams: { id: 42 },
    response: { status: 200, body: JOB },
  },
  getJobEvents: {
    note: "The job's event log, in pages: pass the last event ID you have as after; more says whether to fetch again.",
    pathParams: { id: 42 },
    query: { after: "0", limit: "1000" },
    response: {
      status: 200,
      body: {
        events: [
          { id: 1, seq: 1, ts: "2026-01-15T09:30:01Z", kind: "step", level: "info", message: "Check prerequisites" },
          {
            id: 2,
            seq: 2,
            ts: "2026-01-15T09:30:05Z",
            kind: "file",
            level: "info",
            message: "Wrote /etc/open5gs/amf.yaml",
            path: "/etc/open5gs/amf.yaml",
            action: "modified",
          },
          { id: 3, seq: 3, ts: "2026-01-15T09:30:21Z", kind: "service", level: "info", message: "Restarted open5gs-amfd.service", unit: "open5gs-amfd.service", action: "restart" },
        ],
        last: 3,
        more: false,
      },
    },
  },
  getConfigFile: {
    note: "A managed file: the live text, any draft, the settings parsed from it, and its revisions.",
    pathParams: { component: "amf" },
    query: { path: "/etc/open5gs/amf.yaml" },
  },
};

/** deepMerge overlays patch on base (objects merge, everything else replaces). */
export function deepMerge(base: unknown, patch: unknown): unknown {
  if (patch === undefined) return base;
  if (!isObject(base) || !isObject(patch)) return patch;
  const out: Record<string, unknown> = { ...base };
  for (const [k, v] of Object.entries(patch)) out[k] = deepMerge(base[k], v);
  return out;
}

function isObject(v: unknown): v is Record<string, unknown> {
  return !!v && typeof v === "object" && !Array.isArray(v);
}

/** dropUndefined removes keys whose value is undefined (for display). */
export function dropUndefined(v: unknown): unknown {
  return JSON.parse(JSON.stringify(v ?? null));
}

export interface OperationExamples {
  note?: string;
  pathParams: Record<string, string>;
  query: [string, string][];
  /** undefined when the operation takes no body. */
  request?: unknown;
  /** Curated, or generated from the first 2xx response's schema. */
  response?: { status: string; body?: unknown };
  more: { title: string; status: number; body: unknown }[];
  curated: boolean;
}

/**
 * operationExamples combines the curated example (if any) with examples
 * generated from the operation's schemas.
 */
export function operationExamples(spec: Spec, o: OpInfo): OperationExamples {
  const c = CURATED[o.id];
  const pathParams: Record<string, string> = {};
  const query: [string, string][] = [];
  for (const p of parameters(o.op)) {
    if (p.in === "path") {
      pathParams[p.name] = String(c?.pathParams?.[p.name] ?? exampleForParameter(spec, p));
    } else if (p.in === "query") {
      const v = c?.query?.[p.name];
      if (v !== undefined) query.push([p.name, v]);
      else if (p.required) query.push([p.name, String(exampleForParameter(spec, p))]);
    }
  }
  let request: unknown;
  const rb = requestBody(o.op);
  if (rb) {
    if (c?.request !== undefined) request = c.request;
    else {
      const ex = rb.media.example ?? Object.values(rb.media.examples ?? {})[0]?.value;
      const gen = ex !== undefined ? ex : exampleFromSchema(spec, rb.schema, { mode: "request" });
      request = deepMerge(gen, c?.requestPatch);
    }
  }
  let response: OperationExamples["response"];
  if (c?.response) {
    response = { status: String(c.response.status), body: c.response.body === undefined ? undefined : dropUndefined(c.response.body) };
  } else {
    const ok = responseList(o.op).find((r) => /^2/.test(r.status));
    if (ok) {
      const ex = ok.media?.example ?? Object.values(ok.media?.examples ?? {})[0]?.value;
      const body = ok.schema ? (ex !== undefined ? ex : exampleFromSchema(spec, ok.schema, { mode: "response" })) : undefined;
      response = { status: ok.status, body: deepMerge(body, c?.responsePatch) };
    }
  }
  return { note: c?.note, pathParams, query, request, response, more: c?.more ?? [], curated: !!c };
}
