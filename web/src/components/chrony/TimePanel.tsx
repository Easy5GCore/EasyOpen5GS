// The Chrony page's "Time" view: the host's clock made simple. The current
// time and timezone (with a searchable picker), the NTP servers chrony
// follows (presets for the usual ones), whether the clock is in sync, and
// two actions: sync now, and set by hand on a host without a time server.
// Saving writes EasyOpen5GS's own chrony files (sources.d/easyopen5gs.sources,
// conf.d/easyopen5gs.conf), which the Configuration files view shows too.
import { PhonesUtcHint, PhonesZoneRestart } from "@/components/chrony/NetworkZone";
import { browserZone, utcHint } from "@/lib/timezone";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, ChevronDown, ChevronRight, Clock, Globe, Plus, RefreshCw, Save, Search, SlidersHorizontal, Trash2, Undo2 } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { cn, fmtRelative } from "@/lib/utils";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Dialog,
  Dot,
  ErrorBox,
  Field,
  Input,
  PageActionBar,
  Segmented,
  Spinner,
  Switch,
  Textarea,
  Tip,
} from "@/components/ui";

type TimeSettings = Schemas["TimeSettings"];
type HostTime = Schemas["HostTime"];
type HostSettingsResult = Schemas["HostSettingsResult"];
type Server = TimeSettings["servers"][number];

/** The views of the Chrony page: this panel, chronyc's status, every
 * directive as a form, or the files. */
export type ChronyView = "time" | "status" | "settings" | "files";

/** ChronyViewSwitch is the Chrony page's centred Time | Status | Settings |
 * Configuration files strip. */
export function ChronyViewSwitch({ value, onChange }: { value: ChronyView; onChange: (v: ChronyView) => void }) {
  return (
    <div className="flex justify-center border-b border-line px-4 py-2">
      <Segmented<ChronyView>
        value={value}
        onChange={onChange}
        options={[
          { value: "time", label: <><Clock className="size-3.5" /> Time</> },
          { value: "status", label: <><Activity className="size-3.5" /> Status</> },
          { value: "settings", label: <><SlidersHorizontal className="size-3.5" /> Settings</> },
          { value: "files", label: <><Globe className="size-3.5" /> Configuration files</> },
        ]}
      />
    </div>
  );
}

export function fmtOffset(s?: number) {
  if (s === undefined) return "—";
  const a = Math.abs(s);
  const sign = s >= 0 ? "+" : "−";
  if (a < 1e-3) return `${sign}${(a * 1e6).toFixed(0)} µs`;
  if (a < 1) return `${sign}${(a * 1e3).toFixed(2)} ms`;
  return `${sign}${a.toFixed(3)} s`;
}

export const sourceState: Record<string, { label: string; tone: "ok" | "info" | "neutral" | "warn" | "err"; tip: string }> = {
  "*": { label: "in use", tone: "ok", tip: "The source chrony follows right now." },
  "+": { label: "combined", tone: "info", tip: "Good, and averaged with the one in use." },
  "-": { label: "standby", tone: "neutral", tip: "Good, but left out of the average." },
  "?": { label: "unreachable", tone: "warn", tip: "No answer lately: unreachable, or still starting." },
  x: { label: "wrong time", tone: "err", tip: "Disagrees with the other sources (a falseticker): ignored." },
  "~": { label: "unstable", tone: "warn", tip: "Its time varies too much to be used." },
};

/** stateOf is a source's state for display. chronyc's "?" covers both a
 * source that doesn't answer and one whose answers don't pass chrony's
 * tests yet (fewer than three samples, too far, noselect): the reach
 * register (octal) tells which. */
export function stateOf(state: string, reach?: string | number | null): { label: string; tone: "ok" | "info" | "neutral" | "warn" | "err"; tip: string } {
  if (state === "?" && reach != null && reach !== "" && Number.parseInt(String(reach), 8) > 0) {
    return { label: "not usable", tone: "neutral", tip: "It answers, but chrony doesn't use it: still being measured, its answers fail chrony's tests, or it is marked noselect." };
  }
  return sourceState[state] ?? { label: state, tone: "neutral", tip: "" };
}

/** Presets for the server list: what most hosts use. */
const presets: { label: string; tip: string; server: Server }[] = [
  {
    label: "pool.ntp.org",
    tip: "The NTP Pool: volunteer servers worldwide, picked near you by DNS. A pool: chrony uses several.",
    server: { host: "pool.ntp.org", pool: true, nts: false, prefer: false },
  },
  {
    label: "Cloudflare (NTS)",
    tip: "time.cloudflare.com, authenticated with Network Time Security so the answers can't be forged.",
    server: { host: "time.cloudflare.com", pool: false, nts: true, prefer: false },
  },
  {
    label: "Google",
    tip: "time.google.com (note: Google smears leap seconds, so don't mix it with other servers around one).",
    server: { host: "time.google.com", pool: false, nts: false, prefer: false },
  },
];

/** useHostClock ticks the host's clock once a second from the time the
 * host reported (falls back to this browser's clock). */
function useHostClock(now?: string, fetchedAt?: number) {
  const [tick, setTick] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setTick(Date.now()), 1000);
    return () => clearInterval(t);
  }, []);
  if (!now || !fetchedAt) return new Date(tick);
  return new Date(new Date(now).getTime() + (tick - fetchedAt));
}

function fmtIn(d: Date, tz: string | undefined, opts: Intl.DateTimeFormatOptions) {
  try {
    return new Intl.DateTimeFormat(undefined, { ...opts, timeZone: tz || "UTC" }).format(d);
  } catch {
    return new Intl.DateTimeFormat(undefined, { ...opts, timeZone: "UTC" }).format(d);
  }
}

/** ChronyTimePanel renders the page's bottom bar too while it shows (its
 * Discard and Save, then the page's own buttons in `bar`), so the page keeps
 * one bar. */
export function ChronyTimePanel({ bar }: { bar?: ReactNode }) {
  const can = useCan();
  const write = can("system.write");
  const qc = useQueryClient();
  const q = useLiveQuery({
    topic: "status:time", queryKey: ["host-time"],
    queryFn: () => unwrap(api.GET("/system/time")),
  });
  const net = useQuery({
    queryKey: ["network"],
    queryFn: () => unwrap(api.GET("/network")),
    enabled: can("network.read"),
    staleTime: 60_000,
  });
  const [draft, setDraft] = useState<TimeSettings>();
  const [allowText, setAllowText] = useState("");
  const [moreOpen, setMoreOpen] = useState(false);
  const [tzOpen, setTzOpen] = useState(false);
  // Set after a zone change that needs the MME and AMF restarted (phones read the zone from them).
  const [zoneRestart, setZoneRestart] = useState<string>();
  const [setOpen, setSetOpen] = useState(false);

  useEffect(() => {
    if (q.data && !draft) {
      setDraft(q.data.settings);
      setAllowText(q.data.settings.allow.join("\n"));
    }
  }, [q.data, draft]);

  const onSaved = (d: HostTime) => {
    qc.setQueryData(["host-time"], d);
    setDraft(d.settings);
    setAllowText(d.settings.allow.join("\n"));
  };
  const save = useMutation({
    mutationFn: (t: TimeSettings) => unwrap(api.PUT("/system/time", { body: t })),
    onSuccess: onSaved,
  });
  const sync = useMutation({
    mutationFn: () => unwrap(api.POST("/system/time/sync")),
    onSuccess: (d) => qc.setQueryData(["host-time"], d),
  });

  const clock = useHostClock(q.data?.state.now, q.dataUpdatedAt);

  if (q.isPending || !draft)
    return (
      <>
        <div className="min-h-0 flex-1 p-6">{q.error ? <ErrorBox error={q.error} /> : <Spinner />}</div>
        {bar && <PageActionBar className="mt-0 shrink-0">{bar}</PageActionBar>}
      </>
    );
  const st = q.data!.state;
  const tr = st.tracking;
  const tz = st.timezone || "UTC";
  const hint = utcHint(st.timezone, browserZone());
  const allow = allowText.split(/\s+/).filter(Boolean);
  const dirty = JSON.stringify({ ...draft, allow }) !== JSON.stringify(q.data!.settings);
  const hasSources = draft.ubuntu_pools || draft.servers.some((s) => s.host.trim());
  const status: { tone: "ok" | "warn" | "err"; text: string } = !st.chrony_active
    ? { tone: "err", text: "chrony is stopped" }
    : st.synchronized
      ? { tone: "ok", text: "Synchronized" }
      : { tone: "warn", text: "Not synchronized" };
  const gateway = net.data?.routes.find((r) => r.destination === "0.0.0.0/0" && r.gateway)?.gateway;
  const setServer = (i: number, patch: Partial<Server>) =>
    setDraft({ ...draft, servers: draft.servers.map((s, j) => (j === i ? { ...s, ...patch } : s)) });
  const addServer = (s: Server) => {
    if (draft.servers.some((x) => x.host === s.host)) return;
    setDraft({ ...draft, servers: [...draft.servers.filter((x) => x.host.trim()), s] });
  };
  const liveOf = (host: string) => st.sources.filter((s) => s.name === host || s.address === host);

  return (
    <>
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto max-w-5xl space-y-4 px-5 py-5">
        {zoneRestart && <PhonesZoneRestart zone={zoneRestart} />}
        {!zoneRestart && hint && <PhonesUtcHint text={hint} canSet={write} onSet={() => setTzOpen(true)} />}
        {/* The clock */}
        <Card className="overflow-hidden">
          <div className="flex flex-wrap items-center gap-x-8 gap-y-4 px-5 py-4">
            <div className="min-w-0">
              <p className="label-caps">Host time</p>
              <p className="mt-1 text-[34px] leading-10 font-semibold tracking-tight tabular-nums">
                {fmtIn(clock, tz, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false })}
              </p>
              <p className="text-[13px] text-fg-muted">
                {fmtIn(clock, tz, { weekday: "long", year: "numeric", month: "long", day: "numeric" })}
              </p>
            </div>
            <div className="min-w-0">
              <p className="label-caps">Timezone</p>
              <div className="mt-1 flex items-center gap-2">
                <span className="text-[15px] font-medium break-all">{tz}</span>
                {write && (
                  <Button size="sm" variant="outline" onClick={() => setTzOpen(true)}>
                    Change
                  </Button>
                )}
              </div>
              <p className="text-[12px] text-fg-subtle">
                UTC {fmtIn(clock, "UTC", { hour: "2-digit", minute: "2-digit", hour12: false })} · logs and
                configs use UTC
              </p>
            </div>
            <div className="ml-auto flex flex-col items-end gap-2">
              <span className="inline-flex items-center gap-2 text-[14px] font-medium">
                <Dot tone={status.tone} pulse={status.tone === "ok"} />
                {status.text}
              </span>
              {write && (
                <div className="flex gap-2">
                  <Tip
                    content={
                      st.sources.length
                        ? "Measure every time server now and step the clock to them at once (instead of chrony's slow, gradual correction). About 10 seconds."
                        : "chrony has no time servers to sync to: add one below, or set the clock by hand."
                    }
                  >
                    <span>
                      <Button
                        size="sm"
                        variant="primary"
                        disabled={!st.chrony_active || st.sources.length === 0}
                        loading={sync.isPending}
                        onClick={() => sync.mutate()}
                      >
                        <RefreshCw className="size-3.5" /> Sync now
                      </Button>
                    </span>
                  </Tip>
                  <Tip
                    content={
                      st.synchronized
                        ? "The clock follows a time server; chrony would undo a time set by hand. Remove the servers first (an isolated lab)."
                        : "Set the date and time by hand, for a host with no reachable time server."
                    }
                  >
                    <span>
                      <Button size="sm" disabled={st.synchronized} onClick={() => setSetOpen(true)}>
                        Set manually…
                      </Button>
                    </span>
                  </Tip>
                </div>
              )}
            </div>
          </div>
          <dl className="grid grid-cols-2 gap-px border-t border-line bg-line sm:grid-cols-4">
            {[
              {
                k: "Offset",
                v: fmtOffset(tr?.offset),
                tip: "How far the clock is from the time servers right now (positive: fast). chrony corrects it gradually.",
              },
              {
                k: "Stratum",
                v: tr ? String(tr.stratum) : "—",
                tip: "Steps from an atomic or GPS clock: 1 is a server attached to one, 2 a server that follows a stratum 1, and so on. 16 means not synchronized.",
              },
              {
                k: "Following",
                v: tr?.reference
                  ? (st.sources.find((x) => x.address === tr.reference && x.name !== x.address)?.name ?? tr.reference)
                  : "—",
                tip: "The time server chrony follows now.",
              },
              {
                k: "Last update",
                v: tr?.ref_time ? fmtRelative(tr.ref_time) : "—",
                tip: "When chrony last corrected the clock from a server.",
              },
            ].map((x) => (
              <Tip key={x.k} content={x.tip}>
                <div className="min-w-0 cursor-default bg-surface px-5 py-2.5">
                  <dt className="label-caps">{x.k}</dt>
                  <dd className="mt-0.5 truncate text-[14px] tabular-nums">{x.v}</dd>
                </div>
              </Tip>
            ))}
          </dl>
          <ErrorBox error={sync.error} className="mx-5 my-3" />
        </Card>

        {!st.chrony_active && (
          <Callout tone="err" title="chrony isn't running">
            The clock isn't kept in sync. Start chrony.service on the Services page; if it doesn't start, the
            Configuration files view shows its files and History brings back an earlier version.
          </Callout>
        )}

        {/* The servers */}
        <Card>
          <CardHeader
            title="Time servers"
            description="Where chrony gets the time. One good server is enough; three or more let chrony spot a wrong one."
          />
          <div className="space-y-3 px-4 py-4">
            <label className="flex items-start gap-3 rounded-md border border-line px-3 py-2.5 text-[13px]">
              <Switch
                checked={draft.ubuntu_pools}
                disabled={!write}
                onCheckedChange={(v) => setDraft({ ...draft, ubuntu_pools: v })}
                label="Ubuntu NTS pools"
              />
              <span className="min-w-0">
                <span className="font-medium">Ubuntu's time servers</span>{" "}
                <span className="mono text-[12px] text-fg-muted">ntp.ubuntu.com</span>
                <span className="block text-[12px] text-fg-muted">
                  Ubuntu's default: four servers, authenticated with NTS. Needs internet access on TCP 4460 and UDP
                  123.
                </span>
              </span>
              {draft.ubuntu_pools && (
                <span className="ml-auto shrink-0">
                  {(() => {
                    const ub = st.sources.filter((s) => /ubuntu\.com$/.test(s.name));
                    const ok = ub.some((s) => s.state === "*" || s.state === "+" || s.state === "-");
                    return ub.length ? (
                      <Badge tone={ok ? "ok" : "warn"}>{ok ? "answering" : "not answering"}</Badge>
                    ) : null;
                  })()}
                </span>
              )}
            </label>

            {draft.servers.length > 0 && (
              <div className="overflow-hidden rounded-md border border-line">
                <table className="w-full table-fixed border-collapse text-left text-[13px]">
                  <colgroup>
                    <col />
                    <col className="w-[76px]" />
                    <col className="w-[76px]" />
                    <col className="w-[76px]" />
                    <col className="w-[110px]" />
                    <col className="w-10" />
                  </colgroup>
                  <thead>
                    <tr className="bg-surface-2/60">
                      <th className="label-caps px-3 py-1.5 font-normal">Server</th>
                      <th className="label-caps px-2 py-1.5 font-normal">
                        <Tip content="A DNS name that stands for several servers (pool.ntp.org): chrony uses up to four of them.">
                          <span className="cursor-default">Pool</span>
                        </Tip>
                      </th>
                      <th className="label-caps px-2 py-1.5 font-normal">
                        <Tip content="Network Time Security: the server proves its answers are genuine. Only for servers that offer it.">
                          <span className="cursor-default">NTS</span>
                        </Tip>
                      </th>
                      <th className="label-caps px-2 py-1.5 font-normal">
                        <Tip content="Prefer this server over the others when it is good.">
                          <span className="cursor-default">Prefer</span>
                        </Tip>
                      </th>
                      <th className="label-caps px-2 py-1.5 font-normal">Now</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {draft.servers.map((s, i) => {
                      const live = liveOf(s.host.trim());
                      const best = live.find((x) => x.state === "*") ?? live[0];
                      const ss = best ? stateOf(best.state, best.reach) : undefined;
                      return (
                        <tr key={i} className="border-t border-line/60">
                          <td className="px-3 py-1.5">
                            <Input
                              className="mono h-7.5"
                              value={s.host}
                              disabled={!write}
                              placeholder="time.example.net or 10.0.0.1"
                              aria-label="Server name or address"
                              onChange={(e) => setServer(i, { host: e.target.value })}
                            />
                          </td>
                          {(["pool", "nts", "prefer"] as const).map((k) => (
                            <td key={k} className="px-2 py-1.5">
                              <Switch
                                checked={s[k]}
                                disabled={!write}
                                onCheckedChange={(v) => setServer(i, { [k]: v })}
                                label={`${k} for ${s.host || "this server"}`}
                              />
                            </td>
                          ))}
                          <td className="px-2 py-1.5">
                            {ss ? (
                              <Tip content={`${ss.tip}${live.length > 1 ? ` (${live.length} servers from this name)` : ""}`}>
                                <span className="cursor-default">
                                  <Badge tone={ss.tone}>{ss.label}</Badge>
                                </span>
                              </Tip>
                            ) : (
                              <span className="text-[12px] text-fg-subtle">{s.host.trim() ? "not applied" : ""}</span>
                            )}
                          </td>
                          <td className="px-1 py-1.5 text-right">
                            {write && (
                              <Button
                                size="icon"
                                variant="ghost"
                                aria-label={`Remove ${s.host || "server"}`}
                                onClick={() => setDraft({ ...draft, servers: draft.servers.filter((_, j) => j !== i) })}
                              >
                                <Trash2 className="size-3.5" />
                              </Button>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}

            {write && (
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" onClick={() => setDraft({ ...draft, servers: [...draft.servers, { host: "", pool: false, nts: false, prefer: false }] })}>
                  <Plus className="size-3.5" /> Add server
                </Button>
                <span className="text-[12px] text-fg-subtle">or add</span>
                {presets.map((p) => (
                  <Tip key={p.label} content={p.tip}>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={draft.servers.some((x) => x.host === p.server.host)}
                      onClick={() => addServer(p.server)}
                    >
                      {p.label}
                    </Button>
                  </Tip>
                ))}
                {gateway && (
                  <Tip content={`The default gateway (${gateway}): many routers and firewalls answer NTP for their own network.`}>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={draft.servers.some((x) => x.host === gateway)}
                      onClick={() => addServer({ host: gateway, pool: false, nts: false, prefer: false })}
                    >
                      Gateway {gateway}
                    </Button>
                  </Tip>
                )}
              </div>
            )}

            {!hasSources && (
              <Callout tone="warn" title="No time server">
                Without one the clock drifts. Add a server, keep Ubuntu's, or — on an isolated network — set the
                clock by hand and let this host serve its own time (below).
              </Callout>
            )}

            <div className="rounded-md border border-line">
              <button
                type="button"
                className="flex w-full items-center gap-2 px-3 py-2 text-left text-[13px] font-medium"
                onClick={() => setMoreOpen((v) => !v)}
                aria-expanded={moreOpen}
              >
                {moreOpen ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                Serve time to other devices
                <span className="ml-1 font-normal text-fg-muted">
                  {draft.allow.length || allow.length
                    ? `to ${allow.length} network${allow.length === 1 ? "" : "s"}`
                    : "off"}
                  {draft.local_stratum > 0 ? ` · keeps serving at stratum ${draft.local_stratum} without a source` : ""}
                </span>
              </button>
              {moreOpen && (
                <div className="grid gap-4 border-t border-line px-3 py-3 sm:grid-cols-[1fr_220px]">
                  <Field
                    label="Networks that may ask this host for the time"
                    hint="One per line, for example the eNodeBs' and gNodeBs' network (10.0.40.0/24). Base stations need accurate time; this host can be their NTP server. Empty: it serves no one."
                  >
                    <Textarea
                      className="mono"
                      rows={3}
                      disabled={!write}
                      value={allowText}
                      placeholder="10.0.40.0/24"
                      onChange={(e) => setAllowText(e.target.value)}
                    />
                  </Field>
                  <Field
                    label="Keep serving without a source"
                    hint="chrony's local stratum: with no reachable server, answer from this host's own clock at this stratum (10 is usual). 0: off."
                  >
                    <Input
                      type="number"
                      min={0}
                      max={15}
                      className="w-24"
                      disabled={!write}
                      value={draft.local_stratum}
                      onChange={(e) => setDraft({ ...draft, local_stratum: Number(e.target.value) })}
                    />
                  </Field>
                </div>
              )}
            </div>

            <ErrorBox error={save.error} />
          </div>
        </Card>

        {/* Live sources */}
        <Card>
          <CardHeader
            title="Sources now"
            description="Every server chrony is using, as chronyc sources reports it. Refreshes every 5 seconds."
          />
          {st.sources.length === 0 ? (
            <p className="px-4 py-3 text-[13px] text-fg-muted">
              {st.chrony_active ? "chrony has no sources." : "chrony isn't running."}
            </p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left text-[13px]">
                <thead>
                  <tr className="bg-surface-2/60">
                    <th className="label-caps px-4 py-1.5 font-normal">Server</th>
                    <th className="label-caps px-3 py-1.5 font-normal">State</th>
                    <th className="label-caps px-3 py-1.5 text-right font-normal">Stratum</th>
                    <th className="label-caps px-3 py-1.5 text-right font-normal">
                      <Tip content="Of the last 8 polls, how many got an answer.">
                        <span className="cursor-default">Reach</span>
                      </Tip>
                    </th>
                    <th className="label-caps px-3 py-1.5 text-right font-normal">Last sample</th>
                    <th className="label-caps px-3 py-1.5 text-right font-normal">Offset</th>
                    <th className="px-3 py-1.5" />
                  </tr>
                </thead>
                <tbody>
                  {st.sources.map((s) => {
                    const ss = stateOf(s.state, s.reach);
                    const reach = parseInt(s.reach, 8);
                    const answered = Number.isNaN(reach) ? undefined : reach.toString(2).replace(/0/g, "").length;
                    return (
                      <tr key={s.address} className="border-t border-line/60">
                        <td className="px-4 py-1.5">
                          <div className="text-[12.5px] break-all">{s.name}</div>
                          {s.name !== s.address && (
                            <div className="mono text-[11.5px] break-all text-fg-muted">{s.address}</div>
                          )}
                        </td>
                        <td className="px-3 py-1.5">
                          <Tip content={ss.tip || ss.label}>
                            <span className="cursor-default">
                              <Badge tone={ss.tone}>{ss.label}</Badge>
                            </span>
                          </Tip>
                        </td>
                        <td className="px-3 py-1.5 text-right tabular-nums">{s.stratum}</td>
                        <td className="px-3 py-1.5 text-right tabular-nums">
                          {answered === undefined ? "—" : `${answered}/8`}
                        </td>
                        <td className="px-3 py-1.5 text-right tabular-nums text-fg-muted">
                          {s.last_rx > 0 && s.last_rx < 4e9 ? `${fmtAgo(s.last_rx)} ago` : "—"}
                        </td>
                        <td className="px-3 py-1.5 text-right tabular-nums">{fmtOffset(s.offset)}</td>
                        <td className="px-3 py-1.5">{s.nts && <Badge tone="accent">NTS</Badge>}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      </div>

      {tzOpen && (
        <TimezoneDialog
          current={tz}
          onClose={() => setTzOpen(false)}
          onSaved={(d) => {
            qc.setQueryData(["host-time"], d);
            setTzOpen(false);
            if (d.mobility_restart_needed) setZoneRestart(d.state.timezone || "UTC");
          }}
        />
      )}
      {setOpen && (
        <SetTimeDialog
          tz={tz}
          onClose={() => setSetOpen(false)}
          onSaved={(d) => {
            qc.setQueryData(["host-time"], d);
            setSetOpen(false);
          }}
        />
      )}
    </div>
    <PageActionBar className="mt-0 shrink-0">
      {dirty && (
        <Badge tone="warn">
          <Dot tone="warn" /> unsaved changes
        </Badge>
      )}
      {write && dirty && (
        <Button
          variant="ghost"
          size="sm"
          disabled={save.isPending}
          onClick={() => {
            setDraft(q.data!.settings);
            setAllowText(q.data!.settings.allow.join("\n"));
          }}
        >
          <Undo2 className="size-3.5" /> Discard
        </Button>
      )}
      {write && (
        <Tip
          content={
            dirty && !hasSources
              ? "Add a time server, or turn on Ubuntu's, first: chrony needs at least one source."
              : "Applies the time servers now: chrony checks the new settings first, then restarts with them; if it doesn't start, the previous settings come back. Recorded in History."
          }
        >
          <span>
            <Button
              variant="primary"
              disabled={!dirty || !hasSources}
              loading={save.isPending}
              onClick={() => save.mutate({ ...draft, servers: draft.servers.filter((s) => s.host.trim()), allow })}
            >
              <Save className="size-3.5" /> Save
            </Button>
          </span>
        </Tip>
      )}
      {bar}
    </PageActionBar>
    </>
  );
}

export function fmtAgo(s: number) {
  if (s < 120) return `${s}s`;
  if (s < 7200) return `${Math.round(s / 60)}m`;
  return `${Math.round(s / 3600)}h`;
}

function TimezoneDialog({
  current,
  onClose,
  onSaved,
}: {
  current: string;
  onClose: () => void;
  onSaved: (d: HostSettingsResult) => void;
}) {
  const zones = useQuery({
    queryKey: ["timezones"],
    queryFn: () => unwrap(api.GET("/system/timezones")),
    staleTime: Infinity,
  });
  const [q, setQ] = useState("");
  const [pick, setPick] = useState(current);
  const browser = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const list = useMemo(() => {
    const all = zones.data ?? [];
    const words = q.toLowerCase().split(/[\s/_]+/).filter(Boolean);
    return all.filter((z) => {
      const n = z.toLowerCase().replace(/_/g, " ");
      return words.every((w) => n.includes(w));
    });
  }, [zones.data, q]);
  const save = useMutation({
    mutationFn: (timezone: string) => unwrap(api.PUT("/system/host", { body: { timezone } })),
    onSuccess: (d) => onSaved(d),
  });
  const now = new Date();
  return (
    <Dialog
      open
      onOpenChange={(v) => !v && onClose()}
      title="Timezone"
      description="This is the time zone phones show: the MME and AMF send the host's zone to every phone that attaches, and phones set their clock's zone from it. It also sets the host's local time (the command line, the clock above). Logs, configs and Open5GS work in UTC either way. After a change you can restart the MME and AMF so phones pick it up."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={pick === current} loading={save.isPending} onClick={() => save.mutate(pick)}>
            Use {pick}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="relative">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-subtle" />
          <Input
            autoFocus
            className="pl-8"
            placeholder="Search: city, region or country (e.g. new york, europe, utc)"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
        <div className="flex flex-wrap gap-2">
          {["UTC", browser].filter((z, i, a) => z && a.indexOf(z) === i).map((z) => (
            <Button key={z} size="sm" variant={pick === z ? "primary" : "outline"} onClick={() => setPick(z)}>
              {z === "UTC" ? "UTC" : `This browser's: ${z}`}
            </Button>
          ))}
        </div>
        {zones.error && <ErrorBox error={zones.error} />}
        {zones.isLoading && <Spinner />}
        <ul className="max-h-72 overflow-y-auto rounded-md border border-line" role="listbox" aria-label="Timezones">
          {list.slice(0, 400).map((z) => (
            <li key={z}>
              <button
                type="button"
                role="option"
                aria-selected={pick === z}
                onClick={() => setPick(z)}
                className={cn(
                  "flex w-full items-center justify-between gap-3 px-3 py-1.5 text-left text-[13px]",
                  pick === z ? "bg-accent-soft text-accent" : "hover:bg-surface-2",
                )}
              >
                <span className="break-all">{z.replace(/_/g, " ")}</span>
                <span className="shrink-0 text-[12px] text-fg-subtle tabular-nums">
                  {fmtIn(now, z, { hour: "2-digit", minute: "2-digit", hour12: false })}
                </span>
              </button>
            </li>
          ))}
          {zones.data && list.length === 0 && <li className="px-3 py-2 text-[13px] text-fg-muted">No timezone matches.</li>}
        </ul>
        <ErrorBox error={save.error} />
      </div>
    </Dialog>
  );
}

/** toLocalInput formats a date for a datetime-local input (this browser's
 * local time, to the second). */
function toLocalInput(d: Date) {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function SetTimeDialog({ tz, onClose, onSaved }: { tz: string; onClose: () => void; onSaved: (d: HostTime) => void }) {
  const [value, setValue] = useState(() => toLocalInput(new Date()));
  const browserTz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const save = useMutation({
    mutationFn: (time: string) => unwrap(api.POST("/system/time/set", { body: { time } })),
    onSuccess: (d) => onSaved(d),
  });
  const parsed = new Date(value);
  const valid = !Number.isNaN(parsed.getTime());
  return (
    <Dialog
      open
      onOpenChange={(v) => !v && onClose()}
      title="Set the clock by hand"
      description="For a host with no reachable time server (an isolated lab). The time is stepped at once; with a time server added later, chrony takes over."
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate(parsed.toISOString())}>
            Set the clock
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <Field
          label={`Date and time (this browser's timezone, ${browserTz})`}
          hint={valid ? `On the host (${tz}): ${fmtIn(parsed, tz, { dateStyle: "medium", timeStyle: "medium" })}` : "Not a valid date"}
        >
          <Input type="datetime-local" step={1} value={value} onChange={(e) => setValue(e.target.value)} />
        </Field>
        <Button size="sm" variant="outline" onClick={() => setValue(toLocalInput(new Date()))}>
          <Clock className="size-3.5" /> Use this browser's time
        </Button>
        <p className="text-[12px] text-fg-muted">
          SIM authentication, certificates and logs depend on the clock: a large jump can make phones re-attach
          and TLS fail until it's right.
        </p>
        <ErrorBox error={save.error} />
      </div>
    </Dialog>
  );
}
