// The subscriber editor of the detail page (edit and create): every field
// of an Open5GS 2.8 subscriber, in sections with their 3GPP references.
// Identity, security, subscription (status, access mode, barring, access
// restrictions, timer), UE-AMBR, then slices with their data networks,
// each with QoS, rates, fixed addresses, routes and PCC rules.
import { useState, type ReactNode } from "react";
import { ChevronDown, ChevronRight, Dices, Plus, Trash2 } from "lucide-react";
import { cn } from "@/lib/utils";
import { Badge, Button, Input, Select, Textarea } from "@/components/ui";
import {
  ACCESS_MODE,
  ARD_BITS,
  ODB_BITS,
  SESSION_TYPES,
  SSTS,
  STATUS,
  fmtRate,
  pccDefaults,
  qciLabel,
  randomHex,
  sessionDefaults,
  sliceDefaults,
  sliceLabel,
  type PCCForm,
  type SessionForm,
  type SliceForm,
  type SubForm,
} from "@/lib/subscribers";
import { AMBRInputs, BitChecks, Check, F, Num, QciSelect, Section, useCoreOffer } from "./parts";

type Set = (fn: (f: SubForm) => void) => void;

export function SubscriberEditor({
  f,
  set,
  errors,
  creating,
  stored,
}: {
  f: SubForm;
  set: Set;
  errors: Record<string, string>;
  creating: boolean;
  /** Which keys are stored (editing): their inputs may stay empty. */
  stored?: { k: boolean; opc: boolean; op: boolean };
}) {
  const offer = useCoreOffer();
  return (
    <div className="space-y-4">
      <div className="grid min-w-0 gap-4 xl:grid-cols-2">
        <Identity f={f} set={set} errors={errors} creating={creating} plmn={offer.plmn} />
        <Security f={f} set={set} errors={errors} creating={creating} stored={stored} />
      </div>
      <Subscription f={f} set={set} errors={errors} />
      <Section
        title="UE-AMBR"
        spec="TS 23.401 4.7.3 · TS 23.501 5.7.2.6"
        description="Aggregate maximum bit rate: the most this SIM's non-GBR traffic may use in total, over all its data networks. Each data network also has its own session AMBR below; the lower limit wins."
      >
        <AMBRInputs value={f.ambr} onChange={(a) => set((x) => void (x.ambr = a))} errors={errors} path="ambr" what="the SIM, over all its sessions," />
      </Section>
      <Slices f={f} set={set} errors={errors} offerDnns={offer.dnns} offerSlices={offer.slices} />
    </div>
  );
}

function Identity({ f, set, errors, creating, plmn }: { f: SubForm; set: Set; errors: Record<string, string>; creating: boolean; plmn: string }) {
  return (
    <Section title="Identity" spec="TS 23.003" description="Who the SIM is: its IMSI, its phone numbers and the phone it was last seen in.">
      <div className="grid min-w-0 gap-4">
        <F
          label="IMSI"
          spec="TS 23.003 2.2"
          help="International Mobile Subscriber Identity: MCC (3 digits, country) + MNC (2-3 digits, network) + MSIN (the SIM's number). Printed on the SIM sheet; the core finds the subscriber by it. It cannot change: copy the profile to a new IMSI instead."
          error={errors.imsi}
          hint={
            plmn && f.imsi.length >= plmn.length && !f.imsi.startsWith(plmn)
              ? `This core's PLMN is ${plmn} but this IMSI starts differently: the phone sees the network as roaming and may refuse to attach.`
              : creating
                ? `Usually 15 digits${plmn ? `, starting with ${plmn} (this core's MCC + MNC)` : ""}.`
                : "Fixed for an existing subscriber."
          }
        >
          <Input
            className="mono"
            value={f.imsi}
            disabled={!creating}
            inputMode="numeric"
            maxLength={15}
            placeholder={plmn ? `${plmn}…` : ""}
            aria-label="IMSI"
            aria-invalid={!!errors.imsi || undefined}
            onChange={(e) => set((x) => void (x.imsi = e.target.value.replace(/\D/g, "")))}
          />
        </F>
        <div className="grid min-w-0 gap-4 sm:grid-cols-2">
          <F
            label="MSISDN"
            spec="TS 23.003 3.3"
            help="The SIM's phone numbers (country code + number, no +). Open5GS keeps up to two; voice (IMS) and SMS use them, data works without one."
            error={errors.msisdn}
            hint="Optional; up to two, comma-separated."
          >
            <Input className="mono" aria-label="MSISDN" value={f.msisdn} placeholder="none" onChange={(e) => set((x) => void (x.msisdn = e.target.value))} />
          </F>
          <F
            label="IMEISV"
            spec="TS 23.003 6.2.2"
            help="International Mobile Equipment Identity and Software Version: the phone (not the SIM) this subscriber was last seen in. The HSS/UDM writes it when the phone attaches; set it by hand only to pre-register a device. Empty = not seen yet."
            error={errors.imeisv}
            hint="Filled in by the core on attach."
          >
            <Input
              className="mono"
              aria-label="IMEISV"
              value={f.imeisv}
              inputMode="numeric"
              maxLength={16}
              placeholder="not seen yet"
              onChange={(e) => set((x) => void (x.imeisv = e.target.value.replace(/\D/g, "")))}
            />
          </F>
        </div>
      </div>
    </Section>
  );
}

function Security({
  f,
  set,
  errors,
  creating,
  stored,
}: {
  f: SubForm;
  set: Set;
  errors: Record<string, string>;
  creating: boolean;
  stored?: { k: boolean; opc: boolean; op: boolean };
}) {
  const keep = (has?: boolean) => (!creating && has ? "Stored. Leave empty to keep it." : undefined);
  return (
    <Section
      title="Security"
      spec="TS 33.401 · TS 35.206"
      description="The SIM's authentication keys (Milenage). They must match what is programmed in the SIM, or authentication fails."
      actions={
        creating && (
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              set((x) => {
                x.k = randomHex(16);
                x.opc = randomHex(16);
                x.useOp = false;
              })
            }
          >
            <Dices className="size-3.5" /> Random K and OPc
          </Button>
        )
      }
    >
      <div className="grid min-w-0 gap-4">
        <F
          label="K"
          help="The subscriber key: 128 bits (32 hex characters) shared only by the SIM and the core. It never leaves them; the network proves itself to the SIM with it."
          error={errors.k}
          hint={keep(stored?.k) ?? "32 hex characters, from the SIM sheet."}
        >
          <Input
            className="mono"
            aria-label="K"
            value={f.k}
            autoComplete="off"
            spellCheck={false}
            maxLength={32}
            placeholder={!creating && stored?.k ? "•••• stored ••••" : ""}
            aria-invalid={!!errors.k || undefined}
            onChange={(e) => set((x) => void (x.k = e.target.value.trim()))}
          />
        </F>
        <F
          label={f.useOp ? "OP" : "OPc"}
          help="OP is the operator's key, the same for many SIMs; OPc is OP mixed with this SIM's K (TS 35.206 4.1). Open5GS stores OPc: give OP and it works out OPc."
          error={errors.opc}
          hint={keep(f.useOp ? stored?.op : stored?.opc) ?? "32 hex characters."}
        >
          <Input
            className="mono"
            aria-label={f.useOp ? "OP" : "OPc"}
            value={f.opc}
            autoComplete="off"
            spellCheck={false}
            maxLength={32}
            placeholder={!creating && (stored?.opc || stored?.op) ? "•••• stored ••••" : ""}
            aria-invalid={!!errors.opc || undefined}
            onChange={(e) => set((x) => void (x.opc = e.target.value.trim()))}
          />
        </F>
        <Check checked={f.useOp} onChange={(v) => set((x) => void (x.useOp = v))}>
          I have OP instead of OPc (the core works out OPc and stores that)
        </Check>
        <div className="grid min-w-0 gap-4 sm:grid-cols-2">
          <F
            label="AMF"
            spec="TS 33.102 6.3.2"
            help="Authentication Management Field: 16 bits (4 hex characters) mixed into every authentication. 8000 marks an EPS/5G authentication; change it only if the SIM vendor says so. Not the 5G AMF network function."
            error={errors.amf}
            hint="Usually 8000."
          >
            <Input className="mono" aria-label="AMF" value={f.amf} maxLength={4} onChange={(e) => set((x) => void (x.amf = e.target.value.trim()))} />
          </F>
          <F
            label="SQN"
            spec="TS 33.102 C.1"
            help="Sequence number: a 48-bit counter the HSS/UDM raises at every authentication so the SIM can reject replays. The core re-synchronises it by itself when the SIM reports it out of step; edit it only to reset a test SIM."
            error={errors.sqn}
            hint={creating ? "Empty: starts at 1." : "Advances on every attach; sent only if you change it."}
          >
            <Input
              className="mono"
              aria-label="SQN"
              value={f.sqn}
              inputMode="numeric"
              placeholder="1"
              onChange={(e) => set((x) => void (x.sqn = e.target.value.replace(/\D/g, "")))}
            />
          </F>
        </div>
      </div>
    </Section>
  );
}

function Subscription({ f, set, errors }: { f: SubForm; set: Set; errors: Record<string, string> }) {
  const barred = f.subscriber_status === 1;
  return (
    <Section
      title="Subscription"
      spec="TS 29.272 7.3"
      description="What the HSS tells the MME about this SIM over S6a. These apply to 4G; the 5G core uses the slices and data networks below."
    >
      <div className="grid min-w-0 gap-5">
        <div className="grid min-w-0 gap-4 md:grid-cols-3">
          <F
            label="Subscriber status"
            spec="7.3.29"
            help="SERVICE_GRANTED lets the SIM attach. OPERATOR_DETERMINED_BARRING restricts it according to the barring bits below."
            hint={STATUS.find((s) => s.value === f.subscriber_status)?.help}
          >
            <Select aria-label="Subscriber status" value={f.subscriber_status} onChange={(e) => set((x) => void (x.subscriber_status = Number(e.target.value)))}>
              {STATUS.map((s) => (
                <option key={s.value} value={s.value}>
                  {s.label}
                </option>
              ))}
            </Select>
          </F>
          <F
            label="Network access mode"
            spec="7.3.21"
            help="Which domains the SIM may use: packet (data) and circuit (CS fallback voice, SMS over SGs), or packet only."
            hint={ACCESS_MODE.find((s) => s.value === f.network_access_mode)?.help}
          >
            <Select aria-label="Network access mode" value={f.network_access_mode} onChange={(e) => set((x) => void (x.network_access_mode = Number(e.target.value)))}>
              {!ACCESS_MODE.some((m) => m.value === f.network_access_mode) && <option value={f.network_access_mode}>{f.network_access_mode} (reserved)</option>}
              {ACCESS_MODE.map((s) => (
                <option key={s.value} value={s.value}>
                  {s.label}
                </option>
              ))}
            </Select>
          </F>
          <F
            label="Periodic RAU/TAU timer"
            spec="7.3.134"
            help="Subscribed-Periodic-RAU-TAU-Timer: how often an idle phone must check in (tracking area update), in minutes. The HSS sends it in seconds. Longer saves battery (IoT); shorter finds lost phones sooner. 0 = the MME's own default."
            error={errors.subscribed_rau_tau_timer}
            hint="Minutes; 12 is the Open5GS default."
          >
            <Num label="Periodic RAU/TAU timer" value={f.subscribed_rau_tau_timer} min={0} onChange={(v) => set((x) => void (x.subscribed_rau_tau_timer = v))} />
          </F>
        </div>
        <div className="min-w-0">
          <div className="mb-2 flex flex-wrap items-center gap-2">
            <span className="label-caps">Operator determined barring</span>
            <span className="font-mono text-[10.5px] text-fg-subtle">7.3.30</span>
            <Badge tone={f.operator_determined_barring ? (barred ? "warn" : "neutral") : "neutral"} className="mono">
              {f.operator_determined_barring}
            </Badge>
            <span className="text-xs text-fg-subtle">
              {barred
                ? "In force: the status above is operator determined barring."
                : "Stored, but in force only when the status is operator determined barring."}
            </span>
          </div>
          <BitChecks mask={f.operator_determined_barring} bits={ODB_BITS} onChange={(m) => set((x) => void (x.operator_determined_barring = m))} />
        </div>
        <div className="min-w-0">
          <div className="mb-2 flex flex-wrap items-center gap-2">
            <span className="label-caps">Access restriction data</span>
            <span className="font-mono text-[10.5px] text-fg-subtle">7.3.31</span>
            <Badge className="mono">{f.access_restriction_data}</Badge>
            <span className="text-xs text-fg-subtle">Radio accesses this SIM may not use. 32 (handover to non-3GPP not allowed) is the default.</span>
          </div>
          <BitChecks mask={f.access_restriction_data} bits={ARD_BITS} onChange={(m) => set((x) => void (x.access_restriction_data = m))} />
        </div>
      </div>
    </Section>
  );
}

function Slices({
  f,
  set,
  errors,
  offerDnns,
  offerSlices,
}: {
  f: SubForm;
  set: Set;
  errors: Record<string, string>;
  offerDnns: string[];
  offerSlices: { sst: number; sd: string }[];
}) {
  const free = offerSlices.find((o) => !f.slices.some((s) => s.sst === o.sst && s.sd === o.sd));
  return (
    <Section
      title="Slices and data networks"
      spec="TS 23.501 5.15 · TS 23.401 4.7"
      description="Each slice (S-NSSAI) lists the data networks (APNs/DNNs) the SIM may open sessions to, with their QoS. 4G uses the default slice's data networks; 5G phones pick a slice, then a data network."
      actions={
        <Button
          size="sm"
          variant="outline"
          disabled={f.slices.length >= 8}
          onClick={() =>
            set((x) => {
              const sl = sliceDefaults(free?.sst ?? 1, free?.sd ?? "", [offerDnns[0] ?? "internet"], x.ambr);
              sl.default = x.slices.length === 0;
              x.slices.push(sl);
            })
          }
        >
          <Plus className="size-3.5" /> Add slice
        </Button>
      }
    >
      {errors.slices && <p className="mb-3 text-xs text-err">{errors.slices}</p>}
      <datalist id="sub-dnns">
        {offerDnns.map((d) => (
          <option key={d} value={d} />
        ))}
      </datalist>
      <div className="space-y-4">
        {f.slices.map((sl, i) => (
          <SliceCard key={sl.key} sl={sl} i={i} f={f} set={set} errors={errors} offerDnns={offerDnns} offerSlices={offerSlices} />
        ))}
      </div>
    </Section>
  );
}

function SliceCard({
  sl,
  i,
  f,
  set,
  errors,
  offerDnns,
  offerSlices,
}: {
  sl: SliceForm;
  i: number;
  f: SubForm;
  set: Set;
  errors: Record<string, string>;
  offerDnns: string[];
  offerSlices: { sst: number; sd: string }[];
}) {
  const p = `slices.${i}`;
  const upd = (fn: (s: SliceForm) => void) => set((x) => fn(x.slices[i]));
  const offered = offerSlices.some((o) => o.sst === sl.sst && o.sd === sl.sd.toLowerCase());
  const nextDnn = offerDnns.find((d) => !sl.sessions.some((s) => s.dnn === d)) ?? "";
  return (
    <div className="min-w-0 rounded-lg border border-line">
      <div className="flex flex-wrap items-center gap-2 border-b border-line bg-surface-2/50 px-3 py-2">
        <span className="text-[13px] font-semibold">Slice {i + 1}</span>
        <Badge tone="info" className="mono">
          {sliceLabel(sl.sst, sl.sd.toLowerCase())}
        </Badge>
        {SSTS[sl.sst] && <span className="text-xs text-fg-muted">{SSTS[sl.sst]}</span>}
        {sl.default && <Badge tone="ok">default</Badge>}
        {!offered && offerSlices.length > 0 && <Badge tone="warn">not offered by the core</Badge>}
        <Button
          size="sm"
          variant="ghost"
          className="ml-auto"
          aria-label={`Remove slice ${i + 1}`}
          disabled={f.slices.length <= 1}
          onClick={() =>
            set((x) => {
              const was = x.slices[i].default;
              x.slices.splice(i, 1);
              if (was && x.slices.length && !x.slices.some((s) => s.default)) x.slices[0].default = true;
            })
          }
        >
          <Trash2 className="size-3.5 text-err" /> Remove slice
        </Button>
      </div>
      <div className="space-y-4 p-3">
        <div className="grid min-w-0 items-start gap-4 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
          <F
            label="SST"
            spec="TS 23.003 28.4.2"
            help="Slice/Service Type: 1 eMBB (mobile broadband), 2 URLLC (low latency), 3 MIoT (massive IoT), 4 V2X, 5 HMTC; 128-255 are operator-specific. Must be a slice the core and the gNodeBs serve."
            error={errors[`${p}.sst`]}
          >
            <Num label="SST" value={sl.sst} min={1} max={255} invalid={!!errors[`${p}.sst`]} onChange={(v) => upd((s) => void (s.sst = v))} />
          </F>
          <F
            label="SD"
            help="Slice Differentiator: 6 hex characters telling apart slices of the same SST. Empty = none (the usual)."
            error={errors[`${p}.sd`]}
            hint={offerSlices.length ? `Core slices: ${offerSlices.map((o) => sliceLabel(o.sst, o.sd)).join(", ")}` : undefined}
          >
            <Input className="mono" aria-label="SD" value={sl.sd} maxLength={6} placeholder="none" onChange={(e) => upd((s) => void (s.sd = e.target.value.trim()))} />
          </F>
          <div className="pt-6">
            <Check
              checked={sl.default}
              help="A default S-NSSAI: the slice a 5G phone gets when it asks for none. The first slice is the default when none is."
              onChange={(v) => upd((s) => void (s.default = v))}
            >
              Default slice
            </Check>
          </div>
        </div>
        {errors[`${p}.sessions`] && <p className="text-xs text-err">{errors[`${p}.sessions`]}</p>}
        {sl.sessions.map((s, j) => (
          <SessionPanel key={s.key} s={s} p={`${p}.sessions.${j}`} errors={errors} count={sl.sessions.length} upd={(fn) => upd((x) => fn(x.sessions[j]))} remove={() => upd((x) => void x.sessions.splice(j, 1))} />
        ))}
        <Button
          size="sm"
          variant="outline"
          disabled={sl.sessions.length >= 4}
          onClick={() => upd((x) => void x.sessions.push(sessionDefaults(nextDnn, f.ambr)))}
        >
          <Plus className="size-3.5" /> Add data network
        </Button>
      </div>
    </div>
  );
}

/** Fold is a disclosure inside a session (works in a read-only fieldset). */
function Fold({ title, summary, children, defaultOpen }: { title: string; summary?: ReactNode; children: ReactNode; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(!!defaultOpen);
  return (
    <div className="min-w-0 rounded-md border border-line">
      <div
        role="button"
        tabIndex={0}
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            setOpen((o) => !o);
          }
        }}
        className={cn("flex cursor-pointer items-center gap-2 px-3 py-2 select-none hover:bg-surface-2/60", open && "border-b border-line")}
      >
        {open ? <ChevronDown className="size-3.5 text-fg-subtle" /> : <ChevronRight className="size-3.5 text-fg-subtle" />}
        <span className="text-[12.5px] font-medium">{title}</span>
        {summary && <span className="min-w-0 truncate text-xs text-fg-subtle">{summary}</span>}
      </div>
      {open && <div className="min-w-0 space-y-4 p-3">{children}</div>}
    </div>
  );
}

function SessionPanel({
  s,
  p,
  errors,
  count,
  upd,
  remove,
}: {
  s: SessionForm;
  p: string;
  errors: Record<string, string>;
  count: number;
  upd: (fn: (s: SessionForm) => void) => void;
  remove: () => void;
}) {
  const addrSummary =
    [s.static_ipv4, s.static_ipv6, s.smf_ipv4 && `SMF ${s.smf_ipv4}`, s.ipv4_framed_routes && "routes", s.lbo_roaming_allowed && "LBO"].filter(Boolean).join(" · ") ||
    "addresses from the pool";
  const addrErr = ["static_ipv4", "static_ipv6", "smf_ipv4", "smf_ipv6", "ipv4_framed_routes", "ipv6_framed_routes"].some((k) => errors[`${p}.${k}`]);
  const pccErr = Object.keys(errors).some((k) => k.startsWith(`${p}.pcc_rules`));
  return (
    <div className="min-w-0 rounded-md border border-line bg-surface-2/30">
      <div className="flex flex-wrap items-center gap-2 border-b border-line px-3 py-2">
        <span className="mono min-w-0 text-[13px] font-semibold break-all">{s.dnn || "unnamed"}</span>
        <span className="text-xs text-fg-muted">
          {SESSION_TYPES.find((t) => t.value === s.type)?.label} · QCI {s.qci} ({qciLabel(s.qci)}) · ARP {s.arp_priority} · ↑{fmtRate(s.ambr.uplink)} ↓
          {fmtRate(s.ambr.downlink)}
        </span>
        <Button size="sm" variant="ghost" className="ml-auto" disabled={count <= 1} aria-label={`Remove ${s.dnn || "data network"}`} onClick={remove}>
          <Trash2 className="size-3.5 text-err" />
        </Button>
      </div>
      <div className="min-w-0 space-y-4 p-3">
        <div className="grid min-w-0 gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <F
            label="DNN / APN"
            spec="TS 23.003 9"
            help="Data network name (APN in 4G): the name the phone asks for to reach a network, e.g. internet or ims. It must be one of the core's data networks (Core settings) to get an address."
            error={errors[`${p}.dnn`]}
          >
            <Input className="mono" aria-label="DNN" list="sub-dnns" value={s.dnn} onChange={(e) => upd((x) => void (x.dnn = e.target.value.trim()))} />
          </F>
          <F
            label="Session type"
            spec="TS 24.501 9.11.4.11"
            help="PDN/PDU session type: the address families the phone gets. IPv4v6 gives both when the phone asks for both; the data network's pools must have them."
          >
            <Select aria-label="Session type" value={s.type} onChange={(e) => upd((x) => void (x.type = Number(e.target.value)))}>
              {SESSION_TYPES.map((t) => (
                <option key={t.value} value={t.value}>
                  {t.label}
                </option>
              ))}
            </Select>
          </F>
          <F
            label="QCI / 5QI"
            spec="TS 23.501 5.7.4"
            help="QoS class of the default bearer / QoS flow (QCI in 4G, TS 23.203 6.1.7; 5QI in 5G): priority, delay budget and loss rate. 9 for internet, 5 for IMS signalling; GBR classes (1-4...) need a PCC rule with a guaranteed rate."
            error={errors[`${p}.qci`]}
          >
            <QciSelect value={s.qci} invalid={!!errors[`${p}.qci`]} onChange={(v) => upd((x) => void (x.qci = v))} />
          </F>
          <F
            label="ARP priority"
            spec="TS 23.401 4.7.3"
            help="Allocation and Retention Priority level: 1 is the most important, 15 the least. Decides who gets resources when the cell is full."
            error={errors[`${p}.arp_priority`]}
          >
            <Num label="ARP priority" value={s.arp_priority} min={1} max={15} invalid={!!errors[`${p}.arp_priority`]} onChange={(v) => upd((x) => void (x.arp_priority = v))} />
          </F>
          <F label="Pre-emption capability" help="May this session take resources from lower-priority sessions when the cell is full? Disabled is usual.">
            <Select aria-label="Pre-emption capability" value={s.arp_capability} onChange={(e) => upd((x) => void (x.arp_capability = Number(e.target.value)))}>
              <option value={1}>Disabled (may not pre-empt)</option>
              <option value={2}>Enabled (may pre-empt)</option>
            </Select>
          </F>
          <F label="Pre-emption vulnerability" help="May higher-priority sessions take this session's resources? Disabled protects it.">
            <Select aria-label="Pre-emption vulnerability" value={s.arp_vulnerability} onChange={(e) => upd((x) => void (x.arp_vulnerability = Number(e.target.value)))}>
              <option value={1}>Disabled (protected)</option>
              <option value={2}>Enabled (may be pre-empted)</option>
            </Select>
          </F>
        </div>
        <div className="min-w-0">
          <div className="mb-2 flex items-center gap-2">
            <span className="label-caps">Session AMBR</span>
            <span className="font-mono text-[10.5px] text-fg-subtle">APN-AMBR · TS 23.401 4.7.3</span>
          </div>
          <AMBRInputs value={s.ambr} onChange={(a) => upd((x) => void (x.ambr = a))} errors={errors} path={`${p}.ambr`} what="this data network's sessions" />
        </div>
        <Fold title="Addresses and routes" summary={addrSummary} defaultOpen={addrErr}>
          <div className="grid min-w-0 gap-4 sm:grid-cols-2">
            <F label="Static IPv4" help="A fixed address for this SIM on this data network, instead of one from the pool. It should lie inside the data network's pool and be unique." error={errors[`${p}.static_ipv4`]} hint="Empty: from the pool.">
              <Input className="mono" aria-label="Static IPv4" value={s.static_ipv4} placeholder="from the pool" onChange={(e) => upd((x) => void (x.static_ipv4 = e.target.value.trim()))} />
            </F>
            <F label="Static IPv6" help="A fixed IPv6 address (the core gives the /64 around it) instead of one from the pool." error={errors[`${p}.static_ipv6`]} hint="Empty: from the pool.">
              <Input className="mono" aria-label="Static IPv6" value={s.static_ipv6} placeholder="from the pool" onChange={(e) => upd((x) => void (x.static_ipv6 = e.target.value.trim()))} />
            </F>
            <F
              label="SMF / PGW-C IPv4"
              help="4G only: the SMF (acting as PGW-C) the MME should use for this data network, instead of the one it finds by DNS. Leave empty on a single-core appliance."
              error={errors[`${p}.smf_ipv4`]}
              hint="Empty: the core's own SMF."
            >
              <Input className="mono" aria-label="SMF IPv4" value={s.smf_ipv4} placeholder="default" onChange={(e) => upd((x) => void (x.smf_ipv4 = e.target.value.trim()))} />
            </F>
            <F label="SMF / PGW-C IPv6" help="As SMF IPv4, over IPv6." error={errors[`${p}.smf_ipv6`]} hint="Empty: the core's own SMF.">
              <Input className="mono" aria-label="SMF IPv6" value={s.smf_ipv6} placeholder="default" onChange={(e) => upd((x) => void (x.smf_ipv6 = e.target.value.trim()))} />
            </F>
            <F
              label="Framed routes, IPv4"
              help="Networks behind this SIM (a router or modem with a LAN): the UPF routes them to the SIM. One per line, address/length, up to 8. Usually needs a static address too."
              error={errors[`${p}.ipv4_framed_routes`]}
            >
              <Textarea className="mono h-16 text-[12.5px]" aria-label="Framed routes IPv4" value={s.ipv4_framed_routes} placeholder="192.168.10.0/24" onChange={(e) => upd((x) => void (x.ipv4_framed_routes = e.target.value))} />
            </F>
            <F label="Framed routes, IPv6" help="IPv6 networks behind this SIM, one per line, up to 8." error={errors[`${p}.ipv6_framed_routes`]}>
              <Textarea className="mono h-16 text-[12.5px]" aria-label="Framed routes IPv6" value={s.ipv6_framed_routes} placeholder="2001:db8:10::/48" onChange={(e) => upd((x) => void (x.ipv6_framed_routes = e.target.value))} />
            </F>
          </div>
          <Check
            checked={s.lbo_roaming_allowed}
            help="Local breakout: when roaming, the visited network may connect this data network itself instead of tunnelling home (TS 23.501 5.6.4)."
            onChange={(v) => upd((x) => void (x.lbo_roaming_allowed = v))}
          >
            Local breakout allowed when roaming
          </Check>
        </Fold>
        <Fold
          title="PCC rules"
          summary={s.pcc_rules.length ? `${s.pcc_rules.length} rule${s.pcc_rules.length === 1 ? "" : "s"}: ${s.pcc_rules.map((r) => `QCI ${r.qci}`).join(", ")}` : "none: no dedicated bearers"}
          defaultOpen={pccErr}
        >
          <p className="text-xs text-fg-muted">
            Predefined policy rules (TS 29.212): each sets up a dedicated bearer / QoS flow with its own QCI and rates for the traffic its flows match, as soon as the session starts. EasyIMS asks for voice bearers itself over Rx/N5; static rules are for other fixed services.
          </p>
          {s.pcc_rules.map((r, k) => (
            <PCCPanel key={r.key} r={r} p={`${p}.pcc_rules.${k}`} errors={errors} n={k + 1} upd={(fn) => upd((x) => fn(x.pcc_rules[k]))} remove={() => upd((x) => void x.pcc_rules.splice(k, 1))} />
          ))}
          {errors[`${p}.pcc_rules`] && <p className="text-xs text-err">{errors[`${p}.pcc_rules`]}</p>}
          <Button size="sm" variant="outline" disabled={s.pcc_rules.length >= 8} onClick={() => upd((x) => void x.pcc_rules.push(pccDefaults()))}>
            <Plus className="size-3.5" /> Add PCC rule
          </Button>
        </Fold>
      </div>
    </div>
  );
}

function PCCPanel({
  r,
  p,
  errors,
  n,
  upd,
  remove,
}: {
  r: PCCForm;
  p: string;
  errors: Record<string, string>;
  n: number;
  upd: (fn: (r: PCCForm) => void) => void;
  remove: () => void;
}) {
  return (
    <div className="min-w-0 rounded-md border border-line">
      <div className="flex items-center gap-2 border-b border-line px-3 py-1.5">
        <span className="text-[12.5px] font-medium">Rule {n}</span>
        <span className="text-xs text-fg-subtle">
          QCI {r.qci} · {qciLabel(r.qci)}
        </span>
        <Button size="sm" variant="ghost" className="ml-auto" aria-label={`Remove rule ${n}`} onClick={remove}>
          <Trash2 className="size-3.5 text-err" />
        </Button>
      </div>
      <div className="min-w-0 space-y-4 p-3">
        <div className="grid min-w-0 gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <F label="QCI / 5QI" help="QoS class of the dedicated bearer this rule creates." error={errors[`${p}.qci`]}>
            <QciSelect value={r.qci} onChange={(v) => upd((x) => void (x.qci = v))} />
          </F>
          <F label="ARP priority" help="1 (most important) to 15. 0 = not set." error={errors[`${p}.arp_priority`]}>
            <Num label="Rule ARP priority" value={r.arp_priority} min={0} max={15} onChange={(v) => upd((x) => void (x.arp_priority = v))} />
          </F>
          <F label="Pre-emption capability" help="May this bearer take resources from lower-priority ones?">
            <Select aria-label="Rule pre-emption capability" value={r.arp_capability} onChange={(e) => upd((x) => void (x.arp_capability = Number(e.target.value)))}>
              {r.arp_capability === 0 && <option value={0}>Not set</option>}
              <option value={1}>Disabled</option>
              <option value={2}>Enabled</option>
            </Select>
          </F>
          <F label="Pre-emption vulnerability" help="May higher-priority bearers take this bearer's resources?">
            <Select aria-label="Rule pre-emption vulnerability" value={r.arp_vulnerability} onChange={(e) => upd((x) => void (x.arp_vulnerability = Number(e.target.value)))}>
              {r.arp_vulnerability === 0 && <option value={0}>Not set</option>}
              <option value={1}>Disabled</option>
              <option value={2}>Enabled</option>
            </Select>
          </F>
        </div>
        <div className="grid min-w-0 gap-4 lg:grid-cols-2">
          <div className="min-w-0">
            <div className="mb-2 label-caps">MBR · maximum bit rate</div>
            <AMBRInputs value={r.mbr} onChange={(a) => upd((x) => void (x.mbr = a))} errors={errors} path={`${p}.mbr`} what="this bearer" optional />
          </div>
          <div className="min-w-0">
            <div className="mb-2 label-caps">GBR · guaranteed bit rate</div>
            <AMBRInputs value={r.gbr} onChange={(a) => upd((x) => void (x.gbr = a))} errors={errors} path={`${p}.gbr`} what="this bearer is guaranteed and" optional />
          </div>
        </div>
        <div className="min-w-0 space-y-2">
          <div className="flex items-center gap-2">
            <span className="label-caps">Flows</span>
            <span className="text-xs text-fg-subtle">IPFilterRule (RFC 6733 4.3): permit out &lt;protocol&gt; from &lt;source&gt; [ports] to &lt;destination&gt; [ports]</span>
          </div>
          {r.flows.map((fl, m) => (
            <div key={m} className="min-w-0">
              <div className="flex min-w-0 gap-1.5">
                <Select aria-label="Flow direction" className="w-32 shrink-0" value={fl.direction} onChange={(e) => upd((x) => void (x.flows[m].direction = Number(e.target.value)))}>
                  <option value={1}>Downlink</option>
                  <option value={2}>Uplink</option>
                </Select>
                <Input
                  className="mono min-w-0 flex-1 text-[12.5px]"
                  aria-label="Flow description"
                  value={fl.description}
                  aria-invalid={!!errors[`${p}.flows.${m}`] || undefined}
                  onChange={(e) => upd((x) => void (x.flows[m].description = e.target.value))}
                />
                <Button size="icon" variant="ghost" aria-label="Remove flow" onClick={() => upd((x) => void x.flows.splice(m, 1))}>
                  <Trash2 className="size-3.5 text-err" />
                </Button>
              </div>
              {errors[`${p}.flows.${m}`] && <p className="mt-1 text-xs text-err">{errors[`${p}.flows.${m}`]}</p>}
            </div>
          ))}
          <Button
            size="sm"
            variant="ghost"
            disabled={r.flows.length >= 8}
            onClick={() => upd((x) => void x.flows.push({ direction: 1, description: "permit out ip from any to any" }))}
          >
            <Plus className="size-3.5" /> Add flow
          </Button>
        </div>
      </div>
    </div>
  );
}

