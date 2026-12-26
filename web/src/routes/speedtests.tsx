import { SpeedToolSwitch } from "@/components/speedtests/ToolSwitch";
import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Download, Gauge, RefreshCw, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, errorMessage, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { Page } from "@/components/layout/AppShell";
import { HistoryButton } from "@/components/history/SettingsHistory";
import { SpeedServerTab } from "@/components/core/SpeedServer";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  Dialog,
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
import {
  EMPTY_FILTER,
  RANGES,
  cellLabel,
  dash,
  exportURL,
  filterActive,
  filterQuery,
  fmtDuration,
  RAT_BADGE,
  ratView,
  fmtLocal,
  fmtMbps,
  fmtMs,
  pctChange,
  resultRow,
  setupLabel,
  summaryRows,
  validateRetention,
  validateSpeedSearch,
  type SpeedFilter,
  type SpeedRange,
  type SpeedResult,
} from "@/lib/speedtests";

export { validateSpeedSearch };

type Tab = "results" | "summary" | "server" | "settings";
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
  f: SpeedFilter;
  set: (p: Partial<SpeedFilter>) => void;
  setups: { key: string; label: string }[];
}) {
  return (
    <Card className="mb-4">
      <div className="flex flex-wrap items-end gap-3 p-3">
        <Field label="Time">
          <Select
            aria-label="Time range"
            value={f.range}
            onChange={(e) => set({ range: e.target.value as SpeedRange })}
          >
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
              <Input
                type="datetime-local"
                aria-label="From"
                value={f.from}
                onChange={(e) => set({ from: e.target.value })}
              />
            </Field>
            <Field label="To">
              <Input
                type="datetime-local"
                aria-label="To"
                value={f.to}
                onChange={(e) => set({ to: e.target.value })}
              />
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
          <Select
            aria-label="RAT"
            value={f.rat}
            onChange={(e) => set({ rat: e.target.value as SpeedFilter["rat"] })}
          >
            <option value="">Any</option>
            <option value="4g">4G LTE</option>
            <option value="5g">5G NR</option>
            <option value="wifi">Wi-Fi</option>
            <option value="mixed">Changed during the test</option>
            <option value="unknown">UE not found</option>
          </Select>
        </Field>
        <Field label="Data network">
          <Input
            aria-label="Data network"
            placeholder="internet"
            className="w-36"
            value={f.dnn}
            onChange={(e) => set({ dnn: e.target.value })}
          />
        </Field>
        <Field label="User-plane setup">
          <Select
            aria-label="User-plane setup"
            className="max-w-72"
            value={f.setup}
            onChange={(e) => set({ setup: e.target.value })}
          >
            <option value="">Any</option>
            {f.setup && !setups.some((s) => s.key === f.setup) && (
              <option value={f.setup}>{f.setup}</option>
            )}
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
    queryKey: ["speedtest", id],
    queryFn: () => unwrap(api.GET("/speedtests/{id}", { params: { path: { id } } })),
  });
  const r = q.data;
  const row = (k: string, v: React.ReactNode) => (
    <tr key={k}>
      <td className="py-1 pr-4 align-top text-fg-muted">{k}</td>
      <td className="py-1 break-all">{v}</td>
    </tr>
  );
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()} title={`Speed test #${id}`} wide>
      <ErrorBox error={q.error} />
      {q.isLoading && <Spinner />}
      {r && (
        <div className="space-y-4 text-sm">
          <table className="w-full">
            <tbody>
              {row("Time", fmtLocal(r.time))}
              {row("Client address", r.client_ip)}
              {row("Server address", r.server_addr || dash)}
              {row("Download / upload", `${fmtMbps(r.down_mbps)} / ${fmtMbps(r.up_mbps)}`)}
              {row("Ping / jitter", `${fmtMs(r.ping_ms)} / ${fmtMs(r.jitter_ms)}`)}
              {row(
                "Duration",
                r.duration_ms > 0
                  ? `${fmtDuration(r.duration_ms)} (download ${fmtDuration(r.down_phase_ms ?? 0)}, upload ${fmtDuration(r.up_phase_ms ?? 0)}, ping ${fmtDuration(r.ping_phase_ms ?? 0)})`
                  : dash,
              )}
              {row("Browser", r.user_agent || dash)}
              {row(
                "UE",
                r.ue.known
                  ? [r.ue.device_name, r.ue.imsi, ...(r.ue.msisdn ?? [])].filter(Boolean).join(" · ")
                  : "Not found: no session held this address when the test finished",
              )}
              {row("RAT at the start", r.rat_start ? (RAT_BADGE[r.rat_start] ?? dash) : "Not looked up")}
              {row("RAT at the end", r.ue.rat ? (RAT_BADGE[r.ue.rat] ?? dash) : dash)}
              {(() => {
                const v = ratView(r.rat_start, r.ue.rat);
                return row("RAT", <Badge tone={v.mixed ? "warn" : v.tone}>{v.text}</Badge>);
              })()}
              {r.ue.known &&
                row("Session", `${r.ue.dnn || dash}, ${cellLabel(r.ue)}${r.ue.radio_name ? `, ${r.ue.radio_name}` : ""}`)}
              {row("User-plane setup", r.user_plane.key || dash)}
              {(r.user_plane.upf.cpu_affinity?.length ?? 0) > 0 &&
                row("UPF CPUs", (r.user_plane.upf.cpu_affinity ?? []).join(", "))}
              {(r.user_plane.sgwu.cpu_affinity?.length ?? 0) > 0 &&
                row("SGW-U CPUs", (r.user_plane.sgwu.cpu_affinity ?? []).join(", "))}
            </tbody>
          </table>
          {r.raw_log && (
            <div>
              <div className="mb-1 text-xs font-medium text-fg-muted">The page's timing log</div>
              <pre className="max-h-64 overflow-auto rounded-md border border-line bg-surface-2 p-2 font-mono text-xs whitespace-pre-wrap">
                {r.raw_log}
              </pre>
            </div>
          )}
        </div>
      )}
    </Dialog>
  );
}

function ResultsTab({
  f,
  write,
  query,
}: {
  f: SpeedFilter;
  write: boolean;
  query: Record<string, string>;
}) {
  const qc = useQueryClient();
  const [page, setPage] = useState(0);
  const [open, setOpen] = useState<number>();
  const [del, setDel] = useState<SpeedResult>();
  const key = JSON.stringify(query);
  useEffect(() => setPage(0), [key]);
  const q = useLiveQuery({
    topic: "status:speedtests", mode: "invalidate", queryKey: ["speedtests", key, page],
    queryFn: () =>
      unwrap(
        api.GET("/speedtests", {
          params: { query: { ...query, limit: PAGE, offset: page * PAGE } as never },
        }),
      ),
    placeholderData: (p) => p,
  });
  const remove = useMutation({
    mutationFn: (id: number) => unwrap(api.DELETE("/speedtests/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      toast.success("Result deleted");
      setDel(undefined);
      void qc.invalidateQueries({ queryKey: ["speedtests"] });
      void qc.invalidateQueries({ queryKey: ["speedtests-summary"] });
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
          <Empty icon={<Gauge className="size-6" />} title={filterActive(f) ? "No results match" : "No speed tests yet"}>
            {filterActive(f)
              ? "Change or clear the filters."
              : "Every test a phone runs on the core's speed test page is saved here: open the page's address on a phone with a data session and press Start."}
          </Empty>
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>Time</Th>
                <Th>UE</Th>
                <Th>RAT</Th>
                <Th>Data network</Th>
                <Th>Cell</Th>
                <Th className="text-right">Down</Th>
                <Th className="text-right">Up</Th>
                <Th className="text-right">Ping</Th>
                <Th className="text-right">Jitter</Th>
                <Th>User-plane setup</Th>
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
                        <Link to="/speedtests" search={{ imsi: row.imsi }} className="hover:underline" title="All results of this UE">
                          {row.ueName}
                        </Link>
                      ) : (
                        row.ueName
                      )}
                    </div>
                    <div className="text-xs text-fg-muted">{row.ueDetail}</div>
                  </Td>
                  <Td>
                    {row.rat === dash ? (
                      dash
                    ) : (
                      <Badge tone={row.ratMixed ? "warn" : row.ratTone} title={row.ratDetail}>
                        {row.rat}
                      </Badge>
                    )}
                  </Td>
                  <Td>{row.dnn}</Td>
                  <Td className="whitespace-nowrap">{row.cell}</Td>
                  <Td className="text-right whitespace-nowrap tabular-nums">{row.down}</Td>
                  <Td className="text-right whitespace-nowrap tabular-nums">{row.up}</Td>
                  <Td className="text-right whitespace-nowrap tabular-nums">{row.ping}</Td>
                  <Td className="text-right whitespace-nowrap tabular-nums">{row.jitter}</Td>
                  <Td title={`${row.setupKey}\n${setupLabel(r.user_plane)}`}>
                    <span className="text-xs">{row.setup}</span>
                    {r.user_plane.core_version && (
                      <div className="text-xs text-fg-subtle">core {r.user_plane.core_version}</div>
                    )}
                  </Td>
                  <Td className="text-right">
                    {write && (
                      <Button variant="ghost" size="icon" aria-label="Delete result" onClick={() => setDel(r)}>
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
            Page {page + 1} of {pages} · {total} results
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
        title="Delete this result?"
        confirmLabel="Delete"
        danger
        loading={remove.isPending}
        onConfirm={() => del && remove.mutate(del.id)}
      >
        The result of {del ? fmtLocal(del.time) : ""} is removed for good. Export first if you need it.
      </Confirm>
    </>
  );
}

function SummaryTable({
  title,
  description,
  groups,
  onPick,
  compare,
  first,
}: {
  first?: string;
  title: string;
  description: string;
  groups: Parameters<typeof summaryRows>[0];
  onPick?: (key: string) => void;
  compare?: boolean;
}) {
  const rows = summaryRows(groups);
  const base = groups.length ? groups[groups.length - 1].down_mbps.median : 0;
  return (
    <Card className="mb-4">
      <CardHeader title={title} description={description} />
      {rows.length === 0 ? (
        <Empty title="Nothing to summarise" />
      ) : (
        <Table>
          <thead>
            <tr>
              <Th>{first ?? (compare ? "Setup" : "UE")}</Th>
              <Th className="text-right">Tests</Th>
              <Th className="text-right">Down median</Th>
              <Th className="text-right">Down min</Th>
              <Th className="text-right">Down max</Th>
              <Th className="text-right">Up median</Th>
              <Th className="text-right">Up min</Th>
              <Th className="text-right">Up max</Th>
              <Th className="text-right">Ping median</Th>
              {compare && <Th className="text-right">Down vs oldest</Th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={r.rowKey} className="hover:bg-surface-2">
                <Td>
                  {onPick && r.key ? (
                    <button type="button" className="text-left text-accent hover:underline" onClick={() => onPick(r.key)}>
                      {r.label}
                    </button>
                  ) : (
                    r.label
                  )}{" "}
                  {r.best && <Badge tone="ok">fastest</Badge>}
                  {r.mixed > 0 && (
                    <Badge tone="warn" title="Tests whose RAT changed while they ran (such as 4G to 5G)">
                      {r.mixed} mixed
                    </Badge>
                  )}
                </Td>
                <Td className="text-right tabular-nums">{r.tests}</Td>
                <Td className="text-right tabular-nums font-medium">{r.down}</Td>
                <Td className="text-right tabular-nums">{r.downMin}</Td>
                <Td className="text-right tabular-nums">{r.downMax}</Td>
                <Td className="text-right tabular-nums font-medium">{r.up}</Td>
                <Td className="text-right tabular-nums">{r.upMin}</Td>
                <Td className="text-right tabular-nums">{r.upMax}</Td>
                <Td className="text-right tabular-nums">{r.ping}</Td>
                {compare && (
                  <Td className="text-right tabular-nums">
                    {i === groups.length - 1 ? dash : pctChange(base, groups[i].down_mbps.median)}
                  </Td>
                )}
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

function SummaryTab({
  summary,
  q,
  pickUE,
  pickSetup,
}: {
  summary?: ReturnType<typeof useSummary>["data"];
  q: ReturnType<typeof useSummary>;
  pickUE: (imsi: string) => void;
  pickSetup: (key: string) => void;
}) {
  if (q.isLoading) return <Spinner className="m-6" />;
  return (
    <>
      <ErrorBox error={q.error} className="mb-4" />
      {summary?.truncated && (
        <Callout tone="warn" className="mb-4" title="Newest results only">
          More results match than the summary reads ({summary.considered}); narrow the time range.
        </Callout>
      )}
      {summary && (
        <>
          <SummaryTable
            title="By user-plane setup"
            description="Results of the same UPF and SGW-U backend, workers, batch sizes and core build, newest setup first. The last row is the oldest setup; the right column compares every setup with it."
            groups={summary.by_setup}
            onPick={pickSetup}
            compare
          />
          <SummaryTable
            title="By RAT"
            first="RAT"
            description="Results per access: 4G LTE, 5G NR, Wi-Fi, and the tests that changed access while they ran (such as 4G to 5G, flagged mixed). Tests whose RAT is unknown are grouped together."
            groups={summary.by_rat}
          />
          <SummaryTable
            title="By UE and RAT"
            description="Median, minimum and maximum per phone and RAT, most tests first: a phone that ran on 4G and on 5G has one row for each. Results whose UE was not found are grouped together."
            groups={summary.by_ue}
            onPick={pickUE}
          />
        </>
      )}
    </>
  );
}

function useSummary(query: Record<string, string>) {
  return useLiveQuery({
    topic: "status:speedtests", mode: "invalidate", queryKey: ["speedtests-summary", JSON.stringify(query)],
    queryFn: () => unwrap(api.GET("/speedtests/summary", { params: { query: query as never } })),
  });
}

function SettingsTab({ write }: { write: boolean }) {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["speedtests-settings"], queryFn: () => unwrap(api.GET("/speedtests/settings")) });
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
    mutationFn: () => unwrap(api.PUT("/speedtests/settings", { body: { max_results: Number(count), max_age_days: Number(days) } })),
    onSuccess: (d) => {
      qc.setQueryData(["speedtests-settings"], d);
      void qc.invalidateQueries({ queryKey: ["speedtests"] });
      void qc.invalidateQueries({ queryKey: ["speedtests-summary"] });
      toast.success("Retention saved");
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  return (
    <>
      <ErrorBox error={q.error} className="mb-4" />
      <Card>
        <CardHeader
          title="Retention"
          description="Results beyond either limit are deleted, oldest first: right after you save and then every hour. 0 turns a limit off."
        />
        <div className="flex flex-wrap gap-4 p-4">
          <Field label="Results to keep" hint="Default 10000.">
            <Input
              aria-label="Results to keep"
              inputMode="numeric"
              className="w-40"
              disabled={!write || !q.data}
              value={count}
              onChange={(e) => setCount(e.target.value)}
            />
          </Field>
          <Field label="Days to keep" hint="Default 90.">
            <Input
              aria-label="Days to keep"
              inputMode="numeric"
              className="w-40"
              disabled={!write || !q.data}
              value={days}
              onChange={(e) => setDays(e.target.value)}
            />
          </Field>
        </div>
        {problem && write && <p className="px-4 pb-3 text-xs text-err">{problem}</p>}
      </Card>
      {write ? (
        <PageActionBar>
          {dirty && <Badge tone="warn">unsaved changes</Badge>}
          <Button
            variant="outline"
            disabled={!dirty}
            onClick={() => {
              if (q.data) {
                setCount(String(q.data.max_results));
                setDays(String(q.data.max_age_days));
              }
            }}
          >
            Discard
          </Button>
          <Button variant="primary" disabled={!dirty || !!problem} loading={save.isPending} onClick={() => save.mutate()}>
            Save
          </Button>
        </PageActionBar>
      ) : (
        <Callout tone="info" className="mt-4" title="Read-only">
          Your role cannot change how long results are kept.
        </Callout>
      )}
    </>
  );
}

export function SpeedTestsPage() {
  const can = useCan();
  const write = can("speedtests.write");
  const search = useSearch({ strict: false }) as { tab?: Tab; imsi?: string; setup?: string };
  const navigate = useNavigate();
  const tab: Tab = search.tab ?? "results";
  const [f, setF] = useState<SpeedFilter>({ ...EMPTY_FILTER, imsi: search.imsi ?? "", setup: search.setup ?? "" });
  // A link with ?imsi= (the subscriber page, a UE name in the table) sets the filter.
  useEffect(() => {
    setF((p) => ({ ...p, imsi: search.imsi ?? p.imsi, setup: search.setup ?? p.setup }));
  }, [search.imsi, search.setup]);
  const set = (p: Partial<SpeedFilter>) => setF((x) => ({ ...x, ...p }));
  const query = useMemo(() => filterQuery(f), [f]);
  const summary = useSummary(query);
  // The setup list comes from all results, so a filter by setup can be changed.
  const all = useSummary({});
  const setups = (all.data?.by_setup ?? []).filter((g) => g.key).map((g) => ({ key: g.key, label: g.label }));
  const setTab = (t: Tab) =>
    void navigate({ to: "/speedtests", search: t === "results" ? {} : { tab: t }, replace: true });
  const qc = useQueryClient();
  return (
    <Page wide>
      <PageHeader
        icon={<Gauge className="size-4.5" />}
        title="Speed tests"
        description="Every test a phone runs on the core's speed test page, with the UE that ran it and the user-plane setup in force, so tests compare themselves."
        actions={
          <>
            {tab === "server" && <HistoryButton kind="core" />}
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                void qc.invalidateQueries({ queryKey: ["speedtests"] });
                void qc.invalidateQueries({ queryKey: ["speedtests-summary"] });
              }}
            >
              <RefreshCw className="size-3.5" /> Refresh
            </Button>
            <Button variant="outline" size="sm" onClick={() => download(exportURL(f))} title="Download the results the filters select as CSV">
              <Download className="size-3.5" /> Export CSV
            </Button>
          </>
        }
      />
      <SpeedToolSwitch value="browser" />
      <div className="mb-4 flex justify-center">
        <Segmented
          value={tab}
          onChange={setTab}
          options={[
            { value: "results", label: "Results" },
            { value: "summary", label: "Summary" },
            { value: "server", label: "Server", disabled: !can("config.read"), title: can("config.read") ? undefined : "Needs the config.read permission" },
            { value: "settings", label: "Settings" },
          ]}
        />
      </div>
      {(tab === "results" || tab === "summary") && <FilterBar f={f} set={set} setups={setups} />}
      {tab === "results" && <ResultsTab f={f} write={write} query={query} />}
      {tab === "summary" && (
        <SummaryTab
          summary={summary.data}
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
      {tab === "server" && <SpeedServerTab />}
      {tab === "settings" && <SettingsTab write={write} />}
    </Page>
  );
}
