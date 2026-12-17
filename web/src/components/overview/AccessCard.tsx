// The Overview's "Access" panel: 4G (EPC) and 5G (SA) side by side, with
// the same rows in each column (base stations and UEs now; requests,
// success and failures over the last 24 hours), and below them the
// figures the shared functions (SMF, UPF, PCF) can't split by access. 5G figures are the AMF's and SMF's own counters; the
// MME exports no attach counters, so 4G attaches are counted from its log.
import { Link } from "@tanstack/react-router";
import { Radio, RadioTower, Waypoints } from "lucide-react";
import { useCan } from "@/lib/auth";
import { listenerTerm } from "@/lib/core";
import { known, nfHealth, num, pct, sum, windowText } from "@/lib/corehealth";
import { Dot, Tip } from "@/components/ui";
import type { Overview } from "./data";
import { Cell, N, Split, drill, type Tone } from "./parts";

type NF = Overview["status"]["nfs"][number];

function ratPath(n: NF | undefined, role: string): { tone: Tone; text: string; tip: string } {
  if (!n) return { tone: "neutral", text: "not in this core", tip: "This core type doesn't run it." };
  const h = nfHealth(n);
  const l = (n.listeners ?? []).find((x) => x.role === role);
  const term = listenerTerm(n.nf, role).label;
  if (h === "off") return { tone: "neutral", text: `${n.title} not used`, tip: `${n.title} isn't enabled.` };
  if (h === "err")
    return { tone: "err", text: `${n.title} down`, tip: `${n.title} (${n.unit}) is ${n.active_state}: no base station can connect.` };
  if (l && !l.listening)
    return {
      tone: "warn",
      text: `${term} not listening`,
      tip: `${n.title} runs but nothing listens on ${l.address} ${l.proto.toUpperCase()} ${l.port}: base stations can't connect.`,
    };
  return {
    tone: "ok",
    text: l ? `${term} ${l.address} listening` : `${n.title} up`,
    tip: l
      ? `${n.title} runs and listens for base stations on ${l.address} ${l.proto.toUpperCase()} ${l.port} (the agent's socket list): set this address in the ${role === "s1ap" ? "eNodeBs" : "gNodeBs"}. The Health page lists every address the functions serve.`
      : `${n.title} runs.`,
  };
}

const rateTone = (ok: number, of: number): Tone =>
  known(of) && of > 0 ? (ok / of >= 0.9 ? "ok" : "warn") : "neutral";

export function AccessCard({ o }: { o: Overview }) {
  const can = useCan();
  const s = o.status;
  const nfs = s.nfs ?? [];
  const get = (k: string) => nfs.find((n) => n.nf === k && (n.enabled || n.active_state === "active"));
  const mme = get("mme");
  const amf = get("amf");
  const r = s.ran;
  const e = o.epc;
  const a = o.sa;
  const w = windowText(o.covered_seconds, o.window_seconds);
  const ues5 = known(r.registered_5g) ? r.registered_5g : r.ues_5g;
  const total = sum(r.ues_4g, ues5);
  const cov =
    o.covered_seconds < o.window_seconds - 120
      ? ` EasyOpen5GS samples every minute from its start and has sampled for ${w} so far, so the figure covers ${w}, not 24 h.`
      : "";
  const sampling = known(o.covered_seconds) && o.covered_seconds < 120;

  const epcCells = [
    <Cell
      key="bs"
      label="eNodeBs"
      value={num(r.enbs)}
      muted={!known(r.enbs)}
      tone={known(r.enbs) && r.enbs > 0 ? "ok" : "neutral"}
      sub="S1 associations now"
      tip="eNodeBs with an S1 association to the MME now (the MME's enb gauge)."
    />,
    <Cell
      key="ues"
      label="UEs attached"
      value={num(r.ues_4g)}
      muted={!known(r.ues_4g)}
      sub={known(r.ues_4g) ? `${pct(r.ues_4g, total)} of UEs · ${num(r.sessions_4g)} sessions` : "MME metrics unavailable"}
      tip="UEs the MME holds an S1 context for now (enb_ue), and the sessions it holds (mme_session). The share is of all UEs on 4G and 5G."
    />,
    <Cell
      key="req"
      label={`Attaches ${w}`}
      value={num(e.attach_requests)}
      muted={!known(e.attach_requests)}
      sub={
        known(e.attach_requests) ? (
          <>
            <N>{num(e.attach_complete)}</N> completed
          </>
        ) : e.logs_available || sampling ? (
          "sampling…"
        ) : (
          "MME log unavailable"
        )
      }
      tip={`Attach requests the MME received and attaches that completed, counted from the MME's log (Open5GS 2.8's MME exports no attach counters).${cov}`}
    />,
    <Cell
      key="rate"
      label="Attach success"
      value={pct(e.attach_complete, e.attach_requests)}
      muted={!known(e.attach_requests) || e.attach_requests === 0}
      tone={rateTone(e.attach_complete, e.attach_requests)}
      sub={`of requests, ${w}`}
      tip="Attaches that completed as a share of the attach requests. A phone that retries counts once per request, so a few failed tries lower it even when every phone got on."
    />,
    <Cell
      key="rej"
      label={`Rejects ${w}`}
      value={num(e.attach_rejects)}
      muted={!known(e.attach_rejects)}
      tone={known(e.attach_rejects) && e.attach_rejects > 0 ? "err" : "neutral"}
      sub="Attach Reject sent"
      tip="Attach Reject messages the MME sent, with any EMM cause (unknown subscriber, roaming not allowed, network failure …). The Logs page shows the cause of each."
    />,
    <Cell
      key="auth"
      label={`Auth failures ${w}`}
      value={num(e.auth_failures)}
      muted={!known(e.auth_failures)}
      tone={known(e.auth_failures) && e.auth_failures > 0 ? "warn" : "neutral"}
      sub="MAC, synch or HSS refused"
      tip="Authentication failures: the UE rejected the network's challenge (MAC failure: K or OPc don't match the SIM; synch failure: the sequence number SQN drifted and is resynchronised) or the HSS refused to send vectors (for example an IMSI it doesn't know)."
    />,
    <Cell
      key="tau"
      label={`TAU ${w}`}
      value={num(e.tau_requests)}
      muted={!known(e.tau_requests)}
      sub="tracking area updates"
      tip="Tracking Area Update requests: attached UEs telling the MME where they are (periodically, and when they move to another tracking area). Open5GS has no 4G paging counter."
    />,
    <Cell
      key="pdn"
      label={`PDN connections ${w}`}
      value={num(e.session_requests)}
      muted={!known(e.session_requests)}
      sub="Create Session requests"
      tip="GTPv2 Create Session Requests the SMF (acting as PGW-C) received: one per 4G data connection (APN) a UE sets up, at attach and later."
    />,
  ];

  const saCells = [
    <Cell
      key="bs"
      label="gNodeBs"
      value={num(r.gnbs)}
      muted={!known(r.gnbs)}
      tone={known(r.gnbs) && r.gnbs > 0 ? "ok" : "neutral"}
      sub="NG associations now"
      tip="gNodeBs with an NG association to the AMF now (the AMF's gnb gauge)."
    />,
    <Cell
      key="ues"
      label="UEs registered"
      value={num(ues5)}
      muted={!known(ues5)}
      sub={known(ues5) ? `${pct(ues5, total)} of UEs · ${num(r.ues_5g)} connected` : "AMF metrics unavailable"}
      tip="UEs in RM-REGISTERED state at the AMF (fivegs_amffunction_rm_registeredsubnbr, all slices), and UEs with an NG connection to a gNodeB now (ran_ue). An idle UE stays registered without a connection."
    />,
    <Cell
      key="req"
      label={`Registrations ${w}`}
      value={num(a.reg_requests)}
      muted={!known(a.reg_requests)}
      sub={
        known(a.reg_requests) ? (
          <>
            <N>{num(a.reg_success)}</N> succeeded · <N>{num(a.mob_requests)}</N> mobility
          </>
        ) : (
          "sampling…"
        )
      }
      tip={`Initial registration requests the AMF received and those that succeeded (TS 28.552 RM.RegInitReq and RM.RegInitSucc), and mobility registration updates.${cov}`}
    />,
    <Cell
      key="rate"
      label="Registration success"
      value={pct(a.reg_success, a.reg_requests)}
      muted={!known(a.reg_requests) || a.reg_requests === 0}
      tone={rateTone(a.reg_success, a.reg_requests)}
      sub={`of requests, ${w}`}
      tip="Successful initial registrations as a share of the requests."
    />,
    <Cell
      key="fail"
      label={`Rejects ${w}`}
      value={num(a.reg_failures)}
      muted={!known(a.reg_failures)}
      tone={known(a.reg_failures) && a.reg_failures > 0 ? "err" : "neutral"}
      sub="Registration Reject sent"
      tip="Initial registrations that failed (RM.RegInitFail), with any 5GMM cause. The Logs page shows the cause of each."
    />,
    <Cell
      key="auth"
      label={`Auth failures ${w}`}
      value={num(sum(a.auth_failures, a.auth_rejects))}
      muted={!known(a.auth_failures)}
      tone={sum(a.auth_failures, a.auth_rejects) > 0 ? "warn" : "neutral"}
      sub={
        known(a.auth_requests) ? (
          <>
            of <N>{num(a.auth_requests)}</N> challenges
          </>
        ) : undefined
      }
      tip="Authentication Failure messages UEs sent (MAC or synch failure: K/OPc mismatch or SQN out of range) plus Authentication Reject messages the AMF sent, against the authentication requests the AMF sent."
    />,
    <Cell
      key="paging"
      label={`Paging ${w}`}
      value={num(a.paging_requests)}
      muted={!known(a.paging_requests)}
      sub={known(a.paging_requests) ? `${pct(a.paging_success, a.paging_requests)} reached the UE` : undefined}
      tip="5G paging procedures the AMF started to wake an idle UE for incoming data, and the share that reached it (MM.Paging5GReq and MM.Paging5GSucc)."
    />,
    <Cell
      key="pdu"
      label={`PDU sessions ${w}`}
      value={num(a.pdu_requests)}
      muted={!known(a.pdu_requests)}
      sub={
        known(a.pdu_requests) ? (
          <>
            <N>{num(a.pdu_success)}</N> created · {num(r.sessions_5g)} now
          </>
        ) : undefined
      }
      tip="PDU sessions the SMF was asked to create and those it created (SM.PduSessionCreationReq and SM.PduSessionCreationSucc), and the PDU sessions the AMF holds now."
    />,
  ];

  const cols = [
    { key: "epc", title: "4G · LTE (EPC)", icon: <Radio />, nf: mme, path: ratPath(mme, "s1ap"), cells: mme ? epcCells : [] },
    { key: "sa", title: "5G · NR (SA)", icon: <RadioTower />, nf: amf, path: ratPath(amf, "ngap"), cells: amf ? saCells : [] },
  ];

  return (
    <div className="panel mb-4 overflow-hidden">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 px-4 py-2.5">
        <h2 className="label-caps">Access</h2>
        <span className="text-[12px] text-fg-subtle">4G and 5G side by side · last {w}</span>
        <span className="ml-auto flex items-center gap-4">
          <Link to="/health" className={drill}>
            Health
          </Link>
          {can("logs.read") && (
            <Link to="/logs" className={drill}>
              Logs
            </Link>
          )}
          {can("subscribers.read") && (
            <Link to="/subscribers" className={drill}>
              Subscribers
            </Link>
          )}
        </span>
      </div>
      <Split className="border-t border-line lg:grid-cols-2">
        {cols.map((c) => (
          <div key={c.key} className="flex min-w-0 flex-col bg-surface">
            <div className="flex items-center gap-2 px-4 py-2.5">
              <span className="grid size-7 place-items-center rounded-md bg-accent-soft text-accent [&>svg]:size-4">
                {c.icon}
              </span>
              <h3 className="text-[13.5px] font-semibold">{c.title}</h3>
              <Tip content={c.path.tip}>
                <span className="ml-auto inline-flex min-w-0 cursor-default items-center gap-1.5 text-[12px] text-fg-muted">
                  <Dot tone={c.path.tone} />
                  <span className="truncate">{c.path.text}</span>
                </span>
              </Tip>
            </div>
            {c.cells.length > 0 ? (
              <Split className="flex-1 grid-cols-2 border-t border-line sm:grid-cols-4 lg:grid-cols-2 2xl:grid-cols-4">
                {c.cells}
              </Split>
            ) : (
              <p className="flex-1 border-t border-line px-4 py-6 text-[12.5px] text-fg-subtle">
                This core doesn't run {c.key === "epc" ? "4G (no MME)" : "5G (no AMF)"}. Core settings choose 4G, 5G or both.
              </p>
            )}
          </div>
        ))}
      </Split>
      <div className="flex items-center gap-2 border-t border-line bg-surface-2/50 px-4 py-1.5">
        <Waypoints className="size-3.5 text-fg-subtle" aria-hidden />
        <p className="label-caps">All access</p>
        <span className="truncate text-[12px] text-fg-subtle">
          not split by access: the SMF, UPF and PCF serve 4G and 5G alike
        </span>
      </div>
      <Split className="grid-cols-2 border-t border-line xl:grid-cols-4">
        <Cell
          label="Data sessions"
          value={num(r.sessions)}
          muted={!known(r.sessions)}
          sub={known(r.data_ues) ? `${num(r.data_ues)} UEs with data` : "at the SMF"}
          tip="Data sessions the SMF holds now (its PFCP sessions on the UPF): one per APN (4G) or DNN (5G) a UE uses, and the UEs with at least one."
        />
        <Cell
          label="Bearers"
          value={num(r.bearers)}
          muted={!known(r.bearers)}
          sub="EPS bearers and QoS flows"
          tip="Bearers (4G) and QoS flows (5G) the SMF holds (bearers_active): one default per session, plus a dedicated one per extra QoS a policy adds (a voice call over IMS)."
        />
        <Cell
          label="Policy sessions"
          value={num(r.policy_sessions)}
          muted={!known(r.policy_sessions)}
          sub="SM policies at the PCF"
          tip="Session-management policy associations at the PCF (fivegs_pcffunction_pa_sessionnbr). Unknown when this core has no PCF (4G only: the PCRF serves policy over Gx and exports no counter)."
        />
        <Cell
          label="UPF sessions"
          value={num(r.upf_sessions)}
          muted={!known(r.upf_sessions)}
          sub="forwarded by the UPF"
          tip="Sessions the UPF forwards now (fivegs_upffunction_upf_sessionnbr). It should match the SMF's data sessions; a gap means the SMF and UPF disagree (look at PFCP on the Health page)."
        />
      </Split>
    </div>
  );
}
