// One network function on the Health page, as EasyIMS's FunctionCard: the
// group eyebrow, dot, acronym and name, the unit and how long it has run,
// a status badge; the figures Open5GS exports for it; the addresses it
// should listen on (each checked against the agent's socket list); its
// crashes over 7 days with Acknowledge; links to its configuration and
// logs, and Restart in the ⋯ menu.
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { MoreHorizontal, RotateCw } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { listenerTerm, nfInfo } from "@/lib/core";
import { healthWord, known, nfHealth, num, type Health } from "@/lib/corehealth";
import { crashCause } from "@/lib/crashes";
import { cn, fmtRelative, fmtTime } from "@/lib/utils";
import { Badge, Button, Confirm, Dot, ErrorBox, Menu, MenuItem, Tip } from "@/components/ui";
import { TermBadge } from "@/components/core/parts";
import { Cell, Split } from "@/components/overview/parts";
import { CrashAck } from "./crashes";

type NF = Schemas["CoreNFStatus"];
type RAN = Schemas["CoreRAN"];
type Diameter = Schemas["CoreDiameter"];
type Crashes = Schemas["NFCrashes"];

/** The Health page's function groups, as the sidebar's component groups. */
export const nfGroups: { key: string; title: string; members: string[] }[] = [
  { key: "access", title: "Access & mobility", members: ["mme", "amf"] },
  { key: "sessions", title: "Sessions & user plane", members: ["smf", "upf", "sgwc", "sgwu"] },
  { key: "subscriber", title: "Subscriber data & policy", members: ["hss", "udm", "udr", "ausf", "pcrf", "pcf"] },
  { key: "framework", title: "Service framework", members: ["nrf", "scp", "nssf", "bsf"] },
];

export const groupOf = (nf: string) => nfGroups.find((g) => g.members.includes(nf))?.title ?? "Other";

const tone: Record<Health, "ok" | "warn" | "err" | "neutral"> = { ok: "ok", warn: "warn", err: "err", off: "neutral" };

/** sumKnown adds figures; unknown (-1) when any is. */
const sumKnown = (...v: number[]) => (v.some((x) => !known(x)) ? -1 : v.reduce((a, b) => a + b, 0));

/** figures are the gauges and counters Open5GS exports for an NF (MME, AMF,
 * SMF, UPF, PCF, and the HSS's and PCRF's Diameter counters). */
function figures(nf: string, r: RAN, d?: Diameter): { label: string; value: number; tip: string }[] {
  switch (nf) {
    case "mme":
      return [
        { label: "eNodeBs", value: r.enbs, tip: "eNodeBs with an S1 association (enb)." },
        { label: "UEs", value: r.ues_4g, tip: "UEs with an S1 context (enb_ue)." },
        { label: "Sessions", value: r.sessions_4g, tip: "Sessions the MME holds (mme_session)." },
      ];
    case "amf":
      return [
        { label: "gNodeBs", value: r.gnbs, tip: "gNodeBs with an NG association (gnb)." },
        { label: "Registered", value: r.registered_5g, tip: "UEs in RM-REGISTERED state (fivegs_amffunction_rm_registeredsubnbr)." },
        { label: "Connected", value: r.ues_5g, tip: "UEs with an NG connection now (ran_ue)." },
      ];
    case "smf":
      return [
        { label: "Sessions", value: r.sessions, tip: "PFCP sessions on the UPF (pfcp_sessions_active)." },
        { label: "Bearers", value: r.bearers, tip: "Bearers and QoS flows (bearers_active)." },
        { label: "UEs", value: r.data_ues, tip: "UEs with at least one session (ues_active)." },
      ];
    case "upf":
      return [{ label: "Sessions", value: r.upf_sessions, tip: "Sessions the UPF forwards (fivegs_upffunction_upf_sessionnbr)." }];
    case "pcf":
      return [{ label: "Policies", value: r.policy_sessions, tip: "SM policy associations (fivegs_pcffunction_pa_sessionnbr)." }];
    case "hss":
      if (!d) return [];
      return [
        { label: "Attached", value: d.hss_imsis, tip: "Subscribers the HSS holds a 4G context for: attached through an MME now (hss_imsi)." },
        {
          label: "Auth requests",
          value: d.s6a_air,
          tip: "S6a Authentication-Information-Requests from the MME since the HSS started (s6a_rx_air): the MME asks for authentication vectors when a SIM attaches.",
        },
        {
          label: "Location updates",
          value: d.s6a_ulr,
          tip: "S6a Update-Location-Requests since the HSS started (s6a_rx_ulr): the MME registering a SIM and fetching its profile (APNs, AMBR).",
        },
        {
          label: "S6a errors",
          value: sumKnown(d.s6a_air_errors, d.s6a_ulr_errors),
          tip: "Authentication-Information and Update-Location requests the HSS answered with an error since it started (s6a_rx_air_error + s6a_rx_ulr_error): usually an IMSI not in MongoDB, or a roaming PLMN.",
        },
        {
          label: "Cancel location",
          value: d.s6a_clr,
          tip: "Cancel-Location-Requests the HSS sent to the MME since it started (s6a_tx_clr): a subscriber deleted or its profile replaced.",
        },
        {
          label: "Cx requests",
          value: d.cx_requests,
          tip: "Cx MAR, SAR, UAR and LIR from an IMS since the HSS started (cx_rx_*). EasyIMS uses its own HSS, so 0 is normal.",
        },
      ];
    case "pcrf":
      if (!d) return [];
      return [
        {
          label: "Gx requests",
          value: d.gx_ccr,
          tip: "Gx Credit-Control-Requests from the SMF since the PCRF started (gx_rx_ccr): one when a 4G session starts, changes or ends.",
        },
        {
          label: "Policy pushes",
          value: d.gx_rar,
          tip: "Gx Re-Auth-Requests the PCRF sent to the SMF since it started (gx_tx_rar): a rule pushed into a running session, such as a voice bearer for a VoLTE call.",
        },
        {
          label: "Rx requests",
          value: d.rx_aar,
          tip: "Rx AA-Requests from the P-CSCF since the PCRF started (rx_rx_aar): EasyIMS asking for a voice or video bearer at call setup. 0 until a VoLTE call.",
        },
        {
          label: "Errors",
          value: sumKnown(d.gx_ccr_errors, d.rx_aar_errors),
          tip: "Gx Credit-Control and Rx AA requests the PCRF answered with an error since it started (gx_rx_ccr_error + rx_rx_aar_error).",
        },
      ];
  }
  return [];
}

export function NFCard({ n, ran, diameter, crashes }: { n: NF; ran: RAN; diameter?: Diameter; crashes?: Crashes }) {
  const can = useCan();
  const qc = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const info = nfInfo(n.nf);
  const listeners = n.listeners ?? [];
  let h = nfHealth(n);
  const unacked = crashes ? crashes.total - crashes.acknowledged : 0;
  if (h === "ok" && unacked > 0) h = "warn";
  const off = h === "off";
  const restart = useMutation({
    mutationFn: () =>
      unwrap(api.POST("/services/{unit}/action", { params: { path: { unit: n.unit } }, body: { action: "restart" } })),
    onSuccess: (r) => {
      setConfirm(false);
      if (r.result === "done") toast.success(`${info.title} restarted`);
      else toast.error(`Restart ${info.title}: ${r.result}`);
      void qc.invalidateQueries({ queryKey: ["core-health"] });
    },
  });
  const figs = figures(n.nf, ran, diameter);
  const badge =
    h === "warn" && n.active_state === "active"
      ? unacked > 0 && listeners.every((l) => l.listening)
        ? "crashed"
        : "not listening"
      : off
        ? "not used"
        : healthWord[h];
  return (
    <section
      id={`nf-${n.nf}`}
      className={cn(
        "panel flex min-w-0 scroll-mt-4 flex-col overflow-hidden",
        h === "err" && "border-err/60",
        h === "warn" && "border-warn/60",
        off && "opacity-60",
      )}
    >
      <div className="flex items-start gap-3 px-4 py-3">
        <div className="min-w-0 flex-1">
          <p className="label-caps truncate">{groupOf(n.nf)}</p>
          <div className="mt-0.5 flex min-w-0 items-center gap-2">
            <Dot tone={tone[h]} pulse={h === "ok"} />
            <Tip content={info.what}>
              <h3 className="shrink-0 cursor-help text-[14px] font-semibold">{info.title}</h3>
            </Tip>
            <span className="min-w-0 truncate text-[12px] text-fg-muted">{info.name}</span>
          </div>
          <p className="mono mt-0.5 truncate text-[11.5px] text-fg-muted">
            {n.unit}
            {n.since && n.active_state === "active" ? ` · up ${fmtRelative(n.since).replace(/ ago$/, "")}` : ""}
          </p>
        </div>
        <Badge tone={tone[h]}>{badge}</Badge>
        {can("services.control") && n.enabled && (
          <Menu
            trigger={
              <Button variant="ghost" size="sm" aria-label={`Actions for ${info.title}`}>
                <MoreHorizontal className="size-4" />
              </Button>
            }
          >
            <MenuItem onSelect={() => setConfirm(true)}>
              <RotateCw className="size-3.5" /> Restart
            </MenuItem>
          </Menu>
        )}
      </div>
      {!off && figs.length > 0 && (
        <Split className={cn("border-t border-line", figs.length === 1 ? "grid-cols-1" : figs.length === 2 || figs.length === 4 ? "grid-cols-2" : "grid-cols-3")}>
          {figs.map((f) => (
            <Cell
              key={f.label}
              dense
              label={f.label}
              value={num(f.value)}
              muted={!known(f.value)}
              tip={`${f.tip}${known(f.value) ? "" : " Unknown: the metrics listener didn't answer."}`}
            />
          ))}
        </Split>
      )}
      {!off && (
        <div className="flex-1 border-t border-line px-4 py-2.5">
          <p className="label-caps mb-1.5">Listening</p>
          <ul className="space-y-1">
            {listeners.map((l, i) => (
              <li key={i} className="flex min-w-0 items-center gap-2 text-[12.5px]">
                <TermBadge term={listenerTerm(n.nf, l.role)} />
                <span className="mono min-w-0 flex-1 truncate text-fg-muted">
                  {l.address} {l.proto.toUpperCase()} {l.port}
                </span>
                <Tip
                  content={
                    l.listening
                      ? "The socket is bound: the function accepts connections here."
                      : "Nothing listens here: the function is down or failed to bind the address."
                  }
                >
                  <span className="inline-flex cursor-default items-center gap-1.5 text-[11.5px] text-fg-subtle">
                    <Dot tone={l.listening ? "ok" : "err"} />
                    {l.listening ? "listening" : "not bound"}
                  </span>
                </Tip>
              </li>
            ))}
            {listeners.length === 0 && <li className="text-[12.5px] text-fg-subtle">No listener to check.</li>}
          </ul>
        </div>
      )}
      {crashes && crashes.total > 0 && (
        <div className="border-t border-line px-4 py-2.5">
          <p className="label-caps mb-1.5">
            Crashes · 7 days{" "}
            <span className={cn("normal-case", unacked > 0 ? "text-warn" : "text-fg-subtle")}>
              {crashes.total}
              {crashes.acknowledged > 0 ? ` (${crashes.acknowledged} acknowledged)` : ""}
            </span>
          </p>
          <ul className="mb-2 space-y-0.5 text-[12px]">
            {crashes.items.slice(0, 3).map((c) => (
              <li key={c.at + c.unit} className={cn("truncate", c.acknowledged ? "text-fg-subtle" : "text-fg-muted")}>
                {fmtTime(c.at)} · {c.signal || "crash"} · {crashCause(c)}
              </li>
            ))}
          </ul>
          <CrashAck name={info.title} crashes={crashes} />
        </div>
      )}
      <div className="flex items-center gap-4 border-t border-line px-4 py-2 text-[12px]">
        {can("config.read") && (
          <Link to="/config/$component" params={{ component: n.nf }} className="text-accent hover:underline">
            Configuration
          </Link>
        )}
        {can("logs.read") && (
          <Link to="/logs" search={{ unit: n.unit }} className="text-accent hover:underline">
            Logs
          </Link>
        )}
      </div>
      <Confirm
        open={confirm}
        onOpenChange={setConfirm}
        title={`Restart ${info.title}?`}
        confirmLabel="Restart"
        loading={restart.isPending}
        onConfirm={() => restart.mutate()}
      >
        <p>
          systemd restarts <span className="mono">{n.unit}</span>.{" "}
          {n.nf === "mme" || n.nf === "amf"
            ? "Base stations reconnect and phones attach again."
            : ["sgwc", "sgwu", "smf", "upf"].includes(n.nf)
              ? "Data sessions through it drop and phones set them up again."
              : "Other functions retry their requests while it starts."}
        </p>
        <ErrorBox error={restart.error} className="mt-3" />
      </Confirm>
    </section>
  );
}
