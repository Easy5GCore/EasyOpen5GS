// The Overview's top row: functions running, subscribers attached of those
// provisioned, problems, and routing neighbours.
import { Route, ServerCog, ShieldAlert, UsersRound } from "lucide-react";
import { useCan } from "@/lib/auth";
import { ospfTone } from "@/lib/core";
import { coreProblems, known, num, sum } from "@/lib/corehealth";
import { Spinner } from "@/components/ui";
import { type Overview, useSubscriberTotal } from "./data";
import { KpiCard, N } from "./parts";

export function Kpis({ o }: { o: Overview | undefined }) {
  const can = useCan();
  const subs = useSubscriberTotal(can("subscribers.read"));
  const s = o?.status;
  const nfs = (s?.nfs ?? []).filter((n) => n.enabled || n.active_state === "active");
  const running = nfs.filter((n) => n.active_state === "active").length;
  const failed = nfs.filter((n) => n.active_state === "failed").length;
  const down = nfs.length - running - failed;
  const problems = coreProblems(s);
  const r = s?.ran;
  const attached = r ? sum(r.ues_4g, known(r.registered_5g) ? r.registered_5g : r.ues_5g) : -1;
  const ospf = s?.ospf;
  const bgp = s?.bgp;
  const ospfUp = ospf?.enabled ? (ospf.neighbors ?? []).filter((n) => ["ok", "info"].includes(ospfTone(n.state))).length : 0;
  const bgpUp = bgp?.enabled ? (bgp.neighbors ?? []).filter((n) => n.state === "Established").length : 0;
  const routeDown =
    (ospf?.enabled && ospfUp < Math.max(1, (ospf.neighbors ?? []).length)) ||
    (bgp?.enabled && bgpUp < (bgp.neighbors ?? []).length);

  return (
    <div className="mb-4 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <KpiCard
        label="Functions running"
        icon={<ServerCog />}
        tone={failed ? "err" : down ? "warn" : "ok"}
        to="/health"
        value={
          !o ? (
            <Spinner />
          ) : (
            <span>
              {running}
              <span className="text-fg-subtle">/{nfs.length}</span>
            </span>
          )
        }
        sub={
          failed ? (
            <>
              <N tone="err">{failed}</N> failed
              {down ? (
                <>
                  {" "}
                  · <N tone="warn">{down}</N> stopped
                </>
              ) : null}
            </>
          ) : down ? (
            <>
              <N tone="warn">{down}</N> not running
            </>
          ) : (
            "all operational"
          )
        }
        tip="Open5GS network functions this core runs (the ones enabled at boot) that systemd reports active, out of all of them. Select to open Health, which shows each function's addresses and listeners."
      />
      <KpiCard
        label="Subscribers"
        icon={<UsersRound />}
        tone="info"
        to={can("subscribers.read") ? "/subscribers" : undefined}
        value={
          <span>
            {num(attached)}
            {subs.data && (
              <span className="text-fg-subtle">/{subs.data.total.toLocaleString("en-US")}</span>
            )}
          </span>
        }
        sub="attached / provisioned"
        tip="Attached: UEs the MME holds a context for (4G, enb_ue) plus UEs registered at the AMF (5G, RM-REGISTERED). A phone attached on both counts twice. Provisioned: SIMs in the subscriber database (MongoDB), attached or not."
      />
      <KpiCard
        label="Problems"
        icon={<ShieldAlert />}
        tone={problems.some((p) => p.tone === "err") ? "err" : problems.length ? "warn" : "ok"}
        to="/health"
        value={o ? problems.length : "—"}
        sub={
          problems.length ? (
            <span className={problems[0].tone === "err" ? "text-err" : "text-warn"}>
              {problems[0].where}: {problems[0].text}
            </span>
          ) : s && !s.deployed ? (
            "no core deployed"
          ) : (
            "no problems found"
          )
        }
        tip="What needs attention: network functions down or not listening on an address they should, OSPF neighbours not up, BGP sessions not established. Select to open Health."
      />
      <KpiCard
        label="Routing"
        icon={<Route />}
        tone={!s || !s.deployed || (!ospf?.enabled && !bgp?.enabled) ? "neutral" : routeDown ? "warn" : "ok"}
        to="/network"
        search={{ tab: "routing" }}
        value={
          s && (ospf?.enabled || bgp?.enabled) ? (
            <span>
              {ospfUp + bgpUp}
              <span className="text-fg-subtle">/{(ospf?.neighbors ?? []).length + (bgp?.neighbors ?? []).length}</span>
            </span>
          ) : (
            "off"
          )
        }
        sub={
          s && (ospf?.enabled || bgp?.enabled) ? (
            <>
              OSPF <N>{ospfUp}</N> · BGP <N>{bgpUp}</N> neighbours up
            </>
          ) : s?.mode === "l2" ? (
            "L2: no dynamic routing"
          ) : (
            "no routing neighbour"
          )
        }
        tip="Routing neighbours up of those configured. OSPF carries the network functions' service /32s to the routers base stations and peers sit behind; BGP carries the UE pools to EasyIMS and the provider edge (UE pools never go into OSPF)."
      />
    </div>
  );
}
