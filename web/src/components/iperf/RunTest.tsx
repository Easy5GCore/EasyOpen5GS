// Run test (iperf3 page): the core runs an iperf3 client toward a connected
// phone's iperf3 server app. The client sets the rate, so this controls it in
// both directions: download is the core sending at the rate, upload is the
// phone's server sending at it (iperf3 -R). The live view is the same /iperf/live
// the Live tab draws; the finished test is stored with the others.
import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Play, Square } from "lucide-react";
import { toast } from "sonner";
import { api, errorMessage, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { Badge, Button, Callout, Card, CardHeader, Empty, ErrorBox, Field, Input, Select, Spinner } from "@/components/ui";
import { RatBadge, SeriesChart } from "@/components/iperf/parts";
import { chartSeries, fmtSeconds, liveRate } from "@/lib/iperf";
import { EMPTY_RUN, explainCommand, runRequest, targetLabel, type RunForm } from "@/lib/iperfcmd";

export function RunTest({ onOpenResult }: { onOpenResult: () => void }) {
  const can = useCan();
  const run = can("iperf.run");
  const qc = useQueryClient();
  const [f, setF] = useState<RunForm>({ ...EMPTY_RUN });
  const set = (p: Partial<RunForm>) => setF((x) => ({ ...x, ...p }));
  const [errors, setErrors] = useState<string[]>([]);
  const [runID, setRunID] = useState<string>();
  const targets = useLiveQuery({ topic: "status:iperf-targets", queryKey: ["iperf-run-targets"], queryFn: () => unwrap(api.GET("/iperf/run/targets")) });
  const live = useLiveQuery({ topic: "status:iperf-live", queryKey: ["iperf-live"], queryFn: () => unwrap(api.GET("/iperf/live")) });
  const d = targets.data;
  const current = d?.runs.find((r) => r.id === runID);
  const running = live.data?.running.find((r) => r.run_id === runID);
  useEffect(() => {
    if (!f.ip && d && d.targets.length > 0) setF((x) => ({ ...x, ip: d.targets.find((t) => !t.busy)?.ip ?? d.targets[0].ip }));
  }, [d, f.ip]);
  const start = useMutation({
    mutationFn: () => {
      const r = runRequest(f, d!.limits);
      setErrors(r.errors);
      if (!r.body) return Promise.reject(new Error(r.errors.join(" ")));
      return unwrap(api.POST("/iperf/run", { body: r.body }));
    },
    onSuccess: (r) => {
      setRunID(r.id);
      void qc.invalidateQueries({ queryKey: ["iperf-run-targets"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const stop = useMutation({
    mutationFn: (id: string) => unwrap(api.POST("/iperf/run/{id}/stop", { params: { path: { id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["iperf-run-targets"] }),
    onError: (e) => toast.error(errorMessage(e)),
  });
  const active = current && current.state !== "done";
  const target = d?.targets.find((t) => t.ip === f.ip);
  const series = chartSeries(running?.history ?? []).filter((s) => s.key === "up" || s.key === "down");
  useEffect(() => {
    if (current?.state === "done") {
      void qc.invalidateQueries({ queryKey: ["iperf"] });
      void qc.invalidateQueries({ queryKey: ["iperf-summary"] });
    }
  }, [current?.state, qc]);
  return (
    <div className="space-y-4">
      <ErrorBox error={targets.error} />
      <Callout tone="info" title="The phone runs the iperf3 server, the core runs the client">
        Start an iperf3 server app on the phone (several Android iperf3 apps have a server mode; most iOS apps cannot listen) and note its port. The core then connects to it through the user plane and sets the rate in both directions: download is the core sending at the rate; upload is the phone sending at the rate the core asks for. The phone must allow incoming connections on that port from the core's gateway address.
      </Callout>
      {d && !d.available && <Callout tone="warn" title="iperf3 is not installed on this host">Install the iperf3 package: the core runs its client from it.</Callout>}
      <Card>
        <CardHeader title="Run test" description="Pick a connected UE and set the test. Limits come from the iperf3 plan (longest test, bit rate limit) or the built-in bounds." />
        {targets.isLoading ? (
          <Spinner className="m-6" />
        ) : d && d.targets.length === 0 ? (
          <Empty title="No connected UE">A UE with an IPv4 session in a UE pool shows here as soon as it attaches or registers.</Empty>
        ) : (
          <div className="space-y-4 p-4">
            <div className="grid gap-3 md:grid-cols-3 lg:grid-cols-4">
              <Field label="UE" hint="Connected sessions: device or MSISDN, data network, address, RAT.">
                <Select aria-label="UE" value={f.ip} onChange={(e) => set({ ip: e.target.value })}>
                  {(d?.targets ?? []).map((t) => (
                    <option key={t.ip} value={t.ip}>
                      {targetLabel(t)}
                      {t.busy ? " (testing)" : ""}
                    </option>
                  ))}
                </Select>
              </Field>
              <Field label="Phone's server port" hint="The port the phone's iperf3 server listens on (default 5201).">
                <Input aria-label="Port" inputMode="numeric" value={f.port} onChange={(e) => set({ port: e.target.value })} />
              </Field>
              <Field label="Protocol" hint="UDP holds a fixed rate and measures loss and jitter.">
                <Select aria-label="Protocol" value={f.protocol} onChange={(e) => set({ protocol: e.target.value as RunForm["protocol"] })}>
                  <option value="tcp">TCP</option>
                  <option value="udp">UDP</option>
                </Select>
              </Field>
              <Field label="Direction" hint="From the phone's view.">
                <Select aria-label="Direction" value={f.direction} onChange={(e) => set({ direction: e.target.value as RunForm["direction"] })}>
                  <option value="download">Phone download (core sends)</option>
                  <option value="upload">Phone upload (phone sends, -R)</option>
                </Select>
              </Field>
              <Field label={f.protocol === "udp" ? "Rate (Mbit/s), required" : "Rate (Mbit/s), optional"} hint={`Up to ${d?.limits.max_rate_mbit ?? "…"} Mbit/s. Per stream.`}>
                <Input aria-label="Rate in Mbit/s" inputMode="decimal" placeholder="2" value={f.rateMbit} onChange={(e) => set({ rateMbit: e.target.value })} />
              </Field>
              <Field label="Duration (s)" hint={`Up to ${d?.limits.max_duration_s ?? "…"} s.`}>
                <Input aria-label="Duration in seconds" inputMode="numeric" value={f.duration} onChange={(e) => set({ duration: e.target.value })} />
              </Field>
              <Field label="Streams" hint={`1 to ${d?.limits.max_streams ?? "…"}.`}>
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
              <Button disabled={!run || !d || !d.available || start.isPending || !!active || !f.ip} onClick={() => start.mutate()} title={run ? undefined : "Needs the iperf.run permission"}>
                <Play className="size-3.5" /> Start
              </Button>
              <Button variant="outline" disabled={!run || !active} onClick={() => current && stop.mutate(current.id)}>
                <Square className="size-3.5" /> Stop
              </Button>
              {!run && <span className="text-sm text-fg-muted">Starting a test needs the iperf.run permission (admin and operator).</span>}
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
                {running && <RatBadge start={running.rat_start} end={running.ue.rat} />}
                <Badge tone={current.state === "done" ? (current.status === "ok" ? "ok" : current.status === "aborted" ? "warn" : "err") : "info"}>
                  {current.state === "done" ? (current.status === "ok" ? "Finished" : current.status === "aborted" ? "Aborted" : "Failed") : current.state === "stopping" ? "Stopping" : "Running"}
                </Badge>
              </span>
            }
            description={`${current.protocol.toUpperCase()} ${current.direction}${current.rate_mbit ? ` at ${current.rate_mbit} Mbit/s` : ""} · ${current.streams} stream${current.streams === 1 ? "" : "s"} · ${current.duration_s} s${running ? ` · ${fmtSeconds(running.elapsed_s)} in` : ""}`}
          />
          <div className="space-y-3 p-4">
            {running && <div className="text-2xl font-semibold tabular-nums">{liveRate(running)}</div>}
            {series.length > 0 && (
              <div className="grid gap-3 md:grid-cols-2">
                {series.map((s) => (
                  <SeriesChart key={s.key} label={s.label} unit={s.unit} points={s.points} />
                ))}
              </div>
            )}
            {current.state === "done" && current.reason && <Callout tone={current.status === "failed" ? "err" : "warn"}>{current.reason}</Callout>}
            {current.state === "done" && current.result_id > 0 && (
              <Button variant="outline" size="sm" onClick={onOpenResult}>
                Open it in Results
              </Button>
            )}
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
