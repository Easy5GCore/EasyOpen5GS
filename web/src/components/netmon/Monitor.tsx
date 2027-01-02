// Monitor (Speed tests → Monitor): the continuous counterpart to the iperf3
// Run test. The core runs a one-way iperf3 client toward a connected phone's
// iperf3 server app and a ping beside it, both bound to the data network's
// gateway, and streams per-second throughput, round-trip time, jitter and loss
// for live charts until you press Stop (or a safety cap ends it). Nothing is
// stored.
import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Play, Square } from "lucide-react";
import { toast } from "sonner";
import { api, errorMessage, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { Badge, Button, Callout, Card, CardHeader, Empty, ErrorBox, Field, Input, Select, Spinner } from "@/components/ui";
import { RatBadge, SeriesChart } from "@/components/iperf/parts";
import { explainCommand, targetLabel } from "@/lib/iperfcmd";
import { fmtSeconds } from "@/lib/iperf";
import { EMPTY_MONITOR, monitorBadge, seriesPoints, startRequest, type MonitorForm } from "@/lib/netmon";

/** One big current-value tile; sub is the small line beneath (min/avg/max). */
function Tile({ label, value, unit, sub }: { label: string; value: string; unit: string; sub?: string }) {
  return (
    <div className="rounded-md border border-line p-3">
      <div className="text-xs text-fg-muted">{label}</div>
      <div className="text-2xl font-semibold tabular-nums">
        {value}
        <span className="ml-1 text-sm font-normal text-fg-muted">{unit}</span>
      </div>
      {sub && <div className="text-[11px] text-fg-subtle tabular-nums">{sub}</div>}
    </div>
  );
}

const n1 = (v: number | null | undefined) => (v === null || v === undefined || !isFinite(v) ? "–" : v.toFixed(v >= 100 ? 0 : 1));
const n2 = (v: number | null | undefined) => (v === null || v === undefined || !isFinite(v) ? "–" : v.toFixed(2));

export function Monitor() {
  const can = useCan();
  const run = can("netmon.run");
  const qc = useQueryClient();
  const [f, setF] = useState<MonitorForm>({ ...EMPTY_MONITOR });
  const set = (p: Partial<MonitorForm>) => setF((x) => ({ ...x, ...p }));
  const [errors, setErrors] = useState<string[]>([]);
  const [runID, setRunID] = useState<string>();
  const q = useQuery({ queryKey: ["netmon"], queryFn: () => unwrap(api.GET("/netmon")), refetchInterval: 1000 });
  const view = q.data;
  useEffect(() => {
    if (!f.ip && view && view.targets.length > 0) setF((x) => ({ ...x, ip: view.targets.find((t) => !t.busy)?.ip ?? view.targets[0].ip }));
  }, [view, f.ip]);
  const start = useMutation({
    mutationFn: () => {
      const r = startRequest(f, view!.limits);
      setErrors(r.errors);
      if (!r.body) return Promise.reject(new Error(r.errors.join(" ")));
      return unwrap(api.POST("/netmon/start", { body: r.body }));
    },
    onSuccess: (r) => {
      setRunID(r.id);
      void qc.invalidateQueries({ queryKey: ["netmon"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const stop = useMutation({
    mutationFn: (id: string) => unwrap(api.POST("/netmon/{id}/stop", { params: { path: { id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["netmon"] }),
    onError: (e) => toast.error(errorMessage(e)),
  });
  const current = view?.monitors.find((m) => m.id === runID);
  const active = !!current && current.state !== "done";
  const target = view?.targets.find((t) => t.ip === f.ip);
  const cap = view?.defaults.duration_s ?? 0;
  const thr = current ? seriesPoints(current.throughput_mbps, current.elapsed_s) : [];
  const rtt = current ? seriesPoints(current.rtt_ms, current.elapsed_s) : [];
  const jit = current ? seriesPoints(current.jitter_ms, current.elapsed_s) : [];
  return (
    <div className="space-y-4">
      <ErrorBox error={q.error} />
      <Callout tone="info" title="The phone runs the iperf3 server, the core runs the client and a ping">
        Start an iperf3 server app on the phone (several Android iperf3 apps have a server mode; most iOS apps cannot listen) and leave it on its default port. The core then connects to it through the user plane in one direction: download is the core sending; upload is the phone sending (iperf3 -R). A ping beside it measures round-trip time, jitter and loss. The phone must allow incoming connections from the core's gateway address.
      </Callout>
      {view && !view.available && <Callout tone="warn" title="iperf3 is not installed on this host">Install the iperf3 package: the core runs its client from it.</Callout>}
      <Card>
        <CardHeader title="Monitor" description={`A continuous one-way test with live throughput, latency and jitter. It runs until you stop it${cap > 0 ? `, up to ${cap} s` : ""}. Limits come from the iperf3 plan or the built-in bounds.`} />
        {q.isLoading ? (
          <Spinner className="m-6" />
        ) : view && view.targets.length === 0 ? (
          <Empty title="No connected UE">A UE with an IPv4 session in a UE pool shows here as soon as it attaches or registers.</Empty>
        ) : (
          <div className="space-y-4 p-4">
            <div className="grid gap-3 md:grid-cols-3 lg:grid-cols-4">
              <Field label="UE" hint="Connected sessions: device or MSISDN, data network, address, RAT.">
                <Select aria-label="UE" value={f.ip} onChange={(e) => set({ ip: e.target.value })}>
                  {(view?.targets ?? []).map((t) => (
                    <option key={t.ip} value={t.ip}>
                      {targetLabel(t)}
                      {t.busy ? " (monitoring)" : ""}
                    </option>
                  ))}
                </Select>
              </Field>
              <Field label="Phone's server port" hint="The port the phone's iperf3 server listens on (default 5201).">
                <Input aria-label="Port" inputMode="numeric" value={f.port} onChange={(e) => set({ port: e.target.value })} />
              </Field>
              <Field label="Direction" hint="From the phone's view.">
                <Select aria-label="Direction" value={f.direction} onChange={(e) => set({ direction: e.target.value as MonitorForm["direction"] })}>
                  <option value="download">Phone download (core sends)</option>
                  <option value="upload">Phone upload (phone sends, -R)</option>
                </Select>
              </Field>
              <Field label="Protocol" hint="UDP holds a fixed rate and measures loss and jitter.">
                <Select aria-label="Protocol" value={f.protocol} onChange={(e) => set({ protocol: e.target.value as MonitorForm["protocol"] })}>
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </Select>
              </Field>
              <Field label={f.protocol === "udp" ? "Rate (Mbit/s), required" : "Rate (Mbit/s), optional"} hint={`Up to ${view?.limits.max_rate_mbit ?? "…"} Mbit/s. Per stream.`}>
                <Input aria-label="Rate in Mbit/s" inputMode="decimal" placeholder="2" value={f.rateMbit} onChange={(e) => set({ rateMbit: e.target.value })} />
              </Field>
              <Field label="Streams" hint={`1 to ${view?.limits.max_streams ?? "…"}.`}>
                <Input aria-label="Streams" inputMode="numeric" value={f.streams} onChange={(e) => set({ streams: e.target.value })} />
              </Field>
              <Field label="Length (bytes)" hint="Per read or write; empty: iperf3's default.">
                <Input aria-label="Length in bytes" inputMode="numeric" value={f.length} onChange={(e) => set({ length: e.target.value })} />
              </Field>
            </div>
            {target && target.state === "inactive" && <Callout tone="warn">This UE's session is idle: the first packets page it, so the first seconds may be slow.</Callout>}
            {errors.map((e) => (
              <Callout key={e} tone="err">
                {e}
              </Callout>
            ))}
            <div className="flex flex-wrap items-center gap-3">
              <Button disabled={!run || !view || !view.available || start.isPending || !!active || !f.ip || !!target?.busy} onClick={() => start.mutate()} title={run ? undefined : "Needs the netmon.run permission"}>
                <Play className="size-3.5" /> Start
              </Button>
              <Button variant="outline" disabled={!run || !active} onClick={() => current && stop.mutate(current.id)}>
                <Square className="size-3.5" /> Stop
              </Button>
              {!run && <span className="text-sm text-fg-muted">Starting a monitor needs the netmon.run permission (admin and operator).</span>}
            </div>
          </div>
        )}
      </Card>
      {current && (
        <Card>
          <CardHeader
            title={
              <span className="flex flex-wrap items-center gap-2">
                {[current.ue.device_name || current.ue.msisdn?.[0] || current.ue.imsi, current.dnn, current.ip].join(" · ")}
                {current.ue.rat && <RatBadge start={current.ue.rat} end={current.ue.rat} />}
                {(() => {
                  const b = monitorBadge(current);
                  return <Badge tone={b.tone}>{b.label}</Badge>;
                })()}
              </span>
            }
            description={`${current.protocol.toUpperCase()} ${current.direction} · ${fmtSeconds(current.elapsed_s)} in · ${current.samples} sample${current.samples === 1 ? "" : "s"}`}
          />
          <div className="space-y-3 p-4">
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <Tile label="Throughput" value={n1(current.throughput_mbps.current)} unit="Mbit/s" />
              <Tile
                label="Round-trip time"
                value={current.ping_ok ? n1(current.rtt_ms.current) : "–"}
                unit="ms"
                sub={current.ping_ok ? `min ${n1(current.rtt_ms.min)} · avg ${n1(current.rtt_ms.avg)} · max ${n1(current.rtt_ms.max)}` : undefined}
              />
              <Tile label="Jitter" value={current.ping_ok ? n2(current.jitter_ms.current) : "–"} unit="ms" />
              <Tile label="Loss" value={current.ping_ok ? n2(current.loss_pct) : "–"} unit="%" />
            </div>
            {!current.ping_ok && <Callout tone="warn">Latency probe unavailable on this host — showing throughput only.</Callout>}
            <div className="grid gap-3 md:grid-cols-2">
              {thr.length > 0 && <SeriesChart label="Throughput" unit="Mbit/s" points={thr} />}
              {current.ping_ok && rtt.length > 0 && <SeriesChart label="Round-trip time" unit="ms" points={rtt} />}
              {current.ping_ok && jit.length > 0 && <SeriesChart label="Jitter" unit="ms" points={jit} />}
            </div>
            {current.state === "done" && current.reason && <Callout tone={current.status === "failed" ? "err" : "warn"}>{current.reason}</Callout>}
            <div>
              <div className="mb-1 text-xs text-fg-muted">What the core runs (no shell is involved):</div>
              <dl className="divide-y divide-line text-sm">
                {explainCommand(current.command).map((t) => (
                  <div key={t.text} className="grid gap-1 py-1 md:grid-cols-[18rem_1fr]">
                    <dt>
                      <code className="mono">{t.text}</code>
                    </dt>
                    <dd className="text-fg-muted">{t.explain}</dd>
                  </div>
                ))}
              </dl>
            </div>
          </div>
        </Card>
      )}
    </div>
  );
}
