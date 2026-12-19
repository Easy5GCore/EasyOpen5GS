// Health: the live state of every network function, as EasyIMS's Health
// page. A KPI row, the host (with time sync, from chrony), the problems,
// where base stations connect and the routing neighbours, then one card
// per function grouped as in the sidebar.
import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Clock, Gauge, HeartPulse, RefreshCw } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { listenerTerm, ospfTone } from "@/lib/core";
import { coreProblems, nfHealth } from "@/lib/corehealth";
import { lastSpan, maxColumns, tileColumns } from "@/lib/tiles";
import { fmtBytes, fmtDuration, fmtRelative } from "@/lib/utils";
import { Page } from "@/components/layout/AppShell";
import { Badge, Button, Card, CardHeader, Dot, Empty, ErrorBox, PageHeader, Table, Td, Th, Tip } from "@/components/ui";
import { Cell, KpiCard, Meter, N, Split, SplitCard, drill } from "@/components/overview/parts";
import { NFCard, nfGroups } from "@/components/health/NFCard";
import { normalizeStatus } from "@/components/overview/data";

type Status = Schemas["CoreStatus"];

export function useCoreHealth(enabled = true) {
  return useQuery({
    queryKey: ["core-health"],
    queryFn: async (): Promise<Schemas["CoreHealth"]> => {
      const r = await api.GET("/core/health");
      if (r.response.status === 404) {
        // An older API without crash reporting: the live status alone.
        const status = normalizeStatus(await unwrap(api.GET("/core/status")));
        return { status, crashes_known: false, crashes: {} };
      }
      return unwrap(Promise.resolve(r));
    },
    refetchInterval: 10_000,
    enabled,
  });
}

function fmtOffset(s?: number) {
  if (s === undefined) return "—";
  const a = Math.abs(s);
  const sign = s >= 0 ? "+" : "−";
  if (a < 1e-3) return `${sign}${(a * 1e6).toFixed(0)} µs`;
  if (a < 1) return `${sign}${(a * 1e3).toFixed(2)} ms`;
  return `${sign}${a.toFixed(3)} s`;
}

function HostCard() {
  const can = useCan();
  const sys = useQuery({
    queryKey: ["system"],
    queryFn: () => unwrap(api.GET("/system")),
    enabled: can("system.read"),
    refetchInterval: 10_000,
  });
  const time = useQuery({
    queryKey: ["host-time"],
    queryFn: () => unwrap(api.GET("/system/time")),
    enabled: can("system.read"),
    refetchInterval: 15_000,
  });
  if (!can("system.read")) return null;
  const h = sys.data?.host;
  const memUsed = h ? h.mem_total - h.mem_available : 0;
  const disk = h?.disks?.[0];
  const st = time.data?.state;
  const tr = st?.tracking;
  return (
    <SplitCard
      className="mb-4"
      icon={<Gauge />}
      title="Host"
      link={
        <Link to="/system" className={drill}>
          System
        </Link>
      }
    >
      <Split className="grid-cols-2 xl:grid-cols-5 max-xl:[&>a:last-child>*]:col-span-2">
        <Cell
          label="Load"
          value={h ? h.load1.toFixed(2) : "—"}
          muted={!h}
          sub={h ? <><N>{h.cpus}</N> CPUs</> : undefined}
          tip="Load average over 1 minute and the CPU count."
        />
        <Cell
          label="Memory"
          value={h ? fmtBytes(memUsed) : "—"}
          muted={!h}
          sub={h ? <div className="mt-1.5"><Meter value={memUsed} max={h.mem_total} /></div> : undefined}
          tip={h ? `Memory in use of ${fmtBytes(h.mem_total)}.` : "Memory in use."}
        />
        <Cell
          label="Disk"
          value={disk ? fmtBytes(disk.total - disk.free) : "—"}
          muted={!disk}
          sub={disk ? <div className="mt-1.5"><Meter value={disk.total - disk.free} max={disk.total} /></div> : "not reported"}
          tip={disk ? `Used on ${disk.mount}, of ${fmtBytes(disk.total)}.` : "The host doesn't report disk use."}
        />
        <Cell
          label="Uptime"
          value={h ? fmtDuration(h.uptime_seconds) : "—"}
          muted={!h}
          sub={h?.kernel}
          tip="Since the host's last boot, and its kernel."
        />
        <Link to="/config/$component" params={{ component: "chrony" }} className="contents">
          <Cell
            label="Time sync"
            value={st ? (st.synchronized ? "Synchronised" : st.chrony_active ? "Not synced" : "chrony off") : "—"}
            muted={!st}
            tone={st ? (st.synchronized ? "ok" : "warn") : "neutral"}
            icon={<Clock />}
            sub={tr ? `offset ${fmtOffset(tr.offset)} · stratum ${tr.stratum}` : "from chrony"}
            tip="Whether chrony keeps the clock synchronised, its offset and stratum. Authentication (SQN), logs and charging records need the right time. Select to open Chrony, where the time is set."
          />
        </Link>
      </Split>
    </SplitCard>
  );
}

/** RanCard lists where base stations connect: the RAN-facing listeners. */
export function RanCard({ s }: { s: Status }) {
  const nfs = (s.nfs ?? []).filter((n) => n.enabled || n.active_state === "active");
  const five = nfs.some((x) => x.nf === "amf");
  const rows = nfs.flatMap((n) =>
    (n.listeners ?? [])
      .filter(
        (l) =>
          (n.nf === "mme" && l.role === "s1ap") ||
          (n.nf === "amf" && l.role === "ngap") ||
          (n.nf === "sgwu" && l.role === "gtpu") ||
          (n.nf === "upf" && l.role === "gtpu" && five),
      )
      .map((l) => ({ n, l })),
  );
  return (
    <Card>
      <CardHeader
        title="Where base stations connect"
        description="Set these in your eNodeBs and gNodeBs: the MME/AMF address for signalling, the gateway addresses for user data."
      />
      {rows.length === 0 ? (
        <Empty title="No RAN-facing listener in this core" />
      ) : (
        <Table>
          <thead>
            <tr>
              <Th>Interface</Th>
              <Th>Function</Th>
              <Th>Address</Th>
              <Th className="text-right">State</Th>
            </tr>
          </thead>
          <tbody>
            {rows.map(({ n, l }, i) => (
              <tr key={i}>
                <Td>
                  <Badge tone="info">
                    {n.nf === "upf" ? "N3" : listenerTerm(n.nf, l.role).label}
                  </Badge>
                </Td>
                <Td className="text-[13px]">{n.title}</Td>
                <Td className="mono text-[12.5px]">
                  {l.address}
                  <span className="text-fg-subtle">
                    {" "}
                    {l.proto.toUpperCase()} {l.port}
                  </span>
                </Td>
                <Td className="text-right text-[12.5px]">
                  <span className="inline-flex items-center gap-1.5">
                    <Dot tone={l.listening ? "ok" : "err"} />
                    {l.listening ? "listening" : "not bound"}
                  </span>
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

function RoutingCard({ s }: { s: Status }) {
  const o = s.ospf;
  const b = s.bgp;
  const nbs = o.neighbors ?? [];
  const bn = b.neighbors ?? [];
  return (
    <Card>
      <CardHeader
        title="Routing neighbours"
        description={
          o.enabled || b.enabled ? (
            <>
              Router ID <span className="mono">{o.router_id || "—"}</span> · {(o.advertised ?? []).length} service /32s in
              OSPF{b.enabled ? ` · AS ${b.asn}` : ""}. UE pools go to BGP neighbours only, never into OSPF.
            </>
          ) : s.mode === "l2" ? (
            "Layer 2: the functions use addresses on this host's interfaces, so no routing protocol runs."
          ) : (
            "No routing neighbour is configured."
          )
        }
        actions={
          <Link to="/network" search={{ tab: "routing" }} className={drill}>
            Dynamic routing
          </Link>
        }
      />
      {nbs.length + bn.length === 0 ? (
        <Empty title="No neighbour" />
      ) : (
        <Table>
          <thead>
            <tr>
              <Th>Protocol</Th>
              <Th>Neighbour</Th>
              <Th>Details</Th>
              <Th className="text-right">State</Th>
            </tr>
          </thead>
          <tbody>
            {nbs.map((n) => (
              <tr key={"o" + n.id + n.interface}>
                <Td className="text-[12.5px]">OSPF</Td>
                <Td className="mono text-[12.5px]">{n.id}</Td>
                <Td className="mono text-[12px] text-fg-muted">
                  {n.address} on {n.interface}
                </Td>
                <Td className="text-right">
                  <Tip content="Full: routes are exchanged. 2-Way: normal between two routers that are neither DR nor backup DR. ExStart, Exchange, Loading: still forming (ExStart that stays: an MTU mismatch). Init, Down: the neighbour isn't answering.">
                    <span className="cursor-help">
                      <Badge tone={ospfTone(n.state)}>{n.state}</Badge>
                    </span>
                  </Tip>
                </Td>
              </tr>
            ))}
            {bn.map((n) => (
              <tr key={"b" + n.address}>
                <Td className="text-[12.5px]">BGP</Td>
                <Td className="min-w-0">
                  <span className="mono text-[12.5px]">{n.address}</span>
                  {n.description && <span className="ml-1.5 text-[12px] text-fg-muted">{n.description}</span>}
                </Td>
                <Td className="text-[12px] text-fg-muted">
                  AS {n.remote_as} · sent {n.sent} · accepted {n.accepted}
                  {n.state === "Established" && n.up_ms > 0 ? ` · up ${fmtDuration(n.up_ms / 1000)}` : ""}
                </Td>
                <Td className="text-right">
                  <Badge tone={n.state === "Established" ? "ok" : "warn"}>{n.state}</Badge>
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

/** TileGrid lays cards out in equal-width columns and equal-height rows with
 * one gap, choosing the column count so rows are full and letting a short last
 * row stretch to the edge, so the cards tile with no holes. */
function TileGrid({ children }: { children: React.ReactNode[] }) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setWidth(e.contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const count = children.length;
  const cols = tileColumns(count, maxColumns(width, 330, 16));
  const span = lastSpan(count, cols);
  return (
    <div ref={ref} className="grid items-stretch gap-4" style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}>
      {children.map((c, i) => (
        <div key={i} className="flex min-w-0 flex-col *:flex-1" style={i === count - 1 && span > 1 ? { gridColumn: `span ${span}` } : undefined}>
          {c}
        </div>
      ))}
    </div>
  );
}

export function HealthPage() {
  const can = useCan();
  const q = useCoreHealth(can("config.read"));
  const d = q.data;
  const s = d?.status;
  const nfs = (s?.nfs ?? []).filter((n) => nfHealth(n) !== "off" || (d?.crashes?.[n.nf]?.total ?? 0) > 0);
  const healthy = nfs.filter((n) => nfHealth(n) === "ok").length;
  const problems = coreProblems(s);
  const crashes = Object.values(d?.crashes ?? {});
  const crashTotal = crashes.reduce((a, c) => a + c.total, 0);
  const crashOpen = crashes.reduce((a, c) => a + c.total - c.acknowledged, 0);
  const youngest = nfs
    .filter((n) => n.since)
    .map((n) => ({ n, t: new Date(n.since).getTime() }))
    .sort((a, b) => b.t - a.t)[0];
  const order = nfGroups.flatMap((g) => g.members);
  const sorted = [...nfs].sort((a, b) => order.indexOf(a.nf) - order.indexOf(b.nf));
  const legend = nfGroups
    .map((g) => {
      const members = nfs.filter((n) => g.members.includes(n.nf));
      return { g, n: members.length, ok: members.filter((n) => nfHealth(n) === "ok").length };
    })
    .filter((x) => x.n > 0);

  return (
    <Page>
      <PageHeader
        icon={<HeartPulse className="size-4.5" />}
        title="Health"
        description="Live state of every core function: systemd, the sockets each should listen on, their metrics and their crashes, read every 10 seconds."
        actions={
          <Button onClick={() => void q.refetch()} loading={q.isFetching}>
            <RefreshCw className="size-3.5" /> Refresh
          </Button>
        }
      />
      <ErrorBox error={q.error} className="mb-4" />
      <div className="mb-4 grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard
          label="Functions healthy"
          icon={<HeartPulse />}
          tone={!d ? "neutral" : healthy === nfs.length ? "ok" : nfs.some((n) => nfHealth(n) === "err") ? "err" : "warn"}
          value={
            d ? (
              <span>
                {healthy}
                <span className="text-fg-subtle">/{nfs.length}</span>
              </span>
            ) : (
              "—"
            )
          }
          sub={d && !s?.deployed ? "no core deployed" : healthy === nfs.length ? "all running and listening" : "see the cards below"}
          tip="Functions of this core that run and listen on every address they should, out of all of them."
        />
        <KpiCard
          label="Problems"
          icon={<HeartPulse />}
          tone={problems.some((p) => p.tone === "err") ? "err" : problems.length ? "warn" : "ok"}
          value={d ? problems.length : "—"}
          sub={
            problems.length ? (
              <span className={problems[0].tone === "err" ? "text-err" : "text-warn"}>
                {problems[0].where}: {problems[0].text}
              </span>
            ) : (
              "no problems found"
            )
          }
          tip="Functions down or not listening, OSPF neighbours not up, BGP sessions not established."
        />
        <KpiCard
          label="Crashes · 7 days"
          icon={<HeartPulse />}
          tone={crashOpen > 0 ? "warn" : "ok"}
          value={d ? (d.crashes_known ? crashTotal : "—") : "—"}
          sub={
            d && !d.crashes_known ? (
              "the agent couldn't list them"
            ) : crashOpen > 0 ? (
              <>
                <N tone="warn">{crashOpen}</N> not acknowledged
              </>
            ) : crashTotal > 0 ? (
              "all acknowledged"
            ) : (
              "none"
            )
          }
          tip="Core dumps systemd-coredump recorded for the functions' units over 7 days. Acknowledge them on the function's card once looked at: they stop warning and a later crash warns again."
        />
        <KpiCard
          label="Last restart"
          icon={<RefreshCw />}
          value={youngest ? fmtRelative(youngest.n.since) : "—"}
          sub={youngest ? `${youngest.n.title} started` : "no function running"}
          tip="The function that started most recently and when: a function restarting by itself shows up here."
        />
      </div>
      <HostCard />
      {problems.length > 0 && (
        <Card className="mb-4">
          <CardHeader title="Problems" />
          <ul className="divide-y divide-line/70">
            {problems.map((p) => (
              <li key={p.where + p.text} className="flex items-center gap-2.5 px-4 py-2 text-[13px]">
                <Dot tone={p.tone} />
                {p.nf ? (
                  <a href={`#nf-${p.nf}`} className="font-medium hover:text-accent">
                    {p.where}
                  </a>
                ) : (
                  <Link to="/network" search={{ tab: "routing" }} className="font-medium hover:text-accent">
                    {p.where}
                  </Link>
                )}
                <span className="min-w-0 flex-1 text-fg-muted">{p.text}</span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      {s?.deployed && (
        <div className="mb-4 grid items-stretch gap-4 xl:grid-cols-2">
          <RanCard s={s} />
          <RoutingCard s={s} />
        </div>
      )}
      {d && (
        <>
          <div className="mb-2 flex flex-wrap items-center gap-x-4 gap-y-1">
            <h2 className="label-caps">Functions</h2>
            {legend.map(({ g, n, ok }) => (
              <span key={g.key} className="inline-flex items-center gap-1.5 text-[12px] text-fg-muted">
                <Dot tone={ok === n ? "ok" : "warn"} />
                {g.title} {ok}/{n}
              </span>
            ))}
          </div>
          {sorted.length === 0 ? (
            <Empty title="No function to show" />
          ) : (
            <TileGrid>
              {sorted.map((n) => (
                <NFCard key={n.nf} n={n} ran={s!.ran} diameter={s!.diameter} crashes={d.crashes?.[n.nf]} />
              ))}
            </TileGrid>
          )}
        </>
      )}
    </Page>
  );
}

