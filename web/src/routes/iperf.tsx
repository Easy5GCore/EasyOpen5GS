// iperf3: phones on the UE pools run iperf3 against the core's gateway
// addresses; every test is logged with its statistics, the UE that ran it, the
// RAT (4G or 5G, at the start and the end) and the user-plane setup. Results,
// Live, Summary, Server (the core plan's iperf block, deployed like the rest
// of the plan) and Help (the phone commands).
import { SpeedToolSwitch } from "@/components/speedtests/ToolSwitch";
import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Copy, Download, Activity, Play, RefreshCw, Save, Trash2, Undo2 } from "lucide-react";
import { toast } from "sonner";
import { api, errorMessage, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { Page } from "@/components/layout/AppShell";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  Dialog,
  Dot,
  Empty,
  ErrorBox,
  Field,
  Input,
  PageActionBar,
  PageHeader,
  Segmented,
  Select,
  Spinner,
  Table,
  Td,
  Th,
} from "@/components/ui";
import { RatBadge, SeriesChart } from "@/components/iperf/parts";
import { PhoneCommandBuilder } from "@/components/iperf/PhoneCommandBuilder";
import { RunTest } from "@/components/iperf/RunTest";
import { IPerfCard } from "@/components/core/IPerfCard";
import { DeployStep, draftProblemsTitle, ProblemList, ReviewStep } from "@/components/core/CoreDeploy";
import { useCoreDraft } from "@/components/core/useCoreDraft";
import {
  DIRECTION_HINT,
  EMPTY_FILTER,
  RANGES,
  chartSeries,
  dash,
  exportURL,
  filterActive,
  filterQuery,
  fmtBps,
  fmtBytes,
  fmtLocal,
  fmtPct,
  fmtRtt,
  fmtSeconds,
  liveRate,
  phoneCommands,
  resultRow,
  summaryLines,
  validateIPerfSearch,
  validateRetention,
  type IPerfFilter,
  type IPerfRange,
  type IPerfResult,
  type IPerfTab,
} from "@/lib/iperf";

export { validateIPerfSearch };

const PAGE = 50;

function download(href: string) {
  const a = document.createElement("a");
  a.href = href;
  a.rel = "noopener";
  document.body.appendChild(a);
  a.click();
  a.remove();
}

/** The filters, shared by Results and Summary. */
function FilterBar({
  f,
  set,
  setups,
}: {
  f: IPerfFilter;
  set: (p: Partial<IPerfFilter>) => void;
  setups: { key: string; label: string }[];
}) {
  return (
    <Card className="mb-4">
      <div className="flex flex-wrap items-end gap-3 p-3">
        <Field label="Time">
          <Select aria-label="Time range" value={f.range} onChange={(e) => set({ range: e.target.value as IPerfRange })}>
            {RANGES.map((r) => (
              <option key={r.value} value={r.value}>
                {r.label}
              </option>
            ))}
          </Select>
        </Field>
        {f.range === "custom" && (
          <>
            <Field label="From">
              <Input type="datetime-local" aria-label="From" value={f.from} onChange={(e) => set({ from: e.target.value })} />
            </Field>
            <Field label="To">
              <Input type="datetime-local" aria-label="To" value={f.to} onChange={(e) => set({ to: e.target.value })} />
            </Field>
          </>
        )}
        <Field label="IMSI">
          <Input
            aria-label="IMSI"
            placeholder="001010000000001"
            inputMode="numeric"
            className="w-44"
            value={f.imsi}
            onChange={(e) => set({ imsi: e.target.value.replace(/[^0-9]/g, "") })}
          />
        </Field>
        <Field label="MSISDN">
          <Input
            aria-label="MSISDN"
            placeholder="15555550101"
            className="w-40"
            value={f.msisdn}
            onChange={(e) => set({ msisdn: e.target.value.replace(/[^0-9+]/g, "") })}
          />
        </Field>
        <Field label="RAT">
          <Select aria-label="RAT" value={f.rat} onChange={(e) => set({ rat: e.target.value as IPerfFilter["rat"] })}>
            <option value="">Any</option>
            <option value="4g">4G LTE</option>
            <option value="5g">5G NR</option>
            <option value="wifi">Wi-Fi</option>
            <option value="unknown">UE not found</option>
          </Select>
        </Field>
        <Field label="Protocol">
          <Select aria-label="Protocol" value={f.protocol} onChange={(e) => set({ protocol: e.target.value as IPerfFilter["protocol"] })}>
            <option value="">Any</option>
            <option value="tcp">TCP</option>
            <option value="udp">UDP</option>
          </Select>
        </Field>
        <Field label="Direction">
          <Select aria-label="Direction" value={f.direction} onChange={(e) => set({ direction: e.target.value as IPerfFilter["direction"] })}>
            <option value="">Any</option>
            <option value="upload">Upload</option>
            <option value="download">Download</option>
            <option value="bidir">Both ways</option>
          </Select>
        </Field>
        <Field label="Started by">
          <Select aria-label="Started by" value={f.initiated} onChange={(e) => set({ initiated: e.target.value as IPerfFilter["initiated"] })}>
            <option value="">Anyone</option>
            <option value="phone">Phone (its client)</option>
            <option value="core">Core (Run test)</option>
          </Select>
        </Field>
        <Field label="Outcome">
          <Select aria-label="Outcome" value={f.status} onChange={(e) => set({ status: e.target.value as IPerfFilter["status"] })}>
            <option value="">Any</option>
            <option value="ok">Finished</option>
            <option value="aborted">Aborted</option>
            <option value="failed">Failed</option>
          </Select>
        </Field>
        <Field label="Data network">
          <Input aria-label="Data network" placeholder="internet" className="w-36" value={f.dnn} onChange={(e) => set({ dnn: e.target.value })} />
        </Field>
        <Field label="User-plane setup">
          <Select aria-label="User-plane setup" className="max-w-72" value={f.setup} onChange={(e) => set({ setup: e.target.value })}>
            <option value="">Any</option>
            {f.setup && !setups.some((s) => s.key === f.setup) && <option value={f.setup}>{f.setup}</option>}
            {setups.map((s) => (
              <option key={s.key} value={s.key}>
                {s.label}
              </option>
            ))}
          </Select>
        </Field>
        {filterActive(f) && (
          <Button variant="ghost" size="sm" onClick={() => set({ ...EMPTY_FILTER })}>
            Clear filters
          </Button>
        )}
      </div>
    </Card>
  );
}

function ResultDialog({ id, onClose }: { id: number; onClose: () => void }) {
  const q = useQuery({
    queryKey: ["iperf-test", id],
    queryFn: () => unwrap(api.GET("/iperf/{id}", { params: { path: { id } } })),
  });
  const r = q.data;
  const row = (k: string, v: React.ReactNode) => (
    <tr key={k}>
      <td className="py-1 pr-4 align-top text-fg-muted">{k}</td>
      <td className="py-1 break-all">{v}</td>
    </tr>
  );
  const series = useMemo(() => (r ? chartSeries(r.intervals ?? []) : []), [r]);
  const tcp = r?.protocol === "tcp";
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()} title={`iperf3 test #${id}`} wide>
      <ErrorBox error={q.error} />
      {q.isLoading && <Spinner />}
      {r && (
        <div className="space-y-4 text-sm">
          {r.status !== "ok" && (
            <Callout tone={r.status === "failed" ? "err" : "warn"} title={r.status === "failed" ? "The test failed" : "The test ended early"}>
              {r.reason || "iperf3 gave no reason."} Whatever was measured before is shown.
            </Callout>
          )}
          <table className="w-full">
            <tbody>
              {row("Time", fmtLocal(r.time))}
              {row("RAT", <RatBadge start={r.rat_start} end={r.rat_end} />)}
              {row(
                "UE",
                r.ue.known
                  ? [r.ue.device_name, r.ue.imsi, ...(r.ue.msisdn ?? [])].filter(Boolean).join(" · ")
                  : "Not found: no session held this address when the test finished",
              )}
              {r.ue.known && row("Session", `${r.ue.dnn || dash}${r.ue.radio_name ? `, ${r.ue.radio_name}` : ""}${r.ue.tac ? `, TAC ${r.ue.tac}` : ""}${r.ue.cell_id ? `, cell ${r.ue.cell_id}` : ""}`)}
              {row("Phone", `${r.client_ip}:${r.client_port}`)}
              {row("Server", `${r.server_addr}:${r.server_port} (instance ${r.instance})`)}
              {row("Test", `${r.protocol.toUpperCase()}, ${r.direction} (${DIRECTION_HINT[r.direction]}), ${r.streams} stream${r.streams === 1 ? "" : "s"}, block ${fmtBytes(r.block_size)}${r.target_bps ? `, target ${fmtBps(r.target_bps)}` : ""}`)}
              {row("Duration", `${fmtSeconds(r.elapsed_s)} ran${r.duration_s ? ` of ${fmtSeconds(r.duration_s)} asked` : ""}${r.omit_s ? `, first ${r.omit_s} s omitted` : ""}`)}
              {r.up_bps != null && row("Upload (phone to core)", `${fmtBps(r.up_bps)} · ${fmtBytes(r.up_bytes)}`)}
              {r.down_bps != null && row("Download (core to phone)", `${fmtBps(r.down_bps)} · ${fmtBytes(r.down_bytes)}`)}
              {tcp && r.retransmits != null && row("TCP retransmits (core's sending side)", r.retransmits)}
              {tcp && r.rtt_mean_us != null && row("TCP round-trip time", `mean ${fmtRtt(r.rtt_mean_us)}, min ${fmtRtt(r.rtt_min_us)}, max ${fmtRtt(r.rtt_max_us)}`)}
              {tcp && r.cwnd_max_bytes != null && row("Largest congestion window", fmtBytes(r.cwnd_max_bytes))}
              {!tcp && r.lost_percent != null && row("UDP loss (phone's stream)", `${fmtPct(r.lost_percent)} (${r.lost_packets ?? 0} of ${r.packets ?? 0} packets), ${r.out_of_order ?? 0} out of order`)}
              {!tcp && r.jitter_ms != null && row("UDP jitter", `${r.jitter_ms.toFixed(3)} ms`)}
              {row("CPU", `server ${r.cpu_server_pct != null ? `${r.cpu_server_pct.toFixed(1)}%` : dash}, phone ${r.cpu_client_pct != null ? `${r.cpu_client_pct.toFixed(1)}%` : "not reported"}`)}
              {r.congestion && row("Congestion control", r.congestion)}
              {row("iperf3", r.iperf_version || dash)}
              {row("User-plane setup", r.user_plane.key || dash)}
            </tbody>
          </table>
          {series.length > 0 ? (
            <div className="grid gap-3 md:grid-cols-2">
              {series.map((s) => (
                <SeriesChart key={s.key} label={s.label} unit={s.unit} points={s.points} />
              ))}
            </div>
          ) : (
            <p className="text-fg-muted">No per-second points were recorded for this test.</p>
          )}
          {r.intervals_thinned && <p className="text-xs text-fg-muted">The test was long: the charts show evenly thinned points.</p>}
          {r.raw_json && (
            <details>
              <summary className="cursor-pointer text-xs font-medium text-fg-muted">The server's raw iperf3 JSON events</summary>
              <pre className="mt-1 max-h-64 overflow-auto rounded-md border border-line bg-surface-2 p-2 font-mono text-xs whitespace-pre-wrap">{r.raw_json}</pre>
            </details>
          )}
        </div>
      )}
    </Dialog>
  );
}

function ResultsTab({ f, write, query }: { f: IPerfFilter; write: boolean; query: Record<string, string> }) {
  const qc = useQueryClient();
  const [page, setPage] = useState(0);
  const [open, setOpen] = useState<number>();
  const [del, setDel] = useState<IPerfResult>();
  const key = JSON.stringify(query);
  useEffect(() => setPage(0), [key]);
  const q = useLiveQuery({
    topic: "status:iperf-tests", mode: "invalidate", queryKey: ["iperf", key, page],
    queryFn: () => unwrap(api.GET("/iperf", { params: { query: { ...query, limit: PAGE, offset: page * PAGE } as never } })),
    placeholderData: (p) => p,
  });
  const remove = useMutation({
    mutationFn: (id: number) => unwrap(api.DELETE("/iperf/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      toast.success("Test deleted");
      setDel(undefined);
      void qc.invalidateQueries({ queryKey: ["iperf"] });
      void qc.invalidateQueries({ queryKey: ["iperf-summary"] });
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const rows = useMemo(() => (q.data?.items ?? []).map((r) => ({ r, row: resultRow(r) })), [q.data]);
  const total = q.data?.total ?? 0;
  const pages = Math.max(1, Math.ceil(total / PAGE));
  return (
    <>
      <ErrorBox error={q.error} className="mb-4" />
      <Card>
        {q.isLoading ? (
          <Spinner className="m-6" />
        ) : rows.length === 0 ? (
          <Empty icon={<Activity className="size-6" />} title={filterActive(f) ? "No tests match" : "No iperf3 tests yet"}>
            {filterActive(f) ? "Change or clear the filters." : "Run an iperf3 client on a phone against the core: the Help tab has the exact commands."}
          </Empty>
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>Time</Th>
                <Th>UE</Th>
                <Th>RAT</Th>
                <Th>Data network</Th>
                <Th>Test</Th>
                <Th className="text-right">Throughput</Th>
                <Th>Details</Th>
                <Th>Outcome</Th>
                <Th />
              </tr>
            </thead>
            <tbody>
              {rows.map(({ r, row }) => (
                <tr key={row.id} className="hover:bg-surface-2">
                  <Td className="whitespace-nowrap">
                    <button type="button" className="text-left text-accent hover:underline" onClick={() => setOpen(row.id)}>
                      {row.time}
                    </button>
                  </Td>
                  <Td>
                    <div className={row.known ? "font-medium" : "font-medium text-fg-muted"}>
                      {row.known ? (
                        <Link to="/speedtests/iperf" search={{ imsi: row.imsi }} className="hover:underline" title="All tests of this UE">
                          {row.ueName}
                        </Link>
                      ) : (
                        row.ueName
                      )}
                    </div>
                    <div className="text-xs text-fg-muted">{row.ueDetail}</div>
                  </Td>
                  <Td>
                    <RatBadge start={r.rat_start} end={r.rat_end} />
                  </Td>
                  <Td>{row.dnn}</Td>
                  <Td className="whitespace-nowrap">
                    {row.protocol} {row.direction.toLowerCase()}
                    <div className="text-xs text-fg-muted">
                      {row.streams} stream{row.streams === 1 ? "" : "s"} · {row.elapsed}
                    </div>
                    <div className="text-xs text-fg-muted" title={row.initiator === "Core" ? `Started from the core${row.startedBy ? ` by ${row.startedBy}` : ""}` : "The phone's client ran against the core's server"}>
                      {row.initiator === "Core" ? `Core-initiated${row.asked ? ` at ${row.asked}` : ""}` : "Phone-initiated"}
                    </div>
                  </Td>
                  <Td className="text-right whitespace-nowrap tabular-nums font-medium">
                    {row.rate}
                    {r.direction === "bidir" && (
                      <div className="text-xs font-normal text-fg-muted">
                        ↑ {row.up} · ↓ {row.down}
                      </div>
                    )}
                  </Td>
                  <Td className="text-xs text-fg-muted">{row.extra || dash}</Td>
                  <Td>
                    <Badge tone={row.statusTone} title={row.reason || undefined}>
                      {row.status}
                    </Badge>
                  </Td>
                  <Td className="text-right">
                    {write && (
                      <Button variant="ghost" size="icon" aria-label="Delete test" onClick={() => setDel(r)}>
                        <Trash2 className="size-4" />
                      </Button>
                    )}
                  </Td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>
      {total > PAGE && (
        <div className="mt-3 flex items-center justify-center gap-3 text-sm">
          <Button size="sm" variant="outline" disabled={page === 0} onClick={() => setPage(page - 1)}>
            Newer
          </Button>
          <span className="text-fg-muted">
            Page {page + 1} of {pages} · {total} tests
          </span>
          <Button size="sm" variant="outline" disabled={page + 1 >= pages} onClick={() => setPage(page + 1)}>
            Older
          </Button>
        </div>
      )}
      {open !== undefined && <ResultDialog id={open} onClose={() => setOpen(undefined)} />}
      <Confirm
        open={!!del}
        onOpenChange={(o) => !o && setDel(undefined)}
        title="Delete this test?"
        confirmLabel="Delete"
        danger
        loading={remove.isPending}
        onConfirm={() => del && remove.mutate(del.id)}
      >
        The test of {del ? fmtLocal(del.time) : ""} is removed for good. Export first if you need it.
      </Confirm>
    </>
  );
}

function LiveTab({ canRun }: { canRun: boolean }) {
  const qc = useQueryClient();
  const stop = useMutation({
    mutationFn: (id: string) => unwrap(api.POST("/iperf/run/{id}/stop", { params: { path: { id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["iperf-live"] }),
    onError: (e) => toast.error(errorMessage(e)),
  });
  const q = useLiveQuery({ topic: "status:iperf-live", queryKey: ["iperf-live"], queryFn: () => unwrap(api.GET("/iperf/live")) });
  const live = q.data;
  const tone = (s: string) => (s === "busy" ? "warn" : s === "listening" ? "ok" : "neutral");
  return (
    <div className="space-y-4">
      <ErrorBox error={q.error} />
      {q.isLoading && <Spinner className="m-6" />}
      {live && live.running.length === 0 && (
        <Card>
          <Empty icon={<Activity className="size-6" />} title="No test is running">
            A running test appears here within a second or two, with its rate updating every interval.
          </Empty>
        </Card>
      )}
      {live?.running.map((r) => {
        const series = chartSeries(r.history ?? []).filter((s) => s.key === "up" || s.key === "down");
        return (
          <Card key={r.run_id || `${r.server_addr}:${r.server_port}`}>
            <CardHeader
              title={
                <span className="flex flex-wrap items-center gap-2">
                  {r.ue.known ? r.ue.device_name || r.ue.imsi : `Unknown UE ${r.client_ip}`}
                  <RatBadge start={r.rat_start} end={r.ue.rat} />
                  <Badge>{r.protocol.toUpperCase()}</Badge>
                  <Badge tone="info">{r.direction === "bidir" ? "both ways" : r.direction}</Badge>
                  {r.initiated_by === "core" && <Badge tone="warn">core-initiated{r.target_bps ? ` at ${fmtBps(r.target_bps)}` : ""}</Badge>}
                  {r.run_id && canRun && (
                    <Button variant="outline" size="sm" onClick={() => stop.mutate(r.run_id!)}>
                      Stop
                    </Button>
                  )}
                </span>
              }
              description={`${r.initiated_by === "core" ? `${r.server_addr} to the phone ${r.client_ip}:${r.client_port}` : `${r.client_ip}:${r.client_port} to ${r.server_addr}:${r.server_port}`} · ${r.streams} stream${r.streams === 1 ? "" : "s"} · ${fmtSeconds(r.elapsed_s)}${r.duration_s ? ` of ${fmtSeconds(r.duration_s)}` : ""}`}
            />
            <div className="space-y-3 p-4">
              <div className="text-2xl font-semibold tabular-nums">{liveRate(r)}</div>
              <div className="grid gap-3 md:grid-cols-2">
                {series.map((s) => (
                  <SeriesChart key={s.key} label={s.label} unit={s.unit} points={s.points} />
                ))}
              </div>
            </div>
          </Card>
        );
      })}
      <Card>
        <CardHeader title="Server instances" description="Each instance serves one test at a time. Reported every 10 seconds by the iperf3 service; empty while it is off." />
        <div className="flex flex-wrap gap-2 p-4">
          {live && live.instances.length === 0 && <span className="text-sm text-fg-muted">No instance is reporting. Turn the server on under Server, or deploy it.</span>}
          {live?.instances.map((i) => (
            <Badge key={`${i.server_addr}:${i.server_port}`} tone={tone(i.state)} title={i.message || undefined}>
              <Dot tone={tone(i.state)} /> {i.server_addr}:{i.server_port} {i.state}
            </Badge>
          ))}
        </div>
      </Card>
    </div>
  );
}

function useSummary(query: Record<string, string>) {
  return useLiveQuery({
    topic: "status:iperf-tests", mode: "invalidate", queryKey: ["iperf-summary", JSON.stringify(query)],
    queryFn: () => unwrap(api.GET("/iperf/summary", { params: { query: query as never } })),
  });
}

function SummaryTable({
  title,
  description,
  groups,
  onPick,
}: {
  title: string;
  description: string;
  groups: Parameters<typeof summaryLines>[0];
  onPick?: (key: string) => void;
}) {
  const lines = summaryLines(groups);
  return (
    <Card className="mb-4">
      <CardHeader title={title} description={description} />
      {lines.length === 0 ? (
        <Empty title="Nothing to summarise" />
      ) : (
        <Table>
          <thead>
            <tr>
              <Th>Group</Th>
              <Th className="text-right">Tests</Th>
              <Th>Direction</Th>
              <Th>Protocol</Th>
              <Th className="text-right">Median</Th>
              <Th className="text-right">p10</Th>
              <Th className="text-right">p90</Th>
              <Th className="text-right">Best</Th>
              <Th>Medians of</Th>
            </tr>
          </thead>
          <tbody>
            {lines.map((l, i) => (
              <tr key={`${l.key}-${i}`} className="hover:bg-surface-2">
                <Td>
                  {l.label &&
                    (onPick && l.key ? (
                      <button type="button" className="text-left text-accent hover:underline" onClick={() => onPick(l.key)}>
                        {l.label}
                      </button>
                    ) : (
                      l.label
                    ))}
                </Td>
                <Td className="text-right tabular-nums">
                  {l.tests > 0 ? l.tests : ""}
                  {l.failed > 0 && <span className="text-fg-muted"> ({l.failed} not finished)</span>}
                </Td>
                <Td>{l.direction}</Td>
                <Td>{l.protocol}</Td>
                <Td className="text-right tabular-nums font-medium">
                  {l.median} {l.top && <Badge tone="ok">best</Badge>}
                </Td>
                <Td className="text-right tabular-nums">{l.p10}</Td>
                <Td className="text-right tabular-nums">{l.p90}</Td>
                <Td className="text-right tabular-nums">{l.best}</Td>
                <Td className="text-xs text-fg-muted">{l.extra}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

function SummaryTab({ q, pickUE, pickSetup }: { q: ReturnType<typeof useSummary>; pickUE: (imsi: string) => void; pickSetup: (key: string) => void }) {
  if (q.isLoading) return <Spinner className="m-6" />;
  const s = q.data;
  return (
    <>
      <ErrorBox error={q.error} className="mb-4" />
      {s?.truncated && (
        <Callout tone="warn" className="mb-4" title="Newest tests only">
          More tests match than the summary reads ({s.considered}); narrow the time range.
        </Callout>
      )}
      {s && (
        <>
          <SummaryTable
            title="By RAT"
            description="4G LTE against 5G NR (and tests that moved between them, such as 4G → 5G). Throughput in Mbit/s of the finished tests; p10 and p90 are the 10th and 90th percentile."
            groups={s.by_rat}
          />
          {s.by_initiator.length > 1 && (
            <SummaryTable
              title="By who started the test"
              description="Tests the phone ran with its own client against the core's server, against tests the core ran toward the phone's iperf3 server (Run test). A core-started test holds the rate you set, so compare like with like."
              groups={s.by_initiator}
            />
          )}
          <SummaryTable
            title="By user-plane setup"
            description="Tests of the same UPF and SGW-U backend, workers, batch sizes and core build, newest setup first, so an A/B comparison groups itself. The best median of each direction and protocol is marked."
            groups={s.by_setup}
            onPick={pickSetup}
          />
          <SummaryTable title="By UE" description="Per phone, most tests first. Tests whose UE was not found are grouped together." groups={s.by_ue} onPick={pickUE} />
        </>
      )}
    </>
  );
}

function RetentionCard({ write }: { write: boolean }) {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["iperf-settings"], queryFn: () => unwrap(api.GET("/iperf/settings")) });
  const [count, setCount] = useState("");
  const [days, setDays] = useState("");
  useEffect(() => {
    if (q.data) {
      setCount(String(q.data.max_results));
      setDays(String(q.data.max_age_days));
    }
  }, [q.data]);
  const problem = validateRetention(count, days);
  const dirty = !!q.data && (count !== String(q.data.max_results) || days !== String(q.data.max_age_days));
  const save = useMutation({
    mutationFn: () => unwrap(api.PUT("/iperf/settings", { body: { max_results: Number(count), max_age_days: Number(days) } })),
    onSuccess: (d) => {
      qc.setQueryData(["iperf-settings"], d);
      void qc.invalidateQueries({ queryKey: ["iperf"] });
      void qc.invalidateQueries({ queryKey: ["iperf-summary"] });
      toast.success("Retention saved");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  return (
    <Card>
      <CardHeader
        title="Retention"
        description="Tests beyond either limit are deleted, oldest first: right after you save and then every hour. 0 turns a limit off. Applies at once; no deployment needed."
      />
      <ErrorBox error={q.error} className="mx-4" />
      <div className="flex flex-wrap items-end gap-4 p-4">
        <Field label="Tests to keep" hint="Default 10000.">
          <Input aria-label="Tests to keep" inputMode="numeric" className="w-40" disabled={!write || !q.data} value={count} onChange={(e) => setCount(e.target.value)} />
        </Field>
        <Field label="Days to keep" hint="Default 90.">
          <Input aria-label="Days to keep" inputMode="numeric" className="w-40" disabled={!write || !q.data} value={days} onChange={(e) => setDays(e.target.value)} />
        </Field>
        {write && (
          <Button variant="outline" disabled={!dirty || !!problem} loading={save.isPending} onClick={() => save.mutate()}>
            <Save className="size-3.5" /> Save retention
          </Button>
        )}
      </div>
      {problem && write && <p className="px-4 pb-3 text-xs text-err">{problem}</p>}
    </Card>
  );
}

type Stage = "edit" | "review" | "deploy";

/** The Server tab: the core plan's iperf block (the same card as Core setup's Data networks step), then review and deploy. */
function ServerTab({ iperfWrite }: { iperfWrite: boolean }) {
  const c = useCoreDraft();
  const [stage, setStage] = useState<Stage>("edit");
  const [toReview, setToReview] = useState(false);
  const view = useLiveQuery({ topic: "status:iperf-server", queryKey: ["iperf-server"], queryFn: () => unwrap(api.GET("/iperf/server")) });
  if (!c.work || !c.st.data) {
    return (
      <>
        <ErrorBox error={c.st.error} />
        {!c.st.error && <Spinner />}
      </>
    );
  }
  const problems = (c.st.data.problems ?? []).filter((p) => p.field.startsWith("iperf."));
  const review = async () => {
    setToReview(true);
    const ok = await c.saveNow();
    setToReview(false);
    if (ok) setStage("review");
  };
  return (
    <div className="space-y-4">
      <ErrorBox error={c.save.error} />
      {problems.length > 0 && stage === "edit" && (
        <Callout tone={problems.some((p) => p.severity === "error") ? "warn" : "info"} title={draftProblemsTitle(problems)}>
          <ProblemList problems={problems} goStep={() => undefined} />
        </Callout>
      )}
      {view.data?.draft_differs && stage === "edit" && !c.dirty && !c.unsaved && (
        <Callout tone="info" title="The draft differs from what runs">
          Review & deploy to apply the iperf3 settings. Only the iperf3 service and its firewall ports change; the Open5GS functions are not touched.
        </Callout>
      )}
      {stage === "edit" && (
        <>
          <fieldset disabled={!c.writable} className="min-w-0">
            <IPerfCard site={c.work} set={c.set} problems={c.st.data.problems ?? []} />
          </fieldset>
          <RetentionCard write={iperfWrite} />
          <PageActionBar>
            {c.writable ? null : <Badge>read-only</Badge>}
            {c.dirty && (
              <Badge tone="warn">
                <Dot tone="warn" /> unsaved changes
              </Badge>
            )}
            {c.writable && c.dirty && (
              <Button variant="ghost" size="sm" onClick={c.discard} disabled={c.save.isPending}>
                <Undo2 className="size-3.5" /> Discard
              </Button>
            )}
            {c.writable && (
              <Button
                variant="outline"
                size="sm"
                disabled={!c.unsaved}
                loading={c.save.isPending && !toReview}
                onClick={() => c.save.mutate(c.work!, { onSuccess: () => toast.success("Draft saved. Deploy to make it live.") })}
              >
                <Save className="size-3.5" /> Save draft
              </Button>
            )}
            {c.writable && (
              <Button variant="primary" size="sm" loading={toReview} onClick={() => void review()}>
                <Play className="size-3.5" /> Review & deploy
              </Button>
            )}
          </PageActionBar>
        </>
      )}
      {stage === "review" && (
        <ReviewStep
          canDeploy={c.writable && c.missing.length === 0}
          deploying={c.deploy.isPending}
          onDeploy={(ack, overwrite) => c.deploy.mutate({ ack, overwrite }, { onSuccess: () => setStage("deploy") })}
          error={c.deploy.error}
          goStep={() => setStage("edit")}
          deployed={c.st.data.deployed}
        />
      )}
      {stage === "deploy" && <DeployStep jobId={c.jobId} onBack={() => setStage("edit")} />}
      {stage !== "edit" && (
        <Button variant="ghost" size="sm" onClick={() => setStage("edit")}>
          Back to the settings
        </Button>
      )}
    </div>
  );
}

function CommandRow({ label, command }: { label: string; command: string }) {
  return (
    <div className="flex items-center justify-between gap-3 py-1.5 text-sm">
      <div className="min-w-0">
        <div className="text-xs text-fg-muted">{label}</div>
        <code className="mono break-all">{command}</code>
      </div>
      <Button
        variant="ghost"
        size="icon"
        aria-label={`Copy: ${command}`}
        onClick={() => void navigator.clipboard?.writeText(command).then(() => toast.success("Copied"))}
      >
        <Copy className="size-4" />
      </Button>
    </div>
  );
}

function HelpTab() {
  const q = useLiveQuery({ topic: "status:iperf-server", queryKey: ["iperf-server"], queryFn: () => unwrap(api.GET("/iperf/server")) });
  const v = q.data;
  return (
    <div className="space-y-4">
      <ErrorBox error={q.error} />
      {q.isLoading && <Spinner />}
      {v && !v.enabled && (
        <Callout tone="info" title="The iperf3 server is off">
          {v.draft_enabled
            ? "The draft turns it on: deploy it from the Server tab. These commands work once it runs."
            : "Turn it on under Server and deploy. These are the commands that will work."}
        </Callout>
      )}
      {v && v.endpoints.length === 0 && v.enabled && <Callout tone="warn" title="No address to serve on">The plan in force names no data network with a gateway address.</Callout>}
      <Card>
        <CardHeader
          title="From the phone"
          description="Any iperf3 client app takes these. The phone needs a data session on the network whose address it connects to; the server answers phones on the UE pools only. Each instance serves one test at a time: if the first port is busy, use the next one. iperf3 uploads by default; -R downloads."
        />
        <div className="p-4 text-sm text-fg-muted">
          Use the 3.x client of an iperf3 app (the app's own settings screen takes the same options). The core records the test, the UE and the RAT; a UDP download's loss and jitter are measured by the phone, so read them in the app.
        </div>
      </Card>
      <PhoneCommandBuilder endpoints={v?.endpoints ?? []} maxDuration={v?.max_duration ?? 0} bitrateLimit={v?.bitrate_limit ?? 0} />
      {(v?.endpoints ?? []).map((e) => (
        <Card key={e.address}>
          <CardHeader title={`${e.dnn}: ${e.address}`} description={`Ports ${e.ports.join(", ")}: one per instance, so ${e.ports.length} phone${e.ports.length === 1 ? "" : "s"} can test at once on this network.`} />
          <div className="divide-y divide-line px-4 pb-2">
            {phoneCommands(e.address, e.ports[0]).map((c) => (
              <CommandRow key={c.label} {...c} />
            ))}
            {e.ports.length > 1 && (
              <div className="py-2 text-xs text-fg-muted">
                Other instances: {e.ports.slice(1).map((p) => `-p ${p}`).join(", ")}
              </div>
            )}
          </div>
        </Card>
      ))}
      {v && v.endpoints.length > 0 && (
        <Card>
          <CardHeader title="Every instance" description="The same client command for each address and port." />
          <div className="divide-y divide-line px-4 pb-2">
            {v.endpoints.flatMap((e) =>
              e.ports.map((p) => <CommandRow key={`${e.address}:${p}`} label={`${e.dnn}, instance ${p - e.ports[0] + 1}`} command={`iperf3 -c ${e.address} -p ${p} -t 10`} />),
            )}
          </div>
        </Card>
      )}
    </div>
  );
}

export function IPerfPage() {
  const can = useCan();
  const write = can("iperf.write");
  const search = useSearch({ strict: false }) as { tab?: IPerfTab; imsi?: string; setup?: string };
  const navigate = useNavigate();
  const tab: IPerfTab = search.tab ?? "results";
  const [f, setF] = useState<IPerfFilter>({ ...EMPTY_FILTER, imsi: search.imsi ?? "", setup: search.setup ?? "" });
  useEffect(() => {
    setF((p) => ({ ...p, imsi: search.imsi ?? p.imsi, setup: search.setup ?? p.setup }));
  }, [search.imsi, search.setup]);
  const set = (p: Partial<IPerfFilter>) => setF((x) => ({ ...x, ...p }));
  const query = useMemo(() => filterQuery(f), [f]);
  const summary = useSummary(query);
  const all = useSummary({});
  const setups = (all.data?.by_setup ?? []).filter((g) => g.key).map((g) => ({ key: g.key, label: g.label }));
  const setTab = (t: IPerfTab) => void navigate({ to: "/speedtests/iperf", search: t === "results" ? {} : { tab: t }, replace: true });
  const qc = useQueryClient();
  return (
    <Page wide>
      <PageHeader
        icon={<Activity className="size-4.5" />}
        title="Speed tests"
        description="iperf3: a built-in iperf3 server on the UE pools' gateway addresses. Every test a phone runs is logged with its statistics, the UE that ran it, its RAT (4G or 5G) and the user-plane setup in force."
        actions={
          <>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                void qc.invalidateQueries({ queryKey: ["iperf"] });
                void qc.invalidateQueries({ queryKey: ["iperf-summary"] });
                void qc.invalidateQueries({ queryKey: ["iperf-live"] });
              }}
            >
              <RefreshCw className="size-3.5" /> Refresh
            </Button>
            <Button variant="outline" size="sm" onClick={() => download(exportURL(f))} title="Download the tests the filters select as CSV">
              <Download className="size-3.5" /> Export CSV
            </Button>
          </>
        }
      />
      <SpeedToolSwitch value="iperf" />
      <div className="mb-4 flex justify-center">
        <Segmented
          value={tab}
          onChange={setTab}
          options={[
            { value: "results", label: "Results" },
            { value: "live", label: "Live" },
            { value: "run", label: "Run test" },
            { value: "summary", label: "Summary" },
            { value: "server", label: "Server" },
            { value: "help", label: "Help" },
          ]}
        />
      </div>
      {(tab === "results" || tab === "summary") && <FilterBar f={f} set={set} setups={setups} />}
      {tab === "results" && <ResultsTab f={f} write={write} query={query} />}
      {tab === "live" && <LiveTab canRun={can("iperf.run")} />}
      {tab === "run" && <RunTest onOpenResult={() => setTab("results")} />}
      {tab === "summary" && (
        <SummaryTab
          q={summary}
          pickUE={(imsi) => {
            set({ imsi });
            setTab("results");
          }}
          pickSetup={(key) => {
            set({ setup: key });
            setTab("results");
          }}
        />
      )}
      {tab === "server" && <ServerTab iperfWrite={write} />}
      {tab === "help" && <HelpTab />}
    </Page>
  );
}
