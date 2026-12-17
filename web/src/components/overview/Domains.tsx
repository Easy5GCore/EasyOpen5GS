// The Overview's second row: User plane, Routing, Subscribers and Errors,
// each a card split into cells with a 24-hour trend at the bottom, as the
// Activity row of EasyIMS.
import { Link } from "@tanstack/react-router";
import { ArrowDownUp, Route, TriangleAlert, UsersRound } from "lucide-react";
import { useCan } from "@/lib/auth";
import { ospfTone } from "@/lib/core";
import { addTrends, bitrate, known, num, sum, volume, windowText } from "@/lib/corehealth";
import { cn } from "@/lib/utils";
import { Dot, Tip } from "@/components/ui";
import { type Overview, type Trend, span, trendOf, useSubscriberTotal } from "./data";
import { Cell, N, Split, SplitCard, Sparkline, drill } from "./parts";

const rows = "grid-cols-2 grid-rows-[auto_auto_1fr]";

/** TrendCell is the bottom cell of a card: a sparkline over the window. */
function TrendCell({
  o,
  trend,
  points,
  note,
  tone,
  empty,
}: {
  o: Overview;
  trend?: Trend;
  points?: { t: number; v: number }[];
  note: string;
  tone?: "accent" | "err" | "ok";
  empty?: string;
}) {
  const { from, to } = span(o);
  const pts = points ?? trend?.points ?? [];
  const kind = (trend?.kind ?? "level") as "level" | "count" | "rate";
  const ok = kind === "count" ? pts.length > 0 : pts.length >= 2;
  return (
    <div className="col-span-2 flex min-h-20 min-w-0 flex-col bg-surface px-4 py-2.5">
      {ok ? (
        <Tip content={note}>
          <div className="min-h-8 flex-1 cursor-default">
            <Sparkline
              points={pts}
              from={from}
              to={to}
              kind={kind}
              step={trend?.step ?? 900}
              label={note}
              tone={tone}
              className="h-full"
            />
          </div>
        </Tip>
      ) : (
        <p className="truncate text-[11.5px] text-fg-subtle">{empty ?? "No trend yet: EasyOpen5GS samples every minute"}</p>
      )}
      <p className="mt-auto pt-1 text-[11px] text-fg-subtle">last {windowText(o.covered_seconds, o.window_seconds)}</p>
    </div>
  );
}

function UserPlaneCard({ o }: { o: Overview }) {
  const u = o.user_plane;
  const r = o.status.ran;
  const sessions = known(r.upf_sessions) ? r.upf_sessions : r.sessions;
  const dl = trendOf(o, "dl_bps");
  const ul = trendOf(o, "ul_bps");
  return (
    <SplitCard
      icon={<ArrowDownUp />}
      title="User plane"
      link={
        <Link className={drill} to="/health">
          UPF
        </Link>
      }
    >
      <Split className={cn("h-full", rows)}>
        <Cell
          label="Downlink"
          value={bitrate(u.dl_bytes_per_sec)}
          muted={!known(u.dl_bytes_per_sec)}
          tone={known(u.dl_bytes_per_sec) && u.dl_bytes_per_sec > 0 ? "info" : "neutral"}
          sub={known(u.dl_pkts_per_sec) ? `${num(u.dl_pkts_per_sec)} packets/s` : "UPF metrics unavailable"}
          tip="Data the UPF sends towards the base stations (GTP-U out on N3/S1-U side), averaged over the last minute, from the UPF's data-volume counters."
        />
        <Cell
          label="Uplink"
          value={bitrate(u.ul_bytes_per_sec)}
          muted={!known(u.ul_bytes_per_sec)}
          tone={known(u.ul_bytes_per_sec) && u.ul_bytes_per_sec > 0 ? "info" : "neutral"}
          sub={known(u.ul_pkts_per_sec) ? `${num(u.ul_pkts_per_sec)} packets/s` : undefined}
          tip="Data the UPF receives from the base stations (GTP-U in), averaged over the last minute."
        />
        <Cell
          label="Sessions"
          value={num(sessions)}
          muted={!known(sessions)}
          sub={known(r.data_ues) ? `${num(r.data_ues)} UEs with data` : "forwarded by the UPF"}
          tip="Sessions the UPF forwards now (fivegs_upffunction_upf_sessionnbr), and UEs with at least one session at the SMF (ues_active)."
        />
        <Cell
          label={`Volume ${windowText(o.covered_seconds, o.window_seconds)}`}
          value={volume(sum(u.dl_bytes, u.ul_bytes))}
          muted={!known(u.dl_bytes)}
          sub={
            known(u.dl_bytes) ? (
              <>
                ↓ <N>{volume(u.dl_bytes)}</N> · ↑ <N>{volume(u.ul_bytes)}</N>
              </>
            ) : undefined
          }
          tip="Bytes the UPF carried over the window, down (towards the UEs) and up (from the UEs). Counters restart with the UPF; EasyOpen5GS adds up each minute's increase so a restart doesn't lose the total."
        />
        <TrendCell
          o={o}
          trend={dl}
          points={addTrends(dl?.points, ul?.points)}
          note="Throughput (down plus up) per 15 minutes over the window, in bytes per second."
        />
      </Split>
    </SplitCard>
  );
}

function RoutingCard({ o }: { o: Overview }) {
  const s = o.status;
  const ospf = s.ospf;
  const bgp = s.bgp;
  const nbs = ospf.neighbors ?? [];
  const full = nbs.filter((n) => ospfTone(n.state) !== "err" && ospfTone(n.state) !== "warn").length;
  const bn = bgp.neighbors ?? [];
  const est = bn.filter((n) => n.state === "Established").length;
  const sent = bn.reduce((a, n) => a + n.sent, 0);
  const recv = bn.reduce((a, n) => a + n.accepted, 0);
  const l3 = s.mode === "l3";
  const peers = [
    ...nbs.map((n) => ({ key: "o" + n.id, proto: "OSPF", name: n.id, state: n.state.split("/")[0], tone: ospfTone(n.state) })),
    ...bn.map((n) => ({
      key: "b" + n.address,
      proto: "BGP",
      name: n.description || n.address,
      state: n.state,
      tone: n.state === "Established" ? ("ok" as const) : ("warn" as const),
    })),
  ];
  return (
    <SplitCard
      icon={<Route />}
      title="Routing"
      link={
        <Link className={drill} to="/network" search={{ tab: "routing" }}>
          Dynamic routing
        </Link>
      }
    >
      <Split className={cn("h-full", rows)}>
        <Cell
          label="OSPF"
          value={ospf.enabled ? `${full}/${nbs.length}` : "off"}
          muted={!ospf.enabled}
          tone={ospf.enabled ? (nbs.length && full === nbs.length ? "ok" : "warn") : "neutral"}
          sub={ospf.enabled ? `adjacencies · RID ${ospf.router_id || "—"}` : l3 ? "not running" : "L2: no routing"}
          tip="OSPF neighbours up (Full, or 2-Way between two routers that are neither DR nor BDR) of those seen on the transit link. OSPF carries the network functions' service /32s: base stations and peers reach them through it."
        />
        <Cell
          label="Service /32s"
          value={ospf.enabled ? num((ospf.advertised ?? []).length) : "—"}
          muted={!ospf.enabled}
          sub="advertised into OSPF"
          tip={`The network functions' service addresses this host advertises into OSPF: ${(ospf.advertised ?? []).join(", ") || "none"}. UE pools are never put into OSPF.`}
        />
        <Cell
          label="BGP"
          value={bgp.enabled ? `${est}/${bn.length}` : "off"}
          muted={!bgp.enabled}
          tone={bgp.enabled ? (est === bn.length ? "ok" : "warn") : "neutral"}
          sub={bgp.enabled ? `sessions · AS ${bgp.asn}` : "no BGP neighbour"}
          tip="BGP sessions established of those configured. BGP carries the UE pools to the neighbouring routers (EasyIMS, the provider edge) over eBGP, so return traffic to the phones finds this UPF."
        />
        <Cell
          label="UE prefixes"
          value={bgp.enabled ? num(sent) : "—"}
          muted={!bgp.enabled}
          sub={bgp.enabled ? `advertised · ${num(recv)} received` : undefined}
          tip="Prefixes this host advertises to its BGP neighbours (the UE pools) and the prefixes it accepted from them, summed over the sessions."
        />
        <div className="col-span-2 flex min-h-20 min-w-0 flex-col gap-1 bg-surface px-4 py-2.5">
          {peers.length === 0 ? (
            <p className="text-[11.5px] text-fg-subtle">
              {l3 ? "No neighbour has answered yet." : "Layer 2: the functions use addresses on this host's interfaces."}
            </p>
          ) : (
            peers.slice(0, 3).map((p) => (
              <p key={p.key} className="flex min-w-0 items-center gap-2 text-[12px]">
                <Dot tone={p.tone} />
                <span className="w-9 shrink-0 text-fg-subtle">{p.proto}</span>
                <span className="mono min-w-0 flex-1 truncate">{p.name}</span>
                <span className="shrink-0 text-fg-muted">{p.state}</span>
              </p>
            ))
          )}
          {peers.length > 3 && <p className="text-[11px] text-fg-subtle">and {peers.length - 3} more</p>}
        </div>
      </Split>
    </SplitCard>
  );
}

function SubscribersCard({ o }: { o: Overview }) {
  const can = useCan();
  const subs = useSubscriberTotal(can("subscribers.read"));
  const r = o.status.ran;
  const ues5 = known(r.registered_5g) ? r.registered_5g : r.ues_5g;
  const attached = sum(r.ues_4g, ues5);
  const created = sum(o.sa.pdu_requests, o.epc.session_requests);
  const w = windowText(o.covered_seconds, o.window_seconds);
  return (
    <SplitCard
      icon={<UsersRound />}
      title="Subscribers"
      link={
        can("subscribers.read") ? (
          <Link className={drill} to="/subscribers">
            Subscribers
          </Link>
        ) : undefined
      }
    >
      <Split className={cn("h-full", rows)}>
        <Cell
          label="Provisioned"
          value={subs.data ? subs.data.total.toLocaleString("en-US") : "—"}
          muted={!subs.data}
          sub="SIMs in MongoDB"
          tip="Subscribers in the subscriber database (MongoDB, open5gs.subscribers): every SIM the core can authenticate."
        />
        <Cell
          label="Attached now"
          value={num(attached)}
          muted={!known(attached)}
          tone={known(attached) && attached > 0 ? "info" : "neutral"}
          sub={
            <>
              4G <N>{num(r.ues_4g)}</N> · 5G <N>{num(ues5)}</N>
            </>
          }
          tip="UEs attached to the MME (4G) and registered at the AMF (5G) now."
        />
        <Cell
          label="Data sessions"
          value={num(r.sessions)}
          muted={!known(r.sessions)}
          sub={known(r.data_ues) ? `${num(r.data_ues)} UEs` : "PDN / PDU sessions"}
          tip="Active data sessions at the SMF (its PFCP sessions on the UPF): one per APN/DNN a UE uses."
        />
        <Cell
          label={`Sessions set up ${w}`}
          value={num(created)}
          muted={!known(created)}
          sub={
            known(o.sa.pdu_failures) ? (
              <>
                <N tone={o.sa.pdu_failures > 0 ? "err" : undefined}>{num(o.sa.pdu_failures)}</N> failed (5G)
              </>
            ) : undefined
          }
          tip="Data sessions requested over the window: 5G PDU session creations plus 4G Create Session requests, and the 5G creations that failed."
        />
        <TrendCell
          o={o}
          trend={trendOf(o, "ues_4g") ?? trendOf(o, "ues_5g")}
          points={addTrends(trendOf(o, "ues_4g")?.points, trendOf(o, "ues_5g")?.points)}
          note="UEs attached (4G) plus registered (5G), averaged per 15 minutes over the window."
        />
      </Split>
    </SplitCard>
  );
}

function ErrorsCard({ o }: { o: Overview }) {
  const can = useCan();
  const e = o.epc;
  const a = o.sa;
  const u = o.user_plane;
  const w = windowText(o.covered_seconds, o.window_seconds);
  const rejects = sum(e.attach_rejects, a.reg_failures);
  const auth = sum(e.auth_failures, a.auth_failures, a.auth_rejects);
  const sess = sum(a.pdu_failures, u.n4_failures);
  return (
    <SplitCard
      icon={<TriangleAlert />}
      title="Errors"
      badge={<span className="rounded bg-surface-2 px-1.5 py-0.5 text-[11px] text-fg-muted">last {w}</span>}
      link={
        can("logs.read") ? (
          <Link className={drill} to="/logs">
            Logs
          </Link>
        ) : undefined
      }
    >
      <Split className={cn("h-full", rows)}>
        <Cell
          label="Rejects"
          value={num(rejects)}
          muted={!known(rejects)}
          tone={known(rejects) && rejects > 0 ? "err" : "neutral"}
          sub={
            <>
              4G <N>{num(e.attach_rejects)}</N> · 5G <N>{num(a.reg_failures)}</N>
            </>
          }
          tip="Attach Rejects the MME sent plus initial registrations the AMF rejected."
        />
        <Cell
          label="Auth failures"
          value={num(auth)}
          muted={!known(auth)}
          tone={known(auth) && auth > 0 ? "warn" : "neutral"}
          sub="SIM keys or SQN"
          tip="Authentication failures on 4G and 5G: usually a SIM whose K or OPc doesn't match the subscriber database, or an IMSI that isn't provisioned."
        />
        <Cell
          label="Session failures"
          value={num(sess)}
          muted={!known(sess)}
          tone={known(sess) && sess > 0 ? "err" : "neutral"}
          sub={
            <>
              PDU <N>{num(a.pdu_failures)}</N> · N4 <N>{num(u.n4_failures)}</N>
            </>
          }
          tip="PDU session creations that failed at the SMF, and N4 (PFCP) session establishments the UPF refused or didn't answer."
        />
        <Cell
          label="GTP-C errors"
          value={num(u.gtp_parse_errors)}
          muted={!known(u.gtp_parse_errors)}
          tone={known(u.gtp_parse_errors) && u.gtp_parse_errors > 0 ? "warn" : "neutral"}
          sub="malformed, discarded"
          tip="GTPv1-C and GTPv2-C messages the SMF discarded because they didn't parse: a peer speaking another version or a broken message."
        />
        <TrendCell o={o} trend={trendOf(o, "errors")} note="Errors per 15 minutes over the window." tone="err" empty="No errors in the window" />
      </Split>
    </SplitCard>
  );
}

/** Domains is the row of four cards under Access. */
export function Domains({ o }: { o: Overview }) {
  return (
    <div className="mb-4 grid gap-4 md:grid-cols-2 2xl:grid-cols-4">
      <UserPlaneCard o={o} />
      <RoutingCard o={o} />
      <SubscribersCard o={o} />
      <ErrorsCard o={o} />
    </div>
  );
}
